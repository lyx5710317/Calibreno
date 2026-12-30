package app

import (
	"context"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/edition"
	"dalibre/internal/readingstate"
)

type readerTools struct {
	panel       settingsSection
	collapsed   bool
	cancel      context.CancelFunc
	taskStarted time.Time
	generation  uint64
	message     string
	bad         bool
	saving      bool

	assistantState
	syncToolState
}

func (r *bookReader) stopTool() {
	r.tools.stop()
}

func (t *readerTools) stop() {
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
	r.collapseAssistant()
}

// Keep assistant work independent of the visible reading tab. Resolve the
// owner on the UI thread, including when an answer triggers a second save job.
func (r *bookReader) assistantTools() *readerTools {
	if r.parked != nil {
		return r.parked
	}
	return &r.tools
}

func (r *bookReader) toggleSidebar() {
	if isReadingTab(r.tools.panel) {
		r.hideTools()
		return
	}
	tab := r.lastTab
	if !isReadingTab(tab) {
		tab = sectionNotes
		if !edition.Lite {
			tab = sectionAI
		}
	}
	r.selectTab(tab)
}

func isReadingTab(panel settingsSection) bool {
	return panel == sectionNotes || panel == sectionBookmarks || panel == sectionAI && !edition.Lite
}

func (r *bookReader) toggleTools(panel settingsSection) {
	if !isReadingTab(panel) && panel != sectionDAV {
		return
	}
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
	if panel == sectionDAV {
		if r.assistantTools().saving {
			return
		}
		if r.parked != nil {
			r.parked.stopAssistant()
		}
	}
	if isReadingTab(panel) {
		r.lastTab = panel
	}
	r.switchPanel(panel)
}

func (r *bookReader) openToolSettings() {
	if r.tools.panel == sectionAI {
		r.openModelConfig()
		return
	}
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
	assistant  bool
	sessionKey readingstate.Key
	generation uint64
	ctx        context.Context
}

func (r *bookReader) startTool() toolTask {
	return r.startFor(&r.tools)
}

func (r *bookReader) startFor(t *readerTools) toolTask {
	t.stop()
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel, t.message, t.bad = cancel, "", false
	t.taskStarted = time.Now()
	return toolTask{reader: r, assistant: t.panel == sectionAI || t.collapsed, ctx: ctx, generation: t.generation, sessionKey: r.positionKey()}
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
		t := &r.tools
		if job.assistant {
			t = r.assistantTools()
		}
		if r.closed || r.closing || t.generation != job.generation || job.ctx.Err() != nil ||
			r.positionKey() != job.sessionKey {
			return
		}
		if done {
			t.stop()
		}
		apply(t)
		if done && job.assistant {
			r.recheckBookIfReady()
		}
		if r.win != nil {
			r.win.Invalidate()
		}
	})
}
