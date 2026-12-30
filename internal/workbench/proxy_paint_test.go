package workbench

import (
	"testing"

	"github.com/vivaui/viva/gfx"
)

func TestProxyHopsUseAvailableRouteWidth(t *testing.T) {
	state := newTestState(t, freshOptions(t))
	state.hosts = append(state.hosts,
		Host{ID: 101, Label: "production-bastion", Protocol: protocolSSH, Address: "192.168.100.201", Port: 2222},
		Host{ID: 102, Label: "production-database", Protocol: protocolSSH, Address: "192.168.100.202", Port: 22022})
	for i := range state.hosts {
		state.hosts[i].finish()
	}
	state.proxies = []proxyRecord{{ID: 1, JumpID: 101, TargetID: 102}}
	state.refreshProxies()
	state.setActiveSection(sectionProxies)

	for _, width := range []float32{960, 1700} {
		var canvas gfx.Canvas
		state.Paint(&canvas, gfx.Size{Width: width, Height: 800})
		edit, editOK := canvas.HitBounds(hitProxyRowEditList.At(1))
		remove, removeOK := canvas.HitBounds(hitProxyRowDeleteList.At(1))
		if !editOK || !removeOK || edit.X+edit.Width > remove.X || remove.X+remove.Width > width || edit.Y != remove.Y {
			t.Fatalf("width %v: edit %v, delete %v", width, edit, remove)
		}
		if width != 1700 {
			continue
		}
		hops := state.proxies[0].hops
		if len(hops) != 2 {
			t.Fatal("missing route hops")
		}
		status, _ := canvas.HitBounds(hitProxyRowSwitchList.At(1))
		// The cards of a wide route share the whole column, not the 104 each
		// long chains are guaranteed.
		var lefts []float32
		for _, hop := range hops {
			for _, want := range []string{hop.Label, hop.Address} {
				found := false
				for _, label := range canvas.Texts() {
					if label.Value == want && label.Bounds.X > status.X && label.Bounds.X+label.Bounds.Width <= edit.X {
						found = true
						if want == hop.Label {
							lefts = append(lefts, label.Bounds.X)
						}
					}
				}
				if !found {
					t.Errorf("wide route truncated %q", want)
				}
			}
		}
		if len(lefts) != 2 || lefts[1]-lefts[0] <= 104+24 {
			t.Fatalf("wide route cards start at %v, want more than a minimum card and arrow apart", lefts)
		}
	}
}
