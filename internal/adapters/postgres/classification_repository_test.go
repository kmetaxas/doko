package postgres

import (
	"reflect"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

func TestClassificationSaveListByDocument(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Classifications()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc := saveDocument(t, store, batch.ID, "Statement")

	base := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)

	documentDate := time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)
	firstMetadata := domain.Metadata{
		DocumentType: "statement",
		Issuer:       "Acme Bank",
		EntityID:     domain.NewID(),
		DocumentDate: &documentDate,
		TaxYear:      2024,
		Language:     "en",
	}
	firstExtra := map[string]any{
		"account_number": "DE00 1234 5678 9012",
		"balance":        1234.56,
		"overdue":        false,
	}

	first, err := repo.Save(ctx, domain.Classification{
		DocumentID:    doc.ID,
		Metadata:      firstMetadata,
		Extra:         firstExtra,
		Evidence:      []string{"page 1: account number", "page 2: total"},
		Ambiguities:   []string{"issuer name unclear"},
		Model:         "test-model",
		PromptVersion: "v1",
		Confidence:    0.72,
		Status:        domain.ClassificationProposed,
		CreatedAt:     base,
	})
	if err != nil {
		t.Fatalf("save first classification: %v", err)
	}
	if first.ID == "" {
		t.Fatal("saved classification has no id")
	}

	// A second proposal created later; ordering must follow created_at.
	second, err := repo.Save(ctx, domain.Classification{
		DocumentID:    doc.ID,
		Metadata:      domain.Metadata{DocumentType: "receipt"},
		Model:         "test-model",
		PromptVersion: "v2",
		Confidence:    0.55,
		Status:        domain.ClassificationPending,
		CreatedAt:     base.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("save second classification: %v", err)
	}

	list, err := repo.ListByDocument(ctx, doc.ID)
	if err != nil {
		t.Fatalf("list classifications: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list returned %d classifications, want 2", len(list))
	}
	if list[0].ID != first.ID || list[1].ID != second.ID {
		t.Errorf("list order = [%v %v], want [%v %v]",
			list[0].CreatedAt, list[1].CreatedAt, first.CreatedAt, second.CreatedAt)
	}

	got := list[0]
	if got.DocumentID != doc.ID || got.Status != domain.ClassificationProposed {
		t.Errorf("classification = %+v, want document %q status proposed", got, doc.ID)
	}
	if !reflect.DeepEqual(got.Metadata, firstMetadata) {
		t.Errorf("metadata = %#v, want %#v", got.Metadata, firstMetadata)
	}
	if !reflect.DeepEqual(got.Extra, firstExtra) {
		t.Errorf("extra = %#v, want %#v", got.Extra, firstExtra)
	}
	if !reflect.DeepEqual(got.Evidence, []string{"page 1: account number", "page 2: total"}) {
		t.Errorf("evidence = %#v, want the saved evidence", got.Evidence)
	}
	if !reflect.DeepEqual(got.Ambiguities, []string{"issuer name unclear"}) {
		t.Errorf("ambiguities = %#v, want the saved ambiguities", got.Ambiguities)
	}
	if got.Model != "test-model" || got.PromptVersion != "v1" {
		t.Errorf("model/prompt version = %q/%q, want test-model/v1", got.Model, got.PromptVersion)
	}
	if got.Confidence != 0.72 {
		t.Errorf("confidence = %v, want 0.72", got.Confidence)
	}
	if !got.CreatedAt.Equal(base) {
		t.Errorf("created_at = %v, want %v", got.CreatedAt, base)
	}
}

func TestClassificationSaveDefaultsCreatedAt(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Classifications()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc := saveDocument(t, store, batch.ID, "Statement")

	saved, err := repo.Save(ctx, domain.Classification{
		DocumentID: doc.ID,
		Model:      "test-model",
		Status:     domain.ClassificationPending,
	})
	if err != nil {
		t.Fatalf("save classification: %v", err)
	}
	if saved.CreatedAt.IsZero() {
		t.Error("created_at was not defaulted")
	}
}

func TestClassificationListByDocumentEmpty(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()

	list, err := store.Classifications().ListByDocument(ctx, domain.NewID())
	if err != nil {
		t.Fatalf("list classifications for unknown document: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("list for unknown document returned %d rows, want 0", len(list))
	}
}
