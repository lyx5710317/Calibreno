package readingai

import (
	"context"
	"strings"
	"unicode/utf8"

	"dalibre/internal/readingrecord"
	"dalibre/internal/readingservice"
	"dalibre/internal/readingtext"
)

const (
	MaxParts   = readingtext.MaxParts
	MaxTurns   = 4
	MaxHistory = 8000
)

// Exchange is the only part of a past turn that can leave the device.
type Exchange = readingrecord.Exchange

// PrepareChat never attaches book data. Callers supply only earlier Chat
// turns from the same conversation, since Exchange has no local metadata.
func (c *Client) PrepareChat(question string, history []Exchange) (*Prepared, error) {
	if !readingrecord.ValidChatQuestion(question) {
		return nil, ErrInput
	}
	p := &Prepared{client: c, chat: true, system: chatInstruction, view: Preview{
		Requests: 1, Endpoint: c.endpoint.Root(), Model: c.model, Mode: Ask, Question: question,
	}}
	return p.withHistory(history)
}

// PrepareTurn takes the newest contiguous context. Show any shortening in
// Preview, including the special case of one exceptionally long reply.
func (c *Client) PrepareTurn(mode Mode, question string, sources []Fragment, history []Exchange) (*Prepared, error) {
	p, err := c.Prepare(mode, question, sources)
	if err != nil {
		return nil, err
	}
	return p.withHistory(history)
}

// WithHistory returns a separate snapshot for a read-so-far follow-up.
// The caller checks book identity, permissions and the current reading
// boundary before passing only the contiguous compatible exchanges here.
func (p *Prepared) WithHistory(history []Exchange) (*Prepared, error) {
	if p == nil || p.historyScope != ReadSoFar || p.view.Requests != 1 {
		return nil, ErrInput
	}
	next := *p
	return next.withHistory(history)
}

func (p *Prepared) withHistory(history []Exchange) (*Prepared, error) {
	p.view.History, p.view.Memory = nil, nil
	// Earlier turns may contribute excerpts, so validate them too.
	for _, h := range history {
		if p.chat {
			if !h.ValidChat() {
				return nil, ErrInput
			}
		} else if !validReadingExchange(h) {
			return nil, ErrInput
		}
	}
	remaining := MaxHistory
	for i := len(history) - 1; i >= 0 && len(p.view.History) < MaxTurns; i-- {
		h := history[i]
		q := utf8.RuneCountInString(h.Question)
		size := q + utf8.RuneCountInString(h.Answer)
		if size > remaining {
			if len(p.view.History) > 0 {
				break
			}
			recent := history[max(0, len(history)-MaxTurns):]
			h.Answer = excerpt(h.Answer, remaining-q, memoryTerms(p.view.Question, recent))
			size = remaining
		}
		p.view.History = append([]Exchange{h}, p.view.History...)
		remaining -= size
	}
	start := len(history) - len(p.view.History)
	p.view.Memory = earlierMemory(p.view.Question, history[:start], p.view.History, remaining, p.chat)
	return p, nil
}

func (c *Client) PrepareChapter(question string, parts []Fragment) (*Prepared, error) {
	return c.PrepareChapterTurn(Summarize, question, parts)
}

// PrepareChapterTurn can answer a question from condensed evidence or
// summarize the whole chapter. A translation, for instance, cannot be
// produced faithfully from condensed fragments.
func (c *Client) PrepareChapterTurn(mode Mode, question string, parts []Fragment) (*Prepared, error) {
	if mode != Summarize && mode != Ask {
		return nil, ErrInput
	}
	if len(parts) < 2 {
		p, err := c.Prepare(mode, question, parts)
		if err != nil {
			return nil, err
		}
		p.historyScope = Chapter
		return p, nil
	}
	if len(parts) > MaxParts {
		return nil, ErrInput
	}
	p := &Prepared{client: c, historyScope: Chapter, view: Preview{Mode: mode, Question: question, Model: c.model, Endpoint: c.endpoint.Root(), Requests: len(parts) + 1}}
	for i, part := range parts {
		if _, err := c.Prepare(mode, question, []Fragment{part}); err != nil {
			return nil, err
		}
		p.view.Sources = append(p.view.Sources, Source{ID: i + 1, Text: part.Text})
		p.locations = append(p.locations, part)
	}
	return p, nil
}

// The intermediate request uses the question to select evidence. Its own
// output format and budget are independent of the final answer's style.
func chapterExtraction(mode Mode) string {
	task := "概括本段的关键事件或论点。保留前提、例外、转折和结果，不列本段缺失的信息。"
	if mode == Ask {
		task = "提取与 question 相关的事实、反常细节、重复意象或关键措辞。无关时只写「本段无相关线索」。不推断后文，不提出批注。"
	}
	return "这是章节阅读的中间步骤。用 question 确定关注点，留待合并时回答问题。" + task +
		"先用一两句转述，写清谁在何时以什么身份做了什么，把约定和实际行动分开，保留否定词及前后变化。" +
		"再逐字摘录一至两处最有用的连续短句，保留原语言，每处另起一行，以 > 开头。不要添加引号、省略号或编号。总计限 150 字内。"
}

// Verify each marked quote against the reviewed text of this part alone.
// The local original in Fragment.Quote may contain text the reader removed.
func chapterEvidence(text, reviewed string) string {
	text = citation.ReplaceAllString(text, "")
	var out strings.Builder
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if quote, marked := strings.CutPrefix(line, ">"); marked {
			quote = strings.TrimSpace(quote)
			if quote == "" || !strings.Contains(reviewed, quote) {
				continue
			}
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(line)
	}
	return out.String()
}

func chapterMerge(mode Mode) string {
	task := summaryEvidence + "按事件或论证的脉络概括全章，交代前提、关键转折及结果。较长回答默认用短段落，段间空一行。"
	if mode == Ask {
		task = "回答 question。分析伏笔时核对后段是否已有解释，区分可见细节与推测，证据不足时不凑数，不编造后文。" + annotationRule
	}
	return questionRule + "材料按本章原顺序排列。先用各段互相补足信息，整章仍无依据时才说明局限。" +
		"按时间核对同一人物的身份与行动、条件的变化和后文的更正。保留限定和否定，区分约定与实际结果，先后发生不等于因果。" +
		"在关键结论的段末合并标明来源编号，如 [1]，跨段结论标出各处依据。只有行首 > 后面的文字是核对过的原句，可逐字短引。其余都是转述，不得当作原话。缺少原句时用自己的话概括并注明编号。" + task
}

// SendWithProgress makes serial requests to the reviewed provider. Only the
// final answer streams to the reader. A partial chapter is never a success.
func (p *Prepared) SendWithProgress(ctx context.Context, onText func(string), progress func(int, int)) (Answer, error) {
	if p.view.Requests == 1 {
		return p.sendOne(ctx, onText)
	}
	summaries := make([]Fragment, 0, len(p.locations))
	remaining := MaxText
	for i, src := range p.locations {
		if err := ctx.Err(); err != nil {
			return Answer{}, err
		}
		if progress != nil {
			progress(i+1, p.view.Requests)
		}
		part, err := p.client.Prepare(p.view.Mode, p.view.Question, []Fragment{src})
		if err != nil {
			return Answer{}, err
		}
		part.system = chapterExtraction(p.view.Mode)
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
		src.Text = chapterEvidence(answer.Text, src.Text)
		// Reserve at least one code point per outstanding summary. Once
		// the merge cannot fit, stop before any more billable requests.
		remaining -= utf8.RuneCountInString(src.Text)
		if src.Text == "" || remaining < len(p.locations)-i-1 {
			return Answer{}, readingservice.ErrInvalid
		}
		summaries = append(summaries, src)
	}
	if err := ctx.Err(); err != nil {
		return Answer{}, err
	}
	merge, err := p.client.Prepare(p.view.Mode, p.view.Question, summaries)
	if err != nil {
		return Answer{}, err
	}
	merge.system = chapterMerge(p.view.Mode)
	// Each extraction remains local to one passage. Only the final request
	// receives the excerpt the reader reviewed alongside this chapter.
	merge.historyScope, merge.view.Memory = Chapter, p.view.Memory
	if progress != nil {
		progress(p.view.Requests, p.view.Requests)
	}
	return merge.sendOne(ctx, onText)
}
