package pdfai

import (
	"errors"
	"strings"
	"testing"
)

func TestPrepare(t *testing.T) {
	cases := []struct{ address, want string }{
		{"  https://example.test/v1/  ", "https://example.test/v1/chat/completions"},
		{"https://example.test/proxy/v1/chat/completions/", "https://example.test/proxy/v1/chat/completions"},
		{"https://example.test", "https://example.test/chat/completions"},
		{"http://localhost:11434/v1", "http://localhost:11434/v1/chat/completions"},
		{"http://127.0.0.1:8080/v1", "http://127.0.0.1:8080/v1/chat/completions"},
		{"http://[::1]:8080/v1", "http://[::1]:8080/v1/chat/completions"},
	}
	for _, tc := range cases {
		cfg, err := Prepare(tc.address, " demo-ocr ")
		if err != nil || cfg.Endpoint != tc.want || cfg.Model != "demo-ocr" {
			t.Errorf("Prepare(%q) = %+v, %v", tc.address, cfg, err)
		}
	}
	for _, address := range []string{
		"", "example.test/v1", "https:///v1", "https://user:password@example.test/v1",
		"https://example.test/v1?", "https://example.test/v1#", "https://example.test/v1?key=sample",
		`https://example.test\v1`, "https://example.test:/v1", "https://example.test:65536/v1",
		"http://192.168.1.50:11434/v1", "http://localhost.example.test/v1", "http://127.1/v1",
		"https://example.test/" + strings.Repeat("z", maxAddress),
	} {
		if _, err := Prepare(address, "demo-ocr"); !errors.Is(err, ErrEndpoint) {
			t.Errorf("expected invalid address for %q, got %v", address, err)
		}
	}
	for _, model := range []string{" ", "demo\r\nocr", strings.Repeat("z", maxModel+1)} {
		if _, err := Prepare("https://example.test/v1", model); !errors.Is(err, ErrModel) {
			t.Errorf("expected invalid model for %q, got %v", model, err)
		}
	}
}
