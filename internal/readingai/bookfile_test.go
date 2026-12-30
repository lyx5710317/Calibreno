package readingai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dalibre/internal/readingservice"
)

func TestBookFileLifecycle(t *testing.T) {
	var uploads, questions, removed atomic.Int32
	c := mock(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("wrong credentials")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/files":
			uploads.Add(1)
			f, h, e := r.FormFile("file")
			if e != nil {
				t.Error(e)
				return
			}
			defer f.Close()
			content, _ := io.ReadAll(f)
			if string(content) != "fixture-original" || h.Filename != "reader.epub" || h.Header.Get("Content-Type") != "application/epub+zip" || r.FormValue("purpose") != "user_data" || r.FormValue("expires_after[seconds]") != "" || r.FormValue("expires_after[anchor]") != "" {
				t.Error("incorrect upload")
			}
			io.WriteString(w, `{"id":"file-123","created_at":100,"purpose":"user_data"}`)
		case "POST /v1/chat/completions":
			n := questions.Add(1)
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), "fixture-original") || strings.Count(string(body), "file-123") != 1 {
				t.Error("wrong book reference")
			}
			var req struct {
				Messages []struct {
					Role    string
					Content json.RawMessage
				}
				Reasoning string `json:"reasoning_effort"`
				Thinking  struct{ Type string }
				Stream    bool
			}
			if json.Unmarshal(body, &req) != nil || len(req.Messages) != 2 || req.Messages[1].Role != "user" {
				t.Error("bad envelope")
				return
			}
			var parts []bookPart
			if json.Unmarshal(req.Messages[1].Content, &parts) != nil || len(parts) != 2 || parts[0].FileID != "file-123" || parts[0].Type != "file" || parts[1].Type != "text" {
				t.Error("bad file parts")
				return
			}
			if n == 1 {
				if req.Stream || !strings.Contains(parts[1].Text, "问题一") {
					t.Error("bad question")
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"签收人"}}],"usage":{"prompt_tokens":30,"completion_tokens":4,"total_tokens":34}}`)
				return
			}
			if !req.Stream || req.Reasoning != "low" || req.Thinking.Type != "enabled" || !strings.Contains(parts[1].Text, "签收人") || !strings.Contains(parts[1].Text, "追问") {
				t.Error("follow-up lost history or effort")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"林荔"}}]}`+"\n\ndata: "+`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":8,"total_tokens":28}}`+"\n\ndata: [DONE]\n\n")
		case "DELETE /v1/files/file-123":
			removed.Add(1)
			io.WriteString(w, `{"id":"file-123","deleted":true}`)
		case "GET /v1/files/file-123":
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"file_id does not exist or is not created under your account (request_id: sample)"}}`)
		default:
			t.Error("unexpected endpoint", r.URL.Path)
			w.WriteHeader(404)
		}
	})
	ctx := t.Context()
	c.model = "deepseek-flash"
	if _, e := c.UploadBook(ctx, "epub", []byte("fixture-original")); e == nil || uploads.Load() != 0 {
		t.Fatal("custom endpoint accepted")
	}
	b, e := c.uploadBook(ctx, "epub", []byte("fixture-original"))
	if e != nil || !b.Available() {
		t.Fatal(e)
	}
	ref := b.Reference()
	if _, err := c.openBookReference("file-other" + strings.TrimPrefix(ref, "file-123")); err == nil {
		t.Fatal("tampered reference accepted")
	}
	other := *c
	other.key = "different"
	if _, err := other.openBookReference(ref); err == nil || other.BookAccount() == c.BookAccount() {
		t.Fatal("credential change accepted")
	}
	b, e = c.openBookReference(ref)
	if e != nil {
		t.Fatal(e)
	}
	text, u, e := b.Ask(ctx, "问题一", nil, nil)
	if e != nil || u.Total != 34 || text != "签收人" {
		t.Fatal("first question", e)
	}
	b.client.effort = "low"
	p, e := b.Prepare("追问", []Exchange{{Mode: Ask, Question: "问题一", Answer: text}}, "low")
	if e != nil || p.Preview().Requests != 1 {
		t.Fatal(e)
	}
	if _, e = p.WithKey("other"); !errors.Is(e, ErrBookUnavailable) {
		t.Fatal("changed credentials")
	}
	p, e = p.WithKey("test-key")
	if e != nil {
		t.Fatal(e)
	}
	var out strings.Builder
	answer, e := p.Send(ctx, func(part string) { out.WriteString(part) })
	if e != nil || answer.Text != "林荔" || out.String() != answer.Text {
		t.Fatal("bad stream", e)
	}
	if err := b.Close(ctx); err != nil {
		t.Fatal("deletion failed", err)
	}
	if b.Close(ctx) != nil || b.Available() || b.VerifyRemoved(ctx) != nil {
		t.Fatal("repeated close must be idempotent")
	}
	if _, e = p.Send(ctx, nil); !errors.Is(e, ErrBookUnavailable) {
		t.Fatal("closed preview sent")
	}
	if uploads.Load() != 1 || questions.Load() != 2 || removed.Load() != 1 {
		t.Fatal("unexpected repeated requests")
	}
}

func TestBookFileFailClosed(t *testing.T) {
	var requests atomic.Int32
	c := mock(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.Method {
		case "POST":
			io.WriteString(w, `{"id":"bad-ttl","created_at":100,"expires_at":3701,"purpose":"user_data"}`)
		case "DELETE":
			io.WriteString(w, `{"id":"bad-ttl","deleted":true}`)
		case "GET":
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"bad request"}}`)
		}
	})
	ctx := t.Context()
	for _, v := range []string{"", "  ", "\x00", "\xff"} {
		if _, e := c.uploadBook(ctx, "txt", []byte(v)); !errors.Is(e, ErrInput) {
			t.Fatal("malformed text")
		}
	}
	if _, e := c.uploadBook(ctx, "pdf", []byte("text")); !errors.Is(e, ErrInput) {
		t.Fatal("unexpected format")
	}
	if _, e := c.uploadBook(ctx, "txt", []byte("fixture")); !errors.Is(e, readingservice.ErrInvalid) || requests.Load() != 2 {
		t.Fatal("invalid lifetime did not trigger cleanup", e)
	}
	b := &BookFile{client: c, id: "bad-ttl", closed: true}
	if _, _, e := b.Ask(ctx, "hello", nil, nil); !errors.Is(e, ErrBookUnavailable) || requests.Load() != 2 {
		t.Fatal("closed book sent")
	}
	if b.Close(ctx) != nil || b.VerifyRemoved(ctx) == nil {
		t.Fatal("generic failure accepted as proof of deletion")
	}
}

func TestBookFileCloseCancelsResponse(t *testing.T) {
	started := make(chan struct{})
	timeout, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	c := mock(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "DELETE" {
			io.WriteString(w, `{"id":"sample","deleted":true}`)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
		case <-timeout.Done():
		}
	})
	b := &BookFile{client: c, id: "sample"}
	done := make(chan error, 1)
	go func() { _, _, err := b.Ask(timeout, "question", nil, nil); done <- err }()
	select {
	case <-started:
	case <-timeout.Done():
		t.Fatal("no request")
	}
	if e := b.Close(timeout); e != nil {
		t.Fatal(e)
	}
	if e := <-done; e == nil || timeout.Err() != nil {
		t.Fatal("response not cancelled")
	}
}

func TestBookFileProviderAndEffort(t *testing.T) {
	ep, err := readingservice.New("https://api.deepseek.com", false)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(ep, "key", "deepseek-flash")
	if err != nil || !c.SupportsBookFiles() {
		t.Fatal("missing file capability")
	}
	for _, k := range []string{"off", "low", "high", "max"} {
		m := map[string]any{}
		applyEffort(m, c.WithEffort(k).effort)
		if k == "off" {
			if m["thinking"].(map[string]string)["type"] != "disabled" || m["reasoning_effort"] != nil {
				t.Fatal("off not respected")
			}
		} else if m["reasoning_effort"] != k {
			t.Fatal("wrong effort", k)
		}
	}
	if c.WithEffort("unknown").effort != "" || c.effort != "" {
		t.Fatal("unexpected mutation")
	}
	c.model = "custom"
	if c.SupportsBookFiles() || c.WithEffort("high").effort != "" {
		t.Fatal("custom model gained file capability")
	}
}
