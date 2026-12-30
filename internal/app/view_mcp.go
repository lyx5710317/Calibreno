//go:build !lite

package app

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/mcp"
)

const nameMCP = "MCP"

// setMCPOn turns the MCP server on or off.
func (a *App) setMCPOn(on bool) {
	a.settings.MCP.On = on
	a.saveSettings()
	a.applyMCP()
}

// mcpStatusLine is how the MCP server is, in a line, its color, and its
// address while it runs. Settings says "Running" first; the popover's
// switch says so already.
func (a *App) mcpStatusLine(running bool) (string, ui.Color, string) {
	if !a.settings.MCP.On {
		return locales.SharingOff(), pal().TextTertiary, ""
	}
	st := a.mcpStatus()
	switch {
	case st.PortInUse:
		return locales.McpPortInUse(strconv.Itoa(st.Port)), pal().Danger.FG, ""
	case st.Err != nil:
		return locales.McpCantStart(presentError(st.Err)), pal().Danger.FG, ""
	case !st.Running:
		return locales.SettingsStarting(), pal().TextSecondary, ""
	}
	line := locales.McpNoAgentYet()
	if !st.Used.IsZero() {
		line = locales.McpAgentUsed(agentName(st.Client), relativeAgo(st.Used))
	}
	if running {
		line = locales.McpRunning(line)
	}
	return line, pal().Success.FG, a.mcpEndpoint()
}

// agentName is how people know the agent that gave name in its MCP
// handshake.
func agentName(name string) string {
	id := strings.ToLower(name)
	if strings.HasPrefix(id, "qwen-cli-mcp-client-") {
		return "Qwen Code"
	}
	switch id {
	case "":
		return locales.McpAnAgent()
	case "claude-code":
		return "Claude Code"
	case "claude-ai", "claude-desktop":
		return "Claude Desktop"
	case "cursor", "cursor-vscode":
		return "Cursor"
	}
	return name
}

// relativeAgo says how long ago t was, to the minute.
func relativeAgo(t time.Time) string {
	d := time.Since(t)
	unit, n := i18n.RelativeMinute, d.Minutes()
	switch {
	case d < time.Minute:
		unit, n = i18n.RelativeSecond, 0
	case d < time.Hour:
	case d < 24*time.Hour:
		unit, n = i18n.RelativeHour, d.Hours()
	default:
		unit, n = i18n.RelativeDay, d.Hours()/24
	}
	return i18n.FormatRelativeTime(i18n.Locale(), -float64(int(n)), unit, i18n.RelativeTimeOptions{Auto: true})
}

// tickWhileMCPShown rebuilds the view now and then while the MCP status
// shows, so "2 minutes ago" stays true.
func (a *App) tickWhileMCPShown() {
	if a.mcpTicking || !a.settings.MCP.On {
		return
	}
	a.mcpTicking = true
	time.AfterFunc(20*time.Second, func() { a.post(func() { a.mcpTicking = false }) })
}

// ---- Settings › MCP

// mcpEdit is Settings › MCP's port field while it is edited.
type mcpEdit struct {
	loaded bool
	port   string
}

func (a *App) mcpPane(c *ui.Context) {
	cfg := &a.settings.MCP
	ed := &a.mcpEdit
	if !ed.loaded {
		ed.loaded, ed.port = true, strconv.Itoa(cfg.ServerPort())
	}
	pane(c, func() {
		ui.Column(c).Gap(theme.Space10).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).Gap(theme.Space16).AlignItems(ui.Start).Children(func() {
				heading(c, nameMCP, locales.McpBody())
				on := cfg.On
				ui.Switch(c, &on).Label(nameMCP)
				if on != cfg.On {
					a.setMCPOn(on)
				}
			})
			if !cfg.On {
				return
			}
			a.tickWhileMCPShown()
			status, color, address := a.mcpStatusLine(true)
			ui.Row(c).Padding(theme.Space6, theme.Space6, theme.Space6, theme.Space12).MinHeight(44).Gap(theme.Space10).Radius(theme.RadiusMD).Background(pal().Subtle).AlignItems(ui.Center).Children(func() {
				ic := icons.Bot
				if color == pal().Danger.FG {
					ic = icons.Alert
				}
				ui.Icon(c, ic).FontSize(16).TextColor(color)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					ui.Text(c, a.mcpEndpoint()).Font(theme.FontMono).FontSize(12).Selectable()
					ui.Text(c, status).FontSize(12).TextColor(color)
				})
				if address != "" && widgets.IconButton(c, icons.Copy, locales.SettingsCopyAddress(), false).Clicked() {
					mygo.Clipboard.Write(transfer.TextData(address))
					a.toast("%s", locales.SettingsCopied(address))
				}
			})
			allow := cfg.AllowsChanges()
			ui.Checkbox(c, &allow, locales.McpAllowChanges())
			if allow != cfg.AllowsChanges() {
				cfg.ReadOnly = !allow
				a.saveSettings()
				a.applyMCP()
			}
			port, perr := strconv.Atoi(strings.TrimSpace(ed.port))
			ui.Row(c).Gap(theme.Space12).AlignItems(ui.End).Children(func() {
				ui.Column(c).Width(120).AlignItems(ui.Stretch).Children(func() {
					labeled(c, locales.SettingsPortLabel(), func() { ui.TextInput(c, &ed.port).Label(locales.SettingsPortLabel()) })
				})
				if perr == nil && port != cfg.ServerPort() {
					bad := port < 1 || port > 65535
					if widgets.Button(c, widgets.Primary, nil, locales.SettingsApply()).Disabled(bad).Clicked() {
						cfg.Port = port
						a.saveSettings()
						a.applyMCP()
					}
				}
				widgets.Field(c, locales.McpToken(), "", func() {
					masked := strings.Repeat("•", 16)
					ui.TextInput(c, &masked).Label(locales.McpToken()).ReadOnly(true)
				})
				if widgets.Button(c, widgets.Secondary, icons.Refresh, locales.McpNewToken()).Clicked() {
					a.regenerateMCPToken()
					a.toast("%s", locales.McpNewTokenMade())
				}
			})
		})
		if !cfg.On {
			return
		}
		widgets.Hairline(c)
		a.mcpConnect(c)
		widgets.Hairline(c)
		a.mcpTools(c)
		ui.Text(c, locales.McpNote()).FontSize(12).TextColor(pal().TextTertiary)
	})
}

// mcpConnect is Connect an agent: how each agent is set up, to copy.
func (a *App) mcpConnect(c *ui.Context) {
	snippets := a.mcpSnippets()
	names := make([]string, len(snippets))
	for i, s := range snippets {
		names[i] = s.Client
	}
	if a.mcpTab < 0 || a.mcpTab >= len(snippets) {
		a.mcpTab = 0
	}
	ui.Column(c).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
		ui.Text(c, locales.McpConnect()).FontSize(13).FontWeight(600)
		selected := names[a.mcpTab]
		if ui.Select(c, &selected, names).Width(220).Label(locales.McpAgentsHeading()).Changed() {
			if i := slices.Index(names, selected); i >= 0 {
				a.mcpTab = i
			}
		}
		s := snippets[a.mcpTab]
		shown := s.Text
		if t := a.mcpToken(); t != "" {
			shown = strings.ReplaceAll(shown, t, strings.Repeat("•", 16))
		}
		ui.Row(c).Padding(theme.Space10, theme.Space6, theme.Space10, theme.Space12).Gap(theme.Space10).Radius(theme.RadiusMD).Background(pal().Subtle).AlignItems(ui.Start).Children(func() {
			ui.Text(c, shown).Font(theme.FontMono).FontSize(12).FixedLineHeight(18).Grow(1).MinWidth(0)
			if widgets.IconButton(c, icons.Copy, locales.McpCopySetup(s.Client), false).Clicked() {
				if err := mygo.Clipboard.Write(transfer.TextData(s.Text)); err != nil {
					a.toasts = append(a.toasts, toastMsg{text: locales.McpCopySetupFailed(s.Client), error: true})
				} else {
					a.toast("%s", locales.McpCopiedSetup(s.Client))
				}
			}
		})
		ui.Text(c, s.Hint()).FontSize(12).TextColor(pal().TextTertiary)
	})
}

// mcpToolInfo says what each tool does, for Settings › MCP.
var mcpToolInfo = map[string]func() string{
	"get_library_context": locales.McpToolLibraryContext,
	"search_books":        locales.McpToolSearchBooks, "get_book": locales.McpToolGetBook, "list_facets": locales.McpToolListFacets,
	"list_book_types":      locales.McpToolListBookTypes,
	"preview_book_updates": locales.McpToolPreviewBookUpdates, "scan_duplicate_formats": locales.McpToolScanDuplicateFormats,
	"list_import_batches": locales.McpToolListImportBatches, "get_import_batch": locales.McpToolGetImportBatch,
	"update_books": locales.McpToolUpdateBooks, "set_cover": locales.McpToolSetCover, "add_books": locales.McpToolAddBooks,
	"add_format": locales.McpToolAddFormat, "remove_format": locales.McpToolRemoveFormat, "remove_books": locales.McpToolRemoveBooks,
	"find_books": locales.McpToolFindBooks, "download_book": locales.McpToolDownloadBook, "find_metadata": locales.McpToolFindMetadata,
	"list_plugins": locales.McpToolListPlugins, "create_plugin": locales.McpToolCreatePlugin, "add_plugin": locales.McpToolAddPlugin,
	"reload_plugins": locales.McpToolReloadPlugins, "test_plugin": locales.McpToolTestPlugin, "enable_plugin": locales.McpToolEnablePlugin,
	"remove_plugin": locales.McpToolRemovePlugin, "list_actions": locales.McpToolListActions, "run_action": locales.McpToolRunAction,
	"convert_book": locales.McpToolConvertBook, "get_conversion_job": locales.McpToolGetConversionJob, "cancel_conversion_job": locales.McpToolCancelConversionJob,
	"list_transfer_targets": locales.McpToolListTransferTargets, "send_books": locales.McpToolSendBooks, "get_transfer_status": locales.McpToolGetTransferStatus,
}

// mcpTools lists the tools agents get, by group; those they don't have
// now are dimmed.
func (a *App) mcpTools(c *ui.Context) {
	groups := []struct {
		group           mcp.Group
		title           func() string
		requiresChanges bool
	}{
		{mcp.ReadGroup, locales.McpGroupRead, false},
		{mcp.ImportGroup, locales.McpGroupImport, false},
		{mcp.ChangeGroup, locales.McpGroupChange, true},
		{mcp.SourceGroup, locales.McpGroupSources, true},
		{mcp.PluginGroup, locales.McpGroupPlugins, true},
		{mcp.ConversionGroup, locales.McpGroupConversion, true},
		{mcp.TransferGroup, locales.McpGroupTransfer, true},
	}
	changes := a.settings.MCP.AllowsChanges()
	total, have := 0, 0
	for _, g := range groups {
		n := len(mcp.Tools(g.group))
		total += n
		if !g.requiresChanges || changes {
			have += n
		}
	}
	ui.Column(c).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Gap(theme.Space16).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.McpTools()).FontSize(13).FontWeight(600).Grow(1)
			ui.Text(c, locales.McpToolsCount(strconv.Itoa(have), strconv.Itoa(total))).FontSize(12).TextColor(pal().TextTertiary)
		})
		for _, g := range groups {
			on := !g.requiresChanges || changes
			ui.Column(c.Key(g.group)).Gap(theme.Space4).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					widgets.Overline(c, strings.ToUpper(g.title())).Grow(1)
					if !on {
						ui.Text(c, locales.McpToolsOff()).FontSize(12).TextColor(pal().TextTertiary)
					}
				})
				ui.Column(c).Radius(theme.RadiusMD).Border(1, pal().Border).Clip().AlignItems(ui.Stretch).Children(func() {
					for i, name := range mcp.Tools(g.group) {
						row := ui.Row(c.Key(name)).Padding(theme.Space8, theme.Space12).Gap(theme.Space12).AlignItems(ui.Center)
						if i > 0 {
							row.BorderWidth(1, 0, 0, 0).BorderColor(pal().Border)
						}
						if !on {
							row.Opacity(0.5)
						}
						row.Children(func() {
							ui.Icon(c, toolIcon(name)).FontSize(16).TextColor(pal().Icon)
							ui.Text(c, name).Font(theme.FontMono).FontSize(12).Width(160).SingleLine()
							if info := mcpToolInfo[name]; info != nil {
								ui.Text(c, info()).FontSize(13).TextColor(pal().TextSecondary).Grow(1).MinWidth(0)
							}
						})
					}
				})
			})
		}
	})
}
