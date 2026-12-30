//go:build !lite

package app

import (
	"context"
	"errors"
	"maps"
	"path/filepath"

	"dalibre/internal/aimemory"
)

type aiMemoryView struct {
	libraryID string
	epoch     uint64 // invalidates reads and edits when switching libraries
	load      uint64 // keeps the latest list request for this library
	entries   []aimemory.Entry
	loading   bool
	busy      bool
	err       error
	draft     *aiMemoryDraft
	deleting  string
}

type aiMemoryDraft struct {
	id     string
	kind   aimemory.Kind
	text   string
	reveal bool
}

func (a *App) aiMemoryScope() string {
	if a.lib == nil || a.loading {
		return ""
	}
	return a.libID
}

func (a *App) aiMemoryLibraryName() string {
	if a.aiMemoryScope() == "" {
		return ""
	}
	return filepath.Base(a.lib.Root)
}

func (a *App) aiMemoryAccess(libraryID string) bool {
	return libraryID != "" && a.settings.AIMemoryLibraries[libraryID]
}

// Grant changes are applied in the UI and published atomically for MCP calls.
func (a *App) syncAIMemoryAccess() {
	id := a.aiMemoryScope()
	on := a.aiMemoryAccess(id)
	if on {
		a.aiMemoryGrant.Store(&id)
	} else {
		a.aiMemoryGrant.Store(nil)
	}
	if st := a.mcpSrv; st != nil && st.mcp != nil {
		st.mcp.SetAIMemoryEnabled(on)
	}
}

func (a *App) setAIMemoryAccess(on bool) {
	id := a.aiMemoryScope()
	if id == "" || a.aiMemoryAccess(id) == on {
		return
	}
	previous := a.settings.AIMemoryLibraries
	libraries := maps.Clone(previous)
	if on {
		if libraries == nil {
			libraries = map[string]bool{}
		}
		libraries[id] = true
	} else {
		delete(libraries, id)
	}
	a.settings.AIMemoryLibraries = libraries
	if !on {
		a.syncAIMemoryAccess()
	}
	if err := a.settings.Save(); err != nil {
		if on {
			a.settings.AIMemoryLibraries = previous
		}
		a.toastError(err)
		return
	}
	if on {
		a.syncAIMemoryAccess()
	}
}

func (a *App) syncAIMemoryLibrary() {
	a.syncAIMemoryAccess()
	if a.resetAIMemoryView() && a.settingsOpen && a.section == sectionAIMemory {
		a.reloadAIMemory()
	}
}

func (a *App) resetAIMemoryView() bool {
	view, id := &a.aiMemoryView, a.aiMemoryScope()
	if view.libraryID == id {
		return false
	}
	*view = aiMemoryView{libraryID: id, epoch: view.epoch + 1}
	return true
}

func (a *App) reloadAIMemory() {
	a.resetAIMemoryView()
	v := &a.aiMemoryView
	if v.libraryID == "" {
		return
	}
	v.loading = true
	v.load++
	id, epoch, load := v.libraryID, v.epoch, v.load
	a.run(func() {
		entries, err := a.aiMemory.List(context.Background(), id)
		a.post(func() {
			if v.epoch != epoch || v.load != load {
				return
			}
			v.entries, v.loading = entries, false
			if err != nil || !v.busy {
				v.err = err
			}
		})
	})
}

func (a *App) openAIMemoryEditor(entry *aimemory.Entry) {
	v := &a.aiMemoryView
	if v.busy || a.aiMemoryScope() == "" {
		return
	}
	v.draft = &aiMemoryDraft{kind: aimemory.Preference, reveal: true}
	if entry != nil {
		v.draft = &aiMemoryDraft{id: entry.ID, kind: entry.Kind, text: entry.Text, reveal: true}
	}
	v.err, v.deleting = nil, ""
}

func (a *App) saveAIMemoryDraft() {
	draft := a.aiMemoryView.draft
	if draft == nil {
		return
	}
	d := *draft
	a.changeAIMemory(func(ctx context.Context, libraryID string) error {
		if d.id == "" {
			_, err := a.aiMemory.Add(ctx, libraryID, d.kind, d.text, aimemory.Manual)
			return err
		}
		_, err := a.aiMemory.Update(ctx, libraryID, d.id, d.kind, d.text, false)
		return err
	})
}

func (a *App) confirmAIMemory(entry aimemory.Entry) {
	a.changeAIMemory(func(ctx context.Context, libraryID string) error {
		_, err := a.aiMemory.Update(ctx, libraryID, entry.ID, entry.Kind, entry.Text, true)
		return err
	})
}

func (a *App) deleteAIMemory(id string) {
	a.changeAIMemory(func(ctx context.Context, libraryID string) error {
		return a.aiMemory.Delete(ctx, libraryID, id)
	})
}

func (a *App) changeAIMemory(change func(context.Context, string) error) {
	v := &a.aiMemoryView
	id := a.aiMemoryScope()
	if id == "" || id != v.libraryID || v.busy {
		return
	}
	v.busy, v.err = true, nil
	epoch := v.epoch
	a.run(func() {
		err := change(context.Background(), id)
		a.post(func() {
			if v.epoch != epoch {
				return
			}
			v.busy, v.err = false, err
			if err == nil {
				v.draft, v.deleting = nil, ""
				a.reloadAIMemory()
			}
		})
	})
}

func (a *App) ShutdownAIMemory() {
	a.aiMemoryGrant.Store(nil)
	_ = a.aiMemory.Close()
}

func (h mcpHost) hasAIMemoryAccess(libraryID string) bool {
	id := h.a.aiMemoryGrant.Load()
	return id != nil && *id == libraryID
}

func (h mcpHost) SearchAIMemory(ctx context.Context, libraryID, query string, kind aimemory.Kind, limit int) ([]aimemory.Entry, error) {
	if !h.hasAIMemoryAccess(libraryID) {
		return nil, errors.New("AI memory access is off for this library")
	}
	return h.a.aiMemory.Search(ctx, libraryID, query, kind, limit)
}

func (h mcpHost) ProposeAIMemory(ctx context.Context, libraryID string, kind aimemory.Kind, text string) (aimemory.Entry, error) {
	if !h.hasAIMemoryAccess(libraryID) {
		return aimemory.Entry{}, errors.New("AI memory access is off for this library")
	}
	entry, err := h.a.aiMemory.Add(ctx, libraryID, kind, text, aimemory.Agent)
	if err == nil {
		h.a.post(func() {
			if h.a.settingsOpen && h.a.section == sectionAIMemory && h.a.aiMemoryScope() == libraryID {
				h.a.reloadAIMemory()
			}
		})
	}
	return entry, err
}
