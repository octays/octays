package term

import "testing"

func TestLineIDNamesTheLineThatLineNumberGives(t *testing.T) {
	screen := New(10, 3, 100)
	screen.Write([]byte("one\r\ntwo\r\nthree\r\nfour\r\nfive"))
	// "one" and "two" scrolled off; the view shows three, four, five.
	if screen.Scrollback() != 2 {
		t.Fatalf("scrollback = %d, want 2", screen.Scrollback())
	}
	check := func(what string) {
		for row := 0; row < 3; row++ {
			id, ok := screen.LineID(screen.LineNumber(row))
			if !ok || id != screen.Row(row).ID {
				t.Fatalf("%s: line %d = %d, %v; want row %d's ID %d", what, screen.LineNumber(row), id, ok, row, screen.Row(row).ID)
			}
		}
	}
	check("live screen")
	if id, ok := screen.LineID(screen.LineNumber(2) + 1); ok || id != 0 {
		t.Fatalf("a line number past the last line = %d, %v; want no line", id, ok)
	}
	screen.Scroll(2)
	check("history")
	if id, ok := screen.LineID(screen.LineNumber(0) - 1); ok || id != 0 {
		t.Fatalf("a dropped line number = %d, %v; want no line", id, ok)
	}
}

// The stamp is what a caller compares to know that the prompt it saw is still
// the one under the cursor.
func TestLiveCursorStampNamesThePromptAndItsContent(t *testing.T) {
	screen := New(10, 3, 100)
	screen.Write([]byte("one\r\ntwo\r\n$ "))
	id, version := screen.LiveCursorStamp()
	row := screen.Row(2)
	if id == 0 || id != row.ID || version != uint64(row.Version) {
		t.Fatalf("stamp = %d, %d; want the cursor row's %d, %d", id, version, row.ID, row.Version)
	}

	// A window title is not content, and scrolling the view does not move the
	// live cursor: either way it is the same prompt.
	screen.Write([]byte("\x1b]0;title\x07"))
	screen.Scroll(2)
	if got, gotVersion := screen.LiveCursorStamp(); got != id || gotVersion != version {
		t.Fatalf("after a title change and a scroll the stamp = %d, %d; want %d, %d", got, gotVersion, id, version)
	}
	screen.ScrollToBottom()

	// Text added to the row, a new prompt elsewhere with the same text, and a
	// cleared screen are each another prompt.
	screen.Write([]byte("x"))
	if got, gotVersion := screen.LiveCursorStamp(); got != id || gotVersion == version {
		t.Fatalf("after more text on the row the stamp = %d, %d; want %d and a new version", got, gotVersion, id)
	}
	screen.Write([]byte("\r\n$ "))
	next, nextVersion := screen.LiveCursorStamp()
	if next == id {
		t.Fatalf("a new prompt stamps %d, %d; the old one was %d, %d", next, nextVersion, id, version)
	}
	screen.Write([]byte("\x1b[2J$ "))
	if got, gotVersion := screen.LiveCursorStamp(); got == next && gotVersion == nextVersion {
		t.Fatalf("a cleared screen keeps the prompt's stamp %d, %d", got, gotVersion)
	}
}
