//go:build !lite

package readerhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
)

// Snapshot reads precisely the revision shown in this reader. Opening the
// library path again could pick up a replacement file with the same name.
func (s *Session) Snapshot(ctx context.Context, limit int64) ([]byte, error) {
	if s == nil || s.file == nil || s.info.Size() <= 0 || s.info.Size() > limit || s.key.Fingerprint == "" {
		return nil, errors.New("book snapshot unavailable")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data := make([]byte, s.info.Size())
	if _, err := io.ReadFull(contextReader{ctx: ctx, reader: io.NewSectionReader(s.file, 0, s.info.Size())}, data); err != nil {
		return nil, err
	}
	hash := sha256.Sum256(data)
	st, err := s.file.Stat()
	if err != nil || st.Size() != s.info.Size() || hex.EncodeToString(hash[:]) != s.key.Fingerprint {
		return nil, errors.New("book revision changed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}
