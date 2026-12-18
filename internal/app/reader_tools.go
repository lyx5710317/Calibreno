package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingservice"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingsync"
	"dalibre/internal/settings"
	"dalibre/internal/webdav"
)

type passage struct {
	readingai.Fragment
	Part, Parts int
}

type questionPreview struct {
	request    *readingai.Prepared
	connection settings.ReadingService
}

type readerTools struct {
	panel      settingsSection
	cancel     context.CancelFunc
	generation uint64
	message    string
	bad        bool

	assistantState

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

func (r *bookReader) stopTool() {
	t := &r.tools
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.generation++
}

func (r *bookReader) closeTools() {
	r.stopTool()
	r.tools = readerTools{generation: r.tools.generation}
}

func (r *bookReader) toggleTools(panel settingsSection) {
	old := r.tools.panel
	r.closeTools()
	r.showLayout = false
	if panel != old {
		r.tools.panel = panel
		r.tools.resetAssistant()
	}
}

func (r *bookReader) openToolSettings() {
	if r.a.win == nil {
		return
	}
	section := r.tools.panel
	r.a.win.Update(func() {
		r.a.openSettings(section)
		if r.a.win.IsMinimized() {
			r.a.win.Restore()
		}
		r.a.win.Show()
		r.a.win.Focus()
	})
}

// All completions return to the native UI thread. A stopped or closed
// reader cannot display a late result from a previous book or connection.
type toolTask struct {
	reader     *bookReader
	sessionKey readingstate.Key
	generation uint64
	ctx        context.Context
}

func (r *bookReader) startTool() toolTask {
	r.stopTool()
	ctx, cancel := context.WithCancel(context.Background())
	t := &r.tools
	t.cancel, t.message, t.bad = cancel, "", false
	job := toolTask{reader: r, ctx: ctx, generation: t.generation}
	if r.session != nil {
		job.sessionKey = r.session.PositionKey()
	}
	return job
}

func (job toolTask) post(done bool, apply func(*readerTools)) {
	r := job.reader
	r.a.post(func() {
		if r.closed || r.closing || r.tools.generation != job.generation || job.ctx.Err() != nil ||
			r.session != nil && r.session.PositionKey() != job.sessionKey {
			return
		}
		if done {
			r.stopTool()
		}
		apply(&r.tools)
		if r.win != nil {
			r.win.Invalidate()
		}
	})
}

func (r *bookReader) readPassage(chapter bool, part int) {
	if r.evaluate == nil || (part < 0 && (!chapter || part != -1)) || r.tools.panel != sectionAI {
		return
	}
	eval := r.evaluate
	job := r.startTool()
	r.a.run(func() {
		ctx, cancel := context.WithTimeout(job.ctx, 5*time.Second)
		defer cancel()
		val, err := eval(ctx, fmt.Sprintf("globalThis.calibrenoReader?.passage(%t,%d)", chapter, part))
		raw, _ := val.(string)
		parts, tooLong := decodePassages(raw, part)
		job.post(true, func(t *readerTools) {
			if tooLong {
				t.message, t.bad = locales.ReadingChapterLimit(), true
				return
			}
			if err != nil || len(parts) == 0 {
				t.message, t.bad = locales.ReadingNoText(), true
				return
			}
			draft, mode := t.question, t.mode
			t.resetAssistant()
			t.source, t.chapter = parts[0], chapter
			if chapter {
				t.mode = readingai.Summarize
			}
			if len(parts) > 1 {
				t.parts = parts
				t.allParts = true
			}
			if part >= 0 && draft != "" {
				t.question, t.mode = draft, mode
			}
		})
	})
}

func (r *bookReader) reviewQuestion() {
	t := &r.tools
	t.message, t.bad = "", false
	t.preview = nil
	conf := r.a.connection(sectionAI)
	if !conf.Enabled || t.source.Locator == "" {
		t.message, t.bad = locales.ReadingNoText(), true
		return
	}
	var request *readingai.Prepared
	ep, err := readingservice.New(conf.Endpoint, conf.Local)
	if err == nil {
		c, e := readingai.New(ep, "", conf.Model)
		err = e
		if e == nil {
			switch {
			case len(t.thread.Sources) > 0:
				request, err = c.PrepareTurn(t.mode, t.question, t.thread.Sources, t.thread.Turns)
			case t.allParts:
				t.parts[t.source.Part] = t.source
				fragments := make([]readingai.Fragment, len(t.parts))
				for i, part := range t.parts {
					fragments[i] = part.Fragment
				}
				request, err = c.PrepareChapter(t.question, fragments)
			default:
				request, err = c.Prepare(t.mode, t.question, []readingai.Fragment{t.source.Fragment})
			}
		}
	}
	if err != nil {
		t.message, t.bad = readingError(err), true
		return
	}
	t.preview = &questionPreview{request: request, connection: conf}
	t.reviewIndex = 0
}

func (r *bookReader) sendQuestion() {
	t := &r.tools
	if t.preview == nil || t.cancel != nil || t.panel != sectionAI {
		return
	}
	access := r.a.access(sectionAI)
	if !access.config.Enabled || access.config != t.preview.connection {
		t.preview = nil
		t.message, t.bad = locales.AiChanged(), true
		return
	}
	request := t.preview.request
	t.streaming, t.progress = "", ""
	job := r.startTool()
	r.a.run(func() {
		_, key, err := access.credentials()
		var result readingai.Answer
		if err == nil {
			var prepared *readingai.Prepared
			prepared, err = request.WithKey(key)
			if err == nil {
				// Coalesce token updates so a fast stream cannot flood the UI.
				var pending strings.Builder
				var last time.Time
				result, err = prepared.SendWithProgress(job.ctx, func(s string) {
					pending.WriteString(s)
					if time.Since(last) < 60*time.Millisecond {
						return
					}
					delta := pending.String()
					pending.Reset()
					last = time.Now()
					job.post(false, func(t *readerTools) { t.streaming += delta })
				}, func(step, total int) {
					job.post(false, func(t *readerTools) { t.progress = fmt.Sprintf("%d / %d", step, total) })
				})
			}
		}
		job.post(true, func(t *readerTools) {
			t.preview = nil
			t.streaming, t.progress = "", ""
			if err != nil {
				t.message, t.bad = readingError(err), true
				return
			}
			v := request.Preview()
			t.thread.Sources = result.Context
			t.thread.Turns = append(t.thread.Turns, readingai.Exchange{Mode: v.Mode, Question: v.Question, Answer: result.Text})
			t.showTurn(len(t.thread.Turns) - 1)
			t.question, t.mode = "", readingai.Ask
			if t.keep {
				r.saveAssistantItem(readingstate.Conversation)
			}
		})
	})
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

func (r *bookReader) syncPosition(choice syncChoice) {
	t := &r.tools
	if t.cancel != nil || t.panel != sectionDAV || r.session == nil || r.evaluate == nil {
		return
	}
	access := r.a.access(sectionDAV)
	if !access.config.Enabled || choice != syncCompare && t.plan == nil {
		return
	}
	if r.book.UUID == "" {
		t.message, t.bad = locales.ReadingNoBookID(), true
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
