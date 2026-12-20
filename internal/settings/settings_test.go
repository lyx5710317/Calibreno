package settings

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestLoadIgnoresNullPluginAndCatalogEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	data := []byte(`{"library":"example", "plugins":{"missing":null,"valid":{"disabled":true}},"opds":{"catalogs":[null,{"id":"catalog"}]}}`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	s := Load(path)
	if s.Library != "example" || len(s.Plugins) != 1 || !s.Plugins["valid"].Disabled || len(s.OPDS.Catalogs) != 1 || s.OPDS.Catalogs[0].ID != "catalog" {
		t.Fatalf("unexpected settings: %+v, catalogs %v", s.Plugins, s.OPDS.Catalogs)
	}
}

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

func TestConcurrentSettingsSavesPublishCompleteSnapshots(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	const writers = 12
	start := make(chan struct{})
	results := make(chan error, writers)
	var group sync.WaitGroup
	for i := range writers {
		snapshot := &Settings{path: path}
		snapshot.Opened(fmt.Sprintf("library-%d", i), "")
		group.Go(func() {
			<-start
			results <- snapshot.Save()
		})
	}
	close(start)
	group.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	loaded := Load(path)
	if loaded.Library == "" || len(loaded.Recent) != 1 || loaded.Recent[0] != loaded.Library {
		t.Fatalf("incomplete settings snapshot: library %q, recent %v", loaded.Library, loaded.Recent)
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

func TestHideGridBookStatusRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"bookView":"cover"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Load(path)
	if s.HideGridBookStatus {
		t.Fatal("grid book status is hidden by default")
	}
	for _, hidden := range []bool{true, false} {
		s.HideGridBookStatus = hidden
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
		s = Load(path)
		if s.HideGridBookStatus != hidden || s.BookView() != BookViewCover {
			t.Fatalf("saved grid status hidden = %t, layout = %q, want hidden = %t in cover layout", s.HideGridBookStatus, s.BookView(), hidden)
		}
	}
}

func TestLoadNullKindlesPreservesRecipients(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"email":{"kindles":[null,{"address":"reader@example.org"},null]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	got := Load(path).Email.Kindles
	if len(got) != 1 || got[0] == nil || got[0].Address != "reader@example.org" {
		t.Fatal("unexpected Kindle recipients", got)
	}
}
