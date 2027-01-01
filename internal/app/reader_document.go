//go:build !lite

package app

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingservice"
	"dalibre/internal/readingstate"
	"dalibre/internal/settings"
)

func (r *bookReader) supportsBookService() bool {
	conf := r.a.connection(sectionAI)
	ep, err := readingservice.New(conf.Endpoint, conf.Local)
	if !conf.Enabled || err != nil {
		return false
	}
	client, err := readingai.New(ep, "", conf.Model)
	return err == nil && client.SupportsBookFiles()
}

func (r *bookReader) supportsAttachedBook() bool {
	format := r.positionKey().Format
	return (format == "epub" || format == "mobi") && r.file.Size <= readingai.MaxBookBytes && r.supportsBookService()
}

func (r *bookReader) bookAvailable() bool {
	return r.history.document != nil && r.history.linkedKey == r.positionKey() && r.history.linkedService == r.a.connection(sectionAI) && r.history.document.Available()
}

// Window lifetime and provider retention are independent.
func (r *bookReader) releaseBook() {
	r.history.document = nil
	r.history.account = ""
	r.history.link = readingstate.Upload{}
	r.history.linkedKey = readingstate.Key{}
	r.history.linkedService = settings.ReadingService{}
	r.history.checkFailed = false
	a := r.assistantTools()
	r.history.recheckBook = a.inBook && !r.closing && !r.closed
	a.checking, a.more, a.thinking, a.cloudPanel, a.replacing = false, false, false, false, false
	a.confirmFile = readingstate.Upload{}
	a.cloudFiles = nil
	for i := range r.drafts {
		r.drafts[i].resumeTab = false
	}
}

// A connection change invalidates the previous handle. Wait for any local
// save to finish before checking the new account, even behind the notes tab.
// Never replace the current thread or authorize a fresh upload here.
func (r *bookReader) recheckBookIfReady() {
	if !r.history.recheckBook {
		return
	}
	t := r.assistantTools()
	if t.saving || t.cancel != nil {
		return
	}
	r.history.recheckBook = false
	if t.inBook && !t.bad {
		r.resumeDialog(false)
	}
}

func (r *bookReader) clearCloudActions() {
	t := &r.tools
	t.more, t.thinking, t.cloudPanel, t.replacing = false, false, false, false
	t.cloudFiles = nil
	t.confirmFile = readingstate.Upload{}
}

func (a serviceAccess) bookClient() (*readingai.Client, error) {
	ep, key, err := a.credentials()
	if err != nil {
		return nil, err
	}
	c, err := readingai.New(ep, key, a.config.Model)
	if err != nil || !c.SupportsBookFiles() || key == "" {
		return nil, readingai.ErrInput
	}
	return c, nil
}

// Entering the sidebar may read local history and check a known file.
// This path has no book bytes, upload or completion request.
func (r *bookReader) resumeDialog(restore bool) {
	t := r.assistantTools()
	if r.closed || r.closing || r.session == nil || !r.supportsAttachedBook() || t.cancel != nil || r.history.selecting {
		return
	}
	store, access, book := r.a.readers.store, r.a.access(sectionAI), t.inBook
	job := r.startFor(t)
	t.checking = true
	r.a.run(func() {
		ctx, stop := context.WithTimeout(job.ctx, 12*time.Second)
		defer stop()
		c, err := access.bookClient()
		if err != nil {
			job.post(true, func(a *readerTools) {
				a.checking = false
				if book && r.history.link.Reference != "" {
					r.history.checkFailed = true
					a.bad, a.message = true, readingError(err)
				}
			})
			return
		}
		account := c.BookAccount()
		var item readingstate.Item
		var th assistantThread
		if restore {
			saved, raw, e := store.LastDialog(ctx, job.sessionKey, account, book)
			if e == nil && saved.ID != "" {
				if decoded, ok := decodeThread(raw); ok && (decoded.Version == documentThreadVersion) == book {
					item, th = saved, decoded
				}
			}
		}
		var u readingstate.Upload
		var file *readingai.BookFile
		if book {
			var files []readingstate.Upload
			files, err = store.ListUploads(ctx, account, &job.sessionKey)
			if err == nil && len(files) > 0 {
				u = files[0]
				file, err = c.OpenBookReference(u.Reference)
				if err == nil {
					err = file.Check(ctx)
					if errors.Is(err, readingai.ErrBookUnavailable) {
						err = store.ForgetUpload(ctx, u)
						u = readingstate.Upload{}
						file = nil
					}
				}
			}
		}
		job.post(true, func(a *readerTools) {
			a.checking = false
			if access.config != r.a.connection(sectionAI) || a.inBook != book {
				return
			}
			r.history.account = account
			if item.ID != "" && a.item.ID == "" && len(a.thread.Turns) == 0 && !a.hasDraft() {
				a.item, a.thread, a.bound = item, th, job.sessionKey
				a.setSources(th.Turns[len(th.Turns)-1])
				a.scroll.Y = math.MaxFloat32
			}
			if !book {
				return
			}
			r.history.link = u
			r.history.document = nil
			r.history.checkFailed = err != nil
			if err != nil {
				a.message, a.bad = locales.ReadingBookExpired(), true
				return
			}
			if file != nil {
				r.history.document, r.history.linkedKey, r.history.linkedService = file, job.sessionKey, access.config
				a.focusQuestion = true
			}
		})
	})
}

// Changing modes is a new thread. Drafts are independent snapshots, never
// holders of a provider file ID or an implicit re-upload permission.
func (r *bookReader) chooseBookMode(book bool) {
	t := &r.tools
	if r.closing || r.closed || t.panel != sectionAI || t.inBook == book || t.cancel != nil || t.pending != nil || t.confirmNew || book && !r.supportsAttachedBook() {
		return
	}
	before := len(r.drafts)
	r.parkDraft()
	if len(r.drafts) > before {
		r.drafts[before].resumeTab = true
	}
	r.clearCloudActions()
	t.resetAssistant()
	t.inBook, t.focusQuestion = book, !book
	t.access = readingai.TemplateAccess{}
	if !r.history.selecting {
		for i := len(r.drafts) - 1; i >= 0; i-- {
			d := &r.drafts[i]
			if d.inBook == book && d.resumeTab && (d.bound == (readingstate.Key{}) || d.bound == r.positionKey()) {
				r.restoreDraft(i)
				return
			}
		}
	}
	r.resumeDialog(true)
}

// Explicit first grant, or confirmed replacement of an existing file.
func (r *bookReader) authorizeBook() { r.uploadBook(readingstate.Upload{}) }

func (r *bookReader) uploadBook(previous readingstate.Upload) {
	t := &r.tools
	replace := previous.Reference != ""
	if r.closed || r.closing || r.session == nil || t.panel != sectionAI || !t.inBook || t.cancel != nil || t.confirmNew || t.pending != nil || t.shelf != "" || !r.supportsAttachedBook() || !replace && (r.bookAvailable() || r.history.checkFailed) || replace && previous != r.history.link {
		return
	}
	session, access, store := r.session, r.a.access(sectionAI), r.a.readers.store
	title := r.book.Title
	r.clearCloudActions()
	job := r.startTool()
	r.a.run(func() {
		ctx, stop := context.WithTimeout(job.ctx, 100*time.Second)
		defer stop()
		c, err := access.bookClient()
		var uploaded *readingai.BookFile
		var u readingstate.Upload
		var cleanupFailed bool
		if err == nil {
			account := c.BookAccount()
			var known []readingstate.Upload
			known, err = store.ListUploads(ctx, account, &job.sessionKey)
			// A previous upload may have finished after its UI was closed.
			if err == nil && !replace && len(known) > 0 {
				job.post(true, func(a *readerTools) {
					if a.inBook && access.config == r.a.connection(sectionAI) {
						r.resumeDialog(false)
					}
				})
				return
			}
			if err == nil && replace && (len(known) == 0 || known[0].Reference != previous.Reference || previous.Account != account) {
				err = readingai.ErrBookUnavailable
			}
			if err == nil {
				var data []byte
				data, err = session.Snapshot(ctx, readingai.MaxBookBytes)
				if err == nil {
					uploaded, err = c.UploadBook(ctx, job.sessionKey.Format, data)
				}
			}
			if err == nil {
				u = readingstate.Upload{Account: account, Reference: uploaded.Reference(), Title: title}
				u, err = store.RecordUpload(ctx, job.sessionKey, u)
				if err != nil {
					clean, cancel := context.WithTimeout(context.Background(), 18*time.Second)
					defer cancel()
					if uploaded.Close(clean) != nil {
						_ = uploaded.Close(clean)
					}
				} else if replace {
					cleanupFailed = removeUpload(ctx, c, store, previous) != nil
				}
			}
		}
		job.post(true, func(a *readerTools) {
			if access.config != r.a.connection(sectionAI) || !a.inBook {
				return
			}
			if err != nil {
				a.message, a.bad = locales.ReadingBookFailed(), true
				if errors.Is(err, readingai.ErrBookUnavailable) {
					r.history.checkFailed = true
					a.message = locales.ReadingBookExpired()
				}
				return
			}
			r.history.document, r.history.linkedKey, r.history.linkedService = uploaded, job.sessionKey, access.config
			r.history.account, r.history.link, r.history.checkFailed = u.Account, u, false
			a.bound, a.focusQuestion = job.sessionKey, true
			a.material = assistantMaterial{Scope: readingai.Document}
			a.mode = readingai.Ask
			if cleanupFailed {
				a.message, a.bad = locales.ReadingCloudCleanup(), true
			}
		})
	})
}

func removeUpload(ctx context.Context, c *readingai.Client, store *readingstate.Store, u readingstate.Upload) error {
	if c.BookAccount() != u.Account {
		return readingai.ErrBookUnavailable
	}
	file, err := c.OpenBookReference(u.Reference)
	if err != nil {
		return err
	}
	if err = file.Close(ctx); err != nil {
		if !errors.Is(err, readingservice.Status(400)) {
			return err
		}
		// A previous delete may have completed without its response.
		check, e := c.OpenBookReference(u.Reference)
		if e != nil || !errors.Is(check.Check(ctx), readingai.ErrBookUnavailable) {
			return err
		}
	}
	return store.ForgetUpload(ctx, u)
}

func (r *bookReader) listCloud() {
	t := &r.tools
	if t.cancel != nil || !r.supportsBookService() {
		return
	}
	r.clearCloudActions()
	t.cloudPanel = true
	access, store := r.a.access(sectionAI), r.a.readers.store
	job := r.startTool()
	r.a.run(func() {
		c, err := access.bookClient()
		var files []readingstate.Upload
		if err == nil {
			files, err = store.ListUploads(job.ctx, c.BookAccount(), nil)
		}
		job.post(true, func(a *readerTools) {
			if err != nil {
				a.message, a.bad = readingError(err), true
				return
			}
			a.cloudFiles = files
		})
	})
}

func (r *bookReader) deleteUpload() {
	t := &r.tools
	u := t.confirmFile
	if t.cancel != nil || u.Reference == "" || t.replacing || t.panel != sectionAI || !r.supportsBookService() {
		return
	}
	access, store := r.a.access(sectionAI), r.a.readers.store
	job := r.startTool()
	r.a.run(func() {
		ctx, stop := context.WithTimeout(job.ctx, 20*time.Second)
		defer stop()
		c, e := access.bookClient()
		if e == nil {
			e = removeUpload(ctx, c, store, u)
		}
		job.post(true, func(a *readerTools) {
			if e != nil {
				a.message, a.bad = locales.ReadingCloudFailed(), true
				return
			}
			a.confirmFile = readingstate.Upload{}
			for _, w := range r.a.readers.windows {
				if w.history.link.Account == u.Account && w.history.link.Reference == u.Reference {
					w.history.document = nil
					w.history.link = readingstate.Upload{}
					w.history.checkFailed = false
					if w.win != nil {
						w.win.Invalidate()
					}
				}
			}
			a.message, a.bad = locales.ReadingCloudDeleted(), false
			if a.cloudPanel {
				a.cloudFiles = slices.DeleteFunc(a.cloudFiles, func(f readingstate.Upload) bool { return f.Reference == u.Reference })
			}
		})
	})
}

func (r *bookReader) documentPrompt(id string) string {
	switch id {
	case "chapter", "foreshadow", "annotate":
		draft := bookPrompt(id, r.documentChapter())
		if utf8.RuneCountInString(draft) <= readingai.MaxQuestion {
			return draft
		}
	}
	return bookPrompt(id, "")
}

// The uploaded file has no reader position. Use visible titles only, and
// leave the editable chapter placeholder when the TOC cannot identify one.
func (r *bookReader) documentChapter() string {
	return chapterPath(r.state.TOC, r.state.ActiveHref)
}

func bookPrompt(id, chapter string) string {
	switch id {
	case "timeline":
		return locales.ReadingBookPromptTimeline()
	case "reviewLast":
		return locales.ReadingBookPromptReview()
	case "report":
		return locales.ReadingBookPromptReport()
	case "book":
		return locales.ReadingBookPromptWhole()
	case "people":
		return locales.ReadingBookPromptPeople()
	case "roles":
		return locales.ReadingBookPromptRoles()
	}
	var prompt string
	switch id {
	case "chapter":
		prompt = locales.ReadingBookPromptChapter()
	case "foreshadow":
		prompt = locales.ReadingBookPromptClue()
	case "annotate":
		prompt = locales.ReadingBookPromptMark()
	default:
		return ""
	}
	chapter = strings.TrimSpace(chapter)
	if chapter == "" {
		chapter = "【" + locales.ReadingBookChapter() + "】"
	}
	return locales.ReadingBookChapter() + " · " + chapter + "\n" + prompt
}

func (r *bookReader) bookTabActive() bool  { return r.assistantTools().inBook }
func (r *bookReader) canOpenBookTab() bool { return r.supportsAttachedBook() || r.bookTabActive() }
func (r *bookReader) selectDialogTab(book bool) {
	if book && !r.canOpenBookTab() {
		return
	}
	r.history.desiredMode = &book
	defer func() { r.history.desiredMode = nil }()
	r.selectTab(sectionAI)
	if r.tools.panel == sectionAI {
		if r.tools.checking && r.tools.inBook != book {
			r.tools.stopAssistant()
		}
		if r.tools.inBook != book {
			r.chooseBookMode(book)
		} else if r.tools.cancel == nil {
			r.clearCloudActions()
			r.tools.shelf = ""
		}
	}
}
