package postgres

import (
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
)

func TestSearchIndexAndQuery(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)

	doc, err := store.Documents().Create(ctx, domain.Document{BatchID: batch.ID, Title: "Test document"})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}

	repo := store.Search()
	chunks := []domain.Chunk{
		{ID: domain.NewID(), DocumentID: doc.ID, Kind: domain.ChunkPage, Index: 0, Text: "This bank statement shows a balance of one thousand euros.", PageRefs: []domain.ID{"p1"}},
		{ID: domain.NewID(), DocumentID: doc.ID, Kind: domain.ChunkSummary, Index: 1, Text: "Monthly bank statement for Acme S.A."},
	}
	if err := repo.IndexChunks(ctx, chunks); err != nil {
		t.Fatalf("index chunks: %v", err)
	}

	hits, err := repo.Search(ctx, "bank statement", 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected at least one hit for 'bank statement'")
	}
	if hits[0].DocumentID != doc.ID {
		t.Fatalf("hit document = %q, want %q", hits[0].DocumentID, doc.ID)
	}
	if hits[0].Title != "Test document" {
		t.Fatalf("hit title = %q", hits[0].Title)
	}

	// Clear and confirm empty.
	if err := repo.ClearDocument(ctx, doc.ID); err != nil {
		t.Fatalf("clear: %v", err)
	}
	hits, err = repo.Search(ctx, "bank", 10)
	if err != nil {
		t.Fatalf("search after clear: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("hits after clear = %d, want 0", len(hits))
	}
}

func TestSearchNoQuery(t *testing.T) {
	store := testStore(t)
	hits, err := store.Search().Search(t.Context(), "   ", 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("hits = %d, want 0", len(hits))
	}
}

func TestVectorSearch(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc, err := store.Documents().Create(ctx, domain.Document{BatchID: batch.ID, Title: "Tax letter"})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}

	repo := store.Search()
	chunks := []domain.Chunk{
		{ID: domain.NewID(), DocumentID: doc.ID, Kind: domain.ChunkSummary, Index: 0, Text: "a letter about my Luxembourg tax declaration"},
	}
	if err := repo.IndexChunks(ctx, chunks); err != nil {
		t.Fatalf("index chunks: %v", err)
	}

	// Two embeddings: one close to the query, one far.
	vec := make([]float32, 768)
	vec[0] = 1
	if err := repo.IndexEmbeddings(ctx, []domain.Embedding{
		{ChunkID: chunks[0].ID, Model: "nomic-embed-text", Dimensions: 768, Vector: vec},
	}); err != nil {
		t.Fatalf("index embeddings: %v", err)
	}

	hits, err := repo.VectorSearch(ctx, vec, 10)
	if err != nil {
		t.Fatalf("vector search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected at least one vector hit")
	}
	if hits[0].DocumentID != doc.ID {
		t.Fatalf("hit document = %q, want %q", hits[0].DocumentID, doc.ID)
	}
}
