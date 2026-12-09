package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// IndexingService turns a document's revision into searchable chunks: one chunk
// per non-blank page, plus a summary chunk from the AI title and description.
// When an Embedder is configured it also embeds each chunk for semantic search.
type IndexingService struct {
	Search     ports.SearchRepository
	Embedder   ports.Embedder
	EmbedModel string
}

// IndexDocument clears any existing chunks for the document and stores fresh
// ones. pages provides the extracted text; refs is the document's ordered page
// list; metadata supplies the title and description.
func (s *IndexingService) IndexDocument(ctx context.Context, documentID domain.ID, refs []domain.PageRef, pages []domain.SourcePage, metadata domain.Metadata) error {
	byID := make(map[domain.ID]domain.SourcePage, len(pages))
	for _, p := range pages {
		byID[p.ID] = p
	}

	var chunks []domain.Chunk
	for i, ref := range refs {
		p, ok := byID[ref.PageID]
		if !ok || strings.TrimSpace(p.Text) == "" {
			continue
		}
		chunks = append(chunks, domain.Chunk{
			ID:         domain.NewID(),
			DocumentID: documentID,
			Kind:       domain.ChunkPage,
			Index:      i,
			Text:       p.Text,
			PageRefs:   []domain.ID{ref.PageID},
		})
	}

	if summary := strings.TrimSpace(metadata.Title + "\n" + metadata.Description); summary != "" {
		chunks = append(chunks, domain.Chunk{
			ID:         domain.NewID(),
			DocumentID: documentID,
			Kind:       domain.ChunkSummary,
			Index:      len(chunks),
			Text:       summary,
		})
	}

	if err := s.Search.ClearDocument(ctx, documentID); err != nil {
		return err
	}
	if len(chunks) == 0 {
		return nil
	}
	if err := s.Search.IndexChunks(ctx, chunks); err != nil {
		return err
	}
	return s.embedChunks(ctx, chunks)
}

// embedChunks embeds each chunk and stores the vectors. It is a no-op when no
// embedder is configured.
func (s *IndexingService) embedChunks(ctx context.Context, chunks []domain.Chunk) error {
	if s.Embedder == nil {
		return nil
	}
	texts := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = c.Text
	}
	vectors, err := s.Embedder.Embed(ctx, texts)
	if err != nil {
		return fmt.Errorf("index: embed: %w", err)
	}
	if len(vectors) != len(chunks) {
		return fmt.Errorf("index: embed returned %d vectors for %d chunks", len(vectors), len(chunks))
	}

	embeddings := make([]domain.Embedding, 0, len(chunks))
	for i, c := range chunks {
		embeddings = append(embeddings, domain.Embedding{
			ChunkID:    c.ID,
			Model:      s.EmbedModel,
			Dimensions: len(vectors[i]),
			Vector:     vectors[i],
		})
	}
	return s.Search.IndexEmbeddings(ctx, embeddings)
}
