package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/calibre"
	"dalibre/internal/catalog"
	"dalibre/internal/plugin"
)

// pluginIcon is the icon a plugin picked from Dalibre's set.
func pluginIcon(m *plugin.Manifest) *ui.SVG {
	if strings.HasPrefix(m.ID, catalogPrefix) {
		return icons.Rss
	}
	switch m.IconName() {
	case "library":
		return icons.Library
	case "book-open":
		return icons.BookOpen
	case "database":
		return icons.Database
	case "network":
		return icons.Network
	case "building":
		return icons.Building
	case "bookmark":
		return icons.Bookmark
	case "layers":
		return icons.Layers
	}
	return icons.Globe
}

// formatPurpose says what a format is for, beside its badge.
func formatPurpose(format string) string {
	switch format {
	case "EPUB":
		return locales.GetBooksPurposeEpub()
	case "KEPUB":
		return locales.GetBooksPurposeKepub()
	case "AZW", "AZW3":
		return locales.GetBooksPurposeAzw3()
	case "MOBI":
		return locales.GetBooksPurposeMobi()
	case "PDF":
		return locales.GetBooksPurposePdf()
	case "TXT":
		return locales.GetBooksPurposeTxt()
	case "FB2":
		return locales.GetBooksPurposeFb2()
	case "CBZ":
		return locales.GetBooksPurposeCbz()
	case "DJVU":
		return locales.GetBooksPurposeDjvu()
	}
	return ""
}

// ---- Sidebar

// getBooksNav is the sidebar's Get books entry, in a group of its own.
func (a *App) getBooksNav(c *ui.Context) {
	if a.page != pageGetBooks && len(a.sources()) == 0 {
		return
	}
	ui.Column(c).Gap(theme.Space2).AlignItems(ui.Stretch).Children(func() {
		a.navItem(c, "getbooks", icons.Download, locales.CommonGetBooks(), 0, a.page == pageGetBooks, nil, a.openGetBooks)
	})
}

// ---- Toolbar

func (a *App) getBooksToolbar(c *ui.Context) {
	right := float32(theme.Space24)
	if !a.detailShown() {
		right += c.TitleBar().Right
	}
	srcs := a.gbSources()
	var one *plugin.Plugin
	if a.gb.source != allSources && len(srcs) == 1 {
		one = srcs[0]
	}
	ui.Row(c).Height(theme.ToolbarHeight).Padding(0, right, 0, theme.Space32).Gap(theme.Space8).AlignItems(ui.Center).DragWindow().Children(func() {
		ui.Text(c, locales.CommonGetBooks()).FontWeight(600).FontSize(22).LetterSpacing(-0.4).SingleLine().Grow(1)
		if one != nil {
			if widgets.IconButton(c, icons.Sliders, locales.GetBooksSourceSettings(pluginDisplayName(one.Manifest.ID, one.Manifest.Name)), false).Clicked() {
				a.openCatalogSheet(strings.TrimPrefix(one.Manifest.ID, catalogPrefix))
			}
		}
		a.detailToggleButton(c, locales.GetBooksDetailsTooltip())
		a.sharingButton(c)
		a.agentsButton(c)
		a.pluginsButton(c)
	})
}

// ---- Main column

func (a *App) getBooksContent(c *ui.Context) {
	g := &a.gb
	srcs := a.gbSources()
	if len(srcs) == 0 {
		a.noSources(c)
		return
	}
	ui.Column(c).Padding(0, theme.Space32, theme.Space12, theme.Space32).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			a.sourcePicker(c)
			placeholder := locales.GetBooksSearchAll()
			if g.source != allSources && len(srcs) == 1 {
				placeholder = locales.GetBooksSearchSource(pluginDisplayName(srcs[0].Manifest.ID, srcs[0].Manifest.Name))
			}
			f := ui.SearchField(c, &g.text).Placeholder(placeholder).Label(locales.GetBooksSearchLabel()).Grow(1).Bind(&g.focus)
			if f.Submitted() {
				a.gbSearch()
			}
			if f.Changed() && strings.TrimSpace(g.text) == "" && g.query != "" {
				a.gbSearch() // cleared: back to browsing
			}
		})
		if s := a.resultsCount(srcs); s != "" {
			ui.Row(c).Justify(ui.End).Children(func() {
				ui.Text(c, s).FontSize(12).TextColor(pal().TextTertiary)
			})
		}
	})
	switch {
	case g.source == allSources:
		a.allSourcesBody(c, srcs)
	case len(srcs) == 1:
		a.sourceBody(c, srcs[0])
	}
}

// sourcePicker is the drop-down left of the search box: All sources and
// every book source, with what each holds and whether it is set up.
func (a *App) sourcePicker(c *ui.Context) {
	g := &a.gb
	label, icon := locales.CommonAllSources(), icons.Layers
	if p := a.gbSource(g.source); p != nil {
		label, icon = pluginDisplayName(p.Manifest.ID, p.Manifest.Name), pluginIcon(p.Manifest)
	}
	b := ui.ButtonBase(c).Width(220).Height(theme.ControlM).Padding(0, theme.Space8, 0, theme.Space10).Gap(theme.Space8).AlignItems(ui.Center).
		Radius(theme.RadiusSM).Background(pal().Surface).Border(1, pal().Border).Label(locales.GetBooksSourceLabel(label))
	if b.Hovered() {
		b.Border(1, pal().BorderStrong)
	}
	b.PopoverMenuButton(func(m *ui.Menu) {
		m.MaxWidth(320)
		if m.Item(locales.CommonAllSources()).Subtitle(locales.GetBooksSearchAllAtOnce()).Icon(icons.Menu(icons.Layers)).Checked(g.source == allSources).Chosen() {
			a.gbSetSource(allSources)
		}
		sources := a.sources()
		if len(sources) > 0 {
			m.Separator()
		}
		for _, p := range sources {
			mf := p.Manifest
			display := pluginDisplayManifest(mf)
			it := m.Item(display.Name).ID(mf.ID).Subtitle(display.Description).Icon(icons.Menu(pluginIcon(mf))).Checked(g.source == mf.ID)
			if it.Chosen() {
				a.gbSetSource(mf.ID)
			}
		}
		m.Separator()
		if m.Item(locales.GetBooksAddOPDS()).Icon(icons.Menu(icons.Rss)).Chosen() {
			a.openCatalogSheet("")
		}
	})
	b.Children(func() {
		ui.Icon(c, icon).FontSize(15).TextColor(pal().Icon)
		ui.Text(c, label).FontSize(13).SingleLine().Grow(1)
		ui.Icon(c, icons.ChevronDown).FontSize(14).TextColor(pal().IconMuted)
	})
}

// resultsCount says how much the page shows.
func (a *App) resultsCount(srcs []*plugin.Plugin) string {
	g := &a.gb
	if g.query == "" {
		return ""
	}
	if g.source == allSources {
		answered := 0
		for _, p := range srcs {
			if l := a.gbList(p); l != nil && !l.loading && l.err == nil {
				answered++
			}
		}
		return locales.GetBooksSourcesAnswered(answered, len(srcs))
	}
	if len(srcs) == 1 {
		if l := a.gbList(srcs[0]); l != nil && l.page > 0 {
			return resultCountText(len(l.items), l.hasMore)
		}
	}
	return ""
}

// resultCountText is "12 results", or "12+ results" while more can be loaded.
func resultCountText(n int, more bool) string {
	if more {
		return locales.GetBooksResultCountMore(n)
	}
	return locales.GetBooksResultCount(n)
}

func (a *App) sourceBody(c *ui.Context, p *plugin.Plugin) {
	if a.gb.query != "" {
		a.resultsList(c, p)
	} else {
		a.getBooksPrompt(c, pluginIcon(p.Manifest), locales.GetBooksSearchSource(pluginDisplayName(p.Manifest.ID, p.Manifest.Name)), p.Manifest.Description)
	}
}

// resultsList is a scrolling list of a source's results, with more on
// demand.
func (a *App) resultsList(c *ui.Context, p *plugin.Plugin) {
	l := a.gbList(p)
	if l == nil || l.page == 0 {
		switch {
		case l != nil && l.err != nil:
			a.sourceProblem(c, p, sourceState(l.err), l.err, func() { a.gbRetry(p) })
		default:
			ui.Column(c).Grow(1).Center().Gap(theme.Space12).Children(func() {
				ui.Spinner(c).Size(24, 24).Label(locales.CommonSearching())
				ui.Text(c, locales.GetBooksSearchingSource(pluginDisplayName(p.Manifest.ID, p.Manifest.Name))).TextColor(pal().TextSecondary)
			})
		}
		return
	}
	if len(l.items) == 0 {
		a.noResults(c)
		return
	}
	ui.Scroll(c).Grow(1).MinHeight(0).Padding(0, theme.Space24, theme.Space24, theme.Space24).Gap(theme.Space4).AlignItems(ui.Stretch).Children(func() {
		for _, r := range l.items {
			a.resultRow(c.Key(r.ID), p, r)
		}
		ui.Row(c).Padding(theme.Space12, 0).Justify(ui.Center).Children(func() {
			switch {
			case l.loading:
				ui.Spinner(c).Size(20, 20).Label(locales.GetBooksLoadingMore())
			case l.err != nil:
				a.inlineProblem(c, p, l.err, func() { a.gbRetry(p) })
			case l.hasMore:
				if widgets.Button(c, widgets.Ghost, nil, locales.GetBooksShowMore()).Clicked() {
					a.gbLoad(p, true)
				}
			}
		})
	})
}

// resultRow is the ResultRow component: a book a source found, and what
// can be done with it.
func (a *App) resultRow(c *ui.Context, p *plugin.Plugin, r plugin.Result) {
	a.resultRowWithCover(c, p, r, a.resultCover(p.Manifest.ID, r))
}

func (a *App) resultRowWithCover(c *ui.Context, p *plugin.Plugin, r plugin.Result, bmp *ui.Bitmap) {
	src := p.Manifest.ID
	sel := a.gb.selected != nil && a.gb.selected.source == src && a.gb.selected.result.ID == r.ID
	row := ui.ButtonBase(c).Padding(theme.Space10, theme.Space12).Gap(theme.Space16).Radius(theme.RadiusMD).
		AlignItems(ui.Center).Label(r.Title).AccessSelected(sel)
	switch {
	case sel:
		row.Background(pal().Selected).Border(1, pal().BorderSelected)
	case row.Hovered():
		row.Background(pal().Hover)
	}
	row.OnClick(func() { a.gbSelect(src, r) }).Children(func() {
		coverOf(c, &calibre.Book{Title: r.Title, Authors: r.Authors}, bmp, 40, 58, true)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			t := ui.Text(c, r.Title).FontSize(14).FontWeight(500).SingleLine()
			if sel {
				t.TextColor(pal().TextAccent)
			}
			if len(r.Authors) > 0 {
				ui.Text(c, strings.Join(r.Authors, ", ")).FontSize(13).TextColor(pal().TextSecondary).SingleLine()
			}
			if meta := resultMeta(r); meta != "" {
				ui.Text(c, meta).FontSize(12).TextColor(pal().TextTertiary).SingleLine()
			}
		})
		ui.Row(c).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
			for i, f := range r.Formats {
				if i < 3 {
					widgets.FormatBadge(c.Key(f.Format), f.Format, true)
				}
			}
			if s := r.Formats[0].Size; s > 0 {
				ui.Text(c, humanSize(s)).Font(theme.FontMono).FontSize(11).TextColor(pal().TextTertiary)
			}
		})
		ui.Row(c).Width(132).Justify(ui.End).Children(func() { a.resultAction(c, p, r, sel) })
	})
}

// resultMeta is the line under a result's author: language, year, tags.
func resultMeta(r plugin.Result) string {
	var parts []string
	if code := calibre.LanguageCode(r.Language); code != "" {
		parts = append(parts, languageName(code))
	}
	if t := plugin.ParseDate(r.Pubdate); !t.IsZero() {
		parts = append(parts, fmt.Sprint(t.Year()))
	}
	if len(r.Tags) > 0 {
		parts = append(parts, strings.Join(r.Tags[:min(2, len(r.Tags))], ", "))
	}
	return strings.Join(parts, " · ")
}

// resultAction is what a row offers: Get, the download's progress, or
// that the book is in the library already.
func (a *App) resultAction(c *ui.Context, p *plugin.Plugin, r plugin.Result, sel bool) {
	src := p.Manifest.ID
	if id := a.inLibrary(r); id != 0 {
		b := ui.ButtonBase(c).Padding(theme.Space4, theme.Space6).Gap(theme.Space6).Radius(theme.RadiusSM).AlignItems(ui.Center).Label(locales.GetBooksInLibraryShow(r.Title))
		if b.Hovered() {
			b.Background(pal().Hover)
		}
		b.OnClick(func() { a.showInLibrary(id) }).Children(func() {
			ui.Icon(c, icons.CheckCircle).FontSize(14).TextColor(pal().Success.FG)
			ui.Text(c, locales.GetBooksInLibrary()).FontSize(12).FontWeight(500).TextColor(pal().Success.FG)
		})
		return
	}
	if d := a.downloadOf(src, r); d != nil && !d.finished {
		ui.Column(c).Width(120).Gap(theme.Space4).AlignItems(ui.Stretch).Children(func() {
			ui.Progress(c, d.fraction()).Height(4)
			ui.Text(c, d.progressText()).Font(theme.FontMono).FontSize(11).TextColor(pal().TextTertiary).TextAlign(ui.End).SingleLine()
		})
		return
	}
	format := a.gbFormat(src, r)
	v := widgets.Secondary
	if sel {
		v = widgets.Primary
	}
	if widgets.ButtonSized(c, v, icons.Download, locales.GetBooksGetFormat(format), theme.ControlS).Tooltip(locales.GetBooksDownloadTooltip(format)).Clicked() {
		a.getBook(p, r, format)
	}
}

// gbFormat is the format chosen for r in the detail panel, or its first.
func (a *App) gbFormat(source string, r plugin.Result) string {
	f := a.gb.format[resultKey{source, r.ID}]
	if f != "" && slices.ContainsFunc(r.Formats, func(x plugin.Format) bool { return x.Format == f }) {
		return f
	}
	return r.Formats[0].Format
}

// getBook downloads r as format into the library.
func (a *App) getBook(p *plugin.Plugin, r plugin.Result, format string) {
	if a.lib == nil {
		a.toast("%s", locales.GetBooksOpenLibraryFirst())
		return
	}
	current, ok := a.currentResult(p, r.ID)
	if !ok || current.Title != r.Title || !slices.Equal(current.Formats, r.Formats) || !slices.ContainsFunc(current.Formats, func(f plugin.Format) bool { return f.Format == format }) {
		a.toast("%s", locales.GetBooksSelectBook())
		return
	}
	a.downloadBook(p, current, format)
}

// showInLibrary goes to book id in the library.
func (a *App) showInLibrary(id int64) {
	a.query.Search = ""
	a.setQuery(catalog.AllBooks, catalog.Filter{})
	a.curID = id
}

func (a *App) allSourcesBody(c *ui.Context, srcs []*plugin.Plugin) {
	g := &a.gb
	if g.query == "" {
		a.getBooksPrompt(c, icons.Layers, locales.GetBooksSearchAllAtOnce(), locales.GetBooksAllSourcesHint())
		return
	}
	ui.Scroll(c).Grow(1).MinHeight(0).Padding(0, theme.Space24, theme.Space24, theme.Space24).Gap(theme.Space20).AlignItems(ui.Stretch).Children(func() {
		for _, p := range srcs {
			ui.Column(c.Key(p.Manifest.ID)).Gap(theme.Space2).AlignItems(ui.Stretch).Children(func() { a.sourceGroup(c, p) })
		}
	})
}

// sourceGroup is the SourceGroupHeader component and the source's first
// results.
func (a *App) sourceGroup(c *ui.Context, p *plugin.Plugin) {
	m := p.Manifest
	name := pluginDisplayName(m.ID, m.Name)
	l := a.gbList(p)
	var err error
	if l != nil {
		err = l.err
	}
	kind := sourceState(err)
	ui.Row(c).Padding(theme.Space8, theme.Space4).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, pluginIcon(m)).FontSize(16).TextColor(pal().Icon)
		ui.Text(c, name).FontSize(13).FontWeight(600)
		link := func(label string, chevron bool, onClick func()) {
			b := ui.ButtonBase(c).Padding(theme.Space2, theme.Space4).Gap(theme.Space2).Radius(theme.RadiusXS).AlignItems(ui.Center).Label(locales.GetBooksLabelValue(label, name))
			b.OnClick(onClick).Children(func() {
				t := ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(pal().TextAccent)
				if b.Hovered() {
					t.Underline()
				}
				if chevron {
					ui.Icon(c, icons.ChevronRight).FontSize(12).TextColor(pal().TextAccent)
				}
			})
		}
		switch {
		case kind == plugin.KindSettings || kind == plugin.KindAuth:
			ui.Text(c, problemTitle(p, kind)).FontSize(12).TextColor(pal().Warning.FG).Grow(1).SingleLine()
			link(locales.GetBooksSetUp(), false, func() { a.openCatalogSheet(strings.TrimPrefix(m.ID, catalogPrefix)) })
		case err != nil:
			ui.Text(c, problemTitle(p, kind)).FontSize(12).TextColor(pal().Danger.FG).Grow(1).SingleLine()
			link(locales.CommonRetry(), false, func() { a.gbRetry(p) })
			if kind == plugin.KindUnavailable || kind == plugin.KindTimeout {
				link(locales.GetBooksAddOPDS(), false, func() { a.openCatalogSheet("") })
			}
		case l == nil || l.loading && l.page == 0:
			ui.Spinner(c).Size(14, 14).Label(locales.CommonSearching())
			ui.Text(c, locales.GetBooksSearching()).FontSize(12).TextColor(pal().TextTertiary).Grow(1)
		default:
			ui.Text(c, resultCountText(len(l.items), l.hasMore)).Font(theme.FontMono).FontSize(11).TextColor(pal().TextTertiary).Grow(1)
			if len(l.items) > 0 {
				link(locales.CommonSeeAll(), true, func() { a.gbSetSource(m.ID) })
			}
		}
	})
	if l != nil && err == nil {
		for _, r := range l.items[:min(allPreview, len(l.items))] {
			a.resultRow(c.Key(r.ID), p, r)
		}
	}
}

// ---- States

// problemTitle says in a line why a source can't be used.
func problemTitle(p *plugin.Plugin, kind plugin.ErrorKind) string {
	switch kind {
	case plugin.KindSettings:
		return locales.GetBooksNeeds(strings.Join(pluginDisplayMissing(p), ", "))
	case plugin.KindAuth:
		return locales.GetBooksNeedsSignIn()
	case plugin.KindRateLimited:
		return locales.GetBooksIsBusy()
	case plugin.KindUnavailable, plugin.KindTimeout:
		return locales.GetBooksIsntAnswering()
	case plugin.KindNotFound:
		return locales.GetBooksDoesntHaveThat()
	}
	return locales.GetBooksPluginFailedShort()
}

// problemSentence is problemTitle as a sentence about the source, for the
// banner above a list.
func problemSentence(p *plugin.Plugin, kind plugin.ErrorKind) string {
	name := pluginDisplayName(p.Manifest.ID, p.Manifest.Name)
	switch kind {
	case plugin.KindSettings:
		return locales.GetBooksInlineNeeds(name, strings.Join(pluginDisplayMissing(p), ", "))
	case plugin.KindAuth:
		return locales.GetBooksInlineNeedsSignIn(name)
	case plugin.KindRateLimited:
		return locales.GetBooksInlineBusy(name)
	case plugin.KindUnavailable, plugin.KindTimeout:
		return locales.GetBooksInlineNotAnswering(name)
	case plugin.KindNotFound:
		return locales.GetBooksInlineDoesntHaveThat(name)
	}
	return locales.GetBooksInlinePluginFailed(name)
}

// sourceProblem fills the page with why a source can't be used, and what
// to do about it.
func (a *App) sourceProblem(c *ui.Context, p *plugin.Plugin, kind plugin.ErrorKind, err error, retry func()) {
	m := pluginDisplayManifest(p.Manifest)
	unavailable := kind == plugin.KindUnavailable || kind == plugin.KindTimeout
	ui.Column(c).Grow(1).Center().Gap(theme.Space12).Padding(theme.Space48).Children(func() {
		ic := icons.Alert
		title, body := locales.GetBooksSourceNotAnswering(m.Name), locales.GetBooksCheckConnection()
		if msg := errText(err); msg != "" {
			body = msg // what the plugin knows is wrong beats a guess
		}
		switch kind {
		case plugin.KindSettings, plugin.KindAuth:
			ic = icons.Key
			title = locales.GetBooksSourceNeedsSetup(m.Name)
			body = locales.GetBooksFillInSettings(strings.Join(pluginDisplayMissing(p), ", "))
			if kind == plugin.KindAuth {
				body = locales.GetBooksAuthRefused(errText(err))
			}
		case plugin.KindRateLimited:
			title, body = locales.GetBooksSourceBusy(m.Name), locales.GetBooksSlowDown()
		case plugin.KindInvalid, plugin.KindScript, plugin.KindPermission:
			title, body = locales.GetBooksPluginFailed(m.Name), errText(err)
		}
		ui.Box(c).Size(48, 48).Radius(theme.RadiusFull).Background(pal().Subtle).Center().Children(func() {
			ui.Icon(c, ic).FontSize(20).TextColor(pal().IconMuted)
		})
		ui.Text(c, title).FontWeight(600).FontSize(16).TextAlign(ui.Center)
		ui.Text(c, body).FontSize(13).TextColor(pal().TextSecondary).TextAlign(ui.Center).MaxWidth(420)
		if kind == plugin.KindSettings || kind == plugin.KindAuth {
			if widgets.Button(c, widgets.Primary, nil, locales.SettingsEditCatalogTitle()).Margin(theme.Space8, 0, 0, 0).Clicked() {
				a.openCatalogSheet(strings.TrimPrefix(m.ID, catalogPrefix))
			}
		} else if retry != nil || unavailable {
			ui.Row(c).Margin(theme.Space8, 0, 0, 0).Gap(theme.Space8).Justify(ui.Center).Wrap().Children(func() {
				if retry != nil && widgets.Button(c, widgets.Secondary, icons.Refresh, locales.CommonTryAgain()).Clicked() {
					retry()
				}
				if unavailable && widgets.Button(c, widgets.Secondary, icons.Rss, locales.GetBooksAddOPDS()).Clicked() {
					a.openCatalogSheet("")
				}
			})
		}
	})
}

// inlineProblem is a banner for a failure that keeps what loaded.
func (a *App) inlineProblem(c *ui.Context, p *plugin.Plugin, err error, retry func()) {
	kind := sourceState(err)
	ui.Row(c).Grow(1).Padding(theme.Space8, theme.Space8, theme.Space8, theme.Space12).Gap(theme.Space8).Radius(theme.RadiusMD).
		Background(pal().Warning.BG).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icons.Alert).FontSize(14).TextColor(pal().Warning.FG)
		ui.Text(c, problemSentence(p, kind)).FontSize(12).TextColor(pal().Warning.FG).Grow(1)
		if widgets.ButtonSized(c, widgets.Secondary, icons.Refresh, locales.CommonRetry(), theme.ControlS).Clicked() {
			retry()
		}
		if kind == plugin.KindUnavailable || kind == plugin.KindTimeout {
			if widgets.ButtonSized(c, widgets.Secondary, icons.Rss, locales.GetBooksAddOPDS(), theme.ControlS).Clicked() {
				a.openCatalogSheet("")
			}
		}
	})
}

func errText(err error) string {
	if simplifiedChinese() {
		return presentError(err)
	}
	var pe *plugin.Error
	if errors.As(err, &pe) {
		return pe.Msg
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func (a *App) noResults(c *ui.Context) {
	ui.Column(c).Grow(1).Center().Gap(theme.Space12).Padding(theme.Space48).Children(func() {
		ui.Box(c).Size(48, 48).Radius(theme.RadiusFull).Background(pal().Subtle).Center().Children(func() {
			ui.Icon(c, icons.Search).FontSize(20).TextColor(pal().IconMuted)
		})
		ui.Text(c, locales.GetBooksNoMatch(a.gb.query)).FontWeight(600).FontSize(16)
		ui.Text(c, locales.GetBooksNoMatchHint()).FontSize(13).TextColor(pal().TextSecondary).TextAlign(ui.Center).MaxWidth(420)
		if len(a.sources()) > 1 {
			if widgets.Button(c, widgets.Secondary, icons.Layers, locales.GetBooksSearchAllSources()).Margin(theme.Space8, 0, 0, 0).Clicked() {
				a.gbSetSource(allSources)
			}
		}
	})
}

func (a *App) getBooksPrompt(c *ui.Context, icon *ui.SVG, title, body string) {
	ui.Column(c).Grow(1).Center().Gap(theme.Space12).Padding(theme.Space48).Children(func() {
		ui.Box(c).Size(48, 48).Radius(theme.RadiusFull).Background(pal().Subtle).Center().Children(func() {
			ui.Icon(c, icon).FontSize(20).TextColor(pal().IconMuted)
		})
		ui.Text(c, title).FontWeight(600).FontSize(16)
		if body != "" {
			ui.Text(c, body).FontSize(13).TextColor(pal().TextSecondary).TextAlign(ui.Center).MaxWidth(420)
		}
	})
}

func (a *App) noSources(c *ui.Context) {
	ui.Column(c).Grow(1).Center().Gap(theme.Space12).Padding(theme.Space48).Children(func() {
		ui.Box(c).Size(48, 48).Radius(theme.RadiusFull).Background(pal().Subtle).Center().Children(func() {
			ui.Icon(c, icons.Rss).FontSize(20).TextColor(pal().IconMuted)
		})
		if len(a.catalogs) > 0 {
			title, hint := locales.GetBooksNoSourcesTitle(), locales.GetBooksCheckCatalogs()
			if a.settings.OPDS.NotInGetBooks {
				title, hint = locales.GetBooksSearchDisabled(), locales.GetBooksEnableCatalogs()
			} else {
				for _, p := range a.catalogs {
					if st := a.catalogStatus[strings.TrimPrefix(p.Manifest.ID, catalogPrefix)]; st != nil && st.checking {
						ui.Text(c, locales.SettingsCheckingCatalog()).TextColor(pal().TextSecondary)
						return
					}
				}
			}
			ui.Text(c, title).FontWeight(600).FontSize(16)
			ui.Text(c, hint).FontSize(13).TextColor(pal().TextSecondary).TextAlign(ui.Center).MaxWidth(420)
			if widgets.Button(c, widgets.Primary, icons.Sliders, locales.CatalogSettingsTooltip()).Margin(theme.Space8, 0, 0, 0).Clicked() {
				a.openSettings(sectionOPDS)
			}
			return
		}
		ui.Text(c, locales.GetBooksNoSourcesTitle()).FontWeight(600).FontSize(16)
		ui.Text(c, locales.GetBooksNoSourcesBody()).FontSize(13).TextColor(pal().TextSecondary).TextAlign(ui.Center)
		if widgets.Button(c, widgets.Primary, icons.Rss, locales.GetBooksAddOPDS()).Margin(theme.Space8, 0, 0, 0).Clicked() {
			a.openCatalogSheet("")
		}
	})
}

// ---- Detail panel

// resultDetail is the detail panel for the result picked: cover, the
// formats to download, and all the source says about it.
func (a *App) resultDetail(c *ui.Context) {
	ref := a.gb.selected
	if ref == nil || a.pluginByID(ref.source) == nil {
		ui.Column(c).Grow(1).Center().Gap(theme.Space8).Padding(theme.Space32).Children(func() {
			ui.Icon(c, icons.BookOpen).FontSize(28).TextColor(pal().IconMuted)
			ui.Text(c, locales.GetBooksSelectBook()).TextColor(pal().TextTertiary).TextAlign(ui.Center)
		})
		return
	}
	p := a.pluginByID(ref.source)
	src := ref.source
	r := ref.result
	ui.Scroll(c).Grow(1).Padding(theme.Space24).Gap(theme.Space24).AlignItems(ui.Stretch).Children(func() {
		ui.Column(c).Gap(theme.Space16).AlignItems(ui.Center).Children(func() {
			ui.Row(c).FillWidth().Justify(ui.Center).Padding(theme.Space24, 0).Radius(theme.RadiusLG).Background(pal().Subtle).Children(func() {
				coverOf(c, &calibre.Book{Title: r.Title, Authors: r.Authors}, a.resultCover(src, r), 152, 228, false)
			})
			ui.Column(c).FillWidth().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, r.Title).FontWeight(600).FontSize(20).FixedLineHeight(26).LetterSpacing(-0.3).TextAlign(ui.Center).Selectable()
				if len(r.Authors) > 0 {
					ui.Text(c, strings.Join(r.Authors, ", ")).FontSize(14).TextColor(pal().TextAccent).TextAlign(ui.Center)
				}
			})
		})
		a.resultDownload(c, p, r)
		widgets.Hairline(c)
		a.resultFacts(c, p, r)
		if r.Description != "" {
			widgets.Hairline(c)
			ui.Column(c).Gap(theme.Space8).AlignItems(ui.Stretch).Children(func() {
				widgets.Overline(c, locales.GetBooksAbout())
				ui.Text(c, htmlToText(r.Description)).FontSize(13).FixedLineHeight(20).TextColor(pal().TextSecondary).Selectable()
			})
		}
		ui.Row(c).Gap(theme.Space6).AlignItems(ui.Start).Children(func() {
			from := locales.GetBooksFromCatalog(pluginDisplayName(p.Manifest.ID, p.Manifest.Name))
			ui.Icon(c, icons.Rss).FontSize(12).TextColor(pal().IconMuted)
			ui.Text(c, from).
				FontSize(11).TextColor(pal().TextTertiary).Grow(1)
		})
	})
}

// resultDownload is DOWNLOAD AS: a radio list of the formats with their
// sizes, and the button adding the book.
func (a *App) resultDownload(c *ui.Context, p *plugin.Plugin, r plugin.Result) {
	src := p.Manifest.ID
	k := resultKey{src, r.ID}
	chosen := a.gbFormat(src, r)
	inLib := a.inLibrary(r)
	d := a.downloadOf(src, r)
	ui.Column(c).Gap(theme.Space8).AlignItems(ui.Stretch).Children(func() {
		widgets.Overline(c, locales.GetBooksDownloadAs())
		for _, f := range r.Formats {
			opt := ui.ButtonBase(c.Key(f.Format)).Height(36).Padding(0, theme.Space10).Gap(theme.Space10).Radius(theme.RadiusMD).AlignItems(ui.Center).
				Role(ui.RoleRadio).Label(f.Format)
			switch {
			case f.Format == chosen:
				opt.Background(pal().Selected).Border(1.5, pal().BorderSelected)
			case opt.Hovered():
				opt.Background(pal().Hover).Border(1, pal().BorderStrong)
			default:
				opt.Background(pal().Surface).Border(1, pal().Border)
			}
			opt.OnClick(func() { a.gb.format[k] = f.Format }).Children(func() {
				widgets.FormatBadge(c, f.Format, false)
				ui.Text(c, formatPurpose(f.Format)).FontSize(13).Grow(1).SingleLine()
				if f.Size > 0 {
					ui.Text(c, humanSize(f.Size)).Font(theme.FontMono).FontSize(11).TextColor(pal().TextTertiary)
				}
			})
		}
		switch {
		case inLib != 0:
			if widgets.Button(c, widgets.Secondary, icons.CheckCircle, locales.GetBooksInLibraryShowButton()).Clicked() {
				a.showInLibrary(inLib)
			}
		case d != nil && !d.finished:
			ui.Column(c).Gap(theme.Space6).AlignItems(ui.Stretch).Children(func() {
				ui.Progress(c, d.fraction()).Height(4)
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, locales.GetBooksDownloading(d.progressText())).FontSize(12).TextColor(pal().TextSecondary).Grow(1)
					if widgets.ButtonSized(c, widgets.Ghost, icons.X, locales.CommonCancel(), theme.ControlS).Clicked() {
						d.cancel()
					}
				})
			})
		default:
			if widgets.Button(c, widgets.Primary, icons.Download, locales.GetBooksAddToLibrary()).Disabled(a.lib == nil).Clicked() {
				a.getBook(p, r, chosen)
			}
			if d != nil && d.err != nil {
				ui.Text(c, pluginErrorText(a, d.result.Title, d.err)).FontSize(12).TextColor(pal().Danger.FG)
			}
		}
	})
}

// resultFacts is DETAILS: what the source knows, and the subjects.
func (a *App) resultFacts(c *ui.Context, p *plugin.Plugin, r plugin.Result) {
	ui.Column(c).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
		widgets.Overline(c, locales.GetBooksDetails())
		row := func(k, label, v string) {
			if v == "" {
				return
			}
			ui.Row(c.Key(k)).Gap(theme.Space12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, label).FontSize(13).TextColor(pal().TextTertiary).Width(84)
				ui.Text(c, v).FontSize(13).Grow(1).Selectable()
			})
		}
		if code := calibre.LanguageCode(r.Language); code != "" {
			row("language", locales.CommonLanguage(), languageName(code))
		}
		if t := plugin.ParseDate(r.Pubdate); !t.IsZero() {
			row("published", locales.CommonPublished(), r.Pubdate)
		}
		row("publisher", locales.CommonPublisher(), r.Publisher)
		row("book-status", locales.CommonBookStatus(), locales.In(i18n.Locale()).LibraryBookStatusLabel(r.BookStatus))
		if r.Series != "" {
			s := r.Series
			if r.SeriesIndex > 0 {
				s += " #" + seriesIndex(r.SeriesIndex)
			}
			row("series", locales.CommonSeries(), s)
		}
		for i, fl := range r.Fields {
			field := pluginDisplayField(p.Manifest.ID, fl)
			row(fmt.Sprintf("field:%d", i), field.Label, field.Value)
		}
		row("tags", locales.CommonTags(), strings.Join(r.Tags, ", "))
		if r.URL != "" {
			l := ui.ButtonBase(c).Gap(theme.Space4).AlignItems(ui.Center).Label(locales.GetBooksOpenBookPageOn(pluginDisplayName(p.Manifest.ID, p.Manifest.Name)))
			l.OnClick(func() { openURL(r.URL) }).Children(func() {
				t := ui.Text(c, locales.GetBooksOpenBookPage()).FontSize(13).TextColor(pal().TextAccent)
				if l.Hovered() {
					t.Underline()
				}
				ui.Icon(c, icons.External).FontSize(12).TextColor(pal().TextAccent)
			})
		}
	})
}
