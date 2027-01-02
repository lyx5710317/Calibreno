package app

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/catalog"
	"dalibre/internal/settings"
)

// view builds the window from the state, every frame.
func (a *App) view(c *ui.Context) {
	sys := c.Theme()
	c.SetTheme(theme.Use(sys.Dark).Theme(sys))
	c.SetMenuPresentation(ui.PopoverMenus) // menus drawn in the window, in the design's look
	a.sweepCovers()

	for _, t := range a.toasts {
		typ := "success"
		if t.error {
			typ = "error"
		}
		c.AddToast(ui.Toast{Title: t.text, Type: typ, Action: t.action, OnAction: t.onAction, OnClose: t.onClose})
	}
	a.toasts = nil

	a.shortcuts(c)

	if a.lib == nil {
		a.welcomeScreen(c)
		a.dialogs(c)
		return
	}
	a.welcome.missing = nil // looked at again when the welcome screen next shows
	a.drainImports()
	if shelf := &a.readers.recent; shelf.confirm && ui.AlertDialog(c, &shelf.confirm, locales.ReaderClearRecent(), locales.ReaderClearHelp(), locales.CommonCancel(), locales.ReaderClearRecent()) == 1 {
		a.clearReadingShelf()
	}

	dv := a.deviceView()
	if a.page == pageDevice && dv == nil {
		a.page = pageLibrary // the reader went
	}
	root := ui.Row(c).Fill().AlignItems(ui.Stretch).Background(pal().BgApp).TextColor(pal().Text)
	acceptDrop := !a.anyDialog() && !a.loading && (dv == nil || a.usbReady())
	if files := root.DroppedFiles(); files != nil && acceptDrop {
		if dv != nil {
			a.sendFilesToReader(dv.dev, files)
		} else {
			a.importFiles(files)
		}
	}
	dragOver := root.FileDragOver() && acceptDrop
	root.Children(func() {
		a.sidebar(c)
		// The toolbar heads the middle column only; the detail panel runs
		// the window's full height beside it, as in Figma.
		ui.Column(c.Key("main")).Grow(1).MinWidth(0).ClipX().Bind(&a.mainBox).AlignItems(ui.Stretch).Children(func() {
			// What the sidebar chose this frame shows already.
			dv := a.deviceView()
			switch {
			case a.page == pageBatch:
				a.batchToolbar(c)
			case a.page == pageGetBooks:
				a.getBooksToolbar(c)
			case a.page == pageCatalog:
				a.catalogToolbar(c)
			case dv != nil:
				a.deviceToolbar(c, dv)
			default:
				a.toolbar(c)
			}
			ui.Column(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
				switch {
				case a.page == pageBatch:
					a.batchContent(c)
				case a.page == pageGetBooks:
					a.getBooksContent(c)
				case a.page == pageCatalog:
					a.catalogContent(c)
				case dv != nil:
					a.deviceContent(c, dv)
				default:
					a.mainContent(c)
				}
			})
		})
		if ids, show := a.detailSelection(); show {
			a.detailPanel(c, ids)
		}
		if dragOver && (dv == nil || !dv.info.ReadOnly) {
			if dv := a.deviceView(); dv != nil {
				a.deviceDropOverlay(c, dv)
			} else {
				a.dropOverlay(c)
			}
		}
	})
	a.dialogs(c)
}

func (a *App) shortcuts(c *ui.Context) {
	// Don't let a focused modal trigger a library shortcut, including an
	// import or a second settings dialog while choosing a remote snapshot.
	if a.anyDialog() {
		return
	}
	c.OnWindowShortcut(ui.Cmd, ui.KeyO, func() {
		if a.anyDialog() || a.loading {
			return
		}
		if a.lib != nil {
			a.chooseBooks()
		} else {
			a.chooseLibrary()
		}
	})
	c.OnWindowShortcut(ui.Cmd|ui.Shift, ui.KeyN, func() {
		if !a.anyDialog() {
			a.openCreateSheet()
		}
	})
	c.OnWindowShortcut(ui.Cmd, ui.KeyComma, func() {
		if !a.anyDialog() {
			a.openSettings(a.section)
		}
	})
	if a.lib == nil || a.loading {
		return
	}
	focus := func() {
		switch a.page {
		case pageGetBooks:
			if len(a.sources()) > 0 {
				a.gb.focus.Focus()
			}
		case pageDevice:
			a.searchFocus.Focus()
		case pageCatalog:
			if st := a.catalogStatus[a.cp.id]; st != nil && st.searchable {
				a.searchFocus.Focus()
			}
		case pageLibrary:
			if a.act.results == nil {
				a.searchFocus.Focus()
			}
		}
	}
	c.OnWindowShortcut(ui.Cmd, ui.KeyF, focus)
	c.OnWindowShortcut(ui.Cmd, ui.KeyK, focus)
	if a.page == pageLibrary {
		c.OnWindowShortcut(ui.Cmd, ui.KeyI, func() { a.openEditor(a.current()) })
		c.OnWindowShortcut(ui.Cmd, ui.KeyE, func() { a.editBook(a.current(), "") })
	}
	if a.page == pageBatch {
		return
	}
	c.OnWindowShortcut(ui.Cmd|ui.Alt, ui.KeyI, a.toggleDetailPanel)
	if !c.FocusTakesText() && (a.page == pageLibrary || a.page == pageDevice) {
		if c.Shortcut(0, ui.KeyDelete) || c.Shortcut(0, ui.KeyBackspace) {
			if v := a.deviceView(); v != nil {
				a.askRemoveFromReader(v, v.selectedIDs())
			} else if a.page == pageLibrary {
				a.askDelete(a.selectedIDs())
			}
		}
	}
}

func (a *App) anyDialog() bool {
	return a.editOpen || a.deleteOpen || a.dev != nil && a.dev.remove.open ||
		a.settingsOpen || a.backups != nil || a.clips != nil || a.bin.open || a.reviewCopies.open ||
		a.pluginsOpen || a.consent != nil || a.tl.dialogJob() != nil ||
		a.welcome.notLib.open || a.welcome.create.open || a.au.dialogVisible() ||
		a.act.form != nil || a.act.review != nil || a.ex != nil && a.ex.open || a.cloud != nil ||
		a.healthOpen || a.batchRecovery.open || a.errorDetailsOpen ||
		a.conversion != nil && (a.conversion.form.open || a.conversion.pdf.open)
}

// shortcutLabel matches the platform mapping of ui.Cmd.
func shortcutLabel(mac, other string) string {
	if runtime.GOOS == "darwin" {
		return mac
	}
	return other
}

// ---- Sidebar

func (a *App) sidebar(c *ui.Context) {
	bar := c.TitleBar()
	ui.Column(c).Width(theme.SidebarWidth).Background(pal().BgSidebar).BorderWidth(0, 1, 0, 0).BorderColor(pal().BorderSubtle).AlignItems(ui.Stretch).Children(func() {
		// Room for macOS's traffic lights; a place to drag the window by.
		top := float32(theme.Space12)
		if bar.Left > 0 {
			top = bar.Height
			if runtime.GOOS == "darwin" {
				// The inset title bar is taller than the traffic lights need;
				// the switcher can sit just under them.
				top = max(bar.Height-theme.Space12, theme.Space12)
			}
		}
		ui.Box(c).Height(top).DragWindow()
		sidebarBrand(c)
		ui.Box(c).Padding(0, theme.Space8, theme.Space8, theme.Space8).Children(func() { a.librarySwitcher(c) })
		ui.Scroll(c).Grow(1).Padding(theme.Space8, theme.Space8, theme.Space16, theme.Space8).Gap(theme.Space20).AlignItems(ui.Stretch).Children(func() {
			if v := a.deviceView(); v != nil {
				a.deviceNav(c, v)
				return
			}
			defer a.getBooksNav(c)
			ui.Column(c).Gap(theme.Space2).AlignItems(ui.Stretch).Children(func() {
				a.navItem(c, "all", icons.Library, locales.MainNavAllBooks(), a.counts.All, a.page == pageLibrary && a.query.Shelf == catalog.AllBooks && len(a.query.Facets) == 0, nil, func() {
					a.setQuery(catalog.AllBooks, catalog.Filter{})
				})
				a.recentBooks(c)
				a.navItem(c, "recent", icons.Clock, locales.MainNavRecentlyAdded(), a.counts.Recent, a.page == pageLibrary && a.query.Shelf == catalog.RecentlyAdded, nil, func() {
					a.setQuery(catalog.RecentlyAdded, catalog.Filter{})
				})
				a.navItem(c, "batch", icons.Folder, locales.BatchInbox(), 0, a.page == pageBatch, nil, a.openBatches)
			})
			a.navSection(c, "formats", locales.MainNavFormats(), catalog.ByFormat, a.counts.Formats, icons.File, 0)
			a.toolsNav(c)
			a.catalogsNav(c)
		})
		a.settingsNav(c)
		a.sidebarFooter(c)
	})
}

func (a *App) setQuery(shelf catalog.Shelf, f catalog.Filter) {
	a.query.Shelf, a.query.Filter = shelf, catalog.Filter{}
	a.query.Facets, a.query.MatchAnyTag = nil, false
	if f.Kind != catalog.NoFilter {
		a.query.Facets = []catalog.Filter{f}
	}
	clear(a.pickerOpen[:])
	a.pickerQuery = ""
	a.showLibraryQuery()
}

func (a *App) facetIndex(f catalog.Filter) int {
	return slices.IndexFunc(a.query.Facets, func(selected catalog.Filter) bool {
		if selected == f {
			return true
		}
		return f.Kind == catalog.ByTag && selected.Kind == catalog.ByTag &&
			catalog.TagContains(f.Value, selected.Value) && catalog.TagContains(selected.Value, f.Value)
	})
}

func (a *App) toggleFacet(f catalog.Filter) {
	index := a.facetIndex(f)
	if index < 0 && a.inheritedTag(f) {
		return
	}
	// Keep slices already stored in the shown query's cache key immutable.
	facets := slices.Clone(a.query.Facets)
	if index < 0 {
		if f.Kind == catalog.ByTag {
			facets = slices.DeleteFunc(facets, func(selected catalog.Filter) bool {
				return selected.Kind == catalog.ByTag && catalog.TagContains(f.Value, selected.Value)
			})
		}
		facets = append(facets, f)
	} else {
		facets = slices.Delete(facets, index, index+1)
	}
	a.query.Facets = facets
	a.showLibraryQuery()
}

func (a *App) selectSingleFacet(f catalog.Filter) {
	previous := a.query.Facets
	position := slices.IndexFunc(previous, func(other catalog.Filter) bool { return other.Kind == f.Kind })
	remaining := slices.DeleteFunc(slices.Clone(previous), func(other catalog.Filter) bool { return other.Kind == f.Kind })
	if f.Value != "" {
		if position < 0 {
			position = len(remaining)
		}
		remaining = slices.Insert(remaining, position, f)
	}
	if !slices.Equal(previous, remaining) {
		a.query.Facets = remaining
		a.showLibraryQuery()
	}
}

func (a *App) setTagMatchMode(matchAny bool) {
	if a.query.MatchAnyTag == matchAny {
		return
	}
	a.query.MatchAnyTag = matchAny
	a.showLibraryQuery()
}

func (a *App) showLibraryQuery() {
	a.page = pageLibrary
	a.closeResults()
	a.clearLibrarySelection()
}

func (a *App) clearLibrarySelection() {
	a.curID, a.cur, a.curAt = 0, -1, -1
	a.chosen.Clear()
}

func (a *App) navItem(c *ui.Context, key string, icon *ui.SVG, label string, count int, selected bool, iconColor *ui.Color, onClick func()) {
	if key != "getbooks" && !strings.HasPrefix(key, "catalog:") && !strings.HasPrefix(key, "settings:") && !strings.HasPrefix(key, "device:") && a.page != pageLibrary {
		selected = false
	}
	if a.act.results != nil && a.page == pageLibrary && !strings.HasPrefix(key, "tool:") {
		selected = false // an action's results show instead of the shelf
	}
	row := ui.ButtonBase(c.Key(key)).Height(30).Radius(theme.RadiusSM).Padding(0, theme.Space8).Gap(theme.Space8).AlignItems(ui.Center).Label(label).Disabled(onClick == nil)
	fg := pal().Icon
	switch {
	case selected:
		row.Background(pal().SurfaceRaised).Shadow(0, 1, 2, 0, ui.RGBA(26, 23, 18, 0.06)).Shadow(0, 0, 0, 1, pal().BorderSubtle.Alpha(0.6))
		fg = pal().TextAccent
	case row.Hovered():
		row.Background(pal().Hover)
	}
	if iconColor != nil {
		fg = *iconColor
	}
	row.OnClick(onClick).Children(func() {
		ui.Icon(c, icon).FontSize(16).TextColor(fg)
		t := ui.Text(c, label).Grow(1).SingleLine().TextColor(pal().Text)
		if selected {
			t.FontWeight(500)
		}
		if count > 0 {
			ui.Textf(c, "%s", groupDigits(count)).Font(theme.FontMono).FontSize(12).TextColor(pal().TextTertiary)
		}
	})
}

// navSection is a collapsible group of filters; limit caps how many rows
// show before "Show all".
func (a *App) navSection(c *ui.Context, key, title string, kind catalog.FilterKind, items []catalog.Count, icon *ui.SVG, limit int) {
	if len(items) == 0 {
		return
	}
	open := a.sectionsOn[key]
	ui.Column(c.Key(key)).Gap(theme.Space2).AlignItems(ui.Stretch).Children(func() {
		h := ui.ButtonBase(c).Height(24).Padding(0, theme.Space8).AlignItems(ui.Center).Radius(theme.RadiusXS).Label(title)
		h.OnClick(func() { a.sectionsOn[key] = !a.sectionsOn[key] }).Children(func() {
			widgets.Overline(c, strings.ToUpper(title)).Grow(1)
			if h.Hovered() || !open {
				ui.Textf(c, "%d", len(items)).Font(theme.FontMono).FontSize(11).TextColor(pal().TextTertiary)
			}
			chev := icons.ChevronDown
			if !open {
				chev = icons.ChevronRight
			}
			ui.Icon(c, chev).FontSize(12).TextColor(pal().IconMuted)
		})
		if !open {
			return
		}
		all := a.sectionsOn[key+":all"]
		for i, it := range items {
			if limit > 0 && i >= limit && !all {
				more := ui.ButtonBase(c).Height(26).Padding(0, theme.Space8, 0, theme.Space32).AlignItems(ui.Center).Radius(theme.RadiusSM).Label(locales.CommonShowAll())
				if more.Hovered() {
					more.Background(pal().Hover)
				}
				more.OnClick(func() { a.sectionsOn[key+":all"] = true }).Children(func() {
					ui.Text(c, locales.MainShowAllCount(len(items))).FontSize(12).TextColor(pal().TextAccent)
				})
				break
			}
			value := it.Value
			label := value
			var col *ui.Color
			if kind == catalog.ByFormat {
				fg := pal().Format(value).FG
				col = &fg
			}
			if kind == catalog.ByLanguage {
				label = languageName(value)
			}
			f := catalog.Filter{Kind: kind, Value: value}
			sel := a.facetIndex(f) >= 0
			a.navItem(c, key+":"+value, icon, label, it.N, sel, col, func() {
				if f.Kind != catalog.ByFormat {
					a.toggleFacet(f)
					return
				}
				selection := f
				if a.facetIndex(f) >= 0 {
					selection.Value = ""
				}
				a.selectSingleFacet(selection)
			})
		}
	})
}

func (a *App) librarySwitcher(c *ui.Context) {
	name, sub := filepath.Base(a.lib.Root), locales.CommonBookCount(a.counts.All)
	dv := a.deviceView()
	if dv != nil {
		name, sub = dv.info.Name, a.deviceSubtitle(dv.dev)
	}
	b := ui.ButtonBase(c).Padding(theme.Space8).Gap(theme.Space10).AlignItems(ui.Center).Radius(theme.RadiusMD).
		Background(pal().SurfaceRaised).Border(1, pal().BorderSubtle).Shadow(0, 1, 2, 0, ui.RGBA(26, 23, 18, 0.05)).Label(locales.CommonLibrary())
	if b.Hovered() {
		b.Border(1, pal().Border)
	}
	b.PopoverMenuButton(func(m *ui.Menu) {
		m.MaxWidth(340)
		// Every recently opened library, the open one checked.
		recent := a.settings.Recent
		if !slices.Contains(recent, a.lib.Root) {
			recent = append([]string{a.lib.Root}, recent...)
		}
		for _, r := range recent {
			open := r == a.lib.Root
			item := m.Item(filepath.Base(r)).ID(r).Subtitle(r).Checked(open && dv == nil).Content(func(x ui.MenuItemContent) {
				a.recentLibraryRow(x, r)
			})
			if item.Chosen() {
				if !open {
					a.openLibrary(r)
				}
				if a.page == pageDevice {
					a.page = pageLibrary
				}
			}
		}
		// The readers plugged in are libraries too.
		a.deviceSwitcherItems(m)
		if len(recent) > 0 || len(a.devices()) > 0 || a.dev != nil && len(a.dev.available) > 0 {
			m.Separator()
		}
		if m.Item(locales.MainOpenLibraryMenu()).Chosen() {
			a.chooseLibrary()
		}
		if m.Item(locales.MainNewLibraryMenu()).Chosen() {
			a.openCreateSheet()
		}
	})
	b.Children(func() {
		if dv != nil {
			ui.Box(c).Size(28, 28).Radius(theme.RadiusSM).Background(pal().Inverse).Center().Children(func() {
				ui.Icon(c, icons.Tablet).FontSize(16).TextColor(pal().TextOnInverse)
			})
		}
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, name).FontSize(13).FontWeight(500).SingleLine()
			ui.Text(c, sub).FontSize(12).TextColor(pal().TextTertiary).SingleLine()
		})
		ui.Icon(c, icons.ChevronDown).FontSize(14).TextColor(pal().IconMuted)
	})
}

// revealLabel names showing a file in the system's file manager.
func revealLabel() string {
	if runtime.GOOS == "darwin" {
		return locales.MainShowInFinder()
	}
	return locales.CommonShowInFolder()
}

// recentLibraryRow shows a library in the switcher's menu: its name and
// path, and, while the item is highlighted, a button revealing its folder.
func (a *App) recentLibraryRow(x ui.MenuItemContent, root string) {
	c := x.Context
	ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, filepath.Base(root)).SingleLine().TextColor(x.Text)
			ui.Text(c, root).FontSize(12).SingleLine().TextColor(x.Muted)
		})
		reveal := ui.ButtonBase(c).Size(24, 24).Radius(theme.RadiusXS).Center().Label(locales.MainRevealRow(revealLabel(), filepath.Base(root))).Tooltip(revealLabel())
		if !x.Highlighted {
			reveal.Opacity(0)
		} else if reveal.Hovered() {
			reveal.Background(x.Text.Alpha(0.12))
		}
		reveal.OnClick(func() { revealPath(root) }).Children(func() {
			ui.Icon(c, icons.Folder).FontSize(14).TextColor(x.Text)
		})
	})
}

func (a *App) sidebarFooter(c *ui.Context) {
	ui.Column(c).Padding(0, theme.Space8, theme.Space12, theme.Space8).Gap(theme.Space8).AlignItems(ui.Stretch).Children(func() {
		widgets.Hairline(c)
		if a.busy != "" {
			ui.Row(c).Padding(theme.Space4, theme.Space4, theme.Space4, theme.Space8).Gap(theme.Space10).AlignItems(ui.Center).Children(func() {
				if a.page != pageBatch && a.batch.progress != nil {
					defer a.batchProgressButton(c)
				}
				stop := a.act.cancel
				if stop == nil {
					stop = a.busyStop
				}
				if stop != nil {
					// An action can be stopped: what it does is the plugin's.
					defer func() {
						if widgets.IconButton(c, icons.X, locales.ActionStop(a.busy), false).Clicked() {
							stop()
						}
					}()
				}
				paused := a.batch.progress != nil && a.batch.progress.paused
				if !paused {
					ui.Spinner(c).Size(16, 16).Label(a.busy)
				}
				ui.Column(c).Grow(1).Gap(theme.Space6).AlignItems(ui.Stretch).Children(func() {
					label := locales.MainBusyEllipsis(a.busy)
					if a.busyTotal > 0 {
						label = locales.MainBusyProgress(a.busy, a.busyDone, a.busyTotal)
					}
					if paused {
						label = locales.OrganizePaused()
					}
					ui.Text(c, label).FontSize(12).FontWeight(500).SingleLine()
					v := -1.0
					if a.busyTotal > 0 {
						v = float64(a.busyDone) / float64(a.busyTotal)
					}
					ui.Progress(c, v).Height(4)
				})
			})
		}
		a.jobsButton(c)
	})
}

// ---- Toolbar

const (
	toolbarTitleWidth   = 790 // room for the title, count and a short search field
	toolbarCompactWidth = 600
)

func (a *App) toolbar(c *ui.Context) {
	// The window's caption buttons, where there are some on the right,
	// sit over the detail panel when it shows, else over the toolbar.
	right := float32(theme.Space24)
	// Compute this frame's usable width so opening the detail panel or
	// restoring a library doesn't briefly put controls under the caption.
	w, _ := c.Size()
	w -= theme.SidebarWidth
	if a.detailShown() {
		w -= theme.DetailWidth
	} else {
		right += c.TitleBar().Right
		w -= c.TitleBar().Right
	}
	noTitle, compact := w < toolbarTitleWidth, w < toolbarCompactWidth
	left, gap := float32(theme.Space32), float32(theme.Space8)
	if compact {
		left, gap = theme.Space16, theme.Space4
	}
	ui.Row(c).Height(theme.ToolbarHeight).Padding(0, right, 0, left).Gap(gap).AlignItems(ui.Center).DragWindow().Children(func() {
		title, count := a.viewTitle(), groupDigits(len(a.visible()))
		results := a.act.results
		if results != nil {
			title, count = results.heading(), locales.ActionGroups(results.groupCount())
		}
		// In a narrow middle column (a small window with the detail panel
		// open) the controls come first: the search field gives up width,
		// the title goes (the sidebar still names the view) and Add books
		// keeps only its icon, so nothing runs under the detail panel.
		ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space8).AlignItems(ui.Baseline).Children(func() {
			if noTitle {
				return
			}
			ui.Text(c, title).FontWeight(600).FontSize(22).LetterSpacing(-0.4).SingleLine().Shrink(1)
			if count != "" {
				ui.Text(c, count).Font(theme.FontMono).FontSize(12).TextColor(pal().TextTertiary)
			}
		})
		// An action's results are a list in the action's own order: nothing
		// to search, lay out or sort.
		if results == nil {
			a.queryControls(c, &a.query, a.saveSettings, a.clearLibrarySelection, w)
		}
		a.sharingButton(c)
		a.agentsButton(c)
		a.pluginsButton(c)
		if !compact {
			ui.Box(c).Size(1, 20).Background(pal().Border).Margin(0, theme.Space4)
		}
		label := locales.CommonAddBooks()
		if compact {
			label = ""
		}
		add := widgets.Button(c, widgets.Primary, icons.Plus, label).Label(locales.CommonAddBooks()).Tooltip(locales.MainAddBooksTooltip()).Disabled(!a.canChooseImport())
		if compact {
			add.Width(theme.ControlM).Padding(0)
		}
		if add.Clicked() {
			a.chooseBooks()
		}
		a.detailToggleButton(c, locales.MainDetailsTooltip())
	})
}

// queryControls are the search field, layout, and sort order of the
// list of books q selects: sorted is told when the order changes, searched
// when the search does.
func (a *App) queryControls(c *ui.Context, q *catalog.Query, sorted, searched func(), w float32) {
	minSearch, searchWidth := float32(104), float32(260)
	if w > 0 && w < toolbarCompactWidth {
		minSearch = 88
	}
	if q == &a.query && w >= toolbarTitleWidth {
		// Reserve space for a readable title and count before growing search.
		searchWidth = min(searchWidth, w-660)
	}
	placeholder := locales.MainSearchPlaceholder()
	if searchWidth < 220 || w > 0 && w < toolbarTitleWidth {
		placeholder = locales.FetchMetaSearch()
	}
	ui.SearchField(c, &q.Search).Placeholder(placeholder).Label(locales.MainSearchLabel()).Width(searchWidth).Shrink(1).MinWidth(minSearch).Bind(&a.searchFocus).OnChange(searched)
	a.viewToggle(c)
	sort := widgets.IconButton(c, icons.Sort, locales.MainSortButton(sortLabel(q.Sort)), false)
	sort.PopoverMenuButton(func(m *ui.Menu) {
		for _, k := range catalog.SortKeys {
			if m.Item(sortLabel(k.Key)).Radio(q.Sort == k.Key).Chosen() {
				q.Sort = k.Key
				sorted()
			}
		}
		m.Separator()
		if m.Item(locales.MainSortAscending()).Radio(!q.Descending).Chosen() {
			q.Descending = false
			sorted()
		}
		if m.Item(locales.MainSortDescending()).Radio(q.Descending).Chosen() {
			q.Descending = true
			sorted()
		}
	})
}

func (a *App) viewTitle() string {
	if a.query.Shelf == catalog.RecentlyAdded {
		return locales.MainNavRecentlyAdded()
	}
	if len(a.query.Facets) == 1 {
		f := a.query.Facets[0]
		switch f.Kind {
		case catalog.ByLanguage:
			return languageName(f.Value)
		case catalog.ByBookType:
			return a.bookTypeLabel(f.Value)
		case catalog.ByBookStatus:
			return bookStatusFilterLabel(f.Value)
		default:
			return f.Value
		}
	}
	return locales.MainNavAllBooks()
}

func (a *App) viewToggle(c *ui.Context) {
	mode := a.settings.BookView()
	if selected := bookViewToggle(c, mode); selected != mode {
		a.settings.SetBookView(selected)
		a.saveSettings()
	}
}

// bookViewToggle is the shared ViewToggle component for book layouts.
func bookViewToggle(c *ui.Context, current settings.BookView) settings.BookView {
	options := [...]struct {
		mode  settings.BookView
		label string
		icon  *ui.SVG
	}{
		{settings.BookViewGrid, locales.MainViewGrid(), icons.Grid},
		{settings.BookViewCover, locales.MainViewCover(), icons.BookOpen},
		{settings.BookViewList, locales.MainViewList(), icons.List},
	}
	sel := 0
	for i, option := range options {
		if option.mode == current {
			sel = i
			break
		}
	}
	seg := ui.SegmentedBase(c, &sel, len(options))
	seg.Track.Padding(theme.Space2).Gap(theme.Space2).Radius(theme.RadiusSM).Background(pal().Subtle).Label(locales.MainViewToggleLabel()).Children(func() {
		for i, option := range options {
			s := seg.Segment(i).Size(32, 28).Radius(theme.RadiusXS).Center().Label(option.label).Tooltip(option.label)
			fg := pal().IconMuted
			if i == sel {
				s.Background(pal().SurfaceRaised).Shadow(0, 1, 2, 0, ui.RGBA(26, 23, 18, 0.08))
				fg = pal().Text
			} else if s.Hovered() {
				fg = pal().Text
			}
			s.TextColor(fg).Children(func() { ui.Icon(c, option.icon).FontSize(16) })
		}
	})
	return options[sel].mode
}

// ---- Main content

func (a *App) mainContent(c *ui.Context) {
	switch {
	case a.loading:
		ui.Column(c).Grow(1).Center().Gap(theme.Space12).Children(func() {
			ui.Spinner(c).Size(24, 24).Label(locales.CommonLoading())
			ui.Text(c, locales.MainOpeningLibrary()).TextColor(pal().TextSecondary)
		})
		return
	}
	if a.act.results != nil {
		a.resultsView(c)
		return
	}
	a.filterBar(c)
	shown := a.visible()
	a.syncCur(shown)
	if len(shown) == 0 {
		a.emptyState(c)
		return
	}
	a.bookView(c, a.libraryShelf(), shown)
	a.adoptCur()
}

func filterKindName(k catalog.FilterKind) string {
	switch k {
	case catalog.ByFormat:
		return locales.MainFilterFormat()
	case catalog.ByAuthor:
		return locales.CommonAuthor()
	case catalog.BySeries:
		return locales.CommonSeries()
	case catalog.ByTag:
		return locales.CommonTag()
	case catalog.ByPublisher:
		return locales.CommonPublisher()
	case catalog.ByLanguage:
		return locales.CommonLanguage()
	case catalog.ByBookType:
		return locales.BookTypesTitle()
	case catalog.ByBookStatus:
		return locales.CommonBookStatus()
	}
	return ""
}

// sortLabel names an order in the sort menu.
func sortLabel(k catalog.SortKey) string {
	switch k {
	case catalog.SortDateAdded:
		return locales.MainSortDateAdded()
	case catalog.SortTitle:
		return locales.CommonTitle()
	case catalog.SortAuthor:
		return locales.CommonAuthor()
	case catalog.SortSeries:
		return locales.CommonSeries()
	case catalog.SortRating:
		return locales.CommonRating()
	case catalog.SortPublished:
		return locales.CommonPublished()
	case catalog.SortSize:
		return locales.MainSortSize()
	case catalog.SortModified:
		return locales.MainSortModified()
	}
	return k.Label()
}

func (a *App) emptyState(c *ui.Context) {
	ui.Column(c).Grow(1).Center().Gap(theme.Space12).Padding(theme.Space48).Children(func() {
		ui.Box(c).Size(56, 56).Radius(theme.RadiusFull).Background(pal().Subtle).Center().Children(func() {
			ic := icons.Search
			if len(a.books) == 0 {
				ic = icons.BookOpen
			}
			ui.Icon(c, ic).FontSize(24).TextColor(pal().IconMuted)
		})
		if len(a.books) == 0 {
			ui.Text(c, locales.MainEmptyTitle()).FontWeight(600).FontSize(18)
			ui.Text(c, locales.MainEmptyHint()).TextColor(pal().TextSecondary)
			ui.Row(c).Gap(theme.Space8).Wrap().Margin(theme.Space8, 0, 0, 0).Children(func() {
				if widgets.Button(c, widgets.Primary, icons.Plus, locales.CommonAddBooks()).Disabled(!a.canChooseImport()).Clicked() {
					a.chooseBooks()
				}
				if widgets.Button(c, widgets.Secondary, icons.Folder, locales.BatchAddFolders()).Disabled(!a.canChooseImport()).Clicked() {
					a.chooseImport(true)
				}
			})
			return
		}
		title, hint, action := locales.MainNoMatchTitle(), locales.MainNoMatchHint(), locales.MainClearFilters()
		if a.query.Shelf == catalog.RecentlyAdded && a.counts.Recent == 0 && a.query.Search == "" {
			title, hint, action = locales.MainNoRecent(), "", locales.MainNavAllBooks()
		}
		ui.Text(c, title).FontWeight(600).FontSize(18)
		if hint != "" {
			ui.Text(c, hint).TextColor(pal().TextSecondary)
		}
		if widgets.Button(c, widgets.Secondary, nil, action).Margin(theme.Space8, 0, 0, 0).Clicked() {
			shelf := catalog.AllBooks
			if a.query.Shelf == catalog.RecentlyAdded && a.counts.Recent > 0 {
				shelf = a.query.Shelf
			}
			a.query.Search = ""
			a.setQuery(shelf, catalog.Filter{})
		}
	})
}

func groupDigits(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

var languageNames = map[string]string{
	"eng": "English", "zho": "Chinese", "jpn": "Japanese", "kor": "Korean", "fra": "French", "deu": "German",
	"spa": "Spanish", "ita": "Italian", "por": "Portuguese", "rus": "Russian", "ara": "Arabic", "nld": "Dutch",
	"swe": "Swedish", "pol": "Polish", "tur": "Turkish", "lat": "Latin", "und": "Undetermined",
}

func languageName(code string) string {
	if simplifiedChinese() {
		if n := chineseBookLanguages[code]; n != "" {
			return n
		}
	}
	if n, ok := languageNames[code]; ok {
		return n
	}
	return code
}

var chineseBookLanguages = map[string]string{
	"eng": "英语", "zho": "中文", "chi": "中文", "jpn": "日语", "kor": "韩语", "fra": "法语", "fre": "法语",
	"deu": "德语", "ger": "德语", "spa": "西班牙语", "ita": "意大利语", "por": "葡萄牙语", "rus": "俄语",
	"ara": "阿拉伯语", "nld": "荷兰语", "dut": "荷兰语", "swe": "瑞典语",
	"pol": "波兰语", "tur": "土耳其语", "lat": "拉丁语", "und": "未确定", "dan": "丹麦语", "nor": "挪威语",
	"nob": "书面挪威语", "fin": "芬兰语", "ell": "希腊语", "gre": "希腊语", "ces": "捷克语", "cze": "捷克语",
	"heb": "希伯来语", "hin": "印地语", "vie": "越南语", "tha": "泰语", "ind": "印度尼西亚语",
	"ukr": "乌克兰语", "hun": "匈牙利语", "ron": "罗马尼亚语", "rum": "罗马尼亚语",
	"epo": "世界语", "cat": "加泰罗尼亚语",
}

// pal is the palette of the frame being built.
func pal() *theme.Palette { return theme.P() }
