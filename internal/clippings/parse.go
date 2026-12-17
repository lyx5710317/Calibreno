// Package clippings previews Kindle exports and provides opt-in local archival.
package clippings

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

const MaxBytes = 16 << 20
const maxRecords = 50000

var ErrInvalid = errors.New("unreadable Kindle clippings export")

type Kind int

const (
	Unknown Kind = iota
	Highlight
	Note
	Bookmark
)

type Clip struct {
	Kind                      Kind
	Position, Time, Text, Raw string
	Local                     string // Optional local revision, never part of the fingerprint.
	Fingerprint               [32]byte
}

func (c Clip) CurrentText() string {
	if c.Local != "" {
		return c.Local
	}
	return c.Text
}

type Group struct {
	Source, Title, Author string
	Clips                 []Clip
}
type Preview struct {
	Groups                     []Group
	Count, Duplicates, Unknown int
}

var (
	authorSuffix = regexp.MustCompile(`^(.+?)\s*[\(（]([^()（）]+)[\)）]$`)
	englishKind  = regexp.MustCompile(`(?i)\b(highlight|note|bookmark)\b`)
	location     = regexp.MustCompile(`(?i)(?:\b(?:location|loc\.?|page)\s*#?\s*\d+|(?:位置|第)\s*#?\s*\d+)`)
)

func info(line string) (Kind, string, string) {
	prefix, ok := strings.CutPrefix(strings.TrimSpace(line), "-")
	if !ok {
		return Unknown, "", ""
	}
	parts := strings.Split(strings.ReplaceAll(prefix, "｜", "|"), "|")
	last := strings.TrimSpace(parts[len(parts)-1])
	stamp := ""
	if len(parts) > 1 && (strings.HasPrefix(strings.ToLower(last), "added ") || strings.HasPrefix(last, "添加") || strings.HasPrefix(last, "新增")) {
		stamp = last
		parts = parts[:len(parts)-1]
	}
	header := strings.TrimSpace(strings.Join(parts, "|"))
	var kind Kind
	switch strings.ToLower(englishKind.FindString(header)) {
	case "highlight":
		kind = Highlight
	case "note":
		kind = Note
	case "bookmark":
		kind = Bookmark
	default:
		switch {
		case strings.Contains(header, "标注") || strings.Contains(header, "標註") || strings.Contains(header, "划线") || strings.Contains(header, "畫線") || strings.Contains(header, "高亮"):
			kind = Highlight
		case strings.Contains(header, "笔记") || strings.Contains(header, "筆記"):
			kind = Note
		case strings.Contains(header, "书签") || strings.Contains(header, "書籤"):
			kind = Bookmark
		}
	}
	return kind, header, stamp
}

func parse(raw string) (string, Clip) {
	lines := strings.SplitN(raw, "\n", 3)
	title := strings.TrimSpace(lines[0])
	c := Clip{Raw: raw}
	if len(lines) > 1 {
		c.Kind, c.Position, c.Time = info(lines[1])
		if len(lines) > 2 {
			c.Text = strings.TrimSpace(lines[2])
		}
	}
	if c.Kind == Unknown || title == "" || (c.Kind != Bookmark && c.Text == "") {
		c.Kind = Unknown
		c.Text = raw
	}
	// Without a recognizable location, retain the original timestamp and
	// header to avoid merging unrelated notes containing the same words.
	source := []byte("kindle\x00" + title + "\x00")
	if c.Kind == Unknown || !location.MatchString(c.Position) {
		source = append(source, raw...)
	} else {
		source = append(source, byte(c.Kind))
		source = append(source, c.Position+"\x00"+c.Text...)
	}
	c.Fingerprint = sha256.Sum256(source)
	return title, c
}

type collector struct {
	Preview
	seen     map[[32]byte]bool
	bySource map[string]int
}

func newCollector() *collector {
	return &collector{seen: map[[32]byte]bool{}, bySource: map[string]int{}}
}

func (p *collector) add(raw, local string) [32]byte {
	label, c := parse(raw)
	c.Local = local
	if p.seen[c.Fingerprint] {
		p.Duplicates++
		return c.Fingerprint
	}
	p.seen[c.Fingerprint] = true
	if c.Kind == Unknown {
		p.Unknown++
		if !strings.Contains(raw, "\n") {
			label = ""
		}
	}
	i, ok := p.bySource[label]
	if !ok {
		g := Group{Source: label, Title: label}
		if m := authorSuffix.FindStringSubmatch(label); m != nil {
			g.Title, g.Author = strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
		}
		i = len(p.Groups)
		p.bySource[label] = i
		p.Groups = append(p.Groups, g)
	}
	p.Groups[i].Clips = append(p.Groups[i].Clips, c)
	p.Count++
	return c.Fingerprint
}

func Read(r io.Reader) (Preview, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return Preview{}, err
	}
	if len(data) > MaxBytes || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return Preview{}, ErrInvalid
	}
	s := strings.TrimPrefix(string(data), "\ufeff")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	p := newCollector()
	records := 0
	emit := func(raw string) error {
		raw = strings.Trim(strings.TrimPrefix(strings.Trim(raw, "\n"), "\ufeff"), "\n")
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		records++
		if records > maxRecords {
			return ErrInvalid
		}
		p.add(raw, "")
		return nil
	}
	start, at := 0, 0
	for line := range strings.SplitSeq(s, "\n") {
		if strings.TrimSpace(line) == "==========" {
			if err := emit(s[start:at]); err != nil {
				return Preview{}, err
			}
			start = min(len(s), at+len(line)+1)
		}
		at += len(line) + 1
	}
	if err := emit(s[start:]); err != nil {
		return Preview{}, err
	}
	if p.Count == 0 {
		return Preview{}, ErrInvalid
	}
	return p.Preview, nil
}
