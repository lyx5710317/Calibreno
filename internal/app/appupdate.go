package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/edition"
	"dalibre/internal/settings"
)

// Updates of Dalibre itself (Figma "11 · App updates"). Settings › General
// shows the version and checks; a new version found by a background check
// is offered in the update dialog, once per version. Installing downloads
// it, then it runs when Dalibre restarts.

// appUpdateEvery is how often Dalibre checks for a newer version of
// itself, when automatic checks are on.
const appUpdateEvery = time.Hour

// releasesURL is where Dalibre's versions are published (mygo.json).
const releasesURL = "https://github.com/lyx5710317/Calibreno/releases"

type appUpdateStatus int

const (
	auIdle          appUpdateStatus = iota // up to date, or not checked yet
	auChecking                             // asking the feed
	auCheckFailed                          // the check the user asked for failed
	auAvailable                            // release is newer than this version
	auDownloading                          // installing release
	auReady                                // installed; runs after a restart
	auInstallFailed                        // installing release failed
)

// appRelease is a newer version of Dalibre.
type appRelease struct {
	Version string
	Notes   string // Markdown, from the CHANGELOG
	Date    time.Time
	Install func(ctx context.Context, progress func(done, total int64)) error
}

// appUpdater finds newer versions of Dalibre: mygo.Updater, or a fake in
// tests.
type appUpdater interface {
	Check(ctx context.Context, beta bool) (*appRelease, error)
}

type mygoUpdater struct{}

func (mygoUpdater) Check(ctx context.Context, beta bool) (*appRelease, error) {
	if !mygo.Updater.Enabled() {
		return nil, mygo.ErrUpdatesDisabled
	}
	mygo.Updater.SetPrereleases(beta)
	u, err := mygo.Updater.Check(ctx)
	if err != nil || u == nil {
		return nil, err
	}
	return &appRelease{Version: u.Version, Notes: u.Notes, Date: u.Date, Install: u.Install}, nil
}

// The two signed feeds never share a skip decision or a check timer.
func (a *App) updatePrefs() *settings.AppUpdates {
	if edition.Lite {
		return &a.settings.LiteUpdates
	}
	return &a.settings.AppUpdates
}

func versionLabel(version string) string {
	if edition.Lite {
		return "Lite " + version
	}
	return version
}

func editionReleasePage() string {
	if edition.Lite {
		return releasesURL + "?q=lite-v"
	}
	return releasesURL + "?q=full-v"
}

// appUpdateState is where updating Dalibre is.
type appUpdateState struct {
	updater  appUpdater // nil checks nothing, as in tests that don't set one
	version  string     // the running version
	relaunch func()     // restarts Dalibre into the update

	channel     uint64 // invalidates a check when the user changes release channels
	status      appUpdateStatus
	release     *appRelease
	err         string
	done, total int64
	cancel      context.CancelFunc
	// dialog shows the update dialog.
	dialog bool
}

// CheckForUpdates is the menu's Check for Updates…: Settings › General,
// checking.
func (a *App) CheckForUpdates() {
	a.post(func() {
		a.openSettings(sectionGeneral)
		a.checkAppUpdate(true)
	})
}

// Keep a check in flight until the updater returns. The underlying updater
// has a shared channel setting and must never run two checks at once.
func (a *App) setBetaUpdates(beta bool) {
	u, prefs := &a.au, a.updatePrefs()
	if beta == prefs.Beta || u.status == auDownloading || u.status == auReady {
		return
	}
	prefs.Beta, prefs.Checked = beta, time.Time{}
	u.channel++
	u.release, u.dialog, u.err = nil, false, ""
	a.saveSettings()
	if u.status != auChecking {
		u.status = auIdle
		a.checkAppUpdate(false)
	}
}

// checkAppUpdate asks for a newer version of Dalibre: when manual, now,
// saying when it fails; else when automatic checks are on and the last
// was an hour ago, quietly.
func (a *App) checkAppUpdate(manual bool) {
	u := &a.au
	prefs := a.updatePrefs()
	age := time.Since(prefs.Checked)
	switch {
	case u.updater == nil, u.status == auChecking, u.status == auDownloading, u.status == auReady:
		return
	case !manual && (prefs.Manual || u.dialogVisible() || (age >= 0 && age < appUpdateEvery)):
		return
	}
	prev, prevErr := u.status, u.err
	u.status, u.err = auChecking, ""
	up, beta, channel := u.updater, prefs.Beta, u.channel
	a.run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		r, err := up.Check(ctx, beta)
		a.post(func() {
			if u.channel != channel {
				u.status = auIdle
				a.checkAppUpdate(false)
				return
			}
			// The user may turn automatic checks off while a request is in flight.
			// A background failure must not erase a previous actionable error.
			if !manual && (a.updatePrefs().Manual || err != nil) {
				u.status, u.err = prev, prevErr
				return
			}
			if err != nil {
				u.status = auCheckFailed
				u.err = locales.AppUpdatesCheckFailed()
				if errors.Is(err, mygo.ErrUpdatesDisabled) {
					u.err = locales.AppUpdatesDisabled()
				}
				return
			}
			a.updatePrefs().Checked = time.Now()
			a.saveSettings()
			same := r != nil && u.release != nil && r.Version == u.release.Version
			u.release, u.dialog = r, false
			if r == nil {
				u.status = auIdle
				return
			}
			if !manual && same && prev == auInstallFailed {
				u.status, u.err = prev, prevErr
				return
			}
			u.status = auAvailable
			u.dialog = !manual && !same && r.Version != a.updatePrefs().Skipped
		})
	})
}

// installAppUpdate downloads the new version, installs it and restarts
// Dalibre into it.
func (a *App) installAppUpdate() {
	a.installAppUpdateWithTimeout(2 * time.Minute)
}

// Limit stalls, not the total duration of a large download. Once all bytes
// arrive the updater still needs time to verify and replace the program.
func (a *App) installAppUpdateWithTimeout(idle time.Duration) {
	u := &a.au
	r := u.release
	if r == nil || (u.status != auAvailable && u.status != auInstallFailed) {
		return
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	u.status, u.err, u.done, u.total = auDownloading, "", 0, 0
	u.cancel = func() { cancel(context.Canceled) }
	a.run(func() {
		if store := a.readers.store; store != nil {
			if err := store.Snapshot(ctx, "update", time.Now()); err != nil {
				cancelled := ctx.Err() != nil
				cancel(nil)
				a.post(func() {
					u.cancel = nil
					if cancelled {
						u.status = auAvailable
						return
					}
					u.status, u.err = auInstallFailed, locales.ReaderArchiveFailed()
				})
				return
			}
		}
		err := downloadUpdate(ctx, r, idle, min(idle, time.Second), func(done, total int64) {
			a.post(func() { u.done, u.total = done, total })
		})
		cause := context.Cause(ctx)
		cancel(nil)
		a.post(func() {
			u.cancel = nil
			switch {
			case err == nil:
				// Install and restart: a quit that something cancels
				// leaves Restart now.
				u.status = auReady
				u.relaunch()
			case cause == context.Canceled:
				u.status = auAvailable
			case errors.Is(err, context.DeadlineExceeded):
				u.status, u.err = auInstallFailed, presentError(context.DeadlineExceeded)
			default:
				u.status, u.err = auInstallFailed, presentError(err)
			}
		})
	})
}

// MyGo returns a textual status for non-200 responses. Only match its
// download response, never arbitrary errors from verification or file writes.
var transientUpdateHTTP = regexp.MustCompile(`(?:^|: )GET https?://\S+: (408|500|502|503|504) [^\r\n]+$`)

func transientDownload(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || transientUpdateHTTP.MatchString(err.Error()) {
		return true
	}
	var actual, want int64
	if _, errScan := fmt.Sscanf(strings.TrimPrefix(err.Error(), "mygo: installing the update: "), "downloaded %d bytes, want %d", &actual, &want); errScan == nil && actual >= 0 && actual < want {
		return true
	}
	var op *net.OpError
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return dns.Timeout() || dns.Temporary()
	}
	if errors.As(err, &op) {
		return op.Op == "read" || op.Op == "dial"
	}
	var network net.Error
	return errors.As(err, &network) && network.Timeout()
}

// Restart only interrupted downloads, never a verified or partly installed
// payload. One parent cancellation also interrupts the backoff. The snapshot
// and the final restart belong to the whole operation, not individual tries.
func downloadUpdate(ctx context.Context, release *appRelease, idle, delay time.Duration, progress func(int64, int64)) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if attempt > 0 {
			progress(0, 0)
		}
		child, stop := context.WithCancelCause(ctx)
		timer := time.AfterFunc(idle, func() { stop(context.DeadlineExceeded) })
		last := -1
		var received int64
		complete := false
		err := release.Install(child, func(done, total int64) {
			if total > 0 && done >= total {
				complete = true
				timer.Stop()
			} else if !complete && done > received {
				timer.Reset(idle)
			}
			received = done
			pct := 0
			if total > 0 {
				pct = int(done * 100 / total)
			}
			if pct != last {
				last = pct
				progress(done, total)
			}
		})
		timer.Stop()
		cause := context.Cause(child)
		stop(nil)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if cause == context.DeadlineExceeded {
			err = cause
		}
		if complete || attempt >= 2 || !transientDownload(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay << attempt):
		}
	}
}

// cancelAppUpdate stops the download.
func (a *App) cancelAppUpdate() {
	if a.au.cancel != nil {
		a.au.cancel()
	}
}

// skipAppUpdate keeps automatic checks from offering this version again.
func (a *App) skipAppUpdate() {
	if r := a.au.release; r != nil {
		a.updatePrefs().Skipped = r.Version
		a.saveSettings()
	}
	a.au.dialog = false
}

// watchAppUpdates checks now and then while Dalibre runs: the check
// itself waits for an hour since the last. Ticking more often than that
// keeps the checks an hour apart, not two.
func (a *App) watchAppUpdates() {
	a.checkAppUpdate(false)
	go func() {
		for range time.Tick(5 * time.Minute) {
			a.post(func() { a.checkAppUpdate(false) })
		}
	}()
}

// releaseNotes are the items of a release's Markdown notes, as plain
// lines: headings and blank lines left out.
func releaseNotes(md string, max int) []string {
	var out []string
	for line := range strings.Lines(md) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for _, p := range []string{"- ", "* ", "+ "} {
			line = strings.TrimPrefix(line, p)
		}
		line = strings.NewReplacer("**", "", "__", "", "`", "").Replace(line)
		out = append(out, line)
		if len(out) == max {
			break
		}
	}
	return out
}
