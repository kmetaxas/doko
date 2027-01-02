package postgres

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

// testStore opens a Store against TEST_DATABASE_URL, applies migrations, and
// clears the tables. It skips the test when TEST_DATABASE_URL is unset, so the
// default `go test ./...` run needs no database.
func testStore(t *testing.T) *Store {
	t.Helper()

	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL integration test")
	}

	ctx := t.Context()
	store, err := Open(ctx, Config{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(store.Close)

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	resetDatabase(t, store)
	return store
}

// resetDatabase empties every domain table so tests start from a known state.
func resetDatabase(t *testing.T, store *Store) {
	t.Helper()

	const truncate = `
truncate table
    classifications,
    entities,
    document_revision_pages,
    document_revisions,
    documents,
    document_locations,
    filing_operations,
    filing_destinations,
    source_pages,
    scan_batches,
    ingestions,
    assets,
    sources,
    categories
restart identity cascade`

	if _, err := store.pool.Exec(t.Context(), truncate); err != nil {
		t.Fatalf("reset database: %v", err)
	}
}

// saveSource stores a source with the given name and returns it.
func saveSource(t *testing.T, store *Store, name string) domain.Source {
	t.Helper()

	src, err := store.Sources().Save(t.Context(), domain.Source{
		Name:           name,
		Kind:           domain.SourceLocalFS,
		Path:           "/incoming",
		PollInterval:   30 * time.Second,
		Patterns:       domain.IncludeExclude{Include: []string{"*.pdf"}, Recursive: true},
		Completion:     domain.SourceCompletion{Action: domain.CompletionArchive},
		RoutingProfile: domain.NewID(),
	})
	if err != nil {
		t.Fatalf("save source %q: %v", name, err)
	}
	return src
}

// insertAsset stores an asset row directly; asset persistence is outside this
// adapter's port surface, but ingestions and source pages reference assets.
func insertAsset(t *testing.T, store *Store, ctx context.Context) domain.ID {
	t.Helper()

	id := domain.NewID()
	const query = `
insert into assets (id, sha256, size, mime_type, path)
values ($1, $2, $3, $4, $5)`

	if _, err := store.pool.Exec(ctx, query, string(id), "sha-"+string(id), 1024, "application/pdf", "/storage/"+string(id)); err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	return id
}

// insertSourcePage stores a source page for an asset and returns its id.
func insertSourcePage(t *testing.T, store *Store, ctx context.Context, assetID domain.ID, number int) domain.ID {
	t.Helper()

	id := domain.NewID()
	const query = `
insert into source_pages (id, asset_id, number, blank, rotation_degrees)
values ($1, $2, $3, $4, $5)`

	if _, err := store.pool.Exec(ctx, query, string(id), string(assetID), number, false, 0); err != nil {
		t.Fatalf("insert source page: %v", err)
	}
	return id
}

// saveBatch creates a collecting batch for a source.
func saveBatch(t *testing.T, store *Store, sourceID domain.ID) domain.ScanBatch {
	t.Helper()

	batch, err := store.Batches().Create(t.Context(), domain.ScanBatch{SourceID: sourceID})
	if err != nil {
		t.Fatalf("create scan batch: %v", err)
	}
	return batch
}

// saveDocument creates a document inside a batch.
func saveDocument(t *testing.T, store *Store, batchID domain.ID, title string) domain.Document {
	t.Helper()

	doc, err := store.Documents().Create(t.Context(), domain.Document{BatchID: batchID, Title: title})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	return doc
}
