package pdfai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConnectionSendsExampleImage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.URL.RawQuery != "" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer mock-key" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("missing authentication or content type")
		}
		var request completionRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode completion request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if request.Model != "demo-ocr" || len(request.Messages) != 1 || request.Messages[0].Role != "user" || len(request.Messages[0].Content) != 2 {
			t.Error("missing model or multimodal message")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		prompt, example := request.Messages[0].Content[0], request.Messages[0].Content[1]
		if prompt.Type != "text" || strings.Contains(prompt.Text, exampleDigits) || example.Type != "image_url" || example.Image == nil {
			t.Error("the connection test must use image input without embedding the answer in the prompt")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		encoded, ok := strings.CutPrefix(example.Image.URL, "data:image/png;base64,")
		imageBytes, err := base64.StdEncoding.DecodeString(encoded)
		if !ok || err != nil {
			t.Error("example is not a PNG data URI")
		}
		imageInfo, kind, err := image.DecodeConfig(bytes.NewReader(imageBytes))
		if err != nil || kind != "png" || imageInfo.Width < 160 || imageInfo.Height < 75 {
			t.Errorf("invalid example image: %v, %s, %v", imageInfo, kind, err)
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":[{"type":"text","text":%q}]}}]}`, exampleDigits)
	}))
	defer server.Close()
	cfg, err := Prepare(server.URL+"/v1", "demo-ocr")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Test(t.Context(), " mock-key "); err != nil {
		t.Fatal(err)
	}
}

func TestConnectionErrors(t *testing.T) {
	cases := []struct {
		name, body string
		status     int
		want       error
	}{
		{"invalid_key", "mock-key should not appear", 401, ErrUnauthorized},
		{"no_image_support", "unsupported input", 415, ErrImageUnsupported},
		{"quota", "over quota", 429, ErrRateLimited},
		{"unavailable", "provider unavailable", 503, ErrUnavailable},
		{"incompatible", "not JSON", 200, ErrInvalidResponse},
		{"oversize", strings.Repeat("0", maxTestResponse+1), 200, ErrInvalidResponse},
		{"wrong_digits", `{"choices":[{"message":{"content":"08374"}}]}`, 200, ErrImageUnsupported},
		{"reads_digits", fmt.Sprintf(`{"choices":[{"message":{"content":"The digits are %s."}}]}`, exampleDigits), 200, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					t.Error("endpoint without an API key received authentication")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			cfg, err := Prepare(server.URL, "demo")
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.Test(t.Context(), ""); !errors.Is(err, tc.want) {
				t.Errorf("connection test error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestConnectionDoesNotFollowRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("followed redirect to %s", r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Header.Get("Authorization") != "Bearer mock-key" {
			t.Error("initial endpoint did not receive the key")
		}
		http.Redirect(w, r, "/another-endpoint", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	cfg, err := Prepare(server.URL, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Test(t.Context(), "mock-key"); !errors.Is(err, ErrInvalidResponse) {
		t.Errorf("redirect error = %v, want invalid response", err)
	}
}

func TestConnectionContext(t *testing.T) {
	cfg, err := Prepare("https://example.test/v1", "demo")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := cfg.Test(ctx, "mock-key"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled connection error = %v", err)
	}
	ctx, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if err := cfg.Test(ctx, "mock-key"); !errors.Is(err, ErrTimeout) {
		t.Errorf("expired connection error = %v", err)
	}
}
