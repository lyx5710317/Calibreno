package app

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/plugin"
)

// TestPinyinPluginRoundTrip runs the distributable in an isolated library.
// A normal Go build does not need the marketplace's npm dependencies.
func TestPinyinPluginRoundTrip(t *testing.T) {
	pkg := os.Getenv("CALIBRENO_PINYIN_PACKAGE")
	if pkg == "" {
		t.Skip("set CALIBRENO_PINYIN_PACKAGE to the built .dalibre-plugin")
	}
	root := t.TempDir()
	m, err := plugin.Install(pkg, root)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "io.github.lyx5710317.calibreno.chinese-pinyin" || len(m.Permissions.Hosts) != 0 {
		t.Fatalf("unexpected package %s or network permission", m.ID)
	}
	dir := filepath.Join(root, m.ID)
	for _, name := range []string{"pinyin-pro", "opencc", "opencc-js", "fflate", "calibreno"} {
		if data, err := os.ReadFile(filepath.Join(dir, "assets", name+"-license.txt")); err != nil || len(data) == 0 {
			t.Fatalf("missing license for %s", name)
		}
	}
	p, err := plugin.Load(dir, plugin.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	a.plugins = append(a.plugins, p)
	id := bookID(t, a, "Dune")
	var original bytes.Buffer
	w := zip.NewWriter(&original)
	for path, body := range map[string]string{
		"mimetype":               "application/epub+zip",
		"META-INF/container.xml": "<container><rootfiles><rootfile full-path='book.opf'/></rootfiles></container>",
		"book.opf":               "<package><manifest><item id='a' href='a.xhtml' media-type='application/xhtml+xml'/></manifest><spine><itemref idref='a'/></spine></package>",
		"a.xhtml":                "<html lang='zh-Hans'><head><title>第一章 银行行长</title></head><body><p>银<i>行</i>行长</p></body></html>",
	} {
		f, err := w.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := a.lib.AddFormat(id, writeTemp(t, "book.epub", original.String())); err != nil {
		t.Fatal(err)
	}
	a.reload(nil)
	view := ui.NewTester(a.View, 1440, 900)
	view.SetLocale("zh-Hans")
	view.Frame()
	cancel := true
	var previewed bool
	a.act.answer = func(f plugin.Form) (map[string]any, error) {
		fa := newFormAsk(p, m.Action("annotate"), f, nil, &formBook{id: id, title: "Dune", author: "Frank Herbert"})
		a.act.form = fa
		defer func() { a.act.form = nil }()
		view.Frame()
		switch f.Fields[0].Key {
		case "mode":
			if cancel {
				shot(t, view, "pinyin-mode")
			}
		case "apply":
			previewed = true
			if !strings.Contains(f.Fields[0].Options[0].Title, "银(yín) 行(háng) 行(háng) 长(zhǎng)") {
				t.Errorf("preview: %v", f.Fields[0].Options)
			}
			shot(t, view, "pinyin-preview")
			if cancel {
				return nil, plugin.ErrCancelled
			}
		default:
			t.Errorf("unexpected form %s", f.Fields[0].Key)
		}
		return fa.answers(), nil
	}
	checkOriginal := func() {
		t.Helper()
		if fileOf(t, a, "Dune", "EPUB") != original.String() || slices.Contains(a.byID[id].Formats, "ORIGINAL_EPUB") {
			t.Fatal("expected the initial book, byte for byte, without an extra format")
		}
	}
	run := func() {
		t.Helper()
		previewed = false
		a.runAction(p, p.Manifest.Action("annotate"), []int64{id})
		view.Frame()
		if !previewed {
			t.Fatalf("missing preview: %v", view.Texts())
		}
	}
	run()
	checkOriginal()
	cancel = false
	view.SetDark(true)
	view.SetScale(1.25)
	run()
	if fileOf(t, a, "Dune", "EPUB") == original.String() || fileOf(t, a, "Dune", "ORIGINAL_EPUB") != original.String() {
		t.Fatal("expected an annotated copy and an unchanged original")
	}
	clickBatch(t, view, locales.CommonUndo())
	checkOriginal()
}
