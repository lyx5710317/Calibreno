package app

import (
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/edition"
	"dalibre/internal/opds"
	"dalibre/internal/plugin"
	"dalibre/internal/settings"
)

// The Settings window (Figma "08 · OPDS & Settings"): one window for all
// of Dalibre's settings, in sections. ⌘, or Settings at the sidebar's
// foot opens it; other places open it at the section they are about.

type settingsSection int

const (
	sectionGeneral settingsSection = iota
	sectionLibrary
	sectionOPDS
	sectionPDFAI
	sectionMCP
	sectionTransfer
	sectionAI
	sectionDAV
	sectionDiagnostics
	sectionAIMemory
)

// sections lists the Settings sections. id is the stable key; the title
// shown comes from title(), so it follows the language.
type settingsEntry struct {
	section settingsSection
	id      string
	title   func() string
	icon    *ui.SVG
}

var sections = slices.DeleteFunc([]settingsEntry{
	{sectionGeneral, "General", locales.SettingsSectionGeneral, icons.Sliders},
	{sectionLibrary, "Library", locales.CommonLibrary, icons.Library},
	{sectionOPDS, "OPDS", locales.SettingsSectionOPDS, icons.Rss},
	{sectionAI, "ReaderAI", locales.SettingsAIService, icons.Sparkle},
	{sectionMCP, "MCP", locales.SettingsAgentsMemory, icons.Bot},
	{sectionDAV, "WebDAV", locales.SettingsDavBackup, icons.Refresh},
	{sectionTransfer, "Transfer", locales.SettingsSectionTransfer, icons.Send},
	{sectionDiagnostics, "Diagnostics", locales.DiagTitle, icons.CheckCircle},
}, func(entry settingsEntry) bool { return !entry.section.available() })

func (s settingsSection) available() bool {
	return !edition.Lite || s.group() != sectionAI && s.group() != sectionMCP
}

// Keep direct links from the reader, conversion dialog and MCP toolbar.
// Only the navigation highlights the parent of the selected tab.
func (s settingsSection) group() settingsSection {
	switch s {
	case sectionPDFAI:
		return sectionAI
	case sectionAIMemory:
		return sectionMCP
	}
	return s
}

func (a *App) settingsTabs(c *ui.Context, first, second settingsSection, left, right string, show func(*ui.Context)) {
	ui.Column(c.Key(first)).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Padding(theme.Space12, theme.Space20).Children(func() {
			tab := 0
			if a.section == second {
				tab = 1
			}
			ui.Tabs(c, &tab, left, right)
			if target := [2]settingsSection{first, second}[tab]; target != a.section {
				a.openSettings(target)
			}
		})
		widgets.Hairline(c)
		show(c.Key(a.section))
	})
}

// settingsWidth is the Settings window's width: Plugins' list and plugin
// beside the sections.
const settingsWidth = 920

// openSettings opens the Settings window at section.
func (a *App) openSettings(s settingsSection) {
	if !s.available() {
		return
	}
	if a.section == sectionDiagnostics && s != sectionDiagnostics {
		a.diagnostics.stop()
	}

	if !edition.Lite && !a.settingsOpen {
		a.resetPDFAIEdit()
	}
	if a.section.group() == sectionAI && s.group() != sectionAI {
		a.clearAIInputs()
	}
	if a.section == sectionDAV && s != sectionDAV {
		a.clearDAVInputs()
	}
	a.settingsOpen, a.section = true, s
	if s == sectionAIMemory {
		a.reloadAIMemory()
	}
}

func (a *App) settingsDialog(c *ui.Context) {
	if !a.settingsOpen {
		return
	}
	// One width for every section, the widest's: the window doesn't jump
	// as the user moves between them.
	widgets.CompactDialogFrame(c, &a.settingsOpen, settingsWidth, func() {
		ui.Text(c, locales.CommonSettings()).FontSize(14).FontWeight(600).Grow(1)
	}, func() {
		ui.Row(c).Height(540).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Width(168).Padding(theme.Space8).Gap(theme.Space2).Background(pal().Chrome).BorderWidth(0, 1, 0, 0).BorderColor(pal().BorderSubtle).AlignItems(ui.Stretch).Children(func() {
				for _, s := range sections {
					a.navItem(c, "settings:"+s.id, s.icon, s.title(), 0, a.section.group() == s.section, nil, func() { a.openSettings(s.section) })
				}
			})
			switch a.section {
			case sectionGeneral:
				a.generalPane(c)
			case sectionLibrary:
				a.libraryPane(c)
			case sectionOPDS:
				a.opdsPane(c)
			case sectionAI, sectionPDFAI:
				a.settingsTabs(c, sectionAI, sectionPDFAI, locales.ReadingAssistant(), locales.SettingsSectionPdfAI(), func(c *ui.Context) {
					if a.section == sectionAI {
						a.readingServicePane(c, sectionAI)
					} else {
						a.pdfAIPane(c)
					}
				})
			case sectionMCP, sectionAIMemory:
				a.settingsTabs(c, sectionMCP, sectionAIMemory, locales.SettingsSectionMCP(), locales.SettingsSectionAIMemory(), func(c *ui.Context) {
					if a.section == sectionMCP {
						a.mcpPane(c)
					} else {
						a.aiMemoryPane(c)
					}
				})
			case sectionTransfer:
				a.transferSettingsPane(c)
			case sectionDAV:
				a.readingServicePane(c, a.section)
			case sectionDiagnostics:
				a.diagnosticsPane(c)
			}
		})
	}, func() {
		if a.section == sectionAIMemory || a.section == sectionDiagnostics || a.section.group() == sectionAI || a.section == sectionDAV || a.section == sectionTransfer && a.transferTab != transferKindle {
			ui.Spacer(c)
		} else {
			ui.Text(c, locales.SettingsChangesApplyNote()).FontSize(12).TextColor(pal().TextTertiary).Grow(1)
		}
		if widgets.ButtonSized(c, widgets.Primary, nil, locales.CommonDone(), theme.ControlS).Clicked() {
			a.settingsOpen = false
		}
	})
	if !a.settingsOpen {
		a.closeSettings()
	}
	a.catalogSheet(c)
}

func (a *App) closeSettings() {
	a.settingsOpen = false
	a.diagnostics.stop()
	a.clearAIInputs()
	a.readers.ai.cancelEdit()
	a.clearDAVInputs()
}

func (a *App) clearDAVInputs() {
	if !a.connection(sectionDAV).Enabled {
		a.readers.dav.resetTest()
		a.readers.dav.password = ""
	}
}

func (a *App) clearAIInputs() {
	a.pdfAIEdit.key = ""
	if !a.connection(sectionAI).Enabled || a.readers.ai.editing {
		a.readers.ai.resetTest()
		a.readers.ai.password = ""
	}
}

// pane is a section's scrolling column.
func pane(c *ui.Context, fn func()) {
	ui.Scroll(c).Grow(1).MinWidth(0).Padding(theme.Space20).Gap(theme.Space16).AlignItems(ui.Stretch).Children(fn)
}

// labeled is a control with its label above, in a column; widgets.Field
// is for a row of fields.
func labeled(c *ui.Context, label string, control func()) {
	ui.Column(c.Key(label)).Gap(theme.Space6).AlignItems(ui.Stretch).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(pal().TextSecondary)
		control()
	})
}

// heading is a group's title and what it is for.
func heading(c *ui.Context, title, body string) {
	ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
		ui.Text(c, title).FontSize(13).FontWeight(600)
		if body != "" {
			ui.Text(c, body).FontSize(12).TextColor(pal().TextSecondary)
		}
	})
}

// ---- General

func (a *App) generalPane(c *ui.Context) {
	pane(c, func() {
		ui.Row(c).Gap(theme.Space16).AlignItems(ui.Center).Children(func() {
			heading(c, locales.CommonLanguage(), "")
			a.languageSelect(c)
		})
		widgets.Hairline(c)
		ui.Row(c).Gap(theme.Space16).AlignItems(ui.Center).Children(func() {
			heading(c, locales.SettingsAppearance(), "")
			a.appearanceSelect(c)
		})
		widgets.Hairline(c)
		ui.Row(c).Gap(theme.Space16).AlignItems(ui.Center).Children(func() {
			heading(c, locales.MainViewToggleLabel(), "")
			a.viewToggle(c)
		})
		widgets.Hairline(c)
		ui.Row(c).Gap(theme.Space16).AlignItems(ui.Center).Children(func() {
			label := locales.SettingsShowGridBookStatus()
			heading(c, label, "")
			on := !a.settings.HideGridBookStatus
			ui.Switch(c, &on).Label(label)
			if on == a.settings.HideGridBookStatus {
				a.settings.HideGridBookStatus = !on
				a.saveSettings()
			}
		})
		widgets.Hairline(c)
		ui.Row(c).Gap(theme.Space16).AlignItems(ui.Center).Children(func() {
			heading(c, locales.SettingsShowDetailsTitle(), locales.SettingsShowDetailsBody(shortcutLabel("⌘⌥I", "Ctrl+Alt+I")))
			on := !a.settings.HideDetail
			ui.Switch(c, &on).Label(locales.SettingsShowDetailsTitle())
			if on == a.settings.HideDetail {
				a.settings.HideDetail = !on
				a.detailPanelOverride = nil
				a.saveSettings()
			}
		})
		if a.au.updater == nil {
			widgets.Hairline(c)
			ui.Text(c, locales.AppUpdatesVersion(versionLabel(a.au.version))).FontSize(13).FontWeight(600)
		} else {
			a.updatesGroup(c)
		}
	})
}

// appearanceSelect picks the app's appearance: the system's, light or dark.
func (a *App) appearanceSelect(c *ui.Context) {
	values := []string{"", "light", "dark"}
	names := []string{locales.SettingsAppearanceSystem(), locales.SettingsAppearanceLight(), locales.SettingsAppearanceDark()}
	cur := names[0]
	for i, v := range values {
		if v == a.settings.Appearance {
			cur = names[i]
		}
	}
	if ui.Select(c, &cur, names).Width(200).Label(locales.SettingsAppearance()).Changed() {
		for i, n := range names {
			if n == cur && values[i] != a.settings.Appearance {
				a.settings.Appearance = values[i]
				a.saveSettings()
				ApplyAppearance(values[i])
			}
		}
	}
}

// ApplyAppearance gives the app the appearance a setting names: "light",
// "dark", or "" for the system's.
func ApplyAppearance(v string) {
	switch v {
	case "light":
		mygo.Theme.SetSource(mygo.ThemeLight)
	case "dark":
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

// Appearance is the appearance the user chose, as ApplyAppearance takes it.
func (a *App) Appearance() string { return a.settings.Appearance }

// ---- Library

func (a *App) libraryPane(c *ui.Context) {
	pane(c, func() {
		heading(c, locales.CommonLibrary(), locales.SettingsLibraryBody())
		ui.Row(c).Padding(theme.Space6, theme.Space6, theme.Space6, theme.Space12).Gap(theme.Space10).Radius(theme.RadiusMD).Background(pal().Subtle).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icons.Library).FontSize(16).TextColor(pal().Icon)
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				if a.lib == nil {
					ui.Text(c, locales.SettingsNoLibraryOpen()).FontSize(13).FontWeight(500)
					return
				}
				ui.Text(c, a.lib.Root).Font(theme.FontMono).FontSize(12).SingleLine().Selectable()
				ui.Text(c, locales.CommonBookCount(a.counts.All)).FontSize(12).TextColor(pal().TextTertiary)
			})
			if a.lib != nil {
				if widgets.ButtonSized(c, widgets.Ghost, icons.Folder, revealLabel(), theme.ControlS).Clicked() {
					revealPath(a.lib.Root)
				}
			}
		})
		ui.Row(c).Gap(theme.Space8).Children(func() {
			if widgets.Button(c, widgets.Secondary, icons.Folder, locales.SettingsOpenAnotherLibrary()).Clicked() {
				a.chooseLibrary()
			}
			if a.lib != nil && widgets.Button(c, widgets.Secondary, icons.Trash, locales.BinTitle()).Clicked() {
				a.openRecycleBin()
			}
		})
		widgets.Hairline(c)
		ui.Row(c).Gap(theme.Space16).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.SettingsKeepNamesTitle()).FontSize(13).FontWeight(600)
				help := ui.ButtonBase(c).Size(18, 18).Radius(theme.RadiusSM).Center().Label(locales.SettingsKeepNamesBody()).Tooltip(locales.SettingsKeepNamesBody())
				col := pal().TextTertiary
				if help.Hovered() {
					col = pal().TextSecondary
				}
				help.Children(func() { ui.Icon(c, icons.CircleHelp).FontSize(14).TextColor(col) })
			})
			on := a.settings.KeepNames
			ui.Switch(c, &on).Label(locales.SettingsKeepNamesTitle())
			if on != a.settings.KeepNames {
				a.settings.KeepNames = on
				a.saveSettings()
				if a.lib != nil {
					a.lib.SetKeepNames(on)
				}
			}
		})
		a.recoveryDirectorySettings(c)
		a.readingBackupSettings(c)
	})
}

// ---- OPDS

// catalogEdit is the Add or Edit catalog sheet.
type catalogEdit struct {
	open     bool
	id       string // the catalog edited; "" adds one
	url      string
	name     string
	user     string
	password string
	probe    *catalogProbe
	named    bool // the user typed the name
}

// shareEdit is Settings › OPDS's sharing fields, as edited.
type shareEdit struct {
	loaded         bool
	port, user, pw string
}

func (a *App) opdsPane(c *ui.Context) {
	pane(c, func() {
		ui.Column(c).Gap(theme.Space10).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).Gap(theme.Space16).AlignItems(ui.Start).Children(func() {
				heading(c, locales.SettingsCatalogsTitle(), locales.SettingsCatalogsBody())
				if widgets.ButtonSized(c, widgets.Secondary, icons.Plus, locales.SettingsAddCatalogButton(), theme.ControlS).Clicked() {
					a.openCatalogSheet("")
				}
			})
			for _, cat := range a.settings.OPDS.Catalogs {
				a.catalogRow(c.Key(cat.ID), cat)
			}
			if len(a.settings.OPDS.Catalogs) == 0 {
				ui.Text(c, locales.SettingsNoCatalogs()).FontSize(13).TextColor(pal().TextTertiary)
			}
			in := !a.settings.OPDS.NotInGetBooks
			ui.Checkbox(c, &in, locales.SettingsSearchCatalogsCheckbox())
			if in == a.settings.OPDS.NotInGetBooks {
				a.settings.OPDS.NotInGetBooks = !in
				a.saveSettings()
				a.setPlugins(a.plugins)
			}
		})
		widgets.Hairline(c)
		a.sharePane(c)
	})
}

// catalogRow is the CatalogRow component.
func (a *App) catalogRow(c *ui.Context, cat *settings.Catalog) {
	st := a.catalogStatus[cat.ID]
	label, tone := st.text()
	col := pal().TextTertiary
	switch tone {
	case "success":
		col = pal().Success.FG
	case "warning":
		col = pal().Warning.FG
	case "danger":
		col = pal().Danger.FG
	}
	row := ui.ButtonBase(c).Padding(theme.Space6, theme.Space6, theme.Space6, theme.Space12).Gap(theme.Space10).Radius(theme.RadiusMD).
		Background(pal().Surface).Border(1, pal().BorderSubtle).AlignItems(ui.Center).Label(cat.Name)
	if st != nil && st.err != nil {
		row.Tooltip(errText(st.err))
	}
	row.OnClick(func() { a.openCatalogSheet(cat.ID) }).Children(func() {
		ui.Box(c).Size(28, 28).Radius(theme.RadiusSM).Background(pal().AccentSubtle).Center().Children(func() {
			ui.Icon(c, icons.Rss).FontSize(16).TextColor(pal().TextAccent)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, cat.Name).FontSize(13).FontWeight(500).SingleLine()
			ui.Text(c, cat.URL).Font(theme.FontMono).FontSize(12).TextColor(pal().TextTertiary).SingleLine()
		})
		ui.Row(c).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(theme.RadiusFull).Background(col)
			ui.Text(c, label).FontSize(12).TextColor(col)
		})
		more := ui.ButtonBase(c).Size(theme.ControlM, theme.ControlM).Radius(theme.RadiusSM).Center().Label(locales.SettingsMoreLabel(cat.Name))
		if more.Hovered() {
			more.Background(pal().Hover)
		}
		more.PopoverMenuButton(func(m *ui.Menu) {
			if m.Item(locales.CommonOpen()).Icon(icons.Menu(icons.BookOpen)).Chosen() {
				a.settingsOpen = false
				a.openCatalog(cat.ID)
			}
			if m.Item(locales.SettingsEditItem()).Icon(icons.Menu(icons.Pencil)).Chosen() {
				a.openCatalogSheet(cat.ID)
			}
			if m.Item(locales.SettingsCheckAgain()).Icon(icons.Menu(icons.Refresh)).Chosen() {
				if p := a.catalogByID(cat.ID); p != nil {
					a.checkCatalog(p)
				}
			}
			m.Separator()
			if m.Item(locales.CommonRemove()).Icon(icons.Menu(icons.Trash)).Danger().Chosen() {
				a.removeCatalog(cat.ID)
			}
		})
		more.Children(func() { ui.Icon(c, icons.More).FontSize(16).TextColor(pal().Icon) })
	})
}

// openCatalogSheet opens the sheet adding a catalog (id "") or editing
// one.
func (a *App) openCatalogSheet(id string) {
	a.catEdit = catalogEdit{open: true, id: id}
	if cat := a.settings.OPDS.Catalog(id); cat != nil {
		a.catEdit.url, a.catEdit.name, a.catEdit.user, a.catEdit.named = cat.URL, cat.Name, cat.Username, true
		if cat.Username != "" && a.secrets != nil {
			secrets := a.secrets
			a.run(func() {
				pw, _ := secrets.Get(catalogSecret(id))
				a.post(func() {
					if a.catEdit.id == id && a.catEdit.password == "" {
						a.catEdit.password = pw
					}
				})
			})
		}
	}
	if !a.settingsOpen {
		a.openSettings(sectionOPDS)
	}
}

// checkCatalogSheet reads the address the sheet holds.
func (a *App) checkCatalogSheet() {
	e := &a.catEdit
	u := strings.TrimSpace(e.url)
	if u == "" {
		return
	}
	if !strings.Contains(u, "://") {
		u = "https://" + u
		e.url = u
	}
	e.probe = a.probeCatalog(u, strings.TrimSpace(e.user), e.password)
}

func (a *App) catalogSheet(c *ui.Context) {
	e := &a.catEdit
	if !e.open {
		return
	}
	if pr := e.probe; pr != nil && !pr.checking && pr.err == nil && !e.named && pr.title != "" {
		e.name = pr.title
	}
	title := locales.SettingsAddCatalogTitle()
	if e.id != "" {
		title = locales.SettingsEditCatalogTitle()
	}
	widgets.DialogFrame(c, &e.open, 480, func() {
		ui.Column(c).Grow(1).Gap(theme.Space4).Children(func() {
			ui.Text(c, title).FontSize(16).FontWeight(600)
			ui.Text(c, locales.SettingsCatalogSheetBody()).FontSize(13).TextColor(pal().TextSecondary)
		})
	}, func() {
		ui.Column(c).Padding(theme.Space16, theme.Space24, theme.Space20, theme.Space24).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
			labeled(c, locales.SettingsAddressLabel(), func() {
				in := ui.TextInput(c, &e.url).Label(locales.SettingsAddressLabel()).Placeholder("https://example.com/opds").AutoFocus()
				if in.Submitted() {
					a.checkCatalogSheet()
				}
				if in.Changed() {
					e.probe = nil
				}
			})
			a.probeResult(c)
			labeled(c, locales.CommonName(), func() {
				before := e.name
				ui.TextInput(c, &e.name).Label(locales.CommonName()).Placeholder(locales.SettingsNamePlaceholder())
				if e.name != before {
					e.named = true
				}
				ui.Text(c, locales.SettingsNameHint()).FontSize(12).TextColor(pal().TextTertiary)
			})
			ui.Row(c).Gap(theme.Space12).Children(func() {
				widgets.Field(c, locales.CommonUsername(), locales.SettingsUsernameHint(), func() {
					ui.TextInput(c, &e.user).Label(locales.CommonUsername())
				})
				widgets.Field(c, locales.CommonPassword(), "", func() {
					ui.TextInput(c, &e.password).Label(locales.CommonPassword()).Password()
				})
			})
			if pr := e.probe; pr != nil && pr.local {
				ui.Row(c).Padding(theme.Space10, theme.Space12).Gap(theme.Space10).Radius(theme.RadiusMD).Background(pal().Subtle).AlignItems(ui.Start).Children(func() {
					ui.Icon(c, icons.Network).FontSize(14).TextColor(pal().Icon)
					ui.Column(c).Grow(1).Gap(theme.Space2).Children(func() {
						ui.Text(c, locales.SettingsLocalNetworkTitle()).FontSize(13).FontWeight(500)
						ui.Text(c, locales.SettingsLocalNetworkBody()).FontSize(12).TextColor(pal().TextSecondary)
					})
				})
			}
		})
	}, func() {
		checking := e.probe != nil && e.probe.checking
		if widgets.Button(c, widgets.Ghost, icons.Refresh, map[bool]string{true: locales.SettingsCheckAgain(), false: locales.SettingsCheck()}[e.probe != nil]).Disabled(checking || strings.TrimSpace(e.url) == "").Clicked() {
			a.checkCatalogSheet()
		}
		ui.Spacer(c)
		if widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).Clicked() {
			e.open = false
		}
		ok := e.probe != nil && !e.probe.checking && e.probe.url == strings.TrimSpace(e.url) && (e.probe.err == nil || errKind(e.probe.err) == plugin.KindAuth && e.user != "")
		label := locales.SettingsAddCatalogSubmit()
		if e.id != "" {
			label = locales.CommonSave()
			ok = ok || e.probe == nil && strings.TrimSpace(e.url) != ""
		}
		if widgets.Button(c, widgets.Primary, nil, label).Disabled(!ok || strings.TrimSpace(e.name) == "").Clicked() {
			local := e.probe != nil && e.probe.local
			if e.probe == nil {
				if old := a.settings.OPDS.Catalog(e.id); old != nil {
					local = old.LocalNetwork
				}
			}
			a.saveCatalog(settings.Catalog{ID: e.id, Name: strings.TrimSpace(e.name), URL: strings.TrimSpace(e.url),
				Username: strings.TrimSpace(e.user), LocalNetwork: local}, e.password)
			e.open = false
		}
	})
}

// probeResult says what checking the address found.
func (a *App) probeResult(c *ui.Context) {
	pr := a.catEdit.probe
	if pr == nil {
		return
	}
	bg, fg, ic := pal().Success.BG, pal().Success.FG, icons.CheckCircle
	title, body := "", ""
	switch {
	case pr.checking:
		ui.Row(c).Padding(theme.Space10, theme.Space12).Gap(theme.Space10).Radius(theme.RadiusMD).Background(pal().Subtle).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c).Size(14, 14).Label(locales.SettingsCheckingLabel())
			ui.Text(c, locales.SettingsCheckingCatalog()).FontSize(13).TextColor(pal().TextSecondary)
		})
		return
	case pr.err == nil:
		title = locales.SettingsFoundTitle(pr.title)
		if pr.searchable {
			body = locales.SettingsEntriesSearch(pr.entries)
		} else {
			body = locales.SettingsEntriesNoSearch(pr.entries)
		}
	case errKind(pr.err) == plugin.KindAuth:
		bg, fg, ic = pal().Warning.BG, pal().Warning.FG, icons.Key
		title, body = locales.SettingsSignInTitle(), locales.SettingsSignInBody()
	default:
		bg, fg, ic = pal().Danger.BG, pal().Danger.FG, icons.Alert
		title, body = locales.SettingsCatalogConnectionFailedTitle(), catalogErrorText(pr.err)
		if errors.Is(pr.err, opds.ErrNotOPDS) || errKind(pr.err) == plugin.KindInvalid {
			title = locales.SettingsNotCatalogTitle()
		}
	}
	ui.Row(c).Padding(theme.Space10, theme.Space12).Gap(theme.Space10).Radius(theme.RadiusMD).Background(bg).AlignItems(ui.Start).Children(func() {
		ui.Icon(c, ic).FontSize(14).TextColor(fg)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(fg)
			ui.Text(c, body).FontSize(12).TextColor(pal().TextSecondary).MaxLines(3)
		})
	})
}

// sharePane is Share this library over OPDS.
func (a *App) sharePane(c *ui.Context) {
	sh := &a.settings.OPDS.Share
	ed := &a.shareEdit
	if !ed.loaded {
		ed.loaded = true
		ed.port, ed.user = strconv.Itoa(sh.SharePort()), sh.Username
		if sh.Password && a.secrets != nil {
			secrets := a.secrets
			a.run(func() {
				pw, _ := secrets.Get(shareSecret)
				a.post(func() { ed.pw = pw })
			})
		}
	}
	ui.Column(c).Gap(theme.Space10).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Gap(theme.Space16).AlignItems(ui.Start).Children(func() {
			heading(c, locales.SettingsShareTitle(), locales.SettingsShareBody())
			on := sh.On
			ui.Switch(c, &on).Label(locales.SettingsShareTitle())
			if on != sh.On {
				sh.On = on
				a.saveSettings()
				a.applyShare()
			}
		})
		if !sh.On {
			return
		}
		st := a.share
		ui.Row(c).Padding(theme.Space6, theme.Space6, theme.Space6, theme.Space12).Gap(theme.Space10).Radius(theme.RadiusMD).Background(pal().Subtle).AlignItems(ui.Center).Children(func() {
			switch {
			case st != nil && st.err != nil:
				ui.Icon(c, icons.Alert).FontSize(16).TextColor(pal().Danger.FG)
				ui.Text(c, presentError(st.err)).FontSize(12).TextColor(pal().Danger.FG).Grow(1)
			case st == nil || st.server == nil:
				ui.Spinner(c).Size(14, 14).Label(locales.SettingsStartingLabel())
				ui.Text(c, locales.SettingsStarting()).FontSize(12).TextColor(pal().TextSecondary).Grow(1)
			default:
				addr := a.shareAddress()
				ui.Icon(c, icons.Wifi).FontSize(16).TextColor(pal().Success.FG)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					ui.Text(c, addr).Font(theme.FontMono).FontSize(12).Selectable()
					status := locales.SettingsSharing()
					if a.lib == nil {
						status = locales.SettingsSharingNoLibrary()
					} else if n := st.opds.Readers(); n > 0 {
						status = locales.SettingsSharingReaders(n)
					}
					ui.Text(c, status).FontSize(12).TextColor(pal().Success.FG)
				})
				if widgets.IconButton(c, icons.Copy, locales.SettingsCopyAddress(), false).Clicked() {
					mygo.Clipboard.Write(transfer.TextData(addr))
					a.toast("%s", locales.SettingsCopied(addr))
				}
			}
		})
		req := sh.Password
		ui.Checkbox(c, &req, locales.SettingsRequireLogin())
		ui.Row(c).Gap(theme.Space12).AlignItems(ui.End).Children(func() {
			ui.Column(c).Width(120).AlignItems(ui.Stretch).Children(func() {
				labeled(c, locales.SettingsPortLabel(), func() { ui.TextInput(c, &ed.port).Label(locales.SettingsPortLabel()) })
			})
			if req {
				widgets.Field(c, locales.CommonUsername(), "", func() { ui.TextInput(c, &ed.user).Label(locales.CommonUsername()) })
				widgets.Field(c, locales.CommonPassword(), "", func() { ui.TextInput(c, &ed.pw).Label(locales.CommonPassword()).Password() })
			}
		})
		port, perr := strconv.Atoi(strings.TrimSpace(ed.port))
		changed := req != sh.Password || perr == nil && port != sh.SharePort() || req && strings.TrimSpace(ed.user) != sh.Username
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.SettingsShareNote()).
				FontSize(12).TextColor(pal().TextTertiary).Grow(1)
			bad := perr != nil || port < 1 || port > 65535 || req && (strings.TrimSpace(ed.user) == "" || ed.pw == "")
			if widgets.ButtonSized(c, widgets.Primary, nil, locales.SettingsApply(), theme.ControlS).Disabled(bad || !changed && !req).Clicked() {
				sh.Port, sh.Password, sh.Username = port, req, strings.TrimSpace(ed.user)
				a.saveSettings()
				pw, secrets := ed.pw, a.secrets
				a.run(func() {
					if secrets != nil && req {
						secrets.Set(shareSecret, pw)
					}
					a.post(a.restartShare)
				})
			}
		})
	})
}

// ---- Plugins from GitHub

// updateBanner offers a plugin's update.
func (a *App) updateBanner(c *ui.Context, m *plugin.Manifest, u *pluginUpdate) {
	ui.Row(c).Padding(theme.Space12, theme.Space12).Gap(theme.Space12).Radius(theme.RadiusMD).Background(pal().AccentSubtle).AlignItems(ui.Start).Children(func() {
		ui.Icon(c, icons.ArrowUpCircle).FontSize(16).TextColor(pal().TextAccent)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space8).Children(func() {
			ui.Column(c).Gap(theme.Space2).Children(func() {
				ui.Text(c, locales.SettingsUpdateAvailable(u.label)).FontSize(13).FontWeight(500).TextColor(pal().TextAccent)
				body := locales.SettingsPublishedOnGitHub(ago(u.published))
				if n := strings.TrimSpace(u.notes); n != "" {
					body += " " + firstLines(n, 2)
				}
				ui.Text(c, body).FontSize(12).TextColor(pal().TextSecondary).MaxLines(3)
			})
			ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				if u.busy {
					ui.Spinner(c).Size(14, 14).Label(locales.SettingsUpdatingLabel())
					ui.Text(c, locales.SettingsUpdating()).FontSize(12).TextColor(pal().TextSecondary)
					return
				}
				if widgets.ButtonSized(c, widgets.Primary, nil, locales.CommonUpdate(), theme.ControlS).Clicked() {
					a.updatePlugin(m.ID, false)
				}
				if st := a.settings.Plugins[m.ID]; st != nil && st.Source != nil {
					if repo, err := plugin.ParseRepo(st.Source.Repo); err == nil {
						link := repo.URL() + "/releases"
						if st.Source.Branch != "" {
							link = repo.URL() + "/commits/" + url.PathEscape(st.Source.Branch)
						}
						if widgets.ButtonSized(c, widgets.Ghost, icons.External, locales.SettingsReleaseNotes(), theme.ControlS).Clicked() {
							openURL(link)
						}
					}
				}
			})
		})
	})
}

func firstLines(s string, n int) string {
	var out []string
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(strings.TrimLeft(line, "#*- "))
		if line != "" {
			out = append(out, line)
		}
		if len(out) == n {
			break
		}
	}
	return strings.Join(out, " ")
}

// pluginSource is SOURCE: the repository a plugin came from, what of it
// it follows, and updating it.
func (a *App) pluginSource(c *ui.Context, m *plugin.Manifest, src *settings.PluginSource) {
	ui.Column(c).Gap(theme.Space8).AlignItems(ui.Stretch).Children(func() {
		widgets.Overline(c, locales.SettingsSourceOverline())
		ui.Row(c).Padding(theme.Space8, theme.Space6, theme.Space8, theme.Space12).Gap(theme.Space10).Radius(theme.RadiusMD).Background(pal().Subtle).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icons.GitBranch).FontSize(16).TextColor(pal().Icon)
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Text(c, "github.com/"+src.Repo).Font(theme.FontMono).FontSize(12).SingleLine().Selectable()
				checked := !a.settings.UpdatesChecked.IsZero()
				var what string
				switch {
				case src.Branch != "" && checked:
					what = locales.SettingsTrackingBranchChecked(src.Branch, plugin.ShortSHA(src.Ref), ago(a.settings.UpdatesChecked))
				case src.Branch != "":
					what = locales.SettingsTrackingBranch(src.Branch, plugin.ShortSHA(src.Ref))
				case checked:
					what = locales.SettingsTrackingReleasesChecked(src.Ref, ago(a.settings.UpdatesChecked))
				default:
					what = locales.SettingsTrackingReleases(src.Ref)
				}
				ui.Text(c, what).FontSize(12).TextColor(pal().TextTertiary).SingleLine()
			})
			if a.updatesChecking {
				ui.Spinner(c).Size(14, 14).Label(locales.SettingsCheckingUpdatesLabel())
			} else if widgets.ButtonSized(c, widgets.Ghost, nil, locales.SettingsCheckNow(), theme.ControlS).Clicked() {
				a.checkUpdates(true)
			}
		})
		auto := src.Auto
		ui.Checkbox(c, &auto, locales.SettingsAutoUpdate())
		if auto != src.Auto {
			src.Auto = auto
			a.saveSettings()
		}
	})
}
