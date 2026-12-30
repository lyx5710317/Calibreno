//go:build lite

package app

import (
	"github.com/egoist/mygo/ui"

	"dalibre/internal/settings"
)

// Notes still use the save guard. No prompts, threads, or background model
// requests are retained in a Lite reader.
type assistantState struct{ focusQuestion bool }
type readerHistory struct{}

func (*bookReader) openModelConfig()    {}
func (*bookReader) releaseBook()        {}
func (*bookReader) recheckBookIfReady() {}

func (r *bookReader) switchPanel(panel settingsSection) {
	r.closeTools()
	r.tools.panel = panel
}
func (*bookReader) backInAssistant() bool                               { return false }
func (*bookReader) needsDraftDecision(bool) bool                        { return false }
func (*bookReader) discardAndClose()                                    {}
func (*bookReader) collapseAssistant()                                  {}
func (*bookReader) stopAssistant()                                      {}
func (*readerTools) stopAssistant()                                     {}
func (*bookReader) askSelection(uint64)                                 {}
func (*bookReader) assistantPanel(*ui.Context, settings.ReadingService) {}
func (*bookReader) regenerateSummary()                                  {}

func (*bookReader) bookTabActive() bool  { return false }
func (*bookReader) canOpenBookTab() bool { return false }
func (*bookReader) selectDialogTab(bool) {}
