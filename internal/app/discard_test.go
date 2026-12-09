package app

import (
	"context"
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
)

func TestDiscardRemovesNonFiledDocument(t *testing.T) {
	docs := newFakeDocRepo()
	id := domain.NewID()
	docs.docs[id] = domain.Document{ID: id, BatchID: domain.NewID(), Status: domain.DocumentReady}
	docs.revisions[id] = []domain.DocumentRevision{{ID: domain.NewID(), DocumentID: id, RevisionNumber: 1}}

	svc := &DiscardService{Documents: docs}
	doc, err := svc.Discard(context.Background(), id)
	if err != nil {
		t.Fatalf("Discard: %v", err)
	}
	if doc.ID != id {
		t.Fatalf("discarded doc id = %s, want %s", doc.ID, id)
	}
	if _, err := docs.Get(context.Background(), id); err == nil {
		t.Fatal("expected document to be deleted")
	}
}

func TestDiscardRejectsFiledDocument(t *testing.T) {
	docs := newFakeDocRepo()
	id := domain.NewID()
	docs.docs[id] = domain.Document{ID: id, BatchID: domain.NewID(), Status: domain.DocumentFiled}

	svc := &DiscardService{Documents: docs}
	if _, err := svc.Discard(context.Background(), id); err == nil {
		t.Fatal("expected error discarding a filed document")
	}
	// The document must still exist.
	if _, err := docs.Get(context.Background(), id); err != nil {
		t.Fatalf("filed document should remain: %v", err)
	}
}
