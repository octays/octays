package workbench

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/keymap"
	"octays/internal/sftpclient"
)

// clipboardChord is the key event the configured action is bound to, aimed at
// target.
func clipboardChord(state *State, action shortcutAction, target gfx.ID) gfx.KeyEvent {
	chord := state.shortcuts.chords.Chord(action)
	return gfx.KeyEvent{Target: target, Modifiers: chord.Modifiers, Text: string(chord.Char)}
}

// folderRowIndex is the index of name among the folder's rows.
func folderRowIndex(t *testing.T, folder *sftpFolder, name string) int {
	t.Helper()
	for index := range folder.rows {
		if folder.rows[index].entry.Name == name {
			return index
		}
	}
	t.Fatalf("row %q not found in %+v", name, folder.rows)
	return -1
}

// The issue this covers: copy files in the system file manager, then paste them
// on the server side of the docked panel to upload them.
func TestSFTPPasteUploadsTheFilesOnTheSystemClipboard(t *testing.T) {
	state, session, _, remote := openTestSFTP(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "pasted.txt")
	if err := os.WriteFile(file, []byte("pasted"), 0o644); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "tree")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "leaf.txt"), []byte("leaf"), 0o644); err != nil {
		t.Fatal(err)
	}
	state.options.ClipboardFiles = func() ([]string, error) { return []string{file, folder}, nil }
	view := session.files
	if view.local {
		t.Fatal("the docked panel starts on the server side")
	}
	paste := clipboardChord(state, shortcutPaste, contextID(hitSFTPEntryList.At(0)))
	if result := state.Shortcut(paste); !result.Handled {
		t.Fatalf("paste was not taken: %+v", result)
	}
	waitSFTP(t, state, session, func(view *sftpView) bool {
		if len(view.transfers) != 2 {
			return false
		}
		for _, transfer := range view.transfers {
			if transfer.State != sftpclient.TransferCompleted {
				return false
			}
		}
		return true
	})
	remote.mu.Lock()
	body, leaf := string(remote.files["/home/test/pasted.txt"]), string(remote.files["/home/test/tree/leaf.txt"])
	remote.mu.Unlock()
	if body != "pasted" || leaf != "leaf" {
		t.Fatalf("uploaded file %q, nested file %q", body, leaf)
	}
}

func TestSFTPCopyPutsTheLocalSelectionOnTheSystemClipboard(t *testing.T) {
	state, session, _, _ := openTestSFTP(t)
	dir := localFixture(t)
	view := openLocalPane(t, state, session, dir)
	clickSFTPLocalRow(t, state, view, "report.txt")
	var copied []string
	state.options.SetClipboardFiles = func(paths []string) error {
		copied = append([]string(nil), paths...)
		return nil
	}
	copyKey := clipboardChord(state, shortcutCopy, contextID(hitSFTPEntryList.At(0)))
	if result := state.Shortcut(copyKey); !result.Handled {
		t.Fatalf("copy was not taken: %+v", result)
	}
	if len(copied) != 1 || copied[0] != filepath.Join(dir, "report.txt") {
		t.Fatalf("clipboard holds %q, want the selected local file", copied)
	}
}

func TestSFTPWindowPastesLocalFilesOntoTheServer(t *testing.T) {
	state, w, remote, host, localDir := dualSFTPFixture(t, 1)
	name := "中文上传.yml"
	local := w.folder(true)
	local.selectRow(folderRowIndex(t, local, name), 0)
	w.selectionChanged(true)
	var copied []string
	state.options.SetClipboardFiles = func(paths []string) error {
		copied = append([]string(nil), paths...)
		return nil
	}
	state.options.ClipboardFiles = func() ([]string, error) { return copied, nil }

	copyKey := gfx.KeyEvent{Target: dualRow(t, w, true, name), Modifiers: keymap.Primary, Text: "c"}
	if result := w.shortcut(copyKey); !result.Handled {
		t.Fatalf("copy was not taken: %+v", result)
	}
	if len(copied) != 1 || copied[0] != filepath.Join(localDir, name) {
		t.Fatalf("clipboard holds %q, want the selected local file", copied)
	}
	pasteKey := gfx.KeyEvent{Target: dualRow(t, w, false, "notes.txt"), Modifiers: keymap.Primary, Text: "v"}
	if result := w.shortcut(pasteKey); !result.Handled {
		t.Fatalf("paste was not taken: %+v", result)
	}
	dualWait(t, state, w, host.windows[0].view, func() bool {
		return len(w.view.transfers) == 1 && w.view.transfers[0].State == sftpclient.TransferCompleted
	})
	remote.mu.Lock()
	body := string(remote.files["/home/test/"+name])
	remote.mu.Unlock()
	if body != "name: 中文\n" {
		t.Fatalf("server file holds %q", body)
	}
}

func TestSFTPWindowPastesServerFilesOntoTheLocalSide(t *testing.T) {
	state, w, _, host, localDir := dualSFTPFixture(t, 1)
	remote := w.folder(false)
	remote.selectRow(folderRowIndex(t, remote, "notes.txt"), 0)
	w.selectionChanged(false)

	copyKey := gfx.KeyEvent{Target: dualRow(t, w, false, "notes.txt"), Modifiers: keymap.Primary, Text: "c"}
	if result := w.shortcut(copyKey); !result.Handled {
		t.Fatalf("copy was not taken: %+v", result)
	}
	clip := state.sftpRemoteClipboard()
	if len(clip.entries) != 1 || clip.entries[0].Name != "notes.txt" {
		t.Fatalf("server clipboard holds %+v", clip.entries)
	}
	pasteKey := gfx.KeyEvent{Target: dualRow(t, w, true, "中文上传.yml"), Modifiers: keymap.Primary, Text: "v"}
	if result := w.shortcut(pasteKey); !result.Handled {
		t.Fatalf("paste was not taken: %+v", result)
	}
	dualWait(t, state, w, host.windows[0].view, func() bool {
		return len(w.view.transfers) == 1 && w.view.transfers[0].State == sftpclient.TransferCompleted
	})
	body, err := os.ReadFile(filepath.Join(localDir, "notes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "hello world" {
		t.Fatalf("local file holds %q", body)
	}
}

// The issue this covers: with the docked panel open, clicking the list's empty
// background makes the file list the keyboard surface, as a file manager's
// folder view is, so Ctrl+V uploads the files the system clipboard holds. The
// press used to clear the focus, which sent the chord to the terminal instead
// and left the right-click menu as the only way to paste.
func TestSFTPPanelPasteShortcutUploadsAfterBackgroundClick(t *testing.T) {
	state, session, _, remote := openTestSFTP(t)
	dir := t.TempDir()
	name := "background-paste.txt"
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, []byte("pasted"), 0o644); err != nil {
		t.Fatal(err)
	}
	state.options.ClipboardFiles = func() ([]string, error) { return []string{file}, nil }
	driver := sftpPathFocusDriver(t, state)
	background := hitOf(t, driver, hitSFTPListBackground)
	if err := driver.Click(background.Bounds.X+24, background.Bounds.Y+background.Bounds.Height-12); err != nil {
		t.Fatal(err)
	}
	if got := driver.Snapshot().Focused; got != hitSFTPListBackground {
		t.Fatalf("focus after clicking the list background = %v, want the file list", tree.Text(got))
	}
	if err := driver.Chord(keymap.Primary, "v"); err != nil {
		t.Fatalf("paste shortcut on the list background: %v", err)
	}
	waitSFTP(t, state, session, func(view *sftpView) bool {
		return len(view.transfers) == 1 && view.transfers[0].State == sftpclient.TransferCompleted
	})
	remote.mu.Lock()
	body := string(remote.files["/home/test/"+name])
	remote.mu.Unlock()
	if body != "pasted" {
		t.Fatalf("uploaded file = %q", body)
	}
}

// The issue this covers (#2755): copy a file from one server to another, then
// copy a local file in another application and paste it on the second server.
// The paste still copied the first server's file, because the workbench kept
// the server rows it copied before and preferred them over the newer files on
// the system clipboard.
func TestSFTPPasteUploadsLocalFilesCopiedAfterAServerCopy(t *testing.T) {
	state, world, _, _ := liveSession(t)
	firstID := state.sessions[0].ID
	firstRemote := &workbenchSFTPRemote{
		cwd: "/home/test",
		entries: map[string][]os.FileInfo{
			"/home/test": {workbenchFileInfo{name: "one.txt", size: 3, mode: 0o644, when: time.Unix(1_700_000_000, 0)}},
		},
		files: map[string][]byte{"/home/test/one.txt": []byte("one")},
	}
	world.conns[0].mu.Lock()
	world.conns[0].sftp = firstRemote
	world.conns[0].mu.Unlock()
	first := mustSession(t, state, firstID)
	state.openSFTP(first)
	waitSFTP(t, state, first, func(view *sftpView) bool { return !view.busy && len(view.rows) == 1 })

	second, secondRemote := secondServer(t, state, world)
	sourceView, destView := first.files, second.files

	// Copy one.txt from the first server: the workbench holds it for a paste.
	sourceView.selectRow(sftpRowIndex(t, sourceView, "one.txt"), 0)
	sourceView.local = false
	if copied, err := state.copySFTPSelection(sourceView); !copied || err != nil {
		t.Fatalf("copy = %t, %v", copied, err)
	}

	// Then copy a local file in another application: the system clipboard now
	// holds two.txt, after the server copy.
	dir := t.TempDir()
	local := filepath.Join(dir, "two.txt")
	if err := os.WriteFile(local, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	state.options.ClipboardFiles = func() ([]string, error) { return []string{local}, nil }

	// Paste on the second server: it must upload two.txt, not copy one.txt.
	destView.local = false
	if !state.pasteSFTPClipboard(destView) {
		t.Fatal("paste queued nothing")
	}
	waitSFTP(t, state, second, func(view *sftpView) bool {
		return len(view.transfers) == 1 && view.transfers[0].State == sftpclient.TransferCompleted
	})
	secondRemote.mu.Lock()
	body, copiedOne := string(secondRemote.files["/home/test/two.txt"]), secondRemote.files["/home/test/one.txt"]
	secondRemote.mu.Unlock()
	if body != "two" {
		t.Fatalf("pasted two.txt = %q, want the locally copied file", body)
	}
	if copiedOne != nil {
		t.Fatalf("the earlier server copy reached the target instead: one.txt = %q", copiedOne)
	}
}

// The counter-case to the issue above: after copying local files elsewhere, a
// newer copy of server rows must win again, so the server-to-server paste still
// works instead of uploading the older system-clipboard files.
func TestSFTPPasteCopiesServerFilesAgainAfterANewerServerCopy(t *testing.T) {
	state, world, _, _ := liveSession(t)
	firstID := state.sessions[0].ID
	firstRemote := &workbenchSFTPRemote{
		cwd: "/home/test",
		entries: map[string][]os.FileInfo{
			"/home/test": {workbenchFileInfo{name: "one.txt", size: 3, mode: 0o644, when: time.Unix(1_700_000_000, 0)}},
		},
		files: map[string][]byte{"/home/test/one.txt": []byte("one")},
	}
	world.conns[0].mu.Lock()
	world.conns[0].sftp = firstRemote
	world.conns[0].mu.Unlock()
	first := mustSession(t, state, firstID)
	state.openSFTP(first)
	waitSFTP(t, state, first, func(view *sftpView) bool { return !view.busy && len(view.rows) == 1 })

	second, secondRemote := secondServer(t, state, world)
	sourceView, destView := first.files, second.files
	sourceView.local, destView.local = false, false

	// Copy one.txt, then copy a local file in another application.
	sourceView.selectRow(sftpRowIndex(t, sourceView, "one.txt"), 0)
	if copied, err := state.copySFTPSelection(sourceView); !copied || err != nil {
		t.Fatalf("copy = %t, %v", copied, err)
	}
	dir := t.TempDir()
	local := filepath.Join(dir, "two.txt")
	if err := os.WriteFile(local, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	state.options.ClipboardFiles = func() ([]string, error) { return []string{local}, nil }

	// Copy the server file again: this newer copy must supersede the local one.
	if copied, err := state.copySFTPSelection(sourceView); !copied || err != nil {
		t.Fatalf("second copy = %t, %v", copied, err)
	}
	if !state.pasteSFTPClipboard(destView) {
		t.Fatal("paste queued nothing")
	}
	waitSFTP(t, state, second, func(view *sftpView) bool {
		return len(view.transfers) == 1 && view.transfers[0].State == sftpclient.TransferCompleted
	})
	secondRemote.mu.Lock()
	body, uploadedTwo := string(secondRemote.files["/home/test/one.txt"]), secondRemote.files["/home/test/two.txt"]
	secondRemote.mu.Unlock()
	if body != "one" {
		t.Fatalf("server copy after a newer server copy = %q, want one.txt", body)
	}
	if uploadedTwo != nil {
		t.Fatalf("the earlier local copy was uploaded instead: two.txt = %q", uploadedTwo)
	}
}

// A paste with nothing to paste used to do nothing at all. It now says so, both
// from the docked panel's toolbar and from its context menu, and reads the
// clipboard once.
func TestSFTPEmptyPasteNotice(t *testing.T) {
	for _, tc := range []struct {
		name string
		menu bool
		err  error
	}{
		{name: "toolbar", err: fmt.Errorf("read files: %w", app.ErrNoFiles)},
		{name: "context menu", menu: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, session, _, _ := openTestSFTP(t)
			reads := 0
			state.options.ClipboardFiles = func() ([]string, error) {
				reads++
				return nil, tc.err
			}
			ui := openSFTPColumnPreview(t, state)
			if tc.menu {
				list := dualHit(t, ui, hitSFTPListBackground)
				if err := ui.RightClick(list.X+24, list.Y+list.Height/2); err != nil {
					t.Fatal(err)
				}
				dualClickMenuLabel(t, ui, state.messages.SFTPWindow.PasteFiles)
			} else {
				clickFormHit(t, ui, hitSFTPPasteFiles)
			}
			notices := state.fileNotices.items
			if len(notices) != 1 || notices[0].kind != components.ToastInfo || notices[0].detail != state.messages.SFTPWindow.NoFilesToPaste {
				t.Fatalf("empty paste notices = %+v", notices)
			}
			if reads != 1 || len(session.files.transfers) != 0 || len(state.transfers.entries) != 0 {
				t.Fatalf("clipboard reads = %d, transfers = %v", reads, session.files.transfers)
			}
			checkSFTPPasteNotice(t, ui, state.messages.SFTPWindow.NoFilesToPaste, tc.name)
		})
	}
}

// The same notice in the transfer window's context menu. A clipboard that
// cannot be read stays silent, and a busy destination is not pasted into.
func TestSFTPWindowEmptyPasteNotice(t *testing.T) {
	state, w, _, host, _ := dualSFTPFixture(t, 1)
	ui := host.windows[0].view
	state.options.ClipboardFiles = func() ([]string, error) { return nil, errors.New("clipboard busy") }
	w.clickFileMenuAction(hitSFTPMenuPasteFiles)
	if len(w.notices.items) != 0 {
		t.Fatalf("unexpected notice on read failure: %+v", w.notices.items)
	}
	reads := 0
	state.options.ClipboardFiles = func() ([]string, error) {
		reads++
		return nil, app.ErrNoFiles
	}
	w.view.busy = true
	w.clickFileMenuAction(hitSFTPMenuPasteFiles)
	w.view.busy = false
	if reads != 0 || len(w.notices.items) != 0 {
		t.Fatalf("busy destination: clipboard reads = %d, notices = %+v", reads, w.notices.items)
	}

	row := dualHit(t, ui, dualRow(t, w, false, "notes.txt"))
	if err := ui.RightClick(row.X+row.Width/2, row.Y+row.Height/2); err != nil {
		t.Fatal(err)
	}
	dualClickMenuLabel(t, ui, state.messages.SFTPWindow.PasteFiles)
	notices := w.notices.items
	if len(notices) != 1 || notices[0].kind != components.ToastInfo || notices[0].detail != state.messages.SFTPWindow.NoFilesToPaste {
		t.Fatalf("window empty paste notices = %+v", notices)
	}
	if reads != 1 || len(state.transfers.entries) != 0 {
		t.Fatalf("clipboard reads = %d, transfers = %+v", reads, state.transfers.entries)
	}
	checkSFTPPasteNotice(t, ui, state.messages.SFTPWindow.NoFilesToPaste, "window")
}

func checkSFTPPasteNotice(t *testing.T, ui *headless.Session, detail, name string) {
	t.Helper()
	if err := ui.Driver().Advance(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ui.Texts(), detail) {
		t.Fatalf("paste notice %q not painted in %v", detail, ui.Texts())
	}
	if dir := os.Getenv("OCTAYS_SFTP_PASTE_SCREENSHOTS"); dir != "" {
		if err := ui.Screenshot(filepath.Join(dir, name+".png")); err != nil {
			t.Fatal(err)
		}
	}
}

// A paste whose target cannot take it does not read the clipboard, so a slow
// clipboard owner costs nothing there.
func TestSFTPPasteSkipsUnavailableClipboardAndTarget(t *testing.T) {
	state, session, _, _ := openTestSFTP(t)
	state.options.ClipboardFiles = func() ([]string, error) { return nil, errors.New("clipboard busy") }
	state.Click(hitSFTPPasteFiles)
	state.options.ClipboardFiles = func() ([]string, error) {
		t.Fatal("read the clipboard without a paste target")
		return nil, nil
	}
	session.files.path = ""
	state.Click(hitSFTPPasteFiles)
	if len(state.fileNotices.items) != 0 || len(state.transfers.entries) != 0 {
		t.Fatalf("unexpected notices or transfers: %+v, %+v", state.fileNotices.items, state.transfers.entries)
	}
}

// Server rows are pasted server to server only while the system clipboard
// still holds what it held at the copy. Files copied in another application
// afterwards are uploaded instead, from one read of the clipboard.
func TestSFTPPasteUsesNewerSystemFiles(t *testing.T) {
	state, session, _, _ := openTestSFTP(t)
	dir := localFixture(t)
	state.options.ClipboardFiles = func() ([]string, error) {
		return []string{filepath.Join(dir, "Zeta.txt")}, nil
	}
	clickSFTPRow(t, state, session.files, "notes.txt")
	state.Click(hitSFTPCopyFiles)
	if state.sftpRemoteClipboard().empty() {
		t.Fatal("remote copy did not populate the clipboard")
	}
	file := filepath.Join(dir, "report.txt")
	reads := 0
	state.options.ClipboardFiles = func() ([]string, error) {
		reads++
		return []string{file}, nil
	}
	state.Click(hitSFTPPasteFiles)
	waitSFTP(t, state, session, func(view *sftpView) bool {
		return len(view.transfers) == 1 && view.transfers[0].State == sftpclient.TransferCompleted
	})
	if reads != 1 || len(session.files.transfers) != 1 {
		t.Fatalf("clipboard reads = %d, transfers = %v", reads, session.files.transfers)
	}
}

// A local cut moves without asking the system clipboard for anything.
func TestSFTPPasteMovesLocallyCutFiles(t *testing.T) {
	state, session, _, _ := openTestSFTP(t)
	dir := localFixture(t)
	view := openLocalPane(t, state, session, dir)
	clickSFTPLocalRow(t, state, view, "report.txt")
	state.options.ClipboardFiles = func() ([]string, error) {
		t.Fatal("read the system clipboard while moving a local cut")
		return nil, nil
	}
	state.Click(hitSFTPCutFiles)
	target := filepath.Join(dir, "photos")
	if err := state.listLocal(view, target); err != nil {
		t.Fatal(err)
	}
	state.Click(hitSFTPPasteFiles)
	waitSFTP(t, state, session, func(view *sftpView) bool { return !view.localBusy })
	if _, err := os.Stat(filepath.Join(dir, "report.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat source after move: %v, want file not found", err)
	}
	if contents, err := os.ReadFile(filepath.Join(target, "report.txt")); err != nil || string(contents) != "local report" {
		t.Fatalf("read moved file: %q, %v", contents, err)
	}
}
