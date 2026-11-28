package settings

import (
	"path/filepath"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x", "settings.json")
	s := Load(p)
	if !s.Descending {
		t.Error("default order is newest first")
	}
	for _, r := range []string{"a", "b", "c", "d", "e", "f", "g", "b"} {
		s.Opened(r, "")
	}
	s.ListView = true
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s2 := Load(p)
	if s2.Library != "b" || len(s2.Recent) != MaxRecent || s2.Recent[0] != "b" || s2.Recent[1] != "g" || !s2.ListView {
		t.Errorf("loaded %+v", s2)
	}
	if mode := s2.BookView(); mode != BookViewList {
		t.Errorf("legacy list preference = %q, want %q", mode, BookViewList)
	}
}

func TestBookViewRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	s := Load(p)
	if mode := s.BookView(); mode != BookViewGrid {
		t.Fatalf("default layout = %q, want %q", mode, BookViewGrid)
	}
	for _, want := range []BookView{BookViewCover, BookViewList, BookViewGrid} {
		s.SetBookView(want)
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
		s = Load(p)
		if mode := s.BookView(); mode != want {
			t.Fatalf("loaded layout = %q, want %q", mode, want)
		}
		if s.ListView != (want == BookViewList) {
			t.Errorf("legacy list flag disagrees with layout %q", want)
		}
	}
}
