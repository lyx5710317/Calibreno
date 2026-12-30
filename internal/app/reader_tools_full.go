//go:build !lite

package app

import "github.com/egoist/mygo"

func (r *bookReader) collapseAssistant() {
	r.tools.more, r.tools.thinking = false, false
	r.tools.panel = 0
	r.tools.collapsed = true
	r.tools.showPrompts, r.tools.showScope, r.tools.showModes = false, false, false
	if r.tools.cancel == nil {
		r.tools.dismissRequest()
	}
}

func (r *bookReader) switchPanel(panel settingsSection) {
	t := &r.tools
	if panel == sectionAI {
		r.unreadReply = false
	}
	if panel == sectionAI && t.collapsed {
		t.panel, t.collapsed = sectionAI, false
		t.focusQuestion = true
		return
	}
	if t.panel == sectionAI || t.collapsed {
		if panel == sectionDAV {
			t.stopAssistant()
		}
		if t.cancel == nil {
			t.dismissRequest()
		}
		t.showPrompts, t.showScope, t.showModes = false, false, false
		t.more, t.thinking = false, false
		saved := *t
		saved.panel, saved.collapsed = sectionAI, false
		r.parked = &saved
		*t = readerTools{generation: saved.generation + 1}
	} else {
		r.closeTools()
	}
	t.panel = panel
	if panel == sectionAI {
		if r.parked != nil {
			*t = *r.parked
			r.parked = nil
		} else {
			t.resetAssistant()
			t.keep = true
			t.inBook = r.supportsAttachedBook() && !r.history.selecting
			if r.history.desiredMode != nil {
				t.inBook = *r.history.desiredMode
			}
			if !r.history.selecting {
				r.resumeDialog(true)
			}
		}
		t.focusQuestion = true
	}
}

func (r *bookReader) backInAssistant() bool {
	t := &r.tools
	switch {
	case t.more || t.thinking:
		t.more, t.thinking = false, false
	case t.confirmFile.Reference != "" && t.cancel == nil:
		t.confirmFile.Reference = ""
		t.replacing = false
	case t.cloudPanel && t.cancel == nil:
		r.clearCloudActions()
	case t.layout != nil:
		t.layout = nil
	case t.showModes:
		t.showModes = false
	case t.showScope || t.showPrompts:
		t.showScope, t.showPrompts = false, false
	case t.confirmNew:
		t.confirmNew = false
	case t.panel == sectionAI && (t.removing != "" || r.history.renaming != ""):
		t.removing, r.history.renaming = "", ""
	case t.shelf != "" && t.cancel == nil:
		t.shelf, t.entries, t.message = "", nil, ""
	case t.pending != nil && t.cancel == nil:
		t.dismissRequest()
		t.focusQuestion = true
	case t.lookup.open && t.cancel == nil:
		t.lookup.open, t.lookup.whole = false, false
		t.focusQuestion = true

	default:
		return false
	}
	return true
}

func (r *bookReader) needsDraftDecision(quit bool) bool {
	if r.closed || r.closing || r.win == nil {
		return false
	}
	t := r.assistantTools()
	if len(r.drafts) == 0 && !t.hasDraft() {
		return false
	}
	r.askDiscard, r.quitAfterDiscard = true, quit
	if r.win.IsMinimized() {
		r.win.Restore()
	}
	r.win.Show()
	r.win.Focus()
	r.win.Invalidate()
	return true
}

func (r *bookReader) discardAndClose() {
	r.drafts = nil
	t := r.assistantTools()
	t.question = ""
	t.clearMaterial()
	if r.win == nil {
		return
	}
	if r.quitAfterDiscard {
		mygo.App.Quit()
	} else {
		r.win.Close()
	}
}
