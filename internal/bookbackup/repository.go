// Package bookbackup stores selected Calibreno books as immutable, verified
// WebDAV objects. The only mutable resource is a conditionally updated index.
package bookbackup

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"dalibre/internal/readingservice"
	"dalibre/internal/webdav"
)

const (
	blockSize = 512 << 10
	limit     = 1 << 20
	version   = 1
)

var (
	ErrInvalid = errors.New("invalid or damaged book backup")
	ErrKey     = errors.New("invalid recovery key or damaged ciphertext")
	ErrSource  = errors.New("book files unavailable or changed")
	ErrEmpty   = errors.New("no eligible books")
)

type Store interface {
	Get(context.Context, string) ([]byte, string, error)
	Put(context.Context, string, string, []byte) error
	Publish(context.Context, string, []byte) error
}

type Repository struct {
	store Store
	space string
}

func New(store Store, space string) Repository {
	return Repository{store, digest([]byte(space))}
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func validDigest(s string) bool {
	if len(s) != 64 || s != strings.ToLower(s) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func NewKey() string {
	var k [32]byte
	rand.Read(k[:])
	return base64.RawURLEncoding.EncodeToString(k[:])
}

type codec struct {
	aead  cipher.AEAD
	names []byte
}

func (r Repository) codec(key string) (codec, error) {
	if key == "" {
		return codec{}, nil
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(key)
	if err != nil || len(raw) != 32 || len(key) != 43 {
		return codec{}, ErrKey
	}
	derive := func(label string) []byte {
		mac := hmac.New(sha256.New, raw)
		mac.Write([]byte("calibreno/backup/v1/" + r.space + "/" + label))
		return mac.Sum(nil)
	}
	block, err := aes.NewCipher(derive("encryption"))
	if err != nil {
		return codec{}, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return codec{aead, derive("names")}, err
}

func (c codec) seal(name string, data []byte) []byte {
	if c.aead == nil {
		return data
	}
	return c.aead.Seal(nil, nil, data, []byte(name))
}
func (c codec) open(name string, data []byte) ([]byte, error) {
	if c.aead == nil {
		return data, nil
	}
	b, err := c.aead.Open(nil, nil, data, []byte(name))
	if err != nil {
		return nil, ErrKey
	}
	return b, nil
}

func (r Repository) blockName(c codec, hash string) string {
	if c.aead != nil {
		mac := hmac.New(sha256.New, c.names)
		mac.Write([]byte(hash))
		hash = hex.EncodeToString(mac.Sum(nil))
	}
	return "block-" + r.space + "-" + hash
}

// Reuse is based on verified plaintext, not a server's existence claim.
// Different clients may have uploaded identical blocks with different nonces.
func (r Repository) block(ctx context.Context, c codec, hash string, upload []byte) ([]byte, error) {
	name := r.blockName(c, hash)
	b, _, err := r.store.Get(ctx, name)
	if errors.Is(err, readingservice.Status(404)) && upload != nil {
		err = r.store.Publish(ctx, name, c.seal(name, upload))
		if err == nil || errors.Is(err, readingservice.Status(412)) {
			b, _, err = r.store.Get(ctx, name)
		}
	}
	if err != nil {
		return nil, err
	}
	plain, err := c.open(name, b)
	if err != nil {
		return nil, err
	}
	if len(plain) > blockSize || digest(plain) != hash {
		return nil, ErrInvalid
	}
	return plain, nil
}

type Snapshot struct {
	ID        string
	Created   time.Time
	Encrypted bool
	Digest    string
}
type directory struct {
	Version   int
	Snapshots []Snapshot
}

func (r Repository) indexName() string              { return "backups-" + r.space + ".json" }
func (r Repository) manifestName(s Snapshot) string { return "snapshot-" + r.space + "-" + s.ID }
func (s Snapshot) valid() bool {
	return validDigest(s.ID) && validDigest(s.Digest) && !s.Created.IsZero()
}

func (r Repository) List(ctx context.Context) ([]Snapshot, error) {
	d, _, err := r.index(ctx)
	return d.Snapshots, err
}

func (r Repository) index(ctx context.Context) (directory, string, error) {
	data, tag, err := r.store.Get(ctx, r.indexName())
	if errors.Is(err, readingservice.Status(404)) {
		return directory{Version: version}, "", nil
	}
	if err != nil {
		return directory{}, "", err
	}
	var d directory
	if len(data) > limit || json.Unmarshal(data, &d) != nil || d.Version != version || len(d.Snapshots) == 0 {
		return directory{}, "", ErrInvalid
	}
	seen := map[string]bool{}
	for _, s := range d.Snapshots {
		if !s.valid() || seen[s.ID] {
			return directory{}, "", ErrInvalid
		}
		seen[s.ID] = true
	}
	if tag == "" {
		return directory{}, "", webdav.ErrConditional
	}
	return d, tag, nil
}

func (r Repository) commit(ctx context.Context, c codec, s Snapshot, m manifest, d directory, tag string) (Snapshot, error) {
	name := r.manifestName(s)
	data, err := json.Marshal(m)
	if err != nil {
		return Snapshot{}, err
	}
	data = c.seal(name, data)
	s.Digest = digest(data)
	d.Snapshots = append([]Snapshot{s}, d.Snapshots...)
	idx, err := json.Marshal(d)
	if err != nil {
		return Snapshot{}, err
	}
	if len(data) > limit || len(idx) > limit {
		return Snapshot{}, readingservice.ErrSize
	}
	if err = r.store.Publish(ctx, name, data); err != nil {
		return Snapshot{}, err
	}
	check, _, err := r.store.Get(ctx, name)
	if err != nil {
		return Snapshot{}, err
	}
	if !bytes.Equal(check, data) {
		return Snapshot{}, ErrInvalid
	}
	if err = r.store.Put(ctx, r.indexName(), tag, idx); err != nil {
		return Snapshot{}, err
	}
	list, err := r.List(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	for _, entry := range list {
		if entry.ID == s.ID && entry.Digest == s.Digest {
			return s, nil
		}
	}
	return Snapshot{}, ErrInvalid
}
