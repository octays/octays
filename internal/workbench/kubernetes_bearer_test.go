package workbench

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestKubernetesLocalConfigAndBearerConnections(t *testing.T) {
	dir := t.TempDir()
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	newAPI := func(expectedToken, name string) string {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if r.Header.Get("Authorization") == token || (token != expectedToken && !(name == "direct" && token == "rotated-file")) {
				t.Error("API server received the wrong credential")
				http.Error(w, "unauthorized", 401)
				return
			}
			if r.URL.Path != "/api/v1/namespaces/team/pods" {
				t.Errorf("unexpected request %s", r.URL.Path)
				http.NotFound(w, r)
				return
			}
			if token == "rotated-file" {
				w.WriteHeader(403)
				fmt.Fprint(w, `{"apiVersion":"v1","kind":"Status","reason":"Forbidden","code":403}`)
				return
			}
			fmt.Fprintf(w, `{"apiVersion":"v1","kind":"PodList","items":[{"metadata":{"name":%q}}]}`, name)
		}))
		t.Cleanup(server.Close)
		cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
		write(filepath.Join(dir, name+".pem"), string(cert))
		return server.URL
	}
	localURL := newAPI("from-local-config", "local")
	directURL := newAPI("direct-test-token", "direct")
	config := filepath.Join(dir, "config")
	write(filepath.Join(dir, "credential"), "from-local-config\n")
	write(config, fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster:\n    server: %s\n    certificate-authority: local.pem\nusers:\n- name: u\n  user:\n    tokenFile: credential\ncontexts:\n- name: shared\n  context:\n    cluster: c\n    user: u\n    namespace: team\ncurrent-context: shared\n", localURL))
	opts := testOptions(t)
	picker := config
	opts.OpenFiles = func(app.OpenFileOptions) ([]string, error) { return []string{picker}, nil }
	s := newTestState(t, opts)
	s.Click(hitKubernetes)
	s.Click(hitKubeAdd)
	s.Click(hitKubeOpen)
	s.Click(hitKubeImport)
	c := &s.kubernetes
	waitFor(t, s, func() bool { return c.importJob.done == nil && c.active != nil && c.active.listJob.done == nil })
	checkRow := func(k *kubeWorkspace, name string) {
		t.Helper()
		if k.listJob.err != nil || len(k.page.Rows) != 1 || k.page.Rows[0].Name != name {
			t.Fatalf("expected %s pod: %v %#v", name, k.listJob.err, k.page)
		}
	}
	local := c.active
	checkRow(local, "local")
	openForm := func() {
		s.Click(hitKubeAdd)
		c.addForm.method = 1
		f := c.addForm
		if f == nil || !f.token.Secure {
			t.Fatal("secure token form missing")
		}
		f.name.SetText("shared")
		f.server.SetText(directURL)
		f.namespace.SetText("team")
		picker = filepath.Join(dir, "direct.pem")
		s.Click(hitKubeCATrust)
	}
	openForm()
	c.addForm.token.SetText("direct-test-token")
	s.Click(hitKubeTokenSave)
	waitFor(t, s, func() bool { return c.active != local && c.active.listJob.done == nil })
	inline := c.active
	checkRow(inline, "direct")
	if !inline.profile.usesVault() || !excludedFromBackup(inline.profile.secretName()) {
		t.Fatal("missing local credential binding")
	}
	tokenFile := filepath.Join(dir, "rotating-token")
	write(tokenFile, "direct-test-token\n")
	openForm()
	picker = tokenFile
	s.Click(hitKubeTokenFile)
	s.Click(hitKubeTokenSave)
	waitFor(t, s, func() bool { return c.active != inline && c.active.listJob.done == nil })
	fromFile := c.active
	checkRow(fromFile, "direct")
	data, err := json.Marshal(c.profiles())
	if err != nil || bytes.Contains(data, []byte("direct-test-token")) || len(c.clusters) != 3 {
		t.Fatal("profile serialization or identity collision")
	}
	write(tokenFile, "rotated-file\n")
	s.Click(hitKubeList)
	waitFor(t, s, func() bool { return fromFile.listJob.done == nil })
	if !apierrors.IsForbidden(fromFile.listJob.err) {
		t.Fatalf("rotated token: %v", fromFile.listJob.err)
	}
	checkRow(inline, "direct")
	checkRow(local, "local")
	for _, file := range []string{config, filepath.Join(dir, "local.pem"), filepath.Join(dir, "credential")} {
		if err := os.Rename(file, file+".moved"); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s = newTestState(t, opts)
	s.Click(hitKubernetes)
	c = &s.kubernetes
	restoredLocal := c.find(local.id)
	if restoredLocal == nil {
		t.Fatal("local snapshot missing")
	}
	s.Click(hitKubeCluster.At(slices.Index(c.clusters, restoredLocal)))
	waitFor(t, s, func() bool { return restoredLocal.listJob.done == nil })
	checkRow(restoredLocal, "local")
	reloaded := c.find(inline.id)
	if reloaded == nil || len(c.clusters) != 3 {
		t.Fatal("credentials did not survive restart")
	}
	s.Click(hitKubeCluster.At(slices.Index(c.clusters, reloaded)))
	waitFor(t, s, func() bool { return reloaded.listJob.done == nil })
	checkRow(reloaded, "direct")
	s.Click(hitKubeRemove)
	if c.find(inline.id) != nil || c.find(local.id) == nil || c.find(fromFile.id) == nil {
		t.Fatal("removal affected another identity")
	}
	if _, found, err := s.secrets.vault.Get(inline.profile.secretName()); err != nil || found {
		t.Fatal("removed credential remains in vault")
	}
}

func TestKubernetesPickerCancellationPreservesSelection(t *testing.T) {
	opts := testOptions(t)
	opts.OpenFiles = func(app.OpenFileOptions) ([]string, error) { return nil, fmt.Errorf("picker: %w", app.ErrCanceled) }
	opts.SaveFile = func(app.SaveFileOptions) (string, error) { return "", app.ErrCanceled }
	s := newTestState(t, opts)
	s.Click(hitKubernetes)
	s.Click(hitKubeAdd)
	f := s.kubernetes.addForm
	f.paths = []string{"config"}
	f.tokenFile = "token"
	f.ca.SetText("ca.pem")
	for _, id := range []gfx.ID{hitKubeOpen, hitKubeCATrust, hitKubeTokenFile} {
		s.clickKubeAddDialog(id)
	}
	if f.err != "" || f.ca.value() != "ca.pem" || f.tokenFile != "token" || !slices.Equal(f.paths, []string{"config"}) {
		t.Fatal("cancel changed the form")
	}
	k := &kubeWorkspace{resource: "pods"}
	k.namespace.SetText("qa")
	k.name.SetText("worker")
	k.container.SetText("sidecar")
	k.filePath.SetText("/tmp/file")
	for _, upload := range []bool{true, false} {
		s.transferKubeFile(k, upload)
		if k.transferJob.err != nil || k.transferJob.done != nil {
			t.Fatal("cancel started or failed a transfer")
		}
	}
}

func TestKubernetesPastedConfigSurvivesRestart(t *testing.T) {
	opts := testOptions(t)
	s := newTestState(t, opts)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"apiVersion":"v1","kind":"PodList","items":[]}`)
	}))
	defer server.Close()
	s.Click(hitKubernetes)
	s.Click(hitKubeAdd)
	form := s.kubernetes.addForm
	form.source = 1
	s.Click(hitKubeImport)
	if form.err == "" {
		t.Fatal("accepted empty kubeconfig")
	}
	form.config.SetText(fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: lab\n  cluster: {server: %s}\ncontexts:\n- name: qa\n  context: {cluster: lab, user: u}\nusers:\n- name: u\n  user: {token: fixture-paste-token}\ncurrent-context: qa", server.URL))
	s.Click(hitKubeImport)
	waitFor(t, s, func() bool { return s.kubernetes.importJob.done == nil })
	k := s.kubernetes.active
	if k == nil || k.profile.InlineID == "" || len(k.profile.Snapshot) == 0 {
		t.Fatalf("missing pasted config: %s", form.err)
	}
	stateData, err := json.Marshal(s.kubernetes.profiles())
	if err != nil || bytes.Contains(stateData, []byte("fixture-paste-token")) {
		t.Fatal("profile stored cleartext credential")
	}
	id := k.id
	s.Close()
	s = newTestState(t, opts)
	p := s.kubernetes.find(id)
	if p == nil {
		t.Fatal("database did not restore pasted profile")
	}
	cfg, err := p.profile.loadConfig(s.secrets.vault)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := cfg.ContextConfig(p.profile.Context)
	if err != nil || raw.AuthInfos["u"].Token != "fixture-paste-token" {
		t.Fatalf("reload: %v", err)
	}
	copied := p.profile
	copied.Context = "another"
	if _, err := copied.loadConfig(s.secrets.vault); err == nil {
		t.Fatal("ciphertext accepted under another profile")
	}
}

func TestKubernetesEditConnectionAndRotateCredentials(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer test-") {
			http.Error(w, "unauthorized", 401)
			return
		}
		fmt.Fprintf(w, `{"apiVersion":"v1","kind":"PodList","items":[{"metadata":{"name":%q}}]}`, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer test-"))
	}))
	defer server.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	opts := testOptions(t)
	s := newTestState(t, opts)
	s.Click(hitKubernetes)
	s.Click(hitKubeAdd)
	f := s.kubernetes.addForm
	f.method = 1
	f.name.SetText("original")
	f.alias.SetText("Operations")
	f.server.SetText(server.URL)
	f.ca.SetText(ca)
	f.token.SetText("test-before")
	s.Click(hitKubeTokenSave)
	check := func(name string) {
		t.Helper()
		waitFor(t, s, func() bool {
			return s.kubernetes.active != nil && s.kubernetes.active.listJob.done == nil && s.kubernetes.importJob.done == nil
		})
		k := s.kubernetes.active
		if len(k.page.Rows) != 1 || k.page.Rows[0].Name != name || len(s.kubernetes.clusters) != 1 {
			t.Fatalf("unexpected rows %v (%v), form %v", k.page.Rows, k.listJob.err, s.modal)
		}
	}
	check("before")
	k := s.kubernetes.active
	id := k.id
	secret := k.profile.secretName()
	edit := func() *kubeAddForm {
		s.chooseKubeMenu(kubeMenu{cluster: k}, hitKubeEditConnection, "")
		if s.kubernetes.addForm == nil {
			t.Fatal("edit dialog missing")
		}
		return s.kubernetes.addForm
	}
	f = edit()
	if f.token.value() != "" || f.alias.value() != "Operations" || f.name.value() != "original" {
		t.Fatal("edit did not restore expected fields")
	}
	f.name.SetText("renamed")
	f.token.SetText("test-after")
	s.Click(hitKubeTokenSave)
	check("after")
	if _, found, err := s.secrets.vault.Get(secret); err != nil || found {
		t.Fatalf("stale profile can read rotated credentials: %v", err)
	}
	secret = k.profile.secretName()
	f = edit()
	f.alias.SetText("active")
	s.Click(hitKubeTokenSave)
	check("after")
	if k.id != id || k.profile.Context != "renamed" || k.profile.title() != "active" {
		t.Fatal("edit created a different profile")
	}
	f = edit()
	f.method = 0
	f.source = 1
	f.config.SetText(fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster: {server: %s, insecure-skip-tls-verify: true}\nusers:\n- name: u\n  user: {token: test-yaml}\ncontexts:\n- name: first\n  context: {cluster: c, user: u}\n- name: second\n  context: {cluster: c, user: u}\ncurrent-context: first\n", server.URL))
	s.Click(hitKubeImport)
	waitFor(t, s, func() bool { return s.kubernetes.importJob.done == nil })
	if f.review == nil || len(f.review.profiles) != 2 {
		t.Fatal("missing context selector")
	}
	for key, p := range f.review.profiles {
		if p.Context == "second" {
			f.contextID = key
		}
	}
	s.Click(hitKubeImport)
	check("yaml")
	if k.id != id || k.profile.Bearer != nil || k.profile.Context != "second" {
		t.Fatal("wrong replacement context")
	}
	if _, found, err := s.secrets.vault.Get(secret); err != nil || found {
		t.Fatalf("obsolete token retained: %v", err)
	}
	f = edit()
	if !strings.Contains(f.config.value(), "current-context: second") {
		t.Fatal("saved YAML not editable")
	}
	f.alias.SetText("discard")
	s.Click(hitKubeTokenCancel)
	s.Close()
	s = newTestState(t, opts)
	s.Click(hitKubernetes)
	check("yaml")
	if s.kubernetes.active.id != id || s.kubernetes.active.profile.title() != "active" {
		t.Fatal("connection was lost on restart")
	}
}
