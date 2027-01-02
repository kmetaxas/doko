package app

import (
	"context"
	"fmt"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// ReviewCorrection carries the fields a user may correct during review. Zero
// values mean "leave unchanged".
// ReviewCorrection carries the fields a user may correct during review. Zero
// values mean "leave unchanged".
type ReviewCorrection struct {
	EntityID     domain.ID
	CategoryID   domain.ID
	DocumentType string
	Issuer       string
	DocumentDate *time.Time
}

// ReviewService lets a user correct a document's classification and mark it
// ready for filing. Correcting produces a new revision (preserving the AI's
// original proposal as history) and moves the document out of needs_review.
type ReviewService struct {
	Documents ports.DocumentRepository
}

// Review applies the correction and marks the document ready.
//
// Filed documents are rejected: a review of a filed document would silently
// republish it over its own destination file. Re-filing a filed document is a
// deliberate, separate operation.
func (s *ReviewService) Review(ctx context.Context, documentID domain.ID, correction ReviewCorrection) (domain.Document, error) {
	doc, err := s.Documents.Get(ctx, documentID)
	if err != nil {
		return domain.Document{}, fmt.Errorf("review: load document: %w", err)
	}
	if doc.Status == domain.DocumentFiled {
		return domain.Document{}, fmt.Errorf("review: document is already filed")
	}

	rev, err := s.Documents.LatestRevision(ctx, documentID)
	if err != nil {
		return domain.Document{}, fmt.Errorf("review: load revision: %w", err)
	}

	if correction.EntityID != "" {
		rev.Metadata.EntityID = correction.EntityID
	}
	if correction.CategoryID != "" {
		rev.Metadata.CategoryID = correction.CategoryID
	}
	if correction.DocumentType != "" {
		rev.Metadata.DocumentType = correction.DocumentType
	}
	if correction.Issuer != "" {
		rev.Metadata.Issuer = correction.Issuer
	}
	if correction.DocumentDate != nil {
		rev.Metadata.DocumentDate = correction.DocumentDate
	}

	rev.ID = domain.NewID()
	rev.RevisionNumber++
	rev.CreatedAt = time.Now()
	if _, err := s.Documents.SaveRevision(ctx, rev); err != nil {
		return domain.Document{}, fmt.Errorf("review: save revision: %w", err)
	}

	doc.Status = domain.DocumentReady
	if err := s.Documents.Update(ctx, doc); err != nil {
		return domain.Document{}, fmt.Errorf("review: mark ready: %w", err)
	}
	return doc, nil
}
