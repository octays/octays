package workbench

import (
	"fmt"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"octays/internal/localshell"
)

// pickerHit is a control as the driver's last paint placed it.
func pickerHit(t testing.TB, driver *app.Driver, id gfx.ID) gfx.Hit {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.ID == id && !hit.IsLabel && hit.Bounds.Width > 0 {
			return hit
		}
	}
	t.Fatalf("the painted control %v was not found", id)
	return gfx.Hit{}
}

// hoverPickerHit moves the pointer onto a control and lets the window handle
// the move.
func hoverPickerHit(t testing.TB, driver *app.Driver, id gfx.ID) {
	t.Helper()
	hit := pickerHit(t, driver, id)
	if err := driver.Move(hit.Bounds.X+hit.Bounds.Width/2, hit.Bounds.Y+hit.Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	if err := driver.Pump(); err != nil {
		t.Fatal(err)
	}
}

// settlePickerHover lets the selection's fade finish, so a test reads the
// highlight the user ends up seeing.
func settlePickerHover(t testing.TB, driver *app.Driver) {
	t.Helper()
	if err := driver.Advance(time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestConnectPickerHoverTracksHostRowsAndPencils(t *testing.T) {
	world, options := newWorld(t)
	state := newTestState(t, options)
	state.Click(hitNewTab)
	driver := modalEventDriver(t, state)
	palette := &state.commandPalette
	production := hitConnectPickList.At(int(state.hosts[0].ID))
	staging := hitConnectPickList.At(int(state.hosts[1].ID))
	prodRow := commandPaletteRow(t, state, production)
	stageRow := commandPaletteRow(t, state, staging)
	hover := func(id gfx.ID, want int) {
		t.Helper()
		hoverPickerHit(t, driver, id)
		if palette.selected != want {
			t.Fatalf("hovering %v selected row %d, want %d", id, palette.selected, want)
		}
		settlePickerHover(t, driver)
		row := pickerHit(t, driver, hitCommandPaletteItems.At(want)).Bounds
		for _, fill := range driver.Snapshot().Primitives {
			if fill.Color == state.pal.accent && pointInRect(row.X+row.Width/2, row.Y+row.Height/2, fill.Bounds) {
				return
			}
		}
		t.Fatalf("row %d was selected but its highlight was not painted", want)
	}
	for range 8 {
		hover(hitCommandPaletteItems.At(prodRow), prodRow)
		hover(hitCommandPaletteItems.At(stageRow), stageRow)
	}
	for range 3 {
		hover(connectPickEdit(production), prodRow)
		hover(connectPickEdit(staging), stageRow)
	}
	if err := driver.Key(gfx.KeyUp, 0); err != nil {
		t.Fatal(err)
	}
	if palette.selected != prodRow {
		t.Fatalf("the stationary pointer over the pencil overrode the Up key: row %d", palette.selected)
	}
	hover(connectPickEdit(staging), stageRow)
	if err := driver.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	if len(world.configs) != 1 || world.configs[0].Host != "staging.example.com" {
		t.Fatalf("Enter dialed %d connections, want only staging.example.com", len(world.configs))
	}
}

func TestConnectPickerHoverAfterScrollingAndReopening(t *testing.T) {
	_, options := newWorld(t)
	state := newTestState(t, options)
	var last Host
	for i := 0; i < commandPaletteVisibleRows+4; i++ {
		last = addStreamHost(state, Host{Label: fmt.Sprintf("Fleet-%02d", i), Address: fmt.Sprintf("192.0.2.%d", i+1), User: "tester"})
	}
	state.Click(hitNewTab)
	setCommandPaletteQuery(state, "Fleet")
	driver := modalEventDriver(t, state)
	palette := &state.commandPalette
	hoverPickerHit(t, driver, hitCommandPaletteItems.At(2))
	list := palette.listRect
	if err := driver.Scroll(gfx.ScrollEvent{X: list.X + 50, Y: list.Y + 80, DeltaY: list.Height, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if palette.scroll == 0 || palette.selected != 2 {
		t.Fatalf("scrolling should move the list without changing the selection: scroll %v row %d", palette.scroll, palette.selected)
	}
	target := hitConnectPickList.At(int(last.ID))
	row := commandPaletteRow(t, state, target)
	pencil := connectPickEdit(target)
	hoverPickerHit(t, driver, pencil)
	if palette.selected != row {
		t.Fatalf("hover after scrolling selected row %d, want %d", palette.selected, row)
	}
	if err := driver.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	state.Click(hitNewTab)
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	hoverPickerHit(t, driver, hitCommandPaletteItems.At(row-1))
	hoverPickerHit(t, driver, pencil)
	if palette.selected != row {
		t.Fatalf("hover after reopening selected row %d, want %d", palette.selected, row)
	}
	clickPaintedHit(t, driver, pencil)
	if state.modal != modalNewHost || state.hostDialogID != last.ID {
		t.Fatalf("the pencil should edit host %d without making a connection: modal %d host %d", last.ID, state.modal, state.hostDialogID)
	}
}

func TestConnectPickerHoverOverShellPickerArrow(t *testing.T) {
	state := newTestState(t, testOptions(t))
	withShellChoices(t, state, []localshell.Choice{{Name: "sh", Path: "/bin/sh", Default: true}, {Name: "bash", Path: "/bin/bash"}}, nil)
	state.Click(hitNewTab)
	driver := modalEventDriver(t, state)
	hoverPickerHit(t, driver, hitCommandPaletteItems.At(commandPaletteRow(t, state, hitConnectPickList.At(int(state.hosts[0].ID)))))
	hoverPickerHit(t, driver, hitConnectPickShellPicker)
	if state.commandPalette.selected != commandPaletteRow(t, state, hitConnectPickLocal) {
		t.Fatalf("moving over the shell picker arrow left row %d selected", state.commandPalette.selected)
	}
	clickPaintedHit(t, driver, hitConnectPickShellPicker)
	if !state.commandPalette.localShells {
		t.Fatal("clicking the shell picker arrow did not expand the list")
	}
}

func TestConnectPickerHoverOverShellShieldAfterKeyboardNavigation(t *testing.T) {
	options := testOptions(t)
	options.StartElevated = func([]string) error {
		t.Error("hovering a shield started a terminal")
		return nil
	}
	state := newTestState(t, options)
	withShellChoices(t, state, []localshell.Choice{{Name: "sh", Path: "/bin/sh", Default: true}, {Name: "bash", Path: "/bin/bash"}}, nil)
	state.localShellsExpanded = true
	state.Click(hitNewTab)
	driver := modalEventDriver(t, state)
	palette := &state.commandPalette
	for _, target := range []gfx.ID{hitConnectPickLocal, hitConnectPickShells.At(0)} {
		row := commandPaletteRow(t, state, target)
		hoverPickerHit(t, driver, hitCommandPaletteItems.At(row))
		if err := driver.Key(gfx.KeyDown, 0); err != nil {
			t.Fatal(err)
		}
		if palette.selected == row {
			t.Fatalf("the stationary pointer overrode the Down key on row %d", row)
		}
		hoverPickerHit(t, driver, connectPickElevated(target))
		if palette.selected != row {
			t.Fatalf("hovering the shield selected row %d, want %d", palette.selected, row)
		}
	}
}
