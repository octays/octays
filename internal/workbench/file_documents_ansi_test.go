//go:build darwin || windows || linux

package workbench

import (
	"errors"
	"strings"
	"testing"

	"octays/internal/filecontent"
)

// An ANSI log passes the file window's own checks on its way to the editor and
// saves back byte for byte.
func TestDecodeFileEventAcceptsANSILog(t *testing.T) {
	data := []byte("\x1b[0;33mchanged: [172.30.129.223]\x1b[0m\n")
	d := documentFixture(t)
	d.name = "陪伴券系统-monitor-ct.log"
	d.previewMB = 10
	event := decodeFileEvent(d, data, nil)
	if event.err != nil {
		t.Fatalf("decodeFileEvent ANSI log failed: %v", event.err)
	}
	if event.decoded.Value != string(data) {
		t.Errorf("decoded %q, want %q", event.decoded.Value, data)
	}
	saved, err := filecontent.Encode(event.decoded.Value, event.decoded.Format, d.previewLimitBytes())
	if err != nil || string(saved) != string(data) {
		t.Fatalf("save ANSI log = %q, %v", saved, err)
	}
}

// Another control character still stops the file, with a message of its own
// rather than the one for an unsupported format.
func TestFileProblemNamesControlCharacters(t *testing.T) {
	d := documentFixture(t)
	want := d.owner.messages.FileWindow.ControlCharacters
	if got := d.fileProblem(filecontent.ErrControlCharacter); got != want || got == "" {
		t.Fatalf("fileProblem(ErrControlCharacter) = %q, want %q", got, want)
	}
	// A file whose encoding is detected still reports NUL as binary data; the
	// other controls reach the text check.
	event := decodeFileEvent(d, []byte("a\x07b"), nil)
	if !errors.Is(event.err, filecontent.ErrControlCharacter) {
		t.Fatalf("decodeFileEvent(a bell b) err = %v, want ErrControlCharacter", event.err)
	}
	if event := decodeFileEvent(d, []byte("a\x00b"), nil); !errors.Is(event.err, filecontent.ErrBinary) {
		t.Fatalf("decodeFileEvent(a NUL b) err = %v, want ErrBinary", event.err)
	}
}

// An ANSI log opens in the document editor, paints its escape bytes as a
// visible ESC tag, and keeps the original bytes in the editor for saving.
func TestANSILogShowsEscapeTagInEditor(t *testing.T) {
	data := []byte("PLAY [coin_monitor_ct] ***\n\x1b[0;33mchanged: [172.30.129.223]\x1b[0m\n")
	d := documentFixture(t)
	d.name = "run.log"
	decoded, err := filecontent.Decode(data, "", 1<<20)
	if err != nil {
		t.Fatalf("decode ANSI log: %v", err)
	}
	d.setText(decoded, nil)
	window := openCodeDocumentWindow(t, d, 800, 600, 1)
	labels := 0
	for _, painted := range window.Texts() {
		labels += strings.Count(painted, "ESC")
	}
	if labels != 2 {
		t.Fatalf("painted %d ESC tags, want 2; texts=%q", labels, window.Texts())
	}
	if d.editor.String() != string(data) {
		t.Fatalf("editor text = %q, want source bytes %q", d.editor.String(), data)
	}
}
