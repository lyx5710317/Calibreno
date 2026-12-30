package app

import (
	"context"
	"fmt"
	"testing"

	"github.com/egoist/mygo/i18n"

	"dalibre/internal/calibre"
	"dalibre/internal/readerhost"
)

func serviceReader(t *testing.T, a *App) *bookReader {
	t.Helper()
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	store := a.readers.store
	s, err := readerhost.Open(t.Context(), readerhost.Source{Library: "library", BookID: 9, Format: "EPUB", Path: writeTemp(t, "reading.epub", "test-book")}, nil, store)
	if err != nil {
		t.Fatal(err)
	}
	r := &bookReader{a: a, book: &calibre.Book{Title: "阅读样书", UUID: "book-uuid"}, session: s, format: "EPUB", commands: make(chan string, 4),
		state: readerViewState{Status: readerReady, FontSize: 100, PageMode: "single", Progress: new(0.32)},
		evaluate: func(ctx context.Context, script string) (any, error) {
			switch script {
			case "globalThis.calibrenoReader?.passage(false,0)":
				return `{"chapter":"第一章","text":"银行行长在看书。","locator":"epubcfi(/6/2)","part":0,"parts":1}`, nil
			case "globalThis.calibrenoReader?.checkpoint()":
				return true, nil
			}
			return nil, fmt.Errorf("unexpected reader call")
		}}
	a.readers.windows[r.key] = r
	t.Cleanup(func() { r.onClosed(); a.ShutdownReader() })
	return r
}
