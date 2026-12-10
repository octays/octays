package kube

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"k8s.io/client-go/tools/remotecommand"
	"octays/internal/termsize"
)

var sidecar = Target{Namespace: "team", Pod: "worker-0", Container: "sidecar"}

func testExecServer(t *testing.T, serve func(*websocket.Conn, *http.Request)) *Client {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer stream-fixture" {
			t.Error("missing bearer authentication on exec")
			http.Error(w, "unauthorized", 401)
			return
		}
		if r.URL.Path != "/api/v1/namespaces/team/pods/worker-0/exec" || r.URL.Query().Get("container") != "sidecar" || r.URL.Query().Has("timeout") {
			t.Errorf("wrong target %s", r.URL)
			http.NotFound(w, r)
			return
		}
		upgrader := websocket.Upgrader{Subprotocols: []string{"v5.channel.k8s.io"}}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.Close()
		ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		serve(ws, r)
	}))
	t.Cleanup(server.Close)
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	client, err := (BearerConfig{Server: server.URL, CAFile: path}).Connect("stream-fixture")
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func sendFrame(t *testing.T, ws *websocket.Conn, channel byte, b []byte) {
	t.Helper()
	if err := ws.WriteMessage(websocket.BinaryMessage, append([]byte{channel}, b...)); err != nil {
		t.Error(err)
	}
}
func finishExec(t *testing.T, ws *websocket.Conn) {
	sendFrame(t, ws, 3, []byte(`{"status":"Success"}`))
	ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
}

func TestTerminalExecStreams(t *testing.T) {
	client := testExecServer(t, func(ws *websocket.Conn, r *http.Request) {
		q := r.URL.Query()
		if !slices.Equal(q["command"], []string{"/bin/sh", "-c", ShellCommand}) || q.Get("tty") != "true" || q.Get("stdin") != "true" || q.Get("stdout") != "true" || q.Get("stderr") != "false" {
			t.Errorf("terminal options %v", q)
		}
		var input, resized bool
		for !input || !resized {
			_, b, err := ws.ReadMessage()
			if err != nil || len(b) == 0 {
				t.Errorf("terminal frame %q %v", b, err)
				return
			}
			switch b[0] {
			case 0:
				input = string(b[1:]) == "pwd\r"
			case 4:
				var size remotecommand.TerminalSize
				if err := json.Unmarshal(b[1:], &size); err != nil {
					t.Error(err)
				}
				resized = size.Width == 101 && size.Height == 37
			}
		}
		sendFrame(t, ws, 1, []byte("terminal output\r\n"))
		finishExec(t, ws)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	sh, err := client.OpenTerminal(ctx, sidecar, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sh.Close()
	sh.Resize(termsize.Size{Cols: 101, Rows: 37})
	if !sh.Write([]byte("pwd\r")) {
		t.Fatal("input refused")
	}
	select {
	case <-sh.Done():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := sh.Err(); err != nil {
		t.Fatal(err)
	}
	if got := string(sh.Drain(nil)); got != "terminal output\r\n" {
		t.Fatalf("output %q", got)
	}
	if sh.Write([]byte("x")) {
		t.Fatal("input accepted after exit")
	}
}

func TestFileExecStreams(t *testing.T) {
	payload := bytes.Repeat([]byte{0, 0xff, '\n', 'A'}, 40000)
	remote := "/app/a file's [1]"
	client := testExecServer(t, func(ws *websocket.Conn, r *http.Request) {
		q := r.URL.Query()
		args := q["command"]
		if len(args) < 5 || args[0] != "/bin/sh" || args[1] != "-c" || args[3] != "sh" || q.Get("tty") != "false" || q.Get("stderr") != "true" {
			t.Errorf("file options %v", q)
			return
		}
		switch args[2] {
		case uploadScript:
			if args[4] != remote || len(args) != 6 || args[5] != strconv.Itoa(len(payload)) || q.Get("stdin") != "true" {
				t.Error("upload arguments")
			}
			var got bytes.Buffer
			for {
				_, b, err := ws.ReadMessage()
				if err != nil || len(b) == 0 {
					t.Errorf("stdin: %v", err)
					return
				}
				if bytes.Equal(b, []byte{255, 0}) {
					break
				}
				if b[0] != 0 {
					t.Errorf("unexpected channel %d", b[0])
					return
				}
				got.Write(b[1:])
			}
			if !bytes.Equal(got.Bytes(), payload) {
				t.Error("binary upload changed")
			}
		case downloadScript:
			sendFrame(t, ws, 2, []byte(fmt.Sprintf("octays-size %d\n", len(payload))))
			if q.Get("stdout") != "true" || q.Get("stdin") != "false" {
				t.Error("download streams")
			}
			if args[4] == "/partial" {
				sendFrame(t, ws, 1, payload[:8])
			} else {
				if args[4] != remote {
					t.Error("wrong source")
				}
				sendFrame(t, ws, 1, payload)
			}
		default:
			t.Error("unexpected file command")
			return
		}
		sendFrame(t, ws, 2, []byte(fmt.Sprintf("octays-ok %d\n", len(payload))))
		finishExec(t, ws)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	if err := os.WriteFile(src, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.Upload(ctx, sidecar, src, remote); err != nil {
		t.Fatal(err)
	}
	if err := client.Download(ctx, sidecar, remote, dst, nil); err != nil {
		t.Fatal(err)
	}
	if err := client.Download(ctx, sidecar, "/partial", dst, nil); err == nil {
		t.Fatal("short download accepted")
	}
	if got, err := os.ReadFile(dst); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("download truncated or changed: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatalf("temporary file left: %v %v", entries, err)
	}
}

func TestTransferScripts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("container scripts require a POSIX test shell")
	}
	dir := t.TempDir()
	dst := filepath.Join(dir, "a ' $ file")
	data := []byte{255, 0, 13, 10}
	run := func(script string, input []byte, args ...string) ([]byte, string, error) {
		cmd := exec.Command("/bin/sh", append([]string{"-c", script, "sh", dst}, args...)...)
		cmd.Stdin = bytes.NewReader(input)
		var diagnostic bytes.Buffer
		cmd.Stderr = &diagnostic
		b, err := cmd.Output()
		return b, strings.TrimSpace(diagnostic.String()), err
	}
	if _, msg, err := run(uploadScript, data, "4"); err != nil || msg != "octays-ok 4" {
		t.Fatalf("upload: %q %v", msg, err)
	}
	if _, _, err := run(uploadScript, data[:2], "4"); err == nil {
		t.Fatal("partial upload committed")
	}
	if got, msg, err := run(downloadScript, nil); err != nil || msg != "octays-size 4\noctays-ok 4" || !bytes.Equal(got, data) {
		t.Fatalf("download: %x %q %v", got, msg, err)
	}
	if _, msg, err := run(uploadScript, nil, "0"); err != nil || msg != "octays-ok 0" {
		t.Fatalf("empty file: %q %v", msg, err)
	}
	if got, msg, err := run(downloadScript, nil); err != nil || msg != "octays-size 0\noctays-ok 0" || len(got) != 0 {
		t.Fatalf("empty download: %x %q %v", got, msg, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("staging: %v %v", entries, err)
	}
}
