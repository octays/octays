package workbench

import (
	"fmt"
	"slices"
	"testing"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"octays/internal/sshconn"
)

// forwardLabelText is where the forwards page paints a rule's label.
func forwardLabelText(t *testing.T, view *headless.Session, label string) gfx.Rect {
	t.Helper()
	for _, text := range view.Snapshot().Texts {
		if text.Value == label {
			return text.Bounds
		}
	}
	t.Fatalf("the forwards page does not paint %q", label)
	return gfx.Rect{}
}

// forwardRunning reports whether a forward runs, waits for its host or starts.
func forwardRunning(forward *forwardRecord) bool {
	return forward.runner != nil || forward.pending || forward.starting
}

// dragForwardRow presses a rule's label, moves the pointer down until the list
// carries the row and holds it below another rule, ready to be let go.
func dragForwardRow(t *testing.T, view *headless.Session, label, below string) (x, drop float32) {
	t.Helper()
	start, end := forwardLabelText(t, view, label), forwardLabelText(t, view, below)
	x, y := start.X+15, start.Y+8
	drop = end.Y + end.Height - 2
	for _, step := range []func() error{
		func() error { return view.Press(x, y) },
		func() error { return view.Move(x, y+12) },
		func() error { return view.Move(x, drop) },
		view.Frame,
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	return x, drop
}

func forwardLabels(state *State) []string {
	var names []string
	for _, forward := range state.forwards {
		names = append(names, forward.Label)
	}
	return names
}

func TestForwardListDragKeepsTheRunningForward(t *testing.T) {
	world, options := newWorld(t)
	state := newTestState(t, options)
	fake := connect(t, state, world)
	fake.set(func(status *sshconn.Status) { status.Phase = sshconn.PhaseConnected })
	state.Wake()
	addForwardRule(t, state, "Orders", freePort(t), "orders.test", 5432)
	addForwardRule(t, state, "Reports", freePort(t), "reports.test", 8080)
	addForwardRule(t, state, "Search", freePort(t), "search.test", 9200)
	state.activeSection = sectionForwards
	id := state.forwards[0].ID
	state.Click(hitForwardRowToggleList.At(int(id)))
	waitForward(t, state, func() bool { return state.forwards[0].runner != nil })
	runner := state.forwards[0].runner
	view := openCatalogWindow(t, state)
	start, end := forwardLabelText(t, view, "Orders"), forwardLabelText(t, view, "Search")
	x, y := start.X+15, start.Y+8
	drop := end.Y + end.Height - 2
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(view.Click(x, y))
	if state.selectedForwardID != id || state.forwards[0].runner != runner {
		t.Fatal("single click did not just select the row")
	}
	must(view.Press(x, y))
	must(view.Move(x, y+12))
	must(view.Move(x, drop))
	must(view.Frame())
	must(view.Release(x, drop))
	must(view.Rest())
	if got := forwardLabels(state); !slices.Equal(got, []string{"Reports", "Search", "Orders"}) ||
		state.forwards[2].ID != id || state.forwards[2].runner != runner || state.selectedForwardID != id {
		t.Fatalf("after drag: %v, selected %d", got, state.selectedForwardID)
	}

	// The next double-click must still target Orders at its new position.
	moved := forwardLabelText(t, view, "Orders")
	must(view.DoubleClick(moved.X+15, moved.Y+8))
	must(view.Rest())
	for index := range state.forwards {
		if forwardRunning(&state.forwards[index]) {
			t.Fatalf("%s active after double-clicking the moved Orders row", state.forwards[index].Label)
		}
	}

	// The record key changes with the port. The edited row keeps its place.
	port := freePort(t)
	state.Click(hitForwardRowEditList.At(int(state.forwards[0].ID)))
	replaceForwardField(state, hitForwardDialogLocalPort, fmt.Sprint(port))
	state.Click(hitForwardDialogSubmit)
	reopened := newTestState(t, options)
	if got := forwardLabels(reopened); !slices.Equal(got, []string{"Reports", "Search", "Orders"}) ||
		reopened.forwards[2].ID != id || reopened.forwards[0].LocalPort != port {
		t.Fatalf("forward order was lost on reload: %v", got)
	}
}

func TestForwardListDragCancelsWhenAnEditRemovesAnEarlierRule(t *testing.T) {
	options := testOptions(t)
	state := newTestState(t, options)
	for _, name := range []string{"Alpha", "Bravo", "Charlie", "Delta"} {
		addForwardRule(t, state, name, freePort(t), "example.test", 8080)
	}
	state.activeSection = sectionForwards
	view := openCatalogWindow(t, state)
	x, drop := dragForwardRow(t, view, "Bravo", "Delta")
	// Bravo's old row now holds Charlie. Releasing must not move it.
	state.removeForwardByID(state.forwards[0].ID)
	if err := view.Frame(); err != nil {
		t.Fatal(err)
	}
	if err := view.Release(x, drop); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	want := []string{"Bravo", "Charlie", "Delta"}
	if got := forwardLabels(state); !slices.Equal(got, want) {
		t.Errorf("after drop: order after removing Alpha = %v, want %v", got, want)
	}
	if got := forwardLabels(newTestState(t, options)); !slices.Equal(got, want) {
		t.Errorf("after reload: order after removing Alpha = %v, want %v", got, want)
	}
}

func TestForwardListDoubleClickTogglesOnlyThatRow(t *testing.T) {
	world, options := newWorld(t)
	state := newTestState(t, options)
	fake := connect(t, state, world)
	fake.set(func(status *sshconn.Status) { status.Phase = sshconn.PhaseConnected })
	state.Wake()
	addForwardRule(t, state, "Dashboard", freePort(t), "dashboard.test", 8443)
	addForwardRule(t, state, "Reports", freePort(t), "reports.test", 8080)
	state.activeSection = sectionForwards
	view := openCatalogWindow(t, state)
	row := forwardLabelText(t, view, "Dashboard")
	toggle := func() {
		t.Helper()
		if err := view.DoubleClick(row.X+10, row.Y+8); err != nil {
			t.Fatal(err)
		}
		if err := view.Rest(); err != nil {
			t.Fatal(err)
		}
	}
	toggle()
	waitForward(t, state, func() bool { return state.forwards[0].runner != nil })
	if forwardRunning(&state.forwards[1]) {
		t.Fatal("double-click started the second row as well")
	}
	// A list submission from the keyboard is not a pointer double-click.
	if err := view.Keys("Enter"); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if state.forwards[0].runner == nil || forwardRunning(&state.forwards[1]) {
		t.Fatalf("Enter changed the forwards: running %t %t", forwardRunning(&state.forwards[0]), forwardRunning(&state.forwards[1]))
	}
	toggle()
	if forwardRunning(&state.forwards[0]) || forwardRunning(&state.forwards[1]) {
		t.Fatalf("double-click did not stop the first row: running %t %t", forwardRunning(&state.forwards[0]), forwardRunning(&state.forwards[1]))
	}
}

func TestForwardListKeyboardAndDuplicateEndpoints(t *testing.T) {
	options := testOptions(t)
	state := newTestState(t, options)
	addForwardRule(t, state, "First", 18200, "same.test", 8080)
	addForwardRule(t, state, "Other", 18300, "other.test", 8080)
	addForwardRule(t, state, "Second", 18200, "same.test", 8080)
	state.activeSection = sectionForwards
	view := openCatalogWindow(t, state)
	row := forwardLabelText(t, view, "First")
	if err := view.Click(row.X+10, row.Y+8); err != nil {
		t.Fatal(err)
	}
	if err := view.Keys("Down"); err != nil {
		t.Fatal(err)
	}
	if state.selectedForwardID != state.forwards[1].ID {
		t.Fatalf("Down selected %v", state.selectedForwardID)
	}
	state.reorderForward([]int{2}, 0)
	restored := newTestState(t, options)
	if got := forwardLabels(restored); !slices.Equal(got, []string{"Second", "First", "Other"}) {
		t.Fatalf("duplicate endpoints: %v", got)
	}
}
