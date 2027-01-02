// Package readerhost serves one local ebook to its owning reader WebView.
package readerhost

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/egoist/mygo"

	"dalibre/internal/readingstate"
)

const Scheme = "dalibre-reader"

// Only the bundled runtime can run scripts. Book documents are loaded into
// sandboxed blob frames by the runtime and inherit its offline resource policy.
const readerCSP = "default-src 'none'; script-src 'self'; " +
	"style-src 'self' 'unsafe-inline' blob: data:; img-src 'self' blob: data:; " +
	"font-src blob: data:; media-src blob: data:; connect-src 'self' blob:; frame-src blob:; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

var registry = struct {
	sync.RWMutex
	sessions map[string]*Session
}{sessions: make(map[string]*Session)}

// Register installs the scheme before creating WebViews that use it.
func Register() error {
	return mygo.Protocol.HandleFunc(Scheme, serve)
}

// Source identifies the copy of a book selected from the library.
type Source struct {
	Path        string
	Format      string
	Library     string
	BookID      int64
	FontSize    int
	PageMode    string
	WritingMode string
}

// Session holds an open handle to a book. Its URLs are scoped to one WebView.
// Close it when the view closes or if creating the view fails.
type Session struct {
	file        *os.File
	info        fs.FileInfo
	assets      fs.FS
	positions   *readingstate.Store
	key         readingstate.Key
	fontSize    int
	pageMode    string
	writingMode string
	token       string
	page        *mygo.Page
	closed      bool
	closeErr    error
}

// PositionKey identifies exactly the revision served by this session.
func (s *Session) PositionKey() readingstate.Key { return s.key }

// Open opens the book and fingerprints the same file handle that will serve it.
func Open(ctx context.Context, source Source, assets fs.FS, positions *readingstate.Store) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	format := strings.ToLower(strings.TrimSpace(source.Format))
	switch format {
	case "epub", "mobi", "azw3":
	default:
		return nil, fmt.Errorf("unsupported reading format %q", source.Format)
	}
	file, err := os.Open(source.Path)
	if err != nil {
		return nil, err
	}
	session, err := openFile(ctx, file, format, source, assets, positions)
	if err != nil {
		_ = file.Close()
	}
	return session, err
}

func openFile(ctx context.Context, file *os.File, format string, source Source, assets fs.FS, positions *readingstate.Store) (*Session, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("the ebook is not a non-empty regular file")
	}
	key := readingstate.Key{Library: source.Library, BookID: source.BookID, Format: format}
	if positions != nil {
		sum := sha256.New()
		reader := contextReader{ctx: ctx, reader: io.NewSectionReader(file, 0, info.Size())}
		if _, err := io.CopyN(sum, reader, info.Size()); err != nil {
			return nil, fmt.Errorf("fingerprint ebook: %w", err)
		}
		after, err := file.Stat()
		if err != nil {
			return nil, err
		}
		if info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
			return nil, errors.New("the ebook changed while opening")
		}
		key.Fingerprint = hex.EncodeToString(sum.Sum(nil))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &Session{
		file: file, info: info, assets: assets, positions: positions, key: key,
		fontSize: source.FontSize, pageMode: source.PageMode, writingMode: source.WritingMode,
		token: strings.ToLower(rand.Text()),
	}, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// Attach authorizes page to load the session and returns the startup URL.
func (s *Session) Attach(page *mygo.Page) (string, error) {
	registry.Lock()
	defer registry.Unlock()
	if s.closed || s.page != nil || page == nil {
		return "", errors.New("cannot attach ebook session to this page")
	}
	s.page = page
	registry.sessions[s.token] = s
	return Scheme + "://" + s.token + "/index.html", nil
}

func (s *Session) Close() error {
	registry.Lock()
	defer registry.Unlock()
	if !s.closed {
		s.closed = true
		delete(registry.sessions, s.token)
		s.page = nil
		s.closeErr = s.file.Close()
	}
	return s.closeErr
}

func serve(w http.ResponseWriter, r *http.Request) {
	page := mygo.CallerPage(r.Context())
	registry.RLock()
	session := registry.sessions[r.URL.Host]
	allowed := session != nil && page != nil && session.page == page
	registry.RUnlock()
	if !allowed {
		http.NotFound(w, r)
		return
	}
	session.serve(w, r)
}

func (s *Session) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", readerCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.URL.Path == "/position" {
		s.savePosition(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	bookName := "book." + s.key.Format
	switch r.URL.Path {
	case "/config.json":
		position := s.loadPosition()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(struct {
				Book        string                 `json:"book"`
				Size        int64                  `json:"size"`
				Position    *readingstate.Position `json:"position,omitempty"`
				FontSize    int                    `json:"fontSize,omitempty"`
				PageMode    string                 `json:"pageMode,omitempty"`
				WritingMode string                 `json:"writingMode,omitempty"`
			}{Book: bookName, Size: s.info.Size(), Position: position, FontSize: s.fontSize, PageMode: s.pageMode, WritingMode: s.writingMode})
		}
	case "/" + bookName:
		// A later chapter may be fetched long after the file was fingerprinted.
		// Never mix ranges from different revisions of an in-place edited book.
		info, err := s.file.Stat()
		if err != nil || info.Size() != s.info.Size() || !info.ModTime().Equal(s.info.ModTime()) {
			http.Error(w, "Book changed. Reopen it to continue.", http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		content := io.NewSectionReader(s.file, 0, s.info.Size())
		http.ServeContent(w, r, bookName, s.info.ModTime(), content)
	default:
		s.serveAsset(w, r)
	}
}

func (s *Session) serveAsset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if s.assets == nil || !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	var media string
	switch {
	case name == "index.html":
		media = "text/html; charset=utf-8"
	case strings.HasSuffix(name, ".js"), strings.HasSuffix(name, ".mjs"):
		media = "text/javascript; charset=utf-8"
	case strings.HasSuffix(name, ".css"):
		media = "text/css; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.assets, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", media)
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}

func (s *Session) loadPosition() *readingstate.Position {
	if s.positions == nil {
		return nil
	}
	if pos, found, err := s.positions.Load(s.key); found && err == nil {
		return &pos
	}
	return nil
}

func (s *Session) savePosition(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	var pos *readingstate.Position
	if err := decoder.Decode(&pos); err != nil || pos == nil || decoder.Decode(new(any)) != io.EOF {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if s.positions != nil {
		if err := s.positions.Save(s.key, *pos); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
