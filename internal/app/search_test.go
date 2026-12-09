package app

import (
	"context"
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

func TestRRFFuseDedupsAndOrders(t *testing.T) {
	a := []domain.SearchHit{
		{ChunkID: "a", Rank: 1},
		{ChunkID: "b", Rank: 0.8},
		{ChunkID: "c", Rank: 0.6},
	}
	b := []domain.SearchHit{
		{ChunkID: "b", Rank: 0.9}, // also in a
		{ChunkID: "d", Rank: 0.7},
	}

	fused := rrfFuse(a, b)

	// b appears in both lists → highest fused score → first.
	if len(fused) != 4 {
		t.Fatalf("fused len = %d, want 4 (deduped)", len(fused))
	}
	if fused[0].ChunkID != "b" {
		t.Fatalf("fused[0] = %q, want b (top of both lists)", fused[0].ChunkID)
	}
	// No duplicate ids.
	seen := map[domain.ID]bool{}
	for _, h := range fused {
		if seen[h.ChunkID] {
			t.Fatalf("duplicate id %q in fused result", h.ChunkID)
		}
		seen[h.ChunkID] = true
	}
}

func TestRRFFuseEmpty(t *testing.T) {
	if got := rrfFuse(nil, nil); len(got) != 0 {
		t.Fatalf("fused = %v, want empty", got)
	}
}

type fakeEmbedder struct {
	vectors [][]float32
	err     error
}

func (f *fakeEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return f.vectors, f.err
}

func TestIndexDocumentEmbedsChunks(t *testing.T) {
	repo := &fakeSearchRepo{}
	embedder := &fakeEmbedder{vectors: [][]float32{{1, 2, 3}, {4, 5, 6}}}
	svc := &IndexingService{Search: repo, Embedder: embedder, EmbedModel: "test-model"}

	pages := []domain.SourcePage{{ID: "p1", Text: "hello"}}
	refs := []domain.PageRef{{PageID: "p1"}}
	meta := domain.Metadata{Title: "T", Description: "D"}

	if err := svc.IndexDocument(context.Background(), domain.NewID(), refs, pages, meta); err != nil {
		t.Fatalf("IndexDocument: %v", err)
	}
	if len(repo.chunks) != 2 {
		t.Fatalf("chunks = %d, want 2", len(repo.chunks))
	}
}

func TestSearchServiceUnknownMode(t *testing.T) {
	svc := &SearchService{}
	if _, err := svc.Search(context.Background(), "x", ports.SearchFilter{}, "bogus", 10); err == nil {
		t.Fatal("expected error for unknown mode")
	}
}

func TestEnrichAndFilterSetsFiledPath(t *testing.T) {
	docID := domain.NewID()
	docs := newFakeDocRepo()
	docs.docs[docID] = domain.Document{
		ID:        docID,
		BatchID:   domain.NewID(),
		Status:    domain.DocumentFiled,
		FiledPath: "inbox/x.pdf",
	}
	docs.revisions[docID] = []domain.DocumentRevision{{
		DocumentID:     docID,
		RevisionNumber: 1,
		Metadata:       domain.Metadata{DocumentType: "invoice", EntityID: "e1"},
	}}
	entities := &fakeEntityRepo{entities: []domain.Entity{{ID: "e1", Name: "Acme"}}}

	svc := &SearchService{Documents: docs, Entities: entities}

	got := svc.enrichAndFilter(context.Background(),
		[]domain.SearchHit{{ChunkID: "c1", DocumentID: docID}},
		ports.SearchFilter{}, 10)

	if len(got) != 1 {
		t.Fatalf("got %d hits, want 1", len(got))
	}
	if got[0].FiledPath != "inbox/x.pdf" {
		t.Errorf("FiledPath = %q, want inbox/x.pdf", got[0].FiledPath)
	}
}
