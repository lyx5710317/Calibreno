package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
	"dalibre/internal/settings"
)

func checkDivider(t *testing.T, v *ui.Tester, x float32) ui.Rect {
	t.Helper()
	b, ok := v.Find(locales.ReadingResizeSidebar())
	if !ok || b.X != x || b.Y < 55 || b.W < 6 || b.H < 300 {
		t.Fatalf("divider want x=%g, got %+v visible=%v", x, b, ok)
	}
	next, ok := v.Find(locales.ReaderNextPage())
	if !ok || next.X+next.W > x || next.X+next.W < x-30 {
		t.Fatalf("footer does not track divider: %+v", next)
	}
	return b
}

func dragDivider(t *testing.T, v *ui.Tester, dx float32) {
	t.Helper()
	b, ok := v.Find(locales.ReadingResizeSidebar())
	if !ok {
		t.Fatal("no divider")
	}
	x, y := b.X+3, b.Y+b.H/2
	v.Move(x, y)
	v.Press(x, y)
	v.Move(x+dx/2, y)
	v.Move(x+dx, y)
	v.Release(x+dx, y)
	v.Frame()
}

func TestReaderDividerDragAndRemember(t *testing.T) {
	a := newTestApp(t)
	path := filepath.Join(t.TempDir(), "preferences.json")
	a.settings = settings.Load(path)
	r := serviceReader(t, a)
	r.toggleTools(sectionNotes)
	v := ui.NewTester(r.view, 1200, 780)
	v.SetLocale("zh-Hans")
	v.Frame()
	b := checkDivider(t, v, 840)
	x, y := b.X+2, b.Y+250
	v.Move(x, y)
	if v.Cursor() != ui.CursorResizeEW {
		t.Fatal("missing horizontal cursor")
	}
	v.Press(x, y)
	v.Move(x-80, y)
	v.Frame()
	checkDivider(t, v, 760)
	if a.settings.ReaderSidebarWidth != 0 {
		t.Fatal("persisted while dragging")
	}
	v.Move(x-120, y)
	v.Release(x-120, y)
	v.Frame()
	checkDivider(t, v, 720)
	if settings.Load(path).ReaderSidebarWidth != 480 {
		t.Fatal("width did not survive reload", a.settings.ReaderSidebarWidth)
	}
	r.selectTab(sectionBookmarks)
	v.Frame()
	checkDivider(t, v, 720)
	r.hideTools()
	v.Frame()
	if _, ok := v.Find(locales.ReadingResizeSidebar()); ok {
		t.Fatal("hidden drag target")
	}
	r.toggleTools(sectionNotes)
	v.SetSize(660, 460)
	v.Frame()
	checkDivider(t, v, 300)
	if a.settings.ReaderSidebarWidth != 480 {
		t.Fatal("narrow window overwrote preference")
	}
	v.SetSize(1200, 780)
	v.Frame()
	checkDivider(t, v, 720)
	dragDivider(t, v, -500)
	checkDivider(t, v, 560)
	dragDivider(t, v, 570)
	b = checkDivider(t, v, 880)
	v.Advance(time.Second)
	v.ClickAt(b.X+3, y)
	v.Advance(60 * time.Millisecond)
	v.ClickAt(b.X+3, y)
	v.Frame()
	checkDivider(t, v, 840)
	if settings.Load(path).ReaderSidebarWidth != 0 {
		t.Fatal("reset did not persist")
	}
	r.toggleTools(sectionDAV)
	v.Frame()
	if _, ok := v.Find(locales.ReadingResizeSidebar()); ok {
		t.Fatal("WebDAV should not use the reading preference")
	}
}

func TestReaderDividerBounds(t *testing.T) {
	for _, tc := range []struct{ width, window, want float32 }{{80, 1280, 320}, {940, 1280, 640}, {490, 660, 360}, {530, 800, 500}, {480, 1300, 480}} {
		if got := clampSidebarWidth(tc.width, tc.window); got != tc.want {
			t.Fatalf("%+v got %v", tc, got)
		}
	}
}

func TestReaderDividerNoteDraft(t *testing.T) {
	r := serviceReader(t, newTestApp(t))
	r.toggleTools(sectionNotes)
	v := ui.NewTester(r.view, 1240, 790)
	v.SetLocale("zh-Hans")
	const draft = "同一句话在两处出现，含义却发生了变化。"
	r.newNote(readingstate.NoteData{Question: "两次出发", Body: draft, Thoughts: "留到下一章再核对。"})
	v.Frame()
	dragDivider(t, v, -160)
	checkDivider(t, v, 720)
	if r.notes.draft == nil || r.notes.draft.data.Body != draft || r.notes.draft.data.Thoughts == "" {
		t.Fatal("resizing discarded a note")
	}
	sidebarShot(t, v, "resize-note", 520)
	dragDivider(t, v, 200)
	checkDivider(t, v, 920)
	if b, ok := v.Find(locales.ReadingCommitNote()); !ok || b.X+b.W > 1240 || b.X < 920 {
		t.Fatal("save clipped", b)
	}
}
