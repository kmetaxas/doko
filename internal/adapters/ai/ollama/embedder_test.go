package ollama

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
)

// embedBody mirrors the parts of an /api/embed request the tests assert on.
type embedBody struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

func TestEmbedParsesVectors(t *testing.T) {
	var got embedBody
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/api/embed" {
			t.Errorf("path = %s, want /api/embed", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		writeJSON(t, w, map[string]any{
			"embeddings": [][]float32{{0.5, 0.25, -1}, {1, 0, 0.125}},
		})
	})

	texts := []string{"first chunk", "second chunk"}
	vectors, err := client.Embed(context.Background(), texts)
	if err != nil {
		t.Fatalf("Embed() error = %v", err)
	}

	if got.Model != "embed-model" {
		t.Errorf("model = %q, want embed-model", got.Model)
	}
	if len(got.Input) != 2 || got.Input[0] != texts[0] || got.Input[1] != texts[1] {
		t.Errorf("input = %v, want %v", got.Input, texts)
	}

	if len(vectors) != len(texts) {
		t.Fatalf("got %d vectors, want %d", len(vectors), len(texts))
	}
	want := [][]float32{{0.5, 0.25, -1}, {1, 0, 0.125}}
	for i := range want {
		if len(vectors[i]) != len(want[i]) {
			t.Fatalf("vector %d has %d dims, want %d", i, len(vectors[i]), len(want[i]))
		}
		for j := range want[i] {
			if math.Abs(float64(vectors[i][j]-want[i][j])) > 1e-6 {
				t.Errorf("vector[%d][%d] = %v, want %v", i, j, vectors[i][j], want[i][j])
			}
		}
	}
}

func TestEmbedRejectsCountMismatch(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{
			"embeddings": [][]float32{{0.1, 0.2}},
		})
	})

	_, err := client.Embed(context.Background(), []string{"one", "two"})
	if err == nil {
		t.Fatal("Embed() error = nil, want count mismatch error")
	}
	if !strings.Contains(err.Error(), "1 vectors for 2 inputs") {
		t.Errorf("error = %q, want vector/input counts", err)
	}
}

func TestEmbedEmptyInputMakesNoRequest(t *testing.T) {
	called := false
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		called = true
	})

	vectors, err := client.Embed(context.Background(), nil)
	if err != nil {
		t.Fatalf("Embed() error = %v", err)
	}
	if len(vectors) != 0 {
		t.Errorf("got %d vectors, want none", len(vectors))
	}
	if called {
		t.Error("server was called for empty input, want no request")
	}
}

func TestEmbedRejectsHTTPError(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "model not found", http.StatusInternalServerError)
	})

	_, err := client.Embed(context.Background(), []string{"chunk"})
	if err == nil {
		t.Fatal("Embed() error = nil, want HTTP status error")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Errorf("error = %q, want status code", err)
	}
}

// writeJSON encodes v as a JSON response with the right content type.
func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("encode response: %v", err)
	}
}
