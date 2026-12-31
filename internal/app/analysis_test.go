package app

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

type fakeDocRepo struct {
	docs      map[domain.ID]domain.Document
	revisions map[domain.ID][]domain.DocumentRevision
}

func newFakeDocRepo() *fakeDocRepo {
	return &fakeDocRepo{
		docs:      map[domain.ID]domain.Document{},
		revisions: map[domain.ID][]domain.DocumentRevision{},
	}
}

func (f *fakeDocRepo) Create(ctx context.Context, doc domain.Document) (domain.Document, error) {
	f.docs[doc.ID] = doc
	return doc, nil
}
func (f *fakeDocRepo) Get(ctx context.Context, id domain.ID) (domain.Document, error) {
	d, ok := f.docs[id]
	if !ok {
		return domain.Document{}, ports.ErrNotFound
	}
	return d, nil
}
func (f *fakeDocRepo) Update(ctx context.Context, doc domain.Document) error {
	f.docs[doc.ID] = doc
	return nil
}
func (f *fakeDocRepo) Delete(ctx context.Context, id domain.ID) error {
	if _, ok := f.docs[id]; !ok {
		return ports.ErrNotFound
	}
	delete(f.docs, id)
	delete(f.revisions, id)
	return nil
}
func (f *fakeDocRepo) ListByBatch(ctx context.Context, batchID domain.ID) ([]domain.Document, error) {
	var out []domain.Document
	for _, d := range f.docs {
		if d.BatchID == batchID {
			out = append(out, d)
		}
	}
	return out, nil
}
func (f *fakeDocRepo) ListFiled(ctx context.Context) ([]domain.Document, error) {
	var out []domain.Document
	for _, d := range f.docs {
		if d.Status == domain.DocumentFiled {
			out = append(out, d)
		}
	}
	return out, nil
}
func (f *fakeDocRepo) SaveRevision(ctx context.Context, rev domain.DocumentRevision) (domain.DocumentRevision, error) {
	f.revisions[rev.DocumentID] = append(f.revisions[rev.DocumentID], rev)
	return rev, nil
}
func (f *fakeDocRepo) LatestRevision(ctx context.Context, docID domain.ID) (domain.DocumentRevision, error) {
	rs := f.revisions[docID]
	if len(rs) == 0 {
		return domain.DocumentRevision{}, ports.ErrNotFound
	}
	return rs[len(rs)-1], nil
}
func (f *fakeDocRepo) GetRevision(ctx context.Context, id domain.ID) (domain.DocumentRevision, error) {
	for _, rs := range f.revisions {
		for _, rev := range rs {
			if rev.ID == id {
				return rev, nil
			}
		}
	}
	return domain.DocumentRevision{}, ports.ErrNotFound
}

type fakeEntityRepo struct {
	entities []domain.Entity
}

func (f *fakeEntityRepo) Save(ctx context.Context, e domain.Entity) (domain.Entity, error) {
	f.entities = append(f.entities, e)
	return e, nil
}
func (f *fakeEntityRepo) Get(ctx context.Context, id domain.ID) (domain.Entity, error) {
	for _, e := range f.entities {
		if e.ID == id {
			return e, nil
		}
	}
	return domain.Entity{}, ports.ErrNotFound
}
func (f *fakeEntityRepo) List(ctx context.Context) ([]domain.Entity, error) { return f.entities, nil }

type fakeClassificationRepo struct {
	classifications []domain.Classification
}

func (f *fakeClassificationRepo) Save(ctx context.Context, c domain.Classification) (domain.Classification, error) {
	f.classifications = append(f.classifications, c)
	return c, nil
}
func (f *fakeClassificationRepo) ListByDocument(ctx context.Context, docID domain.ID) ([]domain.Classification, error) {
	var out []domain.Classification
	for _, c := range f.classifications {
		if c.DocumentID == docID {
			out = append(out, c)
		}
	}
	return out, nil
}

type fakeReconstructor struct {
	result ports.ReconstructResult
}

func (f *fakeReconstructor) Reconstruct(ctx context.Context, req ports.ReconstructRequest) (ports.ReconstructResult, error) {
	return f.result, nil
}

func TestAnalysisAnalyzesBatch(t *testing.T) {
	assets := newFakeAssetStore()
	asset, err := assets.Put(context.Background(), io.NopCloser(strings.NewReader("pdf")))
	if err != nil {
		t.Fatal(err)
	}

	src := domain.NewID()
	batchID := domain.NewID()
	batches := newFakeBatchRepo()
	batches.batches[batchID] = domain.ScanBatch{ID: batchID, SourceID: src, Status: domain.BatchReadyForAnalysis, CreatedAt: time.Now()}
	batches.batchAssets[batchID] = []fakeBatchAsset{{assetID: asset.ID}}

	docDate := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	classifications := &fakeClassificationRepo{}
	documents := newFakeDocRepo()
	extra := map[string]any{"invoice_number": "INV-42", "vat_rate": 0.19}
	svc := &AnalysisService{
		Batches: batches,
		Extraction: &ExtractionService{
			Assets:    assets,
			PDF:       &fakePDF{count: 2},
			Renderer:  &fakeRenderer{images: map[int][]byte{1: []byte("img1"), 2: []byte("img2")}},
			OCR:       &fakeOCR{text: map[string]ports.OCRResult{"img1": {Text: "Invoice front", Confidence: 0.9}, "img2": {Text: "Invoice back", Confidence: 0.9}}},
			Pages:     &fakePageRepo{},
			Languages: []string{"eng"},
		},
		Reconstruct: &ReconstructionService{Reconstructor: &fakeReconstructor{result: ports.ReconstructResult{
			Sheets:    []ports.Sheet{{Front: 1, Back: 2}},
			Documents: [][]int{{0}},
		}}},
		Classification: &ClassificationService{
			Classifier: &fakeClassifier{result: ports.ClassifyResult{
				Metadata:   domain.Metadata{DocumentType: "invoice", Issuer: "Acme", EntityID: "acme", DocumentDate: &docDate},
				Extra:      extra,
				Confidence: 0.95,
			}},
			MinConfidence: 0.7,
		},
		Entities:        &fakeEntityRepo{},
		Documents:       documents,
		Classifications: classifications,
	}

	result, err := svc.AnalyzeBatch(context.Background(), batchID)
	if err != nil {
		t.Fatalf("AnalyzeBatch: %v", err)
	}
	if result.Documents != 1 {
		t.Fatalf("Documents = %d, want 1", result.Documents)
	}

	batch, err := batches.Get(context.Background(), batchID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Status != domain.BatchAwaitingReview {
		t.Fatalf("batch status = %q, want awaiting_review", batch.Status)
	}
	if len(classifications.classifications) != 1 {
		t.Fatalf("classifications = %d, want 1", len(classifications.classifications))
	}
	if !reflect.DeepEqual(classifications.classifications[0].Extra, extra) {
		t.Errorf("classification extra = %#v, want %#v", classifications.classifications[0].Extra, extra)
	}
	if len(documents.revisions) != 1 {
		t.Fatalf("revisions saved = %d, want 1", len(documents.revisions))
	}
	var rev domain.DocumentRevision
	for _, rs := range documents.revisions {
		if len(rs) == 1 {
			rev = rs[0]
		}
	}
	if !reflect.DeepEqual(rev.Extra, extra) {
		t.Errorf("revision extra = %#v, want %#v", rev.Extra, extra)
	}
}

func TestAnalysisRejectsNonReadyBatch(t *testing.T) {
	batchID := domain.NewID()
	batches := newFakeBatchRepo()
	batches.batches[batchID] = domain.ScanBatch{ID: batchID, SourceID: domain.NewID(), Status: domain.BatchCollecting}

	svc := &AnalysisService{Batches: batches}
	if _, err := svc.AnalyzeBatch(context.Background(), batchID); err == nil {
		t.Fatal("expected error analyzing a non-ready batch")
	}
}

func TestAnalysisMarksEmptyDocumentNeedsReview(t *testing.T) {
	assets := newFakeAssetStore()
	asset, err := assets.Put(context.Background(), io.NopCloser(strings.NewReader("pdf")))
	if err != nil {
		t.Fatal(err)
	}

	src := domain.NewID()
	batchID := domain.NewID()
	batches := newFakeBatchRepo()
	batches.batches[batchID] = domain.ScanBatch{ID: batchID, SourceID: src, Status: domain.BatchReadyForAnalysis, CreatedAt: time.Now()}
	batches.batchAssets[batchID] = []fakeBatchAsset{{assetID: asset.ID}}

	docDate := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	documents := newFakeDocRepo()
	svc := &AnalysisService{
		Batches: batches,
		Extraction: &ExtractionService{
			Assets:    assets,
			PDF:       &fakePDF{count: 1},
			Renderer:  &fakeRenderer{images: map[int][]byte{1: []byte("img1")}},
			OCR:       &fakeOCR{text: map[string]ports.OCRResult{"img1": {Text: "", Confidence: 0.9}}}, // blank page
			Pages:     &fakePageRepo{},
			Languages: []string{"eng"},
		},
		Reconstruct: &ReconstructionService{Reconstructor: &fakeReconstructor{result: ports.ReconstructResult{
			Sheets:    []ports.Sheet{{Front: 1}},
			Documents: [][]int{{0}},
		}}},
		Classification: &ClassificationService{
			Classifier: &fakeClassifier{result: ports.ClassifyResult{
				Metadata:   domain.Metadata{DocumentType: "invoice", Issuer: "Acme", EntityID: "acme", DocumentDate: &docDate},
				Confidence: 0.95,
			}},
			MinConfidence: 0.7,
		},
		Entities:        &fakeEntityRepo{},
		Documents:       documents,
		Classifications: &fakeClassificationRepo{},
	}

	if _, err := svc.AnalyzeBatch(context.Background(), batchID); err != nil {
		t.Fatalf("AnalyzeBatch: %v", err)
	}

	if len(documents.docs) != 1 {
		t.Fatalf("documents = %d, want 1", len(documents.docs))
	}
	for _, d := range documents.docs {
		if d.Status != domain.DocumentNeedsReview {
			t.Fatalf("document status = %q, want needs_review (empty revision)", d.Status)
		}
	}
}

// failingEmbedder simulates an unreachable embedding endpoint (e.g. a
// misconfigured Ollama URL).
type failingEmbedder struct{}

func (failingEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return nil, errors.New("embedding: connection refused")
}

// newAnalysisFixture builds an AnalysisService over a batch with one single-page
// document, returning the pieces the tests need to inspect.
func newAnalysisFixture(t *testing.T) (*AnalysisService, *fakeBatchRepo, *fakeDocRepo, domain.ID) {
	t.Helper()

	assets := newFakeAssetStore()
	asset, err := assets.Put(context.Background(), io.NopCloser(strings.NewReader("pdf")))
	if err != nil {
		t.Fatal(err)
	}

	src := domain.NewID()
	batchID := domain.NewID()
	batches := newFakeBatchRepo()
	batches.batches[batchID] = domain.ScanBatch{ID: batchID, SourceID: src, Status: domain.BatchReadyForAnalysis, CreatedAt: time.Now()}
	batches.batchAssets[batchID] = []fakeBatchAsset{{assetID: asset.ID}}

	docDate := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	documents := newFakeDocRepo()
	svc := &AnalysisService{
		Batches: batches,
		Extraction: &ExtractionService{
			Assets:    assets,
			PDF:       &fakePDF{count: 2},
			Renderer:  &fakeRenderer{images: map[int][]byte{1: []byte("img1"), 2: []byte("img2")}},
			OCR:       &fakeOCR{text: map[string]ports.OCRResult{"img1": {Text: "Invoice front", Confidence: 0.9}, "img2": {Text: "Invoice back", Confidence: 0.9}}},
			Pages:     &fakePageRepo{},
			Languages: []string{"eng"},
		},
		Reconstruct: &ReconstructionService{Reconstructor: &fakeReconstructor{result: ports.ReconstructResult{
			Sheets:    []ports.Sheet{{Front: 1, Back: 2}},
			Documents: [][]int{{0}},
		}}},
		Classification: &ClassificationService{
			Classifier: &fakeClassifier{result: ports.ClassifyResult{
				Metadata:   domain.Metadata{DocumentType: "invoice", Issuer: "Acme", EntityID: "acme", DocumentDate: &docDate},
				Confidence: 0.95,
			}},
			MinConfidence: 0.7,
		},
		Entities:        &fakeEntityRepo{},
		Documents:       documents,
		Classifications: &fakeClassificationRepo{},
	}
	return svc, batches, documents, batchID
}

func TestAnalysisRollsBackDocumentsOnIndexingFailure(t *testing.T) {
	svc, batches, documents, batchID := newAnalysisFixture(t)
	svc.Indexing = &IndexingService{Search: &fakeSearchRepo{}, Embedder: failingEmbedder{}, EmbedModel: "m"}

	if _, err := svc.AnalyzeBatch(context.Background(), batchID); err == nil {
		t.Fatal("expected error when embedding fails")
	}

	// The document created before the failure must be rolled back, so a retry
	// does not add a duplicate.
	if len(documents.docs) != 0 {
		t.Fatalf("documents = %d, want 0 (failed run rolled back)", len(documents.docs))
	}
	batch, err := batches.Get(context.Background(), batchID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Status != domain.BatchReadyForAnalysis {
		t.Fatalf("batch status = %q, want ready_for_analysis", batch.Status)
	}
}

func TestAnalysisRetryPurgesLeftoverDocuments(t *testing.T) {
	svc, batches, documents, batchID := newAnalysisFixture(t)

	// Simulate documents left over by failed runs before the rollback existed.
	for i := 0; i < 2; i++ {
		documents.Create(context.Background(), domain.Document{ID: domain.NewID(), BatchID: batchID, Status: domain.DocumentReady, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	}

	if _, err := svc.AnalyzeBatch(context.Background(), batchID); err != nil {
		t.Fatalf("AnalyzeBatch: %v", err)
	}

	docs, err := documents.ListByBatch(context.Background(), batchID)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 {
		t.Fatalf("documents = %d, want 1 (leftovers purged, no duplicates)", len(docs))
	}
	batch, err := batches.Get(context.Background(), batchID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Status != domain.BatchAwaitingReview {
		t.Fatalf("batch status = %q, want awaiting_review", batch.Status)
	}
}

func TestDocumentPagesOrder(t *testing.T) {
	pages := []domain.SourcePage{
		{ID: "f1", Number: 1, Text: "front1"},
		{ID: "b1", Number: 2, Text: "back1"},
		{ID: "f2", Number: 3, Text: "front2"},
		{ID: "b2", Number: 4, Text: "", Blank: true},
	}
	sheets := []ports.Sheet{{Front: 1, Back: 2}, {Front: 3, Back: 4}}
	docSheets := []int{0, 1}

	text, refs := documentPages(pages, sheets, docSheets)

	if !strings.Contains(text, "front1") || !strings.Contains(text, "back1") || !strings.Contains(text, "front2") {
		t.Fatalf("text missing content: %q", text)
	}
	// Blank back is skipped from page refs.
	if len(refs) != 3 {
		t.Fatalf("refs = %d, want 3 (blank back skipped)", len(refs))
	}
	// Reading order: front1, back1, front2.
	want := []domain.ID{"f1", "b1", "f2"}
	for i, ref := range refs {
		if ref.PageID != want[i] {
			t.Fatalf("refs[%d] = %s, want %s", i, ref.PageID, want[i])
		}
	}
}
