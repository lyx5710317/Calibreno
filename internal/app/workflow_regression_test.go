package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dalibre/internal/calibre"
	"dalibre/internal/readerhost"
	"dalibre/internal/taskhistory"
)

// Use on-disk settings and stores so closing and reopening exercises startup
// and recovery. Never attach platform watchers or use the system keychain.
func openWorkflowApp(t *testing.T, profile, library string) *App {
	t.Helper()
	a := New(profile)
	a.run = func(f func()) { f() }
	a.trash, a.covers.thumbs, a.secrets = nil, nil, memorySecrets{}
	t.Cleanup(func() { closeWorkflowApp(a) })
	if library == "" {
		library = a.settings.Library
	}
	a.openLibrary(library)
	if a.lib == nil {
		t.Fatalf("opening %q: %s", library, msgText(a.loadErrDetail))
	}
	return a
}

func closeWorkflowApp(a *App) {
	if a.lib == nil {
		return
	}
	a.ShutdownConversion()
	for _, r := range a.readers.windows {
		r.onClosed()
	}
	a.ShutdownReader()
	a.batchStore.Close()
	a.taskHistory.Close()
	a.ShutdownAIMemory()
	a.lib.Close()
	a.lib = nil
}

func TestConversionWorkflowTransferAndRestart(t *testing.T) {
	engine := conversionTestEngine(t)
	profile := filepath.Join(t.TempDir(), "settings.json")
	a := openWorkflowApp(t, profile, workflowLibrary(t))
	a.conversionEngine = engine
	source := writeTemp(t, "山海.txt", "第一章 清晨\n\n清晨在河边读书。\n\n第二章 夜晚\n\n灯火照亮了河面。")
	digest, _, err := calibre.FileFingerprint(source)
	if err != nil {
		t.Fatal(err)
	}
	a.importFiles([]string{source})
	a.page = pageLibrary
	if len(a.books) != 1 {
		t.Fatal("TXT import failed")
	}
	b := a.books[0]
	a.openBookConversion(b, "")
	if a.conversion == nil {
		t.Fatal("conversion dialog missing")
	}
	a.startConversion(a.conversion, "EPUB", "", nil)
	epub, err := activityFormatPath(a.lib, a.byID[b.ID], "EPUB")
	if err != nil {
		t.Fatal("conversion failed", err, a.conversion.form.err)
	}
	converted, _, err := calibre.FileFingerprint(epub)
	if err != nil {
		t.Fatal(err)
	}
	// Hide the higher priority TXT so the device receives the conversion.
	a.removeFormat(b.ID, "TXT")
	root := fakeKindle(t, true)
	device := plugIn(t, a, root)
	a.sendToReader(device, []int64{b.ID, b.ID})
	sent := device.Books()
	if len(sent) != 1 || sent[0].UUID != b.UUID || !strings.EqualFold(filepath.Ext(sent[0].LPath), ".epub") {
		t.Fatalf("unexpected transfer: %+v", sent)
	}
	received := filepath.Join(root, sent[0].LPath)
	verifyWorkflowFile(t, received, converted)
	device.Close()
	closeWorkflowApp(a)

	a = openWorkflowApp(t, profile, "")
	a.openRecycleBin()
	if len(a.bin.entries) != 1 || a.bin.entries[0].Format != "TXT" {
		t.Fatal("missing recoverable source format")
	}
	a.changeBin([]string{a.bin.entries[0].Key}, false)
	current := a.byID[b.ID]
	if current == nil || current.UUID != b.UUID || len(current.Formats) != 2 {
		t.Fatal("source and converted format did not survive restart")
	}
	restored, err := activityFormatPath(a.lib, current, "TXT")
	if err != nil {
		t.Fatal(err)
	}
	verifyWorkflowFile(t, source, digest)
	verifyWorkflowFile(t, restored, digest)
	verifyWorkflowFile(t, epub, converted)
	verifyWorkflowFile(t, received, converted)
	jobs, err := a.taskHistory.List(a.batchKey)
	if err != nil || len(jobs) != 2 {
		t.Fatalf("lost task history: %+v %v", jobs, err)
	}
	want := map[string]taskhistory.State{"kindle_usb": taskhistory.Written, taskhistory.KindConversion: taskhistory.Confirmed}
	for _, job := range jobs {
		if len(job.Items) != 1 || job.Items[0].State != want[job.Kind] || job.Items[0].BookUUID != b.UUID {
			t.Fatalf("unexpected task after restart: %+v", job)
		}
		delete(want, job.Kind)
	}
}

func TestWorkflowPluginUndoProtectsLaterFiles(t *testing.T) {
	for _, format := range []string{"EPUB", "ORIGINAL_EPUB"} {
		t.Run(format, func(t *testing.T) {
			a := fileTypeApp(t)
			id := bookID(t, a, "Dune")
			a.runPlugin(a.pluginByName("Upper"), []int64{id})
			if got := fileOf(t, a, "Dune", "EPUB"); got != "processed:x" {
				t.Fatal("plugin not applied", got)
			}
			path, err := activityFormatPath(a.lib, a.byID[id], format)
			if err != nil {
				t.Fatal(err)
			}
			// Change bytes without touching last_modified, like a file editor.
			if err := os.WriteFile(path, []byte("outside edit"), 0600); err != nil {
				t.Fatal(err)
			}
			a.toasts[len(a.toasts)-1].onAction()
			if got, err := os.ReadFile(path); err != nil || string(got) != "outside edit" {
				t.Fatalf("undo overwrote %s: %q, %v", format, got, err)
			}
			if format == "ORIGINAL_EPUB" && fileOf(t, a, "Dune", "EPUB") != "processed:x" {
				t.Fatal("partial undo after the retained original changed")
			}
		})
	}
}

func workflowLibrary(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "书库")
	lib, err := calibre.Create(root)
	if err != nil {
		t.Fatal(err)
	}
	lib.Close()
	return root
}

func verifyWorkflowFile(t *testing.T, path, digest string) {
	t.Helper()
	if got, _, err := calibre.FileFingerprint(path); err != nil || got != digest {
		t.Fatalf("file changed at %s: %v, digest %s", path, err, got)
	}
}

func TestLibraryWorkflowAcrossRestarts(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile", "settings.json")
	root := workflowLibrary(t)
	source := sampleEPUB(t, t.TempDir(), importSample{title: "江边", author: "作者甲", language: "zh"})
	digest, _, err := calibre.FileFingerprint(source)
	if err != nil {
		t.Fatal(err)
	}
	a := openWorkflowApp(t, profile, root)
	a.settings.ReaderFontSize = 125
	a.saveSettings()
	a.importFiles([]string{source})
	if len(a.books) != 1 || a.batch.active == nil || a.batch.active.Summary().Added != 1 {
		t.Fatal("first import did not add one book")
	}
	first := a.books[0]
	a.importFiles([]string{source})
	if len(a.books) != 1 || a.batch.active.Summary().Duplicates != 1 {
		t.Fatalf("repeat import: %+v", a.batch.active.Summary())
	}
	a.openEditor(first)
	a.edit.title, a.edit.comments = "江边（修订）", "第一段\n\n第二段"
	a.edit.tags = []string{"游记"}
	a.saveEditor(0)
	if a.editOpen || a.byID[first.ID].Title != "江边（修订）" {
		t.Fatal("edit failed", a.edit.err)
	}
	a.removeBooks([]int64{first.ID})
	if len(a.books) != 0 {
		t.Fatal("book still visible after moving to recycle bin")
	}
	closeWorkflowApp(a)

	a = openWorkflowApp(t, profile, "")
	a.openRecycleBin()
	if len(a.bin.entries) != 1 || a.bin.entries[0].UUID != first.UUID {
		t.Fatalf("missing recycle entry: %+v", a.bin.entries)
	}
	a.changeBin([]string{a.bin.entries[0].Key}, false)
	if len(a.bin.entries) != 0 || len(a.books) != 1 {
		t.Fatal("failed to restore", a.bin.issue)
	}
	closeWorkflowApp(a)
	a = openWorkflowApp(t, profile, "")
	b := a.byID[first.ID]
	if b == nil || b.UUID != first.UUID || b.Title != "江边（修订）" || len(b.Tags) != 1 || b.Tags[0] != "游记" || a.settings.ReaderFontSize != 125 {
		t.Fatalf("book or settings lost: %+v", b)
	}
	d, err := a.lib.Details(b)
	if err != nil || d.Comments != "<p>第一段</p>\n<p>第二段</p>" || len(d.Files) != 1 {
		t.Fatalf("details lost: %+v %v", d, err)
	}
	verifyWorkflowFile(t, source, digest)
	verifyWorkflowFile(t, d.Files[0].Path, digest)
}

// Simulate another application writing the same book while the user reviews it.
func externalWorkflowEdit(t *testing.T, a *App, id int64) {
	t.Helper()
	other, err := calibre.Open(a.lib.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	b, err := other.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	d, err := other.Details(b)
	if err != nil {
		t.Fatal(err)
	}
	m := b.Metadata(d)
	m.Publisher = "外部修订版"
	if err := other.UpdateMetadataChecked(b, m); err != nil {
		t.Fatal(err)
	}
}

func TestStaleMetadataCannotOverwriteNewerWork(t *testing.T) {
	for _, step := range []string{"editor", "plugin-review", "plugin-undo"} {
		t.Run(step, func(t *testing.T) {
			a := actionsApp(t)
			id := bookID(t, a, "Dune")
			switch step {
			case "editor":
				a.openEditor(a.byID[id])
				a.edit.title = "未提交的草稿"
				externalWorkflowEdit(t, a, id)
				a.saveEditor(0)
				if !a.editOpen || a.edit.err == "" || a.edit.title != "未提交的草稿" {
					t.Error("conflict did not retain draft and show error")
				}
			case "plugin-review":
				p := a.pluginByName("Find Duplicates")
				a.runAction(p, p.Manifest.Action("tag"), []int64{id, bookID(t, a, "Piranesi")})
				if a.act.review == nil {
					t.Fatal("missing plugin review")
				}
				externalWorkflowEdit(t, a, id)
				a.applyChangeReview()
				if a.byID[bookID(t, a, "Piranesi")].Publisher != "Ace" {
					t.Error("conflict also blocked the unaffected book")
				}
			case "plugin-undo":
				p := a.pluginByName("Tidy")
				a.runAction(p, p.Manifest.Action("shout"), []int64{id})
				if a.byID[id].Title != "DUNE" || len(a.toasts) == 0 {
					t.Fatal("plugin did not run")
				}
				externalWorkflowEdit(t, a, id)
				a.toasts[len(a.toasts)-1].onAction()
			}
			saved, err := a.lib.Book(id)
			if err != nil || saved.Publisher != "外部修订版" {
				t.Fatalf("overwrote newer publisher: %+v, %v", saved, err)
			}
		})
	}
}

func TestWorkflowLateReviewCannotEnterAnotherLibrary(t *testing.T) {
	a := actionsApp(t)
	p := a.pluginByName("Find Duplicates")
	var pending []func()
	a.post = func(f func()) { pending = append(pending, f) }
	a.runAction(p, p.Manifest.Action("tag"), []int64{bookID(t, a, "Dune"), bookID(t, a, "Piranesi")})
	if len(pending) == 0 {
		t.Fatal("expected plugin completion")
	}
	a.post = func(f func()) { f() }
	next := workflowLibrary(t)
	a.openLibrary(next)
	for _, apply := range pending {
		apply()
	}
	if a.lib.Root != next || a.act.review != nil || a.busy != "" || len(a.books) != 0 {
		t.Fatal("late plugin response followed the user into another library")
	}
}

// Open the actual library copy and use its content fingerprint. Only the
// native WebView calls are simulated, including the user's selected passage.
func workflowReader(t *testing.T, a *App, b *calibre.Book) *bookReader {
	t.Helper()
	path, err := activityFormatPath(a.lib, b, "EPUB")
	if err != nil {
		t.Fatal(err)
	}
	key := readerKey{library: a.batchKey, bookID: b.ID, format: "EPUB"}
	s, err := readerhost.Open(t.Context(), readerhost.Source{
		Library: key.library, BookID: b.ID, Format: key.format, Path: path,
	}, nil, a.readers.store)
	if err != nil {
		t.Fatal(err)
	}
	r := &bookReader{a: a, book: b, key: key, session: s, format: key.format,
		state: readerViewState{Status: readerReady, Progress: new(0.32)},
		evaluate: func(ctx context.Context, script string) (any, error) {
			switch {
			case strings.Contains(script, ".passage(false,0)"):
				return `{"chapter":"第一章","text":"calibreno acceptance sample","locator":"epubcfi(/6/2)","part":0,"parts":1}`, nil
			case strings.Contains(script, ".checkpoint()"), strings.Contains(script, ".syncPosition("):
				return true, nil
			case strings.Contains(script, ".locations("):
				return `[{},{"section":1}]`, nil
			}
			return nil, fmt.Errorf("unexpected reader call %q", script)
		}}
	a.readers.windows[key] = r
	return r
}
