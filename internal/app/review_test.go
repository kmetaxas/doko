package app

import (
	"context"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

func TestReviewAssignsEntityAndMarksReady(t *testing.T) {
	docs := newFakeDocRepo()
	doc := domain.Document{ID: domain.NewID(), BatchID: domain.NewID(), Status: domain.DocumentNeedsReview}
	docs.docs[doc.ID] = doc
	docs.revisions[doc.ID] = []domain.DocumentRevision{{
		ID:             domain.NewID(),
		DocumentID:     doc.ID,
		RevisionNumber: 1,
		PageRefs:       []domain.PageRef{{PageID: "p1"}},
		Metadata:       domain.Metadata{DocumentType: "invoice", Issuer: "Acme", EntityID: ""},
	}}

	svc := &ReviewService{Documents: docs}
	got, err := svc.Review(context.Background(), doc.ID, ReviewCorrection{EntityID: "acme"})
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if got.Status != domain.DocumentReady {
		t.Fatalf("status = %q, want ready", got.Status)
	}

	revs := docs.revisions[doc.ID]
	if len(revs) != 2 {
		t.Fatalf("revisions = %d, want 2 (original + correction)", len(revs))
	}
	if revs[1].RevisionNumber != 2 {
		t.Fatalf("revision number = %d, want 2", revs[1].RevisionNumber)
	}
	if revs[1].Metadata.EntityID != "acme" {
		t.Fatalf("entity = %q, want acme", revs[1].Metadata.EntityID)
	}
	// Uncorrected fields are preserved from the original proposal.
	if revs[1].Metadata.DocumentType != "invoice" || revs[1].Metadata.Issuer != "Acme" {
		t.Fatalf("original metadata not preserved: %+v", revs[1].Metadata)
	}
}

func TestReviewCorrectionFields(t *testing.T) {
	docs := newFakeDocRepo()
	doc := domain.Document{ID: domain.NewID(), BatchID: domain.NewID(), Status: domain.DocumentNeedsReview}
	docs.docs[doc.ID] = doc
	docs.revisions[doc.ID] = []domain.DocumentRevision{{
		ID:             domain.NewID(),
		DocumentID:     doc.ID,
		RevisionNumber: 1,
		PageRefs:       []domain.PageRef{{PageID: "p1"}},
		Metadata:       domain.Metadata{DocumentType: "letter", EntityID: "person"},
	}}

	d := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	svc := &ReviewService{Documents: docs}
	if _, err := svc.Review(context.Background(), doc.ID, ReviewCorrection{
		DocumentType: "invoice",
		DocumentDate: &d,
	}); err != nil {
		t.Fatalf("Review: %v", err)
	}

	rev := docs.revisions[doc.ID][1]
	if rev.Metadata.DocumentType != "invoice" {
		t.Fatalf("document_type = %q, want invoice", rev.Metadata.DocumentType)
	}
	if rev.Metadata.DocumentDate == nil || !rev.Metadata.DocumentDate.Equal(d) {
		t.Fatalf("date = %v, want %v", rev.Metadata.DocumentDate, d)
	}
}
