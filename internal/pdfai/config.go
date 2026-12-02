// Package pdfai validates the custom PDF service and tests its image input.
package pdfai

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

const (
	completionPath = "/chat/completions"
	maxAddress     = 2048
	maxModel       = 200
	maxKey         = 4096
)

var (
	ErrEndpoint         = errors.New("enter an HTTPS API address or a loopback HTTP address")
	ErrModel            = errors.New("enter a valid model name")
	ErrKey              = errors.New("enter a valid API key")
	ErrUnauthorized     = errors.New("the service rejected the API key or permissions")
	ErrRateLimited      = errors.New("the service is limiting requests or the quota has been exhausted")
	ErrUnavailable      = errors.New("the service is temporarily unavailable")
	ErrImageUnsupported = errors.New("the model could not read the example image; check its image input support")
	ErrInvalidResponse  = errors.New("the service did not return a compatible completion; check the address and model")
	ErrConnection       = errors.New("could not connect to the configured API service")
	ErrTimeout          = errors.New("the API connection test timed out")
)

// Config identifies the completion endpoint and model. Credentials are held
// separately so the configuration can be persisted and shared with workers.
type Config struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
}

// Prepare accepts either a service base URL or a full completion endpoint.
func Prepare(baseURL, model string) (Config, error) {
	baseURL, model = strings.TrimSpace(baseURL), strings.TrimSpace(model)
	if len(baseURL) > maxAddress || strings.ContainsAny(baseURL, `\?#`) || strings.ContainsFunc(baseURL, unicode.IsSpace) {
		return Config{}, ErrEndpoint
	}
	address, err := url.Parse(baseURL)
	if err != nil || address.User != nil || address.Hostname() == "" || strings.HasSuffix(address.Host, ":") {
		return Config{}, ErrEndpoint
	}
	if port := address.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return Config{}, ErrEndpoint
		}
	}
	if address.Scheme != "https" && (address.Scheme != "http" || !isLoopback(address.Hostname())) {
		return Config{}, ErrEndpoint
	}
	endpoint := strings.TrimRight(address.String(), "/")
	if !strings.HasSuffix(strings.TrimRight(address.EscapedPath(), "/"), completionPath) {
		endpoint += completionPath
	}
	if len(endpoint) > maxAddress {
		return Config{}, ErrEndpoint
	}
	if model == "" || len(model) > maxModel || strings.ContainsFunc(model, unicode.IsControl) {
		return Config{}, ErrModel
	}
	return Config{Endpoint: endpoint, Model: model}, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Zone() == "" && ip.Unmap().IsLoopback()
}

// ValidateKey checks the optional credential used in the Authorization header.
func ValidateKey(key string) error {
	key = strings.TrimSpace(key)
	if len(key) > maxKey || strings.ContainsFunc(key, func(r rune) bool { return r < '!' || r > '~' }) {
		return ErrKey
	}
	return nil
}
