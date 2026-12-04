package opds

import (
	"crypto/subtle"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"dalibre/internal/calibre"
)

// PageSize is how many books a page of the server's feeds lists.
const PageSize = 30

// Server serves a calibre library as an OPDS 1.2 catalog, for reading
// apps on the network: a navigation feed of ways in, acquisition feeds of
// books, search, covers and the books' files. It only reads the library.
type Server struct {
	// Library is the library to serve, nil while none is open.
	Library func() *calibre.Library
	// Title names the catalog in reading apps.
	Title string
	// Username and Password, when Username is set, are asked for with
	// HTTP Basic authentication.
	Username, Password string
	// Prefix is where the catalog is mounted, "/opds" by default.
	Prefix string
	// Locale is the host language used when the reader has no supported preference.
	Locale func() string

	mu     sync.Mutex
	lib    *calibre.Library
	cached []*calibre.Book
	loaded time.Time
	served map[string]time.Time // readers seen, by address, for the status line
}

func (s *Server) prefix() string {
	if s.Prefix == "" {
		return "/opds"
	}
	return strings.TrimSuffix(s.Prefix, "/")
}

// Readers is how many reading apps (by address) used the catalog in the
// last day.
func (s *Server) Readers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, t := range s.served {
		if time.Since(t) < 24*time.Hour {
			n++
		}
	}
	return n
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	catalog := s.response(r)
	if s.Username != "" {
		u, p, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(u), []byte(s.Username)) != 1 || subtle.ConstantTimeCompare([]byte(p), []byte(s.Password)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Calibreno", charset="UTF-8"`)
			catalog.problem(w, catalog.text.OpdsLibrarySignIn(), http.StatusUnauthorized)
			return
		}
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		catalog.problem(w, catalog.text.OpdsOnlyGetHead(), http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	if s.served == nil {
		s.served = map[string]time.Time{}
	}
	host := r.RemoteAddr
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	s.served[host] = time.Now()
	s.mu.Unlock()

	rest, ok := strings.CutPrefix(r.URL.Path, s.prefix())
	if !ok {
		http.Redirect(w, r, s.prefix(), http.StatusFound)
		return
	}
	rest = strings.Trim(rest, "/")
	lib, books, err := s.load()
	if err != nil {
		message := catalog.text.ErrorUnavailable()
		if errors.Is(err, errNoLibrary) {
			message = catalog.text.OpdsNoLibrary()
		}
		catalog.problem(w, message, http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	page = max(page, 1)
	switch {
	case rest == "":
		catalog.root(w, books)
	case rest == "search.xml":
		catalog.openSearch(w)
	case rest == "new" || rest == "recent" || rest == "all" || rest == "search":
		catalog.listBooks(w, lib, books, rest, q, page)
	case strings.HasPrefix(rest, "cover/"):
		catalog.cover(w, r, lib, books, strings.TrimPrefix(rest, "cover/"))
	case strings.HasPrefix(rest, "book/"):
		catalog.file(w, r, lib, books, strings.TrimPrefix(rest, "book/"))
	default:
		if group := browseGroup(rest); group != nil {
			catalog.groups(w, lib, books, *group, q, page)
			return
		}
		catalog.notFound(w)
	}
}

var errNoLibrary = errors.New("no library is open in Calibreno")

// load returns the library's books, reading them again when the library
// changed or they are older than a few seconds.
func (s *Server) load() (*calibre.Library, []*calibre.Book, error) {
	var lib *calibre.Library
	if s.Library != nil {
		lib = s.Library()
	}
	if lib == nil {
		return nil, nil, errNoLibrary
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lib == lib && time.Since(s.loaded) < 5*time.Second {
		return lib, s.cached, nil
	}
	books, err := lib.Books()
	if err != nil {
		return nil, nil, err
	}
	s.lib, s.cached, s.loaded = lib, books, time.Now()
	return lib, books, nil
}

func (s *Server) title() string {
	if s.Title == "" {
		return "Calibreno"
	}
	return s.Title
}

// ---- Feeds

type outFeed struct {
	XMLName   xml.Name   `xml:"feed"`
	Xmlns     string     `xml:"xmlns,attr"`
	XmlnsDC   string     `xml:"xmlns:dc,attr"`
	XmlnsOPDS string     `xml:"xmlns:opds,attr"`
	XmlnsOS   string     `xml:"xmlns:opensearch,attr"`
	Language  string     `xml:"xml:lang,attr,omitempty"`
	ID        string     `xml:"id"`
	Title     string     `xml:"title"`
	Updated   string     `xml:"updated"`
	Author    *outAuthor `xml:"author,omitempty"`
	Total     int        `xml:"opensearch:totalResults,omitempty"`
	Links     []outLink  `xml:"link"`
	Entries   []outEntry `xml:"entry"`
}

type outAuthor struct {
	Name string `xml:"name"`
}

type outLink struct {
	Rel         string `xml:"rel,attr,omitempty"`
	Href        string `xml:"href,attr"`
	Type        string `xml:"type,attr,omitempty"`
	Title       string `xml:"title,attr,omitempty"`
	Length      int64  `xml:"length,attr,omitempty"`
	FacetGroup  string `xml:"opds:facetGroup,attr,omitempty"`
	ActiveFacet bool   `xml:"opds:activeFacet,attr,omitempty"`
}

type outEntry struct {
	ID         string        `xml:"id"`
	Title      string        `xml:"title"`
	Updated    string        `xml:"updated"`
	Authors    []outAuthor   `xml:"author"`
	Language   []string      `xml:"dc:language,omitempty"`
	Publisher  string        `xml:"dc:publisher,omitempty"`
	Issued     string        `xml:"dc:issued,omitempty"`
	Identifier []string      `xml:"dc:identifier,omitempty"`
	Categories []outCategory `xml:"category"`
	Content    *outContent   `xml:"content,omitempty"`
	Links      []outLink     `xml:"link"`
}

type outCategory struct {
	Term   string `xml:"term,attr"`
	Label  string `xml:"label,attr"`
	Scheme string `xml:"scheme,attr,omitempty"`
}

type outContent struct {
	Type string `xml:"type,attr"`
	Body string `xml:",chardata"`
}

const (
	navType = TypeAtom + ";profile=opds-catalog;kind=navigation"
	acqType = TypeAtom + ";profile=opds-catalog;kind=acquisition"
)

var formatMIME = map[string]string{
	"EPUB": "application/epub+zip", "KEPUB": "application/kepub+zip", "AZW3": "application/x-mobi8-ebook",
	"AZW": "application/vnd.amazon.ebook", "MOBI": "application/x-mobipocket-ebook", "PDF": "application/pdf",
	"FB2": "application/x-fictionbook+xml", "CBZ": "application/vnd.comicbook+zip", "CBR": "application/vnd.comicbook-rar",
	"DJVU": "image/vnd.djvu", "TXT": "text/plain", "RTF": "application/rtf", "DOCX": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
}

func (s catalogResponse) entry(lib *calibre.Library, b *calibre.Book) outEntry {
	e := outEntry{ID: "urn:uuid:" + b.UUID, Title: b.Title, Updated: b.LastModified.UTC().Format(time.RFC3339),
		Language: b.Languages, Publisher: b.Publisher}
	if b.UUID == "" {
		e.ID = fmt.Sprintf("urn:dalibre:book:%d", b.ID)
	}
	for _, a := range b.Authors {
		e.Authors = append(e.Authors, outAuthor{Name: a})
	}
	if !b.Pubdate.IsZero() {
		e.Issued = b.Pubdate.Format("2006-01-02")
	}
	for _, t := range b.Tags {
		e.Categories = append(e.Categories, outCategory{Term: t, Label: t})
	}
	if b.Status != "" {
		status := string(b.Status)
		e.Categories = append(e.Categories, outCategory{Term: status, Label: s.text.LibraryBookStatusLabel(status), Scheme: bookStatusScheme})
	}
	d, err := lib.Details(b)
	if err == nil {
		if d.Comments != "" {
			e.Content = &outContent{Type: "html", Body: d.Comments}
		}
		for k, v := range d.Identifiers {
			if k == "isbn" {
				e.Identifier = append(e.Identifier, "urn:isbn:"+v)
			}
		}
		for _, f := range d.Files {
			mt := formatMIME[f.Format]
			if mt == "" {
				mt = "application/octet-stream"
			}
			e.Links = append(e.Links, outLink{Rel: RelAcquisition, Href: fmt.Sprintf("%s/book/%d/%s", s.prefix(), b.ID, strings.ToLower(f.Format)),
				Type: mt, Length: f.Size, Title: f.Format})
		}
	}
	if b.HasCover {
		c := fmt.Sprintf("%s/cover/%d", s.prefix(), b.ID)
		e.Links = append(e.Links, outLink{Rel: RelImage, Href: c, Type: "image/jpeg"}, outLink{Rel: RelThumbnail, Href: c, Type: "image/jpeg"})
	}
	return e
}

func bookOf(books []*calibre.Book, id string) *calibre.Book {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return nil
	}
	for _, b := range books {
		if b.ID == n {
			return b
		}
	}
	return nil
}

func (s catalogResponse) cover(w http.ResponseWriter, r *http.Request, lib *calibre.Library, books []*calibre.Book, id string) {
	b := bookOf(books, id)
	if b == nil || !b.HasCover {
		s.notFound(w)
		return
	}
	file, err := lib.ResolveLibraryFile(lib.CoverPath(b))
	if err != nil {
		s.notFound(w)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "max-age=3600")
	http.ServeFile(w, r, file)
}

func (s catalogResponse) file(w http.ResponseWriter, r *http.Request, lib *calibre.Library, books []*calibre.Book, rest string) {
	id, format, _ := strings.Cut(rest, "/")
	b := bookOf(books, id)
	if b == nil {
		s.notFound(w)
		return
	}
	d, err := lib.Details(b)
	if err != nil {
		s.problem(w, s.text.ErrorUnexpected(), http.StatusInternalServerError)
		return
	}
	for _, f := range d.Files {
		if strings.EqualFold(f.Format, format) {
			file, err := lib.ResolveLibraryFile(f.Path)
			if err != nil {
				s.notFound(w)
				return
			}
			fh, err := os.Open(file)
			if err != nil {
				s.notFound(w)
				return
			}
			defer fh.Close()
			st, err := fh.Stat()
			if err != nil {
				s.problem(w, s.text.ErrorUnexpected(), http.StatusInternalServerError)
				return
			}
			if mt := formatMIME[f.Format]; mt != "" {
				w.Header().Set("Content-Type", mt)
			}
			name := b.Title
			if len(b.Authors) > 0 {
				name += " - " + b.Authors[0]
			}
			w.Header().Set("Content-Disposition", mimeAttachment(name+"."+strings.ToLower(f.Format)))
			http.ServeContent(w, r, "", st.ModTime(), fh)
			return
		}
	}
	s.notFound(w)
}

func mimeAttachment(name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r < 32 || r > 126 || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, url.PathEscape(name))
}
