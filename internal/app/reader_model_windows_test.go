//go:build windows && !lite && modelwindowcheck

package app

import (
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"time"
)

// Run in a dedicated test process so the native event loop owns the initial thread.
func init() {
	runEditionProbe = func() error {
		var err error
		later := func(f func()) { time.AfterFunc(280*time.Millisecond, func() { mygo.RunOnMain(f) }) }
		mygo.App.WhenReady(func() {
			a := New("")
			blank := ui.View(func(c *ui.Context) { ui.Text(c, "Calibreno UI test") })
			a.win = mygo.NewWindow(mygo.WindowOptions{Title: "Calibreno library test", Content: blank, Width: 420, Height: 260})
			a.win.Minimize()
			r := &bookReader{a: a}
			r.tools.panel = sectionAI
			r.win = mygo.NewWindow(mygo.WindowOptions{Title: "Calibreno reader test", Content: ui.View(func(c *ui.Context) { ui.Text(c, "Reader test") }), Width: 650, Height: 590})
			later(func() {
				if !a.win.IsMinimized() {
					err = fmt.Errorf("initial minimize failed")
					mygo.App.Quit()
					return
				}
				r.openToolSettings()
				later(func() {
					child := a.readers.modelWindow
					if child == nil || child.Parent() != r.win || !a.win.IsMinimized() {
						err = fmt.Errorf("model window restored main or has wrong parent")
						mygo.App.Quit()
						return
					}
					child.Close()
					later(func() {
						if a.readers.modelWindow != nil || !a.win.IsMinimized() {
							err = fmt.Errorf("window state changed on close")
						}
						mygo.App.Quit()
					})
				})
			})
		})
		if launchErr := mygo.App.Run(); launchErr != nil {
			return launchErr
		}
		return err
	}
}
