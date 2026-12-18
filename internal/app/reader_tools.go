package app

import (
	"context"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
)

type readerTools struct {
	panel      settingsSection
	collapsed  bool
	cancel     context.CancelFunc
	generation uint64
	message    string
	bad        bool

	assistantState
	syncToolState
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

// Collapsing the assistant leaves its in-memory draft and running job in
// this window. Closing the book destroys both.
func (r *bookReader) hideTools() {
	if r.tools.panel == sectionNotes && (r.notes.editing() || r.tools.saving) {
		r.tools.message, r.tools.bad = locales.ReadingNoteBusy(), true
		return
	}
	if r.tools.collapsed {
		return
	}
	if r.tools.panel != sectionAI {
		r.closeTools()
		return
	}
	r.tools.panel = 0
	r.tools.collapsed = true
	if r.tools.cancel == nil {
		r.tools.preview = nil
	}
}

func (r *bookReader) toggleTools(panel settingsSection) {
	if r.tools.panel == sectionNotes && (r.notes.editing() || r.tools.saving) {
		r.tools.message, r.tools.bad = locales.ReadingNoteBusy(), true
		return
	}
	t := &r.tools
	if t.panel == panel {
		r.hideTools()
		return
	}
	r.showLayout = false
	if panel == sectionAI && t.collapsed {
		t.panel, t.collapsed = sectionAI, false
		t.focusQuestion = true
		return
	}
	if t.panel == sectionAI || t.collapsed {
		if t.saving {
			return
		}
		r.stopAssistant()
		saved := t.assistantState
		r.parked = &saved
	}
	r.closeTools()
	t.panel = panel
	if panel == sectionAI {
		if r.parked != nil {
			t.assistantState = *r.parked
			r.parked = nil
		} else {
			t.resetAssistant()
		}
		t.focusQuestion = true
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
	return toolTask{reader: r, ctx: ctx, generation: t.generation, sessionKey: r.positionKey()}
}

func (r *bookReader) positionKey() readingstate.Key {
	if r.session != nil {
		return r.session.PositionKey()
	}
	return readingstate.Key{}
}

func (job toolTask) post(done bool, apply func(*readerTools)) {
	r := job.reader
	r.a.post(func() {
		if r.closed || r.closing || r.tools.generation != job.generation || job.ctx.Err() != nil ||
			r.positionKey() != job.sessionKey {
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
