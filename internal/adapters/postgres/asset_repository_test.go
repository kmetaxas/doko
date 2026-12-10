package postgres

import (
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

func TestAssetDeletableOlderThan(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()

	old := time.Now().Add(-10 * 24 * time.Hour)
	cutoff := time.Now().Add(-5 * 24 * time.Hour)

	// 1. An unreferenced old asset is deletable.
	orphan, err := store.Assets().Save(ctx, domain.Asset{SHA256: "orphan", Size: 1, MIMEType: "application/pdf", Path: "/orphan", CreatedAt: old})
	if err != nil {
		t.Fatalf("save orphan: %v", err)
	}

	// 2. An asset referenced by an unfiled document is NOT deletable.
	kept, err := store.Assets().Save(ctx, domain.Asset{SHA256: "kept", Size: 1, MIMEType: "application/pdf", Path: "/kept", CreatedAt: old})
	if err != nil {
		t.Fatalf("save kept: %v", err)
	}
	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	page, err := store.Pages().Save(ctx, domain.SourcePage{AssetID: kept.ID, Number: 1, Text: "x"})
	if err != nil {
		t.Fatalf("save page: %v", err)
	}
	doc, err := store.Documents().Create(ctx, domain.Document{BatchID: batch.ID, Status: domain.DocumentNeedsReview})
	if err != nil {
		t.Fatalf("create doc: %v", err)
	}
	if _, err := store.Documents().SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 1,
		PageRefs:       []domain.PageRef{{PageID: page.ID}},
	}); err != nil {
		t.Fatalf("save revision: %v", err)
	}

	deletable, err := store.Assets().DeletableOlderThan(ctx, cutoff)
	if err != nil {
		t.Fatalf("deletable: %v", err)
	}

	ids := map[domain.ID]bool{}
	for _, a := range deletable {
		ids[a.ID] = true
	}
	if !ids[orphan.ID] {
		t.Errorf("orphan asset should be deletable")
	}
	if ids[kept.ID] {
		t.Errorf("asset referenced by an unfiled document should NOT be deletable")
	}

	// Marking the document filed releases the asset.
	doc.Status = domain.DocumentFiled
	if err := store.Documents().Update(ctx, doc); err != nil {
		t.Fatalf("update doc: %v", err)
	}
	deletable, err = store.Assets().DeletableOlderThan(ctx, cutoff)
	if err != nil {
		t.Fatalf("deletable after filed: %v", err)
	}
	ids = map[domain.ID]bool{}
	for _, a := range deletable {
		ids[a.ID] = true
	}
	if !ids[kept.ID] {
		t.Errorf("asset referenced by a filed document should be deletable")
	}
}
