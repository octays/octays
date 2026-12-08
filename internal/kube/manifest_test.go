package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/rest"
)

func TestKubernetesManifestPatchRoleAndConflict(t *testing.T) {
	var patchCount int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/namespaces/qa/configmaps/settings" {
			t.Errorf("wrong target %s", r.URL)
			w.WriteHeader(404)
			return
		}
		switch r.Method {
		case "GET":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"settings","namespace":"qa","uid":"original","resourceVersion":"10","labels":{"keep":"this"}},"data":{"color":"blue","keep":"this"}}`)
		case "PUT":
			w.WriteHeader(403)
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Status","status":"Failure","reason":"Forbidden","code":403}`)
		case "PATCH":
			var p struct {
				Metadata map[string]string
				Data     map[string]string
			}
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				t.Error(err)
			}
			if r.Header.Get("Content-Type") != "application/merge-patch+json" || len(p.Data) != 1 || p.Data["color"] != "green" || p.Metadata["resourceVersion"] != "10" {
				t.Errorf("bad patch %+v", p)
			}
			patchCount++
			w.WriteHeader(409)
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Status","status":"Failure","reason":"Conflict","code":409}`)
		default:
			t.Errorf("unexpected method %s", r.Method)
			w.WriteHeader(405)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	c, err := newClient(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	r := Builtin("configmaps")
	original, err := c.FetchManifest(ctx, r, "qa", "settings", "original")
	if err != nil {
		t.Fatal(err)
	}
	text, err := original.YAML()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.PrepareManifests(ctx, strings.Replace(text, "name: settings", "name: wrong", 1), "qa", r, &original); err == nil {
		t.Fatal("accepted another object")
	}
	docs, err := c.PrepareManifests(ctx, strings.Replace(text, "blue", "green", 1), "qa", r, &original)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.WriteManifest(ctx, docs[0], &original); !apierrors.IsConflict(err) || patchCount != 1 {
		t.Fatalf("patch conflict %v", err)
	}
}

func TestKubernetesManifestValidatesWholeBatchBeforeWriting(t *testing.T) {
	ctx := context.Background()
	c := new(Client)
	ns := "apiVersion: v1\nkind: Namespace\nmetadata: {name: test}\n"
	cm := "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: settings}\n"
	docs, err := c.PrepareManifests(ctx, "# empty\n---\n"+ns+"---\n"+cm, "qa", Builtin("pods"), nil)
	if err != nil || len(docs) != 2 || docs[0].Object.GetNamespace() != "" || docs[1].Object.GetNamespace() != "qa" {
		t.Fatalf("batch %v: %v", docs, err)
	}
	for _, bad := range []string{ns + "---\n" + ns, cm + "kind: Secret\n", cm + "---\nkind: Service\n", strings.Replace(ns, "{name: test}", "{name: test, namespace: qa}", 1), cm} {
		if _, err = c.PrepareManifests(ctx, bad, "", Builtin("pods"), nil); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
