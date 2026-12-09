package ports

import (
	"context"

	"github.com/kmetaxas/doko/internal/domain"
)

// SearchFilter narrows a search by structured metadata.
type SearchFilter struct {
	EntityID     domain.ID
	DocumentType string
}

// SearchMode selects the retrieval strategy.
type SearchMode string

const (
	// SearchKeyword matches terms via full-text search.
	SearchKeyword SearchMode = "keyword"
	// SearchSemantic matches by embedding similarity.
	SearchSemantic SearchMode = "semantic"
	// SearchHybrid combines keyword and semantic with rank fusion.
	SearchHybrid SearchMode = "hybrid"
)

// SearchRepository stores and queries searchable document text.
type SearchRepository interface {
	// IndexChunks stores chunks for a document. Callers should ClearDocument
	// first to avoid stale chunks from a previous index.
	IndexChunks(ctx context.Context, chunks []domain.Chunk) error
	// ClearDocument removes all chunks for a document.
	ClearDocument(ctx context.Context, documentID domain.ID) error
	// Search returns matching chunks (with a snippet and rank) ordered by
	// relevance. It matches on extracted text and summaries.
	Search(ctx context.Context, query string, limit int) ([]domain.SearchHit, error)
	// IndexEmbeddings stores embeddings for chunks.
	IndexEmbeddings(ctx context.Context, embeddings []domain.Embedding) error
	// VectorSearch returns chunks whose embeddings are nearest to the query
	// vector, ordered by cosine similarity (descending).
	VectorSearch(ctx context.Context, vector []float32, limit int) ([]domain.SearchHit, error)
}
