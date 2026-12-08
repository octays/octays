package workbench

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestKubeLogFollowStreamsUntilTargetChanges(t *testing.T) {
	next := make(chan struct{})
	disconnected := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(disconnected)
		q := r.URL.Query()
		if r.URL.Path != "/api/v1/namespaces/team/pods/api/log" || q.Get("container") != "sidecar" ||
			q.Get("follow") != "true" || q.Get("tailLines") != "200" || q.Has("limitBytes") || q.Has("previous") {
			t.Errorf("unexpected follow request %s", r.URL)
		}
		fmt.Fprint(w, "initial output\n")
		w.(http.Flusher).Flush()
		select {
		case <-next:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, "incremental output")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	config := filepath.Join(t.TempDir(), "config")
	data := fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: test\n  cluster: {server: %s}\ncontexts:\n- name: test\n  context: {cluster: test}\ncurrent-context: test\n", server.URL)
	if err := os.WriteFile(config, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	s := newTestState(t, testOptions(t))
	k := &kubeWorkspace{profile: savedKubeProfile{Files: []string{config}, Context: "test"}, resource: "pods"}
	defer k.stop()
	k.namespace.SetText("team")
	k.name.SetText("api")
	k.container.SetText("sidecar")
	s.kubernetes.clusters = []*kubeWorkspace{k}
	s.kubernetes.setActive(k)
	s.readKubeLog(kubeLogFollowing)
	waitFor(t, s, func() bool { return k.log == "initial output\n" })
	close(next)
	waitFor(t, s, func() bool { return strings.HasSuffix(k.log, "incremental output") })
	if k.logJob.done == nil {
		t.Fatal("stream ended before the target changed")
	}
	s.kubernetes.setActive(&kubeWorkspace{})
	select {
	case <-disconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("switching clusters did not close the stream")
	}
	if k.logTail != nil || k.logJob.done != nil || k.logJob.err != nil || k.log != "initial output\nincremental output" {
		t.Fatal("old stream or incorrect retained output after switching clusters")
	}
}

func TestKubeLiveLogTailBoundsAndCoalescesWrites(t *testing.T) {
	wakes := 0
	tail := &kubeLogTail{invalidate: func() { wakes++ }}
	k := &kubeWorkspace{logTail: tail}
	k.logJob.done = make(chan func())
	data := []byte(strings.Repeat("界", kubeLogTailBytes))
	tail.Write([]byte("begin: "))
	tail.Write(data[:len(data)-1])
	tail.Write(data[len(data)-1:])
	if wakes != 1 {
		t.Fatalf("stream requested %d repaints before first frame", wakes)
	}
	k.pumpLogTail()
	if len(k.log) > kubeLogTailBytes || !utf8.ValidString(k.log) || k.log != string(data[len(data)-len(k.log):]) || len(k.log) < kubeLogTailBytes-utf8.UTFMax {
		t.Fatal("rotation split a character or lost recent output")
	}
	emoji := []byte("🚀")
	tail.Write(emoji[:2])
	k.pumpLogTail()
	if strings.ContainsRune(k.log, utf8.RuneError) {
		t.Fatal("partial character became visible")
	}
	tail.Write(emoji[2:])
	k.pumpLogTail()
	if !strings.HasSuffix(k.log, "🚀") {
		t.Fatal("character split between repaints was lost")
	}
	tail.Write([]byte("end"))
	k.stopLogFollow()
	tail.Write([]byte("late"))
	k.pumpLogTail()
	if !strings.HasSuffix(k.log, "end") {
		t.Fatal("late data changed the stopped stream")
	}
}
