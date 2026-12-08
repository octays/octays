package workbench

import (
	"github.com/vivaui/viva/gfx"
)

// The terminal-only interface is the window of a terminal application: tabs of
// shells and nothing of host management around them. It is no longer a user
// switch; the one window that is one is an elevated local-terminal window
// (see elevated.go), which turns the mode on for its whole life. Everything
// here serves that window: it keeps the terminals, the settings page it has no
// use for is out of reach, and closing its last tab closes the window, as a
// terminal application does.

// hitTerminalOnlyToggle names the mode's window-bar place, which no toolbar
// catalog lists any more.
var hitTerminalOnlyToggle = tree.ID(shellHits, "terminal-only-toggle")

// setTerminalOnly turns the terminal-only interface on or off and reports
// whether that changed anything. Turning it on closes the panels the mode has
// no room for; they are view state, not preferences, and reopen on demand.
func (state *State) setTerminalOnly(on bool) bool {
	if state.terminalOnly == on {
		return false
	}
	state.terminalOnly = on
	if on {
		state.closeTerminalOnlyPanels()
		if !state.sectionInTerminalOnly(state.activeSection) {
			state.setActiveSection(sectionHosts)
		}
	}
	state.chrome.geometry.valid = false
	state.rebuildTabOptions()
	state.fitTerminals()
	state.fitSFTP(state.viewport)
	return true
}

// closeTerminalOnlyPanels closes the panels of host management beside the
// panes, in every tab: the hosts, notes and monitor panels and the context
// panel (files, details) a workspace keeps. The assistant stays as it is.
func (state *State) closeTerminalOnlyPanels() {
	if state.hostsPanel.open {
		state.hostsPanel.open, state.hostsPanel.resizing = false, false
		state.refitForHostsPanel()
	}
	state.closeMuxPanel()
	for _, sidebar := range state.noteSidebars {
		if sidebar.open {
			sidebar.open = false
			sidebar.stopCapture()
		}
	}
	if state.monitorShown(state.deck.ActiveWorkspace()) {
		state.closeMonitor()
	}
	for _, workspace := range state.deck.Workspaces(nil) {
		if context, ok := state.deck.Context(workspace.ID); ok && context.Open {
			context.Open = false
			_ = state.deck.SetContext(workspace.ID, context)
			state.fitWorkspaceTerminals(workspace.ID)
		}
	}
}

// sectionInTerminalOnly reports whether the terminal-only window shows the
// section: the terminals, the settings page, the file-manager tabs a session
// already has, and a development build's own page.
func (state *State) sectionInTerminalOnly(section uint8) bool {
	switch section {
	case sectionTerminal, sectionSettings, sectionSFTP, sectionDebug:
		return true
	}
	return false
}

// terminalOnlySection is the section the window shows in place of the one
// asked for. A page the mode leaves out gives way to the tab in front; with no
// tab left it stays the home section, which the action that emptied the
// window turns into a terminal or a closed window (openTerminalOnlyHome,
// leaveClosedTerminalOnly) before the next paint.
func (state *State) terminalOnlySection(section uint8) uint8 {
	if !state.terminalOnly || state.sectionInTerminalOnly(section) {
		return section
	}
	if state.deck.ActiveWorkspace() != 0 {
		return sectionTerminal
	}
	return sectionHosts
}

// terminalOnlyEmpty reports whether the terminal-only window has nothing in
// front: no terminal tab, no settings page and no file-manager tab, the state
// in which a full window shows its hosts page.
func (state *State) terminalOnlyEmpty() bool {
	return state.terminalOnly && !state.sectionInTerminalOnly(state.activeSection) &&
		state.deck.ActiveWorkspace() == 0 && state.activeSFTPWindow() == nil
}

// openTerminalOnlyHome opens a local terminal in a terminal-only window that
// has nothing in front, the way a terminal application's window always shows
// one: at launch, once the restored tabs are back, and after a page that was
// the last tab (the settings) goes away.
func (state *State) openTerminalOnlyHome() {
	if !state.terminalOnlyEmpty() || state.options.InitialLocalTerminal != nil {
		return
	}
	var session *Session
	if state.elevated {
		session = state.openLocalTerminalWith(state.elevatedShellChoice(state.takeElevatedShell()))
	} else {
		session = state.openLocalTerminal()
	}
	if session != nil {
		state.ActivatePane(session.ID)
		state.pendingFocus = state.activeTerminalFocusHit()
	}
}

// WindowShown is the window's app.Config.OnShow. A terminal-only window whose
// last tab was closed hides instead of closing while the application stays in
// the status area; brought back from there or the Dock, it opens on a fresh
// terminal, as a terminal application's reopened window does, instead of
// showing nothing.
func (state *State) WindowShown() {
	state.openTerminalOnlyHome()
}

// leaveClosedTerminalOnly is what a terminal-only window does once the user
// has closed its last tab: it closes, as a terminal application's window does.
// A host that cannot close the window gets a fresh terminal instead, so the
// window is never left with nothing in it.
func (state *State) leaveClosedTerminalOnly() {
	if !state.terminalOnlyEmpty() {
		return
	}
	if state.options.CloseWindow != nil {
		state.options.CloseWindow()
		return
	}
	state.openTerminalOnlyHome()
}

// shortcutInTerminalOnly reports whether the action is one the terminal-only
// window has: those that open a panel it leaves out are not bound there, so
// their keys reach the terminal.
func shortcutInTerminalOnly(action shortcutAction) bool {
	switch action {
	case shortcutSFTP, shortcutHostsPanel, shortcutSnippetPicker:
		return false
	}
	return true
}

// terminalOnlyWindowTool reports whether a window-bar tool is shown in the
// terminal-only window: the assistant, the switch that leads back to the full
// interface, the theme and the settings.
func terminalOnlyWindowTool(id gfx.ID) bool {
	switch id {
	case hitAIToggle, hitTerminalOnlyToggle, hitTheme, hitWindowSettings:
		return true
	}
	return false
}

// navigationRailShown reports whether the shell lays the sidebar beside a page
// that does not fill the window. The terminal-only window has no pages to list,
// so it keeps the rail only where the tabs are listed down it.
func (state *State) navigationRailShown() bool {
	return !state.terminalOnly && !state.appNavigationPagesHidden() || state.verticalTabsInRail()
}

// navigationRailWidth is the width the sidebar takes from such a page.
func (state *State) navigationRailWidth() float32 {
	if state.compactNavigation() {
		return compactNavigationWidth
	}
	if state.navigationRailShown() {
		return navigationWidth
	}
	return 0
}

// navPageShown reports whether the sidebar has a row for the page.
func (state *State) navPageShown(page navPage) bool {
	return !state.terminalOnly && !state.appNavigationPagesHidden() && !state.hiddenNav.has(page)
}
