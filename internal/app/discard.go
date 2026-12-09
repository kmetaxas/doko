package app

import (
	"context"
	"fmt"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// DiscardService removes a logical document that should not be filed (for
// example a reconstruction artifact with no content). It deletes the document
// and, via the repository's cascade, everything derived from it — revisions,
// classifications, and search chunks/embeddings — while leaving the source
// pages and assets untouched.
type DiscardService struct {
	Documents ports.DocumentRepository
}

// Discard deletes a non-filed document and returns it. Filed documents are
// rejected: discarding one would orphan its published file, which is a
// separate, deliberate operation.
func (s *DiscardService) Discard(ctx context.Context, id domain.ID) (domain.Document, error) {
	doc, err := s.Documents.Get(ctx, id)
	if err != nil {
		return domain.Document{}, fmt.Errorf("discard: load document: %w", err)
	}
	if doc.Status == domain.DocumentFiled {
		return domain.Document{}, fmt.Errorf("discard: cannot discard a filed document")
	}
	if err := s.Documents.Delete(ctx, id); err != nil {
		return domain.Document{}, fmt.Errorf("discard: %w", err)
	}
	return doc, nil
}
