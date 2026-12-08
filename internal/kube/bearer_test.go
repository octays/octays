package kube

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestBearerRequiresHTTPSAndPinsOrigin(t *testing.T) {
	for _, address := range []string{"", "http://api", "https://user:password@api", "https://api?token=x", "https://api/#fragment"} {
		if _, err := (BearerConfig{Server: address}).Connect("fixture"); err == nil {
			t.Fatal("accepted invalid endpoint")
		}
	}
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed cross-origin redirect") }))
	defer other.Close()
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer api.Close()
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	client, err := (BearerConfig{Server: api.URL, CAFile: path}).Connect("fixture")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Read(context.Background(), "default", "pods", "", ""); err == nil {
		t.Fatal("expected redirect refusal")
	}
}
