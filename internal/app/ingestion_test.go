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

// fakeConnector is an in-memory ports.Connector: fixed candidates, content
// keyed by candidate path, and optional acquisition keys and completion
// failures. It records what happened so tests can assert on it.
type fakeConnector struct {
	candidates []ports.Candidate
	content    map[string][]byte
	// keys maps candidate Path to an acquisition key; candidates without an
	// entry get no key.
	keys       map[string]string
	opens      []string
	completed  []string
	completeFn func(candidate ports.Candidate, attempt int) error
	attempts   map[string]int
}

func (f *fakeConnector) Scan(ctx context.Context, src domain.Source) ([]ports.Candidate, error) {
	return f.candidates, nil
}

func (f *fakeConnector) Open(ctx context.Context, src domain.Source, candidate ports.Candidate) (io.ReadCloser, error) {
	f.opens = append(f.opens, candidate.Path)
	b, ok := f.content[candidate.Path]
	if !ok {
		return nil, ports.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (f *fakeConnector) AcquisitionKey(src domain.Source, candidate ports.Candidate) string {
	return f.keys[candidate.Path]
}

func (f *fakeConnector) Complete(ctx context.Context, src domain.Source, candidate ports.Candidate, ing domain.Ingestion) (string, error) {
	if f.attempts == nil {
		f.attempts = map[string]int{}
	}
	f.attempts[candidate.Path]++
	if f.completeFn != nil {
		if err := f.completeFn(candidate, f.attempts[candidate.Path]); err != nil {
			return "", err
		}
	}
	f.completed = append(f.completed, candidate.Path)
	return "", nil
}

func (f *fakeConnector) PruneArchived(ctx context.Context, src domain.Source, olderThan time.Time) (int, error) {
	return 0, nil
}

// fakeRegistry is an in-memory ports.ConnectorRegistry with one connector.
type fakeRegistry struct {
	connector ports.Connector
}

func (f *fakeRegistry) For(ctx context.Context, src domain.Source) (ports.Connector, error) {
	return f.connector, nil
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

// fakeAssetRecords is an in-memory ports.AssetRepository.
type fakeAssetRecords struct {
	byID map[domain.ID]domain.Asset
}

func (f *fakeAssetRecords) Save(ctx context.Context, a domain.Asset) (domain.Asset, error) {
	if f.byID == nil {
		f.byID = map[domain.ID]domain.Asset{}
	}
	f.byID[a.ID] = a
	return a, nil
}
func (f *fakeAssetRecords) Get(ctx context.Context, id domain.ID) (domain.Asset, error) {
	a, ok := f.byID[id]
	if !ok {
		return domain.Asset{}, ports.ErrNotFound
	}
	return a, nil
}
func (f *fakeAssetRecords) GetBySHA256(ctx context.Context, sha string) (domain.Asset, error) {
	return domain.Asset{}, ports.ErrNotFound
}
func (f *fakeAssetRecords) DeletableOlderThan(ctx context.Context, before time.Time) ([]domain.Asset, error) {
	return nil, nil
}
func (f *fakeAssetRecords) Delete(ctx context.Context, id domain.ID) error {
	delete(f.byID, id)
	return nil
}

// fakeIngestionRepo records ingestions.
type fakeIngestionRepo struct {
	ingestions []domain.Ingestion
}

func (f *fakeIngestionRepo) Save(ctx context.Context, ing domain.Ingestion) (domain.Ingestion, error) {
	if ing.AcquisitionKey != "" {
		for _, existing := range f.ingestions {
			if existing.SourceID == ing.SourceID && existing.AcquisitionKey == ing.AcquisitionKey {
				return domain.Ingestion{}, ports.ErrConflict
			}
		}
	}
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
func (f *fakeIngestionRepo) FindByAcquisitionKey(ctx context.Context, sourceID domain.ID, key string) (domain.Ingestion, error) {
	if key == "" {
		return domain.Ingestion{}, ports.ErrNotFound
	}
	for _, i := range f.ingestions {
		if i.SourceID == sourceID && i.AcquisitionKey == key {
			return i, nil
		}
	}
	return domain.Ingestion{}, ports.ErrNotFound
}
func (f *fakeIngestionRepo) MarkCompletion(ctx context.Context, id domain.ID, done bool, archiveRef string) error {
	for i := range f.ingestions {
		if f.ingestions[i].ID == id {
			f.ingestions[i].CompletionDone = done
			f.ingestions[i].ArchiveRef = archiveRef
			return nil
		}
	}
	return ports.ErrNotFound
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
		Sources: newFakeSourceRepo(src),
		Connectors: &fakeRegistry{connector: &fakeConnector{
			candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}, {Path: "b.pdf", Size: 3}},
			content:    map[string][]byte{"a.pdf": []byte("aaa"), "b.pdf": []byte("bbb")},
		}},
		Assets:       newFakeAssetStore(),
		AssetRecords: &fakeAssetRecords{},
		Ingestions:   &fakeIngestionRepo{},
		Batches:      newFakeBatchRepo(),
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
		Sources: newFakeSourceRepo(src),
		Connectors: &fakeRegistry{connector: &fakeConnector{
			candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}, {Path: "b.pdf", Size: 3}},
			content:    map[string][]byte{"a.pdf": []byte("same"), "b.pdf": []byte("same")},
		}},
		Assets:       assets,
		AssetRecords: &fakeAssetRecords{},
		Ingestions:   &fakeIngestionRepo{},
		Batches:      newFakeBatchRepo(),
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
		Sources: newFakeSourceRepo(src),
		Connectors: &fakeRegistry{connector: &fakeConnector{
			candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}},
			content:    map[string][]byte{"a.pdf": []byte("x")},
		}},
		Assets:       newFakeAssetStore(),
		AssetRecords: &fakeAssetRecords{},
		Ingestions:   &fakeIngestionRepo{},
		Batches:      batches,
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
		Sources: newFakeSourceRepo(src),
		Connectors: &fakeRegistry{connector: &fakeConnector{
			candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}},
			content:    map[string][]byte{"a.pdf": []byte("x")},
		}},
		Assets:       newFakeAssetStore(),
		AssetRecords: &fakeAssetRecords{},
		Ingestions:   &fakeIngestionRepo{},
		Batches:      batches,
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
		Sources: newFakeSourceRepo(src),
		Connectors: &fakeRegistry{connector: &fakeConnector{
			candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}, {Path: "b.pdf", Size: 3}},
			content:    map[string][]byte{"a.pdf": []byte("aaa"), "b.pdf": []byte("bbb")},
		}},
		Assets:       newFakeAssetStore(),
		AssetRecords: &fakeAssetRecords{},
		Ingestions:   &fakeIngestionRepo{},
		Batches:      batches,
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

func TestIngestSourceSkipsAlreadyAcquired(t *testing.T) {
	src := domain.Source{ID: domain.NewID(), Name: "inbox", Path: "/tmp/inbox"}
	connector := &fakeConnector{
		candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}},
		content:    map[string][]byte{"a.pdf": []byte("x")},
		keys:       map[string]string{"a.pdf": "key-a"},
	}
	g := &Ingester{
		Sources:      newFakeSourceRepo(src),
		Connectors:   &fakeRegistry{connector: connector},
		Assets:       newFakeAssetStore(),
		AssetRecords: &fakeAssetRecords{},
		Ingestions:   &fakeIngestionRepo{},
		Batches:      newFakeBatchRepo(),
	}

	first, err := g.IngestSource(context.Background(), src.ID)
	if err != nil {
		t.Fatalf("IngestSource (first): %v", err)
	}
	if first.Ingested != 1 || first.Skipped != 0 {
		t.Fatalf("first = %+v, want ingested=1 skipped=0", first)
	}
	opensAfterFirst := len(connector.opens)

	second, err := g.IngestSource(context.Background(), src.ID)
	if err != nil {
		t.Fatalf("IngestSource (second): %v", err)
	}
	if second.Ingested != 0 || second.Skipped != 1 {
		t.Fatalf("second = %+v, want ingested=0 skipped=1", second)
	}

	// The retry never re-opened the file.
	if len(connector.opens) != opensAfterFirst {
		t.Fatalf("connector opens = %d after retry, want %d", len(connector.opens), opensAfterFirst)
	}

	ingestions, err := g.Ingestions.List(context.Background(), src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ingestions) != 1 {
		t.Fatalf("ingestions = %d, want 1 (no duplicate on retry)", len(ingestions))
	}
}

func TestIngestSourceRetriesPendingCompletion(t *testing.T) {
	src := domain.Source{ID: domain.NewID(), Name: "inbox", Path: "/tmp/inbox"}
	connector := &fakeConnector{
		candidates: []ports.Candidate{{Path: "a.pdf", Size: 3}},
		content:    map[string][]byte{"a.pdf": []byte("x")},
		keys:       map[string]string{"a.pdf": "key-a"},
		completeFn: func(candidate ports.Candidate, attempt int) error {
			if attempt == 1 {
				return errors.New("completion backend down")
			}
			return nil
		},
	}
	ings := &fakeIngestionRepo{}
	g := &Ingester{
		Sources:      newFakeSourceRepo(src),
		Connectors:   &fakeRegistry{connector: connector},
		Assets:       newFakeAssetStore(),
		AssetRecords: &fakeAssetRecords{},
		Ingestions:   ings,
		Batches:      newFakeBatchRepo(),
	}

	// First pass: the acquisition is recorded, but completion fails.
	if _, err := g.IngestSource(context.Background(), src.ID); err == nil {
		t.Fatal("expected completion failure to surface")
	}

	// Second pass: the acquisition is skipped, the completion is retried,
	// and no duplicate ingestion is recorded.
	second, err := g.IngestSource(context.Background(), src.ID)
	if err != nil {
		t.Fatalf("IngestSource (second): %v", err)
	}
	if second.Ingested != 0 || second.Skipped != 1 || second.Completed != 1 {
		t.Fatalf("second = %+v, want ingested=0 skipped=1 completed=1", second)
	}

	ingestions, err := ings.List(context.Background(), src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ingestions) != 1 {
		t.Fatalf("ingestions = %d, want 1", len(ingestions))
	}
	if !ingestions[0].CompletionDone {
		t.Fatal("completion not recorded on the ingestion")
	}
	if len(connector.completed) != 1 {
		t.Fatalf("completions = %d, want 1", len(connector.completed))
	}
}

func TestIngestSourceDistinctVersionsAcquireAnew(t *testing.T) {
	src := domain.Source{ID: domain.NewID(), Name: "inbox", Path: "/tmp/inbox"}
	connector := &fakeConnector{
		candidates: []ports.Candidate{{Path: "a.pdf", Size: 3, Version: "v1"}},
		content:    map[string][]byte{"a.pdf": []byte("x")},
		keys:       map[string]string{"a.pdf": "key-a:v1"},
	}
	g := &Ingester{
		Sources:      newFakeSourceRepo(src),
		Connectors:   &fakeRegistry{connector: connector},
		Assets:       newFakeAssetStore(),
		AssetRecords: &fakeAssetRecords{},
		Ingestions:   &fakeIngestionRepo{},
		Batches:      newFakeBatchRepo(),
	}

	if _, err := g.IngestSource(context.Background(), src.ID); err != nil {
		t.Fatalf("IngestSource (first): %v", err)
	}

	// The file changed: same path, new version, new key.
	connector.candidates = []ports.Candidate{{Path: "a.pdf", Size: 4, Version: "v2"}}
	connector.keys = map[string]string{"a.pdf": "key-a:v2"}
	connector.content = map[string][]byte{"a.pdf": []byte("xy")}

	second, err := g.IngestSource(context.Background(), src.ID)
	if err != nil {
		t.Fatalf("IngestSource (second): %v", err)
	}
	if second.Ingested != 1 || second.Skipped != 0 {
		t.Fatalf("second = %+v, want ingested=1 skipped=0 (new version acquires anew)", second)
	}

	ingestions, err := g.Ingestions.List(context.Background(), src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ingestions) != 2 {
		t.Fatalf("ingestions = %d, want 2", len(ingestions))
	}
}
