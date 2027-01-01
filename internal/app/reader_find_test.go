package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
)

const findReply = `{"total":2,"hits":[{"section":1,"chapter":"上卷","text":"树","range":"epubcfi(/6/2!/4/2,/1:0,/1:1)","locator":"epubcfi(/6/2!/4/2/1:0)"},{"section":2,"chapter":"下卷","text":"樹","range":"epubcfi(/6/4!/4/2,/1:0,/1:1)","locator":"epubcfi(/6/4!/4/2/1:0)"}]}`

func TestReaderFindPanelAndShortcuts(t *testing.T) {
	a := newTestApp(t)
	r := serviceReader(t, a)
	r.evaluate = func(_ context.Context, script string) (any, error) {
		if !strings.Contains(script, "?.findInBook(") {
			t.Fatal(script)
		}
		return findReply, nil
	}
	tt := ui.NewTester(r.view, 1024, 720)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !r.find.active || !r.showContents || !tt.HasText(locales.ReaderFindVariants()) {
		t.Fatal(tt.Texts())
	}
	r.find.query = "树"
	r.requestFind(0, 0)
	tt.Frame()
	if r.find.page.Total != 2 || !tt.HasText("上卷") || !tt.HasText("下卷") {
		t.Fatal(r.find.problem, tt.Texts())
	}
	shot(t, tt, "find-local")
	if len(r.commands) != 0 {
		t.Fatal("typing navigated")
	}
	r.stepFind(1)
	if len(r.commands) != 1 {
		t.Fatal("missing navigation")
	}
	if cmd := <-r.commands; !strings.Contains(cmd, "visitFind") || !strings.Contains(cmd, "树") {
		t.Fatal(cmd)
	}
	r.stepFind(-1)
	if len(r.commands) != 1 {
		t.Fatal("missing navigation")
	}
	if cmd := <-r.commands; !strings.Contains(cmd, "樹") {
		t.Fatal(cmd)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if r.find.active || r.showContents {
		t.Fatal("did not restore hidden contents")
	}
	r.state.FixedLayout = true
	r.openFind()
	if r.find.active {
		t.Fatal("fixed-layout find unavailable")
	}
}
func TestReaderFindRejectsInvalidRangesAndLateResults(t *testing.T) {
	for _, raw := range []string{"", `{}`, `null`, strings.Replace(findReply, "epubcfi", "bad", 1), strings.Replace(findReply, "2,", "3,", 1)} {
		if _, err := decodeFindPage(raw, 0); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	a := newTestApp(t)
	r := serviceReader(t, a)
	var post []func()
	a.post = func(fn func()) { post = append(post, fn) }
	r.evaluate = func(context.Context, string) (any, error) { return findReply, nil }
	r.openFind()
	r.find.query = "树"
	r.requestFind(0, 1)
	r.closeFind()
	for _, fn := range post {
		fn()
	}
	if len(r.commands) != 0 || r.find.active || r.find.page.Total != 0 {
		t.Fatal("stale search navigated")
	}
}

func TestRecentBooksSidebarAndBackupControls(t *testing.T) {
	a := newTestApp(t)
	defer a.ShutdownReader()
	b := a.books[0]
	store := a.readers.store
	k := readingstate.Key{Library: a.readingLibrary(), BookID: b.ID, Format: "EPUB", Fingerprint: "one"}
	if err := store.Save(k, readingstate.Position{Fraction: .541}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordOpen(t.Context(), k, time.Now()); err != nil {
		t.Fatal(err)
	}
	a.loadReadingShelf()
	a.readers.recent.expanded = true
	tt := ui.NewTester(a.View, 1180, 760)
	tt.Frame()
	if !tt.HasText(locales.ReaderRecent()) || !tt.HasText("54%") {
		t.Fatal(tt.Texts())
	}
	shot(t, tt, "recent-books")
	a.openSettings(sectionLibrary)
	tt.Frame()
	if !tt.HasText(locales.ReaderArchiveExport()) || !tt.HasText(locales.ReaderArchiveImport()) {
		t.Fatal(tt.Texts())
	}
	shot(t, tt, "reading-archive")
	a.clearReadingShelf()
	if len(a.readers.recent.rows) != 0 {
		t.Fatal("recent books not cleared")
	}
	if p, ok, err := store.Load(k); err != nil || !ok || p.Fraction != .541 {
		t.Fatal(p, ok, err)
	}
}
