package app

import "testing"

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
