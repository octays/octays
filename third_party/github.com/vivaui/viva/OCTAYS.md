# Patched github.com/vivaui/viva

This is `github.com/vivaui/viva` vendored into the repository, with the changes
below. The `.git` directory, CI configuration and `node_modules` are not
carried; the module path is unchanged and `go.mod` replaces the module with
this directory, so the application builds without a sibling checkout and every
machine that builds a release uses the same frame by construction.

## Base

The base tree carries local changes on top of upstream; the meaningful deltas
are the two below. Re-vendor by copying the upstream tree into this directory,
re-applying the `native.m` changes, and updating this file.

## Change 1: a quit asked from a status menu ends the application at once

`internal/platform/darwin/native.m`: quitting from the tray's menu closed
every window promptly — the application's own log showed the windows closed
the moment the entry was chosen — but the process then lingered in
`[NSApp run]` for seconds (once half a minute) until the user touched a
window. Two native details combine to cause that:

- `-[NSApplication stop:]` is only observed when the run loop dispatches one
  more event, and a quit from a status menu leaves the application inactive
  with no further event coming;
- an event posted while the menu's tracking loop still owns dispatch can be
  consumed by that loop before the application's local monitor sees it.

The stop machinery now posts the quit event both immediately and again from a
default-mode block that runs once menu tracking has ended, and the monitor,
after calling `stop:`, hands the run loop one more event so the stop is
observed at once instead of at the next user input.

## Covered windows on macOS

Backported Viva commit `e5c3882`. Windows on the active Space keep painting while covered so remote desktop clients can capture updated frames.
