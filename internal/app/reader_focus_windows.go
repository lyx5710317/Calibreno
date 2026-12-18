package app

import "golang.org/x/sys/windows"

var readerSetFocus = windows.NewLazySystemDLL("user32.dll").NewProc("SetFocus")

// The embedded WebView2 keeps the keyboard after a click in the page.
// MyGo forwards WM_SETFOCUS on the top-level window to its UI surface,
// where the question editor requests widget focus. Never activate a
// background reader when its selection reaches the UI thread late.
func (r *bookReader) focusReaderControls() {
	if r.win != nil && r.win.IsFocused() {
		if hwnd := r.win.NativeHandle(); hwnd != 0 {
			readerSetFocus.Call(hwnd)
		}
	}
}
