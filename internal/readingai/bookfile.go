package readingai

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"dalibre/internal/readingservice"
)

// File support is independent of Chat Completions compatibility. Never send
// a book to an unrecognised provider to discover its capabilities.
func (c *Client) SupportsBookFiles() bool {
	if c == nil || c.model != "deepseek-flash" {
		return false
	}
	switch c.endpoint.Root() {
	case "https://api.deepseek.com", "https://api.deepseek.com/v1":
		return true
	}
	return false
}

const (
	// MaxBookBytes caps the original before it is copied for the upload.
	MaxBookBytes = 32 << 20
)

var (
	ErrBookUnavailable = errors.New("reading file unavailable")
	bookIDPattern      = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,192}$`)
)

// BookFile is a reusable file reference. Unlinking a window is local.
// Close is reserved for an explicit deletion or an uncommitted upload.
type BookFile struct {
	client *Client
	id     string

	mu              sync.Mutex
	closed, deleted bool
	active          context.CancelFunc
	remove          sync.Mutex
}

type fileInfo struct {
	ID      string `json:"id"`
	Purpose string `json:"purpose"`
	Created int64  `json:"created_at"`
	Expires int64  `json:"expires_at"`
}

func fileResult(out any) func(http.Header, io.Reader) error {
	return func(_ http.Header, r io.Reader) error {
		b, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		if json.Unmarshal(b, out) != nil {
			return readingservice.ErrInvalid
		}
		return nil
	}
}

// UploadBook is only for a user-authorized file. A neutral, fixed filename
// avoids sending local paths and library metadata in multipart headers.
func (c *Client) UploadBook(ctx context.Context, format string, data []byte) (*BookFile, error) {
	if !c.SupportsBookFiles() || c.key == "" {
		return nil, ErrInput
	}
	return c.uploadBook(ctx, format, data)
}

func (c *Client) uploadBook(ctx context.Context, format string, data []byte) (*BookFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > MaxBookBytes {
		return nil, ErrInput
	}
	switch format {
	case "txt":
		if len(data) > 8<<20 || !utf8.Valid(data) || len(bytes.TrimSpace(data)) == 0 || bytes.IndexByte(data, 0) >= 0 {
			return nil, ErrInput
		}
	case "epub", "mobi":
	default:
		return nil, ErrInput
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("purpose", "user_data"); err != nil {
		return nil, err
	}
	contentType := map[string]string{"txt": "text/plain", "epub": "application/epub+zip", "mobi": "application/x-mobipocket-ebook"}[format]
	f, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="reader.` + format + `"`},
		"Content-Type":        {contentType},
	})
	if err != nil {
		return nil, err
	}
	if _, err = f.Write(data); err != nil {
		return nil, err
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	headers := c.headers()
	headers.Set("Content-Type", w.FormDataContentType())

	var info fileInfo
	err = c.endpoint.Do(ctx, http.MethodPost, []string{"files"}, headers, buf.Bytes(), 64<<10, fileResult(&info))
	if err != nil {
		return nil, err
	}
	if !bookIDPattern.MatchString(info.ID) {
		return nil, readingservice.ErrInvalid
	}
	book := &BookFile{client: c, id: info.ID}
	if info.Purpose != "user_data" || info.Created <= 0 || info.Expires != 0 {
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return nil, errors.Join(readingservice.ErrInvalid, book.Close(clean))
	}
	return book, nil
}

// Close revokes local access immediately. A failed remote removal may be
// retried, without permitting further questions against the file.
func (b *BookFile) Close(ctx context.Context) error {
	if b == nil {
		return nil
	}
	b.remove.Lock()
	defer b.remove.Unlock()
	b.mu.Lock()
	if b.deleted {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	if b.active != nil {
		b.active()
	}
	b.mu.Unlock()
	if b.client == nil || b.id == "" {
		return ErrBookUnavailable
	}
	var reply struct {
		ID      string
		Deleted bool
	}
	err := b.client.endpoint.Do(ctx, http.MethodDelete, []string{"files", b.id}, b.client.headers(), nil, 64<<10, fileResult(&reply))
	if err == nil && (!reply.Deleted || reply.ID != b.id) {
		return readingservice.ErrInvalid
	}
	if err != nil && !errors.Is(err, readingservice.Status(http.StatusNotFound)) {
		return err
	}
	b.mu.Lock()
	b.deleted = true
	b.mu.Unlock()
	return nil
}

// VerifyRemoved checks only this upload. Listing the account's files is
// unnecessary and could expose unrelated documents.
func (b *BookFile) VerifyRemoved(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.closed || b.client == nil || b.id == "" {
		return ErrInput
	}
	err := b.client.endpoint.VerifyAbsent(ctx, []string{"files", b.id}, b.client.headers(), func(body []byte) bool {
		// DeepSeek returns 400 for a previously accessible, deleted file.
		// Accept this ambiguous "missing or not yours" only after a
		// matching acknowledgement from DELETE using this same client.
		return b.deleted && missingBook(body)
	})
	if err == nil {
		b.deleted = true
	}
	return err
}

// Namespace persisted references by the actual credential, including shared
// PDF credentials. Only a one-way identifier goes into the local database.
func (c *Client) BookAccount() string {
	if c == nil || c.key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("calibreno:deepseek:files:v1\x00" + c.key))
	return hex.EncodeToString(sum[:])
}

func (b *BookFile) Reference() string {
	mac := hmac.New(sha256.New, []byte(b.client.key))
	mac.Write([]byte("calibreno:book:v1\x00" + b.id))
	return b.id + "." + hex.EncodeToString(mac.Sum(nil))
}

// A locally corrupted file list must never target arbitrary account files.
func (c *Client) OpenBookReference(ref string) (*BookFile, error) {
	if !c.SupportsBookFiles() || c.key == "" {
		return nil, ErrInput
	}
	return c.openBookReference(ref)
}
func (c *Client) openBookReference(ref string) (*BookFile, error) {
	id, _, ok := strings.Cut(ref, ".")
	if !ok || !bookIDPattern.MatchString(id) {
		return nil, ErrInput
	}
	b := &BookFile{client: c, id: id}
	if !hmac.Equal([]byte(ref), []byte(b.Reference())) {
		return nil, ErrBookUnavailable
	}
	return b, nil
}
func missingBook(body []byte) bool {
	var reply struct{ Error struct{ Message string } }
	if json.Unmarshal(body, &reply) != nil {
		return false
	}
	msg, _, _ := strings.Cut(reply.Error.Message, " (request_id:")
	return msg == "file_id does not exist or is not created under your account"
}

// Check fetches only this file's metadata. A network failure never means
// the upload is missing and must not authorize a replacement.
func (b *BookFile) Check(ctx context.Context) error {
	if !b.Available() {
		return ErrBookUnavailable
	}
	var info fileInfo
	err := b.client.endpoint.ReadMetadata(ctx, []string{"files", b.id}, b.client.headers(), fileResult(&info), missingBook)
	if errors.Is(err, readingservice.Status(http.StatusNotFound)) {
		return ErrBookUnavailable
	}
	if err != nil {
		return err
	}
	if info.ID != b.id || info.Purpose != "user_data" || info.Expires != 0 {
		return readingservice.ErrInvalid
	}
	return nil
}
