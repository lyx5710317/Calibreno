package app

import (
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
)

// pickerLimit caps the rows a picker lists; typing narrows the rest.
const pickerLimit = 200

type filterPicker struct {
	kind        catalog.FilterKind
	name        string // as on the chip
	placeholder string // the picker's search placeholder
	label       string // the picker's search field, for assistive tech
	icon        *ui.SVG
	items       []catalog.Count
	display     map[string]string
}

func (p filterPicker) multiple() bool {
	return p.kind == catalog.ByTag || p.kind == catalog.ByBookType
}

func (a *App) filterPickers() []filterPicker {
	locale := i18n.Locale()
	if a.pickers != nil && a.pickerLocale == locale {
		return a.pickers
	}
	a.pickerLocale = locale
	a.pickers = []filterPicker{
		{catalog.ByAuthor, locales.CommonAuthor(), locales.FiltersSearchAuthors(), locales.FiltersSearchAuthorsLabel(), icons.User, a.counts.Authors, nil},
		{catalog.BySeries, locales.CommonSeries(), locales.FiltersSearchSeries(), locales.FiltersSearchSeriesLabel(), icons.Layers, a.counts.Series, nil},
		{catalog.ByTag, locales.CommonTag(), locales.FiltersSearchTags(), locales.FiltersSearchTagsLabel(), icons.Tag, a.counts.TagBranches, nil},
		{catalog.ByPublisher, locales.CommonPublisher(), locales.FiltersSearchPublishers(), locales.FiltersSearchPublishersLabel(), icons.Building, a.counts.Publishers, nil},
		{catalog.ByLanguage, locales.CommonLanguage(), locales.FiltersSearchLanguages(), locales.FiltersSearchLanguagesLabel(), icons.Globe, a.counts.Languages, nil},
		a.bookTypePicker(),
		a.bookStatusFilterPicker(),
	}
	return a.pickers
}

func (a *App) bookStatusFilterPicker() filterPicker {
	items := make([]catalog.Count, 1, len(bookStatusChoices)+1)
	items[0].N = a.counts.All
	for _, choice := range bookStatusChoices {
		items = append(items, catalog.Count{Value: string(choice.value), N: a.counts.BookStatuses[choice.value]})
	}
	return filterPicker{kind: catalog.ByBookStatus, name: locales.CommonBookStatus(), icon: icons.Bookmark, items: items}
}

func bookStatusFilterLabel(value string) string {
	status := calibre.BookStatus(value)
	switch status {
	case "":
		return locales.FiltersAnyBookStatus()
	case calibre.BookStatusRead:
		return locales.FiltersBookStatusRead()
	}
	for _, choice := range bookStatusChoices {
		if choice.value == status {
			return choice.label()
		}
	}
	return value
}

// filterBar is the row of filter chips over the books: each opens a
// searchable picker of its values, so long lists stay out of the sidebar.
func (a *App) filterBar(c *ui.Context) {
	q := a.query
	pickers := a.filterPickers()
	ui.Row(c).Padding(0, theme.Space32, theme.Space12, theme.Space32).Gap(theme.Space8).AlignItems(ui.Center).Wrap().Children(func() {
		for _, p := range pickers {
			if len(p.items) == 0 {
				continue
			}
			a.filterChip(c.Key(int(p.kind)), p)
		}
		for _, facet := range q.Facets {
			name, value := filterKindName(facet.Kind), facet.Value
			for _, picker := range pickers {
				if picker.kind == facet.Kind {
					name, value = picker.name, picker.valueLabel(facet.Value)
					break
				}
			}
			label := locales.FiltersChipValue(name, value)
			widgets.Tag(c.Key(facet), label, true, func() { a.toggleFacet(facet) }).Tooltip(label)
		}
		if q.Search != "" {
			widgets.Tag(c.Key("search"), locales.FiltersSearchTag(q.Search), true, func() {
				a.query.Search = ""
				a.clearLibrarySelection()
			})
		}
		if len(q.Facets) == 0 && q.Search == "" {
			return
		}
		clear := ui.ButtonBase(c).Padding(theme.Space2, theme.Space4).Radius(theme.RadiusXS).Label(locales.FiltersClearAll())
		clear.OnClick(func() {
			a.query.Search = ""
			a.setQuery(a.query.Shelf, catalog.Filter{})
		}).Children(func() {
			t := ui.Text(c, locales.FiltersClearAll()).FontSize(12).FontWeight(500).TextColor(pal().TextAccent)
			if clear.Hovered() {
				t.Underline()
			}
		})
	})
}

func (a *App) filterChip(c *ui.Context, p filterPicker) {
	active := slices.ContainsFunc(a.query.Facets, func(f catalog.Filter) bool { return f.Kind == p.kind })
	open := &a.pickerOpen[p.kind]
	chip := ui.ButtonBase(c).Height(28).Radius(theme.RadiusFull).Padding(0, theme.Space6, 0, theme.Space10).Gap(theme.Space4).AlignItems(ui.Center).Label(p.name)
	bg, fg, border := ui.Transparent, pal().TextSecondary, pal().BorderSubtle
	switch {
	case active:
		bg, fg, border = pal().AccentSubtle, pal().TextAccent, pal().AccentSubtle
	case *open || chip.Hovered():
		bg = pal().Hover
	}
	chip.Background(bg).Border(1, border).TextColor(fg)
	if chip.Clicked() {
		show := !*open
		clear(a.pickerOpen[:])
		*open = show
		a.pickerQuery = ""
	}
	chip.Children(func() {
		ui.Icon(c, p.icon).FontSize(14)
		ui.Text(c, p.name).FontSize(12).FontWeight(500).SingleLine()
		ui.Icon(c, icons.ChevronDown).FontSize(12).TextColor(pal().IconMuted)
	})
	ui.PopoverBase(c, chip, open, func(panel ui.Element) {
		panel.Width(300).Padding(theme.Space6).Gap(theme.Space4).Radius(theme.RadiusLG).Background(pal().SurfaceRaised).Border(1, pal().Border).
			Shadow(0, 2, 6, 0, ui.RGBA(26, 23, 18, 0.08)).Shadow(0, 24, 48, -8, ui.RGBA(26, 23, 18, 0.18)).AlignItems(ui.Stretch).Children(func() {
			if p.kind == catalog.ByTag || len(p.items) > 8 {
				field := ui.SearchField(c, &a.pickerQuery).Placeholder(p.placeholder).Label(p.label).AutoFocus()
				if p.kind == catalog.ByTag {
					field.OnSubmit(func() { a.selectTypedTag(p.items) })
				}
			}
			if p.kind == catalog.ByTag {
				mode := 0
				if a.query.MatchAnyTag {
					mode = 1
				}
				ui.Segmented(c, &mode, locales.FiltersTagMatchAll(), locales.FiltersTagMatchAny()).Label(locales.FiltersTagMatchLabel())
				a.setTagMatchMode(mode == 1)
			}
			ui.Scroll(c).MaxHeight(340).Gap(theme.Space2).AlignItems(ui.Stretch).Children(func() {
				a.filterPickerRows(c, p)
			})
			if p.multiple() {
				ui.Row(c).Justify(ui.End).Children(func() {
					if widgets.Button(c, widgets.Secondary, nil, locales.FiltersPickerDone()).Clicked() {
						*open = false
					}
				})
			}
		})
	})
}

func (a *App) filterPickerRows(c *ui.Context, p filterPicker) {
	needle := strings.ToLower(strings.TrimSpace(a.pickerQuery))
	if p.kind == catalog.ByTag && needle == "" {
		a.tagPickerTree(c)
		return
	}
	selected := ""
	if i := slices.IndexFunc(a.query.Facets, func(f catalog.Filter) bool { return f.Kind == p.kind }); i >= 0 {
		selected = a.query.Facets[i].Value
	}
	n := 0
	for _, item := range p.items {
		label := p.valueLabel(item.Value)
		if needle != "" && !strings.Contains(strings.ToLower(label), needle) && !strings.Contains(strings.ToLower(item.Value), needle) {
			continue
		}
		if n == pickerLimit {
			pickerLimitHint(c)
			break
		}
		n++
		f := catalog.Filter{Kind: p.kind, Value: item.Value}
		row := c.Key(item.Value)
		switch {
		case p.multiple():
			a.pickerRow(row, f, label, item.N, false, false, 0)
		case p.kind == catalog.ByBookStatus:
			a.pickerRadioRow(row, f, &selected, label, item.N)
		default:
			a.pickerChoiceRow(row, f, selected == item.Value, label, item.N)
		}
	}
	if n == 0 {
		ui.Text(c, locales.FiltersNoMatches()).FontSize(12).TextColor(pal().TextTertiary).Padding(theme.Space12, theme.Space8)
	}
}

func (a *App) pickerChoiceRow(c *ui.Context, f catalog.Filter, selected bool, label string, count int) {
	row := ui.ButtonBase(c).Height(30).Radius(theme.RadiusSM).Padding(0, theme.Space8).Gap(theme.Space4).AlignItems(ui.Center).
		Label(locales.FiltersPickerRowLabel(label, count)).Selected(selected)
	if selected {
		row.Background(pal().AccentSubtle)
	} else if row.Hovered() {
		row.Background(pal().Hover)
	}
	row.OnClick(func() {
		a.selectSingleFacet(f)
		a.pickerOpen[f.Kind] = false
	}).Children(func() {
		ui.Text(c, label).FontSize(13).SingleLine().Grow(1).MinWidth(0)
		ui.Text(c, groupDigits(count)).Font(theme.FontMono).FontSize(12).TextColor(pal().TextTertiary)
	})
}

func (a *App) pickerRadioRow(c *ui.Context, f catalog.Filter, selected *string, label string, count int) {
	row := ui.Row(c).Height(30).Radius(theme.RadiusSM).Padding(0, theme.Space8).Gap(theme.Space4).AlignItems(ui.Center)
	if *selected == f.Value {
		row.Background(pal().AccentSubtle)
	}
	row.Children(func() {
		radio := ui.Radio(c, selected, f.Value, label).Grow(1).MinWidth(0).ClipX().Label(locales.FiltersPickerRowLabel(label, count))
		if radio.Changed() || radio.Clicked() {
			a.selectSingleFacet(catalog.Filter{Kind: f.Kind, Value: *selected})
			a.pickerOpen[f.Kind] = false
		}
		ui.Text(c, groupDigits(count)).Font(theme.FontMono).FontSize(12).TextColor(pal().TextTertiary)
	})
}

func (a *App) tagPickerTree(c *ui.Context) {
	n := 0
	var draw func(parent string, depth int) bool
	draw = func(parent string, depth int) bool {
		for _, item := range a.counts.TagChildren(parent) {
			if n == pickerLimit {
				return false
			}
			n++
			label := item.Value
			if path := catalog.TagParent(item.Value); path != "" {
				label = item.Value[len(path)+1:]
			}
			key := strings.ToLower(item.Value)
			hasChildren := len(a.counts.TagChildren(key)) > 0
			tag := catalog.Filter{Kind: catalog.ByTag, Value: item.Value}
			a.pickerRow(c.Key(item.Value), tag, label, item.N, true, hasChildren, depth)
			if hasChildren && a.tagPickerExpanded[key] && !draw(key, depth+1) {
				return false
			}
		}
		return true
	}
	if !draw("", 0) {
		pickerLimitHint(c)
	}
}

func pickerLimitHint(c *ui.Context) {
	ui.Text(c, locales.FiltersTypeToFindMore()).FontSize(12).TextColor(pal().TextTertiary).Padding(theme.Space6, theme.Space8)
}

func (a *App) selectTypedTag(items []catalog.Count) {
	input := strings.TrimSpace(a.pickerQuery)
	if input == "" {
		return
	}
	for _, tag := range items {
		if catalog.TagContains(tag.Value, input) && catalog.TagContains(input, tag.Value) {
			f := catalog.Filter{Kind: catalog.ByTag, Value: tag.Value}
			if a.facetIndex(f) < 0 && !a.inheritedTag(f) {
				a.toggleFacet(f)
			}
			return
		}
	}
}

func (a *App) inheritedTag(f catalog.Filter) bool {
	return f.Kind == catalog.ByTag && slices.ContainsFunc(a.query.Facets, func(selected catalog.Filter) bool {
		return selected.Kind == catalog.ByTag && catalog.TagContains(selected.Value, f.Value)
	})
}

func (a *App) pickerRow(c *ui.Context, f catalog.Filter, label string, count int, tree, branch bool, indent int) {
	selected := a.facetIndex(f) >= 0
	inherited := !selected && a.inheritedTag(f)
	row := ui.Row(c).Height(30).Radius(theme.RadiusSM).Padding(0, theme.Space8, 0, theme.Space8+float32(min(indent, 6))*theme.Space12).Gap(theme.Space4).AlignItems(ui.Center)
	if selected || inherited {
		row.Background(pal().AccentSubtle)
	}
	row.Children(func() {
		if tree {
			if branch {
				a.tagBranchButton(c, f.Value)
			} else {
				ui.Box(c).Width(24)
			}
		}
		checked := selected || inherited
		accessLabel := label
		if f.Kind == catalog.ByTag {
			accessLabel = f.Value
		}
		toggle := ui.Checkbox(c, &checked, label).Grow(1).MinWidth(0).ClipX().
			Label(locales.FiltersPickerRowLabel(accessLabel, count)).Disabled(inherited)
		if inherited {
			toggle.Tooltip(locales.FiltersTagInherited())
		}
		if toggle.Changed() {
			a.toggleFacet(f)
		}
		ui.Text(c, groupDigits(count)).Font(theme.FontMono).FontSize(12).TextColor(pal().TextTertiary)
	})
}

func (a *App) tagBranchButton(c *ui.Context, tag string) {
	key := strings.ToLower(tag)
	expanded := a.tagPickerExpanded[key]
	icon, label := icons.ChevronRight, locales.FiltersTagExpand(tag)
	if expanded {
		icon, label = icons.ChevronDown, locales.FiltersTagCollapse(tag)
	}
	if widgets.IconButton(c.Key("expand"), icon, label, false).Size(24, 24).Clicked() {
		if a.tagPickerExpanded == nil {
			a.tagPickerExpanded = map[string]bool{}
		}
		a.tagPickerExpanded[key] = !expanded
	}
}

func (p filterPicker) valueLabel(v string) string {
	if label, ok := p.display[v]; ok {
		return label
	}
	if p.kind == catalog.ByLanguage {
		return languageName(v)
	}
	if p.kind == catalog.ByBookStatus {
		return bookStatusFilterLabel(v)
	}
	return v
}
