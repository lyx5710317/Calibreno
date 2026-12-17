package app

import (
	"net/url"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestFeedback opens the sidebar's Feedback menu and checks the issues it
// links to.
func TestFeedback(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.View, 1440, 900)
	tt.Frame()
	if err := tt.Click("Feedback"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, s := range []string{"Report a bug…", "Request a feature…", "View issues on GitHub", "Email · " + feedbackEmail, "Copy details"} {
		if !tt.HasText(s) {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
	if !a.feedbackOpen {
		t.Error("feedbackOpen is false with the menu showing")
	}

	u, err := url.Parse(bugReportURL("1.2.3"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "github.com" || u.Path != "/lyx5710317/Calibreno/issues/new" || u.Query().Has("labels") {
		t.Errorf("bug report URL %s", u)
	}
	if body := u.Query().Get("body"); !strings.Contains(body, "Calibreno 1.2.3 · ") {
		t.Errorf("bug report body has no version: %q", body)
	}
	if u, err := url.Parse(featureRequestURL()); err != nil || u.Host != "github.com" ||
		u.Path != "/lyx5710317/Calibreno/issues/new" || u.Query().Has("labels") || u.Query().Get("body") == "" {
		t.Errorf("feature request URL %s", u)
	}
	if u, err := url.Parse(emailFeedbackURL("1.2.3")); err != nil || u.Scheme != "mailto" || u.Opaque != feedbackEmail ||
		!strings.Contains(u.Query().Get("subject"), "Calibreno") || !strings.Contains(u.Query().Get("body"), "Calibreno 1.2.3 · ") || strings.Contains(u.RawQuery, "+") {
		t.Errorf("email feedback URL %s", u)
	}

	var copied string
	previous := copyText
	copyText = func(text string) { copied = text }
	t.Cleanup(func() { copyText = previous })
	if err := tt.Click("Copy details"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(copied, "Calibreno ") {
		t.Errorf("copied feedback has no version information: %q", copied)
	}
}
