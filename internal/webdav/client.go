// Package webdav handles Calibreno's private collection beneath a selected
// WebDAV root. All object names are decoded path components.
package webdav

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"dalibre/internal/readingservice"
)

const responseLimit = 1 << 20

var ErrConditional = errors.New("WebDAV conditional updates unavailable")

type Client struct {
	endpoint readingservice.Endpoint
	auth     string
}

func New(endpoint readingservice.Endpoint, user, password string) (*Client, error) {
	if strings.ContainsAny(user, ":\r\n\x00") {
		return nil, readingservice.ErrEndpoint
	}
	c := &Client{endpoint: endpoint}
	if user != "" || password != "" {
		c.auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
	}
	return c, nil
}
func (c *Client) headers() http.Header {
	h := make(http.Header)
	if c.auth != "" {
		h.Set("Authorization", c.auth)
	}
	return h
}
func path(parts ...string) []string { return append([]string{"calibreno", "v1"}, parts...) }

type multiStatus struct {
	XMLName   xml.Name `xml:"DAV: multistatus"`
	Responses []struct {
		Href       string `xml:"DAV: href"`
		Properties []struct {
			Status     string    `xml:"DAV: status"`
			Collection *struct{} `xml:"DAV: prop>resourcetype>collection"`
		} `xml:"DAV: propstat"`
	} `xml:"DAV: response"`
}

// A 405 on MKCOL is common for existing collections. Always verify the exact
// resource before proceeding, including on a successful MKCOL.
func (c *Client) collection(ctx context.Context, parts []string) error {
	err := c.endpoint.Do(ctx, "MKCOL", parts, c.headers(), nil, responseLimit, nil)
	if err != nil && !errors.Is(err, readingservice.Status(http.StatusMethodNotAllowed)) {
		return err
	}
	target, _ := c.endpoint.URL(parts...)
	u, _ := url.Parse(target)
	h := c.headers()
	h.Set("Depth", "0")
	h.Set("Content-Type", "application/xml; charset=utf-8")
	body := []byte(`<propfind xmlns="DAV:"><prop><resourcetype/></prop></propfind>`)
	return c.endpoint.Do(ctx, "PROPFIND", parts, h, body, responseLimit, func(_ http.Header, r io.Reader) error {
		b, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		var list multiStatus
		if xml.Unmarshal(b, &list) != nil || len(list.Responses) != 1 {
			return readingservice.ErrInvalid
		}
		item := list.Responses[0]
		ref, err := url.Parse(item.Href)
		if err != nil || ref.User != nil || ref.Opaque != "" || !strings.HasPrefix(ref.Path, "/") ||
			strings.ContainsAny(item.Href, "?#") || ref.Host != "" && !ref.IsAbs() {
			return readingservice.ErrInvalid
		}
		if ref.IsAbs() && (ref.Scheme != u.Scheme || !strings.EqualFold(ref.Host, u.Host)) {
			return readingservice.ErrInvalid
		}
		if strings.TrimSuffix(ref.EscapedPath(), "/") != strings.TrimSuffix(u.EscapedPath(), "/") {
			return readingservice.ErrInvalid
		}
		for _, p := range item.Properties {
			status := strings.Fields(p.Status)
			if len(status) > 1 && status[1] == "200" && p.Collection != nil {
				return nil
			}
		}
		return readingservice.ErrInvalid
	})
}

// Get reads small sync records, keeping their validator for a conditional PUT.
func (c *Client) Get(ctx context.Context, name string) (data []byte, etag string, err error) {
	if name == "" {
		return nil, "", readingservice.ErrEndpoint
	}
	err = c.endpoint.Do(ctx, http.MethodGet, path(name), c.headers(), nil, responseLimit, func(h http.Header, r io.Reader) error {
		etag = h.Get("ETag")
		var e error
		data, e = io.ReadAll(r)
		return e
	})
	if err != nil {
		return nil, "", err
	}
	return data, etag, nil
}

func strong(etag string) bool {
	if len(etag) < 2 || len(etag) > 1024 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		return false
	}
	for _, r := range etag[1 : len(etag)-1] {
		if r < 0x21 || r == '"' || r == 0x7f {
			return false
		}
	}
	return true
}

func (c *Client) put(ctx context.Context, name, previous string, data []byte) error {
	if name == "" {
		return readingservice.ErrEndpoint
	}
	if len(data) > responseLimit {
		return readingservice.ErrSize
	}
	h := c.headers()
	h.Set("Content-Type", "application/octet-stream")
	switch {
	case previous == "":
		h.Set("If-None-Match", "*")
	case strong(previous):
		h.Set("If-Match", previous)
	default:
		return ErrConditional
	}
	return c.endpoint.Do(ctx, http.MethodPut, path(name), h, data, responseLimit, nil)
}

func (c *Client) move(ctx context.Context, from, to string) error {
	dst, err := c.endpoint.URL(path(to)...)
	if err != nil {
		return err
	}
	h := c.headers()
	h.Set("Destination", dst)
	h.Set("Overwrite", "F")
	return c.endpoint.Do(ctx, "MOVE", path(from), h, nil, responseLimit, nil)
}

type Checked struct {
	client      *Client
	conditional bool
}

func (c *Checked) CanUpdate() bool { return c != nil && c.conditional }

func (c *Checked) Get(ctx context.Context, name string) ([]byte, string, error) {
	return c.client.Get(ctx, name)
}

// Put returns HTTP 412 on races. The caller must read the remote version
// again and resolve conflicts before making another attempt.
func (c *Checked) Put(ctx context.Context, name, previous string, data []byte) error {
	if !c.CanUpdate() {
		return ErrConditional
	}
	return c.client.put(ctx, name, previous, data)
}

// Publish verifies a disposable upload before moving it into the immutable
// namespace. The caller also verifies the final name, including after a race.
func (c *Checked) Publish(ctx context.Context, name string, data []byte) error {
	tmp := "pending-" + rand.Text()
	if err := c.Put(ctx, tmp, "", data); err != nil {
		return err
	}
	verify, _, err := c.Get(ctx, tmp)
	if err == nil && !bytes.Equal(verify, data) {
		err = readingservice.ErrInvalid
	}
	if err == nil {
		err = c.client.move(ctx, tmp, name)
	}
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = c.client.endpoint.Do(cleanup, http.MethodDelete, path(tmp), c.client.headers(), nil, responseLimit, nil)
	}
	return err
}

// Check verifies the actual server with random, disposable data. No local
// book metadata or reading progress is submitted by this operation.
func (c *Client) Check(ctx context.Context) (checked *Checked, err error) {
	for _, folder := range [][]string{{"calibreno", ""}, path("")} {
		if err = c.collection(ctx, folder); err != nil {
			return nil, err
		}
	}
	var token [24]byte
	if _, err = rand.Read(token[:]); err != nil {
		return nil, readingservice.ErrNetwork
	}
	name := "probe-" + hex.EncodeToString(token[:])
	payload := token[:]
	if err = c.put(ctx, name, "", payload); err != nil {
		return nil, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		e := c.endpoint.Do(cleanup, http.MethodDelete, path(name), c.headers(), nil, responseLimit, nil)
		if e != nil && !errors.Is(e, readingservice.Status(http.StatusNotFound)) && err == nil {
			checked, err = nil, e
		}
	}()
	got, tag, err := c.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(got, payload) {
		return nil, readingservice.ErrInvalid
	}
	safe := strong(tag)
	if safe {
		for _, attempt := range []string{"", `"stale-` + name + `"`} {
			e := c.put(ctx, name, attempt, payload)
			if errors.Is(e, readingservice.Status(http.StatusPreconditionFailed)) {
				continue
			}
			if e != nil && !errors.Is(e, readingservice.Status(http.StatusNotImplemented)) &&
				!errors.Is(e, readingservice.Status(http.StatusBadRequest)) {
				return nil, e
			}
			safe = false
			break
		}
	}
	// Moving from 20% to 80% can produce equal-length JSON. Try two
	// consecutive edits in case the first straddles a timestamp boundary.
	previous := tag
	for i := 0; safe && i < 2; i++ {
		payload[i] ^= 1
		if err = c.put(ctx, name, previous, payload); err != nil {
			return nil, err
		}
		// Check the same URL before MOVE. Some servers change the ETag
		// only on rename, leaving a stale If-Match valid after an edit.
		updated, updatedTag, err := c.Get(ctx, name)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(updated, payload) {
			return nil, readingservice.ErrInvalid
		}
		safe = strong(updatedTag) && updatedTag != previous && updatedTag != tag
		previous = updatedTag
	}
	dst := name + "-moved"
	if err = c.move(ctx, name, dst); err != nil {
		return nil, err
	}
	name = dst
	got, newTag, err := c.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(got, payload) {
		return nil, readingservice.ErrInvalid
	}
	return &Checked{client: c, conditional: safe && strong(newTag) && newTag != tag}, nil
}
