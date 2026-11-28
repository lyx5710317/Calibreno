package app

import (
	"encoding/json"
	"runtime"

	"github.com/egoist/mygo/ui"
)

// Older WKWebView versions suppress parent-side listeners on sandboxed frames.
// MyGo forwards those wheel events to the native reader instead.
const readerNativeWheel = runtime.GOOS == "darwin"

func (r *bookReader) wheelInput(ev ui.InputEvent) bool {
	if !readerNativeWheel || ev.Kind != ui.InputScroll || ev.Mods&(ui.Ctrl|ui.Super|ui.Shift) != 0 ||
		r.state.Status != readerReady || r.closing || r.closed || (ev.DX == 0 && ev.DY == 0) {
		return false
	}
	input := struct {
		DeltaX    float32 `json:"deltaX"`
		DeltaY    float32 `json:"deltaY"`
		DeltaMode int     `json:"deltaMode"`
		Momentum  bool    `json:"momentum"`
	}{DeltaX: ev.DX, DeltaY: ev.DY, Momentum: ev.Momentum}
	if !ev.Precise {
		// MyGo converts one macOS line to 40 DIPs. Restore the line units
		// so the browser reader can distinguish detents from precise input.
		input.DeltaX /= 40
		input.DeltaY /= 40
		input.DeltaMode = 1
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return false
	}
	r.action("nativeWheel(" + string(payload) + ")")
	return true
}
