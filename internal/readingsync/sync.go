// Package readingsync compares a local reading position, the last shared
// version, and the remote version. It never changes the active reader.
package readingsync

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"dalibre/internal/readingservice"
	"dalibre/internal/readingstate"
)

type Identity struct {
	Space, BookUUID, Format, Fingerprint string
}

// The remote object includes neither local paths nor numeric library IDs.
func (id Identity) key() (string, error) {
	if strings.TrimSpace(id.Space) == "" || strings.TrimSpace(id.BookUUID) == "" ||
		!fingerprint.MatchString(id.Fingerprint) {
		return "", ErrRecord
	}
	switch strings.ToUpper(id.Format) {
	case "EPUB", "MOBI", "AZW3":
	default:
		return "", ErrRecord
	}
	fields, _ := json.Marshal([4]string{id.Space, strings.ToLower(id.BookUUID), strings.ToUpper(id.Format), id.Fingerprint})
	h := sha256.Sum256(fields)
	return hex.EncodeToString(h[:]), nil
}

var (
	ErrRecord   = errors.New("invalid or mismatched reading position")
	ErrChanged  = errors.New("local reading position changed, compare again")
	fingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)
	token       = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

func NewID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type Record struct {
	Schema      int                   `json:"schema"`
	Book        string                `json:"book"`
	Device      string                `json:"device"`
	Revision    string                `json:"revision"`
	Parent      string                `json:"parent,omitempty"`
	Format      string                `json:"format"`
	Fingerprint string                `json:"fingerprint"`
	Position    readingstate.Position `json:"position"`
	Updated     time.Time             `json:"updated"`
}

func valid(p readingstate.Position) bool {
	return len(p.Locator) <= 16<<10 && utf8.ValidString(p.Locator) &&
		strings.HasPrefix(p.Locator, "epubcfi(") && strings.HasSuffix(p.Locator, ")") &&
		len(p.Locator) > 9 && strings.IndexFunc(p.Locator, unicode.IsControl) < 0 &&
		!math.IsNaN(p.Fraction) && p.Fraction >= 0 && p.Fraction <= 1
}
func (r Record) matches(id Identity, key string) bool {
	_, offset := r.Updated.Zone()
	return r.Schema == 1 && r.Book == key && r.Fingerprint == id.Fingerprint && r.Format == strings.ToUpper(id.Format) &&
		token.MatchString(r.Device) && token.MatchString(r.Revision) && (r.Parent == "" || token.MatchString(r.Parent) && r.Parent != r.Revision) &&
		valid(r.Position) && !r.Updated.IsZero() && offset == 0
}

type Action int

const (
	Unchanged Action = iota
	Upload
	Download
	Conflict
)

// Compare never decides by timestamp or furthest fraction. A missing side
// after the first sync needs a decision rather than propagating a deletion.
func Compare(base *Record, local *readingstate.Position, remote *Record) Action {
	if local == nil && remote == nil {
		return Unchanged
	}
	if local == nil {
		if base != nil {
			return Conflict
		}
		return Download
	}
	if remote == nil {
		if base != nil {
			return Conflict
		}
		return Upload
	}
	if *local == remote.Position {
		return Unchanged
	}
	if base == nil {
		return Conflict
	}
	if remote.Position == base.Position {
		return Upload
	}
	if *local == base.Position {
		return Download
	}
	return Conflict
}

// A checked WebDAV connection supplies both operations. No blind writes.
type Store interface {
	Get(context.Context, string) ([]byte, string, error)
	Put(context.Context, string, string, []byte) error
}
type Plan struct {
	checkpoint readingstate.Checkpoint
	Action     Action
	Remote     *Record
	id         Identity
	key, etag  string
	base       *Record
	local      *readingstate.Position
	store      Store
}

func copyOf[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// Inspect returns a snapshot. The caller persists a new common version only
// together with a successful local transaction for that exact local revision.
func Inspect(ctx context.Context, s Store, id Identity, base *Record, local *readingstate.Position) (Plan, error) {
	key, err := id.key()
	if err != nil || base != nil && !base.matches(id, key) || local != nil && !valid(*local) {
		return Plan{}, ErrRecord
	}
	p := Plan{id: id, key: key, base: copyOf(base), local: copyOf(local), store: s}
	b, etag, err := s.Get(ctx, key+".json")
	if err != nil && !errors.Is(err, readingservice.Status(404)) {
		return Plan{}, err
	}
	if err == nil {
		if len(b) > 64<<10 || !utf8.Valid(b) {
			return Plan{}, ErrRecord
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		var r Record
		// Missing fraction must not silently become the start of a book.
		r.Position.Fraction = math.NaN()
		if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF || !r.matches(id, key) ||
			base != nil && base.Revision == r.Revision && base.Position != r.Position {
			return Plan{}, ErrRecord
		}
		p.Remote, p.etag = &r, etag
	}
	p.Action = Compare(p.base, p.local, p.Remote)
	return p, nil
}

// Publish only uploads an unambiguous local edit. Pass the freshly read
// local position to detect changes since Inspect. A racing remote writer
// causes a new comparison, never an automatic second PUT.
func (p Plan) Publish(ctx context.Context, device string, current readingstate.Position) (Plan, error) {
	if p.local == nil || *p.local != current {
		return Plan{}, ErrChanged
	}
	if p.Action != Upload || Compare(p.base, p.local, p.Remote) != Upload || !token.MatchString(device) {
		return Plan{}, ErrRecord
	}
	return p.publish(ctx, device, current)
}

func (p Plan) publish(ctx context.Context, device string, current readingstate.Position) (Plan, error) {
	r := Record{Schema: 1, Book: p.key, Device: device, Revision: NewID(), Updated: time.Now().UTC(),
		Fingerprint: p.id.Fingerprint, Format: strings.ToUpper(p.id.Format), Position: current}
	if p.Remote != nil {
		if p.etag == "" {
			return Plan{}, ErrRecord
		}
		r.Parent = p.Remote.Revision
	}
	b, err := json.Marshal(r)
	if err != nil {
		return Plan{}, ErrRecord
	}
	err = p.store.Put(ctx, p.key+".json", p.etag, b)
	if errors.Is(err, readingservice.Status(412)) {
		return Inspect(ctx, p.store, p.id, p.base, p.local)
	}
	if err != nil {
		return Plan{}, err
	}
	next, err := Inspect(ctx, p.store, p.id, p.base, p.local)
	if err != nil {
		return Plan{}, err
	}
	if next.Remote == nil || next.Remote.Revision != r.Revision || next.Remote.Position != r.Position {
		return Plan{}, ErrRecord
	}
	return next, nil
}
