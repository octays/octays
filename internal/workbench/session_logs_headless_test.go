//go:build darwin || windows || linux

package workbench

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"octays/internal/i18n"
	"octays/internal/sessionlog"
)

// The session-log page through a headless window: the same paint and input paths
// a real window takes, at the standard and the stress size, in both languages and
// both themes.

// openSessionLogsWindow starts a headless window on a state that already shows
// the page with the seeded journal. OnWake is the production wake path, so
// typing into the native search field becomes a query exactly as it does in a
// window.
func openSessionLogsWindow(t *testing.T, state *State, size gfx.Size) *headless.Session {
	return openSessionLogsWindowWithInvalidator(t, state, size, nil)
}

func openSessionLogsWindowWithInvalidator(t *testing.T, state *State, size gfx.Size, invalidator *app.Invalidator) *headless.Session {
	t.Helper()
	view, err := headless.Open(state.WindowConfig(app.Config{
		Title: "Session Logs", Width: int(size.Width), Height: int(size.Height), Tree: Tree(),
		Invalidator: invalidator,
		Paint:       state.Paint, OnPointer: state.Pointer, OnKey: state.Key,
		OnShortcut: state.Shortcut, OnScroll: state.Scroll, OnResize: state.Resize, OnWake: state.Wake,
		TextInput: func(context app.TextInputContext) *app.TextInput {
			if editor := state.EditorFor(context.ID); editor != nil {
				return &app.TextInput{Editor: editor, NavigationKeys: context.NavigationKeys}
			}
			return nil
		},
	}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { view.Close() })
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestSessionLogsNativeIdleMidnightRefresh(t *testing.T) {
	for _, zone := range []string{"UTC", "America/Santiago"} {
		t.Run(zone, func(t *testing.T) { testSessionLogsIdleMidnightRefresh(t, zone) })
	}
}

func testSessionLogsIdleMidnightRefresh(t *testing.T, zone string) {
	t.Helper()
	t.Setenv("TZ", zone)
	location, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	var invalidator app.Invalidator
	options := sessionLogsTestOptions(t)
	options.Invalidate = invalidator.Invalidate
	before := time.Date(2026, 9, 5, 23, 59, 59, 0, location)
	var started atomic.Pointer[time.Time]
	options.WallNow = func() time.Time {
		if start := started.Load(); start != nil {
			return before.Add(time.Since(*start))
		}
		return before
	}
	state := newTestState(t, options)
	sessionLogsInsert(t, state, sessionlog.Record{ID: "before-midnight", RunID: "run", Host: "host", Protocol: sessionlog.ProtocolSSH, StartedAt: before.Add(-time.Hour)}, sessionlog.StatusEnded, sessionlog.ReasonUserClosed, before)
	state.sessionLogs.view.timeRange = sessionLogTimeToday
	state.openSessionLogs()
	sessionLogsWait(t, state)
	view := openSessionLogsWindowWithInvalidator(t, state, gfx.Size{Width: 1180, Height: 807}, &invalidator)
	if state.sessionLogs.view.matched != 1 {
		t.Fatal("initial today row missing")
	}
	start := time.Now()
	started.Store(&start)
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-view.Driver().Wakes():
			if err := view.Driver().Pump(); err != nil {
				t.Fatal(err)
			}
			if !state.sessionLogs.view.loading && state.sessionLogs.view.matched == 0 {
				return
			}
		case <-deadline.C:
			t.Fatal("idle native page did not refresh at midnight")
		}
	}
}

// sessionLogsSettle lets the page's queued query finish and repaints the frame
// with what it produced. A real window is woken by the completion; here the
// resize to the same size is the redraw that runs the wake path and repaints.
func sessionLogsSettle(t *testing.T, view *headless.Session, state *State) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		state.pumpSessionLogs()
		painted := &state.sessionLogs.view
		if !painted.loading && !painted.loadingMore && !painted.eventsLoad {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the session log page did not settle")
		}
		time.Sleep(time.Millisecond)
	}
	snapshot := view.Snapshot()
	if err := view.Resize(snapshot.Width, snapshot.Height); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
}

// windowHitInside reports whether every painted control of the page is inside
// the window, which is what keeps it clickable at the stress size.
func windowHitsInside(t *testing.T, view *headless.Session, size gfx.Size) {
	t.Helper()
	for _, hit := range view.Snapshot().Hits {
		if hit.ID.IsZero() || hit.Block {
			continue
		}
		bounds := hit.Bounds
		if bounds.X < 0 || bounds.Y < 0 || bounds.X+bounds.Width > size.Width || bounds.Y+bounds.Height > size.Height {
			t.Fatalf("hit %q at %+v leaves the %v window", hit.Label, bounds, size)
		}
	}
}

// hasHitLabel reports whether a control with that accessible name is painted.
// Labels are what assistive technology reads, not always what is drawn: a
// filter trigger draws its value and names itself after the filter.
func hasHitLabel(view *headless.Session, label string) bool {
	for _, hit := range view.Snapshot().Hits {
		if hit.Label == label {
			return true
		}
	}
	return false
}

// textAt finds the painted text value inside a row, for the icon-alignment
// check between two navigation rows.
func textAt(texts []gfx.Text, value string, row gfx.Rect) (gfx.Text, bool) {
	for _, text := range texts {
		if text.Value == value && text.Bounds.X >= row.X && text.Bounds.Y >= row.Y &&
			text.Bounds.X+text.Bounds.Width <= row.X+row.Width &&
			text.Bounds.Y+text.Bounds.Height <= row.Y+row.Height {
			return text, true
		}
	}
	return gfx.Text{}, false
}

// The page paints at both window sizes, in both themes and languages: readable
// text, a navigation row aligned with its siblings, and a detail panel that
// switches rows with the pointer.
func TestSessionLogsNativeLayout(t *testing.T) {
	sizes := []gfx.Size{{Width: 1400, Height: 900}, {Width: 1180, Height: 807}, {Width: 760, Height: 620}}
	for _, size := range sizes {
		for _, language := range []i18n.Language{i18n.English, i18n.Chinese} {
			for _, look := range []appearance{appearanceDark, appearanceLight} {
				name := fmt.Sprintf("%gx%g/%v/%v", size.Width, size.Height, language, look)
				t.Run(name, func(t *testing.T) {
					state := newTestState(t, sessionLogsTestOptions(t))
					sessionLogsSeed(t, state)
					state.setLanguage(language)
					state.setAppearance(look)
					state.openSessionLogs()
					sessionLogsWait(t, state)
					view := openSessionLogsWindow(t, state, size)
					m := state.messages.SessionLogs

					windowHitsInside(t, view, size)
					sessionLogsScreenshot(t, view, fmt.Sprintf("%gx%g-%v-%v-list", size.Width, size.Height, language, look))

					snapshot := view.Snapshot()
					nav, ok := view.Hit(m.Title)
					if !ok || nav.Role != gfx.RoleMenuItem || !nav.Selected {
						t.Fatalf("the sidebar row = %+v, ok=%v", nav, ok)
					}
					// The row matches the Workspaces row it follows, and its label
					// starts where that row's label does.
					workspaces, ok := view.Hit(state.messages.NavWorkspaces)
					if !ok {
						t.Fatal("the sidebar has no workspaces row")
					}
					if nav.Bounds.Width != workspaces.Bounds.Width || nav.Bounds.Height != workspaces.Bounds.Height {
						t.Fatalf("the session-log row %+v does not match the workspaces row %+v", nav.Bounds, workspaces.Bounds)
					}
					if gap := nav.Bounds.Y - workspaces.Bounds.Y; gap != 40 {
						t.Fatalf("the session-log row is %g below Workspaces, want the sidebar's 40", gap)
					}
					navText, ok := textAt(snapshot.Texts, m.Title, nav.Bounds)
					if !ok {
						t.Fatalf("the sidebar row's label is not painted: %+v", snapshot.Texts)
					}
					workspacesText, ok := textAt(snapshot.Texts, state.messages.NavWorkspaces, workspaces.Bounds)
					if !ok {
						t.Fatal("the workspaces row's label is not painted")
					}
					if navText.Bounds.X != workspacesText.Bounds.X {
						t.Fatalf("the labels start at %g and %g, so the icons are not aligned", navText.Bounds.X, workspacesText.Bounds.X)
					}

					// Everything the user needs to read is painted, and every
					// control says what it does.
					for _, want := range []string{m.Title, m.ColumnTarget, m.ColumnWhen, m.ColumnStatus} {
						if !view.HasText(want) {
							t.Errorf("%q is not painted", want)
						}
					}
					for _, want := range []string{m.Search, m.FilterTime, m.FilterStatus, m.FilterProtocol, m.FilterFavorite} {
						if !hasHitLabel(view, want) {
							t.Errorf("no control is named %q", want)
						}
					}
					// Where the filters leave the search row, the row below it is a
					// toolbar gap away: a crowded page does not squeeze them together.
					if search, ok := view.Hit(m.Search); ok {
						if below, ok := view.Hit(m.FilterTime); ok && below.Bounds.Y != search.Bounds.Y {
							if gap := below.Bounds.Y - (search.Bounds.Y + search.Bounds.Height); gap < sessionLogToolbarGap-0.5 {
								t.Errorf("the filter row is %g below the search box, want at least %g", gap, sessionLogToolbarGap)
							}
						}
					}
					for _, host := range []string{"web-01", "rack-02", "db-01"} {
						if !view.HasText(host) {
							t.Errorf("the row for %q is not painted", host)
						}
					}
					if state.sessionLogs.view.countText == "" || !view.HasText(state.sessionLogs.view.countText) {
						t.Errorf("the result count is not painted")
					}

					// Selecting one row opens its details in a drawer over the right
					// edge of the table. Closing it leaves the row selected, and
					// selecting another row then switches the details to it.
					if err := view.ClickLabel("web-01 · alice"); err != nil {
						t.Fatal(err)
					}
					sessionLogsSettle(t, view, state)
					if state.sessionLogs.view.selected != "log-00" || !state.sessionLogs.view.detailOpen {
						t.Fatalf("clicking a row selected %q, open=%v", state.sessionLogs.view.selected, state.sessionLogs.view.detailOpen)
					}
					if !view.HasText(m.Details) || !view.HasText(m.FieldStarted) {
						t.Fatalf("the detail panel is not painted: %+v", view.Texts())
					}
					if !view.HasText("10.0.0.1") {
						t.Fatalf("the detail panel does not show the record's address: %v", view.Texts())
					}
					if !hasHitLabel(view, m.CloseDetail) {
						t.Fatal("the detail drawer has no close button")
					}
					sessionLogsScreenshot(t, view, fmt.Sprintf("%gx%g-%v-%v-detail", size.Width, size.Height, language, look))
					if err := view.ClickLabel(m.CloseDetail); err != nil {
						t.Fatal(err)
					}
					if err := view.Rest(); err != nil {
						t.Fatal(err)
					}
					if state.sessionLogs.view.detailOpen || state.sessionLogs.view.selected != "log-00" {
						t.Fatalf("closing the drawer: open=%v selected=%q", state.sessionLogs.view.detailOpen, state.sessionLogs.view.selected)
					}
					if err := view.ClickLabel("db-01 · bob"); err != nil {
						t.Fatal(err)
					}
					sessionLogsSettle(t, view, state)
					if state.sessionLogs.view.selected != "log-01" || !state.sessionLogs.view.detailOpen {
						t.Fatalf("clicking the second row selected %q, open=%v", state.sessionLogs.view.selected, state.sessionLogs.view.detailOpen)
					}
					detailTexts := view.Texts()
					if !contains(detailTexts, "10.0.0.2") {
						t.Fatalf("the detail panel did not follow the selection: %v", detailTexts)
					}
					if contains(detailTexts, "10.0.0.1") {
						t.Fatalf("the previous record's address is still painted: %v", detailTexts)
					}
					if err := view.ClickLabel(m.CloseDetail); err != nil {
						t.Fatal(err)
					}
					if err := view.Rest(); err != nil {
						t.Fatal(err)
					}

					if dir := os.Getenv("OCTAYS_SESSION_LOGS_SCREENSHOTS"); dir != "" {
						path := filepath.Join(dir, fmt.Sprintf("session-logs-%gx%g-%v-%v.png", size.Width, size.Height, language, look))
						if err := view.Screenshot(path); err != nil {
							t.Logf("screenshot unavailable without the offscreen renderer: %v", err)
						}
					}
				})
			}
		}
	}
}

// The details open in a drawer, so the table stays where it was. A click on the
// selected row whose details were closed opens them again, and the arrows move
// the selection without opening anything.
func TestSessionLogsNativeReclickReopensDetail(t *testing.T) {
	state := newTestState(t, sessionLogsTestOptions(t))
	sessionLogsSeed(t, state)
	state.openSessionLogs()
	sessionLogsWait(t, state)
	view := openSessionLogsWindow(t, state, gfx.Size{Width: 1180, Height: 807})
	m := state.messages.SessionLogs
	// whenX is where the table's second column starts.
	whenX := func() float32 {
		t.Helper()
		for _, text := range view.Snapshot().Texts {
			if text.Value == m.ColumnWhen {
				return text.Bounds.X
			}
		}
		t.Fatalf("the %q heading is not painted", m.ColumnWhen)
		return 0
	}
	open := func() {
		t.Helper()
		if err := view.ClickLabel("web-01 · alice"); err != nil {
			t.Fatal(err)
		}
		sessionLogsSettle(t, view, state)
		if state.sessionLogs.view.selected != "log-00" || !state.sessionLogs.view.detailOpen {
			t.Fatalf("clicking the row selected %q, open=%v", state.sessionLogs.view.selected, state.sessionLogs.view.detailOpen)
		}
	}
	closeDetail := func() {
		t.Helper()
		if err := view.ClickLabel(m.CloseDetail); err != nil {
			t.Fatal(err)
		}
		if err := view.Rest(); err != nil {
			t.Fatal(err)
		}
		if state.sessionLogs.view.detailOpen || state.sessionLogs.view.selected != "log-00" {
			t.Fatalf("closing the drawer: open=%v selected=%q", state.sessionLogs.view.detailOpen, state.sessionLogs.view.selected)
		}
	}

	closedWidth, closedWhen := state.sessionLogs.view.tableWidth, whenX()
	// Opening the drawer does not move the table or narrow its columns.
	open()
	if width := state.sessionLogs.view.tableWidth; width != closedWidth || whenX() != closedWhen {
		t.Fatalf("with the drawer open the table is %g wide (was %g) and its second column starts at %g (was %g)",
			width, closedWidth, whenX(), closedWhen)
	}
	closeDetail()

	// The row stays selected, and a click on it opens the details again.
	open()
	closeDetail()

	// Escape closes the drawer from the control it gave the keyboard, and the
	// row is still selected.
	open()
	if err := view.Keys("Escape"); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if state.sessionLogs.view.detailOpen || state.sessionLogs.view.selected != "log-00" {
		t.Fatalf("Escape: open=%v selected=%q", state.sessionLogs.view.detailOpen, state.sessionLogs.view.selected)
	}

	// The arrows move the selection without opening anything.
	before := state.sessionLogs.view.rowsList.Selected()
	if err := view.Keys("Down"); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if after := state.sessionLogs.view.rowsList.Selected(); after == before {
		t.Fatalf("ArrowDown left the list on row %d", after)
	}
	if state.sessionLogs.view.detailOpen {
		t.Fatal("ArrowDown opened the detail drawer")
	}
}

func sessionLogsScreenshot(t *testing.T, view *headless.Session, name string) {
	t.Helper()
	dir := os.Getenv("OCTAYS_SESSIONLOG_SCREENSHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := view.Screenshot(filepath.Join(dir, name+".png")); err != nil {
		t.Fatal(err)
	}
}

func TestSessionLogsNativeP1Actions(t *testing.T) {
	state := sessionLogsState(t, true)
	state.setLanguage(i18n.Chinese)
	state.setAppearance(appearanceDark)
	size := gfx.Size{Width: 1180, Height: 807}
	view := openSessionLogsWindow(t, state, size)
	m := state.messages.SessionLogs
	if err := view.ClickLabel(state.sessionLogs.view.page[1].favoriteLabel); err != nil {
		t.Fatal(err)
	}
	sessionLogsWaitFor(t, state, func() bool { r, _ := state.sessionLogRecord("log-05"); return r.Favorite })
	sessionLogsSettle(t, view, state)
	if state.sessionLogs.view.selected != "" {
		t.Fatal("native favorite click also selected the row")
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if err := view.ClickLabel(state.sessionLogs.view.page[1].favoriteLabel); err != nil {
		t.Fatal(err)
	}
	sessionLogsWaitFor(t, state, func() bool { r, _ := state.sessionLogRecord("log-05"); return !r.Favorite })
	sessionLogsSettle(t, view, state)
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if err := view.ClickLabel(state.sessionLogs.view.page[1].favoriteLabel); err != nil {
		t.Fatal(err)
	}
	sessionLogsWaitFor(t, state, func() bool { r, _ := state.sessionLogRecord("log-05"); return r.Favorite })
	sessionLogsSettle(t, view, state)
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if err := view.ClickLabel(m.More); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	windowHitsInside(t, view, size)
	sessionLogsScreenshot(t, view, "p1-more-menu")
	for _, hit := range view.Snapshot().Hits {
		if hit.ID == hitSessionLogsMore && hit.Disabled {
			t.Fatal("open menu disabled its trigger")
		}
	}
	// Escape closes the popup; its own trigger then opens it again.
	if err := view.Keys("escape"); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if state.sessionLogs.view.moreMenu {
		t.Fatal("more trigger did not close its menu")
	}
	if err := view.ClickLabel(m.More); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if err := view.ClickLabel(m.ClearAll); err != nil {
		t.Fatal(err)
	}
	sessionLogsWaitFor(t, state, func() bool { return state.form.description != m.Loading })
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state.form.description, "6") || !strings.Contains(state.form.description, "1") {
		t.Fatalf("native confirmation hides scope: %q", state.form.description)
	}
	sessionLogsScreenshot(t, view, "p1-clear-confirmation")
	if err := view.ClickLabel(state.messages.Cancel); err != nil {
		t.Fatal(err)
	}
	if len(sessionLogRows(t, state)) != 6 {
		t.Fatal("canceling a native cleanup changed the records")
	}
}

func TestSessionLogsNativeP2QueryActions(t *testing.T) {
	state := sessionLogsState(t, true)
	state.setLanguage(i18n.English)
	state.setAppearance(appearanceLight)
	size := gfx.Size{Width: 760, Height: 620}
	view := openSessionLogsWindow(t, state, size)
	m := state.messages.SessionLogs
	if err := view.ClickLabel(m.FilterSort); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if err := view.ClickLabel(m.SortLongest); err != nil {
		t.Fatal(err)
	}
	sessionLogsSettle(t, view, state)
	if state.sessionLogs.view.query.Sort != sessionlog.SortDurationDesc || !view.HasText(m.ColumnDuration) {
		t.Fatal("duration ordering hides its comparison value in the narrow table")
	}
	windowHitsInside(t, view, size)
	sessionLogsScreenshot(t, view, "p2-duration-order")
	if err := view.ClickLabel(m.FilterTime); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if err := view.ClickLabel(m.TimeCustom); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if err := view.ClickLabel(m.DateFrom); err != nil {
		t.Fatal(err)
	}
	if err := view.Keys("cmd+a"); err != nil {
		t.Fatal(err)
	}
	if err := view.Type("not-a-date"); err != nil {
		t.Fatal(err)
	}
	if err := view.ClickLabel(m.ApplyRange); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if state.modal != modalForm || state.form.dialogError == "" {
		t.Fatal("invalid native range did not retain its validation state")
	}
	sessionLogsScreenshot(t, view, "p2-custom-invalid")
	for _, label := range []string{m.DateFrom, m.DateThrough} {
		if err := view.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
		if err := view.Keys("cmd+a"); err != nil {
			t.Fatal(err)
		}
		if err := view.Type("2026-10-30"); err != nil {
			t.Fatal(err)
		}
	}
	if err := view.ClickLabel(m.ApplyRange); err != nil {
		t.Fatal(err)
	}
	sessionLogsSettle(t, view, state)
	if state.modal != modalNone || len(state.sessionLogs.view.page) != 3 || state.sessionLogs.view.total != 6 {
		t.Fatal("native custom date range did not reach the query")
	}
	windowHitsInside(t, view, size)
	sessionLogsScreenshot(t, view, "p2-custom-range")
}

// Typing into the native field filters the page, Escape empties it, and the
// keyboard walks the filters and rows in the order they are painted.
func TestSessionLogsNativeKeyboardFlow(t *testing.T) {
	size := gfx.Size{Width: 1400, Height: 900}
	state := newTestState(t, sessionLogsTestOptions(t))
	sessionLogsSeed(t, state)
	state.openSessionLogs()
	sessionLogsWait(t, state)
	view := openSessionLogsWindow(t, state, size)
	m := state.messages.SessionLogs

	if err := view.ClickLabel(m.Search); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if focused := view.Snapshot().Focused; focused != hitSessionLogsSearch {
		t.Fatalf("clicking the search box focused %v", focused)
	}
	if err := view.Type("db-01"); err != nil {
		t.Fatal(err)
	}
	sessionLogsSettle(t, view, state)
	if got := state.sessionLogs.view.appliedSearch; got != "db-01" {
		t.Fatalf("the typed search did not reach the query: %q", got)
	}
	if got := len(state.sessionLogs.view.page); got != 1 {
		t.Fatalf("the typed search left %d rows", got)
	}
	// Escape in the field clears it and brings the rows back.
	if err := view.Keys("escape"); err != nil {
		t.Fatal(err)
	}
	sessionLogsSettle(t, view, state)
	if state.sessionLogs.view.search.RuneCount() != 0 || len(state.sessionLogs.view.page) != 6 {
		t.Fatalf("Escape left search=%q rows=%d", state.sessionLogs.view.search.String(), len(state.sessionLogs.view.page))
	}
	// Tab leaves the field and reaches the page's own controls.
	if err := view.ClickLabel(m.Search); err != nil {
		t.Fatal(err)
	}
	if err := view.Keys("tab"); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	focused := view.Snapshot().Focused
	if !tree.Within(focused.Scope(), sessionLogHits) {
		t.Fatalf("Tab left the page: %v", focused)
	}
	// The filters open from the keyboard and apply a choice.
	if err := view.ClickLabel(m.FilterStatus); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	if state.sessionLogs.view.filterMenu == sessionLogFilterNone {
		t.Fatal("the status filter did not open")
	}
	if err := view.Keys("down"); err != nil {
		t.Fatal(err)
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	// Arrow navigation puts the keyboard in the menu: the first Down reaches
	// the first choice.
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	focused = view.Snapshot().Focused
	var focusedRow gfx.Hit
	for _, hit := range view.Snapshot().Hits {
		if hit.ID == focused {
			focusedRow = hit
		}
	}
	if focusedRow.Role != gfx.RoleMenuItem || focusedRow.Label != state.messages.SessionLogs.StatusAll {
		t.Fatalf("Down did not reach the filter's first choice: %v", focused)
	}
	if err := view.ClickLabel(state.messages.SessionLogs.StatusFailed); err != nil {
		t.Fatal(err)
	}
	sessionLogsSettle(t, view, state)
	if state.sessionLogs.view.filterMenu != sessionLogFilterNone {
		t.Fatal("the filter menu stayed open after a choice")
	}
	if state.sessionLogs.view.query.Status == nil || *state.sessionLogs.view.query.Status != sessionlog.StatusFailed {
		t.Fatalf("the filter choice did not reach the query: %+v", state.sessionLogs.view.query)
	}
}

// A warm paint does no database work and allocates nothing: the page's strings
// are prepared off the paint path, and only the query completion replaces them.
func TestSessionLogsNativePaintIsInert(t *testing.T) {
	size := gfx.Size{Width: 1400, Height: 900}
	state := newTestState(t, sessionLogsTestOptions(t))
	sessionLogsSeed(t, state)
	state.openSessionLogs()
	sessionLogsWait(t, state)
	view := openSessionLogsWindow(t, state, size)
	if err := view.ClickLabel("web-01 · alice"); err != nil {
		t.Fatal(err)
	}
	sessionLogsSettle(t, view, state)

	generation := state.sessionLogs.requestGeneration
	loading := state.sessionLogs.view.loading
	var canvas gfx.Canvas
	state.Paint(&canvas, size)
	allocations := testing.AllocsPerRun(20, func() {
		canvas.Reset()
		state.Paint(&canvas, size)
	})
	if allocations != 0 {
		t.Fatalf("the native page paints %v allocations once warm", allocations)
	}
	if state.sessionLogs.requestGeneration != generation || state.sessionLogs.view.loading != loading {
		t.Fatal("a paint asked the store for a page")
	}
	select {
	case result := <-state.sessionLogs.results:
		t.Fatalf("a paint produced a store result: %+v", result)
	default:
	}
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	windowHitsInside(t, view, size)
}

// TestSessionLogsPinnedHeaderOpaque: the date heading stays pinned over the rows
// that scroll beneath it, so it paints an opaque background of its own in both
// themes. A selected row passes right behind it, selection fill and cell text
// alike.
func TestSessionLogsPinnedHeaderOpaque(t *testing.T) {
	for _, mode := range []appearance{appearanceDark, appearanceLight} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			state := newTestState(t, sessionLogsTestOptions(t))
			state.setAppearance(mode)
			base := sessionLogsTestNow.Add(-72 * time.Hour)
			const total = 30
			for i := 0; i < total; i++ {
				record := sessionlog.Record{
					ID: fmt.Sprintf("opaque-%02d", i), RunID: "run-test",
					Host: "WWWWWWWWWWWWWWWWWWWW", Address: "10.0.0.1", Account: "root", Port: 22,
					Protocol: sessionlog.ProtocolSSH, StartedAt: base.Add(-time.Duration(i) * time.Minute),
				}
				sessionLogsInsert(t, state, record, sessionlog.StatusEnded, sessionlog.ReasonUserClosed, record.StartedAt.Add(30*time.Second))
			}
			state.openSessionLogs()
			sessionLogsWait(t, state)
			if len(state.sessionLogs.view.page) < total {
				t.Fatalf("expected %d loaded session log records, got %d", total, len(state.sessionLogs.view.page))
			}
			view := openSessionLogsWindow(t, state, gfx.Size{Width: 1253, Height: 727})

			m := state.messages.SessionLogs
			var whenBounds, dateBounds gfx.Rect
			for _, text := range view.Snapshot().Texts {
				if text.Value == m.ColumnWhen && whenBounds.Width == 0 {
					whenBounds = text.Bounds
				}
				if text.Value == m.DateEarlier && dateBounds.Width == 0 {
					dateBounds = text.Bounds
				}
			}
			if whenBounds.Width == 0 || dateBounds.Width == 0 {
				t.Fatalf("missing header texts: when=%v date=%v", whenBounds, dateBounds)
			}

			// Keep a scrolled-under record selected so even blank gaps between
			// its cells carry a color distinct from pal.workspace.
			state.sessionLogs.view.selected = state.sessionLogs.view.page[3].id
			state.sessionLogs.view.detailOpen = false
			// Scroll down so the date heading is pinned and row 3 passes
			// directly behind it.
			rowHeight := state.Theme().Metrics.ControlHeight + 4
			targetOffset := sessionLogGroupHeight + 3*rowHeight + rowHeight/2
			if err := view.Scroll(gfx.ScrollEvent{
				X:      whenBounds.X + 20,
				Y:      whenBounds.Y + whenBounds.Height + 60,
				DeltaY: targetOffset,
			}); err != nil {
				t.Fatal(err)
			}
			if err := view.Rest(); err != nil {
				t.Fatal(err)
			}
			if state.sessionLogs.view.scrollRows < sessionLogGroupHeight {
				t.Fatalf("list did not scroll enough to pin header: offset=%g", state.sessionLogs.view.scrollRows)
			}

			img, err := view.Image()
			if errors.Is(err, headless.ErrNoRenderer) {
				t.Skip("headless offscreen renderer unavailable on this platform")
			}
			if err != nil {
				t.Fatalf("capture image: %v", err)
			}

			// Sample across the pinned heading band to the right of the heading
			// label (spanning the scrolled record's target and when cells).
			want := state.pal.workspace
			wantR := int(math.Round(float64(want.Red) * 255))
			wantG := int(math.Round(float64(want.Green) * 255))
			wantB := int(math.Round(float64(want.Blue) * 255))

			bandTop := int(math.Ceil(float64(whenBounds.Y+whenBounds.Height))) + 2
			bandBottom := int(math.Floor(float64(whenBounds.Y+whenBounds.Height+sessionLogGroupHeight))) - 2
			xStart := int(math.Ceil(float64(dateBounds.X+dateBounds.Width))) + 24
			xEnd := int(math.Floor(float64(whenBounds.X + 80)))
			if xEnd <= xStart || bandBottom <= bandTop {
				t.Fatalf("invalid sample rect: x=[%d,%d] y=[%d,%d] (when=%v date=%v)", xStart, xEnd, bandTop, bandBottom, whenBounds, dateBounds)
			}

			mismatches := 0
			var sampleX, sampleY int
			var sampleR, sampleG, sampleB uint8
			for y := bandTop; y <= bandBottom; y++ {
				for x := xStart; x <= xEnd; x++ {
					c := img.RGBAAt(x, y)
					dr := int(c.R) - wantR
					dg := int(c.G) - wantG
					db := int(c.B) - wantB
					if dr < -2 || dr > 2 || dg < -2 || dg > 2 || db < -2 || db > 2 {
						if mismatches == 0 {
							sampleX, sampleY = x, y
							sampleR, sampleG, sampleB = c.R, c.G, c.B
						}
						mismatches++
					}
				}
			}
			if mismatches > 0 {
				t.Fatalf("pinned heading leaked %d non-workspace pixels (first at %d,%d: got rgb(%d,%d,%d), want rgb(%d,%d,%d))",
					mismatches, sampleX, sampleY, sampleR, sampleG, sampleB, wantR, wantG, wantB)
			}
		})
	}
}
