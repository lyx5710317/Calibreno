package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/internal/app/theme"
)

// clickSwitch clicks the switch right of the gear named gear, in a
// popover block whose title and switch share a name.
func clickSwitch(t *testing.T, tt *ui.Tester, gear string) {
	t.Helper()
	g, ok := tt.Find(gear)
	if !ok {
		t.Fatalf("no %q: %q", gear, tt.Texts())
	}
	tt.ClickAt(g.X+g.W+theme.Space10+14, g.Y+g.H/2)
	tt.Frame()
}

func TestSharingPopover(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.View, 1440, 900)
	tt.Frame()
	if err := tt.Click("OPDS"); err != nil {
		t.Fatalf("toolbar: %v; %q", err, tt.Texts())
	}
	tt.Frame()
	if !a.sharingOpen || !tt.HasText("Off") || tt.HasText("Running · read only") {
		t.Fatalf("popover: %q", tt.Texts())
	}
}
