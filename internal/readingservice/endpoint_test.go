package readingservice

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestEndpoint(t *testing.T) {
	for _, s := range []string{"http://example.org", "http://127.0.0.1", "https://u:p@example.org", "https://x/?", "https://x/#", "https://x/a/../b", "https://x/%2E%2e", "https://x/a%2fb", "https://x/a%5cb", "https://x/%252e%252e", "https://x:77777", "file:///data", "https://x//z"} {
		if _, err := New(s, false); !errors.Is(err, ErrEndpoint) {
			t.Errorf("accepted %q", s)
		}
	}
	a, err := New("https://HOST:443/阅读 空间/", false)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := New("https://host/%E9%98%85%E8%AF%BB%20%E7%A9%BA%E9%97%B4", false)
	if a.Root() != b.Root() {
		t.Fatal(a.Root(), b.Root())
	}
	key := a.SecretKey("dav", "reader")
	if key != b.SecretKey("dav", "reader") || key == a.SecretKey("ai", "reader") || key == a.SecretKey("dav", "other") || strings.Contains(key, "reader") {
		t.Fatal("secret scoping")
	}
	for _, s := range []string{"..", "a/b", "a\\b", "%2f", "a\x00b"} {
		if _, err = a.URL("root", s); err == nil {
			t.Fatal(s)
		}
	}
	if u, err := a.URL("a #?%"); err != nil || !strings.HasSuffix(u, "/a%20%23%3F%25") {
		t.Fatal(u, err)
	}
}

func TestResponsePolicy(t *testing.T) {
	var calls atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer other.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, other.URL, 307)
		case "/credentials":
			http.Error(w, "private message", 401)
		default:
			w.Write([]byte("too large"))
		}
	}))
	defer s.Close()
	e, _ := New(s.URL, true)
	for path, want := range map[string]error{"redirect": Status(307), "credentials": Status(401), "size": ErrSize} {
		err := e.Do(t.Context(), "GET", []string{path}, http.Header{"Authorization": {"Bearer private"}}, nil, 4, nil)
		if !errors.Is(err, want) || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), s.URL) {
			t.Fatal(err)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("followed redirect")
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if !errors.Is(e.Do(ctx, "GET", nil, nil, nil, 4, nil), context.Canceled) {
		t.Fatal("ignored cancellation")
	}
}
