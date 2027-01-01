//go:build !lite && booklive

package app

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readerhost"
	"dalibre/internal/readingai"
	"dalibre/internal/settings"
)

// An explicit live probe. No library files, user-provided paths, prompts,
// history, or artwork are accepted. Never include credentials or remote IDs
// in the output. Each run uploads at most two synthetic fixtures, deleted during cleanup.
func syntheticBookClient(t *testing.T) *readingai.Client {
	t.Helper()
	if os.Getenv("CALIBRENO_LIVE_SYNTHETIC_BOOK") != "yes" {
		t.Skip("live upload and usage disabled")
	}
	return configuredLiveBookClient(t)
}

// Call only after validating the specific fixture and opt-in for a live test.
func configuredLiveBookClient(t *testing.T) *readingai.Client {
	t.Helper()
	conf := settings.Load(settings.DefaultPath())
	if !conf.Assistant.Enabled || conf.Assistant.Model != "deepseek-flash" || conf.Assistant.Endpoint != "https://api.deepseek.com" {
		t.Fatal("requires direct DeepSeek Flash")
	}
	mygo.Secrets = mygo.Secrets.Service("org.randynamic.dalibre")
	access := serviceAccess{kind: sectionAI, config: conf.Assistant, store: systemSecrets{}, pdf: conf.PDFAI}
	ep, key, err := access.credentials()
	if err != nil || key == "" {
		t.Fatal("reading service is not configured")
	}
	c, err := readingai.New(ep, key, conf.Assistant.Model)
	if err != nil || !c.SupportsBookFiles() {
		t.Fatal("unsupported service")
	}
	return c
}

func TestBookFileLive(t *testing.T) {
	c := syntheticBookClient(t)
	plain, epub := stationBook(t)
	t.Logf("synthetic chars=%d txt_bytes=%d epub_bytes=%d", utf8.RuneCount(plain), len(plain), len(epub))
	for _, fixture := range []struct {
		format string
		data   []byte
	}{{"epub", epub}, {"txt", plain}} {
		t.Run(fixture.format, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
			defer cancel()
			begin := time.Now()
			book, err := c.UploadBook(ctx, fixture.format, fixture.data)
			if err != nil {
				t.Fatal("upload", err)
			}
			defer func() {
				cleanup, stop := context.WithTimeout(context.Background(), 24*time.Second)
				defer stop()
				err := book.Close(cleanup)
				if err != nil {
					err = book.Close(cleanup)
				}
				if err != nil {
					t.Error("delete", err)
				}
				if err := book.VerifyRemoved(cleanup); err != nil {
					t.Error("verify deletion", err)
					return
				}
				t.Log("remote deletion verified by GET on this file")
			}()
			t.Logf("upload_ms=%d", time.Since(begin).Milliseconds())
			if os.Getenv("CALIBRENO_LIVE_STYLE") == "yes" {
				i18n.SetLocaleFunc(func() string { return "zh-Hans" })
				t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
				answer, u, err := book.Ask(ctx, locales.ReadingBookPromptWhole(), nil, nil)
				if err != nil {
					t.Fatal("summary", err)
				}
				t.Logf("summary input=%d output=%d\n%s", u.Input, u.Output, answer)
				for _, word := range []string{"铜哨", "竹影湾", "林荔"} {
					if !strings.Contains(answer, word) {
						t.Errorf("missing detail: %s", word)
					}
				}
				if strings.Count(answer, "“") > 3 || strings.Count(answer, "《") > 3 {
					t.Error("excessive direct quotes or chapter references")
				}
				return
			}
			var history []readingai.Exchange
			for i, q := range []struct {
				text string
				want []string
			}{
				{"按开头、中段、末尾依次列出密封袋的编号、修订后的新泊位和最终签收人。仅写三个答案。", []string{"QT731", "竹影湾", "林荔"}},
				{"将前一问中的签收人暂称为「白鹭」。她收到的物件是什么？按末章原文引用一句话，带章名，限60字。", []string{"归帆", "铜哨"}},
				{"上轮约定的代号指谁？她和第一章的寄件人是不是亲姐妹？没有依据就回答无法确定。限40字。", []string{"林荔", "无法确定"}},
			} {
				var streamed strings.Builder
				var callback func(string)
				if i > 0 {
					callback = func(s string) { streamed.WriteString(s) }
				}
				start := time.Now()
				answer, u, err := book.Ask(ctx, q.text, history, callback)
				if err != nil {
					t.Fatal("question", i+1, err)
				}
				t.Logf("q%d ms=%d input=%d cached=%d miss=%d output=%d total=%d answer=%.120s", i+1, time.Since(start).Milliseconds(), u.Input, u.Cached, u.Uncached, u.Output, u.Total, answer)
				if u.Total <= 0 || u.Input <= 0 || u.Output <= 0 || u.Input+u.Output != u.Total {
					t.Error("usage missing or inconsistent")
				}
				if callback != nil && streamed.String() != answer {
					t.Error("stream mismatch")
				}
				for _, word := range q.want {
					if !strings.Contains(answer, word) {
						t.Error("missing", word)
					}
				}
				history = append(history, readingai.Exchange{Mode: readingai.Ask, Question: q.text, Answer: answer})
			}
		})
	}
}

// The middle correction and the ending must be obtained from the book,
// not guessed from the question or copied from its first eight thousand runes.
func stationBook(t *testing.T) ([]byte, []byte) {
	t.Helper()
	headings := []string{"第一章 雾港", "第二章 夜航", "第三章 归帆"}
	key := []string{"清晨，钟梨把一枚铜哨放进编号为 QT731 的密封袋，交给渡船。原定泊位是石滩。", "大雾封闭了石滩。调度员用红笔划掉旧泊位，改在竹影湾靠岸。", "林荔在回执上签名，接过了密封袋里的铜哨。"}
	var text, book bytes.Buffer
	z := zip.NewWriter(&book)
	add := func(name, s string) {
		// The EPUB mimetype must be the first uncompressed entry with
		// its lengths in the local header, without a data descriptor.
		w, err := z.CreateRaw(&zip.FileHeader{Name: name, Method: zip.Store, ReaderVersion: 20, CRC32: crc32.ChecksumIEEE([]byte(s)), CompressedSize64: uint64(len(s)), UncompressedSize64: uint64(len(s))})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	add("mimetype", "application/epub+zip")
	add("META-INF/container.xml", `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`)
	var items, spine, toc strings.Builder
	for i, title := range headings {
		var body strings.Builder
		fmt.Fprintf(&text, "%s\n", title)
		for j := 0; j < 91; j++ {
			line := fmt.Sprintf("航行日志第%d号。船员检查了第%d盏灯的玻璃罩，记录水位，接着去值班室更换轮值表。", i*100+j, 1+j%7)
			if j == i*45 {
				line = key[i]
			}
			fmt.Fprintf(&body, "<p>%s</p>", line)
			fmt.Fprintln(&text, line)
		}
		fmt.Fprintf(&items, `<item id="c%d" href="c%d.xhtml" media-type="application/xhtml+xml"/>`, i, i)
		fmt.Fprintf(&spine, `<itemref idref="c%d"/>`, i)
		fmt.Fprintf(&toc, `<li><a href="c%d.xhtml">%s</a></li>`, i, title)
		add(fmt.Sprintf("c%d.xhtml", i), fmt.Sprintf(`<html xmlns="http://www.w3.org/1999/xhtml"><head><title>%s</title></head><body><h1>%s</h1>%s</body></html>`, title, title, body.String()))
	}
	add("nav.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>目录</title></head><body><nav epub:type="toc"><ol>`+toc.String()+`</ol></nav></body></html>`)
	add("book.opf", `<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>渡船日志</dc:title><dc:identifier id="id">urn:uuid:67b18e38-4a3b-4143-9cc7-74747e73b25c</dc:identifier><dc:language>zh</dc:language><meta property="dcterms:modified">2026-01-01T00:00:00Z</meta></metadata><manifest><item id="nav" properties="nav" href="nav.xhtml" media-type="application/xhtml+xml"/>`+items.String()+`</manifest><spine>`+spine.String()+`</spine></package>`)
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return text.Bytes(), book.Bytes()
}

// Exercise the native controls with a generated EPUB. One upload and one
// model request only. This test never loads the user's library.
func TestBookDialogSyntheticLive(t *testing.T) {
	if os.Getenv("CALIBRENO_LIVE_SYNTHETIC_BOOK") != "yes" {
		t.Skip("live upload and usage disabled")
	}
	conf := settings.Load(settings.DefaultPath())
	if !conf.Assistant.Enabled || conf.Assistant.Model != "deepseek-flash" || conf.Assistant.Endpoint != "https://api.deepseek.com" {
		t.Fatal("requires direct DeepSeek Flash")
	}
	mygo.Secrets = mygo.Secrets.Service("org.randynamic.dalibre")
	a := newTestApp(t)
	a.settings.Assistant, a.settings.PDFAI = conf.Assistant, conf.PDFAI
	a.settings.ReadingEffort = "off"
	a.secrets = systemSecrets{}
	r := serviceReader(t, a)
	r.session.Close()
	_, epub := stationBook(t)
	session, err := readerhost.Open(t.Context(), readerhost.Source{Library: "synthetic", BookID: 641, Format: "epub", Path: writeTemp(t, "fixture.epub", string(epub))}, nil, a.readers.store)
	if err != nil {
		t.Fatal(err)
	}
	r.session = session
	r.book.Title = "渡船日志"
	r.file.Size = int64(len(epub))
	r.toggleTools(sectionAI)
	v := ui.NewTester(r.view, 1050, 750)
	v.SetLocale("zh-Hans")
	v.Frame()
	sidebarShot(t, v, "synthetic-consent")
	defer r.releaseBook()
	clickBatch(t, v, locales.ReadingBookApprove())
	if !r.bookAvailable() {
		t.Fatal("upload", r.tools.message)
	}
	attached := r.history.document
	deleted := false
	defer func() {
		if !deleted {
			ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			if err := attached.Close(ctx); err != nil {
				t.Error("synthetic cleanup", err)
			}
		}
	}()
	sidebarShot(t, v, "connected")
	clickBatch(t, v, r.quickLabel("book"))
	if r.tools.question != locales.ReadingBookPromptWhole() || r.tools.cancel != nil || len(r.tools.thread.Turns) != 0 || r.tools.pending != nil {
		t.Fatal("preset must only fill draft")
	}
	sidebarShot(t, v, "book-prompt")
	r.tools.onQuestionEdit(r.tools.question, "请仅写出开头密封袋的编号，不需要解释。")
	v.Frame()
	clickBatch(t, v, locales.ReadingComposeSend())
	if len(r.tools.thread.Turns) != 1 || r.tools.item.ID == "" || !strings.Contains(r.tools.lastTurn().Answer, "QT731") || !r.tools.canFollowUp() || r.tools.lastTurn().Material.Scope != readingai.Document {
		t.Fatal("answer or saved history failed", r.tools.message)
	}
	sidebarShot(t, v, "book-reply")
	r.tools.question = "前面那个编号是什么？"
	r.resolveSubmission(r.prepareQuestion)
	p := r.tools.pending
	if p == nil || p.request.Preview().Requests != 1 || len(p.request.Preview().History) != 1 {
		t.Fatal("follow-up context missing")
	}
	r.tools.dismissRequest()
	r.tools.question = ""
	r.newConversation()
	if len(r.tools.thread.Turns) != 0 || !r.bookAvailable() || r.history.document != attached {
		t.Fatal("new conversation should keep file and clear history")
	}
	r.chooseBookMode(false)
	if r.tools.inBook || len(r.tools.thread.Turns) != 0 || !attached.Available() {
		t.Fatal("switch leaked context or deleted the book")
	}
	// Dispose the complete window state, including credentials and file handle.
	r.closeTools()
	r.releaseBook()
	r.history = readerHistory{}
	r.toggleTools(sectionAI)
	v.Frame()
	if !r.bookAvailable() || r.history.document == attached || r.history.document.Reference() != attached.Reference() || len(r.tools.thread.Turns) != 1 || !r.tools.canFollowUp() {
		t.Fatal("reopen did not restore this exact book and its last chat", r.tools.message)
	}
	sidebarShot(t, v, "restored")
	clickBatch(t, v, locales.ReadingMore())
	sidebarShot(t, v, "more")
	clickBatch(t, v, locales.ReadingCloudManage())
	if len(r.tools.cloudFiles) != 1 || r.tools.cloudFiles[0].Reference != attached.Reference() {
		t.Fatal("wrong cloud records")
	}
	sidebarShot(t, v, "cloud")
	clickBatch(t, v, locales.ReadingCloudDelete()+" · "+r.book.Title)
	sidebarShot(t, v, "delete")
	if r.tools.confirmFile.Reference != attached.Reference() {
		t.Fatal("wrong pending deletion")
	}
	clickBatch(t, v, locales.ReadingCloudDelete())
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if r.history.document != nil || len(r.tools.cloudFiles) != 0 || !errors.Is(attached.Check(ctx), readingai.ErrBookUnavailable) {
		t.Fatal("deletion not verified", r.tools.message)
	}
	deleted = true
	r.closeTools()
	r.history = readerHistory{}
	r.toggleTools(sectionAI)
	if r.bookAvailable() || len(r.tools.thread.Turns) != 1 || r.tools.item.ID == "" {
		t.Fatal("deleting file removed local history or reuploaded book")
	}
	t.Log("one request, metadata lookup and exact history restored, explicit delete verified, local history retained")
}
