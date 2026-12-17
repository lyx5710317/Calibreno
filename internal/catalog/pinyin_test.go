package catalog

import (
	"fmt"
	"testing"
	"time"

	"dalibre/internal/calibre"
)

func TestPhoneticSearch(t *testing.T) {
	b := &calibre.Book{Title: "三国演义", Authors: []string{"罗贯中"}, Series: "中国古典文学", Formats: []string{"EPUB"}}
	check := func(q string, want bool) {
		t.Helper()
		if got := len(Apply([]*calibre.Book{b}, Query{Search: q}, time.Time{})) > 0; got != want {
			t.Errorf("%s got %v, keys %+v %+v", q, got, searchKey(b.Title), searchKey(b.Authors[0]))
		}
	}
	for _, q := range []string{"SGYY", "sanguoyanyi", "罗 sgyy epub", "lgz", "zggdwx"} {
		check(q, true)
	}
	for _, q := range []string{"sgyy pdf", "yiluo", "sg", "g"} {
		check(q, false)
	}
	b.Title = "三体"
	b.Authors = []string{"刘慈欣"}
	check("sgyy", false)
	check("lcx EPUB", true)
	check("santi", true)
	b.Title = "重庆往事"
	check("chongqing", true)
	check("cqws", true)
	b.Title = "红楼梦"
	check("hongloumeng", true)
	b.Title = "Dune"
	b.Authors = []string{"Frank Herbert"}
	b.Series = ""
	check("lcx", false)
	check("frank dune", true)
}

func BenchmarkPinyinSearch(b *testing.B) {
	books := make([]*calibre.Book, 10000)
	for i := range books {
		books[i] = &calibre.Book{Title: fmt.Sprintf("中国古典小说第%d卷", i), Authors: []string{"罗贯中"}}
	}
	q := Query{Search: "sgyy"}
	Apply(books, q, time.Time{})
	b.ResetTimer()
	for b.Loop() {
		Apply(books, q, time.Time{})
	}
}
