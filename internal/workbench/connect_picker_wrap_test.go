package workbench

import (
	"fmt"
	"testing"

	"github.com/vivaui/viva/gfx"
)

// The new tab picker's arrows turn around at the ends: Up from the first
// choice selects the last and Down from the last the first. PageUp and PageDown
// are jumps, not steps: past an end they land on the last row in their
// direction.
func TestConnectPickerArrowsWrapAround(t *testing.T) {
	_, options := newWorld(t)
	state := newTestState(t, options)
	for i := 0; i < 3; i++ {
		addStreamHost(state, Host{Label: fmt.Sprintf("Fleet-%02d", i), Address: fmt.Sprintf("192.0.2.%d", i+1), User: "tester", Group: "Servers"})
	}
	state.Click(hitNewTab)
	setCommandPaletteQuery(state, "Fleet-")
	palette := &state.commandPalette
	last := palette.choiceAt(len(palette.visible)-1, -1)
	first := palette.choiceAt(0, 1)
	second := -1
	if first+1 < len(palette.visible) {
		second = palette.choiceAt(first+1, 1)
	}
	if first < 0 || second < 0 || last <= second {
		t.Fatalf("the picker lists %d rows, want at least three choices (first %d, second %d, last %d)", len(palette.visible), first, second, last)
	}
	if palette.selected != first {
		t.Fatalf("the picker starts on row %d, want its first choice %d", palette.selected, first)
	}
	step := func(key gfx.Key, want int) {
		t.Helper()
		result := state.Key(gfx.KeyEvent{Key: key, Target: hitCommandPaletteSearch})
		if !result.Handled || result.Focus != hitCommandPaletteSearch {
			t.Fatalf("%v did not keep focus in the search field", key)
		}
		if palette.selected != want {
			entry := &palette.entries[palette.visible[palette.selected]]
			t.Fatalf("after %v row %d (%q) is selected, want row %d", key, palette.selected, entry.label, want)
		}
	}
	step(gfx.KeyUp, last)
	step(gfx.KeyDown, first)
	step(gfx.KeyPageDown, last)
	step(gfx.KeyPageUp, first)
	step(gfx.KeyDown, second)
	step(gfx.KeyUp, first)
}

// A group heading is not a choice: Up from the first host under it lands on
// the last host, and Down from there returns to that host, not to the heading.
func TestConnectPickerArrowWrapSkipsRecentHeading(t *testing.T) {
	world, options := newWorld(t)
	state := newTestState(t, options)
	for i := 0; i < commandPaletteVisibleRows+2; i++ {
		addStreamHost(state, Host{Label: fmt.Sprintf("Fleet-%02d", i), Address: fmt.Sprintf("192.0.2.%d", i+1), User: "tester", Group: "Servers"})
	}
	state.recentConnectSort = true
	state.Click(hitNewTab)
	setCommandPaletteQuery(state, "Fleet")
	paintedTexts(state)
	palette := &state.commandPalette
	if !palette.entries[palette.visible[0]].isLabel() || palette.selected != 1 {
		t.Fatalf("expected a heading before the first matching host: selected=%d of %d rows", palette.selected, len(palette.visible))
	}
	last := len(palette.visible) - 1
	state.Key(gfx.KeyEvent{Key: gfx.KeyUp, Target: hitCommandPaletteSearch})
	canvas, _ := paintedTexts(state)
	if _, ok := hitByID(canvas, hitCommandPaletteItems.At(last)); !ok || palette.selected != last {
		t.Fatalf("Up selected row %d of %d, want the last host revealed", palette.selected, len(palette.visible))
	}
	state.Key(gfx.KeyEvent{Key: gfx.KeyDown, Target: hitCommandPaletteSearch})
	if palette.selected != 1 {
		t.Fatalf("Down selected row %d, want the host after the heading", palette.selected)
	}
	state.Key(gfx.KeyEvent{Key: gfx.KeyEnter, Target: hitCommandPaletteSearch})
	if len(world.configs) != 1 || world.configs[0].Host != "192.0.2.1" {
		t.Fatalf("Enter dialed %+v, want the first host after wrapping", world.configs)
	}
}
