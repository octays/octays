package workbench

import (
	"testing"

	"github.com/vivaui/viva/gfx"
	"octays/internal/i18n"
)

func TestHideAppNavigationSettingIsAboveTheSidebarPages(t *testing.T) {
	for _, language := range []i18n.Language{i18n.English, i18n.Chinese} {
		state := newTestState(t, freshOptions(t))
		state.setLanguage(language)
		openGeneralSettings(state)
		size := gfx.Size{Width: 640, Height: 480}
		canvas, _ := paintAt(state, size)
		if _, ok := hitByID(canvas, hitSettingsHideAppNavigation); ok {
			t.Fatal("the old general-page control is still visible")
		}
		state.Click(hitSidebarSettingsOpen)
		driver := paneDriver(t, state, size)
		toggle := hitOf(t, driver, hitSettingsHideAppNavigation).Bounds
		if toggle.Bottom() > state.sidebarEditor.list.Rect().Y {
			t.Fatal("the visibility switch overlaps the list")
		}
		before := state.hiddenNav
		if err := driver.Click(toggle.X+toggle.Width/2, toggle.Y+toggle.Height/2); err != nil {
			t.Fatal(err)
		}
		if !state.snapshot().HideAppNavigation || state.hiddenNav != before || state.modal != modalSidebarSettings {
			t.Fatal("the switch changed something other than the saved rail visibility")
		}
	}
}

func TestAppNavigationIsOptInAndReachableOnTheHostsPage(t *testing.T) {
	state := newTestState(t, freshOptions(t))
	state.Click(hitHome)
	if !state.navigationRailShown() || state.appNavigationButtonShown() {
		t.Fatal("the default changed the application navigation")
	}
	state.restoreSettings(savedState{HideAppNavigation: true, Toolbars: &savedToolbars{Window: []toolbarEntry{
		{Key: "settings", Enabled: true},
		{Key: "local-terminal", Enabled: false},
	}}})
	for _, width := range []float32{520, 1100} {
		canvas, _ := paintAt(state, gfx.Size{Width: width, Height: 760})
		nav, shown := hitByID(canvas, hitAppNavigation)
		settings, ready := hitByID(canvas, hitWindowSettings)
		if !shown || !ready || nav.Bounds.X < settings.Bounds.Right() || nav.Bounds.Right() > width {
			t.Fatalf("navigation and settings must fit at width %v, navigation=%+v settings=%+v", width, nav.Bounds, settings.Bounds)
		}
		if _, shown := hitByID(canvas, hitWindowLocalTerminal); shown {
			t.Fatal("hiding navigation ignored the saved toolbar preferences")
		}
	}
	driver := paneDriver(t, state, panelWide)
	hit := hitOf(t, driver, hitAppNavigation).Bounds
	if state.navigationRailShown() {
		t.Fatal("the navigation rail occupied room with the preference enabled")
	}
	if err := driver.Click(hit.X+hit.Width/2, hit.Y+hit.Height/2); err != nil {
		t.Fatal(err)
	}
	if !state.navigationRailShown() || !state.paintsHostsPage() {
		t.Fatal("the recovery button did not reveal navigation on the standard hosts page")
	}
	if err := driver.Click(hit.X+hit.Width/2, hit.Y+hit.Height/2); err != nil {
		t.Fatal(err)
	}
	if state.navigationRailShown() || !state.snapshot().HideAppNavigation {
		t.Fatal("the temporary reveal changed the saved preference")
	}
}

func TestAppNavigationMenuDoesNotResizeOrCloseRDP(t *testing.T) {
	state, session, server, _, screen := followState(t, 1, true, panelWide)
	state.appNavigation.hide = true
	screen.paint(panelWide, 0)
	conn := session.conn
	driver := paneDriver(t, state, panelWide)
	hit := hitOf(t, driver, hitAppNavigation).Bounds
	area, requests := session.desk.area, len(server.asked())
	if err := driver.Click(hit.X+hit.Width/2, hit.Y+hit.Height/2); err != nil {
		t.Fatal(err)
	}
	if !state.appNavigation.menu || session.desk.area != area || len(server.asked()) != requests || session.conn != conn || !state.terminalPage() {
		t.Fatal("opening navigation interrupted the current desktop")
	}
	if err := driver.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if state.appNavigation.menu || session.desk.ended || session.desk.area != area || state.activeSessionID != session.ID {
		t.Fatal("dismissing navigation did not preserve the desktop")
	}
}

func TestHiddenAppNavigationKeepsVerticalSessionTabs(t *testing.T) {
	state, _ := panelState(t, nil)
	state.appNavigation.hide = true
	state.tabOrientation = tabsVertical
	state.Click(hitHome)
	canvas, _ := paintAt(state, panelWide)
	if !state.verticalTabsInRail() || !state.navigationRailShown() || state.navPageShown(navPageHosts) {
		t.Fatal("the application pages and session tabs should have independent visibility")
	}
	if _, ok := hitByID(canvas, hitAppNavigation); !ok {
		t.Fatal("application pages are unreachable when the session tabs are vertical")
	}
}

func TestSidebarCollapsesToNamedIconsAndReturnsItsWidthToThePage(t *testing.T) {
	state := newTestState(t, freshOptions(t))
	driver := paneDriver(t, state, panelWide)
	before := state.chrome.workspaceSlot.Rect()
	click := func(id gfx.ID) {
		t.Helper()
		r := hitOf(t, driver, id).Bounds
		if err := driver.Click(r.X+r.Width/2, r.Y+r.Height/2); err != nil {
			t.Fatal(err)
		}
	}
	click(hitNavCollapse)
	after := state.chrome.workspaceSlot.Rect()
	if after.Width-before.Width != navigationWidth-compactNavigationWidth || after.Right() != before.Right() {
		t.Fatalf("workspace before %+v, after %+v", before, after)
	}
	click(hitStorage)
	selected := hitOf(t, driver, hitStorage)
	if !selected.Selected || selected.Hint != state.messages.Storage.Title || !state.snapshot().NavCollapsed {
		t.Fatalf("collapsed storage row %+v, saved collapse %v", selected, state.snapshot().NavCollapsed)
	}
	for _, label := range driver.Snapshot().Texts {
		if label.Value == selected.Label && label.Bounds.X < selected.Bounds.Right() {
			t.Fatal("storage label still visible in collapsed sidebar")
		}
	}
	if toggle := hitOf(t, driver, hitNavCollapse); toggle.Expanded || toggle.Label != state.messages.ExpandSidebar {
		t.Fatalf("collapsed toggle %+v", toggle)
	}
	click(hitNavCollapse)
	if state.navigationRailWidth() != navigationWidth || state.chrome.workspaceSlot.Rect().Width != before.Width {
		t.Fatal("expanding did not restore the workspace width")
	}
}

func TestHomeReturnsToLastSidebarPageAcrossTerminalTabs(t *testing.T) {
	state, _ := panelState(t, nil)
	tab := hitTabList.At(int(state.deck.ActiveWorkspace()))
	for _, page := range []navPage{navPageWorkspaces, navPageSessionLogs, navPageSnippets, navPageHosts, navPageKeychain} {
		item, _ := sidebarPageFor(page)
		state.Click(item.id)
		state.Click(tab)
		if state.activeSection != sectionTerminal {
			t.Fatalf("did not switch to terminal from %s", page.key())
		}
		state.Click(hitHome)
		if state.activeSection != item.section {
			t.Fatalf("return from terminal opened section %d, want %s", state.activeSection, page.key())
		}
	}
	state.Click(tab)
	state.hiddenNav = state.hiddenNav.set(navPageKeychain, true)
	state.Click(hitHome)
	if state.activeSection != sectionHosts {
		t.Fatal("a hidden sidebar page should fall back to hosts")
	}
}
