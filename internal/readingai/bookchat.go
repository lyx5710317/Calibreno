package readingai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"dalibre/internal/readingservice"
)

// TokenUsage is reported by the provider, not estimated from character counts.
type TokenUsage struct {
	Input    int64 `json:"prompt_tokens"`
	Output   int64 `json:"completion_tokens"`
	Total    int64 `json:"total_tokens"`
	Cached   int64 `json:"prompt_cache_hit_tokens"`
	Uncached int64 `json:"prompt_cache_miss_tokens"`
}

type bookPart struct {
	Type   string `json:"type"`
	FileID string `json:"file_id,omitempty"`
	Text   string `json:"text,omitempty"`
}

const bookInstruction = materialRule + answerStyle + "依据随附的整本书回答读者的问题。区分原文明写的内容、推测和谈话约定。默认不列章名，不用引号强调概念，不附出处清单。像向朋友讲书一样把重点串成自然的短段，别把排版或编号差异过度解读为作者用意。除非读者要求摘录、出处或标注，通常不直接引用，最多用一两处关键短语。需要核查时只附必要的短引及真实章名，不编造编号、页码或未写明的人物关系。材料里找不到答案时直接说明。history 和 memory 仅用于理解追问。"

// WithEffort deliberately leaves other providers' payloads untouched.
func (c Client) WithEffort(effort string) *Client {
	if c.SupportsBookFiles() {
		switch effort {
		case "off", "on", "low", "high", "max":
			c.effort = effort
		}
	}
	return &c
}

func (b *BookFile) Available() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.closed && b.client != nil && b.id != ""
}

func (b *BookFile) Prepare(question string, history []Exchange, effort string) (*Prepared, error) {
	if !b.Available() {
		return nil, ErrBookUnavailable
	}
	p, err := b.client.WithEffort(effort).PrepareChat(question, history)
	if err != nil {
		return nil, err
	}
	p.book = b
	return p, nil
}

func (b *BookFile) payload(view Preview, effort string, stream bool) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.client == nil || b.id == "" {
		return nil, ErrBookUnavailable
	}

	draft, err := json.Marshal(struct {
		History  []Exchange `json:"history,omitempty"`
		Memory   []Exchange `json:"memory,omitempty"`
		Question string     `json:"question"`
	}{view.History, view.Memory, view.Question})
	if err != nil {
		return nil, err
	}
	// Reference the book exactly once even after multiple follow-ups.
	parts := []bookPart{{Type: "file", FileID: b.id}, {Type: "text", Text: string(draft)}}
	msg := struct {
		Role    string     `json:"role"`
		Content []bookPart `json:"content"`
	}{"user", parts}
	req := map[string]any{"model": b.client.model, "messages": []any{message{"system", bookInstruction}, msg}, "stream": stream}
	applyEffort(req, effort)
	if stream {
		req["stream_options"] = map[string]bool{"include_usage": true}
	}
	return json.Marshal(req)
}

// Ask makes a single request. Only pass exchanges from this book session.
// A closed handle never triggers a silent re-upload.
func (b *BookFile) Ask(ctx context.Context, question string, history []Exchange, onText func(string)) (string, TokenUsage, error) {
	p, err := b.Prepare(question, history, "")
	if err != nil {
		return "", TokenUsage{}, err
	}
	return b.send(ctx, p.view, p.client.effort, onText)
}

func (b *BookFile) send(ctx context.Context, view Preview, effort string, onText func(string)) (string, TokenUsage, error) {
	var result strings.Builder
	var usage TokenUsage
	data, err := b.payload(view, effort, onText != nil)
	if err != nil {
		return "", usage, err
	}
	b.mu.Lock()
	if b.closed || b.active != nil {
		b.mu.Unlock()
		return "", usage, ErrBookUnavailable
	}
	ctx, stop := context.WithCancel(ctx)
	b.active = stop
	b.mu.Unlock()
	defer func() {
		stop()
		b.mu.Lock()
		b.active = nil
		b.mu.Unlock()
	}()
	emit := func(s string) {
		if s == "" || ctx.Err() != nil {
			return
		}
		result.WriteString(s)
		if onText != nil {
			onText(s)
		}
	}
	consume := func(data []byte, stream bool) error {
		var raw struct {
			Usage *TokenUsage `json:"usage"`
		}
		if json.Unmarshal(data, &raw) != nil {
			return readingservice.ErrInvalid
		}
		if raw.Usage != nil {
			usage = *raw.Usage
		}
		return decode(data, stream, emit)
	}
	err = b.client.endpoint.Do(ctx, http.MethodPost, []string{"chat", "completions"}, b.client.headers(), data, 4<<20, func(h http.Header, r io.Reader) error {
		if strings.HasPrefix(h.Get("Content-Type"), "text/event-stream") {
			return eventFrames(ctx, r, func(frame []byte) error { return consume(frame, true) })
		}
		body, e := io.ReadAll(r)
		if e != nil {
			return e
		}
		return consume(body, false)
	})
	if err != nil {
		return "", usage, err
	}
	if ctx.Err() != nil {
		return "", usage, ctx.Err()
	}
	if strings.TrimSpace(result.String()) == "" {
		return "", usage, readingservice.ErrInvalid
	}
	return result.String(), usage, nil
}

func applyEffort(req map[string]any, effort string) {
	switch effort {
	case "on":
		req["thinking"] = map[string]string{"type": "enabled"}
	case "off":
		req["thinking"] = map[string]string{"type": "disabled"}
	case "low", "high", "max":
		req["thinking"] = map[string]string{"type": "enabled"}
		req["reasoning_effort"] = effort
	}
}
