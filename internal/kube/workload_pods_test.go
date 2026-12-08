package kube

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"k8s.io/client-go/rest"
)

func TestKubernetesWorkloadPodOwnership(t *testing.T) {
	object := func(name, uid, owner string, controller bool) map[string]any {
		return map[string]any{"metadata": map[string]any{"name": name, "uid": uid, "namespace": "qa", "ownerReferences": []map[string]any{{"uid": owner, "controller": controller}}}}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var version, kind, cursor string
		var items []map[string]any
		switch r.URL.Path {
		case "/apis/apps/v1/namespaces/qa/replicasets", "/apis/batch/v1/namespaces/qa/jobs":
			version, kind = "apps/v1", "ReplicaSetList"
			if r.URL.Path == "/apis/batch/v1/namespaces/qa/jobs" {
				version, kind = "batch/v1", "JobList"
			}
			if r.URL.Query().Get("continue") == "" {
				items = []map[string]any{object("old", "child-1", "root", true), object("other", "child-2", "recreated-root", true)}
				cursor = "page-two"
			} else {
				items = []map[string]any{object("new", "child-3", "root", true)}
			}
		case "/api/v1/namespaces/qa/pods":
			version, kind = "v1", "PodList"
			if r.URL.Query().Get("continue") == "" {
				items = []map[string]any{object("old-pod", "p1", "child-1", true), object("other", "p2", "child-2", true), object("reference-only", "p3", "child-1", false)}
				cursor = "more-pods"
			} else {
				items = []map[string]any{object("new-pod", "p4", "child-3", true), object("direct", "p5", "root", true)}
			}
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"apiVersion": version, "kind": kind, "metadata": map[string]string{"continue": cursor}, "items": items})
	}))
	defer server.Close()
	client, err := newClient(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, resource := range []string{"deployments", "cronjobs", "statefulsets", "daemonsets", "replicasets", "jobs", "replicationcontrollers"} {
		t.Run(resource, func(t *testing.T) {
			rows, err := client.WorkloadPods(context.Background(), Row{Resource: resource, Namespace: "qa", UID: "root"})
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, row := range rows {
				names = append(names, row.Name)
				if row.Resource != "pods" || row.Namespace != "qa" || row.UID == "" {
					t.Fatal(row)
				}
			}
			want := []string{"direct"}
			if resource == "deployments" || resource == "cronjobs" {
				want = []string{"new-pod", "old-pod"}
			}
			if !slices.Equal(names, want) {
				t.Fatalf("got %v, want %v", names, want)
			}
		})
	}
}
