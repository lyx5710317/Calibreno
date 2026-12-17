package opds

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"dalibre/internal/calibre"
	"dalibre/internal/plugin"
)

func TestEntryResultKeepsOPDSBookStatusSeparateFromBookMetadata(t *testing.T) {
	const feed = `<feed xmlns="http://www.w3.org/2005/Atom" xml:lang="zh-Hans">
 <entry>
  <id>urn:example:book:1</id><title>Le Petit Prince</title>
  <author><name>Antoine de Saint-Exupéry</name></author>
  <category term="read" scheme="urn:example:category" label="原版"/>
  <category term="reading"/>
  <category term="unknown" scheme="urn:calibreno:book-status" label="未知状态"/>
  <category term="read" scheme="urn:calibreno:book-status" label="已读"/>
  <link rel="http://opds-spec.org/acquisition" type="application/epub+zip" href="/book.epub"/>
 </entry>
</feed>`
	f, err := Parse(strings.NewReader(feed), "https://example.test/opds")
	if err != nil || len(f.Entries) != 1 {
		t.Fatalf("feed = %+v, error = %v", f, err)
	}
	r, ok := EntryResult(f.Entries[0])
	if !ok || r.BookStatus != "read" || !slices.Equal(r.Tags, []string{"原版", "reading"}) ||
		r.Title != "Le Petit Prince" || !slices.Equal(r.Authors, []string{"Antoine de Saint-Exupéry"}) {
		t.Fatalf("unexpected source metadata: %+v", r)
	}
	var fromScript plugin.Result
	if err := json.Unmarshal([]byte(`{"bookStatus":"archived","BookStatus":"reading"}`), &fromScript); err != nil || fromScript.BookStatus != "" {
		t.Fatalf("script could set OPDS book status: %+v, %v", fromScript, err)
	}
}

func TestFormatOfDisambiguatesOnlyCompatibleLinks(t *testing.T) {
	for _, tc := range []struct {
		name, mediaType, url, title, want string
	}{
		{"native AZW", "application/vnd.amazon.ebook", "/opds/book/7/azw", "AZW", "AZW"},
		{"legacy native AZW3", "application/vnd.amazon.ebook", "/lan/books/book/7/azw3", "AZW3", "AZW3"},
		{"standard AZW filename", "application/x-amazon-ebook", "/files/title.AZW?token=123", "", "AZW"},
		{"ambiguous arbitrary path", "application/vnd.amazon.ebook", "/files/azw", "AZW", "AZW3"},
		{"ambiguous invalid native book ID", "application/vnd.amazon.ebook", "/opds/book/word/azw", "AZW", "AZW3"},
		{"ambiguous query is ignored", "application/vnd.amazon.ebook", "/files?name=title.azw", "", "AZW3"},
		{"explicit MIME wins", "application/x-mobi8-ebook", "/files/title.azw", "", "AZW3"},
		{"arbitrary incompatible Amazon suffix", "application/vnd.amazon.ebook", "/files/title.azw.backup", "", "AZW3"},
		{"native generic ODT", "application/octet-stream", "/opds/book/7/odt", "ODT", "ODT"},
		{"arbitrary title", "application/octet-stream", "/download/7/odt", "ODT", ""},
		{"native route title mismatch", "application/octet-stream", "/opds/book/7/odt", "TXT", ""},
		{"native route invalid format", "application/octet-stream", "/opds/book/7/exe", "EXE", ""},
		{"explicit DOCX MIME", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "/download/9", "", "DOCX"},
		{"DOCX extension fallback", "application/octet-stream", "/files/title.docx", "", "DOCX"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatOf(Link{Type: tc.mediaType, Href: "https://example.test" + tc.url, Title: tc.title}); got != tc.want {
				t.Errorf("format = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOPDSDownloadsEachFormatWithItsOwnExtension(t *testing.T) {
	files := []string{"epub", "azw", "azw3", "docx", "odt"}
	inputs := t.TempDir()
	lib, err := calibre.Create(filepath.Join(t.TempDir(), "Library"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lib.Close() })
	for _, ext := range files {
		if err := os.WriteFile(filepath.Join(inputs, "sample."+ext), []byte("file body for "+ext), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	id, err := lib.AddBook(calibre.NewBook{
		File:     filepath.Join(inputs, "sample.epub"),
		Metadata: calibre.Metadata{Title: "测试书", Authors: []string{"编者"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range files[1:] {
		if err := lib.AddFormat(id, filepath.Join(inputs, "sample."+ext)); err != nil {
			t.Fatal(err)
		}
	}
	book, err := lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.SetBookStatus(book, calibre.BookStatusRead); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(&Server{Library: func() *calibre.Library { return lib }, Prefix: "/custom/sharing"})
	t.Cleanup(srv.Close)
	root := srv.URL + "/custom/sharing"
	src := plugin.NewNative(&plugin.Manifest{
		ID: "opds:test", Permissions: plugin.Permissions{Hosts: []string{"*"}, LocalNetwork: true},
	}, &Source{Root: root}, plugin.Options{})
	ctx := context.Background()
	page, err := src.List(ctx, plugin.Query{Collection: root + "/all"})
	if err != nil || len(page.Items) != 1 || len(page.Items[0].Formats) != len(files) {
		t.Fatalf("download formats missing: %+v, %v", page, err)
	}
	r := page.Items[0]
	if r.BookStatus != string(calibre.BookStatusRead) || len(r.Tags) != 0 {
		t.Errorf("book status did not round-trip as a separate field: %+v", r)
	}
	downloadDir := t.TempDir()
	for _, ext := range files {
		path, err := src.Download(ctx, r, strings.ToUpper(ext), downloadDir, nil)
		if err != nil {
			t.Fatalf("%s download: %v", ext, err)
		}
		if filepath.Ext(path) != "."+ext {
			t.Errorf("%s downloaded as %q", ext, path)
		}
		body, err := os.ReadFile(path)
		if err != nil || string(body) != "file body for "+ext {
			t.Errorf("%s contains %q, %v", path, body, err)
		}
	}
}
