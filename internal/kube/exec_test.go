package kube

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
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

// stdinEnd reports whether a client frame says stdin has ended.
func stdinEnd(b []byte) bool { return len(b) == 2 && b[0] == 255 && b[1] == 0 }

// readInput reads the first n bytes the client sends on stdin.
func readInput(t *testing.T, ws *websocket.Conn, n int) []byte {
	t.Helper()
	var got bytes.Buffer
	for got.Len() < n {
		_, b, err := ws.ReadMessage()
		if err != nil || len(b) == 0 || b[0] != 0 {
			t.Errorf("stdin: %v %q", err, b)
			return got.Bytes()
		}
		got.Write(b[1:])
	}
	return got.Bytes()
}

// waitAcknowledge waits for the client to end stdin: its acknowledgement that
// the transfer is complete.
func waitAcknowledge(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	for {
		_, b, err := ws.ReadMessage()
		if stdinEnd(b) {
			return
		}
		if err != nil {
			t.Errorf("no acknowledgement before the session ended: %v %q", err, b)
			return
		}
	}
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

// The outcome of a transfer is settled from stdout while the session is open:
// the script's size line, then the bytes, then stdin held until the client
// acknowledges. stderr is only for diagnostics, and how the session ends
// after the acknowledgement does not matter. The scripts end by reading stdin,
// so the container process exits only once the client has closed it.
func TestFileExecStreams(t *testing.T) {
	payload := bytes.Repeat([]byte{0, 0xff, '\n', 'A'}, 40000)
	remote := "/app/a file's [1]"
	client := testExecServer(t, func(ws *websocket.Conn, r *http.Request) {
		q := r.URL.Query()
		args := q["command"]
		if len(args) < 5 || args[0] != "/bin/sh" || args[1] != "-c" || args[3] != "sh" || q.Get("tty") != "false" || q.Get("stderr") != "true" || q.Get("stdout") != "true" || q.Get("stdin") != "true" {
			t.Errorf("file options %v", q)
			return
		}
		switch args[2] {
		case uploadScript:
			if args[4] != remote || len(args) != 6 || args[5] != strconv.Itoa(len(payload)) {
				t.Error("upload arguments")
			}
			if got := readInput(t, ws, len(payload)); !bytes.Equal(got, payload) {
				t.Error("binary upload changed")
			}
			// The completion line may arrive one piece at a time.
			sendFrame(t, ws, 1, []byte("octays-o"))
			sendFrame(t, ws, 1, []byte("k "+strconv.Itoa(len(payload))+"\n"))
			waitAcknowledge(t, ws)
		case downloadScript:
			switch args[4] {
			case "/partial":
				// Fewer bytes than advertised: the client must not acknowledge.
				sendFrame(t, ws, 1, []byte(fmt.Sprintf("octays-file %d\n", len(payload))))
				sendFrame(t, ws, 1, payload[:8])
				finishExec(t, ws)
				return
			case "/garbage":
				// The script did not get as far as the size line: the client
				// gives up on the stream and lets the script finish.
				sendFrame(t, ws, 1, []byte("not a size line\n"))
			default:
				if args[4] != remote {
					t.Error("wrong source")
				}
				// Nothing on stderr at all, the size line in pieces, the
				// bytes in pieces, and a diagnostic in between.
				sendFrame(t, ws, 1, []byte("octays-fi"))
				sendFrame(t, ws, 1, []byte(fmt.Sprintf("le %d\n", len(payload))))
				sendFrame(t, ws, 2, []byte("some warning from the container\n"))
				sendFrame(t, ws, 1, payload[:777])
				sendFrame(t, ws, 1, payload[777:])
				// The session ends without an exit status once the client
				// has said it has the file: a proxy may drop that tail.
				waitAcknowledge(t, ws)
				ws.UnderlyingConn().Close()
				return
			}
			waitAcknowledge(t, ws)
		default:
			t.Error("unexpected file command")
			return
		}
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
	if err := client.Download(ctx, sidecar, "/partial", dst, nil); err == nil || !strings.Contains(err.Error(), "incomplete download") {
		t.Fatalf("short download: %v", err)
	}
	if err := client.Download(ctx, sidecar, "/garbage", dst, nil); err == nil || !strings.Contains(err.Error(), "unexpected data instead of the file's size") {
		t.Fatalf("stream without a size line: %v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("download truncated or changed: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatalf("temporary file left: %v %v", entries, err)
	}
}

// A script that fails reports why from its stderr, and leaves no staged file.
func TestFailedTransferReportsTheContainer(t *testing.T) {
	payload := []byte("report")
	client := testExecServer(t, func(ws *websocket.Conn, r *http.Request) {
		args := r.URL.Query()["command"]
		switch args[2] {
		case uploadScript:
			readInput(t, ws, len(payload))
			sendFrame(t, ws, 2, []byte("incomplete upload\n"))
			sendFrame(t, ws, 3, []byte(`{"status":"Failure","reason":"NonZeroExitCode","details":{"causes":[{"reason":"ExitCode","message":"1"}]}}`))
		case downloadScript:
			sendFrame(t, ws, 2, []byte("expected a regular file\n"))
			sendFrame(t, ws, 3, []byte(`{"status":"Failure","reason":"NonZeroExitCode","details":{"causes":[{"reason":"ExitCode","message":"1"}]}}`))
		}
		ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	})
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	if err := os.WriteFile(src, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.Upload(ctx, sidecar, src, "/app/notes.txt"); err == nil || !strings.Contains(err.Error(), "incomplete upload") || !strings.Contains(err.Error(), "exit code 1") {
		t.Fatalf("upload: %v", err)
	}
	if err := client.Download(ctx, sidecar, "/app", dst, nil); err == nil || !strings.Contains(err.Error(), "expected a regular file") {
		t.Fatalf("download: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("staged file left: %v %v", entries, err)
	}
}

// The acknowledgement can be lost on the way to the container, whose script
// then keeps waiting on stdin. A finished transfer does not wait for the
// session: the client hangs up after a moment, and the transfer stands.
func TestFinishedTransferHangsUpWhenTheSessionLingers(t *testing.T) {
	settleFor = 80 * time.Millisecond
	t.Cleanup(func() { settleFor = 5 * time.Second })
	payload := []byte("finished already")
	client := testExecServer(t, func(ws *websocket.Conn, r *http.Request) {
		switch r.URL.Query()["command"][2] {
		case uploadScript:
			readInput(t, ws, len(payload))
			sendFrame(t, ws, 1, []byte("octays-ok "+strconv.Itoa(len(payload))+"\n"))
		case downloadScript:
			sendFrame(t, ws, 1, []byte("octays-file "+strconv.Itoa(len(payload))+"\n"))
			sendFrame(t, ws, 1, payload)
		}
		// The acknowledgement is read and ignored, and the session stays
		// open until the client hangs up.
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	if err := os.WriteFile(src, payload, 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := client.Upload(ctx, sidecar, src, "/app/notes.txt"); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if err := client.Download(ctx, sidecar, "/app/notes.txt", dst, nil); err != nil {
		t.Fatalf("download: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("a finished transfer waited %v for its session", elapsed)
	}
	if got, err := os.ReadFile(dst); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("download: %q %v", got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatalf("staged file left: %v %v", entries, err)
	}
}

// TestTransferScripts runs the real scripts in a POSIX shell. Each one does
// its work and then waits on stdin: it must not exit until the client closes
// stdin after reading what it needs, and it must clean up after a failure.
func TestTransferScripts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("container scripts require a POSIX test shell")
	}
	dir := t.TempDir()
	dst := filepath.Join(dir, "a ' $ file")
	data := []byte{255, 0, 13, 10}
	type running struct {
		stdout *bufio.Reader
		notes  *bytes.Buffer
		end    func()
		done   <-chan error
	}
	// start runs a script with its stdin held open, after writing input to it.
	start := func(script string, input []byte, args ...string) running {
		t.Helper()
		cmd := exec.Command("/bin/sh", append([]string{"-c", script, "sh", dst}, args...)...)
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdin = reader
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		notes := &bytes.Buffer{}
		cmd.Stderr = notes
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		reader.Close()
		if _, err := writer.Write(input); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		return running{bufio.NewReader(stdout), notes, func() { writer.Close() }, done}
	}
	holds := func(r running) {
		t.Helper()
		select {
		case <-r.done:
			t.Fatal("the script exited before the client ended stdin")
		case <-time.After(200 * time.Millisecond):
		}
	}
	finish := func(r running) error {
		t.Helper()
		r.end()
		select {
		case err := <-r.done:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("the script did not exit after stdin ended")
			return nil
		}
	}

	upload := start(uploadScript, data, "4")
	if line, _ := upload.stdout.ReadString('\n'); line != "octays-ok 4\n" {
		t.Fatalf("upload said %q before the file was in place", line)
	}
	// The line comes after the move: the file is already complete.
	if got, err := os.ReadFile(dst); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("upload did not move the file into place: %x %v", got, err)
	}
	holds(upload)
	if err := finish(upload); err != nil || upload.notes.Len() != 0 {
		t.Fatalf("upload: %q %v", upload.notes.String(), err)
	}

	os.Remove(dst)
	short := start(uploadScript, data[:2], "4")
	if err := finish(short); err == nil || strings.TrimSpace(short.notes.String()) != "incomplete upload" {
		t.Fatalf("partial upload: %q %v", short.notes.String(), err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("partial upload left a file behind: %v", err)
	}

	empty := start(uploadScript, nil, "0")
	if line, _ := empty.stdout.ReadString('\n'); line != "octays-ok 0\n" {
		t.Fatalf("empty upload said %q", line)
	}
	holds(empty)
	if err := finish(empty); err != nil || empty.notes.Len() != 0 {
		t.Fatalf("empty upload: %q %v", empty.notes.String(), err)
	}

	if err := os.WriteFile(dst, data, 0600); err != nil {
		t.Fatal(err)
	}
	download := start(downloadScript, nil)
	if line, _ := download.stdout.ReadString('\n'); line != "octays-file 4\n" {
		t.Fatalf("download size line %q", line)
	}
	got := make([]byte, len(data))
	if _, err := io.ReadFull(download.stdout, got); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("download: %x %v", got, err)
	}
	holds(download)
	if err := finish(download); err != nil || download.notes.Len() != 0 {
		t.Fatalf("download: %q %v", download.notes.String(), err)
	}

	os.WriteFile(dst, nil, 0600)
	emptyDownload := start(downloadScript, nil)
	if line, _ := emptyDownload.stdout.ReadString('\n'); line != "octays-file 0\n" {
		t.Fatalf("empty download size line %q", line)
	}
	holds(emptyDownload)
	if err := finish(emptyDownload); err != nil || emptyDownload.notes.Len() != 0 {
		t.Fatalf("empty download: %q %v", emptyDownload.notes.String(), err)
	}

	os.Remove(dst)
	missing := start(downloadScript, nil)
	if err := finish(missing); err == nil || strings.TrimSpace(missing.notes.String()) != "expected a regular file" {
		t.Fatalf("missing file download: %q %v", missing.notes.String(), err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("staging left files: %v %v", entries, err)
	}
}
