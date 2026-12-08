package kube

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"k8s.io/client-go/rest"
)

func TestKubernetesPagedNamespacesAndLimitedWorkloads(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces":
			if r.URL.Query().Get("continue") == "" {
				fmt.Fprint(w, `{"apiVersion":"v1","kind":"NamespaceList","metadata":{"continue":"more"},"items":[{"metadata":{"name":"team"}}]}`)
			} else {
				fmt.Fprint(w, `{"apiVersion":"v1","kind":"NamespaceList","items":[{"metadata":{"name":"other"}}]}`)
			}
		case "/api/v1/pods", "/api/v1/namespaces/team/pods", "/api/v1/namespaces/other/pods":
			t.Errorf("workload overview listed pods: %s", r.URL.Path)
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"PodList","items":[{"metadata":{"name":"standalone","namespace":"team"}}]}`)
		case "/apis/batch/v1/namespaces/team/cronjobs":
			fmt.Fprint(w, `{"apiVersion":"batch/v1","kind":"CronJobList","items":[{"metadata":{"name":"backup","namespace":"team"},"spec":{"schedule":"0 0 * * *"}}]}`)
		case "/apis/storage.k8s.io/v1/storageclasses/standard":
			fmt.Fprint(w, `{"apiVersion":"storage.k8s.io/v1","kind":"StorageClass","metadata":{"name":"standard"},"provisioner":"example.test/volumes"}`)
		default:
			w.WriteHeader(403)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","reason":"Forbidden","code":403}`)
		}
	}))
	defer server.Close()
	client, err := newClient(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	names, err := client.Namespaces(ctx)
	if err != nil || !slices.Equal(names, []string{"other", "team"}) {
		t.Fatalf("names %v: %v", names, err)
	}
	page, err := client.Workloads(ctx, "", Page{}, nil)
	if err != nil || !page.Partial || page.HasNext() || len(page.Rows) != 1 {
		t.Fatalf("workloads %+v: %v", page, err)
	}
	row := page.Rows[0]
	if row.Namespace != "team" || row.Kind != "CronJob" || row.Name != "backup" {
		t.Fatal(row)
	}
	page, err = client.Read(ctx, "ignored", "storageclasses", "standard", "")
	if err != nil || len(page.Rows) != 1 || page.Rows[0].Namespace != "" {
		t.Fatalf("cluster-scoped GET %+v: %v", page, err)
	}
}

func TestRancherProjectNamespaceScope(t *testing.T) {
	const prefix = "/k8s/clusters/c-test"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("wrong identity")
		}
		switch r.URL.Path {
		case prefix + "/v1/namespaces":
			if r.URL.Query().Get("continue") == "more" {
				fmt.Fprint(w, `{"data":[{"id":"team-b"}]}`)
			} else {
				fmt.Fprint(w, `{"data":[{"metadata":{"name":"team-a"}}],"continue":"more"}`)
			}
		case prefix + "/api/v1/namespaces/team-b/pods":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"PodList","items":[{"metadata":{"name":"p","namespace":"team-b"}}]}`)
		case prefix + "/api/v1/namespaces", prefix + "/api/v1/pods", prefix + "/api/v1/namespaces/team-a/pods":
			w.WriteHeader(403)
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Status","code":403,"reason":"Forbidden"}`)
		default:
			t.Errorf("wrong downstream request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, err := newClient(&rest.Config{Host: srv.URL + prefix, BearerToken: "fixture", TLSClientConfig: rest.TLSClientConfig{Insecure: true}})
	if err != nil {
		t.Fatal(err)
	}
	ns, err := c.Namespaces(context.Background())
	if err != nil || !slices.Equal(ns, []string{"team-a", "team-b"}) {
		t.Fatalf("discovered %v: %v", ns, err)
	}
	page, err := c.ReadAll(context.Background(), "pods", Page{}, nil)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].Namespace != "team-b" {
		t.Fatalf("project list %+v: %v", page, err)
	}
}
