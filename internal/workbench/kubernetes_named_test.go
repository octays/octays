package workbench

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"octays/internal/kube"
)

func TestKubeNamedReadFromNamespaceGroup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		role := path.Base(r.URL.Path)
		if r.Method != http.MethodGet || (role != "system:reader" && role != "system:viewer") || r.URL.Path != "/apis/rbac.authorization.k8s.io/v1/namespaces/qa/roles/"+role {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"Role","metadata":{"namespace":"qa","name":%q}}`, role)
	}))
	defer server.Close()
	s, k, v := kubeLookupView(t, server.URL, "namespaces")
	k.groupScope = kube.Row{KindGroup: "roles", Namespace: "qa"}
	if err := v.ClickLabel(s.messages.Kubernetes.Name); err != nil {
		t.Fatal(err)
	}
	if err := v.Type("system:reader"); err != nil {
		t.Fatal(err)
	}
	if err := v.ClickLabel(s.messages.Kubernetes.Get); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, func() bool { return k.detailJob.done == nil })
	if k.detailJob.err != nil || k.selected.Name != "system:reader" || k.selected.Resource != "roles" || k.selected.Namespace != "qa" {
		t.Fatalf("named read returned %+v, %v", k.selected, k.detailJob.err)
	}
	if err := v.ClickLabel(s.messages.Kubernetes.Name); err != nil {
		t.Fatal(err)
	}
	k.name.Select(0, len("system:reader"))
	if err := v.Type("qa/system:viewer"); err != nil {
		t.Fatal(err)
	}
	if err := v.Keys("Enter"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, func() bool { return k.detailJob.done == nil })
	if k.detailJob.err != nil || k.selected.Name != "system:viewer" || k.selected.Namespace != "qa" {
		t.Fatalf("second lookup returned %+v, %v", k.selected, k.detailJob.err)
	}
}

func TestKubeNamedTargetResolvesWorkloadKindAndNamespace(t *testing.T) {
	row := kube.Row{Resource: "deployments", Namespace: "qa", Name: "web"}
	k := &kubeWorkspace{resource: "workloads", allNamespaces: true, page: kube.Page{Rows: []kube.Row{row}}}
	k.name.SetText("web")
	if got, ok := k.namedTarget(); !ok || got.Resource != row.Resource || got.Namespace != row.Namespace {
		t.Fatalf("unique workload = %+v, %v", got, ok)
	}
	k.page.Rows = append(k.page.Rows, kube.Row{Resource: "deployments", Namespace: "prod", Name: "web"})
	if _, ok := k.namedTarget(); ok {
		t.Fatal("ambiguous namespace accepted")
	}
	k.name.SetText("qa/web")
	if got, ok := k.namedTarget(); !ok || got.Namespace != "qa" || got.Resource != "deployments" {
		t.Fatalf("qualified workload = %+v, %v", got, ok)
	}
	k.page.Rows = append(k.page.Rows, kube.Row{Resource: "statefulsets", Namespace: "qa", Name: "web"})
	if _, ok := k.namedTarget(); ok {
		t.Fatal("ambiguous kind accepted")
	}
	k.selectRow(row)
	if got, ok := k.namedTarget(); !ok || got.Namespace != "qa" || got.Resource != "deployments" {
		t.Fatalf("selected workload = %+v, %v", got, ok)
	}
}

func TestKubeNameSearchFindsPartialMatchesAcrossPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/pods":
			if r.URL.Query().Get("continue") == "next" {
				fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[{"metadata":{"name":"payments-worker","namespace":"qa"}}]}`)
			} else {
				fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","metadata":{"continue":"next"},"items":[{"metadata":{"name":"metrics","namespace":"prod"}},{"metadata":{"name":"payments-api","namespace":"prod"}}]}`)
			}
		case "/api/v1/namespaces/qa/pods/payments-worker":
			fmt.Fprint(w, `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"payments-worker","namespace":"qa"},"status":{"phase":"Running"}}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	s, k, v := kubeLookupView(t, server.URL, "pods")
	k.allNamespaces = true
	s.Click(hitKubeList)
	waitFor(t, s, func() bool { return k.listed })
	if err := v.ClickLabel(s.messages.Kubernetes.Name); err != nil {
		t.Fatal(err)
	}
	if err := v.Type("PAYMENTS"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, func() bool { return !k.page.HasNext() && k.listJob.done == nil })
	if err := v.Frame(); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"prod/payments-api", "qa/payments-worker"} {
		if _, err := v.Locate(label); err != nil {
			t.Fatalf("missing search result %s: %v", label, err)
		}
	}
	if _, err := v.Locate("prod/metrics"); err == nil {
		t.Fatal("unrelated Pod visible in search results")
	}
	if hit, ok := hitByIDSnapshot(v.Snapshot().Hits, hitKubeGet); ok && !hit.Disabled {
		t.Fatal("ambiguous GET enabled")
	}
	if err := v.ClickLabel("prod/payments-api"); err != nil {
		t.Fatal(err)
	}
	ns, pod := k.objectName()
	if k.name.value() != "PAYMENTS" || ns != "prod" || pod != "payments-api" {
		t.Fatalf("clicked result selected %+v", k.selected)
	}
	if err := v.ClickLabel(s.messages.Kubernetes.Name); err != nil {
		t.Fatal(err)
	}
	k.name.Select(0, len("PAYMENTS"))
	if err := v.Type("qa/pay"); err != nil {
		t.Fatal(err)
	}
	if err := v.Keys("Enter"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, func() bool { return k.detailJob.done == nil })
	if k.detailJob.err != nil || k.selected.Name != "payments-worker" || k.selected.Namespace != "qa" || k.selected.Pod.Status != "Running" {
		t.Fatalf("wrong result: %+v, %v", k.selected, k.detailJob.err)
	}
	k.name.Select(0, len("qa/pay"))
	if err := v.Type("no-such-pod"); err != nil {
		t.Fatal(err)
	}
	if !v.HasText(s.messages.Kubernetes.NoNameMatch) || k.selected.Name != "" {
		t.Fatal("empty search retained a previous result")
	}
	k.name.Select(0, len("no-such-pod"))
	if err := v.Keys("Backspace"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Locate("prod/metrics"); err != nil {
		t.Fatalf("clearing the field did not restore the list: %v", err)
	}
}

func kubeLookupView(t *testing.T, serverURL, resource string) (*State, *kubeWorkspace, *headless.Session) {
	t.Helper()
	config := filepath.Join(t.TempDir(), "config")
	data := fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: test\n  cluster: {server: %s}\ncontexts:\n- name: fixture\n  context: {cluster: test}\ncurrent-context: fixture\n", serverURL)
	if err := os.WriteFile(config, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	s := newTestState(t, testOptions(t))
	s.activeSection = sectionKubernetes
	k := &kubeWorkspace{profile: savedKubeProfile{Files: []string{config}, Context: "fixture"}, resource: resource, started: true}
	t.Cleanup(k.stop)
	s.kubernetes.clusters = []*kubeWorkspace{k}
	s.kubernetes.setActive(k)
	v, err := headless.Open(s.WindowConfig(app.Config{Width: 1200, Height: 800, Tree: Tree(), Paint: s.Paint}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	return s, k, v
}
