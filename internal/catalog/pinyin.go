package catalog

import (
	"strings"
	"sync"
	"unicode"

	"github.com/mozillazg/go-unidecode"

	"dalibre/internal/calibre"
)

// Index individual fields by their text, never by a library-local numeric ID.
// A bounded FIFO keeps typing cheap without persisting book metadata.
type phoneticKey struct{ full, initials string }

const keyLimit = 32768

var phonetics = struct {
	sync.Mutex
	byText map[string]phoneticKey
	fifo   []string
	next   int
}{byText: make(map[string]phoneticKey)}

func searchKey(s string) phoneticKey {
	if len(s) > 4096 {
		return buildSearchKey(s)
	}
	phonetics.Lock()
	defer phonetics.Unlock()
	if k, ok := phonetics.byText[s]; ok {
		return k
	}
	k := buildSearchKey(s)
	if len(phonetics.fifo) == keyLimit {
		delete(phonetics.byText, phonetics.fifo[phonetics.next])
		phonetics.fifo[phonetics.next] = s
		phonetics.next = (phonetics.next + 1) % keyLimit
	} else {
		phonetics.fifo = append(phonetics.fifo, s)
	}
	phonetics.byText[s] = k
	return k
}

// Unidecode gives a single reading per character. Override frequent phrases
// before transliterating. This is a search aid, not a pronunciation dictionary.
var readings = strings.NewReplacer(
	"重庆", "chong qing ", "重慶", "chong qing ", "重复", "chong fu ",
	"银行", "yin hang ", "銀行", "yin hang ", "行长", "hang zhang ",
	"长安", "chang an ", "長安", "chang an ", "长城", "chang cheng ",
	"长江", "chang jiang ", "成长", "cheng zhang ", "音乐", "yin yue ",
	"音樂", "yin yue ", "快乐", "kuai le ", "朝阳", "chao yang ",
)

func buildSearchKey(s string) phoneticKey {
	if strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) }) < 0 {
		return phoneticKey{}
	}
	var full, initials strings.Builder
	for _, part := range strings.Fields(strings.ToLower(unidecode.Unidecode(readings.Replace(s)))) {
		first := true
		for _, r := range part {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				full.WriteRune(r)
				if first {
					initials.WriteRune(r)
					first = false
				}
			}
		}
	}
	return phoneticKey{full.String(), initials.String()}
}

func matchesPinyin(b *calibre.Book, term string) bool {
	if len(term) < 2 {
		return false
	}
	for _, r := range term {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	matches := func(s string) bool {
		k := searchKey(s)
		return strings.Contains(k.full, term) || len(term) >= 3 && strings.Contains(k.initials, term)
	}
	if matches(b.Title) || matches(b.Series) {
		return true
	}
	for _, a := range b.Authors {
		if matches(a) {
			return true
		}
	}
	return false
}
