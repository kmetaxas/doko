package ollama

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// newTestClient starts an httptest server and returns a Client pointed at it.
func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return NewWithEmbedModel(server.URL, "chat-model", "embed-model")
}

// chatBody mirrors the parts of a /api/chat request the tests assert on.
type chatBody struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Format   string `json:"format"`
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
}

func TestClassifyParsesWellFormedResponse(t *testing.T) {
	entities := []domain.Entity{
		{
			ID:          "ent-acme",
			Kind:        domain.EntityCompany,
			Name:        "Acme Holdings LLC",
			Aliases:     []string{"ACME"},
			Identifiers: []string{"ACC-42"},
		},
		{ID: "ent-jane", Kind: domain.EntityPerson, Name: "Jane Doe"},
	}

	modelOutput := `{
		"document_type": "invoice",
		"issuer": "Acme Holdings LLC",
		"entity": "acme holdings llc",
		"document_date": "2024-03-15",
		"covered_period_start": "2024-03-01",
		"covered_period_end": "2024-03-31",
		"tax_year": 2024,
		"references": [" INV-2024-001 ", ""],
		"language": "en",
		"title": "March invoice",
		"description": "Invoice for consulting services in March.",
		"extra": {"invoice_number": "INV-2024-001", "vat_rate": 0.19, "paid": false},
		"confidence": 0.92,
		"evidence": ["Invoice date: 2024-03-15", "Page 1"],
		"ambiguities": ["Tax year inferred from the invoice date."]
	}`

	var got chatBody
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/api/chat" {
			t.Errorf("path = %s, want /api/chat", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		writeChatResponse(t, w, modelOutput)
	})

	result, err := client.Classify(context.Background(), ports.ClassifyRequest{
		ExtractedText: "Page 1\nInvoice INV-2024-001 for March 2024.",
		Entities:      entities,
	})
	if err != nil {
		t.Fatalf("Classify() error = %v", err)
	}

	if got.Model != "chat-model" {
		t.Errorf("model = %q, want chat-model", got.Model)
	}
	if got.Stream {
		t.Error("stream = true, want false")
	}
	if got.Format != "json" {
		t.Errorf("format = %q, want json", got.Format)
	}
	if len(got.Messages) != 1 || got.Messages[0].Role != "user" {
		t.Fatalf("messages = %+v, want one user message", got.Messages)
	}
	for _, want := range []string{promptVersion, "Acme Holdings LLC", "Jane Doe", "ACC-42", "Page 1", "in English", "extra"} {
		if !strings.Contains(got.Messages[0].Content, want) {
			t.Errorf("prompt missing %q", want)
		}
	}

	meta := result.Metadata
	if meta.DocumentType != "invoice" {
		t.Errorf("DocumentType = %q, want invoice", meta.DocumentType)
	}
	if meta.Issuer != "Acme Holdings LLC" {
		t.Errorf("Issuer = %q, want Acme Holdings LLC", meta.Issuer)
	}
	if meta.EntityID != "ent-acme" {
		t.Errorf("EntityID = %q, want ent-acme", meta.EntityID)
	}
	if meta.DocumentDate == nil || !meta.DocumentDate.Equal(mustDate(t, "2024-03-15")) {
		t.Errorf("DocumentDate = %v, want 2024-03-15", meta.DocumentDate)
	}
	if meta.CoveredPeriod == nil {
		t.Fatal("CoveredPeriod = nil, want 2024-03-01..2024-03-31")
	}
	if !meta.CoveredPeriod.Start.Equal(mustDate(t, "2024-03-01")) {
		t.Errorf("CoveredPeriod.Start = %v, want 2024-03-01", meta.CoveredPeriod.Start)
	}
	if !meta.CoveredPeriod.End.Equal(mustDate(t, "2024-03-31")) {
		t.Errorf("CoveredPeriod.End = %v, want 2024-03-31", meta.CoveredPeriod.End)
	}
	if meta.TaxYear != 2024 {
		t.Errorf("TaxYear = %d, want 2024", meta.TaxYear)
	}
	if len(meta.References) != 1 || meta.References[0] != "INV-2024-001" {
		t.Errorf("References = %v, want [INV-2024-001]", meta.References)
	}
	if meta.Language != "en" {
		t.Errorf("Language = %q, want en", meta.Language)
	}
	if meta.Title != "March invoice" {
		t.Errorf("Title = %q, want March invoice", meta.Title)
	}
	if meta.Description != "Invoice for consulting services in March." {
		t.Errorf("Description = %q", meta.Description)
	}
	wantExtra := map[string]any{
		"invoice_number": "INV-2024-001",
		"vat_rate":       0.19,
		"paid":           false,
	}
	if !reflect.DeepEqual(result.Extra, wantExtra) {
		t.Errorf("Extra = %#v, want %#v", result.Extra, wantExtra)
	}
	if result.Confidence != 0.92 {
		t.Errorf("Confidence = %v, want 0.92", result.Confidence)
	}
	if len(result.Evidence) != 2 || len(result.Ambiguities) != 1 {
		t.Errorf("Evidence = %v, Ambiguities = %v", result.Evidence, result.Ambiguities)
	}
	if result.Raw != modelOutput {
		t.Errorf("Raw = %q, want model output verbatim", result.Raw)
	}
}

func TestClassifyResolvesEntityAlias(t *testing.T) {
	entities := []domain.Entity{
		{ID: "ent-acme", Name: "Acme Holdings LLC", Aliases: []string{"ACME"}},
	}
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeChatResponse(t, w, `{"entity":"acme","document_date":null}`)
	})

	result, err := client.Classify(context.Background(), ports.ClassifyRequest{
		ExtractedText: "ACME statement",
		Entities:      entities,
	})
	if err != nil {
		t.Fatalf("Classify() error = %v", err)
	}
	if result.Metadata.EntityID != "ent-acme" {
		t.Errorf("EntityID = %q, want ent-acme", result.Metadata.EntityID)
	}
	if result.Metadata.DocumentDate != nil {
		t.Errorf("DocumentDate = %v, want nil for null", *result.Metadata.DocumentDate)
	}
}

func TestClassifyUnknownEntityLeavesEmptyEntityID(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeChatResponse(t, w, `{
			"document_type": "invoice",
			"entity": "Globex Corporation",
			"document_date": "2024-01-02"
		}`)
	})

	result, err := client.Classify(context.Background(), ports.ClassifyRequest{
		ExtractedText: "Invoice from Globex Corporation",
		Entities: []domain.Entity{
			{ID: "ent-acme", Name: "Acme Holdings LLC"},
		},
	})
	if err != nil {
		t.Fatalf("Classify() error = %v", err)
	}
	if result.Metadata.EntityID != "" {
		t.Errorf("EntityID = %q, want empty for unknown entity", result.Metadata.EntityID)
	}
}

func TestClassifyMalformedJSONReturnsRawAndError(t *testing.T) {
	const malformed = "This looks like an invoice, I think."

	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeChatResponse(t, w, malformed)
	})

	result, err := client.Classify(context.Background(), ports.ClassifyRequest{
		ExtractedText: "Invoice text",
	})
	if err == nil {
		t.Fatal("Classify() error = nil, want decode error")
	}
	if result.Raw != malformed {
		t.Errorf("Raw = %q, want malformed output retained", result.Raw)
	}
	if result.Metadata.DocumentType != "" || result.Metadata.EntityID != "" ||
		result.Metadata.DocumentDate != nil || result.Metadata.CoveredPeriod != nil ||
		len(result.Metadata.References) != 0 {
		t.Errorf("Metadata = %+v, want zero value", result.Metadata)
	}
	if !strings.Contains(err.Error(), "decode model output") {
		t.Errorf("error = %q, want decode model output detail", err)
	}
}

func TestClassifyMalformedDateReturnsError(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeChatResponse(t, w, `{"document_date":"15/03/2024"}`)
	})

	result, err := client.Classify(context.Background(), ports.ClassifyRequest{})
	if err == nil {
		t.Fatal("Classify() error = nil, want date parse error")
	}
	if result.Raw == "" {
		t.Error("Raw is empty, want model output retained on error")
	}
	if !strings.Contains(err.Error(), "document_date") {
		t.Errorf("error = %q, want field name in message", err)
	}
}

func TestClassifyRejectsHTTPError(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "model not found", http.StatusNotFound)
	})

	_, err := client.Classify(context.Background(), ports.ClassifyRequest{})
	if err == nil {
		t.Fatal("Classify() error = nil, want HTTP status error")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Errorf("error = %q, want status code", err)
	}
}

// writeChatResponse writes a non-streaming /api/chat envelope carrying content.
func writeChatResponse(t *testing.T, w http.ResponseWriter, content string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"model":   "chat-model",
		"done":    true,
		"message": map[string]string{"role": "assistant", "content": content},
	}); err != nil {
		t.Errorf("encode chat response: %v", err)
	}
}

func mustDate(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(dateLayout, value)
	if err != nil {
		t.Fatalf("parse test date %q: %v", value, err)
	}
	return parsed
}

func TestResolveCategory(t *testing.T) {
	categories := []ports.CategoryRef{
		{ID: "c1", Path: "finance/bank", Name: "Bank"},
		{ID: "c2", Path: "tax", Name: "Tax"},
	}

	if got := resolveCategory("finance/bank", categories); got != "c1" {
		t.Errorf("resolveCategory(path) = %q, want c1", got)
	}
	if got := resolveCategory("Bank", categories); got != "c1" {
		t.Errorf("resolveCategory(name) = %q, want c1", got)
	}
	if got := resolveCategory("nonexistent", categories); got != "" {
		t.Errorf("resolveCategory(unknown) = %q, want empty", got)
	}
	if got := resolveCategory("", categories); got != "" {
		t.Errorf("resolveCategory(empty) = %q, want empty", got)
	}
}

func TestClassifyNewEntity(t *testing.T) {
	modelOutput := `{
		"document_type": "invoice",
		"entity": "SWT",
		"entity_kind": "company",
		"entity_is_new": true,
		"title": "SWT electricity bill"
	}`

	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeChatResponse(t, w, modelOutput)
	})

	result, err := client.Classify(context.Background(), ports.ClassifyRequest{ExtractedText: "x", Entities: nil})
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if result.NewEntity == nil {
		t.Fatal("expected NewEntity")
	}
	if result.NewEntity.Name != "SWT" || result.NewEntity.Kind != domain.EntityCompany {
		t.Fatalf("NewEntity = %+v", result.NewEntity)
	}
	if result.Metadata.EntityID != "" {
		t.Fatalf("EntityID = %q, want empty for a new entity", result.Metadata.EntityID)
	}
}

func TestClassifyExistingEntity(t *testing.T) {
	modelOutput := `{
		"document_type": "invoice",
		"entity": "acme holdings llc",
		"entity_is_new": false,
		"title": "invoice"
	}`

	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeChatResponse(t, w, modelOutput)
	})

	entities := []domain.Entity{{ID: "ent-acme", Kind: domain.EntityCompany, Name: "Acme Holdings LLC"}}
	result, err := client.Classify(context.Background(), ports.ClassifyRequest{ExtractedText: "x", Entities: entities})
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if result.NewEntity != nil {
		t.Fatalf("NewEntity = %+v, want nil (existing entity)", result.NewEntity)
	}
	if result.Metadata.EntityID != "ent-acme" {
		t.Fatalf("EntityID = %q, want ent-acme", result.Metadata.EntityID)
	}
}
