package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// fakeFileDestination is an in-memory ports.FileDestination with the real
// journal semantics: staging is per-operation and idempotent, finalization
// never overwrites, and a destination already holding this operation's own
// bytes completes idempotently. Checksums are the content itself, matching
// the fake asset store's "hash".
type fakeFileDestination struct {
	// staged maps op id -> staged bytes.
	staged map[domain.ID][]byte
	// files maps dest id -> (ref -> bytes), the published destination state.
	files map[string]map[string][]byte
	// stageCalls and finalizeCalls count invocations for assertions.
	stageCalls    int
	finalizeCalls int
	// failStage, when true, makes Stage error without storing anything.
	failStage bool
}

func newFakeFileDestination() *fakeFileDestination {
	return &fakeFileDestination{
		staged: map[domain.ID][]byte{},
		files:  map[string]map[string][]byte{},
	}
}

func (d *fakeFileDestination) Kind() domain.DestinationKind { return domain.DestinationLocalFS }

func (d *fakeFileDestination) Stage(ctx context.Context, dest domain.Destination, op domain.FilingOperation, r io.Reader) (string, error) {
	d.stageCalls++
	if d.failStage {
		return "", fmt.Errorf("destination: stage failed")
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	d.staged[op.ID] = b
	return "stage:" + string(op.ID), nil
}

func (d *fakeFileDestination) Finalize(ctx context.Context, dest domain.Destination, op domain.FilingOperation) (string, error) {
	d.finalizeCalls++
	staged, ok := d.staged[op.ID]
	if !ok {
		return "", fmt.Errorf("destination: staged bytes missing")
	}
	if d.files[dest.ID] == nil {
		d.files[dest.ID] = map[string][]byte{}
	}
	ref := op.RelPath
	if existing, exists := d.files[dest.ID][ref]; exists {
		// A destination already holding this operation's own bytes (a lost
		// response from a previous finalize) completes idempotently; a
		// foreign file is a conflict.
		if op.SHA256 != "" && string(existing) == op.SHA256 {
			delete(d.staged, op.ID)
			return ref, nil
		}
		return "", fmt.Errorf("destination: %w: %s", ports.ErrAlreadyExists, ref)
	}
	d.files[dest.ID][ref] = staged
	delete(d.staged, op.ID)
	return ref, nil
}

func (d *fakeFileDestination) Open(ctx context.Context, dest domain.Destination, ref string) (io.ReadCloser, error) {
	b, ok := d.files[dest.ID][ref]
	if !ok {
		return nil, ports.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (d *fakeFileDestination) Stat(ctx context.Context, dest domain.Destination, ref string) (ports.FileStat, error) {
	b, ok := d.files[dest.ID][ref]
	if !ok {
		return ports.FileStat{}, ports.ErrNotFound
	}
	return ports.FileStat{Size: int64(len(b)), Path: ref}, nil
}

// fakeFilingRepo is an in-memory ports.FilingRepository. Its CommitFiled
// mirrors the real transaction: when documents/locations are wired, the
// document is marked filed and the storage reference saved alongside the
// operation's completion.
type fakeFilingRepo struct {
	ops        map[domain.ID]*domain.FilingOperation
	committed  []domain.FilingOperation
	failCommit bool
	// documents and locations are updated by CommitFiled when wired,
	// mirroring the real one-transaction commit.
	documents *fakeDocRepo
	locations *fakeLocationRepo
}

func newFakeFilingRepo() *fakeFilingRepo {
	return &fakeFilingRepo{ops: map[domain.ID]*domain.FilingOperation{}}
}

func (f *fakeFilingRepo) Create(ctx context.Context, op domain.FilingOperation) (domain.FilingOperation, error) {
	for _, existing := range f.ops {
		if existing.DocumentID == op.DocumentID && !existing.State.Terminal() {
			return domain.FilingOperation{}, fmt.Errorf("fake: active operation exists: %w", ports.ErrConflict)
		}
	}
	f.ops[op.ID] = &op
	return op, nil
}

func (f *fakeFilingRepo) Active(ctx context.Context, documentID domain.ID) (domain.FilingOperation, error) {
	for _, op := range f.ops {
		if op.DocumentID == documentID && !op.State.Terminal() {
			return *op, nil
		}
	}
	return domain.FilingOperation{}, ports.ErrNotFound
}

func (f *fakeFilingRepo) Get(ctx context.Context, id domain.ID) (domain.FilingOperation, error) {
	op, ok := f.ops[id]
	if !ok {
		return domain.FilingOperation{}, ports.ErrNotFound
	}
	return *op, nil
}

func (f *fakeFilingRepo) Update(ctx context.Context, op domain.FilingOperation) error {
	stored, ok := f.ops[op.ID]
	if !ok {
		return ports.ErrNotFound
	}
	*stored = op
	return nil
}

func (f *fakeFilingRepo) CommitFiled(ctx context.Context, op domain.FilingOperation, doc domain.Document, loc domain.DocumentLocation) error {
	if f.failCommit {
		return errors.New("fake: commit failed")
	}
	stored, ok := f.ops[op.ID]
	if !ok {
		return ports.ErrNotFound
	}
	stored.State = domain.FilingFiled
	stored.RemoteRef = op.RemoteRef
	f.committed = append(f.committed, *stored)

	if f.documents != nil {
		d, err := f.documents.Get(ctx, doc.ID)
		if err != nil {
			return err
		}
		d.Status = domain.DocumentFiled
		d.FiledPath = op.RelPath
		d.FiledRevisionID = doc.FiledRevisionID
		if err := f.documents.Update(ctx, d); err != nil {
			return err
		}
	}
	if f.locations != nil {
		if err := f.locations.Save(ctx, doc.ID, loc); err != nil {
			return err
		}
	}
	return nil
}

// fakeLocationRepo is an in-memory ports.LocationRepository.
type fakeLocationRepo struct {
	locations map[domain.ID]domain.DocumentLocation
}

func newFakeLocationRepo() *fakeLocationRepo {
	return &fakeLocationRepo{locations: map[domain.ID]domain.DocumentLocation{}}
}

func (f *fakeLocationRepo) Save(ctx context.Context, documentID domain.ID, loc domain.DocumentLocation) error {
	f.locations[documentID] = loc
	return nil
}

func (f *fakeLocationRepo) Get(ctx context.Context, documentID domain.ID) (domain.DocumentLocation, error) {
	loc, ok := f.locations[documentID]
	if !ok {
		return domain.DocumentLocation{}, ports.ErrNotFound
	}
	return loc, nil
}

func (f *fakeLocationRepo) Observe(ctx context.Context, documentID domain.ID, state domain.LocationState, observedAt time.Time) error {
	loc, ok := f.locations[documentID]
	if !ok {
		return ports.ErrNotFound
	}
	loc.State = state
	loc.ObservedAt = &observedAt
	f.locations[documentID] = loc
	return nil
}

// fakeDestinations is an in-memory ports.DestinationService with one
// destination.
type fakeDestinations struct {
	active domain.Destination
	byID   map[string]domain.Destination
}

func newFakeDestinations(dest domain.Destination) *fakeDestinations {
	return &fakeDestinations{active: dest, byID: map[string]domain.Destination{dest.ID: dest}}
}

func (f *fakeDestinations) Active(ctx context.Context) (domain.Destination, error) {
	return f.active, nil
}

func (f *fakeDestinations) ByID(ctx context.Context, id string) (domain.Destination, error) {
	dest, ok := f.byID[id]
	if !ok {
		return domain.Destination{}, ports.ErrNotFound
	}
	return dest, nil
}

// fakeDestinationAdapters serves one adapter for one kind.
type fakeDestinationAdapters struct {
	adapter ports.FileDestination
}

func (f *fakeDestinationAdapters) For(ctx context.Context, dest domain.Destination) (ports.FileDestination, error) {
	if dest.Kind != f.adapter.Kind() {
		return nil, fmt.Errorf("fake: no adapter for kind %q", dest.Kind)
	}
	return f.adapter, nil
}

// testFiling wires a FilingService over the fakes, with the given rule.
func testFiling(rule domain.RoutingRule) (*FilingService, *fakeFileDestination, *fakeFilingRepo, *fakeLocationRepo) {
	svc, dest, ops, locs := testFilingWith(rule, newFakeAssetStore(), nil)
	return svc, dest, ops, locs
}

// testFilingWith wires a FilingService over an existing asset store, with the
// given rule and optional document repo (wired into CommitFiled). It returns
// the service, its destination and operation fakes, and the location repo.
func testFilingWith(rule domain.RoutingRule, assets *fakeAssetStore, docs *fakeDocRepo) (*FilingService, *fakeFileDestination, *fakeFilingRepo, *fakeLocationRepo) {
	dest := domain.Destination{
		ID:      "test-dest",
		Kind:    domain.DestinationLocalFS,
		Locator: map[string]string{"root": "/filed"},
	}
	adapter := newFakeFileDestination()
	ops := newFakeFilingRepo()
	locs := newFakeLocationRepo()
	ops.documents = docs
	ops.locations = locs
	svc := &FilingService{
		Assets:     assets,
		Rule:       rule,
		Dests:      newFakeDestinations(dest),
		Adapters:   &fakeDestinationAdapters{adapter: adapter},
		Operations: ops,
	}
	return svc, adapter, ops, locs
}

func TestFilingServiceRendersAndPublishes(t *testing.T) {
	svc, dest, ops, locs := testFiling(domain.RoutingRule{
		DestinationRoot: "/filed",
		PathTemplate:    "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}_{short_id}.pdf",
	})
	asset, err := svc.Assets.Put(context.Background(), io.NopCloser(&byteReader{data: "pdf-bytes"}))
	if err != nil {
		t.Fatal(err)
	}

	d := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	req := FileRequest{
		AssetID:      asset.ID,
		AssetSHA256:  "pdf-bytes",
		AssetSize:    int64(len("pdf-bytes")),
		DocumentID:   domain.ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"),
		RevisionID:   domain.NewID(),
		CategoryPath: "statements",
		Metadata: domain.Metadata{
			DocumentType: "CCSS",
			Issuer:       "CSSF",
			DocumentDate: &d,
			TaxYear:      2026,
		},
		Entity: domain.Entity{Name: "Acme S.A.", Kind: domain.EntityPerson},
	}

	result, err := svc.File(context.Background(), req)
	if err != nil {
		t.Fatalf("File: %v", err)
	}
	if result.Relative != "person/acme_s.a/statements/2026/2026-11-03_cssf_ccss_fbd33bdb.pdf" {
		t.Fatalf("Relative = %q", result.Relative)
	}

	// The destination holds the bytes.
	if _, err := dest.Stat(context.Background(), domain.Destination{ID: "test-dest"}, result.Relative); err != nil {
		t.Fatalf("published file missing: %v", err)
	}

	// The operation completed terminally.
	if len(ops.committed) != 1 {
		t.Fatalf("committed = %d, want 1", len(ops.committed))
	}
	if _, err := ops.Active(context.Background(), req.DocumentID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatal("operation still active after a successful commit")
	}

	// The storage reference was recorded.
	loc, err := locs.Get(context.Background(), req.DocumentID)
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	if loc.Ref != result.Relative || loc.DestinationID != "test-dest" || loc.SHA256 != "pdf-bytes" {
		t.Fatalf("location = %+v", loc)
	}
}

func TestFilingServiceMissingFieldFails(t *testing.T) {
	svc, _, ops, _ := testFiling(domain.RoutingRule{PathTemplate: "{entity}/{year}.pdf"})
	asset, _ := svc.Assets.Put(context.Background(), io.NopCloser(&byteReader{data: "x"}))

	req := FileRequest{
		AssetID:  asset.ID,
		Metadata: domain.Metadata{}, // no date, no tax year
		Entity:   domain.Entity{Name: "Acme", Kind: domain.EntityPerson},
	}
	if _, err := svc.File(context.Background(), req); err == nil {
		t.Fatal("expected error for missing field")
	}
	if len(ops.ops) != 0 {
		t.Fatalf("operations = %d, want 0 (render fails before the journal)", len(ops.ops))
	}
}

// TestFilingServiceRetryIsIdempotent simulates a crash after a successful
// finalize but before the commit: the operation stays active, the retry
// re-stages and completes idempotently, and no second file appears.
func TestFilingServiceRetryIsIdempotent(t *testing.T) {
	svc, dest, ops, locs := testFiling(domain.RoutingRule{
		PathTemplate: "{scope}/{entity}.pdf",
	})
	asset, err := svc.Assets.Put(context.Background(), io.NopCloser(&byteReader{data: "stable-bytes"}))
	if err != nil {
		t.Fatal(err)
	}
	req := FileRequest{
		AssetID:     asset.ID,
		AssetSHA256: "stable-bytes",
		AssetSize:   int64(len("stable-bytes")),
		DocumentID:  domain.ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"),
		RevisionID:  domain.ID("11111111-2222-3333-4444-555555555555"),
		Metadata:    domain.Metadata{DocumentType: "invoice"},
		Entity:      domain.Entity{Name: "Acme", Kind: domain.EntityPerson},
	}

	// First attempt: the destination succeeds, the commit fails.
	ops.failCommit = true
	if _, err := svc.File(context.Background(), req); err == nil {
		t.Fatal("expected commit failure")
	}
	ops.failCommit = false

	// The operation is still active and recoverable.
	active, err := ops.Active(context.Background(), req.DocumentID)
	if err != nil {
		t.Fatalf("active after commit failure: %v", err)
	}
	if active.State != domain.FilingFailed {
		t.Fatalf("state = %q, want failed (recoverable)", active.State)
	}

	// Retry: completes idempotently.
	if _, err := svc.File(context.Background(), req); err != nil {
		t.Fatalf("retry: %v", err)
	}

	// Exactly one file in the destination, staged twice, finalized twice.
	if got := len(dest.files["test-dest"]); got != 1 {
		t.Fatalf("destination files = %d, want 1", got)
	}
	if dest.stageCalls != 2 || dest.finalizeCalls != 2 {
		t.Fatalf("stage=%d finalize=%d, want 2/2", dest.stageCalls, dest.finalizeCalls)
	}
	if len(ops.committed) != 1 {
		t.Fatalf("committed = %d, want 1", len(ops.committed))
	}
	loc, err := locs.Get(context.Background(), req.DocumentID)
	if err != nil || loc.Ref != "person/acme.pdf" {
		t.Fatalf("location = %+v, %v", loc, err)
	}
}

// TestFilingServiceRetryUsesFrozenAsset verifies that a retry publishes the
// operation's frozen asset, not whatever asset the caller re-assembled for the
// same revision. A non-deterministic assembly (e.g. differing PDF metadata)
// can yield a different-sized asset; opening the request's asset while using
// the frozen operation's Size would stage bytes whose length disagrees with
// ContentLength, which the opencloud adapter rejects.
func TestFilingServiceRetryUsesFrozenAsset(t *testing.T) {
	svc, dest, _, _ := testFiling(domain.RoutingRule{
		PathTemplate: "{scope}/{entity}.pdf",
	})
	oldAsset, err := svc.Assets.Put(context.Background(), io.NopCloser(&byteReader{data: "original-bytes"}))
	if err != nil {
		t.Fatal(err)
	}
	docID := domain.ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9")
	revID := domain.ID("11111111-2222-3333-4444-555555555555")

	req := FileRequest{
		AssetID:     oldAsset.ID,
		AssetSHA256: "original-bytes",
		AssetSize:   int64(len("original-bytes")),
		DocumentID:  docID,
		RevisionID:  revID,
		Metadata:    domain.Metadata{DocumentType: "invoice"},
		Entity:      domain.Entity{Name: "Acme", Kind: domain.EntityPerson},
	}

	// First attempt fails at the stage (no bytes published, no final file),
	// leaving the operation active and recoverable.
	dest.failStage = true
	if _, err := svc.File(context.Background(), req); err == nil {
		t.Fatal("expected stage failure")
	}
	dest.failStage = false

	// The caller re-assembles the same revision and gets a different (larger)
	// asset, then retries. The frozen operation must still publish the
	// original bytes.
	newAsset, err := svc.Assets.Put(context.Background(), io.NopCloser(&byteReader{data: "different-and-larger-bytes"}))
	if err != nil {
		t.Fatal(err)
	}
	req.AssetID = newAsset.ID
	req.AssetSHA256 = "different-and-larger-bytes"
	req.AssetSize = int64(len("different-and-larger-bytes"))

	if _, err := svc.File(context.Background(), req); err != nil {
		t.Fatalf("retry: %v", err)
	}

	rc, err := dest.Open(context.Background(), domain.Destination{ID: "test-dest"}, "person/acme.pdf")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	if string(got) != "original-bytes" {
		t.Fatalf("published bytes = %q, want the frozen original asset", string(got))
	}
}

// TestFilingServiceFrozenPathSurvivesConfigChange verifies the retry reuses
// the frozen rendered path even if the rule changes between attempts.
func TestFilingServiceFrozenPathSurvivesConfigChange(t *testing.T) {
	svc, dest, ops, _ := testFiling(domain.RoutingRule{
		PathTemplate: "{scope}/{entity}.pdf",
	})
	asset, _ := svc.Assets.Put(context.Background(), io.NopCloser(&byteReader{data: "bytes"}))
	req := FileRequest{
		AssetID:     asset.ID,
		AssetSHA256: "bytes",
		DocumentID:  domain.ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"),
		RevisionID:  domain.ID("11111111-2222-3333-4444-555555555555"),
		Metadata:    domain.Metadata{DocumentType: "invoice"},
		Entity:      domain.Entity{Name: "Acme", Kind: domain.EntityPerson},
	}

	// First attempt fails at the commit.
	ops.failCommit = true
	if _, err := svc.File(context.Background(), req); err == nil {
		t.Fatal("expected commit failure")
	}
	ops.failCommit = false

	// The rule changes between attempts; the frozen path wins.
	svc.Rule = domain.RoutingRule{PathTemplate: "{scope}/{entity}/{year}.pdf"}
	if _, err := svc.File(context.Background(), req); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got := len(dest.files["test-dest"]); got != 1 {
		t.Fatalf("destination files = %d, want 1", got)
	}
	if _, ok := dest.files["test-dest"]["person/acme.pdf"]; !ok {
		t.Fatalf("frozen path missing: %v", dest.files["test-dest"])
	}
}

// TestFilingServiceConflictDoesNotOverwrite verifies a foreign file at the
// destination is never overwritten, and that the conflict is terminal and
// surfaced.
func TestFilingServiceConflictDoesNotOverwrite(t *testing.T) {
	svc, dest, ops, _ := testFiling(domain.RoutingRule{
		PathTemplate: "{scope}/{entity}.pdf",
	})
	asset, _ := svc.Assets.Put(context.Background(), io.NopCloser(&byteReader{data: "mine"}))

	// A foreign file already occupies the destination path.
	if dest.files["test-dest"] == nil {
		dest.files["test-dest"] = map[string][]byte{}
	}
	dest.files["test-dest"]["person/acme.pdf"] = []byte("foreign")

	req := FileRequest{
		AssetID:     asset.ID,
		AssetSHA256: "mine",
		DocumentID:  domain.ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"),
		RevisionID:  domain.NewID(),
		Metadata:    domain.Metadata{DocumentType: "invoice"},
		Entity:      domain.Entity{Name: "Acme", Kind: domain.EntityPerson},
	}
	_, err := svc.File(context.Background(), req)
	if !errors.Is(err, ports.ErrAlreadyExists) {
		t.Fatalf("File error = %v, want ErrAlreadyExists", err)
	}

	// The foreign file is untouched.
	if string(dest.files["test-dest"]["person/acme.pdf"]) != "foreign" {
		t.Fatal("foreign file was overwritten")
	}
	// The operation is terminally conflicted.
	if _, err := ops.Active(context.Background(), req.DocumentID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatal("operation still active after a conflict")
	}
	var stored *domain.FilingOperation
	for _, op := range ops.ops {
		if op.DocumentID == req.DocumentID {
			stored = op
		}
	}
	if stored == nil || stored.State != domain.FilingConflict {
		t.Fatalf("operation state = %+v, want conflict", stored)
	}
}

func TestFilingServiceCreatesCategoryLink(t *testing.T) {
	svc, _, _, _ := testFiling(domain.RoutingRule{
		DestinationRoot:         "/filed",
		PathTemplate:            "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}_{short_id}.pdf",
		CategoryDestinationRoot: "/filed-by-category",
		CategoryPathTemplate:    "{category}/{document_year}/document_{issuer}_{document_type}_{short_id}.pdf",
	})
	asset, err := svc.Assets.Put(context.Background(), io.NopCloser(&byteReader{data: "pdf-bytes"}))
	if err != nil {
		t.Fatal(err)
	}

	filer := newFakeFiler()
	entries := newFakeViewEntries()
	svc.Views = &ViewService{Filer: filer, Entries: entries}

	// The view service shares the destination's filesystem in production;
	// model that by pre-registering the canonical file the destination is
	// about to publish, at the path the rule deterministically renders.
	rule := domain.RoutingRule{
		DestinationRoot:         "/filed",
		PathTemplate:            "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}_{short_id}.pdf",
		CategoryDestinationRoot: "/filed-by-category",
		CategoryPathTemplate:    "{category}/{document_year}/document_{issuer}_{document_type}_{short_id}.pdf",
	}
	svc.Rule = rule
	d := time.Date(2025, 6, 15, 0, 0, 0, 0, time.UTC)
	req := FileRequest{
		AssetID:      asset.ID,
		AssetSHA256:  "pdf-bytes",
		DocumentID:   domain.ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"),
		RevisionID:   domain.ID("11111111-2222-3333-4444-555555555555"),
		CategoryPath: "cars/c200d/insurances",
		Metadata: domain.Metadata{
			DocumentType: "insurance",
			Issuer:       "CSSF",
			DocumentDate: &d,
		},
		Entity: domain.Entity{Name: "Acme S.A.", Kind: domain.EntityPerson},
	}
	rendered, err := rule.Render(req.Metadata, req.Entity, req.DocumentID, req.CategoryPath)
	if err != nil {
		t.Fatal(err)
	}
	filer.tree[nodeKey("/filed", rendered.Relative)] = &fakeNode{kind: ports.EntryFile, content: []byte("pdf-bytes")}

	result, err := svc.File(context.Background(), req)
	if err != nil {
		t.Fatalf("File: %v", err)
	}

	if result.CategoryRelative != "cars/c200d/insurances/2025/document_cssf_insurance_fbd33bdb.pdf" {
		t.Fatalf("CategoryRelative = %q", result.CategoryRelative)
	}
	if result.CategoryOutcome != ViewOutcomeCreated {
		t.Fatalf("CategoryOutcome = %q, want created", result.CategoryOutcome)
	}
	if result.CategoryError != "" {
		t.Fatalf("CategoryError = %q, want empty", result.CategoryError)
	}
	node, ok := filer.tree[nodeKey("/filed-by-category", result.CategoryRelative)]
	if !ok {
		t.Fatal("category view entry was not created")
	}
	if node.kind != ports.EntrySymlink {
		t.Fatalf("view entry = %+v, want a symlink", node)
	}
	if want := "/filed/" + result.Relative; node.target != want {
		t.Fatalf("view target = %q, want %q", node.target, want)
	}
	saved, err := entries.GetByPath(context.Background(), domain.CategoryView, "/filed-by-category", result.CategoryRelative)
	if err != nil {
		t.Fatalf("saved entry: %v", err)
	}
	if saved.DocumentID != req.DocumentID || saved.Mode != domain.ViewModeSymlink {
		t.Fatalf("saved entry = %+v", saved)
	}
}

func TestFilingServiceSkipsCategoryLinkWhenUnconfigured(t *testing.T) {
	svc, _, _, _ := testFiling(domain.RoutingRule{
		DestinationRoot: "/filed",
		PathTemplate:    "{scope}/{entity}/{year}.pdf",
	})
	asset, _ := svc.Assets.Put(context.Background(), io.NopCloser(&byteReader{data: "x"}))

	d := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	filer := newFakeFiler()
	svc.Views = &ViewService{Filer: filer, Entries: newFakeViewEntries()}

	req := FileRequest{
		AssetID:      asset.ID,
		DocumentID:   domain.ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"),
		CategoryPath: "cars",
		Metadata:     domain.Metadata{DocumentType: "invoice", DocumentDate: &d},
		Entity:       domain.Entity{Name: "Acme", Kind: domain.EntityPerson},
	}

	result, err := svc.File(context.Background(), req)
	if err != nil {
		t.Fatalf("File: %v", err)
	}
	if result.CategoryRelative != "" {
		t.Fatalf("CategoryRelative = %q, want empty", result.CategoryRelative)
	}
	if result.CategoryOutcome != "" {
		t.Fatalf("CategoryOutcome = %q, want empty", result.CategoryOutcome)
	}
	if filer.lastLinkRel != "" {
		t.Fatalf("unexpected link call: %q", filer.lastLinkRel)
	}
}
