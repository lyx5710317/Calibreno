package mtp

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"dalibre/internal/device"
)

type storage struct {
	driver     backend
	ep         endpoint
	root       object
	id         string
	files      atomic.Pointer[tree]
	gone       atomic.Bool
	operations sync.Mutex
	verified   sync.Map // "documents/name" -> receipt for this connection
}
type tree struct {
	nodes map[string]object
	dirs  map[string][]fs.DirEntry
}
type entry struct {
	name string
	obj  object
}

func (e entry) Name() string      { return e.name }
func (e entry) Size() int64       { return e.obj.size }
func (e entry) IsDir() bool       { return e.obj.folder }
func (e entry) Type() fs.FileMode { return e.Mode().Type() }
func (e entry) Mode() fs.FileMode {
	if e.IsDir() {
		return fs.ModeDir | 0555
	}
	return 0444
}
func (e entry) ModTime() time.Time         { return time.Time{} }
func (e entry) Sys() any                   { return nil }
func (e entry) Info() (fs.FileInfo, error) { return e, nil }

func validName(s string) bool {
	return s != "." && fs.ValidPath(s) && !strings.ContainsAny(s, "/\\:\x00") && len(s) <= 1024
}

func index(ctx context.Context, c session, root object) (*tree, error) {
	first, err := c.children(ctx, root.id)
	if err != nil {
		return nil, err
	}
	root.folder = true
	t := &tree{nodes: map[string]object{".": root}, dirs: map[string][]fs.DirEntry{}}
	seen := map[string]bool{"DEVICE": true, root.id: true}
	var visit func(string, []object, int) error
	visit = func(dir string, items []object, depth int) error {
		if depth > 48 {
			return fs.ErrInvalid
		}
		slices.SortFunc(items, func(a, b object) int { return strings.Compare(a.id, b.id) })
		used := map[string]bool{}
		for _, o := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := o.name
			if dir == "." {
				if !o.folder || !strings.EqualFold(name, "documents") {
					continue
				}
				name = "documents"
			}
			if !validName(name) || strings.HasPrefix(name, ".") || o.storage || o.size < 0 || o.id == "" {
				continue
			}
			if o.folder && strings.HasSuffix(strings.ToLower(name), ".sdr") {
				continue
			}
			if seen[o.id] || o.parent != t.nodes[dir].id || len(seen) > 100000 {
				return fs.ErrInvalid
			}
			seen[o.id] = true
			if used[strings.ToLower(name)] {
				ext := path.Ext(name)
				digest := sha256.Sum256([]byte(o.id))
				name = fmt.Sprintf("%s (%x)%s", strings.TrimSuffix(name, ext), digest[:4], ext)
				if used[strings.ToLower(name)] {
					return fs.ErrInvalid
				}
			}
			used[strings.ToLower(name)] = true
			key := path.Join(dir, name)
			t.nodes[key] = o
			t.dirs[dir] = append(t.dirs[dir], entry{name, o})
			if o.folder {
				children, err := c.children(ctx, o.id)
				if err != nil {
					return err
				}
				if err := visit(key, children, depth+1); err != nil {
					return err
				}
			}
		}
		slices.SortFunc(t.dirs[dir], func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		return nil
	}
	if err := visit(".", first, 0); err != nil {
		return nil, err
	}
	if _, ok := t.nodes["documents"]; !ok {
		return nil, errUnavailable
	}
	return t, nil
}

func (s *storage) ID() string    { return s.id }
func (s *storage) Label() string { return "Kindle (MTP)" }
func (s *storage) USB() device.USBInfo {
	return device.USBInfo{Vendor: vendor, Name: s.ep.model, Protocol: "mtp"}
}
func (s *storage) LocalPath(string) string               { return "" }
func (s *storage) Create(string) (io.WriteCloser, error) { return nil, fs.ErrPermission }
func (s *storage) Remove(string) error                   { return fs.ErrPermission }
func (s *storage) RemoveAll(string) error                { return fs.ErrPermission }
func (s *storage) Rename(string, string) error           { return fs.ErrPermission }
func (s *storage) Eject() error                          { return fs.ErrPermission }
func (s *storage) Usage() (int64, int64, error) {
	if s.gone.Load() {
		return 0, 0, device.ErrGone
	}
	root := s.files.Load().nodes["."]
	if root.total <= 0 || root.free < 0 || root.free > root.total {
		return 0, 0, errUnavailable
	}
	return root.free, root.total, nil
}
func (s *storage) Stat(name string) (fs.FileInfo, error) {
	if s.gone.Load() {
		return nil, device.ErrGone
	}
	if !fs.ValidPath(name) {
		return nil, fs.ErrInvalid
	}
	obj, ok := s.files.Load().nodes[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return entry{path.Base(name), obj}, nil
}
func (s *storage) ReadDir(name string) ([]fs.DirEntry, error) {
	info, err := s.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fs.ErrInvalid
	}
	return slices.Clone(s.files.Load().dirs[name]), nil
}

type file struct {
	info entry
	*io.PipeReader
	cancel   context.CancelFunc
	children []fs.DirEntry
}

func (f *file) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *file) Close() error {
	if f.cancel != nil {
		f.cancel()
		return f.PipeReader.Close()
	}
	return nil
}
func (f *file) Read(p []byte) (int, error) {
	if f.info.IsDir() {
		return 0, fs.ErrInvalid
	}
	return f.PipeReader.Read(p)
}
func (f *file) ReadDir(n int) ([]fs.DirEntry, error) {
	if !f.info.IsDir() {
		return nil, fs.ErrInvalid
	}
	if n > 0 && len(f.children) == 0 {
		return nil, io.EOF
	}
	if n <= 0 || n > len(f.children) {
		n = len(f.children)
	}
	out := f.children[:n:n]
	f.children = f.children[n:]
	return out, nil
}

// Resolve an object in the context of its already verified parent. Drivers
// may reassign transient IDs. Only a unique persistent ID allows remapping.
func resolve(ctx context.Context, c session, parent string, old object) (object, error) {
	matches := func(o object) bool {
		return o.id != "" && o.parent == parent && o.persistent == old.persistent &&
			o.name == old.name && o.folder == old.folder && o.storage == old.storage && o.size == old.size
	}
	if o, err := c.lookup(old.id); err == nil && o.id == old.id && matches(o) {
		return o, nil
	}
	if old.persistent == "" {
		return object{}, errChanged
	}
	items, err := c.children(ctx, parent)
	if err != nil {
		return object{}, err
	}
	var found object
	for _, item := range items {
		if item.persistent != old.persistent {
			continue
		}
		if found.id != "" || !matches(item) {
			return object{}, errChanged
		}
		found = item
	}
	if found.id == "" {
		return object{}, errChanged
	}
	return found, nil
}

// WPD object IDs are session-local. Recheck the entire parent chain and
// persistent identities before opening a stream on a fresh connection.
func (s *storage) Open(name string) (fs.File, error) {
	if s.gone.Load() {
		return nil, device.ErrGone
	}
	t := s.files.Load()
	o, ok := t.nodes[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	f := &file{info: entry{path.Base(name), o}}
	if o.folder {
		f.children = slices.Clone(t.dirs[name])
		return f, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	r, w := io.Pipe()
	f.PipeReader, f.cancel = r, cancel
	go func() {
		defer cancel()
		err := s.driver.withDevice(s.ep, func(c session) error {
			var chain []object
			for key := name; ; key = path.Dir(key) {
				chain = append(chain, t.nodes[key])
				if key == "." {
					break
				}
			}
			parent := "DEVICE"
			for _, old := range slices.Backward(chain) {
				if err := ctx.Err(); err != nil {
					return err
				}
				if s.gone.Load() {
					return device.ErrGone
				}
				current, err := resolve(ctx, c, parent, old)
				if err != nil {
					return err
				}
				parent = current.id
			}
			return c.read(ctx, parent, w)
		})
		if s.gone.Load() {
			err = device.ErrGone
		}
		w.CloseWithError(err)
	}()
	return f, nil
}

func (s *storage) Reload(ctx context.Context) error {
	s.operations.Lock()
	defer s.operations.Unlock()
	if s.gone.Load() {
		return device.ErrGone
	}
	return s.driver.withDevice(s.ep, func(c session) error {
		root, err := resolve(ctx, c, "DEVICE", s.root)
		if err != nil {
			return err
		}
		next, err := index(ctx, c, root)
		if err != nil {
			return err
		}
		if s.gone.Load() {
			return device.ErrGone
		}
		s.files.Store(next)
		return nil
	})
}
