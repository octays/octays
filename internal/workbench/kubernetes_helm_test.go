package workbench

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"octays/internal/kube"
)

func TestKubernetesHelmUsesSelectedClusterAndNamespace(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("requires local Helm")
	}
	var lists atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Error("missing test identity")
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/version":
			fmt.Fprint(w, `{"major":"1","minor":"34","gitVersion":"v1.34.0","platform":"linux/amd64"}`)
		case "/api/v1/namespaces/team/secrets":
			lists.Add(1)
			fmt.Fprint(w, `{"kind":"SecretList","apiVersion":"v1","items":[]}`)
		default:
			t.Errorf("unexpected Helm API path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	t.Setenv("HELM_DRIVER", "secret")
	t.Setenv("HELM_KUBEAPISERVER", "https://invalid.example")
	t.Setenv("KUBECONFIG", filepath.Join(dir, "other-config"))
	ca, token := filepath.Join(dir, "ca.pem"), filepath.Join(dir, "token")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(token, []byte("fixture-token"), 0600); err != nil {
		t.Fatal(err)
	}
	p := savedKubeProfile{Context: "fixture", Bearer: &kube.BearerConfig{Server: server.URL, CAFile: ca, TokenFile: token}}
	rows, err := helmReleases(context.Background(), p, nil, "team")
	if err != nil || len(rows) != 0 || lists.Load() != 1 {
		t.Fatalf("release listing: %v %v (%d requests)", rows, err, lists.Load())
	}

	t.Setenv("HELM_REPOSITORY_CACHE", dir)
	t.Setenv("HELM_REPOSITORY_CONFIG", filepath.Join(dir, "repositories.yaml"))
	if err := os.WriteFile(filepath.Join(dir, "repositories.yaml"), []byte("apiVersion: v1\nrepositories:\n- name: fixture\n  url: https://fixture.invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	index := "apiVersion: v1\nentries:\n  demo:\n  - name: demo\n    apiVersion: v2\n    version: 1.2.3\n    urls: [https://fixture.invalid/demo.tgz]\n"
	if err := os.WriteFile(filepath.Join(dir, "fixture-index.yaml"), []byte(index), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := runKubeHelm(context.Background(), nil, nil, "search", "repo", "--output", "json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &rows); err != nil || len(rows) != 1 || rows[0].Name != "fixture/demo" || rows[0].Version != "1.2.3" {
		t.Fatalf("chart index %s: %v", data, err)
	}
}

func TestKubernetesHelmValuesPickerCanRepaint(t *testing.T) {
	var view *headless.Session
	var painting bool
	calls := 0
	opts := testOptions(t)
	opts.OpenFiles = func(app.OpenFileOptions) ([]string, error) {
		calls++
		if painting {
			t.Fatal("native picker opened inside the page build")
		}
		// AppKit can request a redraw before the dialog returns.
		if err := view.Frame(); err != nil {
			t.Fatal(err)
		}
		if calls == 1 {
			return []string{"/tmp/team-values.yaml"}, nil
		}
		return nil, app.ErrCanceled
	}
	state := newTestState(t, opts)
	state.activeSection = sectionKubernetes
	k := &kubeWorkspace{profile: savedKubeProfile{Context: "fixture"}, resource: "helm", started: true, allNamespaces: true}
	k.helm = kubeHelmView{tab: 1, chart: "demo", visibleCharts: 1, rows: []helmEntry{{Name: "demo", Version: "1.0"}}}
	state.kubernetes.active = k
	state.kubernetes.clusters = []*kubeWorkspace{k}
	var err error
	view, err = headless.Open(state.WindowConfig(app.Config{Width: 1350, Height: 760, Tree: Tree(), OnPointer: state.Pointer, Paint: func(c *gfx.Canvas, size gfx.Size) {
		painting = true
		defer func() { painting = false }()
		state.Paint(c, size)
	}}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	for i := 1; i <= 2; i++ {
		if err := view.ClickLabel(state.messages.Kubernetes.ValuesFile); err != nil {
			t.Fatal(err)
		}
		if err := view.Rest(); err != nil {
			t.Fatal(err)
		}
		if calls != i || k.helm.values != "/tmp/team-values.yaml" || k.helm.action.err != nil {
			t.Fatalf("picker call %d: calls=%d, values=%q, error=%v", i, calls, k.helm.values, k.helm.action.err)
		}
	}
}
