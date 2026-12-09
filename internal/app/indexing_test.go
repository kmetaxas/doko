package app

import (
	"context"
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
)

type fakeSearchRepo struct {
	chunks []domain.Chunk
}

func (f *fakeSearchRepo) IndexChunks(ctx context.Context, chunks []domain.Chunk) error {
	f.chunks = append(f.chunks, chunks...)
	return nil
}
func (f *fakeSearchRepo) ClearDocument(ctx context.Context, documentID domain.ID) error { return nil }
func (f *fakeSearchRepo) Search(ctx context.Context, query string, limit int) ([]domain.SearchHit, error) {
	return nil, nil
}
func (f *fakeSearchRepo) IndexEmbeddings(ctx context.Context, embeddings []domain.Embedding) error {
	return nil
}
func (f *fakeSearchRepo) VectorSearch(ctx context.Context, vector []float32, limit int) ([]domain.SearchHit, error) {
	return nil, nil
}

func TestIndexDocumentBuildsChunks(t *testing.T) {
	repo := &fakeSearchRepo{}
	svc := &IndexingService{Search: repo}

	docID := domain.NewID()
	pages := []domain.SourcePage{
		{ID: "p1", Text: "page one text"},
		{ID: "p2", Text: "page two text"},
		{ID: "p3", Text: "", Blank: true},
	}
	refs := []domain.PageRef{{PageID: "p1"}, {PageID: "p3"}}
	metadata := domain.Metadata{Title: "A statement", Description: "Monthly bank statement"}

	if err := svc.IndexDocument(context.Background(), docID, refs, pages, metadata); err != nil {
		t.Fatalf("IndexDocument: %v", err)
	}

	// p1 (content) + summary. p3 is blank and skipped; p2 is not in refs.
	if len(repo.chunks) != 2 {
		t.Fatalf("chunks = %d, want 2 (page + summary)", len(repo.chunks))
	}
	if repo.chunks[0].Kind != domain.ChunkPage || repo.chunks[0].Text != "page one text" {
		t.Fatalf("chunk[0] = %+v", repo.chunks[0])
	}
	if repo.chunks[0].PageRefs[0] != "p1" {
		t.Fatalf("page ref = %v, want p1", repo.chunks[0].PageRefs)
	}
	if repo.chunks[1].Kind != domain.ChunkSummary {
		t.Fatalf("chunk[1] kind = %q, want summary", repo.chunks[1].Kind)
	}
	if repo.chunks[1].Text != "A statement\nMonthly bank statement" {
		t.Fatalf("summary text = %q", repo.chunks[1].Text)
	}
}

func TestIndexDocumentNoSummary(t *testing.T) {
	repo := &fakeSearchRepo{}
	svc := &IndexingService{Search: repo}

	pages := []domain.SourcePage{{ID: "p1", Text: "text"}}
	refs := []domain.PageRef{{PageID: "p1"}}

	if err := svc.IndexDocument(context.Background(), domain.NewID(), refs, pages, domain.Metadata{}); err != nil {
		t.Fatalf("IndexDocument: %v", err)
	}
	// No title/description → no summary chunk.
	if len(repo.chunks) != 1 {
		t.Fatalf("chunks = %d, want 1 (page only)", len(repo.chunks))
	}
}
