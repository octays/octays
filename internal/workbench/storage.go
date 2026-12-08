package workbench

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"octays/internal/s3"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
)

// Object storage: S3-compatible accounts of the user's, listed on their own
// sidebar page the way hosts are. An account is one access key on one endpoint
// (Amazon S3, Aliyun OSS, Tencent COS, MinIO or any compatible service); its
// secret lives in the vault. The page browses the account's buckets and their
// objects, and uploads, downloads, deletes and shares a link, as the file
// panel does for a server. Every request runs off the window thread and
// reports back through storage.results, which Wake drains; a result of a
// listing the page has already left is dropped by its revision.

// storageHits is the place of the controls this file paints.
var storageHits = tree.Feature("storage")

var (
	hitStorageAdd         = tree.ID(storageHits, "add")
	hitStorageEdit        = tree.ID(storageHits, "edit")
	hitStorageDelete      = tree.ID(storageHits, "delete")
	hitStorageSave        = tree.ID(storageHits, "save")
	hitStorageCancel      = tree.ID(storageHits, "cancel")
	hitStorageTest        = tree.ID(storageHits, "test")
	hitStorageUp          = tree.ID(storageHits, "up")
	hitStorageUpload      = tree.ID(storageHits, "upload")
	hitStorageDownload    = tree.ID(storageHits, "download")
	hitStorageRemove      = tree.ID(storageHits, "remove")
	hitStorageLink        = tree.ID(storageHits, "link")
	hitStorageFolder      = tree.ID(storageHits, "folder")
	hitStorageDetails     = tree.ID(storageHits, "details")
	hitStorageMenuDismiss = tree.ID(storageHits, "menu-dismiss")

	hitStorageAccount = tree.Sub(storageHits, tree.Name("account"))
	hitStorageBucket  = tree.Sub(storageHits, tree.Name("bucket"))
	hitStoragePrefix  = tree.Sub(storageHits, tree.Name("prefix"))
	hitStorageObject  = tree.Sub(storageHits, tree.Name("object"))
	hitStoragePreset  = tree.Sub(storageHits, tree.Name("preset"))
)

// storageFieldID names one editor field, so tests can type into it.
var hitStorageField = tree.Sub(storageHits, tree.Name("field"))

// hitStorageToggle names the editor's two switches: the addressing style and
// the insecure-HTTP consent.
var hitStorageToggle = tree.Sub(storageHits, tree.Name("toggle"))

// storageProvider is one of the presets the editor offers: what it fills in
// for an endpoint, a region and the addressing style, so only the keys are
// left to type. The empty provider keeps what was typed, for any other
// S3-compatible service.
type storageProvider struct {
	id        string
	endpoint  string
	region    string
	pathStyle bool
}

var storageProviders = []storageProvider{
	{"s3", "https://s3.amazonaws.com", "us-east-1", false},
	{"aliyun", "https://oss-cn-hangzhou.aliyuncs.com", "cn-hangzhou", false},
	{"tencent", "https://cos.ap-guangzhou.myqcloud.com", "ap-guangzhou", true},
	{"minio", "http://127.0.0.1:9000", "us-east-1", true},
	{"", "", "", true},
}

// storageAccount is one saved account. The secret is in the vault under
// storageSecretName; everything else travels with the state file.
type storageAccount struct {
	ID                uint32
	Name              string
	Provider          string
	Endpoint          string
	Region            string
	AccessKey         string
	PathStyle         bool
	AllowInsecureHTTP bool
}

// storageSecretName is where an account's secret access key is kept.
func storageSecretName(id uint32) string { return "storage:" + strconv.FormatUint(uint64(id), 10) }

// storageOp says which request a worker finished.
type storageOp uint8

const (
	storageConnectOp storageOp = iota
	storageListOp
	storageDeleteOp
	storageLinkOp
	storageUploadOp
	storageDownloadOp
	storageFolderOp
	storageTestOp
)

// storageResult is one finished request, applied on the window thread by
// pumpStorageResults. The revision it left with drops it when the page has
// asked for anything newer.
type storageResult struct {
	op       storageOp
	account  uint32
	revision uint64
	err      error
	buckets  []s3.Bucket
	objects  s3.ObjectPage
	link     string
	saved    string
	shared   int
}

// storageField is one editor input: the editor the paint binds, kept between
// paints, and whether the binding already happened.
type storageField struct {
	editor text.Editor
	field  ui.Field
	row    ui.FormFieldState
	bound  bool
}

// storageEditor is the account form on the page. account names the account it
// edits by id; a new one keeps the id it will be saved under.
type storageEditor struct {
	account   uint32
	provider  int
	pathStyle bool
	insecure  bool
	secretHad bool // the vault holds a secret; the field starts empty
	name      storageField
	endpoint  storageField
	region    storageField
	accessKey storageField
	secret    storageField
	error     string
	// testResult says what the dialog's Test button answered; testFailed
	// colors it.
	testResult string
	testFailed bool
}

// storageUI is the page's whole state, used only on the window thread.
type storageUI struct {
	accounts []storageAccount
	// selected is the account the page works on, by id; zero means none.
	selected uint32
	// client is the live connection of the selected account, nil while none.
	client *s3.Client
	// connecting, listing and uploading say a worker is out, so the page says
	// so instead of offering a second click.
	connecting, listing, uploading bool
	buckets                        []s3.Bucket
	// bucket is the bucket being browsed; "" shows the bucket list.
	bucket  string
	prefix  string
	objects s3.ObjectPage
	// object is the selected object key; prefixRow the selected folder.
	object, prefixRow string
	editor            *storageEditor
	// folder is the new-folder input of the browser's toolbar.
	folder storageField
	// objectMenu is the right-click menu of a file or folder row; details is
	// the object whose dialog of the same name is open.
	objectMenu  storageObjectMenu
	details     *storageDetails
	deleting    uint32
	accountMenu storageAccountMenu
	results     chan storageResult
	// revision drops results of listings the page has left behind.
	revision uint64
	// transport is what a test puts under the client; nil uses the default.
	transport http.RoundTripper
}

// storageObjectMenu is the right-click menu of a file or folder row.
type storageObjectMenu struct {
	open   bool
	folder bool // the row is a prefix, not an object
	key    string
	at     gfx.Point
}

// storageDetails is what the details dialog shows: the row it was opened on.
type storageDetails struct {
	key          string
	folder       bool
	size         int64
	modified     time.Time
	etag         string
	storageClass string
}

// openStorageObjectMenuOn opens a row's context menu on its secondary press,
// selecting the row the way the left click does, so the menu's actions and
// the toolbar's agree on what they act on.
func (state *State) openStorageObjectMenuOn(canvas *gfx.Canvas, id gfx.ID, folder bool, key string) {
	event, ok := canvas.PointerOn(id)
	if !ok || event.Kind != gfx.PointerDown || event.Button != gfx.PointerButtonSecondary ||
		state.modal != modalNone || state.activeSection != sectionStorage {
		return
	}
	storage := &state.storage
	if folder {
		storage.prefixRow, storage.object = key, ""
	} else {
		storage.object, storage.prefixRow = key, ""
	}
	storage.objectMenu = storageObjectMenu{open: true, folder: folder, key: key, at: gfx.Point{X: event.X, Y: event.Y}}
	canvas.Consume()
}

// openStorageDetails shows the details dialog of a file or folder row.
func (state *State) openStorageDetails(folder bool, key string) {
	storage := &state.storage
	details := &storageDetails{key: key, folder: folder}
	if !folder {
		for _, object := range storage.objects.Objects {
			if object.Key == key {
				details.size, details.modified = object.Size, object.LastModified
				details.etag, details.storageClass = object.ETag, object.StorageClass
				break
			}
		}
	}
	storage.details = details
	state.modal = modalStorageDetails
}

// clickStorageDetails closes the details dialog; it has no other control.
func (state *State) clickStorageDetails(id gfx.ID) {
	_ = id
	state.storage.details = nil
	state.closeModal()
}

// storageAccountMenu is the right-click menu of an account row.
type storageAccountMenu struct {
	open    bool
	account uint32
	at      gfx.Point
}

// openStorageAccountMenuOn opens the account's context menu on the row's
// secondary press, as the snippets tree does for its folders.
func (state *State) openStorageAccountMenuOn(canvas *gfx.Canvas, id gfx.ID, account uint32) {
	event, ok := canvas.PointerOn(id)
	if !ok || event.Kind != gfx.PointerDown || event.Button != gfx.PointerButtonSecondary ||
		state.modal != modalNone || state.activeSection != sectionStorage {
		return
	}
	state.storage.accountMenu = storageAccountMenu{open: true, account: account, at: gfx.Point{X: event.X, Y: event.Y}}
	canvas.Consume()
}

// storageAccountByID is the account with the id.
func (storage *storageUI) accountByID(id uint32) (storageAccount, bool) {
	for _, account := range storage.accounts {
		if account.ID == id {
			return account, true
		}
	}
	return storageAccount{}, false
}

// clickStoragePage runs the page's own clicks. It reports whether the id was
// one of its controls.
func (state *State) clickStoragePage(id gfx.ID) bool {
	if !tree.Within(id.Scope(), storageHits) {
		return false
	}
	m := state.messages.Storage
	storage := &state.storage
	switch id {
	case hitStorageAdd:
		state.openStorageEditor(0)
	case hitStorageSave:
		state.saveStorageEditor()
	case hitStorageUp:
		state.storageUp()
	case hitStorageUpload:
		state.storageUpload()
	case hitStorageDownload:
		state.storageDownload()
	case hitStorageRemove:
		state.storageDeleteObject()
	case hitStorageLink:
		state.storageShareLink()
	case hitStorageDetails:
		menu := storage.objectMenu
		state.openStorageDetails(menu.folder, menu.key)
	case hitStorageMenuDismiss:
		storage.accountMenu.open = false
	case hitStorageFolder:
		state.storageMakeFolder(storage.folder.editor.String())
		storage.folder.editor = text.Editor{}
	default:
		if index, ok := id.In(hitStorageAccount); ok {
			if index < len(storage.accounts) {
				storage.selected = storage.accounts[index].ID
				state.connectStorage()
			}
			return true
		}
		if index, ok := id.In(hitStorageBucket); ok {
			if index < len(storage.buckets) {
				storage.bucket = storage.buckets[index].Name
				storage.prefix = ""
				state.listStorage()
			}
			return true
		}
		if index, ok := id.In(hitStoragePrefix); ok {
			if index < len(storage.objects.Prefixes) {
				storage.prefix = storage.objects.Prefixes[index]
				state.listStorage()
			}
			return true
		}
		if index, ok := id.In(hitStorageObject); ok {
			if index < len(storage.objects.Objects) {
				storage.object = storage.objects.Objects[index].Key
				storage.prefixRow = ""
			}
			return true
		}
		if index, ok := id.In(hitStorageToggle); ok && storage.editor != nil {
			switch index {
			case 0:
				storage.editor.pathStyle = !storage.editor.pathStyle
			case 1:
				storage.editor.insecure = !storage.editor.insecure
			}
			return true
		}
		if index, ok := id.In(hitStoragePreset); ok && storage.editor != nil {
			if index < len(storageProviders) {
				preset := storageProviders[index]
				storage.editor.provider = index
				storage.editor.endpoint.editor = text.Editor{}
				storage.editor.endpoint.editor.Insert(preset.endpoint)
				storage.editor.region.editor = text.Editor{}
				storage.editor.region.editor.Insert(preset.region)
				storage.editor.pathStyle = preset.pathStyle
			}
			return true
		}
		if id == hitStorageEdit {
			state.openStorageEditor(storage.selected)
			return true
		}
		if id == hitStorageDelete {
			if account, ok := storage.accountByID(storage.selected); ok {
				storage.deleting = account.ID
				state.openForm(formDialog{
					title:       m.DeleteTitle,
					description: fmt.Sprintf(m.DeleteBodyFmt, account.Name),
					submit:      m.DeleteConfirm,
					danger:      true,
					run: func(*State, *formDialog) string {
						state.deleteStorageAccount(state.storage.deleting)
						return ""
					},
				})
			}
			return true
		}
		return false
	}
	return true
}

// openStorageEditor fills the editor from the account, or blank for a new one.
func (state *State) openStorageEditor(id uint32) {
	account, ok := state.storage.accountByID(id)
	if !ok {
		account = storageAccount{ID: state.nextStorageID(), PathStyle: true}
	}
	editor := &storageEditor{account: account.ID, pathStyle: account.PathStyle, insecure: account.AllowInsecureHTTP}
	editor.name.editor.Insert(account.Name)
	editor.endpoint.editor.Insert(account.Endpoint)
	editor.region.editor.Insert(account.Region)
	editor.accessKey.editor.Insert(account.AccessKey)
	editor.provider = slices.IndexFunc(storageProviders, func(preset storageProvider) bool { return preset.id == account.Provider })
	if editor.provider < 0 {
		editor.provider = len(storageProviders) - 1
	}
	if secret, ok, err := state.secrets.vault.Get(storageSecretName(account.ID)); err == nil && ok && secret != "" {
		editor.secretHad = true
	}
	state.storage.editor = editor
	state.modal = modalStorageEditor
}

// clickStorageDialog runs the editor dialog's own clicks while it is the
// modal: the same controls the page showed inline, in the dialog now.
func (state *State) clickStorageDialog(id gfx.ID) {
	switch id {
	case hitStorageCancel:
		state.storage.editor = nil
		state.closeModal()
	case hitStorageSave:
		state.saveStorageEditor()
	case hitStorageTest:
		state.testStorageEditor()
	default:
		state.clickStoragePage(id)
	}
}

// testStorageEditor tries the form's own values, the way the host form's Test
// Connection does: the endpoint, region and keys as typed, the secret as
// typed or as the vault holds it for the account being edited. The answer
// lands in the dialog, whatever account the page has selected.
func (state *State) testStorageEditor() {
	editor := state.storage.editor
	m := state.messages.Storage
	if editor == nil || state.storage.connecting {
		return
	}
	endpoint := strings.TrimSpace(editor.endpoint.editor.String())
	accessKey := strings.TrimSpace(editor.accessKey.editor.String())
	secret := editor.secret.editor.String()
	if secret == "" && editor.secretHad {
		if held, ok, _ := state.secrets.vault.Get(storageSecretName(editor.account)); ok {
			secret = held
		}
	}
	switch {
	case endpoint == "":
		editor.testResult, editor.testFailed = m.EndpointRequired, true
		return
	case accessKey == "":
		editor.testResult, editor.testFailed = m.AccessKeyRequired, true
		return
	case secret == "":
		editor.testResult, editor.testFailed = m.SecretRequired, true
		return
	}
	client, err := s3.NewAccount(s3.Config{
		Endpoint: endpoint, Region: strings.TrimSpace(editor.region.editor.String()),
		AccessKey: accessKey, Secret: secret, PathStyle: editor.pathStyle, AllowInsecureHTTP: editor.insecure,
	}, nil)
	if err != nil {
		editor.testResult, editor.testFailed = err.Error(), true
		return
	}
	editor.testResult, editor.testFailed = m.Connecting, false
	state.storage.revision++
	name := strings.TrimSpace(editor.name.editor.String())
	account, revision := editor.account, state.storage.revision
	state.storageGo(account, client, revision, storageTestOp, func(ctx context.Context, client *s3.Client) (storageResult, error) {
		buckets, err := client.ListBuckets(ctx)
		return storageResult{buckets: buckets, shared: len(buckets), saved: name}, err
	})
}

// nextStorageID mints an id no saved account uses.
func (state *State) nextStorageID() uint32 {
	var next uint32 = 1
	for _, account := range state.storage.accounts {
		if account.ID >= next {
			next = account.ID + 1
		}
	}
	return next
}

// saveStorageEditor writes the editor's account and its secret, then connects.
func (state *State) saveStorageEditor() {
	editor := state.storage.editor
	if editor == nil {
		return
	}
	m := state.messages.Storage
	account := storageAccount{
		ID: editor.account, Provider: storageProviders[editor.provider].id,
		Endpoint:  strings.TrimSpace(editor.endpoint.editor.String()),
		Region:    strings.TrimSpace(editor.region.editor.String()),
		AccessKey: strings.TrimSpace(editor.accessKey.editor.String()),
		PathStyle: editor.pathStyle, AllowInsecureHTTP: editor.insecure,
	}
	account.Name = strings.TrimSpace(editor.name.editor.String())
	switch {
	case account.Name == "":
		editor.error = m.NameRequired
		return
	case account.Endpoint == "":
		editor.error = m.EndpointRequired
		return
	case account.AccessKey == "":
		editor.error = m.AccessKeyRequired
		return
	}
	if secret := editor.secret.editor.String(); secret != "" {
		if err := state.secrets.vault.Set(storageSecretName(account.ID), secret); err != nil {
			editor.error = err.Error()
			return
		}
	} else if !editor.secretHad {
		editor.error = m.SecretRequired
		return
	}
	accounts := state.storage.accounts
	at := slices.IndexFunc(accounts, func(other storageAccount) bool { return other.ID == account.ID })
	if at >= 0 {
		accounts[at] = account
	} else {
		state.storage.accounts = append(state.storage.accounts, account)
	}
	state.storage.editor = nil
	if state.modal == modalStorageEditor {
		state.closeModal()
	}
	state.storage.selected = account.ID
	state.save()
	state.connectStorage()
}

// deleteStorageAccount removes the account and its secret.
func (state *State) deleteStorageAccount(id uint32) {
	storage := &state.storage
	storage.deleting = 0
	at := slices.IndexFunc(storage.accounts, func(other storageAccount) bool { return other.ID == id })
	if at < 0 {
		return
	}
	storage.accounts = slices.Delete(storage.accounts, at, at+1)
	_ = state.secrets.vault.Delete(storageSecretName(id))
	if storage.selected == id {
		storage.selected, storage.client, storage.buckets, storage.bucket, storage.prefix = 0, nil, nil, "", ""
		storage.objects = s3.ObjectPage{}
		if len(storage.accounts) > 0 {
			storage.selected = storage.accounts[0].ID
			state.connectStorage()
		}
	}
	state.save()
}

// storageClient builds the client of the selected account, reading its secret.
func (state *State) storageClient() (*s3.Client, error) {
	account, ok := state.storage.accountByID(state.storage.selected)
	if !ok {
		return nil, errors.New(state.messages.Storage.NoneSelected)
	}
	secret, ok, err := state.secrets.vault.Get(storageSecretName(account.ID))
	if err != nil {
		return nil, err
	}
	if !ok || secret == "" {
		return nil, errors.New(state.messages.Storage.SecretMissing)
	}
	httpClient := (*http.Client)(nil)
	if state.storage.transport != nil {
		httpClient = &http.Client{Transport: state.storage.transport}
	}
	return s3.NewAccount(s3.Config{
		Endpoint: account.Endpoint, Region: account.Region, AccessKey: account.AccessKey, Secret: secret,
		PathStyle: account.PathStyle, AllowInsecureHTTP: account.AllowInsecureHTTP,
	}, httpClient)
}

// connectStorage lists the selected account's buckets.
func (state *State) connectStorage() {
	storage := &state.storage
	if storage.connecting || storage.selected == 0 {
		return
	}
	client, err := state.storageClient()
	if err != nil {
		state.showActionFailure(state.messages.Storage.Title, err, state.messages.Storage.Failure)
		return
	}
	storage.client, storage.connecting = client, true
	storage.bucket, storage.prefix, storage.object = "", "", ""
	storage.revision++
	revision := storage.revision
	state.storageGo(storage.selected, client, revision, storageConnectOp, func(ctx context.Context, client *s3.Client) (storageResult, error) {
		buckets, err := client.ListBuckets(ctx)
		return storageResult{buckets: buckets}, err
	})
}

// listStorage lists the objects of the bucket under the prefix.
func (state *State) listStorage() {
	storage := &state.storage
	if storage.listing || storage.client == nil || storage.bucket == "" {
		return
	}
	storage.listing = true
	storage.object, storage.prefixRow = "", ""
	bucket, prefix := storage.bucket, storage.prefix
	storage.revision++
	revision := storage.revision
	state.storageGo(storage.selected, storage.client, revision, storageListOp, func(ctx context.Context, client *s3.Client) (storageResult, error) {
		page, err := client.ListObjects(ctx, bucket, prefix, "", 0)
		return storageResult{objects: page}, err
	})
}

// storageUp leaves one level of the prefix, or the bucket.
func (state *State) storageUp() {
	storage := &state.storage
	switch {
	case storage.prefix != "":
		above := path.Dir(strings.TrimSuffix(storage.prefix, "/"))
		if above == "." || above == "/" || above == "" {
			storage.prefix = ""
		} else {
			storage.prefix = above + "/"
		}
		state.listStorage()
	case storage.bucket != "":
		storage.bucket = ""
		state.connectStorage()
	}
}

// storageDeleteObject removes the selection after a confirmation.
func (state *State) storageDeleteObject() {
	storage := &state.storage
	target := storage.object
	if target == "" && storage.prefixRow != "" {
		target = storage.prefixRow // a folder object; its contents go with it
	}
	if target == "" || storage.client == nil || storage.bucket == "" {
		return
	}
	m := state.messages.Storage
	bucket, key := storage.bucket, target
	state.openForm(formDialog{
		title: m.DeleteObjectTitle, description: fmt.Sprintf(m.DeleteObjectBodyFmt, target),
		submit: m.DeleteConfirm, danger: true,
		run: func(*State, *formDialog) string {
			storage := &state.storage
			storage.revision++
			revision := storage.revision
			state.storageGo(storage.selected, storage.client, revision, storageDeleteOp, func(ctx context.Context, client *s3.Client) (storageResult, error) {
				err := client.DeleteObject(ctx, bucket, key)
				return storageResult{}, err
			})
			return ""
		},
	})
}

// storageShareLink puts a presigned link of the selection on the clipboard.
func (state *State) storageShareLink() {
	storage := &state.storage
	if storage.client == nil || storage.bucket == "" || storage.object == "" {
		return
	}
	bucket, key := storage.bucket, storage.object
	storage.revision++
	revision := storage.revision
	state.storageGo(storage.selected, storage.client, revision, storageLinkOp, func(ctx context.Context, client *s3.Client) (storageResult, error) {
		link, err := client.PresignGet(ctx, bucket, key, time.Hour)
		return storageResult{link: link}, err
	})
}

// storageUpload asks for files and uploads each under the prefix.
func (state *State) storageUpload() {
	storage := &state.storage
	if storage.client == nil || storage.bucket == "" || state.options.OpenFiles == nil {
		return
	}
	paths, err := state.options.OpenFiles(app.OpenFileOptions{Title: state.messages.Storage.UploadTitle, AllowMultiple: true})
	if err != nil || len(paths) == 0 {
		return
	}
	bucket, prefix := storage.bucket, storage.prefix
	storage.uploading = true
	storage.revision++
	revision := storage.revision
	state.storageGo(storage.selected, storage.client, revision, storageUploadOp, func(ctx context.Context, client *s3.Client) (storageResult, error) {
		for _, file := range paths {
			handle, err := os.Open(file)
			if err != nil {
				return storageResult{}, err
			}
			info, err := handle.Stat()
			if err != nil {
				handle.Close()
				return storageResult{}, err
			}
			err = client.PutObject(ctx, bucket, prefix+filepath.Base(file), handle, info.Size())
			handle.Close()
			if err != nil {
				return storageResult{}, fmt.Errorf("%s: %w", filepath.Base(file), err)
			}
		}
		return storageResult{shared: len(paths)}, nil
	})
}

// storageDownload saves the selection to a file the user names.
func (state *State) storageDownload() {
	storage := &state.storage
	if storage.client == nil || storage.bucket == "" || storage.object == "" || state.options.SaveFile == nil {
		return
	}
	name := path.Base(storage.object)
	if name == "" || name == "/" || name == "." {
		return
	}
	target, err := state.options.SaveFile(app.SaveFileOptions{Title: state.messages.Storage.DownloadTitle, SuggestedName: name})
	if err != nil || target == "" {
		return
	}
	bucket, key := storage.bucket, storage.object
	storage.revision++
	revision := storage.revision
	state.storageGo(storage.selected, storage.client, revision, storageDownloadOp, func(ctx context.Context, client *s3.Client) (storageResult, error) {
		file, err := os.Create(target)
		if err != nil {
			return storageResult{}, err
		}
		size, err := client.GetObject(ctx, bucket, key, file)
		closeErr := file.Close()
		if err != nil {
			_ = os.Remove(target)
			return storageResult{}, err
		}
		if closeErr != nil {
			return storageResult{}, closeErr
		}
		return storageResult{saved: target, shared: int(size)}, nil
	})
}

// storageMakeFolder creates a folder object under the prefix.
func (state *State) storageMakeFolder(name string) {
	storage := &state.storage
	name = strings.Trim(name, "/ ")
	if storage.client == nil || storage.bucket == "" || name == "" {
		return
	}
	bucket, key := storage.bucket, storage.prefix+name+"/"
	storage.revision++
	revision := storage.revision
	state.storageGo(storage.selected, storage.client, revision, storageFolderOp, func(ctx context.Context, client *s3.Client) (storageResult, error) {
		err := client.PutObject(ctx, bucket, key, strings.NewReader(""), 0)
		return storageResult{}, err
	})
}

// storageGo runs one request off the window thread. The worker gets the
// client it was handed and never touches the State; its result carries the
// revision it left with, which drops it when the page has moved on.
func (state *State) storageGo(account uint32, client *s3.Client, revision uint64, op storageOp, request func(context.Context, *s3.Client) (storageResult, error)) {
	if state.storage.results == nil {
		state.storage.results = make(chan storageResult, 8)
	}
	results, invalidate := state.storage.results, state.options.Invalidate
	go func() {
		result, err := request(context.Background(), client)
		result.op, result.account, result.revision, result.err = op, account, revision, err
		results <- result
		if invalidate != nil {
			invalidate()
		}
	}()
}

// pumpStorageResults applies finished requests on the window thread.
func (state *State) pumpStorageResults() {
	if state.storage.results == nil {
		return
	}
	for {
		select {
		case result := <-state.storage.results:
			state.applyStorageResult(result)
		default:
			return
		}
	}
}

// applyStorageResult is where a finished request lands, unless the page moved
// on to another account or a newer listing while it was out.
func (state *State) applyStorageResult(result storageResult) {
	storage := &state.storage
	m := state.messages.Storage
	if result.op == storageTestOp {
		// The dialog's own answer: it belongs to the editor it was asked
		// from, whatever the page has selected since.
		if editor := storage.editor; editor != nil && editor.account == result.account {
			if result.err != nil {
				editor.testResult, editor.testFailed = result.err.Error(), true
			} else {
				editor.testResult, editor.testFailed = fmt.Sprintf(m.ConnectedFmt, result.saved, result.shared), false
			}
		}
		return
	}
	if result.account != storage.selected || result.revision != storage.revision {
		return
	}
	switch result.op {
	case storageConnectOp:
		storage.connecting = false
		if result.err != nil {
			storage.client, storage.buckets = nil, nil
			state.showActionFailure(m.Title, result.err, m.Failure)
			return
		}
		storage.buckets = result.buckets
		if name := storage.selectedName(); name != "" {
			state.status = fmt.Sprintf(m.ConnectedFmt, name, len(result.buckets))
		}
	case storageListOp:
		storage.listing = false
		if result.err != nil {
			state.showActionFailure(m.Title, result.err, m.Failure)
			return
		}
		storage.objects = result.objects
	case storageDeleteOp:
		if result.err != nil {
			state.showActionFailure(m.Title, result.err, m.DeleteFailed)
			return
		}
		state.status = m.Deleted
		state.listStorage()
	case storageLinkOp:
		if result.err != nil {
			state.showActionFailure(m.Title, result.err, m.Failure)
			return
		}
		if state.options.SetClipboardText != nil {
			if err := state.options.SetClipboardText(result.link); err != nil {
				state.showActionFailure(m.Title, err, m.LinkFailed)
				return
			}
		}
		state.status = m.LinkCopied
	case storageUploadOp:
		storage.uploading = false
		if result.err != nil {
			state.showActionFailure(m.Title, result.err, m.UploadFailed)
			return
		}
		state.status = fmt.Sprintf(m.UploadedFmt, result.shared)
		state.listStorage()
	case storageDownloadOp:
		if result.err != nil {
			state.showActionFailure(m.Title, result.err, m.DownloadFailed)
			return
		}
		state.status = fmt.Sprintf(m.DownloadedFmt, result.saved)
	case storageFolderOp:
		if result.err != nil {
			state.showActionFailure(m.Title, result.err, m.Failure)
			return
		}
		state.listStorage()
	}
}

// selectedName is the selected account's name, or "".
func (storage *storageUI) selectedName() string {
	if account, ok := storage.accountByID(storage.selected); ok {
		return account.Name
	}
	return ""
}

// bindStorageField binds one editor field to its input, once.
func (field *storageField) bind() {
	if !field.bound {
		field.field.Bind(&field.editor)
		field.bound = true
	}
}
