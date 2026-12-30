package webdav

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"dalibre/internal/readingservice"
)

type mockDAV struct {
	t     *testing.T
	mu    sync.Mutex
	files map[string]string
	mode  string
	edits int
}

func tag(s string) string { return fmt.Sprintf("\"%x\"", sha256.Sum256([]byte(s))) }

const dir = "/阅读 空间/calibreno/v1/"

func (d *mockDAV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	user, pass, ok := r.BasicAuth()
	if !ok || user != "读者" || pass != "test-password" {
		w.WriteHeader(401)
		return
	}
	path := r.URL.Path
	if path != "/阅读 空间/calibreno/" && !strings.HasPrefix(path, dir) {
		d.t.Error("escaped collection", path)
		w.WriteHeader(403)
		return
	}
	body, exists := d.files[path]
	etag := tag(body)
	if d.mode == "path-tag" {
		// A server that changes validators on MOVE, but not on overwrite.
		etag = tag(path)
	} else if d.mode == "size-tag" {
		etag = fmt.Sprintf("\"%d\"", len(body))
	} else if d.mode == "coarse-time" {
		// First write crosses a clock boundary, second is in the same tick.
		etag = fmt.Sprintf("\"%d-%d\"", min(1, d.edits), len(body))
	}
	switch r.Method {
	case "MKCOL":
		if path == dir {
			w.WriteHeader(201)
		} else {
			w.WriteHeader(405)
		}
	case "PROPFIND":
		if r.Header.Get("Depth") != "0" {
			d.t.Error("unexpected depth")
		}
		href := r.URL.EscapedPath()
		if d.mode == "bad-ref" {
			href = "https://other.invalid" + href
		}
		w.WriteHeader(207)
		fmt.Fprintf(w, `<d:multistatus xmlns:d="DAV:"><d:response><d:href>%s</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`, href)
	case "PUT":
		if d.mode == "space" {
			w.WriteHeader(507)
			return
		}
		if d.mode != "ignore" && (exists && r.Header.Get("If-None-Match") == "*" || r.Header.Get("If-Match") != "" && (!exists || r.Header.Get("If-Match") != etag)) {
			w.WriteHeader(412)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if exists {
			d.edits++
		}
		d.files[path] = string(b)
		w.WriteHeader(201)
	case "GET":
		if !exists {
			w.WriteHeader(404)
			return
		}
		if d.mode == "weak" {
			etag = "W/" + etag
		}
		w.Header().Set("ETag", etag)
		if d.mode == "corrupt" {
			body += "corrupt"
		}
		io.WriteString(w, body)
	case "MOVE":
		dst, err := url.Parse(r.Header.Get("Destination"))
		if err != nil || dst.Host != r.Host || (dst.Path != path+"-moved" && dst.Path != dir+"block-test") || r.Header.Get("Overwrite") != "F" || !exists {
			w.WriteHeader(400)
			return
		}
		if d.mode == "move-fails" {
			w.WriteHeader(403)
			return
		}
		if _, exists := d.files[dst.Path]; exists {
			w.WriteHeader(412)
			return
		}
		delete(d.files, path)
		d.files[dst.Path] = body
		w.WriteHeader(201)
	case "DELETE":
		if !strings.HasPrefix(path, dir+"probe-") && !strings.HasPrefix(path, dir+"pending-") {
			d.t.Error("cleanup of a permanent object", path)
		}
		delete(d.files, path)
		w.WriteHeader(204)
	default:
		d.t.Error("unknown method", r.Method)
	}
}

func TestImmutablePublish(t *testing.T) {
	d := &mockDAV{t: t, files: make(map[string]string)}
	server := httptest.NewServer(d)
	defer server.Close()
	ep, err := readingservice.New(server.URL+"/阅读 空间/", true)
	if err != nil {
		t.Fatal(err)
	}
	client, err := New(ep, "读者", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	checked, err := client.Check(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode, body string
		want       error
	}{
		{"corrupt", "bad", readingservice.ErrInvalid},
		{"move-fails", "bad", readingservice.Status(403)},
		{"ok", "original", nil},
		{"ok", "duplicate", readingservice.Status(412)},
	} {
		d.mu.Lock()
		d.mode = tc.mode
		d.mu.Unlock()
		if err := checked.Publish(t.Context(), "block-test", []byte(tc.body)); !errors.Is(err, tc.want) {
			t.Fatal(tc.mode, err)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.files) != 1 || d.files[dir+"block-test"] != "original" {
		t.Fatal("left temporary uploads or replaced an existing object")
	}
}

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		mode string
		err  error
		safe bool
	}{
		{"ok", nil, true}, {"weak", nil, false}, {"ignore", nil, false}, {"path-tag", nil, false},
		{"size-tag", nil, false}, {"coarse-time", nil, false},
		{"space", readingservice.Status(507), false}, {"bad-ref", readingservice.ErrInvalid, false},
		{"move-fails", readingservice.Status(403), false}, {"corrupt", readingservice.ErrInvalid, false},
		{"auth", readingservice.Status(401), false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx := t.Context()
			d := &mockDAV{t: t, mode: tc.mode, files: map[string]string{dir + "existing": "keep"}}
			s := httptest.NewServer(d)
			defer s.Close()
			e, err := readingservice.New(s.URL+"/阅读 空间/", true)
			if err != nil {
				t.Fatal(err)
			}
			password := "test-password"
			if tc.mode == "auth" {
				password = "wrong"
			}
			c, err := New(e, "读者", password)
			if err != nil {
				t.Fatal(err)
			}
			checked, err := c.Check(ctx)
			if !errors.Is(err, tc.err) || checked.CanUpdate() != tc.safe {
				t.Fatalf("check %v, can update %v", err, checked.CanUpdate())
			}
			d.mu.Lock()
			if len(d.files) != 1 || d.files[dir+"existing"] != "keep" {
				t.Error("probe changed collection", d.files)
			}
			d.mu.Unlock()
			if err != nil {
				return
			}
			name := "中文 #1?.json"
			err = checked.Put(ctx, name, "", []byte("first"))
			if !tc.safe {
				if !errors.Is(err, ErrConditional) {
					t.Fatal("unsafe write", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, etag, err := c.Get(ctx, name)
			if err != nil || string(got) != "first" || !strong(etag) {
				t.Fatal(got, etag, err)
			}
			if err = checked.Put(ctx, name, etag, []byte("second")); err != nil {
				t.Fatal(err)
			}
			for _, old := range []string{etag, ""} {
				if err = checked.Put(ctx, name, old, []byte("stale")); !errors.Is(err, readingservice.Status(412)) {
					t.Fatal(err)
				}
			}
			got, _, err = c.Get(ctx, name)
			if err != nil || string(got) != "second" {
				t.Fatal("overwrote newer data")
			}
			if err = checked.Put(ctx, "../outside", "", nil); !errors.Is(err, readingservice.ErrEndpoint) {
				t.Fatal(err)
			}
			if err = checked.Put(ctx, name, "*", nil); !errors.Is(err, ErrConditional) {
				t.Fatal(err)
			}
		})
	}
}
