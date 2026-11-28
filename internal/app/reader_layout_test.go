package app

import (
	"path/filepath"
	"testing"

	"dalibre/internal/settings"
)

func TestReaderLayoutPreferencesRespectBookAndWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	a := New(path)
	t.Cleanup(a.ShutdownReader)
	start := readerViewState{
		Status: readerReady, FontSize: 100, PageMode: "single",
		WritingMode: "original", CanSetWritingMode: true,
	}
	first := &bookReader{
		a: a, key: readerKey{library: "one", bookID: 42, format: "EPUB"}, state: start,
	}
	second := &bookReader{
		a: a, key: readerKey{library: "two", bookID: 42, format: "EPUB"}, state: start,
	}
	updated := start
	updated.FontSize, updated.PageMode, updated.WritingMode = 120, "double", "vertical"
	first.rememberLayout(updated)
	first.state = updated
	second.rememberLayout(second.state)

	saved := settings.Load(path)
	if saved.ReaderFontSize != 120 || saved.ReaderPageMode != "double" {
		t.Errorf("global preferences = %d, %s", saved.ReaderFontSize, saved.ReaderPageMode)
	}
	if saved.ReaderWritingModes[first.key.writingPreferenceKey()] != "vertical" ||
		saved.ReaderWritingModes[second.key.writingPreferenceKey()] != "" {
		t.Errorf("writing mode leaked across books: %v", saved.ReaderWritingModes)
	}

	updated.WritingMode = "original"
	first.rememberLayout(updated)
	if saved := settings.Load(path); len(saved.ReaderWritingModes) != 0 {
		t.Errorf("original layout should clear the book override: %v", saved.ReaderWritingModes)
	}
}
