package kube

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"k8s.io/client-go/rest"
)

func TestKubernetesClusterTree(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/pods", "/api/v1/namespaces/qa/pods":
			if r.URL.Query().Get("fieldSelector") != "spec.nodeName=node-a" {
				t.Errorf("unfiltered node lookup %s", r.URL)
			}
			if r.URL.Path == "/api/v1/namespaces/qa/pods" {
				fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[{"metadata":{"uid":"worker","name":"worker","namespace":"qa"}}]}`)
				return
			}
			fallthrough
		case "/api/v1/namespaces":
			w.WriteHeader(403)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","reason":"Forbidden","code":403}`)
		case "/api/v1/namespaces/qa/services":
			fmt.Fprint(w, `{"kind":"ServiceList","apiVersion":"v1","items":[{"metadata":{"name":"api","namespace":"qa"}}]}`)
		case "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/widgets.example.org":
			fmt.Fprint(w, `{"apiVersion":"apiextensions.k8s.io/v1","kind":"CustomResourceDefinition","metadata":{"name":"widgets.example.org"},"spec":{"group":"example.org","names":{"plural":"widgets","kind":"Widget"},"scope":"Namespaced","versions":[{"name":"v1beta1","served":true},{"name":"v1","served":true,"storage":true}]}}`)
		case "/apis/example.org/v1/widgets":
			if r.URL.Query().Get("continue") != "" {
				fmt.Fprint(w, `{"apiVersion":"example.org/v1","kind":"WidgetList","items":[]}`)
				return
			}
			fmt.Fprint(w, `{"apiVersion":"example.org/v1","kind":"WidgetList","metadata":{"continue":"next"},"items":[{"metadata":{"name":"demo","namespace":"qa"}}]}`)
		case "/api/v1/namespaces/qa/events/started":
			fmt.Fprint(w, `{"kind":"Event","apiVersion":"v1","metadata":{"name":"started","namespace":"qa"},"involvedObject":{"apiVersion":"v1","kind":"Pod","name":"worker","namespace":"qa","uid":"old-worker"}}`)
		case "/api/v1/namespaces/qa/pods/worker":
			fmt.Fprint(w, `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"worker","namespace":"qa","uid":"replacement"}}`)
		default:
			t.Errorf("unexpected %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c, err := newClient(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	children := func(row Row, prev Page) Page {
		t.Helper()
		p, err := c.Children(ctx, row, prev, []string{"qa"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	page := children(Row{Name: "node-a", Resource: "nodes"}, Page{})
	if page.Scoped == nil || len(page.Rows) != 1 || page.Rows[0].Namespace != "qa" {
		t.Fatalf("node result %+v", page)
	}
	groups := children(Row{Name: "qa", Resource: "namespaces"}, Page{})
	found := false
	for _, g := range groups.Rows {
		if g.KindGroup == "services" {
			p := children(g, Page{})
			found = len(p.Rows) == 1 && p.Rows[0].Name == "api"
		}
		if ClusterScoped(g.KindGroup) {
			t.Fatal(g)
		}
	}
	if !found {
		t.Fatal("missing namespace services")
	}
	p, err := c.Read(ctx, "", "customresourcedefinitions", "widgets.example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	crd := p.Rows[0]
	p = children(crd, Page{})
	if len(p.Rows) != 1 || p.Rows[0].Custom == nil || p.Rows[0].Resource != "widgets.example.org" || !p.HasNext() {
		t.Fatal(p)
	}
	if tail := children(crd, p); tail.HasNext() || len(tail.Rows) != 0 {
		t.Fatal(tail)
	}
	event, err := c.Read(ctx, "qa", "events", "started", "")
	if err != nil {
		t.Fatal(err)
	}
	if p := children(event.Rows[0], Page{}); len(p.Rows) != 0 {
		t.Fatal("event linked to replacement object")
	}
}
