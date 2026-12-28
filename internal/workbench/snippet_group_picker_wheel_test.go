//go:build darwin || windows || linux

package workbench

import (
	"fmt"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"octays/internal/i18n"
)

// groupPickerRect is where a control of the snippet page was painted.
func groupPickerRect(t *testing.T, view *headless.Session, id gfx.ID) gfx.Rect {
	t.Helper()
	hit, ok := hitByIDSnapshot(view.Snapshot().Hits, id)
	if !ok {
		t.Fatalf("no control matches %v; the page shows %q", id, view.Texts())
	}
	return hit.Bounds
}

func clickGroupPickerControl(t *testing.T, view *headless.Session, id gfx.ID) {
	t.Helper()
	rect := groupPickerRect(t, view, id)
	if err := view.Click(rect.X+rect.Width/2, rect.Y+rect.Height/2); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
}

// openSnippetGroupPicker shows the snippets page with a long command in the
// editor and 24 groups to pick from, and opens the group list. The list lies
// over the command, which shows its last line.
func openSnippetGroupPicker(t *testing.T) (*State, *headless.Session) {
	t.Helper()
	state := newTestState(t, freshOptions(t))
	state.setLanguage(i18n.English)
	state.snippets.list = []snippet{{Name: "Script", Command: strings.Repeat("echo line\n", 100) + "echo end"}}
	for i := range 24 {
		state.snippets.list = append(state.snippets.list,
			snippet{Name: fmt.Sprintf("cmd-%02d", i), Command: "date", Group: fmt.Sprintf("grp-%02d", i)})
	}
	state.activeSection = sectionSnippets
	state.refreshSnippets()
	state.focusInlineSnippet(0)
	view, err := headless.Open(state.WindowConfig(app.Config{
		Width: 1280, Height: 900, Tree: Tree(), Paint: state.Paint,
		OnKey: state.Key, OnPointer: state.Pointer, OnScroll: state.Scroll, OnResize: state.Resize,
	}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(view.Close)
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	clickGroupPickerControl(t, view, hitSnippetInlineGroupTrigger)
	if !state.snippets.inline.groupPicker.Open {
		t.Fatal("the group trigger did not open the list")
	}
	if !view.HasText("echo end") {
		t.Fatalf("the long command should show its last line; the page shows %q", view.Texts())
	}
	return state, view
}

// The open group picker owns the wheel: its list scrolls to the groups it
// covers, and the long command under it stays where it was.
func TestSnippetInlineGroupWheelStaysInPicker(t *testing.T) {
	state, view := openSnippetGroupPicker(t)

	// A trackpad gesture on the list belongs to the list: the command behind
	// it keeps its place.
	row := groupPickerRect(t, view, hitSnippetInlineGroupChoices.At(5))
	wheel := gfx.ScrollEvent{X: row.X + row.Width/2, Y: row.Y + row.Height/2, DeltaY: -120, Precise: true}
	if err := view.Scroll(wheel); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("echo end") {
		t.Error("the command scrolled behind the group picker")
	}
	if view.HasText("grp-23") {
		t.Error("a wheel up at the top of the list scrolled the list down")
	}

	wheel.DeltaY, wheel.Precise = 1000, false
	if err := view.Scroll(wheel); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("echo end") {
		t.Error("scrolling the list scrolled the command behind it")
	}
	clickGroupPickerControl(t, view, hitSnippetInlineGroupChoices.At(23))
	if got := state.snippets.list[0].Group; got != "grp-23" {
		t.Fatalf("chosen group = %q, want grp-23", got)
	}
}

// While the list is open it holds the wheel over the rest of the page too: the
// command it covers keeps its place until the list is closed, and scrolls
// again after that.
func TestSnippetInlineGroupHoldsTheWheelOverTheCommand(t *testing.T) {
	state, view := openSnippetGroupPicker(t)
	popup := state.snippets.inline.groupPopup
	if popup.Width <= 0 || popup.Height <= 0 {
		t.Fatalf("the open list was not recorded: %v", popup)
	}
	// The list opens under the group field and covers the top of the command.
	// The bottom of the command is still in view.
	command := groupPickerRect(t, view, hitSnippetInlineCommand)
	if last := groupPickerRect(t, view, hitSnippetInlineGroupChoices.At(6)); last.Y < command.Y || last.Y >= command.Y+command.Height {
		t.Fatalf("the list's last row (%v) does not lie over the command (%v)", last, command)
	}
	free := gfx.Point{X: command.X + command.Width/2, Y: command.Y + command.Height - 20}
	if pointInRect(free.X, free.Y, popup) {
		t.Fatalf("%v is covered by the list %v", free, popup)
	}
	before := strings.Join(view.Texts(), "\n")
	if err := view.Scroll(gfx.ScrollEvent{X: free.X, Y: free.Y, DeltaY: -600}); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if after := strings.Join(view.Texts(), "\n"); after != before {
		t.Fatal("the command scrolled behind the open group picker")
	}

	// Closing the list gives the wheel back to the command.
	if err := view.Keys("Escape"); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if state.snippets.inline.groupPicker.Open {
		t.Fatal("Escape did not close the list")
	}
	if err := view.Scroll(gfx.ScrollEvent{X: free.X, Y: free.Y, DeltaY: -600}); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if same := strings.Join(view.Texts(), "\n") == before; same {
		t.Fatal("the command did not scroll after the list was closed")
	}
}
