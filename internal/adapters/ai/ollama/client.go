// Package ollama implements the ports.Classifier and ports.Embedder adapters
// for a local Ollama server using its native HTTP API.
//
// It talks to two endpoints, neither of which streams:
//
//   - POST /api/chat with "format": "json" for structured classification.
//   - POST /api/embed for dense text embeddings.
//
// The adapter is deliberately small and dependency-free beyond the standard
// library. It does not retry, and it does not fall back to a different model;
// callers decide how to handle request failures.
package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is used when the caller supplies no base URL and
	// OLLAMA_API_BASE is unset.
	DefaultBaseURL = "http://localhost:11434"

	// EnvBaseURL is read when the caller supplies an empty base URL.
	EnvBaseURL = "OLLAMA_API_BASE"

	// EnvAPIKey is read for authentication against Ollama Cloud. Local Ollama
	// ignores it, so it is safe to leave unset for local use.
	EnvAPIKey = "OLLAMA_API_KEY"

	// EnvTimeout overrides the HTTP client timeout. The value must be a
	// duration accepted by time.ParseDuration (e.g. "10m", "300s"). It is
	// useful for hosted providers, where reconstructing a large batch can take
	// longer than the default.
	EnvTimeout = "OLLAMA_TIMEOUT"

	// defaultTimeout bounds a single classify, reconstruct, or embed round
	// trip. Reconstruction of a large batch against a hosted provider can be
	// slow, so the default is generous but finite; override with EnvTimeout.
	defaultTimeout = 10 * time.Minute

	// maxErrorBody caps how much of a non-2xx response body is quoted in an
	// error message.
	maxErrorBody = 4 << 10
)

// Client is an Ollama-backed implementation of both ports.Classifier and
// ports.Embedder. The chat and embed endpoints may use different base URLs and
// API keys (e.g. chat on Ollama Cloud, embeddings on a local server).
type Client struct {
	baseURL      string
	embedBaseURL string
	chatModel    string
	embedModel   string
	apiKey       string
	embedAPIKey  string
	http         *http.Client
}

// New returns a Client that uses model for both chat and embeddings.
//
// If baseURL is empty, OLLAMA_API_BASE is consulted and DefaultBaseURL is used
// as a last resort. The API key is read from OLLAMA_API_KEY for cloud access.
func New(baseURL, model string) *Client {
	return NewWithEmbedModel(baseURL, model, model)
}

// NewWithEmbedModel returns a Client that uses chatModel for classification and
// embedModel for embeddings. An empty embedModel falls back to chatModel. Both
// endpoints share baseURL.
func NewWithEmbedModel(baseURL, chatModel, embedModel string) *Client {
	return NewWithEmbedEndpoint(baseURL, chatModel, baseURL, embedModel)
}

// NewWithEmbedEndpoint returns a Client whose chat and embed endpoints may use
// different base URLs. An empty embedBaseURL falls back to baseURL, and an
// empty embedModel falls back to chatModel.
func NewWithEmbedEndpoint(baseURL, chatModel, embedBaseURL, embedModel string) *Client {
	if embedModel == "" {
		embedModel = chatModel
	}
	c := &Client{
		baseURL:      normalizeBaseURL(baseURL),
		embedBaseURL: normalizeBaseURL(embedBaseURL),
		chatModel:    chatModel,
		embedModel:   embedModel,
		apiKey:       strings.TrimSpace(os.Getenv(EnvAPIKey)),
		http:         &http.Client{Timeout: timeoutFromEnv()},
	}
	return c
}

// SetAPIKey overrides the API key used for authorization. When the embed
// endpoint has no key of its own, it inherits this one.
func (c *Client) SetAPIKey(key string) {
	c.apiKey = strings.TrimSpace(key)
}

// SetEmbedAPIKey overrides the API key used for the embed endpoint only.
func (c *Client) SetEmbedAPIKey(key string) {
	c.embedAPIKey = strings.TrimSpace(key)
}

// SetEmbedModel overrides the model used by Embed. An empty value restores the
// chat model as the embed model.
func (c *Client) SetEmbedModel(model string) {
	if model == "" {
		model = c.chatModel
	}
	c.embedModel = model
}

// SetTimeout overrides the HTTP client timeout for subsequent requests. A
// non-positive value restores the timeout resolved from EnvTimeout (or the
// default), so a zero config value means "leave it to the environment".
func (c *Client) SetTimeout(d time.Duration) {
	if d <= 0 {
		d = timeoutFromEnv()
	}
	c.http.Timeout = d
}

// BaseURL returns the normalized base URL the client sends requests to.
func (c *Client) BaseURL() string { return c.baseURL }

// timeoutFromEnv resolves the HTTP client timeout from EnvTimeout, falling back
// to defaultTimeout when it is unset or not a positive duration.
func timeoutFromEnv() time.Duration {
	raw := strings.TrimSpace(os.Getenv(EnvTimeout))
	if raw == "" {
		return defaultTimeout
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return defaultTimeout
	}
	return d
}

// normalizeBaseURL resolves the base URL and strips a trailing slash so paths
// can be appended directly.
func normalizeBaseURL(baseURL string) string {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv(EnvBaseURL))
	}
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return strings.TrimRight(baseURL, "/")
}

// postJSON marshals payload, POSTs it to path and returns the response body.
// Non-2xx statuses become errors that quote a bounded prefix of the body.
func (c *Client) postJSON(ctx context.Context, path string, payload any) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("ollama %s: encode request: %w", path, err)
	}

	base, key := c.endpoint(path)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("ollama %s: build request: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama %s: %w", path, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("ollama %s: read response: %w", path, err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("ollama %s: unexpected status %s: %s", path, resp.Status, snippet(data))
	}
	return data, nil
}

// endpoint returns the base URL and API key to use for the given path. The
// embed endpoint may point at a different server (e.g. a local Ollama) than the
// chat endpoint (e.g. Ollama Cloud), and inherits the chat key unless it has
// its own.
func (c *Client) endpoint(path string) (base, key string) {
	if path == "/api/embed" {
		base = c.embedBaseURL
		if base == "" {
			base = c.baseURL
		}
		key = c.embedAPIKey
		if key == "" {
			key = c.apiKey
		}
		return base, key
	}
	return c.baseURL, c.apiKey
}

// snippet returns at most maxErrorBody bytes of data as a trimmed string.
func snippet(data []byte) string {
	if len(data) > maxErrorBody {
		data = data[:maxErrorBody]
	}
	return strings.TrimSpace(string(data))
}
