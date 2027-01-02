// Command Calibreno is a desktop e-book manager that reads and writes
// calibre libraries.
package main

import (
	"log"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app"
	"dalibre/internal/app/theme"
	"dalibre/internal/edition"
	"dalibre/internal/settings"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "library-snapshot" {
		if err := librarySnapshot(os.Args[2:], os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "convert" {
		if err := convertBook(os.Args[2:], os.Stdout, os.Stderr); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		serveMCP()
		return
	}
	// Book links start the app again on Windows and Linux: the running
	// one takes them.
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	if err := theme.RegisterFonts(); err != nil {
		log.Fatal(err)
	}
	if !edition.Lite && !mygo.IsDev() {
		registerUnclaimedLinks()
	}
	a := app.New(settings.DefaultPath())
	app.ApplyAppearance(a.Appearance())
	mygo.App.OnOpenURL(a.OpenLink)
	mygo.App.WhenReady(func() {
		setMenu(a)
		mygo.App.OnLocaleChanged(func(string) { setMenu(a) })
		title := app.Name
		if edition.Lite {
			title += " Lite"
		}
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           title,
			Width:           1440,
			Height:          900,
			MinWidth:        1040,
			MinHeight:       600,
			StateKey:        "main",
			TitleBarStyle:   mygo.TitleBarHiddenInset,
			TitleBarHeight:  48,
			BackgroundColor: "light-dark(#f9f9f8, #111110)",
			Content:         ui.View(a.View),
		})
		a.Attach(win)
		keepRunningOnClose(win)
		mygo.App.OnSecondInstance(func([]string, string) {
			if win.IsMinimized() {
				win.Restore()
			}
			win.Show()
			win.Focus()
		})
	})
	err := mygo.App.Run()
	a.ShutdownMCP()
	a.ShutdownAIMemory()
	a.ShutdownMCPTransfer()
	a.ShutdownConversion()
	a.ShutdownUSBTransfer()
	a.ShutdownWeRead()
	a.ShutdownLibraryBackup()
	a.ShutdownBatchRecovery()
	a.ShutdownTaskHistory()
	a.ShutdownReader()
	if err != nil {
		log.Fatal(err)
	}
}

// keepRunningOnClose keeps the app running on macOS when its window is
// closed: the window hides instead, and clicking the Dock icon shows it
// again. Quitting still closes it.
func keepRunningOnClose(win *mygo.Window) {
	if runtime.GOOS != "darwin" {
		return
	}
	quitting := false
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { quitting = true })
	win.OnClose(func(e *mygo.CloseEvent) {
		if quitting {
			return
		}
		e.PreventDefault()
		win.Hide()
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			win.Show()
		}
	})
}

// setMenu adds "Check for Updates…" after About in the macOS app menu,
// keeping the rest of the default menu bar: it opens Settings › General
// and checks. Other systems have no menu bar by default, so they keep
// none; Settings checks there.
func setMenu(a *app.App) {
	if edition.Lite || runtime.GOOS != "darwin" {
		return
	}
	mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			{Label: locales.AppUpdatesMenu(), Click: func(*mygo.MenuItem, *mygo.Window) { a.CheckForUpdates() }},
			mygo.Separator(),
			{Role: mygo.RoleServices},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Role: mygo.RoleFileMenu},
		{Role: mygo.RoleEditMenu},
		{Role: mygo.RoleViewMenu},
		{Role: mygo.RoleWindowMenu},
	}))
}
