//go:build !lite

package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/bookbackup"
	"dalibre/internal/calibre"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingsync"
	"dalibre/internal/settings"
)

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
	r.prepareQuestion()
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
	r.prepareQuestion()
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
	r.prepareQuestion()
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
	// The book backup and the progress channel must not restore local
	// annotations or conversations into another profile.
	r.state.Locator = pos.Locator
	r.toggleBookmark()
	r.toggleTools(sectionAI)
	r.readPassage(false, 0)
	r.tools.addReply(readingai.Preview{Mode: readingai.Explain}, readingai.Answer{
		Text: "仅保存在本机 [1]", Context: []readingai.Fragment{r.tools.source.Fragment},
	})
	r.saveAssistantItem(readingstate.Conversation)
	r.saveAnswer(r.tools.thread.Turns[0])
	if len(r.bookmarks.items) != 1 || len(r.notes.items) != 1 || r.tools.item.ID == "" {
		t.Fatal("missing private reading data before backup")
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
	for _, kind := range []readingstate.ItemKind{readingstate.Conversation, readingstate.Note} {
		if rows, err := a.readers.store.ListItems(t.Context(), r.positionKey(), kind); err != nil || len(rows) != 0 {
			t.Fatal("unexpected restored local data", kind, err)
		}
	}
	if marks, err := a.readers.store.Bookmarks(t.Context(), r.positionKey()); err != nil || len(marks) != 0 {
		t.Fatal("unexpected restored bookmarks", err)
	}
}
