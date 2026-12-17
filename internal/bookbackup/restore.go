package bookbackup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

func (m manifest) valid(space string, s Snapshot) bool {
	if m.Version != version || m.Space != space || m.ID != s.ID || m.Encrypted != s.Encrypted || !m.Created.Equal(s.Created) || len(m.Books) == 0 {
		return false
	}
	ids := map[string]bool{}
	for _, book := range m.Books {
		if !validID(book.UUID) || ids[book.UUID] || strings.TrimSpace(book.Metadata.Title) == "" || strings.ContainsRune(book.Metadata.Title, 0) {
			return false
		}
		ids[book.UUID] = true
		seen := map[string]bool{}
		hasBook := false
		for _, f := range book.Files {
			switch f.Format {
			case "OPF":
				if f.Size > limit {
					return false
				}
			case "JPG":
				if f.Size > maxCover {
					return false
				}
			default:
				if !f.IsBook() {
					return false
				}
				hasBook = true
			}
			if seen[f.Format] || f.Size <= 0 || f.Size > maxBlocks*blockSize || int64(len(f.Blocks)) != (f.Size+blockSize-1)/blockSize || !validDigest(f.Hash) {
				return false
			}
			seen[f.Format] = true
			for _, h := range f.Blocks {
				if !validDigest(h) {
					return false
				}
			}
		}
		if !seen["OPF"] || !hasBook {
			return false
		}
	}
	return true
}

type Choice int

const (
	Skip Choice = iota
	Add
	Supplement
	Copy
)

type Entry struct {
	Book      Book
	Conflict  bool
	Target    *calibre.Book
	Missing   []string
	Different []string
	Choice    Choice
}

type Preview struct {
	Entries []Entry
	library string
	codec   codec
	space   string
}

func compare(l *calibre.Library, index *calibre.Duplicates, b Book) (Entry, error) {
	row := Entry{Book: b, Choice: Add}
	local, err := l.BookByUUID(b.UUID)
	if errors.Is(err, sql.ErrNoRows) {
		matches, err := index.FindAll(calibre.Prepared{Metadata: b.Metadata})
		if err != nil {
			return row, err
		}
		switch len(matches) {
		case 0:
			return row, nil
		case 1:
			local = matches[0].Book
		default:
			local = nil
		}
	} else if err != nil {
		return row, err
	}
	row.Choice, row.Conflict, row.Target = Skip, true, local
	if local != nil {
		for _, f := range b.Files {
			if f.IsBook() && !slices.Contains(local.Formats, f.Format) {
				row.Missing = append(row.Missing, f.Format)
			}
		}
	}
	return row, nil
}

func (r Repository) Preview(ctx context.Context, l *calibre.Library, s Snapshot, key string) (*Preview, error) {
	if !s.valid() {
		return nil, ErrInvalid
	}
	if s.Encrypted != (key != "") {
		return nil, ErrKey
	}
	c, err := r.codec(key)
	if err != nil {
		return nil, err
	}
	name := r.manifestName(s)
	data, _, err := r.store.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	if len(data) > limit || digest(data) != s.Digest {
		return nil, ErrInvalid
	}
	plain, err := c.open(name, data)
	if err != nil {
		return nil, err
	}
	var m manifest
	if json.Unmarshal(plain, &m) != nil || !m.valid(r.space, s) {
		return nil, ErrInvalid
	}
	p := &Preview{library: batch.LibraryKey(l), space: r.space, codec: c}
	index, err := l.Duplicates()
	if err != nil {
		return nil, err
	}
	for _, b := range m.Books {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row, err := compare(l, index, b)
		if err != nil {
			return nil, err
		}
		if row.Target != nil {
			details, err := l.Details(row.Target)
			if err != nil {
				return nil, err
			}
			for _, f := range b.Files {
				for _, local := range details.Files {
					if f.IsBook() && local.Format == f.Format {
						same, err := l.FormatMatches(ctx, row.Target, local, f.Hash, f.Size)
						if err != nil && !errors.Is(err, os.ErrNotExist) {
							return nil, err
						}
						if !same {
							row.Different = append(row.Different, f.Format)
						}
					}
				}
			}
		}
		p.Entries = append(p.Entries, row)
	}
	return p, nil
}

func (p *Preview) Selected() Plan {
	var plan Plan
	for _, row := range p.Entries {
		b := row.Book
		switch row.Choice {
		case Skip:
			continue
		case Supplement:
			b.Files = nil
			for _, f := range row.Book.Files {
				if slices.Contains(row.Missing, f.Format) {
					b.Files = append(b.Files, f)
				}
			}
		}
		plan = append(plan, b)
	}
	return plan
}

func (r Repository) download(ctx context.Context, c codec, f File, path string, advance func(int64)) error {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	h := sha256.New()
	left := f.Size
	for _, hash := range f.Blocks {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := r.block(ctx, c, hash, nil)
		if err != nil {
			return err
		}
		n := int64(len(data))
		if n != min(left, int64(blockSize)) {
			return ErrInvalid
		}
		if _, err := out.Write(data); err != nil {
			return err
		}
		h.Write(data)
		left -= n
		if advance != nil {
			advance(n)
		}
	}
	if left != 0 || hex.EncodeToString(h.Sum(nil)) != f.Hash {
		return ErrInvalid
	}
	return out.Close()
}

func (p *Preview) recheck(l *calibre.Library) error {
	index, err := l.Duplicates()
	if err != nil {
		return err
	}
	targets := map[int64]bool{}
	for _, row := range p.Entries {
		if row.Choice == Skip {
			continue
		}
		now, err := compare(l, index, row.Book)
		if err != nil {
			return err
		}
		switch row.Choice {
		case Copy:
		case Add:
			if now.Conflict {
				return calibre.ErrBookChanged
			}
		case Supplement:
			b, target := now.Target, row.Target
			if target == nil || b == nil || targets[b.ID] || b.ID != target.ID || b.UUID != target.UUID || !b.LastModified.Equal(target.LastModified) || len(now.Missing) == 0 || !slices.Equal(now.Missing, row.Missing) {
				return calibre.ErrBookChanged
			}
			targets[b.ID] = true
		default:
			return ErrInvalid
		}
	}
	return nil
}

// Restore verifies the full selection before starting the first journaled
// import. A local write failure returns the batch with its completed items.
func (r Repository) Restore(ctx context.Context, l *calibre.Library, store *batch.Store, p *Preview, advance func(int64)) (*batch.Batch, error) {
	if p == nil || p.space != r.space || p.library != batch.LibraryKey(l) {
		return nil, calibre.ErrBookChanged
	}
	plan := p.Selected()
	if len(plan) == 0 {
		return nil, ErrEmpty
	}
	dir, err := os.MkdirTemp("", "calibreno-restore-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	for i, b := range plan {
		files := slices.Clone(b.Files)
		for j, f := range files {
			if !f.IsBook() && f.Format != "OPF" && f.Format != "JPG" {
				return nil, ErrInvalid
			}
			path := filepath.Join(dir, fmt.Sprintf("book-%d.%s", i, strings.ToLower(f.Format)))
			if err := r.download(ctx, p.codec, f, path, advance); err != nil {
				return nil, err
			}
			files[j].path = path
		}
		plan[i].Files = files
	}
	if err := p.recheck(l); err != nil {
		return nil, err
	}
	result := batch.New(p.library, "WebDAV")
	i := 0
	for _, row := range p.Entries {
		if row.Choice == Skip {
			continue
		}
		b := plan[i]
		i++
		var target *calibre.Book
		source := calibre.NewBook{UUID: b.UUID, Metadata: b.Metadata}
		if row.Choice == Supplement {
			target = row.Target
		}
		if row.Choice == Copy {
			source.UUID = ""
		}
		for _, f := range b.Files {
			if f.Format == "JPG" {
				source.Cover, err = os.ReadFile(f.path)
				if err != nil {
					return result, err
				}
				if digest(source.Cover) != f.Hash {
					return result, ErrInvalid
				}
			}
		}
		for _, f := range b.Files {
			if !f.IsBook() {
				continue
			}
			if err := ctx.Err(); err != nil {
				return result, err
			}
			source.File = f.path
			target, err = store.ImportBackupFormat(result, l, source, f.Hash, target)
			if err != nil {
				return result, err
			}
		}
	}
	return result, nil
}
