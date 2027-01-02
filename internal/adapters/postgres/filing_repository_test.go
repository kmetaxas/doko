package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// insertDocument stores a document row (via the repository) for tests that
// need a filed document.
func insertDocument(t *testing.T, store *Store) domain.Document {
	t.Helper()
	src := saveSource(t, store, "scans")
	batch, err := store.Batches().Create(t.Context(), domain.ScanBatch{
		ID: domain.NewID(), SourceID: src.ID, Status: domain.BatchCollecting,
	})
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	doc, err := store.Documents().Create(t.Context(), domain.Document{
		BatchID: batch.ID, Status: domain.DocumentReady,
	})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	return doc
}

func TestDestinationUpsertIdempotentAndDrift(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Destinations()

	saved, err := repo.Upsert(ctx, domain.Destination{
		ID:      "archive-local",
		Kind:    domain.DestinationLocalFS,
		Locator: map[string]string{"root": "/srv/documents"},
	})
	if err != nil {
		t.Fatalf("upsert destination: %v", err)
	}
	if saved.CreatedAt.IsZero() || saved.UpdatedAt.IsZero() {
		t.Fatalf("timestamps unset: %+v", saved)
	}

	// Identical re-registration is a no-op.
	again, err := repo.Upsert(ctx, domain.Destination{
		ID:      "archive-local",
		Kind:    domain.DestinationLocalFS,
		Locator: map[string]string{"root": "/srv/documents"},
	})
	if err != nil {
		t.Fatalf("re-upsert identical destination: %v", err)
	}
	if again.ID != "archive-local" || again.Locator["root"] != "/srv/documents" {
		t.Errorf("re-upsert = %+v", again)
	}

	// Drift is rejected: kind change...
	_, err = repo.Upsert(ctx, domain.Destination{
		ID:      "archive-local",
		Kind:    domain.DestinationOpenCloud,
		Locator: map[string]string{"url": "https://cloud.example.com", "space_id": "s", "path": "/Archive"},
	})
	if !errors.Is(err, ports.ErrConflict) {
		t.Fatalf("kind drift = %v, want ports.ErrConflict", err)
	}

	// ...and locator change on the same kind.
	_, err = repo.Upsert(ctx, domain.Destination{
		ID:      "archive-local",
		Kind:    domain.DestinationLocalFS,
		Locator: map[string]string{"root": "/elsewhere"},
	})
	if !errors.Is(err, ports.ErrConflict) {
		t.Fatalf("locator drift = %v, want ports.ErrConflict", err)
	}

	// The original registration is untouched.
	got, err := repo.Get(ctx, "archive-local")
	if err != nil {
		t.Fatalf("get destination: %v", err)
	}
	if got.Kind != domain.DestinationLocalFS || got.Locator["root"] != "/srv/documents" {
		t.Errorf("destination was overwritten: %+v", got)
	}

	if _, err := repo.Get(ctx, "missing"); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("get missing destination = %v, want ports.ErrNotFound", err)
	}
}

func TestFilingOperationLifecycle(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Filings()

	// Operations reference their destination; register it first.
	if _, err := store.Destinations().Upsert(ctx, domain.Destination{
		ID:      "archive-local",
		Kind:    domain.DestinationLocalFS,
		Locator: map[string]string{"root": "/srv/documents"},
	}); err != nil {
		t.Fatalf("register destination: %v", err)
	}

	doc := insertDocument(t, store)
	assetID := insertAsset(t, store, ctx)

	op, err := repo.Create(ctx, domain.FilingOperation{
		DocumentID:    doc.ID,
		RevisionID:    domain.NewID(),
		AssetID:       assetID,
		SHA256:        "abc123",
		Size:          42,
		DestinationID: "archive-local",
		RelPath:       "company/x/y.pdf",
		StageRef:      "staging/company/x/.doko-op.pdf",
		State:         domain.FilingPrepared,
	})
	if err != nil {
		t.Fatalf("create operation: %v", err)
	}
	if op.ID == "" || op.Attempts != 0 {
		t.Fatalf("created operation = %+v", op)
	}

	// The document's active operation resolves.
	active, err := repo.Active(ctx, doc.ID)
	if err != nil {
		t.Fatalf("active: %v", err)
	}
	if active.ID != op.ID {
		t.Errorf("active = %q, want %q", active.ID, op.ID)
	}

	// A second active operation for the same document is rejected.
	if _, err := repo.Create(ctx, domain.FilingOperation{
		DocumentID:    doc.ID,
		RevisionID:    domain.NewID(),
		AssetID:       assetID,
		DestinationID: "archive-local",
		RelPath:       "company/x/y2.pdf",
		State:         domain.FilingPrepared,
	}); !errors.Is(err, ports.ErrConflict) {
		t.Fatalf("second active operation = %v, want ports.ErrConflict", err)
	}

	// Updates persist discovery results and state.
	active.RemoteRef = "storage$space!opaque"
	active.State = domain.FilingStaged
	active.Attempts = 3
	active.LastError = "network timeout"
	if err := repo.Update(ctx, active); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, err := repo.Get(ctx, op.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.RemoteRef != "storage$space!opaque" || got.State != domain.FilingStaged || got.Attempts != 3 || got.LastError != "network timeout" {
		t.Errorf("updated operation = %+v", got)
	}

	// A terminal state releases the document for a future operation.
	active.State = domain.FilingFiled
	if err := repo.Update(ctx, active); err != nil {
		t.Fatalf("mark filed: %v", err)
	}
	if _, err := repo.Active(ctx, doc.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("active after filed = %v, want ports.ErrNotFound", err)
	}
	if _, err := repo.Create(ctx, domain.FilingOperation{
		DocumentID:    doc.ID,
		RevisionID:    domain.NewID(),
		AssetID:       assetID,
		DestinationID: "archive-local",
		RelPath:       "company/x/y3.pdf",
		State:         domain.FilingPrepared,
	}); err != nil {
		t.Fatalf("create after terminal state: %v", err)
	}

	if err := repo.Update(ctx, domain.FilingOperation{ID: domain.NewID(), State: domain.FilingFailed}); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("update unknown = %v, want ports.ErrNotFound", err)
	}
	if _, err := repo.Get(ctx, domain.NewID()); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("get unknown = %v, want ports.ErrNotFound", err)
	}
}

func TestCommitFiledIsAtomic(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	filings := store.Filings()
	documents := store.Documents()
	locations := store.Locations()

	if _, err := store.Destinations().Upsert(ctx, domain.Destination{
		ID:      "archive-local",
		Kind:    domain.DestinationLocalFS,
		Locator: map[string]string{"root": "/srv/documents"},
	}); err != nil {
		t.Fatalf("register destination: %v", err)
	}

	doc := insertDocument(t, store)
	assetID := insertAsset(t, store, ctx)
	pageID := insertSourcePage(t, store, ctx, assetID, 1)
	rev, err := documents.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID: doc.ID, RevisionNumber: 1, PageRefs: []domain.PageRef{{PageID: pageID}},
	})
	if err != nil {
		t.Fatalf("save revision: %v", err)
	}

	op, err := filings.Create(ctx, domain.FilingOperation{
		DocumentID:    doc.ID,
		RevisionID:    rev.ID,
		AssetID:       domain.NewID(),
		SHA256:        "abc",
		Size:          3,
		DestinationID: "archive-local",
		RelPath:       "company/x/y.pdf",
		State:         domain.FilingPublished,
		RemoteRef:     "company/x/y.pdf",
	})
	if err != nil {
		t.Fatalf("create operation: %v", err)
	}

	// The commit marks the document filed, records the storage reference,
	// and completes the operation together.
	err = filings.CommitFiled(ctx, op, domain.Document{
		ID:              doc.ID,
		FiledRevisionID: rev.ID,
	}, domain.DocumentLocation{
		StorageRef: domain.StorageRef{
			DestinationID: "archive-local",
			Ref:           "company/x/y.pdf",
			OriginalPath:  "company/x/y.pdf",
			SHA256:        "abc",
			Size:          3,
		},
		State: domain.LocationOK,
	})
	if err != nil {
		t.Fatalf("CommitFiled: %v", err)
	}

	// All three effects are visible.
	gotDoc, err := documents.Get(ctx, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotDoc.Status != domain.DocumentFiled || gotDoc.FiledPath != "company/x/y.pdf" || gotDoc.FiledRevisionID != rev.ID {
		t.Fatalf("document after commit = %+v", gotDoc)
	}
	loc, err := locations.Get(ctx, doc.ID)
	if err != nil {
		t.Fatalf("location after commit: %v", err)
	}
	if loc.Ref != "company/x/y.pdf" || loc.SHA256 != "abc" {
		t.Fatalf("location after commit = %+v", loc)
	}
	gotOp, err := filings.Get(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotOp.State != domain.FilingFiled {
		t.Fatalf("operation after commit = %q, want filed", gotOp.State)
	}

	// A commit for an unknown document is rejected whole: the operation
	// survives untouched.
	fresh := insertDocument(t, store)
	op2, err := filings.Create(ctx, domain.FilingOperation{
		DocumentID:    fresh.ID,
		RevisionID:    domain.NewID(),
		AssetID:       domain.NewID(),
		SHA256:        "def",
		Size:          3,
		DestinationID: "archive-local",
		RelPath:       "company/z.pdf",
		State:         domain.FilingPublished,
	})
	if err != nil {
		t.Fatalf("create second operation: %v", err)
	}
	err = filings.CommitFiled(ctx, op2, domain.Document{ID: domain.NewID()}, domain.DocumentLocation{
		StorageRef: domain.StorageRef{DestinationID: "archive-local", Ref: "company/z.pdf"},
	})
	if err == nil {
		t.Fatal("expected error committing for an unknown document")
	}
	gotOp2, err := filings.Get(ctx, op2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotOp2.State != domain.FilingPublished {
		t.Fatalf("failed commit changed the operation state: %q", gotOp2.State)
	}
	if _, err := locations.Get(ctx, fresh.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatal("failed commit must not record a location")
	}
}

func TestLocationSaveGetObserve(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Locations()

	if _, err := store.Destinations().Upsert(ctx, domain.Destination{
		ID:      "archive-local",
		Kind:    domain.DestinationLocalFS,
		Locator: map[string]string{"root": "/srv/documents"},
	}); err != nil {
		t.Fatalf("register destination: %v", err)
	}
	doc := insertDocument(t, store)

	loc := domain.DocumentLocation{
		StorageRef: domain.StorageRef{
			DestinationID: "archive-local",
			Ref:           "company/x/y.pdf",
			RefVersion:    domain.StorageRefV1,
			OriginalPath:  "company/x/y.pdf",
			SHA256:        "abc123",
			Size:          42,
			ETag:          `"etag"`,
		},
		State: domain.LocationOK,
	}
	if err := repo.Save(ctx, doc.ID, loc); err != nil {
		t.Fatalf("save location: %v", err)
	}

	got, err := repo.Get(ctx, doc.ID)
	if err != nil {
		t.Fatalf("get location: %v", err)
	}
	if got.DestinationID != "archive-local" || got.Ref != "company/x/y.pdf" ||
		got.RefVersion != domain.StorageRefV1 || got.SHA256 != "abc123" ||
		got.Size != 42 || got.ETag != `"etag"` || got.State != domain.LocationOK {
		t.Errorf("round-trip = %+v", got)
	}

	// Observations update state without touching identity.
	observed := time.Now().UTC()
	if err := repo.Observe(ctx, doc.ID, domain.LocationMissing, observed); err != nil {
		t.Fatalf("observe: %v", err)
	}
	got, err = repo.Get(ctx, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != domain.LocationMissing || got.ObservedAt == nil || got.ObservedAt.Unix() != observed.Unix() {
		t.Errorf("observed = %v, %v; want missing at %v", got.State, got.ObservedAt, observed)
	}
	if got.SHA256 != "abc123" || got.Ref != "company/x/y.pdf" {
		t.Errorf("observation changed identity fields: %+v", got)
	}

	// Saving again replaces the reference.
	loc.Ref = "moved/z.pdf"
	if err := repo.Save(ctx, doc.ID, loc); err != nil {
		t.Fatalf("save updated location: %v", err)
	}
	got, err = repo.Get(ctx, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Ref != "moved/z.pdf" || got.State != domain.LocationOK {
		t.Errorf("updated location = %+v", got)
	}

	if _, err := repo.Get(ctx, domain.NewID()); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("get unknown = %v, want ports.ErrNotFound", err)
	}
	if err := repo.Observe(ctx, domain.NewID(), domain.LocationOK, observed); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("observe unknown = %v, want ports.ErrNotFound", err)
	}

	// Identity fields are required.
	empty := domain.DocumentLocation{}
	if err := repo.Save(ctx, doc.ID, empty); err == nil {
		t.Error("expected error saving a location without ref or destination")
	}
}
