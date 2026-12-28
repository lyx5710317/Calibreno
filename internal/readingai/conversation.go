package readingai

import (
	"context"
	"strings"
	"unicode/utf8"

	"dalibre/internal/readingservice"
	"dalibre/internal/readingtext"
)

const (
	MaxParts   = readingtext.MaxParts
	MaxTurns   = 4
	MaxHistory = 8000
)

// Exchange is the only part of a past turn that can leave the device.
type Exchange struct {
	Mode     Mode   `json:"mode"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// PrepareTurn takes the newest contiguous context. Show any shortening in
// Preview, including the special case of one exceptionally long reply.
func (c *Client) PrepareTurn(mode Mode, question string, sources []Fragment, history []Exchange) (*Prepared, error) {
	p, err := c.Prepare(mode, question, sources)
	if err != nil {
		return nil, err
	}
	remaining := MaxHistory
	for i := len(history) - 1; i >= 0 && len(p.view.History) < MaxTurns; i-- {
		h := history[i]
		q := utf8.RuneCountInString(h.Question)
		if q > MaxQuestion || strings.TrimSpace(h.Answer) == "" || !utf8.ValidString(h.Question) || !utf8.ValidString(h.Answer) {
			return nil, ErrInput
		}
		size := q + utf8.RuneCountInString(h.Answer)
		if size > remaining {
			if len(p.view.History) > 0 {
				break
			}
			h.Answer = string([]rune(h.Answer)[:remaining-q-1]) + "…"
		}
		p.view.History = append([]Exchange{h}, p.view.History...)
		remaining -= size
	}
	return p, nil
}

func (c *Client) PrepareChapter(question string, parts []Fragment) (*Prepared, error) {
	if len(parts) < 2 {
		return c.Prepare(Summarize, question, parts)
	}
	if len(parts) > MaxParts {
		return nil, ErrInput
	}
	p := &Prepared{client: c, view: Preview{Mode: Summarize, Question: question, Model: c.model, Endpoint: c.endpoint.Root(), Requests: len(parts) + 1}}
	for i, part := range parts {
		if _, err := c.Prepare(Summarize, question, []Fragment{part}); err != nil {
			return nil, err
		}
		p.view.Sources = append(p.view.Sources, Source{ID: i + 1, Text: part.Text})
		p.locations = append(p.locations, part)
	}
	return p, nil
}

// SendWithProgress makes serial requests to the reviewed provider. Only the
// final answer streams to the reader. A partial chapter is never a success.
func (p *Prepared) SendWithProgress(ctx context.Context, onText func(string), progress func(int, int)) (Answer, error) {
	if p.view.Requests == 1 {
		return p.sendOne(ctx, onText)
	}
	summaries := make([]Fragment, 0, len(p.locations))
	for i, src := range p.locations {
		if err := ctx.Err(); err != nil {
			return Answer{}, err
		}
		if progress != nil {
			progress(i+1, p.view.Requests)
		}
		part, err := p.client.Prepare(Summarize, p.view.Question, []Fragment{src})
		if err != nil {
			return Answer{}, err
		}
		// A partial excerpt cannot answer a question about the whole
		// chapter. Don't also ask it for citations or a list of gaps.
		part.system = "这是全章摘要的中间步骤，只提取本段与问题相关的事实、人物、原有时间条件和因果转折。留待合并时回答问题，不列本段缺失的信息，不评价材料。限 150 字内，纯文本，不标编号。"
		answer, err := part.sendOne(ctx, nil)
		if err != nil {
			return Answer{}, err
		}
		// Save a short preview against the original range, never a second
		// copy of an entire chapter in the conversation.
		quote := src.Quote
		if quote == "" {
			quote = src.Text
		}
		if runes := []rune(quote); len(runes) > 160 {
			quote = string(runes[:159]) + "…"
		}
		src.Quote = quote
		src.Text = strings.TrimSpace(citation.ReplaceAllString(answer.Text, ""))
		if src.Text == "" {
			return Answer{}, readingservice.ErrInvalid
		}
		summaries = append(summaries, src)
	}
	if err := ctx.Err(); err != nil {
		return Answer{}, err
	}
	merge, err := p.client.Prepare(Summarize, p.view.Question, summaries)
	if err != nil {
		return Answer{}, err
	}
	merge.system = "材料是同一章按原顺序排列的各段摘要。先用各段互相补足信息，再按事件或论证顺序归纳，保留条件与转折。只写读者需要的结论并紧跟原段引用，如 [1]。不要逐段评论或把某一段的缺失当成全章缺失。整章仍无依据时才说明局限。较长回答用短段落，段间空一行。"
	if progress != nil {
		progress(p.view.Requests, p.view.Requests)
	}
	return merge.sendOne(ctx, onText)
}
