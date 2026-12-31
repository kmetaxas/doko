package ollama

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNormalizeBaseURL(t *testing.T) {
	tests := []struct {
		name string
		base string
		env  string
		want string
	}{
		{name: "explicit wins and trailing slash stripped", base: "http://example.test:1234/", env: "http://ignored.test", want: "http://example.test:1234"},
		{name: "env used when base empty", base: "", env: "http://env.test:9999/", want: "http://env.test:9999"},
		{name: "default when both empty", base: "", env: "", want: DefaultBaseURL},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(EnvBaseURL, tt.env)
			if got := normalizeBaseURL(tt.base); got != tt.want {
				t.Errorf("normalizeBaseURL(%q) = %q, want %q", tt.base, got, tt.want)
			}
		})
	}
}

func TestModels(t *testing.T) {
	client := New("http://example.test", "chat-model")
	if client.EmbedModel() != "chat-model" {
		t.Errorf("EmbedModel() = %q, want chat-model fallback", client.EmbedModel())
	}

	client = NewWithEmbedModel("http://example.test", "chat-model", "embed-model")
	if client.EmbedModel() != "embed-model" {
		t.Errorf("EmbedModel() = %q, want embed-model", client.EmbedModel())
	}

	client.SetEmbedModel("other-embed")
	if client.EmbedModel() != "other-embed" {
		t.Errorf("EmbedModel() after SetEmbedModel = %q, want other-embed", client.EmbedModel())
	}

	client.SetEmbedModel("")
	if client.EmbedModel() != "chat-model" {
		t.Errorf("EmbedModel() after clearing = %q, want chat-model", client.EmbedModel())
	}
}

func TestAPIKeySentAsBearer(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"embeddings":[[0.1,0.2]]}`))
	}))
	defer srv.Close()

	client := New(srv.URL, "model")
	client.SetAPIKey("secret-key")

	// Embed hits /api/embed; use it as a simple authenticated round trip.
	if _, err := client.Embed(t.Context(), []string{"hi"}); err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if gotAuth != "Bearer secret-key" {
		t.Fatalf("Authorization = %q, want %q", gotAuth, "Bearer secret-key")
	}
}

func TestAPIKeyFromEnv(t *testing.T) {
	t.Setenv(EnvAPIKey, "env-key")
	client := New("http://example.test", "model")
	if client.apiKey != "env-key" {
		t.Fatalf("apiKey = %q, want env-key", client.apiKey)
	}
}

func TestTimeoutFromEnv(t *testing.T) {
	tests := []struct {
		name string
		env  string
		want time.Duration
	}{
		{name: "default when unset", env: "", want: defaultTimeout},
		{name: "valid duration", env: "90s", want: 90 * time.Second},
		{name: "invalid falls back", env: "not-a-duration", want: defaultTimeout},
		{name: "zero falls back", env: "0s", want: defaultTimeout},
		{name: "negative falls back", env: "-5s", want: defaultTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(EnvTimeout, tt.env)
			if got := timeoutFromEnv(); got != tt.want {
				t.Errorf("timeoutFromEnv() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSetTimeout(t *testing.T) {
	t.Setenv(EnvTimeout, "30s")
	client := New("http://example.test", "model")

	// A positive value overrides the environment.
	client.SetTimeout(2 * time.Minute)
	if got := client.http.Timeout; got != 2*time.Minute {
		t.Fatalf("Timeout after SetTimeout(2m) = %v, want 2m", got)
	}

	// A non-positive value restores the environment-resolved timeout.
	client.SetTimeout(0)
	if got := client.http.Timeout; got != 30*time.Second {
		t.Fatalf("Timeout after SetTimeout(0) = %v, want env 30s", got)
	}
}

func TestEmbedUsesSeparateEndpoint(t *testing.T) {
	var chatHits, embedHits int
	chatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chatHits++
		w.Write([]byte(`{"message":{"role":"assistant","content":"{}"}}`))
	}))
	defer chatSrv.Close()
	embedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		embedHits++
		w.Write([]byte(`{"embeddings":[[0.1]]}`))
	}))
	defer embedSrv.Close()

	client := NewWithEmbedEndpoint(chatSrv.URL, "chat-model", embedSrv.URL, "embed-model")

	if _, err := client.Embed(t.Context(), []string{"hi"}); err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if embedHits != 1 || chatHits != 0 {
		t.Fatalf("embed should hit embed server only: chat=%d embed=%d", chatHits, embedHits)
	}
}
