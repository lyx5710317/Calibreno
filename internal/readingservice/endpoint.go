// Package readingservice confines AI and WebDAV requests to a configured root.
package readingservice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"dalibre/internal/sysproxy"
)

var (
	ErrEndpoint = errors.New("invalid reading service address")
	ErrNetwork  = errors.New("reading service unavailable")
	ErrInvalid  = errors.New("invalid reading service response")
	ErrSize     = errors.New("reading service response too large")
)

type Status int

func (s Status) Error() string { return fmt.Sprintf("reading service HTTP %d", s) }

type Endpoint struct{ root url.URL }

// New only accepts plain HTTP for an explicitly selected loopback server.
func New(raw string, local bool) (Endpoint, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#") ||
		strings.HasSuffix(u.Host, ":") || strings.Contains(u.Host, "%") {
		return Endpoint{}, ErrEndpoint
	}
	host := strings.ToLower(u.Hostname())
	ip, _ := netip.ParseAddr(host)
	loopback := ip.IsLoopback() || host == "localhost"
	if loopback && !local || u.Scheme != "https" && !(u.Scheme == "http" && local && loopback) {
		return Endpoint{}, ErrEndpoint
	}
	// Never rely on DNS to keep an insecure service on this machine.
	if u.Scheme == "http" && host == "localhost" {
		host = "127.0.0.1"
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return Endpoint{}, ErrEndpoint
		}
		port = strconv.Itoa(int(n))
	}
	if port == "443" && u.Scheme == "https" || port == "80" && u.Scheme == "http" {
		port = ""
	}
	u.Host = host
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if ip.Is6() {
		u.Host = "[" + host + "]"
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	if path != "" {
		for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
			decoded, err := url.PathUnescape(part)
			if err != nil || !segment(decoded) {
				return Endpoint{}, ErrEndpoint
			}
		}
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	u.RawPath = ""
	return Endpoint{root: *u}, nil
}

func segment(s string) bool {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\") ||
		!utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return false
	}
	// Refuse a second layer of escaping that a proxy might decode again.
	for i := 0; i+2 < len(s); i++ {
		if s[i] == '%' {
			if _, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				return false
			}
		}
	}
	return true
}

func (e Endpoint) Root() string { return e.root.String() }
func (e Endpoint) SecretKey(service, account string) string {
	return fmt.Sprintf("reading-%x", sha256.Sum256([]byte(service+"\x00"+e.Root()+"\x00"+account)))
}

// URL accepts individual, decoded path segments. A final empty segment
// requests the collection with its trailing slash.
func (e Endpoint) URL(parts ...string) (string, error) {
	if e.root.Host == "" {
		return "", ErrEndpoint
	}
	u := e.root
	for i, part := range parts {
		if !(i == len(parts)-1 && part == "") && !segment(part) {
			return "", ErrEndpoint
		}
		u.Path += "/" + part
	}
	return u.String(), nil
}

var client = func() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = func(r *http.Request) (*url.URL, error) {
		host := r.URL.Hostname()
		if ip, _ := netip.ParseAddr(host); ip.IsLoopback() || host == "localhost" {
			return nil, nil
		}
		return sysproxy.Proxy(r)
	}
	return &http.Client{Timeout: 90 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}()

// Do never forwards credentials on redirects, nor returns the server's
// response body, request URL or a transport error as user-facing text.
func (e Endpoint) Do(ctx context.Context, method string, parts []string, headers http.Header, body []byte, limit int64, read func(http.Header, io.Reader) error) error {
	return e.do(ctx, method, parts, headers, body, limit, read, nil)
}

// ReadMetadata limits a file lookup and lets a provider distinguish its
// specific missing-file response from authorization and transient errors.
func (e Endpoint) ReadMetadata(ctx context.Context, parts []string, headers http.Header, read func(http.Header, io.Reader) error, missing func([]byte) bool) error {
	return e.do(ctx, http.MethodGet, parts, headers, nil, 64<<10, read, missing)
}

// VerifyAbsent accepts a 404 or a provider-specific missing-resource
// response. A generic bad request is never proof of deletion.
func (e Endpoint) VerifyAbsent(ctx context.Context, parts []string, headers http.Header, missing func([]byte) bool) error {
	err := e.do(ctx, http.MethodGet, parts, headers, nil, 64<<10, nil, missing)
	if errors.Is(err, Status(http.StatusNotFound)) {
		return nil
	}
	if err == nil {
		return ErrInvalid
	}
	return err
}

func (e Endpoint) do(ctx context.Context, method string, parts []string, headers http.Header, body []byte, limit int64, read func(http.Header, io.Reader) error, missing func([]byte) bool) error {
	target, err := e.URL(parts...)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return ErrEndpoint
	}
	for k, values := range headers {
		for _, v := range values {
			req.Header.Add(k, v)
		}
	}
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		return ErrNetwork
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if res.StatusCode == http.StatusBadRequest && missing != nil {
			const maxError = 4096
			b, err := io.ReadAll(io.LimitReader(res.Body, maxError+1))
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err == nil && len(b) <= maxError && missing(b) {
				return Status(http.StatusNotFound)
			}
		}
		return Status(res.StatusCode)
	}
	if res.ContentLength > limit {
		return ErrSize
	}
	r := &io.LimitedReader{R: res.Body, N: limit + 1}
	if read != nil {
		err = read(res.Header, r)
	} else {
		_, err = io.Copy(io.Discard, r)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if r.N == 0 {
		return ErrSize
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if err != nil && !errors.Is(err, ErrInvalid) {
		return ErrNetwork
	}
	return err
}
