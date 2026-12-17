package app

import (
	"net/url"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
)

// Feedback (Figma "12 · Feedback"): a sidebar row above Settings whose
// menu opens a new GitHub issue or prepares feedback to send by email.
const (
	issuesURL     = "https://github.com/lyx5710317/Calibreno/issues"
	feedbackEmail = "luoyixiao13@gmail.com"
)

func bugReportBody(version string) string {
	return locales.FeedbackBugTemplate(version, runtime.GOOS+"/"+runtime.GOARCH)
}

// bugReportURL opens a new issue with the version and system filled in.
func bugReportURL(version string) string {
	return issuesURL + "/new?" + url.Values{"body": {bugReportBody(version)}}.Encode()
}

// featureRequestURL opens a new issue for an idea.
func featureRequestURL() string {
	return issuesURL + "/new?" + url.Values{"body": {locales.FeedbackFeatureTemplate()}}.Encode()
}

func emailFeedbackURL(version string) string {
	query := url.Values{
		"subject": {"Calibreno " + locales.MainFeedback()},
		"body":    {strings.ReplaceAll(bugReportBody(version), "\n", "\r\n")},
	}
	return "mailto:" + feedbackEmail + "?" + strings.ReplaceAll(query.Encode(), "+", "%20")
}

func (a *App) feedbackNav(c *ui.Context) {
	row := ui.ButtonBase(c.Key("feedback")).Height(30).Radius(theme.RadiusSM).Padding(0, theme.Space8).Gap(theme.Space8).AlignItems(ui.Center).Label(locales.MainFeedback())
	if a.feedbackOpen || row.Hovered() {
		row.Background(pal().Hover)
	}
	// The menu opens above the row, its start lined up with the row's.
	row.PopoverMenuButton(func(m *ui.Menu) {
		if m.Item(locales.MainFeedbackReportBug()).Icon(icons.Menu(icons.Bug)).Chosen() {
			openURL(bugReportURL(mygo.App.Version()))
		}
		if m.Item(locales.MainFeedbackRequestFeature()).Icon(icons.Menu(icons.Sparkle)).Chosen() {
			openURL(featureRequestURL())
		}
		m.Separator()
		if m.Item(locales.MainFeedbackViewIssues()).Icon(icons.Menu(icons.External)).Chosen() {
			openURL(issuesURL)
		}
		m.Separator()
		if m.Item(locales.SettingsSectionEmail() + " · " + feedbackEmail).Icon(icons.Menu(icons.Send)).Chosen() {
			openURL(emailFeedbackURL(mygo.App.Version()))
		}
		if m.Item(locales.TechnicalCopy()).Icon(icons.Menu(icons.Copy)).Chosen() {
			copyText(bugReportBody(mygo.App.Version()))
			a.toast("%s", locales.SettingsCopied(locales.MainFeedback()))
		}
	}, ui.PopoverMenuButtonOptions{At: ui.AnchorTopStart, Self: ui.AnchorBottomStart, Open: &a.feedbackOpen})
	row.Children(func() {
		ui.Icon(c, icons.MessageSquare).FontSize(16).TextColor(pal().Icon)
		ui.Text(c, locales.MainFeedback()).Grow(1).SingleLine()
	})
}
