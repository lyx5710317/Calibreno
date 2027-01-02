package app

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/internal/edition"
)

type fakeUpdater struct {
	release *appRelease
	err     error
	checks  int
	beta    bool
}

func (f *fakeUpdater) Check(_ context.Context, beta bool) (*appRelease, error) {
	f.checks++
	f.beta = beta
	return f.release, f.err
}

func newRelease(installErr error) *appRelease {
	return &appRelease{
		Version: "0.2.0",
		Notes:   "## 0.2.0\n\n- Series shelves: books in a series stand together\n- **Faster** import of large folders\n",
		Date:    time.Now().Add(-48 * time.Hour),
		Install: func(_ context.Context, progress func(done, total int64)) error {
			progress(14_600_000, 36_500_000)
			return installErr
		},
	}
}

func TestAppUpdateCheckInSettings(t *testing.T) {
	a := newTestApp(t)
	a.au.version = "0.1.0"
	f := &fakeUpdater{}
	tt := ui.NewTester(a.View, 1440, 900)

	a.openSettings(sectionGeneral)
	tt.Frame()
	label := "Calibreno " + versionLabel("0.1.0")
	if !tt.HasText(label) || tt.HasText("Check for updates") || f.checks != 0 {
		t.Fatal("unexpected update action in an unsigned build", tt.Texts())
	}
	a.au.updater = f
	tt.Frame()
	for _, s := range []string{label, "Not checked yet", "Check for updates automatically", "Include beta versions"} {
		if !tt.HasText(s) {
			t.Fatalf("misses %q: %q", s, tt.Texts())
		}
	}
	if err := tt.Click("Check for updates"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if f.checks != 1 || !tt.HasText("Up to date · checked just now") {
		t.Fatalf("up to date: %d checks, %q", f.checks, tt.Texts())
	}
	shot(t, tt, "app-update-current")

	f.err = errors.New("offline")
	a.checkAppUpdate(true)
	tt.Frame()
	if !tt.HasText("Couldn’t check for updates") || !tt.HasText("Try again") {
		t.Fatalf("failed: %q", tt.Texts())
	}
	f.err = mygo.ErrUpdatesDisabled
	a.checkAppUpdate(true)
	tt.Frame()
	if !tt.HasText("This copy of Calibreno can’t update itself") {
		t.Fatalf("disabled: %q", tt.Texts())
	}

	f.err, f.release = nil, newRelease(nil)
	relaunched := 0
	a.au.relaunch = func() { relaunched++ }
	a.checkAppUpdate(true)
	tt.Frame()
	if a.au.dialog || !tt.HasText("Calibreno "+versionLabel("0.2.0")+" is available") || !tt.HasText("Install and restart") {
		t.Fatalf("available: dialog %v, %q", a.au.dialog, tt.Texts())
	}
	shot(t, tt, "app-update-available")
	if err := tt.Click("Install and restart"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.au.status != auReady || relaunched != 1 || !tt.HasText("Calibreno "+versionLabel("0.2.0")+" is ready") || !tt.HasText("Restart now") {
		t.Fatalf("ready: status %v, relaunched %d, %q", a.au.status, relaunched, tt.Texts())
	}
	// Checking again does nothing once an update waits for the restart.
	a.checkAppUpdate(true)
	if f.checks != 4 {
		t.Fatalf("checked while ready: %d", f.checks)
	}
}

func TestAppUpdateDialog(t *testing.T) {
	a := newTestApp(t)
	a.au.version = "0.1.0"
	f := &fakeUpdater{release: newRelease(errors.New("signature mismatch"))}
	a.au.updater = f
	a.updatePrefs().Beta = true
	tt := ui.NewTester(a.View, 1440, 900)

	// A background check offers the version in the dialog.
	a.checkAppUpdate(false)
	tt.Frame()
	if !f.beta || !a.au.dialog {
		t.Fatalf("beta %v, dialog %v", f.beta, a.au.dialog)
	}
	for _, s := range []string{"Calibreno " + versionLabel("0.2.0") + " is available", "WHAT’S NEW", "Series shelves: books in a series stand together", "Faster import of large folders", "Skip this version", "Later"} {
		if !tt.HasText(s) {
			t.Fatalf("dialog misses %q: %q", s, tt.Texts())
		}
	}
	shot(t, tt, "app-update-dialog")

	// Not again within a day; skipped, never automatically.
	a.au.dialog = false
	a.checkAppUpdate(false)
	if f.checks != 1 {
		t.Fatalf("checked again within a day: %d", f.checks)
	}
	a.au.dialog = true
	tt.Frame()
	if err := tt.Click("Skip this version"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.au.dialog || a.updatePrefs().Skipped != "0.2.0" {
		t.Fatalf("skip: dialog %v, skipped %q", a.au.dialog, a.updatePrefs().Skipped)
	}
	a.updatePrefs().Checked = time.Time{}
	a.checkAppUpdate(false)
	if a.au.dialog {
		t.Fatal("skipped version offered again")
	}

	// Installing fails: nothing changes, and it can be tried again.
	a.au.dialog = true
	a.installAppUpdate()
	tt.Frame()
	if a.au.status != auInstallFailed || !tt.HasText("signature mismatch") || !tt.HasText("Download from GitHub") {
		t.Fatalf("install failed: %v %q", a.au.status, tt.Texts())
	}

	// Manual turns the background checks off.
	a.updatePrefs().Manual = true
	a.updatePrefs().Checked = time.Time{}
	n := f.checks
	a.checkAppUpdate(false)
	if f.checks != n {
		t.Fatal("checked with automatic checks off")
	}
}

func TestReleaseNotes(t *testing.T) {
	got := releaseNotes("# 1.0\n\n- one\n* two `x`\n\n### Fixes\n+ three\n", 2)
	if len(got) != 2 || got[0] != "one" || got[1] != "two x" {
		t.Fatalf("%q", got)
	}
}

func TestUpdateChannelInvalidatesOffersAndPendingChecks(t *testing.T) {
	a := newTestApp(t)
	f := &fakeUpdater{release: newRelease(nil)}
	a.au.updater = f
	a.updatePrefs().Manual = true
	a.updatePrefs().Beta = true
	a.checkAppUpdate(true)
	if !f.beta || a.au.release == nil {
		t.Fatal("missing beta offer")
	}
	a.setBetaUpdates(false)
	if a.au.release != nil || a.au.status != auIdle || !a.updatePrefs().Checked.IsZero() || f.checks != 1 {
		t.Fatal("stale beta offer or unexpected background check")
	}
	var finish func()
	a.post = func(fn func()) { finish = fn }
	a.checkAppUpdate(true)
	a.setBetaUpdates(true)
	a.setBetaUpdates(false)
	finish()
	if a.au.release != nil || a.au.dialog || a.au.status != auIdle || f.checks != 2 {
		t.Fatal("an obsolete channel check repopulated the offer")
	}
	a.au.status = auDownloading
	a.setBetaUpdates(true)
	if a.updatePrefs().Beta || a.au.status != auDownloading {
		t.Fatal("changed channel while installing")
	}
}

func TestEditionUpdateIsolation(t *testing.T) {
	a := newTestApp(t)
	a.settings.AppUpdates.Skipped = "full-skip"
	a.settings.LiteUpdates.Skipped = "lite-skip"
	other := &a.settings.LiteUpdates
	if edition.Lite {
		other = &a.settings.AppUpdates
	}
	before := *other
	if a.updatePrefs() == other {
		t.Fatal("wrong update channel")
	}
	f := &fakeUpdater{release: newRelease(nil)}
	a.au.updater = f
	a.checkAppUpdate(true)
	a.skipAppUpdate()
	if a.updatePrefs().Skipped != "0.2.0" || a.updatePrefs().Checked.IsZero() || *other != before {
		t.Fatal("update state leaked between editions")
	}
}

func TestAppUpdateQuietRefresh(t *testing.T) {
	a := newTestApp(t)
	f := &fakeUpdater{release: newRelease(nil)}
	a.au.updater = f
	// A clock correction should not postpone checks until the old date.
	a.updatePrefs().Checked = time.Now().Add(24 * time.Hour)
	a.checkAppUpdate(false)
	if !a.au.dialog || f.checks != 1 {
		t.Fatal("no offer after clock correction")
	}
	refresh := func() {
		a.updatePrefs().Checked = time.Time{}
		a.checkAppUpdate(false)
	}
	refresh()
	if f.checks != 1 || !a.au.dialog {
		t.Fatal("an active offer was interrupted")
	}
	a.au.dialog = false // Later
	refresh()
	if f.checks != 2 || a.au.dialog || a.au.status != auAvailable {
		t.Fatal("same release offered again")
	}
	a.au.status, a.au.err = auInstallFailed, "download interrupted"
	f.err = errors.New("offline")
	refresh()
	f.err = nil
	refresh()
	if a.au.err != "download interrupted" || a.au.status != auInstallFailed || a.au.dialog {
		t.Fatal("a background refresh erased the retry state")
	}
	f.release = newRelease(nil)
	f.release.Version = "0.3.0"
	refresh()
	if !a.au.dialog || a.au.status != auAvailable || a.au.err != "" {
		t.Fatal("newer release not offered")
	}
	a.au.dialog = false
	var finish func()
	a.post = func(fn func()) { finish = fn }
	f.release = nil
	refresh()
	a.updatePrefs().Manual = true
	finish()
	if a.au.release == nil || a.au.dialog || !a.updatePrefs().Checked.IsZero() {
		t.Fatal("late automatic check changed the offer after opt-out")
	}
}

func TestAppUpdateStallCancelAndRetry(t *testing.T) {
	a := newTestApp(t)
	u := &a.au
	u.status, u.release = auAvailable, newRelease(nil)
	restarts := 0
	u.relaunch = func() { restarts++ }
	u.release.Install = func(ctx context.Context, progress func(int64, int64)) error {
		progress(1, 100)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			t.Fatal("no idle timeout")
			return nil
		}
	}
	a.installAppUpdateWithTimeout(20 * time.Millisecond)
	if u.status != auInstallFailed || u.err != presentError(context.DeadlineExceeded) || u.cancel != nil || restarts != 0 {
		t.Fatalf("timeout did not leave retry available: %v %q", u.status, u.err)
	}
	u.release.Install = func(ctx context.Context, progress func(int64, int64)) error {
		progress(1, 100)
		a.cancelAppUpdate()
		return ctx.Err()
	}
	a.installAppUpdate()
	if u.status != auAvailable || u.cancel != nil || restarts != 0 || u.err != "" {
		t.Fatal("cancel reported as a failure or restart")
	}
	u.release = newRelease(nil)
	a.installAppUpdate()
	if u.status != auReady || restarts != 1 || u.cancel != nil {
		t.Fatal("retry did not restore the normal restart flow")
	}
}

func TestAppUpdateTransientDownload(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		complete bool
		want     int
	}{
		{"short", io.ErrUnexpectedEOF, false, 3},
		{"interrupted", errors.New("mygo: installing the update: downloaded 7 bytes, want 90"), false, 3},
		{"oversized", errors.New("mygo: installing the update: downloaded 91 bytes, want 90"), false, 1},
		{"reset", &net.OpError{Op: "read", Net: "tcp", Err: errors.New("reset")}, false, 3},
		{"server", errors.New("mygo: installing the update: GET https://example.invalid/file: 503 Service Unavailable"), false, 3},
		{"not found", errors.New("GET https://example.invalid/file: 404 Not Found"), false, 1},
		{"verified", io.ErrUnexpectedEOF, true, 1},
		{"invalid signature", errors.New("bad signature"), false, 1},
		{"permission", errors.New("permission denied"), false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, resets := 0, 0
			r := newRelease(nil)
			r.Install = func(ctx context.Context, progress func(int64, int64)) error {
				calls++
				if tc.complete {
					progress(10, 10)
				} else {
					progress(3, 10)
				}
				return tc.err
			}
			err := downloadUpdate(t.Context(), r, time.Second, 0, func(done, total int64) {
				if total == 0 {
					resets++
				}
			})
			if err != tc.err || calls != tc.want || resets != tc.want-1 {
				t.Fatalf("got %d attempts, %d resets: %v", calls, resets, err)
			}
		})
	}
}

func TestAppUpdateRetrySuccessAndCancel(t *testing.T) {
	a := newTestApp(t)
	calls, restarts := 0, 0
	a.au.status, a.au.release = auAvailable, newRelease(nil)
	a.au.relaunch = func() { restarts++ }
	a.au.release.Install = func(ctx context.Context, progress func(int64, int64)) error {
		calls++
		if calls == 1 {
			progress(1, 2)
			return io.ErrUnexpectedEOF
		}
		progress(2, 2)
		return nil
	}
	a.installAppUpdate()
	if calls != 2 || restarts != 1 || a.au.status != auReady || a.au.done != 2 {
		t.Fatal("retry did not finish exactly once")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls = 0
	r := newRelease(nil)
	r.Install = func(ctx context.Context, progress func(int64, int64)) error {
		calls++
		time.AfterFunc(10*time.Millisecond, cancel)
		return io.ErrUnexpectedEOF
	}
	err := downloadUpdate(ctx, r, time.Second, time.Second, func(int64, int64) {})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancellation ignored: %v, attempts %d", err, calls)
	}
}
