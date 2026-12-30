package settings

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPromptLayoutOrdered(t *testing.T) {
	available := []string{"explain", "translate", "explain", "", "custom:123"}
	layout := PromptLayout{Selection: []string{"custom:123", "deleted", "translate", "translate"}}
	home := layout.Ordered(false, available)
	keys := layout.Ordered(true, available)
	if !slices.Equal(home, []string{"explain", "translate", "custom:123"}) ||
		!slices.Equal(keys, []string{"custom:123", "translate"}) {
		t.Fatalf("home %q, selection %q", home, keys)
	}
	home[0], keys[0] = "edited", "edited"
	if available[0] != "explain" || layout.Selection[0] != "custom:123" {
		t.Fatal("editing a draft changed the original lists")
	}
	if keys := layout.Ordered(true, []string{"deleted", "translate"}); !slices.Equal(keys, []string{"deleted", "translate"}) {
		t.Fatalf("lost temporarily unavailable prompt: %q", keys)
	}
}

func TestPromptLayoutRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s := Load(path)
	s.PromptLayout = PromptLayout{Home: []string{}, Selection: []string{"custom:123", "explain"}}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	// A Lite session changes an unrelated setting without resolving any IDs.
	other := Load(path)
	other.Appearance = "dark"
	if err := other.Save(); err != nil {
		t.Fatal(err)
	}
	s = Load(path)
	available := []string{"explain", "custom:123"}
	if len(s.PromptLayout.Ordered(false, available)) != 0 ||
		!slices.Equal(s.PromptLayout.Ordered(true, available), []string{"custom:123", "explain"}) {
		t.Fatalf("lost hidden or reordered choices: %+v", s.PromptLayout)
	}
	s.PromptLayout.Home = nil
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s = Load(path)
	if !slices.Equal(s.PromptLayout.Ordered(false, available), available) ||
		!slices.Equal(s.PromptLayout.Selection, []string{"custom:123", "explain"}) {
		t.Fatalf("reset affected the other layout: %+v", s.PromptLayout)
	}
	s.PromptLayout.Selection = nil
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(`"promptLayout"`)) {
		t.Fatal("default layout should be omitted")
	}
}
