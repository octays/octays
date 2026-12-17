package workbench

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/vivaui/viva/gfx"
	"octays/internal/s3"
)

// A small in-process S3-compatible service for the page's tests. Signing is
// checked by the s3 package's own tests against an independent verifier; here
// only the page's wiring is under test, so the fake accepts any credentials
// and answers the requests the page makes.
type storageFake struct {
	mu      sync.Mutex
	buckets map[string]map[string][]byte
	deleted int
}

func newStorageFake(t *testing.T) (*httptest.Server, *storageFake) {
	t.Helper()
	fake := &storageFake{buckets: map[string]map[string][]byte{
		"logs": {"app.log": []byte("hello"), "old/2025.log": []byte("old")},
		"data": {"weights.bin": []byte{9, 9}},
	}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		w.Header().Set("Content-Type", "application/xml")
		path := strings.TrimPrefix(r.URL.Path, "/")
		bucket, key, _ := strings.Cut(path, "/")
		query := r.URL.Query()
		switch {
		case bucket == "":
			fmt.Fprint(w, `<?xml version="1.0"?><ListAllMyBucketsResult><Buckets>`)
			for name := range fake.buckets {
				fmt.Fprintf(w, `<Bucket><Name>%s</Name><CreationDate>2026-01-02T03:04:05Z</CreationDate></Bucket>`, name)
			}
			fmt.Fprint(w, `</Buckets></ListAllMyBucketsResult>`)
		case query.Get("list-type") == "2":
			objects, ok := fake.buckets[bucket]
			if !ok {
				w.WriteHeader(404)
				return
			}
			prefix := query.Get("prefix")
			fmt.Fprint(w, `<?xml version="1.0"?><ListBucketResult>`)
			seen := map[string]bool{}
			for name := range objects {
				if !strings.HasPrefix(name, prefix) {
					continue
				}
				rest := name[len(prefix):]
				if at := strings.Index(rest, "/"); at >= 0 {
					folder := prefix + rest[:at+1]
					if !seen[folder] {
						seen[folder] = true
						fmt.Fprintf(w, `<CommonPrefixes><Prefix>%s</Prefix></CommonPrefixes>`, folder)
					}
					continue
				}
				fmt.Fprintf(w, `<Contents><Key>%s</Key><Size>%d</Size><LastModified>2026-01-02T03:04:05Z</LastModified><ETag>&quot;etag-%s&quot;</ETag><StorageClass>STANDARD</StorageClass></Contents>`, name, len(objects[name]), name)
			}
			fmt.Fprint(w, `</ListBucketResult>`)
		case query.Has("delete"):
			fake.deleted++
			fake.buckets[bucket] = map[string][]byte{}
			fmt.Fprint(w, `<?xml version="1.0"?><DeleteResult></DeleteResult>`)
		case r.Method == http.MethodPut:
			if fake.buckets[bucket] == nil {
				fake.buckets[bucket] = map[string][]byte{}
			}
			fake.buckets[bucket][key] = []byte{}
			fmt.Fprint(w, `<?xml version="1.0"?><PutObjectResult></PutObjectResult>`)
		case r.Method == http.MethodGet:
			fmt.Fprint(w, `contents`)
		}
	}))
	t.Cleanup(server.Close)
	return server, fake
}

// storageTestState is a state whose storage page talks to the fake.
func storageTestState(t *testing.T, server *httptest.Server) *State {
	t.Helper()
	state := newTestState(t, testOptions(t))
	return state
}

// storageAccountSaved adds an account through the editor, as a save does.
func storageAccountSaved(t *testing.T, state *State, name, endpoint string) {
	t.Helper()
	state.openStorageEditor(0)
	editor := state.storage.editor
	if editor == nil {
		t.Fatal("the editor did not open")
	}
	editor.name.editor.Insert(name)
	editor.endpoint.editor.Insert(endpoint)
	editor.region.editor.Insert("us-east-1")
	editor.accessKey.editor.Insert("AKIATEST")
	editor.secret.editor.Insert("secret-secret-secret")
	state.saveStorageEditor()
}

func TestTheStoragePageConnectsBrowsesAndDeletes(t *testing.T) {
	server, fake := newStorageFake(t)
	state := storageTestState(t, server)

	storageAccountSaved(t, state, "lab", server.URL)
	if len(state.storage.accounts) != 1 || state.storage.accounts[0].Name != "lab" {
		t.Fatalf("accounts: %+v", state.storage.accounts)
	}
	if secret, ok, _ := state.secrets.vault.Get(storageSecretName(state.storage.accounts[0].ID)); !ok || secret != "secret-secret-secret" {
		t.Fatalf("the secret is not in the vault: %q %v", secret, ok)
	}
	waitFor(t, state, func() bool { return !state.storage.connecting && len(state.storage.buckets) > 0 })
	if len(state.storage.buckets) != 2 {
		t.Fatalf("buckets: %+v", state.storage.buckets)
	}

	// Open the logs bucket; its listing groups the folder and the object.
	logs := 0
	for index, bucket := range state.storage.buckets {
		if bucket.Name == "logs" {
			logs = index
		}
	}
	state.clickStoragePage(hitStorageBucket.At(logs))
	waitFor(t, state, func() bool { return !state.storage.listing })
	if state.storage.bucket == "" {
		t.Fatal("no bucket was selected")
	}
	if len(state.storage.objects.Prefixes) != 1 || len(state.storage.objects.Objects) != 1 {
		t.Fatalf("listing: prefixes=%q objects=%+v", state.storage.objects.Prefixes, state.storage.objects.Objects)
	}

	// Enter the folder.
	state.clickStoragePage(hitStoragePrefix.At(0))
	waitFor(t, state, func() bool { return !state.storage.listing && len(state.storage.objects.Objects) == 1 })
	if state.storage.prefix != "old/" {
		t.Fatalf("prefix = %q", state.storage.prefix)
	}
	// Up twice: out of the folder, then out of the bucket.
	state.storageUp()
	waitFor(t, state, func() bool { return !state.storage.listing })
	state.storageUp()
	waitFor(t, state, func() bool { return !state.storage.connecting && len(state.storage.buckets) > 0 })
	if state.storage.bucket != "" || state.storage.prefix != "" {
		t.Fatalf("up left bucket=%q prefix=%q", state.storage.bucket, state.storage.prefix)
	}

	// Delete the selected object of the logs bucket.
	state.clickStoragePage(hitStorageBucket.At(logs))
	waitFor(t, state, func() bool { return !state.storage.listing })
	state.clickStoragePage(hitStorageObject.At(0))
	if state.storage.object == "" {
		t.Fatal("no object was selected")
	}
	state.storageDeleteObject()
	if state.modal != modalForm {
		t.Fatal("the delete did not ask")
	}
	state.submitForm()
	waitFor(t, state, func() bool { return fake.deleteCount() > 0 })
}

func TestTheStoragePageKeepsAccountsAcrossRestart(t *testing.T) {
	server, _ := newStorageFake(t)
	state := storageTestState(t, server)
	storageAccountSaved(t, state, "keep", server.URL)
	waitFor(t, state, func() bool { return !state.storage.connecting && len(state.storage.buckets) > 0 })
	state.save()

	again := newTestState(t, state.options)
	if len(again.storage.accounts) != 1 || again.storage.accounts[0].Name != "keep" {
		t.Fatalf("restored accounts: %+v", again.storage.accounts)
	}
	if secret, ok, _ := again.secrets.vault.Get(storageSecretName(again.storage.accounts[0].ID)); !ok || secret != "secret-secret-secret" {
		t.Fatal("the secret did not survive with the account")
	}
}

func TestDeletingAStorageAccountRemovesItAndItsSecret(t *testing.T) {
	server, _ := newStorageFake(t)
	state := storageTestState(t, server)
	storageAccountSaved(t, state, "gone", server.URL)
	id := state.storage.accounts[0].ID
	waitFor(t, state, func() bool { return !state.storage.connecting })

	state.storage.deleting = id
	state.deleteStorageAccount(id)
	if len(state.storage.accounts) != 0 || state.storage.selected != 0 {
		t.Fatalf("accounts: %+v selected=%d", state.storage.accounts, state.storage.selected)
	}
	if _, ok, _ := state.secrets.vault.Get(storageSecretName(id)); ok {
		t.Fatal("the secret outlived its account")
	}
}

func TestTheStorageEditorAsksForWhatItNeeds(t *testing.T) {
	server, _ := newStorageFake(t)
	state := storageTestState(t, server)

	state.openStorageEditor(0)
	state.saveStorageEditor()
	if editor := state.storage.editor; editor == nil || editor.error != state.messages.Storage.NameRequired {
		t.Fatalf("an empty editor saved: %+v", editor)
	}
	// A preset fills the endpoint and the addressing style.
	state.openStorageEditor(0)
	state.clickStoragePage(hitStoragePreset.At(3)) // MinIO
	editor := state.storage.editor
	if editor.endpoint.editor.String() != "http://127.0.0.1:9000" || !editor.pathStyle {
		t.Fatalf("the preset filled endpoint=%q pathStyle=%v", editor.endpoint.editor.String(), editor.pathStyle)
	}
}

func (fake *storageFake) bucketName() string {
	for name := range fake.buckets {
		return name
	}
	return ""
}

func (fake *storageFake) deleteCount() int {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return fake.deleted
}

// A secondary press on an account row opens the row's context menu, whose
// edit and delete items go where the buttons went.
func TestAnAccountRowOpensItsContextMenu(t *testing.T) {
	server, _ := newStorageFake(t)
	state := storageTestState(t, server)
	storageAccountSaved(t, state, "menu", server.URL)
	id := state.storage.accounts[0].ID

	state.setActiveSection(sectionStorage)
	result := pointer(state, gfx.PointerEvent{
		Kind: gfx.PointerDown, Button: gfx.PointerButtonSecondary, Target: hitStorageAccount.At(0), X: 40, Y: 90,
	})
	if !result.Handled || !state.storage.accountMenu.open || state.storage.accountMenu.account != id {
		t.Fatalf("the row's menu did not open: handled=%v menu=%+v", result.Handled, state.storage.accountMenu)
	}
	// The menu's edit item opens the editor on that account.
	state.clickStoragePage(hitStorageEdit)
	if state.storage.editor == nil || state.storage.editor.account != id {
		t.Fatal("the menu's edit did not open the account's editor")
	}
	// The menu's delete item asks before removing the account.
	state.storage.editor = nil
	state.clickStoragePage(hitStorageDelete)
	if state.storage.deleting != id || state.modal != modalForm {
		t.Fatalf("the menu's delete did not ask: deleting=%d modal=%v", state.storage.deleting, state.modal)
	}
	state.submitForm()
	if len(state.storage.accounts) != 0 {
		t.Fatal("the confirmed delete left the account")
	}
}

func TestStorageEditorFieldsFitAboveFooter(t *testing.T) {
	for _, mode := range []string{"new", "edit"} {
		t.Run(mode, func(t *testing.T) {
			state := newTestState(t, freshOptions(t))
			state.setActiveSection(sectionStorage)
			if mode == "edit" {
				state.storage.accounts = []storageAccount{{ID: 1, Name: "example"}}
			}
			state.openStorageEditor(1)
			if mode == "edit" {
				state.storage.editor.secretHad = true
				state.storage.editor.testResult = state.messages.Storage.Failure
			}
			driver := paneDriver(t, state, gfx.Size{Width: 1150, Height: 800})
			bottom := func(id gfx.ID) float32 {
				r := hitOf(t, driver, id).Bounds
				return r.Y + r.Height
			}
			prev := bottom(hitStoragePreset.At(0))
			for i := 0; i < 5; i++ {
				r := hitOf(t, driver, hitStorageField.At(i)).Bounds
				if r.Y <= prev || r.Height <= 0 {
					t.Fatalf("field %d at %+v overlaps previous row ending at %v", i, r, prev)
				}
				prev = r.Y + r.Height
			}
			footer := hitOf(t, driver, hitStorageSave).Bounds
			for i := 0; i < 2; i++ {
				r := hitOf(t, driver, hitStorageToggle.At(i)).Bounds
				if r.Y < prev || r.Y+r.Height > footer.Y {
					t.Fatalf("option %d at %+v outside space between secret and footer [%v, %v]", i, r, prev, footer.Y)
				}
			}
		})
	}
}

// The editor is a dialog: opening it owns the modal, its Test answers in the
// dialog, and saving closes it.
func TestTheStorageEditorIsADialog(t *testing.T) {
	server, _ := newStorageFake(t)
	state := storageTestState(t, server)
	state.setActiveSection(sectionStorage)

	state.clickStoragePage(hitStorageAdd)
	if state.modal != modalStorageEditor || state.storage.editor == nil {
		t.Fatalf("opening the editor did not own the modal: %v", state.modal)
	}
	// A preset fills the form, as the inline editor did.
	state.clickStorageDialog(hitStoragePreset.At(3))
	if state.storage.editor.endpoint.editor.String() != "http://127.0.0.1:9000" {
		t.Fatal("the preset did not fill the dialog")
	}
	// The dialog's Test runs the form's own values and answers in place.
	state.storage.editor.endpoint.editor.Insert("") // the preset's endpoint is cleared
	state.clickStorageDialog(hitStorageTest)
	if !state.storage.editor.testFailed {
		t.Fatalf("a test without an endpoint was not told: %q", state.storage.editor.testResult)
	}
	// Cancel leaves nothing open.
	state.clickStorageDialog(hitStorageCancel)
	if state.modal != modalNone || state.storage.editor != nil {
		t.Fatalf("cancel left the dialog up: %v", state.modal)
	}
	// Save closes the modal and connects the account.
	state.clickStoragePage(hitStorageAdd)
	editor := state.storage.editor
	editor.name.editor.Insert("dialog")
	editor.endpoint.editor.Insert(server.URL)
	editor.accessKey.editor.Insert("AKIAE2E")
	editor.secret.editor.Insert("e2e-secret-key-123")
	state.clickStorageDialog(hitStorageSave)
	if state.modal != modalNone {
		t.Fatal("saving left the dialog up")
	}
	waitFor(t, state, func() bool { return !state.storage.connecting && len(state.storage.buckets) > 0 })
}

// A secondary press on a file or folder row opens its context menu; the
// details item shows what the listing knows of the row.
func TestObjectRowsOpenTheirContextMenuAndDetails(t *testing.T) {
	server, _ := newStorageFake(t)
	state := storageTestState(t, server)
	storageAccountSaved(t, state, "rows", server.URL)
	waitFor(t, state, func() bool { return !state.storage.connecting && len(state.storage.buckets) > 0 })
	logs := 0
	for index, bucket := range state.storage.buckets {
		if bucket.Name == "logs" {
			logs = index
		}
	}
	state.setActiveSection(sectionStorage)
	state.clickStoragePage(hitStorageBucket.At(logs))
	waitFor(t, state, func() bool { return !state.storage.listing })

	// The file's menu opens and selects the row.
	result := pointer(state, gfx.PointerEvent{
		Kind: gfx.PointerDown, Button: gfx.PointerButtonSecondary, Target: hitStorageObject.At(0), X: 300, Y: 200,
	})
	if !result.Handled || !state.storage.objectMenu.open || state.storage.objectMenu.folder {
		t.Fatalf("the file's menu did not open: %+v", state.storage.objectMenu)
	}
	if state.storage.object != state.storage.objects.Objects[0].Key {
		t.Fatal("the right-click did not select the row")
	}
	// Details shows the listing's metadata of it.
	key := state.storage.objects.Objects[0].Key
	state.clickStoragePage(hitStorageDetails)
	if state.modal != modalStorageDetails || state.storage.details == nil || state.storage.details.key != key {
		t.Fatalf("details did not open on the file: %+v", state.storage.details)
	}
	if state.storage.details.etag == "" || state.storage.details.size == 0 {
		t.Fatalf("details lost the listing's metadata: %+v", state.storage.details)
	}
	state.clickStorageDetails(hitStorageMenuDismiss)
	if state.modal != modalNone {
		t.Fatal("the details dialog did not close")
	}

	// The folder's menu opens too, and offers no download.
	result = pointer(state, gfx.PointerEvent{
		Kind: gfx.PointerDown, Button: gfx.PointerButtonSecondary, Target: hitStoragePrefix.At(0), X: 300, Y: 160,
	})
	if !result.Handled || !state.storage.objectMenu.open || !state.storage.objectMenu.folder {
		t.Fatalf("the folder's menu did not open: %+v", state.storage.objectMenu)
	}
	state.clickStoragePage(hitStorageDetails)
	if state.storage.details == nil || !state.storage.details.folder || state.storage.details.key != "old/" {
		t.Fatalf("the folder's details: %+v", state.storage.details)
	}
}

func TestCatalogRowsRevealTruncatedNamesOnHover(t *testing.T) {
	for _, row := range []struct {
		name string
		id   gfx.ID
	}{
		{"cluster", hitKubeCluster.At(0)},
		{"account", hitStorageAccount.At(0)},
		{"bucket", hitStorageBucket.At(0)},
		{"folder", hitStoragePrefix.At(0)},
		{"object", hitStorageObject.At(0)},
	} {
		t.Run(row.name, func(t *testing.T) {
			state := newTestState(t, freshOptions(t))
			name := row.name + "-" + strings.Repeat("long-name-", 15)
			if row.name == "cluster" {
				state.setActiveSection(sectionKubernetes)
				state.kubernetes.clusters = []*kubeWorkspace{{profile: savedKubeProfile{Context: name}}}
			} else {
				state.setActiveSection(sectionStorage)
				state.storage.accounts = []storageAccount{{ID: 1, Name: name}}
				state.storage.buckets = []s3.Bucket{{Name: name}}
				if row.name == "folder" || row.name == "object" {
					state.storage.bucket = "bucket"
					state.storage.objects = s3.ObjectPage{Prefixes: []string{name + "/"}, Objects: []s3.Object{{Key: name}}}
				}
			}
			driver := paneDriver(t, state, gfx.Size{Width: 1150, Height: 800})
			rowBounds := hitOf(t, driver, row.id).Bounds
			for _, label := range driver.Snapshot().Texts {
				if !strings.HasPrefix(label.Value, row.name+"-") || !pointInRect(label.Bounds.X+1, label.Bounds.Y+1, rowBounds) {
					continue
				}
				if err := driver.Move(label.Bounds.X+2, label.Bounds.Y+label.Bounds.Height/2); err != nil {
					t.Fatal(err)
				}
				if got := state.windowPage().HoveredText().Text; got != name {
					t.Fatalf("hovering %q in %+v produced %q, want %q", label.Value, rowBounds, got, name)
				}
				if driver.Snapshot().Hovered != row.id {
					t.Fatal("tooltip intercepted row input")
				}
				return
			}
			t.Fatalf("missing %s name in row %+v", row.name, rowBounds)
		})
	}
}
