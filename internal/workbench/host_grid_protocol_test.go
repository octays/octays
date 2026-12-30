//go:build darwin || windows || linux

package workbench

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

// cardTexts returns the bounds of the lines a card painted, by their text.
func cardTexts(t *testing.T, snapshot app.Snapshot, card gfx.Rect) map[string]gfx.Rect {
	t.Helper()
	texts := make(map[string]gfx.Rect)
	for _, label := range snapshot.Texts {
		if label.Bounds.X < card.X || label.Bounds.X > card.Right() || label.Bounds.Y < card.Y || label.Bounds.Y > card.Bottom() {
			continue
		}
		texts[label.Value] = label.Bounds
	}
	return texts
}

// The protocol badge sits at the end of the title row, in the column the
// checkbox is in, so the connection line keeps the whole address: a longer
// account used to elide the end of the address in a three-column grid.
func TestHostGridProtocolLeavesConnectionLineFree(t *testing.T) {
	state := newTestState(t, testOptions(t))
	state.hostView = hostViewGrid
	host := addStreamHost(state, Host{Label: "Staging", Protocol: protocolRDP, Address: "192.0.2.14", User: "Administrator"})
	addStreamHost(state, Host{Label: "Build", Protocol: protocolRDP, Address: "192.0.2.12", User: "admin"})
	addStreamHost(state, Host{Label: "Development", Address: "192.0.2.13", User: "ops"})
	view := gridPageWindow(t, state, gfx.Size{Width: 1280, Height: 800})
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	snapshot := view.Snapshot()
	check, ok := hitByIDSnapshot(snapshot.Hits, hitHostCheckList.At(int(host.ID)))
	if !ok {
		t.Fatal("missing checkbox on the card")
	}
	card, ok := hitByIDSnapshot(snapshot.Hits, hitHostList.At(int(host.ID)))
	if !ok {
		t.Fatal("missing host card")
	}
	texts := cardTexts(t, snapshot, card.Bounds)
	name, protocol, connection := texts[host.Label], texts["RDP"], texts["Administrator · 192.0.2.14"]
	if name.Width == 0 || protocol.Width == 0 || connection.Width == 0 {
		t.Fatalf("incomplete card: name=%v protocol=%v connection=%v, painted %v", name, protocol, connection, texts)
	}
	if protocol.X < name.Right()+8 || protocol.Bottom() > check.Bounds.Y || connection.Right() > check.Bounds.X ||
		protocol.X < check.Bounds.X-8 || protocol.X > check.Bounds.Right() {
		t.Fatalf("unexpected trailing column: name=%v protocol=%v connection=%v check=%v card=%v", name, protocol, connection, check.Bounds, card.Bounds)
	}
}

// The badge already names the protocol, so a desktop or Telnet card leaves the
// scheme off its connection line. A tunnel and an SSH destination keep what
// tells two hosts apart.
func TestHostCardTargetKeepsDistinctConnectionDetails(t *testing.T) {
	for _, tc := range []struct {
		host Host
		want string
	}{
		{Host{Protocol: protocolRDP, Address: "display", Port: 3390}, "display:3390"},
		{Host{Protocol: protocolVNC, Address: "display"}, "display"},
		{Host{Protocol: protocolVNC, Address: "display", Port: 5901}, "display:5901"},
		{Host{Protocol: protocolRDP, Address: "display"}, "display"},
		{Host{Protocol: protocolTelnet, Address: "switch"}, "switch"},
		{Host{Protocol: protocolRDP, Address: "2001:db8::1", Port: 3390}, "[2001:db8::1]:3390"},
		{Host{Protocol: protocolRDP, Address: "desktop", ViaSSH: true}, "rdp+ssh://desktop"},
		{Host{Protocol: protocolVNC, Address: "desktop", ViaSSH: true, User: "ops"}, "vnc+ssh://ops@desktop"},
		{Host{Protocol: protocolSSH, Address: "files.example.test"}, "files.example.test"},
		{Host{Protocol: protocolSerial, Address: "/dev/ttyUSB0"}, ""},
	} {
		h := tc.host
		h.normalizeEndpoint()
		h.finish()
		want := tc.want
		if want == "" {
			want = h.target
		}
		if got := hostCardTarget(h); got != want {
			t.Errorf("card target for %q = %q, want %q", h.target, got, want)
		}
	}
	// A host that has not taken its default port yet still shows its address.
	if got := hostCardTarget(Host{Protocol: protocolRDP, Address: "display"}); got != "display" {
		t.Errorf("card target without a port = %q, want the address", got)
	}
}

// On a narrow card the title gives way to the badge, the connection line keeps
// its port, and the tags end before the checkbox's column.
func TestHostGridNarrowCardKeepsPortAndTagsClearOfCheckbox(t *testing.T) {
	state := newTestState(t, testOptions(t))
	state.hostView = hostViewGrid
	host := addStreamHost(state, Host{Label: "Integration gateway west deployment", Address: "gateway-west.example.test", User: "operations", Port: 65535, Tags: "test, lab, prod"})
	addStreamHost(state, Host{Label: "Second", Address: "192.0.2.11"})
	addStreamHost(state, Host{Label: "Third", Address: "192.0.2.12"})
	view := gridPageWindow(t, state, gfx.Size{Width: 1130, Height: 720})
	if err := view.Rest(); err != nil {
		t.Fatal(err)
	}
	snapshot := view.Snapshot()
	card, ok := hitByIDSnapshot(snapshot.Hits, hitHostList.At(int(host.ID)))
	if !ok {
		t.Fatal("missing narrow card")
	}
	check, ok := hitByIDSnapshot(snapshot.Hits, hitHostCheckList.At(int(host.ID)))
	if !ok {
		t.Fatal("missing checkbox")
	}
	var title, protocol, connection, tag gfx.Rect
	for value, bounds := range cardTexts(t, snapshot, card.Bounds) {
		switch {
		case strings.HasPrefix(value, "Integration") && strings.HasSuffix(value, "…"):
			title = bounds
		case value == "SSH":
			protocol = bounds
		case strings.HasSuffix(value, ":65535"):
			connection = bounds
		case value == "test":
			tag = bounds
		}
	}
	if title.Width == 0 || protocol.Width == 0 || connection.Width == 0 || tag.Width == 0 {
		t.Fatalf("missing narrow card text: card=%v title=%v protocol=%v connection=%v tag=%v", card.Bounds, title, protocol, connection, tag)
	}
	if title.Right() > protocol.X || protocol.Bottom() > check.Bounds.Y || connection.Right() > tag.X || tag.Right() > check.Bounds.X {
		t.Fatalf("overlapping card content: title=%v protocol=%v connection=%v tag=%v check=%v", title, protocol, connection, tag, check.Bounds)
	}
}
