package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// fakeSourceRepo is an in-memory ports.SourceRepository.
type fakeSourceRepo struct {
	sources map[domain.ID]domain.Source
}

func newFakeSourceRepo(src domain.Source) *fakeSourceRepo {
	return &fakeSourceRepo{sources: map[domain.ID]domain.Source{src.ID: src}}
}

func (f *fakeSourceRepo) Save(ctx context.Context, src domain.Source) (domain.Source, error) {
	f.sources[src.ID] = src
	return src, nil
}
func (f *fakeSourceRepo) Get(ctx context.Context, id domain.ID) (domain.Source, error) {
	s, ok := f.sources[id]
	if !ok {
		return domain.Source{}, ports.ErrNotFound
	}
	return s, nil
}
func (f *fakeSourceRepo) List(ctx context.Context) ([]domain.Source, error) {
	var out []domain.Source
	for _, s := range f.sources {
		out = append(out, s)
	}
	return out, nil
}
func (f *fakeSourceRepo) Delete(ctx context.Context, id domain.ID) error {
	delete(f.sources, id)
	return nil
}

// fakeScanner returns fixed candidates.
type fakeScanner struct {
	candidates []ports.Candidate
}

func (f *fakeScanner) Scan(ctx context.Context, src domain.Source) ([]ports.Candidate, error) {
	return f.candidates, nil
}

// fakeOpener maps relative paths to byte content.
type fakeOpener struct {
	content map[string][]byte
}

func (f *fakeOpener) Open(ctx context.Context, src domain.Source, relPath string) (io.ReadCloser, error) {
	b, ok := f.content[relPath]
	if !ok {
		return nil, ports.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

// fakeAssetStore dedups by content hash in memory.
type fakeAssetStore struct {
	byID   map[domain.ID]domain.Asset
	byHash map[string]domain.ID
	blobs  map[domain.ID][]byte
}

func newFakeAssetStore() *fakeAssetStore {
	return &fakeAssetStore{
		byID:   map[domain.ID]domain.Asset{},
		byHash: map[string]domain.ID{},
		blobs:  map[domain.ID][]byte{},
	}
}

func (f *fakeAssetStore) Put(ctx context.Context, r io.Reader) (domain.Asset, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return domain.Asset{}, err
	}
	hash := string(b) // deterministic "hash" for tests
	if id, ok := f.byHash[hash]; ok {
		return f.byID[id], nil
	}
	id := domain.NewID()
	a := domain.Asset{ID: id, SHA256: hash, Size: int64(len(b)), CreatedAt: time.Now()}
	f.byID[id] = a
	f.byHash[hash] = id
	f.blobs[id] = b
	return a, nil
}
func (f *fakeAssetStore) Open(ctx context.Context, id domain.ID) (io.ReadCloser, error) {
	b, ok := f.blobs[id]
	if !ok {
		return nil, ports.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
func (f *fakeAssetStore) Delete(ctx context.Context, id domain.ID) error {
	delete(f.blobs, id)
	delete(f.byID, id)
	return nil
}

// fakeIngestionRepo records ingestions.
type fakeIngestionRepo struct {
	ingestions []domain.Ingestion
}

func (f *fakeIngestionRepo) Save(ctx context.Context, ing domain.Ingestion) (domain.Ingestion, error) {
	f.ingestions = append(f.ingestions, ing)
	return ing, nil
}
func (f *fakeIngestionRepo) List(ctx context.Context, sourceID domain.ID) ([]domain.Ingestion, error) {
	var out []domain.Ingestion
	for _, i := range f.ingestions {
		if i.SourceID == sourceID {
			out = append(out, i)
		}
	}
	return out, nil
}

// fakeBatchAsset is one asset linked to a batch by the test fake, with the
// source path recorded alongside it like the real repository does.
type fakeBatchAsset struct {
	assetID domain.ID
	name    string
}

// fakeBatchRepo tracks batches per source.
type fakeBatchRepo struct {
	batches     map[domain.ID]domain.ScanBatch
	batchAssets map[domain.ID][]fakeBatchAsset
}

func newFakeBatchRepo() *fakeBatchRepo {
	return &fakeBatchRepo{
		batches:     map[domain.ID]domain.ScanBatch{},
		batchAssets: map[domain.ID][]fakeBatchAsset{},
	}
}

func (f *fakeBatchRepo) Create(ctx context.Context, batch domain.ScanBatch) (domain.ScanBatch, error) {
	f.batches[batch.ID] = batch
	return batch, nil
}
func (f *fakeBatchRepo) Get(ctx context.Context, id domain.ID) (domain.ScanBatch, error) {
	b, ok := f.batches[id]
	if !ok {
		return domain.ScanBatch{}, ports.ErrNotFound
	}
	return b, nil
}
func (f *fakeBatchRepo) Update(ctx context.Context, batch domain.ScanBatch) error {
	f.batches[batch.ID] = batch
	return nil
}
func (f *fakeBatchRepo) List(ctx context.Context) ([]domain.ScanBatch, error) {
	var out []domain.ScanBatch
	for _, b := range f.batches {
		out = append(out, b)
	}
	return out, nil
}
func (f *fakeBatchRepo) OpenForSource(ctx context.Context, sourceID domain.ID) (domain.ScanBatch, error) {
	for _, b := range f.batches {
		if b.SourceID == sourceID && b.Status == domain.BatchCollecting {
			return b, nil
		}
	}
	return domain.ScanBatch{}, ports.ErrNotFound
}
func (f *fakeBatchRepo) AddAsset(ctx context.Context, batchID, assetID domain.ID, sourcePath string) error {
	f.batchAssets[batchID] = append(f.batchAssets[batchID], fakeBatchAsset{assetID: assetID, name: sourcePath})
	return nil
}
func (f *fakeBatchRepo) Assets(ctx context.Context, batchID domain.ID) ([]domain.Asset, error) {
	var out []domain.Asset
	for _, fa := range f.batchAssets[batchID] {
		out = append(out, domain.Asset{ID: fa.assetID})
	}
	return out, nil
}
func (f *fakeBatchRepo) FileNames(ctx context.Context, batchID domain.ID) ([]string, error) {
	var out []string
	for _, fa := range f.batchAssets[batchID] {
		out = append(out, fa.name)
	}
	return out, nil
}

func TestIngestSourceStoresAndRecords(t *testing.T) {
	src := domain.Source{ID: domain.NewID(), Name: "inbox", Path: "/tmp/inbox"}
	g := &Ingester{
		Sources:    newFakeSourceRepo(src),
		Scanner:    &fakeScanner{candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}, {Path: "b.pdf", Size: 3}}},
		Opener:     &fakeOpener{content: map[string][]byte{"a.pdf": []byte("aaa"), "b.pdf": []byte("bbb")}},
		Assets:     newFakeAssetStore(),
		Ingestions: &fakeIngestionRepo{},
		Batches:    newFakeBatchRepo(),
	}

	result, err := g.IngestSource(context.Background(), src.ID)
	if err != nil {
		t.Fatalf("IngestSource: %v", err)
	}
	if result.Scanned != 2 || result.Ingested != 2 {
		t.Fatalf("result = %+v, want scanned=2 ingested=2", result)
	}

	ingestions, err := g.Ingestions.List(context.Background(), src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ingestions) != 2 {
		t.Fatalf("ingestions = %d, want 2", len(ingestions))
	}
}

func TestIngestSourceDeduplicatesAssets(t *testing.T) {
	src := domain.Source{ID: domain.NewID(), Name: "inbox", Path: "/tmp/inbox"}
	assets := newFakeAssetStore()
	g := &Ingester{
		Sources:    newFakeSourceRepo(src),
		Scanner:    &fakeScanner{candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}, {Path: "b.pdf", Size: 3}}},
		Opener:     &fakeOpener{content: map[string][]byte{"a.pdf": []byte("same"), "b.pdf": []byte("same")}},
		Assets:     assets,
		Ingestions: &fakeIngestionRepo{},
		Batches:    newFakeBatchRepo(),
	}

	if _, err := g.IngestSource(context.Background(), src.ID); err != nil {
		t.Fatalf("IngestSource: %v", err)
	}
	// Two occurrences recorded, but a single underlying asset.
	if len(assets.byID) != 1 {
		t.Fatalf("assets = %d, want 1 (deduplicated)", len(assets.byID))
	}
}

func TestIngestSourceCreatesCollectingBatch(t *testing.T) {
	src := domain.Source{ID: domain.NewID(), Name: "inbox", Path: "/tmp/inbox", ScanBatchMode: true}
	batches := newFakeBatchRepo()
	g := &Ingester{
		Sources:    newFakeSourceRepo(src),
		Scanner:    &fakeScanner{candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}}},
		Opener:     &fakeOpener{content: map[string][]byte{"a.pdf": []byte("x")}},
		Assets:     newFakeAssetStore(),
		Ingestions: &fakeIngestionRepo{},
		Batches:    batches,
	}

	if _, err := g.IngestSource(context.Background(), src.ID); err != nil {
		t.Fatalf("IngestSource: %v", err)
	}
	if _, err := batches.OpenForSource(context.Background(), src.ID); err != nil {
		t.Fatalf("expected open collecting batch, got %v", err)
	}
}

func TestIngestSourceNoBatchWhenNotBatchMode(t *testing.T) {
	src := domain.Source{ID: domain.NewID(), Name: "inbox", Path: "/tmp/inbox"}
	batches := newFakeBatchRepo()
	g := &Ingester{
		Sources:    newFakeSourceRepo(src),
		Scanner:    &fakeScanner{candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}}},
		Opener:     &fakeOpener{content: map[string][]byte{"a.pdf": []byte("x")}},
		Assets:     newFakeAssetStore(),
		Ingestions: &fakeIngestionRepo{},
		Batches:    batches,
	}

	if _, err := g.IngestSource(context.Background(), src.ID); err != nil {
		t.Fatalf("IngestSource: %v", err)
	}
	if _, err := batches.OpenForSource(context.Background(), src.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("expected no batch, got %v", err)
	}
}

func TestIngestSourceAssociatesAssetsWithBatch(t *testing.T) {
	src := domain.Source{ID: domain.NewID(), Name: "inbox", Path: "/tmp/inbox", ScanBatchMode: true}
	batches := newFakeBatchRepo()
	g := &Ingester{
		Sources:    newFakeSourceRepo(src),
		Scanner:    &fakeScanner{candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}, {Path: "b.pdf", Size: 3}}},
		Opener:     &fakeOpener{content: map[string][]byte{"a.pdf": []byte("aaa"), "b.pdf": []byte("bbb")}},
		Assets:     newFakeAssetStore(),
		Ingestions: &fakeIngestionRepo{},
		Batches:    batches,
	}

	if _, err := g.IngestSource(context.Background(), src.ID); err != nil {
		t.Fatalf("IngestSource: %v", err)
	}

	batch, err := batches.OpenForSource(context.Background(), src.ID)
	if err != nil {
		t.Fatalf("expected open batch: %v", err)
	}
	assets, err := batches.Assets(context.Background(), batch.ID)
	if err != nil {
		t.Fatalf("Assets: %v", err)
	}
	if len(assets) != 2 {
		t.Fatalf("batch assets = %d, want 2", len(assets))
	}

	// The batch records the source path of each scan, so the file names are
	// visible before analysis.
	names, err := batches.FileNames(context.Background(), batch.ID)
	if err != nil {
		t.Fatalf("FileNames: %v", err)
	}
	if len(names) != 2 || names[0] != "a.pdf" || names[1] != "b.pdf" {
		t.Fatalf("file names = %v, want [a.pdf b.pdf]", names)
	}
}
