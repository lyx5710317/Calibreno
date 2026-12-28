package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingservice"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingsync"
	"dalibre/internal/webdav"
)

type syncToolState struct {
	plan      *readingsync.Plan
	locations [2]readerLocation
}

type readerLocation struct {
	Section int
	Title   string
}

func (v readerLocation) label() string {
	if v.Title != "" {
		return v.Title
	}
	if v.Section > 0 {
		return fmt.Sprintf("%s %d", locales.ReadingSection(), v.Section)
	}
	return ""
}

func (s serviceAccess) davClient(ctx context.Context) (*webdav.Checked, error) {
	if s.checked != nil {
		return s.checked, nil
	}
	ep, key, err := s.credentials()
	if err != nil {
		return nil, err
	}
	c, err := webdav.New(ep, s.config.Account, key)
	if err != nil {
		return nil, err
	}
	checked, err := c.Check(ctx)
	if err == nil && !checked.CanUpdate() {
		err = webdav.ErrConditional
	}
	return checked, err
}

type syncChoice int

const (
	syncCompare syncChoice = iota
	syncLocal
	syncRemote
)

func (r *bookReader) syncUnavailable() string {
	if r.session == nil || r.evaluate == nil || r.state.Status != readerReady || r.closed || r.closing {
		return locales.ReadingSyncNotReady()
	}
	if r.book == nil || r.book.UUID == "" {
		return locales.ReadingNoBookID()
	}
	return ""
}

func (r *bookReader) stopSync() {
	r.stopTool()
	r.tools.message, r.tools.bad = locales.ReadingSyncStopped(), false
}

func (r *bookReader) syncPosition(choice syncChoice) {
	t := &r.tools
	if t.cancel != nil || t.panel != sectionDAV {
		return
	}
	if message := r.syncUnavailable(); message != "" {
		t.message, t.bad = message, true
		return
	}
	access := r.a.access(sectionDAV)
	if !access.config.Enabled || choice != syncCompare && t.plan == nil {
		return
	}
	ep, err := readingservice.New(access.config.Endpoint, access.config.Local)
	if err != nil {
		t.message, t.bad = readingError(err), true
		return
	}
	key := r.session.PositionKey()
	pair := readingsync.Pair{
		Library: r.a.readers.store, Key: key, Profile: secretIndex(sectionDAV, ep, access.config.Account),
		Device: r.a.settings.ReadingDevice,
		Book:   readingsync.Identity{Space: access.config.Space, BookUUID: r.book.UUID, Format: key.Format, Fingerprint: key.Fingerprint},
	}
	eval := r.evaluate
	shown := t.plan
	t.plan = nil
	job := r.startTool()
	r.a.run(func() {
		ctx, cancel := context.WithTimeout(job.ctx, 5*time.Second)
		result, err := eval(ctx, "globalThis.calibrenoReader?.checkpoint()")
		cancel()
		if result != true && err == nil {
			err = readingservice.ErrInvalid
		}
		var checked *webdav.Checked
		if err == nil {
			checked, err = access.davClient(job.ctx)
		}
		var plan readingsync.Plan
		if err == nil {
			pair.Cloud = checked
			if choice == syncCompare {
				plan, err = pair.Sync(job.ctx, false)
			} else {
				plan, err = pair.Resolve(job.ctx, *shown, choice == syncLocal)
			}
		}
		var locations [2]readerLocation
		var jumped bool
		if err == nil && choice == syncRemote && plan.Remote != nil {
			arg, _ := json.Marshal(plan.Remote.Position)
			call, stop := context.WithTimeout(job.ctx, 5*time.Second)
			result, jumpErr := eval(call, "globalThis.calibrenoReader?.syncPosition("+string(arg)+")")
			stop()
			jumped = jumpErr == nil && result == true
		} else if err == nil && (plan.Action == readingsync.Download || plan.Action == readingsync.Conflict) {
			points := [2]*readingstate.Position{plan.LocalPosition(), nil}
			if plan.Remote != nil {
				points[1] = &plan.Remote.Position
			}
			arg, _ := json.Marshal(points)
			call, stop := context.WithTimeout(job.ctx, 2*time.Second)
			result, _ := eval(call, "globalThis.calibrenoReader?.locations("+string(arg)+")")
			stop()
			if s, ok := result.(string); ok {
				_ = json.Unmarshal([]byte(s), &locations)
			}
		}
		job.post(true, func(t *readerTools) {
			if checked != nil && checked.CanUpdate() {
				r.a.readers.dav.checked = checked
			}
			if err != nil {
				if errors.Is(err, readingservice.Status(401)) {
					r.a.readers.dav.checked = nil
				}
				t.message, t.bad = readingError(err), true
				return
			}
			switch {
			case choice == syncRemote && plan.Remote != nil:
				if !jumped {
					t.message, t.bad = locales.ReadingJumpFailed(), true
					return
				}
				t.message = locales.ReadingSynced()
			case plan.Action == readingsync.Download || plan.Action == readingsync.Conflict:
				t.locations = locations
				t.plan = &plan
			case plan.Action == readingsync.Upload:
				t.message, t.bad = locales.ReadingErrorChanged(), true
			case plan.Remote == nil:
				t.message = locales.ReadingNoPosition()
			default:
				t.message = locales.ReadingSynced()
			}
		})
	})
}
