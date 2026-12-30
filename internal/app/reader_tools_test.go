//go:build !lite

package app

import (
	"context"
	"strings"
	"testing"
)

func TestReaderCloseReleasesWorkAndQueuedData(t *testing.T) {
	a := newTestApp(t)
	r := serviceReader(t, a)
	r.toggleTools(sectionAI)
	r.tools.question = "unsent"
	job := r.startTool()
	r.hideTools()
	r.state.TOC = []readerChapter{{Label: "chapter"}}
	r.markUpdates = make(chan string, 1)
	r.markUpdates <- strings.Repeat("mark", 1000)
	r.commands <- "next"
	index, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.notes.cancelIndex = cancel
	r.onClosed()
	if index.Err() == nil || job.ctx.Err() == nil || r.session != nil || r.evaluate != nil ||
		r.parked != nil || r.tools.question != "" || len(r.state.TOC)+len(r.commands)+len(r.markUpdates) != 0 {
		t.Fatal("reader retained a pending task or book material after close")
	}
	job.post(true, func(*readerTools) { t.Fatal("late AI callback after close") })
	reopened := &bookReader{a: a, key: r.key}
	a.readers.windows[r.key] = reopened
	r.onClosed()
	if a.readers.windows[r.key] != reopened {
		t.Fatal("a late close discarded the replacement window")
	}
	reopened.onClosed()
}

func TestToolSwitchDropsLateResults(t *testing.T) {
	var queue []func()
	r := &bookReader{a: &App{post: func(fn func()) { queue = append(queue, fn) }}}
	r.toggleTools(sectionAI)
	if !r.tools.keep || r.tools.mode == "" {
		t.Fatal("missing assistant defaults")
	}
	old := r.startTool()
	old.post(false, func(*readerTools) { t.Fatal("late assistant update") })
	old.post(true, func(*readerTools) { t.Fatal("late assistant completion") })
	r.toggleTools(sectionDAV)
	if old.ctx.Err() == nil || r.tools.keep || r.tools.mode != "" {
		t.Fatal("assistant still active in sync panel")
	}
	sync := r.startTool()
	for _, fn := range queue {
		fn()
	}
	if sync.ctx.Err() != nil {
		t.Fatal("late completion cancelled sync")
	}
	sync.post(true, func(*readerTools) { t.Fatal("late sync result") })
	r.closeTools()
	queue[len(queue)-1]()
	if sync.ctx.Err() == nil {
		t.Fatal("sync still active after close")
	}
}

func TestToolTaskRejectsDetachedSession(t *testing.T) {
	r := serviceReader(t, newTestApp(t))
	r.toggleTools(sectionDAV)
	job := r.startTool()
	session := r.session
	defer func() { r.session = session }()
	r.session = nil
	job.post(true, func(*readerTools) { t.Fatal("result applied after detaching book") })
	r.session = session
	r.a.refreshReaderTools(sectionAI)
	if job.ctx.Err() != nil {
		t.Fatal("assistant change interrupted sync")
	}
	r.a.refreshReaderTools(sectionDAV)
	if job.ctx.Err() == nil {
		t.Fatal("changed sync connection still active")
	}
	job.post(true, func(*readerTools) { t.Fatal("result applied after reconnecting") })
}
