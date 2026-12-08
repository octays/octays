package workbench

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"octays/internal/kube"
)

func TestKubeWorkloadPodRestartConfirmsExactChild(t *testing.T) {
	var evictions atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/namespaces/team/pods":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"PodList","items":[{"metadata":{"namespace":"team","name":"web","uid":"pod-id","resourceVersion":"1","ownerReferences":[{"apiVersion":"apps/v1","kind":"ReplicaSet","uid":"parent","controller":true}]}}]}`)
		case r.Method == "POST" && r.URL.Path == "/api/v1/namespaces/team/pods/web/eviction":
			evictions.Add(1)
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Success"}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	config := filepath.Join(t.TempDir(), "config")
	data := fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: test\n  cluster: {server: %s}\ncontexts:\n- name: fixture\n  context: {cluster: test}\ncurrent-context: fixture\n", server.URL)
	if err := os.WriteFile(config, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	s := newTestState(t, testOptions(t))
	s.activeSection = sectionKubernetes
	k := &kubeWorkspace{profile: savedKubeProfile{Files: []string{config}, Context: "fixture"}, resource: "workloads", allNamespaces: true, started: true}
	defer k.stop()
	s.kubernetes.clusters = []*kubeWorkspace{k}
	s.kubernetes.setActive(k)
	client, err := k.profile.connect(nil)
	if err != nil {
		t.Fatal(err)
	}
	parent := kube.Row{Namespace: "team", Resource: "replicasets", UID: "parent", Name: "web-rs"}
	page, err := client.Children(context.Background(), parent, kube.Page{}, nil)
	if err != nil || len(page.Rows) != 1 {
		t.Fatalf("children: %+v, %v", page, err)
	}
	k.branches = map[string]*kubeBranch{"/parent": {page: page}}
	target := kubeMenu{cluster: k, resource: "workloads", pod: page.Rows[0]}
	s.chooseKubeMenu(target, hitKubeRestartPod, "")
	if s.modal != modalForm || !strings.Contains(s.form.description, "team/web") || !strings.Contains(s.form.description, "fixture") {
		t.Fatalf("missing target in confirmation: %q", s.form.description)
	}
	s.Click(hitFormCancel)
	if k.restartJob.done != nil || evictions.Load() != 0 {
		t.Fatal("cancel started a restart")
	}
	s.Click(hitKubeRestartPod)
	k.selectRow(parent)
	s.Click(hitFormSubmit)
	if k.restartJob.done != nil || evictions.Load() != 0 || s.form.dialogError == "" {
		t.Fatal("confirmation accepted after the target changed")
	}
	s.Click(hitFormCancel)
	s.chooseKubeMenu(target, hitKubeRestartPod, "")
	s.Click(hitFormSubmit)
	waitFor(t, s, func() bool { return k.restartJob.done == nil })
	if k.restartJob.err != nil || evictions.Load() != 1 || !strings.Contains(k.writeNotice, "team/web") {
		t.Fatalf("restart: %d requests, %q, %v", evictions.Load(), k.writeNotice, k.restartJob.err)
	}
}
