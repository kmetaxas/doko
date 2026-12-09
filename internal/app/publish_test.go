package app

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

func TestPublishBatchFilesReadyAndSkipsReview(t *testing.T) {
	assets := newFakeAssetStore()
	srcAsset, err := assets.Put(context.Background(), io.NopCloser(strings.NewReader("srcpdf")))
	if err != nil {
		t.Fatal(err)
	}

	pageID := domain.ID("p1")
	pages := &fakePageRepo{pages: []domain.SourcePage{{ID: pageID, AssetID: srcAsset.ID, Number: 1}}}

	entity := domain.Entity{ID: "acme", Kind: domain.EntityPerson, Name: "Acme S.A."}
	entities := &fakeEntityRepo{entities: []domain.Entity{entity}}

	batchID := domain.NewID()
	batches := newFakeBatchRepo()
	batches.batches[batchID] = domain.ScanBatch{ID: batchID, SourceID: domain.NewID(), Status: domain.BatchApproved}

	docDate := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	readyDoc := domain.Document{ID: domain.NewID(), BatchID: batchID, Status: domain.DocumentReady}
	needsReviewDoc := domain.Document{ID: domain.NewID(), BatchID: batchID, Status: domain.DocumentNeedsReview}

	docs := newFakeDocRepo()
	docs.docs[readyDoc.ID] = readyDoc
	docs.docs[needsReviewDoc.ID] = needsReviewDoc
	docs.revisions[readyDoc.ID] = []domain.DocumentRevision{{
		ID:             domain.NewID(),
		DocumentID:     readyDoc.ID,
		RevisionNumber: 1,
		PageRefs:       []domain.PageRef{{PageID: pageID}},
		Metadata: domain.Metadata{
			DocumentType: "invoice",
			Issuer:       "Acme",
			EntityID:     entity.ID,
			DocumentDate: &docDate,
			TaxYear:      2026,
		},
	}}

	assembler := &DocumentAssembler{Assets: assets, Pages: pages, PDF: &recordingPDF{}}
	filing := &FilingService{Assets: assets, Filer: &fakeFiler{}}
	rule := domain.RoutingRule{
		DestinationRoot: "/filed",
		PathTemplate:    "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}.pdf",
		Categories:      map[string]string{"invoice": "invoices"},
	}

	svc := &PublishService{
		Batches:   batches,
		Documents: docs,
		Entities:  entities,
		Assembler: assembler,
		Filing:    filing,
		Rule:      rule,
	}

	result, err := svc.PublishBatch(context.Background(), batchID)
	if err != nil {
		t.Fatalf("PublishBatch: %v", err)
	}
	if result.Filed != 1 || result.Skipped != 1 {
		t.Fatalf("result = %+v, want filed=1 skipped=1", result)
	}

	updated, _ := docs.Get(context.Background(), readyDoc.ID)
	if updated.Status != domain.DocumentFiled {
		t.Fatalf("ready doc status = %q, want filed", updated.Status)
	}
	if updated.FiledPath == "" {
		t.Fatal("filed document has no filed path")
	}
}

func TestPublishBatchRejectsUnapprovedBatch(t *testing.T) {
	batchID := domain.NewID()
	batches := newFakeBatchRepo()
	batches.batches[batchID] = domain.ScanBatch{ID: batchID, SourceID: domain.NewID(), Status: domain.BatchCollecting}

	svc := &PublishService{Batches: batches}
	if _, err := svc.PublishBatch(context.Background(), batchID); err == nil {
		t.Fatal("expected error publishing an unapproved batch")
	}
}

func TestPublishBatchMarksBatchFiledWhenComplete(t *testing.T) {
	assets := newFakeAssetStore()
	srcAsset, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("srcpdf")))

	pageID := domain.ID("p1")
	pages := &fakePageRepo{pages: []domain.SourcePage{{ID: pageID, AssetID: srcAsset.ID, Number: 1}}}

	entity := domain.Entity{ID: "acme", Kind: domain.EntityPerson, Name: "Acme S.A."}
	entities := &fakeEntityRepo{entities: []domain.Entity{entity}}

	batchID := domain.NewID()
	batches := newFakeBatchRepo()
	batches.batches[batchID] = domain.ScanBatch{ID: batchID, SourceID: domain.NewID(), Status: domain.BatchApproved}

	docDate := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	doc := domain.Document{ID: domain.NewID(), BatchID: batchID, Status: domain.DocumentReady}
	docs := newFakeDocRepo()
	docs.docs[doc.ID] = doc
	docs.revisions[doc.ID] = []domain.DocumentRevision{{
		ID:             domain.NewID(),
		DocumentID:     doc.ID,
		RevisionNumber: 1,
		PageRefs:       []domain.PageRef{{PageID: pageID}},
		Metadata:       domain.Metadata{DocumentType: "invoice", EntityID: entity.ID, DocumentDate: &docDate, TaxYear: 2026},
	}}

	svc := &PublishService{
		Batches:   batches,
		Documents: docs,
		Entities:  entities,
		Assembler: &DocumentAssembler{Assets: assets, Pages: pages, PDF: &recordingPDF{}},
		Filing:    &FilingService{Assets: assets, Filer: &fakeFiler{}},
		Rule:      domain.RoutingRule{DestinationRoot: "/filed", PathTemplate: "{scope}/{entity}/{year}.pdf"},
	}

	result, err := svc.PublishBatch(context.Background(), batchID)
	if err != nil {
		t.Fatalf("PublishBatch: %v", err)
	}
	if result.Filed != 1 {
		t.Fatalf("filed = %d, want 1", result.Filed)
	}

	batch, err := batches.Get(context.Background(), batchID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Status != domain.BatchFiled {
		t.Fatalf("batch status = %q, want filed", batch.Status)
	}
}

func TestPublishBatchSkipsUnknownEntity(t *testing.T) {
	assets := newFakeAssetStore()
	srcAsset, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("srcpdf")))

	pageID := domain.ID("p1")
	pages := &fakePageRepo{pages: []domain.SourcePage{{ID: pageID, AssetID: srcAsset.ID, Number: 1}}}

	batchID := domain.NewID()
	batches := newFakeBatchRepo()
	batches.batches[batchID] = domain.ScanBatch{ID: batchID, SourceID: domain.NewID(), Status: domain.BatchApproved}

	doc := domain.Document{ID: domain.NewID(), BatchID: batchID, Status: domain.DocumentReady}
	docs := newFakeDocRepo()
	docs.docs[doc.ID] = doc
	docs.revisions[doc.ID] = []domain.DocumentRevision{{
		ID:             domain.NewID(),
		DocumentID:     doc.ID,
		RevisionNumber: 1,
		PageRefs:       []domain.PageRef{{PageID: pageID}},
		Metadata:       domain.Metadata{DocumentType: "invoice", EntityID: "unknown-entity"},
	}}

	svc := &PublishService{
		Batches:   batches,
		Documents: docs,
		Entities:  &fakeEntityRepo{}, // empty registry
		Assembler: &DocumentAssembler{Assets: assets, Pages: pages, PDF: &recordingPDF{}},
		Filing:    &FilingService{Assets: assets, Filer: &fakeFiler{}},
		Rule:      domain.RoutingRule{DestinationRoot: "/filed", PathTemplate: "{scope}/{entity}/{year}.pdf"},
	}

	result, err := svc.PublishBatch(context.Background(), batchID)
	if err != nil {
		t.Fatalf("PublishBatch: %v", err)
	}
	if result.Filed != 0 || result.Skipped != 1 {
		t.Fatalf("result = %+v, want filed=0 skipped=1", result)
	}
	if result.SkippedNoOwner != 1 {
		t.Fatalf("SkippedNoOwner = %d, want 1", result.SkippedNoOwner)
	}
}

func TestPublishBatchSkipsEmptyRevision(t *testing.T) {
	assets := newFakeAssetStore()
	srcAsset, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("srcpdf")))

	pageID := domain.ID("p1")
	pages := &fakePageRepo{pages: []domain.SourcePage{{ID: pageID, AssetID: srcAsset.ID, Number: 1}}}

	entity := domain.Entity{ID: "acme", Kind: domain.EntityPerson, Name: "Acme S.A."}
	entities := &fakeEntityRepo{entities: []domain.Entity{entity}}

	batchID := domain.NewID()
	batches := newFakeBatchRepo()
	batches.batches[batchID] = domain.ScanBatch{ID: batchID, SourceID: domain.NewID(), Status: domain.BatchApproved}

	doc := domain.Document{ID: domain.NewID(), BatchID: batchID, Status: domain.DocumentReady}
	docs := newFakeDocRepo()
	docs.docs[doc.ID] = doc
	// A ready document whose revision has no pages (a reconstruction artifact).
	docs.revisions[doc.ID] = []domain.DocumentRevision{{
		ID:             domain.NewID(),
		DocumentID:     doc.ID,
		RevisionNumber: 1,
		PageRefs:       []domain.PageRef{},
		Metadata:       domain.Metadata{DocumentType: "invoice", EntityID: entity.ID},
	}}

	svc := &PublishService{
		Batches:   batches,
		Documents: docs,
		Entities:  entities,
		Assembler: &DocumentAssembler{Assets: assets, Pages: pages, PDF: &recordingPDF{}},
		Filing:    &FilingService{Assets: assets, Filer: &fakeFiler{}},
		Rule:      domain.RoutingRule{DestinationRoot: "/filed", PathTemplate: "{scope}/{entity}/{year}.pdf"},
	}

	result, err := svc.PublishBatch(context.Background(), batchID)
	if err != nil {
		t.Fatalf("PublishBatch: %v", err)
	}
	if result.Filed != 0 || result.Skipped != 1 {
		t.Fatalf("result = %+v, want filed=0 skipped=1", result)
	}
	if result.SkippedNoPages != 1 {
		t.Fatalf("SkippedNoPages = %d, want 1", result.SkippedNoPages)
	}
}
