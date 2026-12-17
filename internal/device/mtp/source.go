// Package mtp reads Kindle content through Windows Portable Devices. Only
// immutable directory snapshots cross the COM apartment boundary.
package mtp

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"dalibre/internal/device"
)

const vendor = 0x1949

type endpoint struct{ id, model string }
type object struct {
	id, parent, persistent, name string
	folder, storage              bool
	writable, deletable          bool
	size, free, total            int64
}
type session interface {
	children(context.Context, string) ([]object, error)
	lookup(string) (object, error)
	read(context.Context, string, io.Writer) error
}
type backend interface {
	devices() ([]endpoint, error)
	withDevice(endpoint, func(session) error) error
}

var errUnavailable = errors.New("MTP storage is not available")
var errChanged = errors.New("MTP object changed, refresh the reader")

// Status contains counts only. Paths, PnP identifiers and file names never
// reach diagnostics.
type Status struct {
	Checked, Failed     bool
	Connected, Readable int
}

type Source struct {
	driver  backend
	mu      sync.Mutex
	current []device.Storage
	status  Status
}

// Start isolates potentially slow WPD calls from the mounted drive watcher.
func Start(ctx context.Context) *Source {
	driver := platform()
	if driver == nil {
		return nil
	}
	s := &Source{driver: driver}
	go s.run(ctx)
	return s
}

func (s *Source) Storages() ([]device.Storage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.current), nil
}
func (s *Source) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Source) run(ctx context.Context) {
	ticker := time.NewTicker(device.DefaultEvery)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.scan(ctx)
		select {
		case <-ticker.C:
		case <-ctx.Done():
		}
	}
}

func (s *Source) scan(ctx context.Context) {
	old, _ := s.Storages()
	endpoints, err := s.driver.devices()
	status := Status{Checked: true, Failed: err != nil, Connected: len(endpoints)}
	var result []device.Storage
	for _, ep := range endpoints {
		if ctx.Err() != nil {
			return
		}
		found := false
		for _, st := range old {
			v := st.(*storage)
			if v.ep.id == ep.id && !v.gone.Load() {
				result = append(result, v)
				found = true
			}
		}
		if found {
			status.Readable++
			continue
		}
		var added []*storage
		err := s.driver.withDevice(ep, func(c session) error {
			roots, err := c.children(ctx, "DEVICE")
			if err != nil {
				return err
			}
			for _, root := range roots {
				if !root.storage || root.parent != "DEVICE" || root.id == "" {
					continue
				}
				// The storage's persistent ID survives a reconnect. Never expose
				// the Windows device path as an ID or as a user-facing label.
				token := root.persistent
				if token == "" {
					token = root.id
				}
				v := &storage{driver: s.driver, ep: ep, root: root, id: fmt.Sprintf("mtp-%x", sha256.Sum256([]byte(ep.id+"\x00"+token)))}
				tree, err := index(ctx, c, root)
				if err != nil {
					continue
				}
				v.files.Store(tree)
				added = append(added, v)
			}
			return nil
		})
		if err == nil && len(added) > 0 {
			status.Readable++
			for _, v := range added {
				result = append(result, v)
			}
		}
	}
	for _, st := range old {
		if !slices.Contains(result, st) {
			st.(*storage).gone.Store(true)
		}
	}
	s.mu.Lock()
	s.status, s.current = status, result
	s.mu.Unlock()
}

func likelyKindle(id, model string) bool {
	id = strings.ToLower(id)
	if !strings.Contains(id, "vid_1949&") || !strings.HasPrefix(id, `\\?\usb#`) {
		return false
	}
	name := strings.ToLower(model)
	return strings.Contains(name, "kindle") && !strings.Contains(name, "fire")
}
