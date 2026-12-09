package ollama

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kmetaxas/doko/internal/ports"
)

func TestReconstructParsesOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"message":{"role":"assistant","content":"{\"sheets\":[{\"front\":1,\"back\":4}],\"documents\":[[0]],\"uncertain\":[\"odd\"]}"}}`))
	}))
	defer srv.Close()

	client := New(srv.URL, "model")
	result, err := client.Reconstruct(t.Context(), ports.ReconstructRequest{
		Pages: []ports.PageText{{Number: 1, Text: "front"}, {Number: 2, Text: "back"}},
	})
	if err != nil {
		t.Fatalf("Reconstruct: %v", err)
	}
	if len(result.Sheets) != 1 || result.Sheets[0].Front != 1 || result.Sheets[0].Back != 4 {
		t.Fatalf("sheets = %+v", result.Sheets)
	}
	if len(result.Documents) != 1 || result.Documents[0][0] != 0 {
		t.Fatalf("documents = %+v", result.Documents)
	}
	if len(result.Uncertain) != 1 || result.Uncertain[0] != "odd" {
		t.Fatalf("uncertain = %+v", result.Uncertain)
	}
}

func TestReconstructMalformedJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"message":{"role":"assistant","content":"not json"}}`))
	}))
	defer srv.Close()

	client := New(srv.URL, "model")
	result, err := client.Reconstruct(t.Context(), ports.ReconstructRequest{})
	if err == nil {
		t.Fatal("expected error for malformed JSON")
	}
	if result.Raw != "not json" {
		t.Fatalf("Raw = %q, want original", result.Raw)
	}
}

func TestBuildReconstructPromptMarksBlank(t *testing.T) {
	prompt := buildReconstructPrompt([]ports.PageText{
		{Number: 1, Text: "  hello  "},
		{Number: 2, Blank: true},
	})
	if !strings.Contains(prompt, "page 1: hello") {
		t.Fatalf("prompt missing page 1 text: %q", prompt)
	}
	if !strings.Contains(prompt, "page 2: [blank]") {
		t.Fatalf("prompt missing blank marker: %q", prompt)
	}
	if !strings.Contains(prompt, "REVERSE order") {
		t.Fatalf("prompt missing reversal hint: %q", prompt)
	}
}
