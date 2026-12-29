package workbench

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// The API supports only the explicitly granted namespaced calls. Discovery,
// namespace enumeration and access reviews would all fail for this identity.
func TestKubernetesPartialRBAC(t *testing.T) {
	deny := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"denied by test role"}`)
	}
	const item = `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"web"},"spec":{"containers":[{"name":"app"}]},"status":{"phase":"Running"}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "GET" && !(r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/exec")) {
			t.Errorf("unexpected method %s", r.Method)
		}
		switch r.URL.Path {
		case "/api/v1/namespaces/team/pods":
			deny(w)
		case "/api/v1/namespaces/team/pods/web":
			fmt.Fprint(w, item)
		case "/api/v1/namespaces/team/pods/web/log":
			deny(w)
		case "/api/v1/namespaces/team/pods/log-only/exec", "/api/v1/namespaces/other/pods/web/exec":
			deny(w)
		case "/api/v1/namespaces/team/pods/log-only":
			deny(w)
		case "/api/v1/namespaces/team/pods/log-only/log":
			q := r.URL.Query()
			if q.Get("previous") != "true" || q.Get("container") != "sidecar" || q.Get("tailLines") != "200" || q.Get("limitBytes") != "65536" {
				t.Errorf("unexpected log query %v", q)
			}
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "previous output")
		case "/apis/apps/v1/namespaces/team/deployments":
			fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[{"metadata":{"name":"frontend"},"spec":{"replicas":2},"status":{"readyReplicas":1}}]}`)
		case "/api/v1/namespaces/team/events":
			deny(w)
		case "/apis/events.k8s.io/v1/namespaces/team/events":
			if r.URL.Query().Get("continue") == "opaque" {
				fmt.Fprint(w, `{"apiVersion":"events.k8s.io/v1","kind":"EventList","items":[]}`)
			} else {
				fmt.Fprint(w, `{"apiVersion":"events.k8s.io/v1","kind":"EventList","metadata":{"continue":"opaque"},"items":[{"metadata":{"name":"web.1"},"reason":"Started","regarding":{"kind":"Pod","name":"web"}}]}`)
			}
		case "/api/v1/namespaces/other/pods":
			fmt.Fprintf(w, `{"apiVersion":"v1","kind":"PodList","items":[%s]}`, item)
		case "/api/v1/namespaces/other/pods/web/log":
			deny(w)
		default:
			t.Errorf("unexpected API request %s", r.URL)
			deny(w)
		}
	}))
	t.Cleanup(server.Close)
	config := filepath.Join(t.TempDir(), "config")
	content := fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: test\n  cluster:\n    server: %s\ncontexts:\n- name: limited\n  context:\n    cluster: test\n    namespace: team\ncurrent-context: limited\n", server.URL)
	if err := os.WriteFile(config, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	opts := testOptions(t)
	opts.OpenFiles = func(app.OpenFileOptions) ([]string, error) { return []string{config}, nil }
	state := newTestState(t, opts)
	state.Click(hitKubernetes)
	state.Click(hitKubeAdd)
	state.Click(hitKubeOpen)
	state.Click(hitKubeImport)
	c := &state.kubernetes
	wait := func(j *kubeJob) { t.Helper(); waitFor(t, state, func() bool { return j.done == nil }) }
	wait(&c.importJob)
	k := c.active
	if k == nil {
		t.Fatalf("import: %v", c.importJob.err)
	}
	if c.importJob.err != nil || k.profile.Context != "limited" || k.namespace.value() != "team" {
		t.Fatalf("load: %s %s %v", k.profile.Context, k.namespace.value(), c.importJob.err)
	}
	state.Click(hitKubeList)
	wait(&k.listJob)
	if !apierrors.IsForbidden(k.listJob.err) || k.listed {
		t.Fatalf("list denial: %v", k.listJob.err)
	}
	k.name.SetText("web")
	state.Click(hitKubeGet)
	wait(&k.detailJob)
	if k.selected.Name != "web" || k.container.value() != "app" {
		t.Fatalf("named get: %#v %v", k.selected, k.detailJob.err)
	}
	state.Click(hitKubeFollow)
	wait(&k.logJob)
	if !apierrors.IsForbidden(k.logJob.err) || k.logTail != nil || k.selected.Name != "web" {
		t.Fatalf("follow denial lost detail or kept a stream open: %v", k.logJob.err)
	}

	k.clearDetail()
	k.name.SetText("log-only")
	k.container.SetText("sidecar")
	state.Click(hitKubePrevious)
	wait(&k.logJob)
	state.Click(hitKubeGet)
	wait(&k.detailJob)
	if !apierrors.IsForbidden(k.detailJob.err) || k.log != "previous output" {
		t.Fatalf("logs-only access: %q %v", k.log, k.detailJob.err)
	}
	dst := filepath.Join(t.TempDir(), "download")
	state.options.SaveFile = func(app.SaveFileOptions) (string, error) { return dst, nil }
	k.filePath.SetText("/tmp/remote-file")
	state.Click(hitKubeDownload)
	wait(&k.transferJob)
	if k.transferJob.err == nil || k.log != "previous output" || !apierrors.IsForbidden(k.detailJob.err) {
		t.Fatalf("exec denial affected log or detail: %#v", k.transferJob.err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("denied transfer created destination: %v", err)
	}
	state.Click(hitKubeResource.At(1))
	wait(&k.listJob)
	if !k.listed || len(k.page.Rows) != 1 || k.page.Rows[0].Detail != "1/2" {
		t.Fatalf("per-resource grants: %+v %v", k.page, k.listJob.err)
	}

	state.Click(hitKubeResource.At(3))
	wait(&k.listJob)
	if len(k.page.Rows) != 1 || k.page.Rows[0].Name != "web.1" || k.page.Next == "" {
		t.Fatalf("group-specific events permission: %+v %v", k.page, k.listJob.err)
	}
	state.Click(hitKubeNext)
	wait(&k.listJob)
	if !k.listed || len(k.page.Rows) != 0 || k.listJob.err != nil {
		t.Fatalf("events continuation: %+v %v", k.page, k.listJob.err)
	}
	k.resource = "pods"
	k.namespace.SetText("other")
	k.clearList()
	state.Click(hitKubeList)
	wait(&k.listJob)
	state.Click(hitKubeRow.At(0))
	state.Click(hitKubeFollow)
	wait(&k.logJob)
	if !apierrors.IsForbidden(k.logJob.err) || len(k.page.Rows) != 1 || k.selected.Name != "web" {
		t.Fatalf("allowed list lost after log refusal: %+v", k.page)
	}
	k.filePath.SetText("/tmp/file")
	var canvas gfx.Canvas
	state.Paint(&canvas, gfx.Size{Width: 1400, Height: 900})
	for _, id := range []gfx.ID{hitKubeRow.At(0), hitKubeGet, hitKubeFollow, hitKubePrevious, hitKubeTerminal, hitKubeUpload, hitKubeDownload} {
		if _, ok := hitByID(&canvas, id); !ok {
			t.Fatalf("missing control after log denial: %v", id)
		}
	}
	state.Click(hitKubeTerminal)
	if len(state.sessions) != 1 || state.activeSection != sectionTerminal {
		t.Fatal("terminal tab did not open")
	}
	session := &state.sessions[0]
	waitFor(t, state, func() bool { return session.term != nil && session.term.ended })
	if !strings.Contains(session.term.screen.Text(), "denied by test role") || session.hasServer() || session.isLocal() || state.canReconnect(session) {
		t.Fatalf("container terminal: %s", session.term.screen.Text())
	}
	state.Click(hitKubernetes)
	if state.kubernetes.active != k || k.selected.Name != "web" || len(k.page.Rows) != 1 {
		t.Fatal("terminal denial lost Kubernetes selection")
	}

}

func TestKubernetesDropsSupersededResult(t *testing.T) {
	var job kubeJob
	wake := make(chan struct{}, 2)
	result := ""
	finish := func(s string) { result = s }
	startKubeJob(&job, func() { wake <- struct{}{} }, func(context.Context) (string, error) { return "old", nil }, finish)
	<-wake // already queued when the user switches namespaces
	startKubeJob(&job, func() { wake <- struct{}{} }, func(context.Context) (string, error) { return "new", nil }, finish)
	<-wake
	job.pump()
	if result != "new" {
		t.Fatal(result)
	}
	stopped := make(chan struct{})
	startKubeJob(&job, nil, func(ctx context.Context) (string, error) { <-ctx.Done(); close(stopped); return "cancelled", ctx.Err() }, finish)
	job.stop()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("request was not cancelled")
	}
	job.pump()
	if result != "new" {
		t.Fatal(result)
	}
}

// Both files deliberately reuse the cluster and context names. One slow
// response arrives while the other cluster is showing a Forbidden response.
func TestKubernetesMultiClusterCatalog(t *testing.T) {
	root := t.TempDir()
	started, release := make(chan struct{}), make(chan struct{})
	create := func(dir string, deny bool, extra bool) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path != "/api/v1/namespaces/team/pods" && !(deny && r.URL.Path == "/api/v1/namespaces/staging/pods") {
				t.Errorf("unexpected API request %s", r.URL)
				http.NotFound(w, r)
				return
			}
			if deny {
				w.WriteHeader(403)
				fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","code":403,"status":"Failure","reason":"Forbidden"}`)
				return
			}
			select {
			case <-started:
			default:
				close(started)
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"PodList","items":[{"metadata":{"name":"api"},"spec":{"containers":[{"name":"worker"}]}}]}`)
		}))
		t.Cleanup(server.Close)
		path := filepath.Join(root, dir, "config")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		config := fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: local\n  cluster:\n    server: %s\ncontexts:\n- name: default\n  context:\n    cluster: local\n    namespace: team\n", server.URL)
		if extra {
			config += "- name: observer\n  context:\n    cluster: local\n    namespace: team\n"
		}
		if err := os.WriteFile(path, []byte(config+"current-context: default\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first, second := create("west", false, true), create("east", true, false)
	opts := testOptions(t)
	opts.StatePath = filepath.Join(root, "config.db")
	opts.WindowID = 1
	files := []string{first, second, filepath.Join(root, "missing")}
	opts.OpenFiles = func(o app.OpenFileOptions) ([]string, error) {
		if !o.AllowMultiple {
			t.Error("picker disallows multiple files")
		}
		return files, nil
	}
	state := newTestState(t, opts)
	state.Click(hitKubernetes)
	state.Click(hitKubeAdd)
	state.Click(hitKubeOpen)
	state.Click(hitKubeImport)
	c := &state.kubernetes
	waitFor(t, state, func() bool { return c.importJob.done == nil })
	if len(c.clusters) != 3 || c.importJob.err == nil || c.active.profile.Files[0] != first {
		t.Fatalf("partial import: %v %v", c.profiles(), c.importJob.err)
	}
	west := c.active
	var east *kubeWorkspace
	for _, k := range c.clusters {
		if k.profile.Files[0] == second {
			east = k
		}
	}
	if east == nil || west.id == east.id {
		t.Fatal("same-named contexts collided")
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("west request never started")
	}
	state.Click(hitKubeCluster.At(slices.Index(c.clusters, east)))
	waitFor(t, state, func() bool { return east.listJob.done == nil })
	close(release)
	waitFor(t, state, func() bool { return west.listJob.done == nil })
	if c.active != east || !apierrors.IsForbidden(east.listJob.err) || len(east.page.Rows) != 0 || len(west.page.Rows) != 1 {
		t.Fatal("responses crossed clusters")
	}
	state.Click(hitKubeCluster.At(slices.Index(c.clusters, west)))
	state.Click(hitKubeRow.At(0))
	state.Click(hitKubeRename)
	west.alias.SetText("West production")
	state.Click(hitKubeRename)
	state.Click(hitKubeCluster.At(slices.Index(c.clusters, east)))
	east.namespace.SetText("staging")
	east.clearList()
	state.Click(hitKubeCluster.At(slices.Index(c.clusters, west)))
	if c.active.selected.Name != "api" || c.active.namespace.value() != "team" {
		t.Fatal("switching lost west's selection")
	}
	// Re-import one source while retaining other sources and the user alias.
	files = []string{first}
	state.Click(hitKubeAdd)
	state.Click(hitKubeOpen)
	state.Click(hitKubeImport)
	waitFor(t, state, func() bool { return c.importJob.done == nil && west.listJob.done == nil })
	if len(c.clusters) != 3 || c.active != west || west.profile.title() != "West production" {
		t.Fatal("non-idempotent import")
	}
	// Name each imported context independently before committing.
	state.Click(hitKubeAdd)
	state.Click(hitKubeOpen)
	state.Click(hitKubeNameContexts)
	waitFor(t, state, func() bool { return c.importJob.done == nil })
	form := c.addForm
	if form == nil || len(form.names) != 2 {
		t.Fatal("missing per-context aliases")
	}
	for _, row := range form.names {
		if row.profile.Context == "observer" {
			row.alias.SetText("Observer lab")
		}
	}
	state.Click(hitKubeImport)
	for _, entry := range c.clusters {
		if entry.profile.Context == "observer" && entry.profile.title() != "Observer lab" {
			t.Fatal("missing context alias")
		}
	}
	state.Close()

	reopened := newTestState(t, opts)
	rc := &reopened.kubernetes
	if len(rc.clusters) != 3 || rc.active == nil || rc.active.id != west.id || rc.active.profile.title() != "West production" || rc.find(east.id).namespace.value() != "staging" {
		t.Fatalf("restore: %+v %+v", rc.profiles(), rc.views())
	}
	if rc.active.selected.Name != "" || len(rc.active.page.Rows) != 0 || rc.active.log != "" {
		t.Fatal("runtime API data was persisted")
	}
	reopened.Click(hitKubernetes)
	reopened.Click(hitKubeRemove)
	if rc.find(west.id) != nil || len(rc.clusters) != 2 {
		t.Fatal("remove affected the wrong profiles")
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatal("remove touched the source kubeconfig", err)
	}
	reopened.Close()
	again := newTestState(t, opts)
	if len(again.kubernetes.clusters) != 2 || again.kubernetes.find(west.id) != nil {
		t.Fatal("removed cluster reappeared after restart")
	}
}

func TestKubernetesWindowsShareCatalogAndKeepTheirOwnViews(t *testing.T) {
	path := windowsOnOneStorePaths(t)
	source := filepath.Join(filepath.Dir(path), "config")
	east := savedKubeProfile{Files: []string{source}, Context: "east", DefaultNamespace: "default"}
	west := savedKubeProfile{Files: []string{source}, Context: "west", DefaultNamespace: "default"}
	first, _ := openWindowIn(t, path, 1)
	first.kubernetes.restoreProfiles(map[string]savedKubeProfile{east.key(): east, west.key(): west})
	first.kubernetes.active = first.kubernetes.find(west.key())
	first.kubernetes.active.namespace.SetText("accounts")
	first.Close()
	second, _ := openWindowIn(t, path, 2)
	sc := &second.kubernetes
	if len(sc.clusters) != 2 || sc.active.profile.Context != "east" || sc.find(west.key()).namespace.value() != "default" {
		t.Fatalf("unexpected second window state %+v", sc.views())
	}
	sc.active.resource = "events"
	second.Close()
	for id := 1; id <= 2; id++ {
		window, _ := openWindowIn(t, path, id)
		k := window.kubernetes.active
		if k == nil {
			t.Fatalf("window %d lost its catalog", id)
		}
		if id == 1 && (k.id != west.key() || k.namespace.value() != "accounts") {
			t.Fatalf("window 1 lost its workspace %+v", window.kubernetes.views())
		}
		if id == 2 && (k.id != east.key() || k.resource != "events") {
			t.Fatalf("window 2 lost its workspace %+v", window.kubernetes.views())
		}
		window.Close()
	}
}

// A transfer started with a typed target continues on its original context
// while another identically named cluster is selected and opened in a terminal.
func TestKubernetesExecOnlyAcrossClusters(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	terminalClosed := make(chan struct{})
	var releaseOnce sync.Once
	resume := func() { releaseOnce.Do(func() { close(release) }) }
	defer resume()
	var configs []string
	for _, cluster := range []string{"west", "east"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/namespaces/team/pods":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","reason":"Forbidden","code":403}`)
			case "/api/v1/namespaces/team/pods/manual/exec":
				q := r.URL.Query()
				if q.Get("container") != "app" {
					t.Errorf("wrong container: %v", q)
					return
				}
				up := websocket.Upgrader{Subprotocols: []string{"v5.channel.k8s.io"}}
				ws, err := up.Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer ws.Close()
				if q.Get("tty") == "true" {
					if cluster != "east" {
						t.Error("terminal sent to wrong cluster")
					}
					ws.WriteMessage(websocket.BinaryMessage, append([]byte{1}, []byte("east pod ready\r\n")...))
					ws.SetReadDeadline(time.Now().Add(8 * time.Second))
					for {
						if _, _, err := ws.ReadMessage(); err != nil {
							break
						}
					}
					close(terminalClosed)
					return
				} else {
					if cluster != "west" || q.Get("stdout") != "true" {
						t.Error("wrong download destination")
					}
					// The size line opens the stream on stdout, then the bytes.
					ws.WriteMessage(websocket.BinaryMessage, append([]byte{1}, []byte("octays-fi")...))
					ws.WriteMessage(websocket.BinaryMessage, append([]byte{1}, []byte("le 3\n")...))
					ws.WriteMessage(websocket.BinaryMessage, []byte{1, 0})
					close(started)
					<-release
					ws.WriteMessage(websocket.BinaryMessage, []byte{1, 1, 255})
					// Once the client has the last byte it ends stdin; the
					// session then ends without anything further on stderr.
					ws.SetReadDeadline(time.Now().Add(4 * time.Second))
					for {
						_, b, err := ws.ReadMessage()
						if err != nil || len(b) == 2 && b[0] == 255 {
							break
						}
					}
				}
				ws.WriteMessage(websocket.BinaryMessage, append([]byte{3}, []byte(`{"status":"Success"}`)...))
				ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
			default:
				t.Errorf("unexpected access %s", r.URL.Path)
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(server.Close)
		config := filepath.Join(t.TempDir(), cluster)
		content := fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: local\n  cluster:\n    server: %s\ncontexts:\n- name: default\n  context:\n    cluster: local\n    namespace: team\n", server.URL)
		if err := os.WriteFile(config, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		configs = append(configs, config)
	}
	opts := testOptions(t)
	opts.OpenFiles = func(app.OpenFileOptions) ([]string, error) { return configs, nil }
	dst := filepath.Join(t.TempDir(), "download")
	opts.SaveFile = func(app.SaveFileOptions) (string, error) { return dst, nil }
	s := newTestState(t, opts)
	s.Click(hitKubernetes)
	s.Click(hitKubeAdd)
	s.Click(hitKubeOpen)
	s.Click(hitKubeImport)
	c := &s.kubernetes
	waitFor(t, s, func() bool { return c.importJob.done == nil })
	west := c.active
	if west == nil || west.profile.Files[0] != configs[0] || len(c.clusters) != 2 {
		t.Fatal("clusters not loaded")
	}
	west.name.SetText("manual")
	west.container.SetText("app")
	west.filePath.SetText("/var/data/file")
	s.Click(hitKubeDownload)
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("download never started")
	}
	waitFor(t, s, func() bool {
		done, size := west.downloadProgress.Snapshot()
		return done == 1 && size == 3
	})
	var canvas gfx.Canvas
	s.Paint(&canvas, gfx.Size{Width: 1400, Height: 900})
	if !slices.ContainsFunc(canvas.Hits(), func(h gfx.Hit) bool {
		return h.Role == gfx.RoleProgressBar && h.Label == s.messages.Kubernetes.Download && h.Range.Set && h.Range.Now > 33 && h.Range.Now < 34
	}) {
		t.Fatal("partial download did not render its progress")
	}
	eastIndex := slices.IndexFunc(c.clusters, func(k *kubeWorkspace) bool { return k != west })
	s.Click(hitKubeCluster.At(eastIndex))
	east := c.active
	east.name.SetText("manual")
	east.container.SetText("app")
	s.Click(hitKubeTerminal)
	waitFor(t, s, func() bool { return len(s.sessions) == 1 && strings.Contains(screenText(s, 0), "east pod ready") })
	s.closeSession(s.sessions[0].ID)
	select {
	case <-terminalClosed:
	case <-time.After(3 * time.Second):
		t.Fatal("closing tab left exec stream open")
	}
	resume()
	waitFor(t, s, func() bool { return west.transferJob.done == nil })
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, []byte{0, 1, 255}) || !west.transferred || east.transferred {
		t.Fatalf("download: %x %v %v", got, err, west.transferJob.err)
	}
}
