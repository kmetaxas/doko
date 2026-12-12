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

func TestGroupByDocumentKeepsOneHitPerDocument(t *testing.T) {
	hits := []domain.SearchHit{
		{ChunkID: "c1", DocumentID: "d1", Rank: 0.9, PageRefs: []domain.ID{"p1"}},
		{ChunkID: "c2", DocumentID: "d1", Rank: 0.7, PageRefs: []domain.ID{"p2"}},
		{ChunkID: "c3", DocumentID: "d2", Rank: 0.5, PageRefs: []domain.ID{"p1"}},
		{ChunkID: "c4", DocumentID: "d1", Rank: 0.3, PageRefs: []domain.ID{"p1", "p3"}},
	}

	got := groupByDocument(hits)

	if len(got) != 2 {
		t.Fatalf("got %d hits, want 2 (one per document)", len(got))
	}
	// d1 has the highest-ranked chunk, so it leads.
	if got[0].DocumentID != "d1" || got[1].DocumentID != "d2" {
		t.Fatalf("order = %q, %q; want d1, d2", got[0].DocumentID, got[1].DocumentID)
	}
	// Representative is the top chunk, page refs merged (p1, p2, p3) in order.
	if got[0].ChunkID != "c1" {
		t.Fatalf("representative chunk = %q, want c1", got[0].ChunkID)
	}
	if got[0].Rank != 0.9 {
		t.Fatalf("representative rank = %v, want 0.9", got[0].Rank)
	}
	wantRefs := []domain.ID{"p1", "p2", "p3"}
	if len(got[0].PageRefs) != len(wantRefs) {
		t.Fatalf("page refs = %v, want %v", got[0].PageRefs, wantRefs)
	}
	for i, r := range wantRefs {
		if got[0].PageRefs[i] != r {
			t.Fatalf("page refs = %v, want %v", got[0].PageRefs, wantRefs)
		}
	}
}

func TestGroupByDocumentEmpty(t *testing.T) {
	if got := groupByDocument(nil); len(got) != 0 {
		t.Fatalf("got %d hits, want 0", len(got))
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
