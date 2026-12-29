package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/bookbackup"
	"dalibre/internal/calibre"
	"dalibre/internal/readerhost"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingsync"
	"dalibre/internal/settings"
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
	a.aiMemory.Close()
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

func TestReadingWorkflowInterruptedFollowUpAndIsolation(t *testing.T) {
	var calls atomic.Int32
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch calls.Add(1) {
		case 1:
			io.WriteString(w, `{"choices":[{"message":{"content":"完整答复 [1]"}}]}`)
		case 2:
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"中断片段"}}]}`)
			fmt.Fprintln(w)
		case 3:
			body, _ := io.ReadAll(req.Body)
			if !strings.Contains(string(body), "完整答复") || strings.Contains(string(body), "中断片段") {
				t.Error("incorrect history after restart")
			}
			io.WriteString(w, `{"choices":[{"message":{"content":"继续阅读 [1]"}}]}`)
		default:
			t.Error("unsolicited AI request")
		}
	}))
	defer ai.Close()
	profile := filepath.Join(t.TempDir(), "settings.json")
	root := workflowLibrary(t)
	source := sampleEPUB(t, t.TempDir(), importSample{title: "夜航", author: "作者乙"})
	a := openWorkflowApp(t, profile, root)
	a.importFiles([]string{source})
	a.readers.ai.session = settings.ReadingService{Enabled: true, Local: true, Endpoint: ai.URL + "/v1", Model: "reader"}
	r := workflowReader(t, a, a.books[0])
	key := r.positionKey()
	pos := readingstate.Position{Locator: "epubcfi(/6/2)", Fraction: 0.32}
	if err := a.readers.store.Save(key, pos); err != nil {
		t.Fatal(err)
	}
	r.toggleTools(sectionAI)
	r.readPassage(false, 0)
	r.tools.question = "解释本段"
	r.reviewQuestion()
	r.sendQuestion()
	if r.tools.item.ID == "" || len(r.tools.thread.Turns) != 1 {
		t.Fatal("missing answer", r.tools.message)
	}
	original := r.tools.item
	r.noteFromAnswer(r.tools.thread.Turns[0])
	if r.notes.draft == nil {
		t.Fatal("answer did not create a note draft")
	}
	r.notes.draft.data.Thoughts = "仅保存在本地"
	r.saveNote()
	if len(r.notes.items) != 1 {
		t.Fatal("note not saved", r.tools.message)
	}
	r.tools.question = "继续分析"
	r.reviewQuestion()
	r.sendQuestion()
	if calls.Load() != 2 || !r.tools.bad || r.tools.item != original || len(r.tools.thread.Turns) != 1 {
		t.Fatal("partial reply changed the conversation", r.tools.message)
	}
	closeWorkflowApp(a)

	a = openWorkflowApp(t, profile, "")
	if a.connection(sectionAI).Enabled {
		t.Fatal("session-only connection persisted")
	}
	r = workflowReader(t, a, a.books[0])
	if got, ok, err := a.readers.store.Load(r.positionKey()); err != nil || !ok || got != pos || r.positionKey() != key {
		t.Fatal("lost saved position", got, err)
	}
	r.showNotes()
	if len(r.notes.items) != 1 {
		t.Fatal("missing saved note")
	}
	r.openNote(r.notes.items[0].Item)
	if r.notes.opened == nil || r.notes.opened.data.Thoughts != "仅保存在本地" || r.notes.opened.data.Answer != "完整答复 [1]" {
		t.Fatal("offline note changed")
	}
	r.toggleTools(sectionAI)
	r.browseAssistant(readingstate.Conversation)
	if len(r.tools.entries) != 1 || r.tools.entries[0] != original {
		t.Fatal("missing or duplicated conversation after restart")
	}
	r.openAssistantItem(original)
	if len(r.tools.thread.Turns) != 1 || calls.Load() != 2 {
		t.Fatal("reopening a conversation must stay offline")
	}
	a.readers.ai.session = settings.ReadingService{Enabled: true, Local: true, Endpoint: ai.URL + "/v1", Model: "reader"}
	r.tools.question = "重新分析"
	r.reviewQuestion()
	r.sendQuestion()
	if calls.Load() != 3 || r.tools.item.ID != original.ID || len(r.tools.thread.Turns) != 2 {
		t.Fatal("could not continue the saved conversation", r.tools.message)
	}
	a.openLibrary(workflowLibrary(t))
	a.importFiles([]string{source})
	other := workflowReader(t, a, a.books[0])
	otherKey := other.positionKey()
	if key.BookID != otherKey.BookID || key.Fingerprint != otherKey.Fingerprint || key.Library == otherKey.Library {
		t.Fatal("expected identical bytes and numeric IDs in separate libraries")
	}
	if _, ok, err := a.readers.store.Load(otherKey); err != nil || ok {
		t.Fatal("position crossed library boundary", err)
	}
	for _, kind := range []readingstate.ItemKind{readingstate.Conversation, readingstate.Note} {
		if entries, err := a.readers.store.ListItems(t.Context(), otherKey, kind); err != nil || len(entries) != 0 {
			t.Fatal("reading data crossed library boundary", kind, err)
		}
	}
}

func TestReadingWorkflowBackupRestoreAndSync(t *testing.T) {
	var mu sync.Mutex
	files := map[string]string{}
	server := readingDavServer(t, &mu, files)
	defer server.Close()
	connect := func(a *App) {
		a.readers.dav.session = settings.ReadingService{Enabled: true, Local: true, Account: "user", Endpoint: server.URL + "/books/", Space: "书库"}
		a.readers.dav.sessionSecret = "secret"
		a.settings.ReadingDevice = readingsync.NewID()
	}
	a := openWorkflowApp(t, filepath.Join(t.TempDir(), "settings.json"), workflowLibrary(t))
	connect(a)
	source := sampleEPUB(t, t.TempDir(), importSample{title: "书海", author: "作者丙", isbn: "9787536692930"})
	digest, _, err := calibre.FileFingerprint(source)
	if err != nil {
		t.Fatal(err)
	}
	a.importFiles([]string{source})
	a.page = pageLibrary
	b := a.books[0]
	r := workflowReader(t, a, b)
	pos := readingstate.Position{Locator: "epubcfi(/6/2)", Fraction: 0.32}
	if err := a.readers.store.Save(r.positionKey(), pos); err != nil {
		t.Fatal(err)
	}
	r.toggleTools(sectionDAV)
	r.syncPosition(syncCompare)
	if r.tools.message != locales.ReadingSynced() {
		t.Fatal("upload position", r.tools.message)
	}
	a.openCloud([]int64{b.ID}, false)
	if a.cloud == nil || len(a.cloud.plan) != 1 {
		t.Fatal("backup preparation failed")
	}
	recovery := bookbackup.NewKey()
	a.cloud.key, a.cloud.saved = recovery, true
	a.runCloud(cloudUpload)
	if a.cloud.success == "" || a.cloud.key != "" {
		t.Fatal("backup failed or key retained", a.cloud.message)
	}
	closeWorkflowApp(a)

	// Restore the same book in a second local profile, with no shared DB.
	profile := filepath.Join(t.TempDir(), "settings.json")
	a = openWorkflowApp(t, profile, workflowLibrary(t))
	connect(a)
	a.openCloud(nil, true)
	if a.cloud == nil || !a.cloud.current().Encrypted {
		t.Fatal("no encrypted snapshot")
	}
	a.cloud.key = recovery
	a.runCloud(cloudPreview)
	if a.cloud.preview == nil || len(a.cloud.preview.Selected()) != 1 {
		t.Fatal("invalid restore preview", a.cloud.message)
	}
	a.runCloud(cloudRestore)
	if len(a.books) != 1 || a.books[0].UUID != b.UUID || a.cloud.success == "" {
		t.Fatal("restore failed", a.cloud.message)
	}
	r = workflowReader(t, a, a.books[0])
	path, err := activityFormatPath(a.lib, a.books[0], "EPUB")
	if err != nil {
		t.Fatal(err)
	}
	verifyWorkflowFile(t, source, digest)
	verifyWorkflowFile(t, path, digest)
	key := r.positionKey()
	r.toggleTools(sectionDAV)
	r.syncPosition(syncCompare)
	if r.tools.plan == nil || r.tools.plan.Action != readingsync.Download {
		t.Fatal("restored book failed to match the remote position", r.tools.message)
	}
	if _, ok, err := a.readers.store.Load(key); ok || err != nil {
		t.Fatal("download applied before confirmation", err)
	}
	r.syncPosition(syncRemote)
	if r.tools.message != locales.ReadingSynced() {
		t.Fatal("download failed", r.tools.message)
	}
	closeWorkflowApp(a)
	a = openWorkflowApp(t, profile, "")
	r = workflowReader(t, a, a.books[0])
	if got, ok, err := a.readers.store.Load(r.positionKey()); !ok || err != nil || got != pos {
		t.Fatal("remote position did not survive restart", got, err)
	}
}
