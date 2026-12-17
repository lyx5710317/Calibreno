package bookbackup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"dalibre/internal/calibre"
	"dalibre/internal/readingservice"
)

const (
	maxCover  = 32 << 20
	maxBlocks = limit / 64
)

type manifest struct {
	Version   int
	Space, ID string
	Created   time.Time
	Encrypted bool
	Books     []Book
}
type Book struct {
	UUID     string
	Metadata calibre.Metadata
	Files    []File
	source   *calibre.Book
}
type File struct {
	Format string
	Size   int64
	Hash   string
	Blocks []string
	path   string
	stat   os.FileInfo
	opf    []byte
}

func (f File) IsBook() bool {
	switch f.Format {
	case "EPUB", "PDF", "MOBI", "AZW", "AZW3", "AZW4", "FB2", "CBZ", "CBR", "DJVU", "DOC", "DOCX", "ODT", "RTF", "PRC", "TXT", "LIT", "LRF", "PDB", "TCR", "CHM", "KEPUB":
		return true
	}
	return false
}

type Plan []Book

func (p Plan) Totals() (files int, size int64) {
	for _, b := range p {
		for _, f := range b.Files {
			files++
			size += f.Size
		}
	}
	return
}

// Select keeps a book's cover and OPF only if at least one ebook was picked.
func (p Plan) Select(keep func(int, string) bool) Plan {
	var result Plan
	for i, b := range p {
		var files []File
		anyBook := false
		for _, f := range b.Files {
			if f.IsBook() {
				if !keep(i, f.Format) {
					continue
				}
				anyBook = true
			}
			files = append(files, f)
		}
		if anyBook {
			b.Files = files
			result = append(result, b)
		}
	}
	return result
}

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u != uuid.Nil && len(id) == 36
}

func localFile(root *os.Root, dir, name, format string) (File, error) {
	if !filepath.IsLocal(dir) || dir == "." || strings.HasPrefix(dir, ".") || filepath.Clean(dir) != dir ||
		!filepath.IsLocal(name) || filepath.Base(name) != name || strings.ContainsAny(name, ":/\\") {
		return File{}, ErrSource
	}
	rel := filepath.Join(dir, name)
	for p := rel; p != "."; p = filepath.Dir(p) {
		info, err := root.Lstat(p)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return File{}, ErrSource
		}
	}
	info, err := root.Stat(rel)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBlocks*blockSize || format == "JPG" && info.Size() > maxCover {
		return File{}, ErrSource
	}
	return File{Format: format, Size: info.Size(), path: rel, stat: info}, nil
}

// Prepare only follows registered ebook names. Never walk the library tree.
func Prepare(ctx context.Context, l *calibre.Library, ids []int64) (Plan, error) {
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return nil, ErrSource
	}
	defer root.Close()
	var plan Plan
	seen := map[string]bool{}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b, err := l.Book(id)
		if err != nil || b == nil || !validID(b.UUID) || seen[b.UUID] {
			return nil, ErrSource
		}
		seen[b.UUID] = true
		d, err := l.Details(b)
		if err != nil {
			return nil, ErrSource
		}
		item := Book{UUID: b.UUID, Metadata: b.Metadata(d), source: b}
		dir := filepath.FromSlash(b.Path)
		for _, f := range d.Files {
			if !(File{Format: f.Format}).IsBook() {
				continue
			}
			file, err := localFile(root, dir, f.Name+"."+strings.ToLower(f.Format), f.Format)
			if err != nil {
				return nil, err
			}
			item.Files = append(item.Files, file)
		}
		if len(item.Files) == 0 {
			continue
		}
		if b.HasCover {
			file, err := localFile(root, dir, "cover.jpg", "JPG")
			if err != nil {
				return nil, err
			}
			item.Files = append(item.Files, file)
		}
		opf := l.OPF(b, d)
		item.Files = append(item.Files, File{Format: "OPF", Size: int64(len(opf)), opf: opf})
		plan = append(plan, item)
	}
	if len(plan) == 0 {
		return nil, ErrEmpty
	}
	return plan, nil
}

func (f File) same(info os.FileInfo) bool {
	return info != nil && f.stat != nil && os.SameFile(info, f.stat) && info.Size() == f.Size && f.stat.ModTime().Equal(info.ModTime())
}

func (r Repository) uploadFile(ctx context.Context, root *os.Root, c codec, f File, buf []byte, advance func(int64)) (File, error) {
	var src io.Reader = bytes.NewReader(f.opf)
	if f.Format != "OPF" {
		file, err := root.Open(f.path)
		if err != nil {
			return File{}, ErrSource
		}
		defer file.Close()
		stat, err := file.Stat()
		if err != nil || !f.same(stat) {
			return File{}, ErrSource
		}
		src = file
	}
	h := sha256.New()
	f.Blocks = nil
	for left := f.Size; left > 0; {
		if err := ctx.Err(); err != nil {
			return File{}, err
		}
		chunk := buf[:min(int64(len(buf)), left)]
		if _, err := io.ReadFull(src, chunk); err != nil {
			return File{}, ErrSource
		}
		hash := digest(chunk)
		if _, err := r.block(ctx, c, hash, chunk); err != nil {
			return File{}, err
		}
		h.Write(chunk)
		f.Blocks = append(f.Blocks, hash)
		left -= int64(len(chunk))
		if advance != nil {
			advance(int64(len(chunk)))
		}
	}
	f.Hash = hex.EncodeToString(h.Sum(nil))
	return f, nil
}

// Check the size of the future manifest before transferring any content.
// SHA-256 hex digests all have the same JSON representation length.
func (m manifest) preflight(c codec) error {
	m.Books = slices.Clone(m.Books)
	const placeholder = "0000000000000000000000000000000000000000000000000000000000000000"
	remaining := int64(maxBlocks)
	for i, b := range m.Books {
		if b.source == nil || b.source.UUID != b.UUID {
			return ErrSource
		}
		files := slices.Clone(b.Files)
		for j, f := range files {
			if f.Size <= 0 || f.Size > maxBlocks*blockSize || f.Format == "OPF" && f.Size > limit {
				return readingservice.ErrSize
			}
			n := (f.Size + blockSize - 1) / blockSize
			remaining -= n
			if remaining < 0 {
				return readingservice.ErrSize
			}
			files[j].Hash = placeholder
			files[j].Blocks = slices.Repeat([]string{placeholder}, int(n))
		}
		m.Books[i].Files = files
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	overhead := 0
	if c.aead != nil {
		overhead = c.aead.Overhead()
	}
	if len(data)+overhead > limit {
		return readingservice.ErrSize
	}
	return nil
}

func (r Repository) Upload(ctx context.Context, l *calibre.Library, plan Plan, key string, advance func(int64)) (Snapshot, error) {
	var none Snapshot
	if len(plan) == 0 {
		return none, ErrEmpty
	}
	c, err := r.codec(key)
	if err != nil {
		return none, err
	}
	s := Snapshot{ID: digest([]byte(uuid.NewString())), Created: time.Now().UTC(), Encrypted: key != ""}
	m := manifest{version, r.space, s.ID, s.Created, s.Encrypted, slices.Clone(plan)}
	if err := m.preflight(c); err != nil {
		return none, err
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return none, ErrSource
	}
	defer root.Close()
	index, tag, err := r.index(ctx)
	if err != nil {
		return none, err
	}
	buf := make([]byte, blockSize)
	for i, b := range m.Books {
		files := slices.Clone(b.Files)
		for j, f := range files {
			files[j], err = r.uploadFile(ctx, root, c, f, buf, advance)
			if err != nil {
				return none, err
			}
		}
		m.Books[i].Files = files
	}
	if !m.valid(r.space, s) {
		return none, ErrInvalid
	}
	for _, b := range plan {
		if err := ctx.Err(); err != nil {
			return none, err
		}
		current, err := l.Book(b.source.ID)
		if err != nil || current == nil || current.UUID != b.UUID || current.Path != b.source.Path || !current.LastModified.Equal(b.source.LastModified) {
			return none, ErrSource
		}
		for _, f := range b.Files {
			if f.Format == "OPF" {
				continue
			}
			stat, err := root.Stat(f.path)
			if err != nil || !f.same(stat) {
				return none, ErrSource
			}
		}
	}
	return r.commit(ctx, c, s, m, index, tag)
}
