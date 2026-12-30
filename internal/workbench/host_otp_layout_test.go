package workbench

import (
	"fmt"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"octays/internal/i18n"
)

// paintedHit is the control named id as the last paint placed it.
func paintedHit(t *testing.T, driver *app.Driver, id gfx.ID) gfx.Hit {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.ID == id && !hit.IsLabel && hit.Bounds.Width > 0 {
			return hit
		}
	}
	t.Fatalf("the control %s was not painted", tree.Text(id))
	return gfx.Hit{}
}

// checkOTPButtonLabels fails when a button leaves the form's viewport,
// overlaps an earlier one, or has its label cut, as headless.CheckLayout sees it.
func checkOTPButtonLabels(t *testing.T, driver *app.Driver, bounds gfx.Rect, buttons ...gfx.Hit) {
	t.Helper()
	frame := driver.Snapshot()
	problems := headless.CheckLayout(frame)
	for i, button := range buttons {
		if !rectContains(bounds, button.Bounds) {
			t.Errorf("%q at %v outside the form %v", button.Label, button.Bounds, bounds)
		}
		for _, other := range buttons[:i] {
			if rectsOverlap(button.Bounds, other.Bounds) {
				t.Errorf("%q overlaps %q", button.Label, other.Label)
			}
		}
		found := false
		for _, text := range frame.Texts {
			if text.Value == button.Label && rectsOverlap(button.Bounds, text.Bounds) &&
				(!text.HasClip || rectsOverlap(button.Bounds, text.ClipOf)) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("no full label %q painted in %v", button.Label, button.Bounds)
		}
		for _, problem := range problems {
			if rectsOverlap(button.Bounds, problem.Bounds) {
				t.Errorf("%q: %s %q %s", button.Label, problem.Kind, problem.Text, problem.Detail)
			}
		}
	}
}

func rectsOverlap(a, b gfx.Rect) bool {
	return a.X < b.X+b.Width && b.X < a.X+a.Width && a.Y < b.Y+b.Height && b.Y < a.Y+a.Height
}

// The scan, paste and remove actions share one row under the one-time code
// secret. At the largest interface text a label outgrows a fixed-width button,
// so the buttons take the width of their labels and wrap in reading order.
func TestHostOTPActionsWrapWithoutClipping(t *testing.T) {
	for _, language := range []i18n.Language{i18n.English, i18n.Chinese, i18n.TraditionalChinese} {
		for _, protocol := range []hostProtocol{protocolSSH, protocolRDP} {
			t.Run(fmt.Sprintf("%d/%d", language, protocol), func(t *testing.T) {
				state := newTestState(t, testOptions(t))
				state.setLanguage(language)
				state.setInterfaceTextSize(interfaceTextSizeMax)
				driver := modalEventDriverSize(t, state, 720, 1000)
				state.openHostDialog()
				state.editor.setProtocol(protocol)
				state.editor.auth = authPassword
				state.editor.otpSaved = true
				state.editor.appendTOTP = true
				for _, removing := range []bool{false, true} {
					state.editor.otpRemove = removing
					if err := driver.Paint(); err != nil {
						t.Fatal(err)
					}
					scan := paintedHit(t, driver, hitDialogOTPScan)
					paste := paintedHit(t, driver, hitDialogOTPPaste)
					remove := paintedHit(t, driver, hitDialogOTPRemove)
					checkOTPButtonLabels(t, driver, state.editor.form.viewport, scan, paste, remove)
					if remove.Bounds.Y < scan.Bounds.Y || remove.Bounds.Y < paste.Bounds.Y {
						t.Fatalf("remove action is above earlier actions: scan=%v paste=%v remove=%v", scan.Bounds, paste.Bounds, remove.Bounds)
					}
					if scan.Bounds.Y == paste.Bounds.Y && paste.Bounds.X <= scan.Bounds.X {
						t.Fatalf("actions are not in reading order: scan=%v paste=%v", scan.Bounds, paste.Bounds)
					}
					if scan.Bounds.Y == remove.Bounds.Y && remove.Bounds.X <= paste.Bounds.X {
						t.Fatalf("actions are not in reading order: paste=%v remove=%v", paste.Bounds, remove.Bounds)
					}
				}
			})
		}
	}
}

// When the labels are too wide for one row the last action wraps below the
// others, and the form reserves that row so nothing under it is covered.
func TestHostOTPActionsReserveTheWrappedRow(t *testing.T) {
	state := newTestState(t, testOptions(t))
	state.setInterfaceTextSize(interfaceTextSizeMax)
	state.messages.Tools.OTPRemove = "Remove the saved one-time code secret"
	driver := modalEventDriverSize(t, state, 720, 1000)
	state.openHostDialog()
	state.editor.setProtocol(protocolRDP)
	state.editor.otpSaved = true
	state.editor.appendTOTP = true
	if err := driver.Paint(); err != nil {
		t.Fatal(err)
	}
	scan := paintedHit(t, driver, hitDialogOTPScan)
	paste := paintedHit(t, driver, hitDialogOTPPaste)
	remove := paintedHit(t, driver, hitDialogOTPRemove)
	if scan.Bounds.Y != paste.Bounds.Y || paste.Bounds.X <= scan.Bounds.X || remove.Bounds.Y <= paste.Bounds.Y {
		t.Fatalf("the actions did not wrap in reading order: scan=%v paste=%v remove=%v", scan.Bounds, paste.Bounds, remove.Bounds)
	}
	checkOTPButtonLabels(t, driver, state.editor.form.viewport, scan, paste, remove)
	// A control under the wrapped row would be covered by it: the form would
	// have laid out what follows without reserving the second line.
	for _, hit := range driver.Snapshot().Hits {
		if hit.IsLabel || hit.Layer != remove.Layer || hit.Bounds.Width <= 0 || hit.Bounds.Height <= 0 {
			continue
		}
		if hit.ID == hitDialogOTPScan || hit.ID == hitDialogOTPPaste || hit.ID == hitDialogOTPRemove || rectContains(hit.Bounds, remove.Bounds) {
			continue
		}
		for _, button := range []gfx.Rect{scan.Bounds, paste.Bounds, remove.Bounds} {
			if rectsOverlap(hit.Bounds, button) {
				t.Errorf("%s at %v is covered by a wrapped action", tree.Text(hit.ID), hit.Bounds)
			}
		}
	}
}
