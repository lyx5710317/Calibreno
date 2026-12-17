package mtp

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"dalibre/internal/device"
)

var (
	ErrSpace     = errors.New("not enough verified space on Kindle")
	ErrVerify    = errors.New("Kindle did not return the expected file")
	ErrProtected = errors.New("Kindle book is not eligible for safe removal")
	ErrBackup    = errors.New("could not verify the local Kindle backup")
)

type writeSession interface {
	session
	create(context.Context, string, string, int64, io.Reader) (string, error)
	removeOne(string) error
}
type writeBackend interface {
	withWrite(endpoint, func(writeSession) error) error
}
type receipt struct {
	identity string
	size     int64
	hash     [32]byte
}

func (s *storage) SupportsTransfer() bool {
	_, ok := s.driver.(writeBackend)
	return ok && !s.gone.Load() && s.files.Load().nodes["."].writable
}

func (s *storage) write(ctx context.Context, fn func(writeSession, object, object) error) error {
	s.operations.Lock()
	defer s.operations.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.SupportsTransfer() {
		return fs.ErrPermission
	}
	return s.driver.(writeBackend).withWrite(s.ep, func(c writeSession) error {
		root, err := resolve(ctx, c, "DEVICE", s.root)
		if err != nil {
			return err
		}
		if !root.writable {
			return fs.ErrPermission
		}
		docs, err := resolve(ctx, c, root.id, s.files.Load().nodes["documents"])
		if err != nil {
			return err
		}
		if !docs.folder || s.gone.Load() {
			return device.ErrGone
		}
		return fn(c, root, docs)
	})
}

func sameBase(a, b string) bool {
	stem := strings.TrimSuffix(b, path.Ext(b))
	return strings.EqualFold(strings.TrimSuffix(a, path.Ext(a)), stem) || strings.EqualFold(a, stem)
}

// A name is always a direct child of documents. A same-stem file or
// annotation folder also reserves the name.
func (s *storage) PutBook(ctx context.Context, name, file string) (int64, error) {
	if !validName(name) || !filepath.IsLocal(name) || strings.HasPrefix(name, ".") ||
		!strings.EqualFold(path.Ext(name), filepath.Ext(file)) || strings.ContainsAny(name, "<>\"|?*") {
		return 0, fs.ErrInvalid
	}
	in, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	before, err := in.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() <= 0 {
		return 0, fs.ErrInvalid
	}
	size := before.Size()
	err = s.write(ctx, func(c writeSession, root, docs object) error {
		if root.free < size || (root.total > 0 && root.free > root.total) {
			return ErrSpace
		}
		files, err := c.children(ctx, docs.id)
		if err != nil {
			return err
		}
		for _, f := range files {
			if sameBase(name, f.name) {
				return fs.ErrExist
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.gone.Load() {
			return device.ErrGone
		}
		digest := sha256.New()
		src := &io.LimitedReader{R: in, N: size}
		id, err := c.create(ctx, docs.id, name, size, io.TeeReader(src, digest))
		if err != nil {
			return err
		}
		if id == "" || src.N != 0 {
			return ErrVerify
		}
		for _, old := range files {
			if id == old.id {
				return ErrVerify
			}
		}
		after, err := in.Stat()
		if err != nil || after.Size() != size || !after.ModTime().Equal(before.ModTime()) {
			return ErrVerify
		}
		obj, err := c.lookup(id)
		if err != nil || obj.id != id || obj.parent != docs.id || obj.name != name || obj.size != size || obj.folder || obj.storage {
			return ErrVerify
		}
		rec := receipt{obj.persistent, size, [32]byte(digest.Sum(nil))}
		if err = verifyStream(ctx, c, id, rec, io.Discard); err != nil {
			return err
		}
		if s.gone.Load() {
			return device.ErrGone
		}
		next, err := index(ctx, c, root)
		if err != nil {
			return err
		}
		lp := "documents/" + name
		indexed := next.nodes[lp]
		if indexed.id != id || indexed.persistent != rec.identity || indexed.size != size || indexed.name != name {
			return ErrVerify
		}
		s.files.Store(next)
		if rec.identity != "" && obj.deletable {
			s.verified.Store(lp, rec)
		}
		return nil
	})
	return size, err
}

type checkedSink struct {
	w         io.Writer
	remaining int64
}

func (s *checkedSink) Write(b []byte) (int, error) {
	if int64(len(b)) > s.remaining {
		return 0, ErrVerify
	}
	n, err := s.w.Write(b)
	s.remaining -= int64(n)
	return n, err
}
func verifyStream(ctx context.Context, c session, id string, want receipt, dst io.Writer) error {
	h := sha256.New()
	sink := checkedSink{io.MultiWriter(h, dst), want.size}
	if err := c.read(ctx, id, &sink); err != nil {
		return err
	}
	if sink.remaining != 0 || [32]byte(h.Sum(nil)) != want.hash {
		return ErrVerify
	}
	return ctx.Err()
}

func (s *storage) CanRemove(lp string) bool {
	value, ok := s.verified.Load(lp)
	if !ok || !s.SupportsTransfer() {
		return false
	}
	rec := value.(receipt)
	f := s.files.Load().nodes[lp]
	return f.deletable && f.persistent == rec.identity && f.size == rec.size
}

func removalTarget(ctx context.Context, c session, docs object, name string, rec receipt) (object, error) {
	files, err := c.children(ctx, docs.id)
	if err != nil {
		return object{}, err
	}
	var selected object
	for _, f := range files {
		if !sameBase(name, f.name) && f.persistent != rec.identity {
			continue
		}
		if selected.id != "" || f.folder || f.storage || f.parent != docs.id || f.name != name || f.size != rec.size || !f.deletable || f.persistent != rec.identity {
			return object{}, ErrProtected
		}
		selected = f
	}
	if selected.id == "" {
		return object{}, ErrProtected
	}
	return selected, nil
}

func backupBeforeRemove(ctx context.Context, c session, book object, dir string, rec receipt) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ErrBackup
	}
	folder, err := os.MkdirTemp(dir, "book-")
	if err != nil {
		return ErrBackup
	}
	dst := filepath.Join(folder, book.name)
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		_ = os.Remove(folder)
		return ErrBackup
	}
	err = verifyStream(ctx, c, book.id, rec, out)
	err = errors.Join(err, out.Sync(), out.Close())
	if err == nil {
		var local *os.File
		local, err = os.Open(dst)
		if err == nil {
			h := sha256.New()
			n, e := io.Copy(h, local)
			err = errors.Join(e, local.Close())
			if n != rec.size || [32]byte(h.Sum(nil)) != rec.hash {
				err = ErrBackup
			}
		}
	}
	if err != nil {
		_ = os.Remove(dst)
		_ = os.Remove(folder)
		return errors.Join(ErrBackup, err)
	}
	return nil
}

// RemoveVerified never accepts a general device path. Only this connection's
// own verified new object can be removed. Preserve the backup on any failure
// after local verification, even if the result of Delete is uncertain.
func (s *storage) RemoveVerified(ctx context.Context, lp, dir string) error {
	raw, ok := s.verified.Load(lp)
	if !ok || dir == "" || !s.CanRemove(lp) {
		return ErrProtected
	}
	rec := raw.(receipt)
	return s.write(ctx, func(c writeSession, root, docs object) error {
		name := path.Base(lp)
		target, err := removalTarget(ctx, c, docs, name, rec)
		if err != nil {
			return err
		}
		if err = backupBeforeRemove(ctx, c, target, dir, rec); err != nil {
			return err
		}
		if err = verifyStream(ctx, c, target.id, rec, io.Discard); err != nil {
			return err
		}
		again, err := removalTarget(ctx, c, docs, name, rec)
		if err != nil || again.id != target.id {
			return ErrProtected
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if s.gone.Load() {
			return device.ErrGone
		}
		if err = c.removeOne(again.id); err != nil {
			return err
		}
		next, err := index(ctx, c, root)
		if err != nil {
			return err
		}
		for _, o := range next.nodes {
			if o.persistent == rec.identity || o.id == target.id {
				return ErrVerify
			}
		}
		s.verified.Delete(lp)
		s.files.Store(next)
		return nil
	})
}
