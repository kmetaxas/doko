package postgres

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

func TestDocumentCreateGetUpdate(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)

	created, err := repo.Create(ctx, domain.Document{BatchID: batch.ID, Title: "March statement", FiledPath: "inbox/march.pdf"})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	if created.ID == "" {
		t.Fatal("created document has no id")
	}
	if created.Status != domain.DocumentPending {
		t.Errorf("status = %q, want %q", created.Status, domain.DocumentPending)
	}
	if created.FiledPath != "inbox/march.pdf" {
		t.Errorf("filed_path = %q, want inbox/march.pdf", created.FiledPath)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Errorf("timestamps are unset: %+v", created)
	}

	got, err := repo.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get document: %v", err)
	}
	if got.ID != created.ID || got.BatchID != batch.ID || got.Title != "March statement" {
		t.Errorf("get document = %+v, want %+v", got, created)
	}
	if got.FiledPath != "inbox/march.pdf" {
		t.Errorf("filed_path = %q, want inbox/march.pdf", got.FiledPath)
	}
	if !got.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("created_at = %v, want %v", got.CreatedAt, created.CreatedAt)
	}

	created.Status = domain.DocumentReady
	created.Title = "March statement (reviewed)"
	created.FiledPath = "inbox/march_reviewed.pdf"
	if err := repo.Update(ctx, created); err != nil {
		t.Fatalf("update document: %v", err)
	}

	got, err = repo.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get document after update: %v", err)
	}
	if got.Status != domain.DocumentReady {
		t.Errorf("status = %q, want %q", got.Status, domain.DocumentReady)
	}
	if got.Title != "March statement (reviewed)" {
		t.Errorf("title = %q, want %q", got.Title, "March statement (reviewed)")
	}
	if got.FiledPath != "inbox/march_reviewed.pdf" {
		t.Errorf("filed_path = %q, want inbox/march_reviewed.pdf", got.FiledPath)
	}
	if !got.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("created_at changed on update: %v -> %v", created.CreatedAt, got.CreatedAt)
	}
	if got.UpdatedAt.Before(created.UpdatedAt) {
		t.Errorf("updated_at went backwards: %v -> %v", created.UpdatedAt, got.UpdatedAt)
	}
}

func TestDocumentNotFound(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	if _, err := repo.Get(ctx, domain.NewID()); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("get missing document: err = %v, want ports.ErrNotFound", err)
	}
	if err := repo.Update(ctx, domain.Document{ID: domain.NewID(), Status: domain.DocumentReady}); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("update missing document: err = %v, want ports.ErrNotFound", err)
	}
	if _, err := repo.LatestRevision(ctx, domain.NewID()); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("latest revision of missing document: err = %v, want ports.ErrNotFound", err)
	}
}

func TestDocumentSaveAndLoadRevisions(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc := saveDocument(t, store, batch.ID, "Statement")

	assetID := insertAsset(t, store, ctx)
	pageOne := insertSourcePage(t, store, ctx, assetID, 1)
	pageTwo := insertSourcePage(t, store, ctx, assetID, 2)
	pageThree := insertSourcePage(t, store, ctx, assetID, 3)

	documentDate := time.Date(2024, 3, 31, 0, 0, 0, 0, time.UTC)
	firstMetadata := domain.Metadata{
		DocumentType: "statement",
		Issuer:       "Acme Bank",
		EntityID:     domain.NewID(),
		DocumentDate: &documentDate,
		TaxYear:      2024,
		Language:     "en",
	}
	first, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 1,
		PageRefs:       []domain.PageRef{{PageID: pageOne}},
		Metadata:       firstMetadata,
	})
	if err != nil {
		t.Fatalf("save first revision: %v", err)
	}
	if first.ID == "" {
		t.Fatal("saved revision has no id")
	}
	if first.CreatedAt.IsZero() {
		t.Error("saved revision has no created_at")
	}

	period := domain.Period{
		Start: time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC),
		End:   time.Date(2024, 3, 31, 0, 0, 0, 0, time.UTC),
	}
	secondMetadata := domain.Metadata{
		DocumentType:  "statement",
		Issuer:        "Acme Bank",
		EntityID:      firstMetadata.EntityID,
		CoveredPeriod: &period,
		References:    []string{"account 123"},
		Title:         "March",
	}
	secondPageRefs := []domain.PageRef{
		{PageID: pageThree, Rotation: 90},
		{PageID: pageOne},
		{PageID: pageTwo, Rotation: 180},
	}
	secondExtra := map[string]any{
		"account_number": "DE00 9876 5432 1098",
		"notes":          "annual summary",
	}
	second, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 2,
		PageRefs:       secondPageRefs,
		Metadata:       secondMetadata,
		Extra:          secondExtra,
	})
	if err != nil {
		t.Fatalf("save second revision: %v", err)
	}

	latest, err := repo.LatestRevision(ctx, doc.ID)
	if err != nil {
		t.Fatalf("latest revision: %v", err)
	}
	if latest.ID != second.ID || latest.RevisionNumber != 2 {
		t.Fatalf("latest revision = (id %q, number %d), want (id %q, number 2)",
			latest.ID, latest.RevisionNumber, second.ID)
	}
	if !reflect.DeepEqual(latest.PageRefs, secondPageRefs) {
		t.Errorf("page refs = %#v, want %#v", latest.PageRefs, secondPageRefs)
	}
	if !reflect.DeepEqual(latest.Metadata, secondMetadata) {
		t.Errorf("metadata = %#v, want %#v", latest.Metadata, secondMetadata)
	}
	if !reflect.DeepEqual(latest.Extra, secondExtra) {
		t.Errorf("extra = %#v, want %#v", latest.Extra, secondExtra)
	}
	if !latest.CreatedAt.Equal(second.CreatedAt) {
		t.Errorf("created_at = %v, want %v", latest.CreatedAt, second.CreatedAt)
	}
}

func TestDocumentLatestRevisionWithoutPages(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc := saveDocument(t, store, batch.ID, "Empty")

	// A revision may carry metadata only; page refs are optional.
	if _, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 1,
		Metadata:       domain.Metadata{DocumentType: "receipt"},
	}); err != nil {
		t.Fatalf("save revision: %v", err)
	}

	latest, err := repo.LatestRevision(ctx, doc.ID)
	if err != nil {
		t.Fatalf("latest revision: %v", err)
	}
	if len(latest.PageRefs) != 0 {
		t.Errorf("page refs = %#v, want empty", latest.PageRefs)
	}
}

func TestDocumentSaveRevisionValidation(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc := saveDocument(t, store, batch.ID, "Statement")

	if _, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 0,
	}); err == nil {
		t.Error("save revision with number 0: want error, got nil")
	}

	if _, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 1,
	}); err != nil {
		t.Fatalf("save revision: %v", err)
	}
	if _, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 1,
	}); err == nil {
		t.Error("save duplicate revision number: want error, got nil")
	}

	if _, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     domain.NewID(),
		RevisionNumber: 1,
	}); err == nil {
		t.Error("save revision for missing document: want error, got nil")
	}
}

func TestDocumentDelete(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc := saveDocument(t, store, batch.ID, "Discard me")

	if err := repo.Delete(ctx, doc.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.Get(ctx, doc.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("get after delete: want ErrNotFound, got %v", err)
	}
	// Deleting a non-existent document is ErrNotFound, not a silent success.
	if err := repo.Delete(ctx, doc.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("delete missing document: want ErrNotFound, got %v", err)
	}
}
