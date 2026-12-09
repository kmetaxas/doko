package postgres

import "testing"

func TestMigrateIsIdempotent(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()

	countVersions := func() int {
		t.Helper()
		var count int
		if err := store.pool.QueryRow(ctx, `select count(*) from schema_migrations`).Scan(&count); err != nil {
			t.Fatalf("count schema_migrations: %v", err)
		}
		return count
	}

	applied := countVersions()
	if applied < 1 {
		t.Fatalf("schema_migrations has %d rows after migrating, want at least 1", applied)
	}

	for range 2 {
		if err := store.Migrate(ctx); err != nil {
			t.Fatalf("re-running migrations: %v", err)
		}
	}

	if got := countVersions(); got != applied {
		t.Errorf("schema_migrations has %d rows after re-migrating, want %d", got, applied)
	}
}

func TestMigrateCreatesDomainTables(t *testing.T) {
	store := testStore(t)

	tables := []string{
		"sources",
		"assets",
		"ingestions",
		"scan_batches",
		"source_pages",
		"documents",
		"document_revisions",
		"document_revision_pages",
		"classifications",
	}
	for _, table := range tables {
		if _, err := store.pool.Exec(t.Context(), `select 1 from `+table+` limit 1`); err != nil {
			t.Errorf("query %s: %v", table, err)
		}
	}
}
