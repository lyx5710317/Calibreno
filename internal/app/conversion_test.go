package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/bookconvert"
	"dalibre/internal/calibre"
	"dalibre/internal/edition"
	"dalibre/internal/taskhistory"
)

func TestDesktopConversionBookMenu(t *testing.T) {
	if !bookconvert.Supported() {
		t.Skip("desktop conversion uses the Windows x64 runtime")
	}
	a := newTestApp(t)
	a.conversionHome = t.TempDir()
	a.conversionEngine = mockConversionEngine(t)
	tt := ui.NewTester(a.View, 1440, 900)
	tt.Frame()
	if err := tt.RightClick("Dune"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.ConversionTitle()); err != nil {
		t.Fatalf("open conversion: %v (menu %q)", err, tt.Menu())
	}
	tt.Frame()
	if s := a.conversion; s == nil || !s.form.open || s.form.title != "Dune" || s.form.selectedSource() != "EPUB" {
		t.Fatalf("unexpected conversion state: %+v", s)
	}
	if !tt.HasText(locales.ConversionLocal()) || !tt.HasText(locales.ConversionTargetFormat()) {
		t.Fatal("missing conversion entry or output control")
	}
	shot(t, tt, "conversion-book")
}

func conversionTestEngine(t *testing.T) bookconvert.Engine {
	t.Helper()
	root := os.Getenv("CALIBRENO_TEST_CONVERSION_RUNTIME")
	if edition.Lite || root == "" || !bookconvert.Supported() {
		t.Skip("requires CALIBRENO_TEST_CONVERSION_RUNTIME on Windows x64")
	}
	return bookconvert.Engine{Directory: root, KindleCache: t.TempDir()}
}

func TestDesktopConversionAddsLibraryFormat(t *testing.T) {
	engine := conversionTestEngine(t)
	a := newTestApp(t)
	a.conversionHome, a.conversionEngine = t.TempDir(), engine
	file := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(file, []byte("天地玄黄。吾輩は猫である。"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := a.lib.AddBook(calibre.NewBook{File: file, Metadata: calibre.Metadata{Title: "Conversion source"}})
	if err != nil {
		t.Fatal(err)
	}
	a.reload(nil)
	a.openBookConversion(a.byID[id], "")
	tt := ui.NewTester(a.View, 1440, 900)
	tt.Frame()
	if err := tt.Click(locales.ConversionSubmit()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	b, err := a.lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(b.Formats, "EPUB") || !slices.Contains(b.Formats, "TXT") || a.busy != "" {
		t.Fatalf("converted book: %v, busy %q", b.Formats, a.busy)
	}
}

func TestDesktopPDFConversionReviewAndResume(t *testing.T) {
	engine := conversionTestEngine(t)
	a := newTestApp(t)
	a.conversionHome, a.conversionEngine = t.TempDir(), engine
	source := samplePDF(t, t.TempDir(), "test", "First page conversion text")
	a.openLocalConversion(source)
	tt := ui.NewTester(a.View, 1440, 900)
	tt.Frame()
	shot(t, tt, "conversion-pdf-options")
	if err := tt.Click(locales.ConversionPreviewPages()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	s := a.conversion
	if !s.pdf.open || s.pdf.preview == nil || !strings.Contains(s.pdf.record.Text, "First page conversion text") {
		t.Fatalf("unexpected page review: %+v", s.pdf)
	}
	shot(t, tt, "conversion-pdf-review")
	if err := tt.Click(locales.ConversionPDFBack()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !s.form.open || !s.form.reviewAvailable {
		t.Fatal("could not return to the conversion form")
	}
	output := filepath.Join(t.TempDir(), "result.epub")
	a.startConversion(s, "EPUB", output, nil)
	if st, err := os.Stat(output); err != nil || st.Size() == 0 {
		t.Fatalf("could not resume the PDF workspace: %v, form error %q", err, s.form.err)
	}
	reopened := New("")
	reopened.run = func(fn func()) { fn() }
	reopened.conversionHome, reopened.conversionEngine = a.conversionHome, engine
	reopened.openLocalConversion(source)
	if !reopened.conversion.form.reviewAvailable {
		t.Fatal("the saved PDF workspace was not restored on reopening the file")
	}
}

// Files for checking route availability only. Execution tests use the real bundle.
func mockConversionEngine(t *testing.T) bookconvert.Engine {
	t.Helper()
	dir := t.TempDir()
	for _, file := range []string{"engine/main.js", "electron/electron.exe", "kindle-runtime/mobitool.exe"} {
		path := filepath.Join(dir, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("mock"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return bookconvert.Engine{Directory: dir, KindleCache: t.TempDir()}
}

func TestConversionMissingWorkerBlocksRetryAndSubmit(t *testing.T) {
	if !bookconvert.Supported() {
		t.Skip("Windows x64 only")
	}
	a := newTestApp(t)
	a.conversionHome, a.conversionEngine = t.TempDir(), mockConversionEngine(t)
	input := writeTemp(t, "source.txt", "test")
	a.openLocalConversion(input)
	s := a.conversion
	if edition.Lite {
		if s != nil && s.form.open || a.conversionRoutes().Supports("TXT", "EPUB") || !a.conversionRoutes().Supports("EPUB", "AZW3") {
			t.Fatal("unavailable conversion opened in Lite")
		}
		return
	}
	if s == nil || s.form.selectedTarget(s.routes.OutputFormats) != "EPUB" {
		t.Fatal("TXT route missing")
	}
	job := taskhistory.Job{Kind: taskhistory.KindConversion, Library: taskhistory.LocalScope}
	item := taskhistory.Item{Activity: &taskhistory.Activity{}, SourceFormat: "TXT", Format: "EPUB", State: taskhistory.Failed}
	if !a.canRetryActivity(job, item) {
		t.Fatal("available route missing from history")
	}
	if err := os.Remove(filepath.Join(a.conversionEngine.Directory, "engine", "main.js")); err != nil {
		t.Fatal(err)
	}
	a.startConversion(s, "EPUB", filepath.Join(t.TempDir(), "x.epub"), nil)
	if s.form.err == "" || s.running || s.taskID != "" || a.canRetryActivity(job, item) {
		t.Fatal("missing worker accepted for retry or execution")
	}
	if !a.conversionEnabled() || a.conversionRoutes().Supports("TXT", "EPUB") || !a.conversionRoutes().Supports("EPUB", "AZW3") {
		t.Fatal("standalone Kindle conversion should remain available")
	}
	if src := sourceForWeRead([]string{"MOBI", "TXT", "PDF"}, a.conversionRoutes()); src != "" {
		t.Fatalf("unavailable WeRead source %s", src)
	}
	item.SourceFormat, item.Format = "EPUB", "AZW3"
	if !a.canRetryActivity(job, item) {
		t.Fatal("independent Kindle route unavailable for retry")
	}
	a.conversionHome = ""
	if a.conversionEnabled() || a.canRetryActivity(job, item) {
		t.Fatal("desktop conversion requires storage")
	}
}
