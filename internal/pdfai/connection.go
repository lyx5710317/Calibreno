package pdfai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"dalibre/internal/sysproxy"
)

const (
	exampleDigits   = "8374"
	maxTestResponse = 512 << 10
	testTimeout     = 45 * time.Second
)

var testClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = sysproxy.Proxy
	transport.MaxResponseHeaderBytes = maxTestResponse
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}()

type imageInput struct {
	URL string `json:"url"`
}

type contentPart struct {
	Type  string      `json:"type"`
	Text  string      `json:"text,omitempty"`
	Image *imageInput `json:"image_url,omitempty"`
}

type message struct {
	Role    string        `json:"role"`
	Content []contentPart `json:"content"`
}

type completionRequest struct {
	Model               string    `json:"model"`
	Messages            []message `json:"messages"`
	MaxTokens           int       `json:"max_tokens,omitempty"`
	MaxCompletionTokens int       `json:"max_completion_tokens,omitempty"`
}

type completionResponse struct {
	Choices []struct {
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// Test sends a built-in example image and checks whether the selected model
// can read it. The response body is never included in a returned error.
func (c Config) Test(ctx context.Context, key string) error {
	c, err := Prepare(c.Endpoint, c.Model)
	if err != nil {
		return err
	}
	if err := ValidateKey(key); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return connectionError(ctx, err)
	}
	imageURL, err := sampleImage()
	if err != nil {
		return err
	}
	request := completionRequest{
		Model: c.Model,
		Messages: []message{{Role: "user", Content: []contentPart{
			{Type: "text", Text: "Read the four digits in the image. Reply with only those digits, in order."},
			{Type: "image_url", Image: &imageInput{URL: imageURL}},
		}}},
		MaxTokens: 96,
	}
	// OpenAI models can use more than the visible tokens for reasoning.
	endpoint, err := url.Parse(c.Endpoint)
	if err != nil {
		return ErrEndpoint
	}
	if strings.EqualFold(endpoint.Hostname(), "api.openai.com") {
		request.MaxTokens, request.MaxCompletionTokens = 0, 512
	}
	body, err := json.Marshal(request)
	if err != nil {
		return ErrInvalidResponse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
	if err != nil {
		return ErrEndpoint
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if key = strings.TrimSpace(key); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := testClient.Do(req)
	if err != nil {
		return connectionError(ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return completionStatus(res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxTestResponse+1))
	if err != nil {
		return connectionError(ctx, err)
	}
	var reply completionResponse
	if len(data) > maxTestResponse || json.Unmarshal(data, &reply) != nil || len(reply.Choices) == 0 {
		return ErrInvalidResponse
	}
	answer, err := answerText(reply.Choices[0].Message.Content)
	if err != nil {
		return err
	}
	if !slices.Contains(strings.FieldsFunc(answer, func(r rune) bool { return r < '0' || r > '9' }), exampleDigits) {
		return ErrImageUnsupported
	}
	return nil
}

func completionStatus(status int) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrUnauthorized
	case http.StatusBadRequest, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return ErrImageUnsupported
	case http.StatusTooManyRequests:
		return ErrRateLimited
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return ErrTimeout
	default:
		if status >= 500 {
			return ErrUnavailable
		}
		return ErrInvalidResponse
	}
}

func connectionError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return context.Canceled
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrTimeout, context.DeadlineExceeded)
	}
	return ErrConnection
}

func answerText(content json.RawMessage) (string, error) {
	var text string
	if len(content) != 0 && json.Unmarshal(content, &text) == nil {
		return text, nil
	}
	var parts []contentPart
	if json.Unmarshal(content, &parts) != nil {
		return "", ErrInvalidResponse
	}
	var answer strings.Builder
	for _, part := range parts {
		if part.Type == "text" {
			answer.WriteString(part.Text)
		}
	}
	return answer.String(), nil
}

// The same built-in example is used for every connection test.
var sampleImage = sync.OnceValues(func() (string, error) {
	const scale = 8
	digits := [4][7]string{
		{"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
		{"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
		{"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
		{"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	}
	img := image.NewGray(image.Rect(0, 0, 30*scale, 13*scale))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	for i, digit := range digits {
		for row, bits := range digit {
			for col, bit := range bits {
				if bit == '1' {
					x := (2 + 7*i + col) * scale
					y := (3 + row) * scale
					draw.Draw(img, image.Rect(x, y, x+scale, y+scale), image.Black, image.Point{}, draw.Src)
				}
			}
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buffer.Bytes()), nil
})
