package postgres

import (
	"context"
	"embed"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// migrationsFS holds the embedded schema migrations. Files are named
// NNNN_<description>.up.sql and applied in filename order.
//
//go:embed migrations/*.sql
var migrationsFS embed.FS

// migrationDir is the directory inside migrationsFS that holds the SQL files.
const migrationDir = "migrations"

// migrationSuffix is the suffix of an up migration file.
const migrationSuffix = ".up.sql"

// migrateLockKey is the advisory lock key that serializes concurrent migrators.
// The value is arbitrary but must never change between releases.
const migrateLockKey int64 = 0x646f6b6f // "doko"

// createMigrationsTable records which migrations have been applied.
const createMigrationsTable = `
create table if not exists schema_migrations (
    version    text primary key,
    applied_at timestamptz not null default now()
)`

// Migrate applies every pending migration in a single transaction.
//
// Migrations are embedded in the binary and versioned by file name without the
// .up.sql suffix (for example "0001_init"). Applied versions are recorded in
// schema_migrations, so calling Migrate again is a no-op. An advisory lock keeps
// concurrently starting processes from racing.
func (s *Store) Migrate(ctx context.Context) error {
	names, err := migrationNames()
	if err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin migration: %w", err)
	}
	// Rollback is a no-op once the transaction is committed.
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock($1)", migrateLockKey); err != nil {
		return fmt.Errorf("postgres: acquire migration lock: %w", err)
	}
	if _, err := tx.Exec(ctx, createMigrationsTable); err != nil {
		return fmt.Errorf("postgres: create schema_migrations: %w", err)
	}

	applied, err := appliedVersions(ctx, tx)
	if err != nil {
		return err
	}

	for _, name := range names {
		version := migrationVersion(name)
		if applied[version] {
			continue
		}

		body, err := migrationsFS.ReadFile(migrationDir + "/" + name)
		if err != nil {
			return fmt.Errorf("postgres: read migration %s: %w", name, err)
		}
		// Simple protocol lets one Exec run a multi-statement migration file.
		if _, err := tx.Exec(ctx, string(body), pgx.QueryExecModeSimpleProtocol); err != nil {
			return fmt.Errorf("postgres: apply migration %s: %w", version, err)
		}
		if _, err := tx.Exec(ctx,
			"insert into schema_migrations (version) values ($1)", version,
		); err != nil {
			return fmt.Errorf("postgres: record migration %s: %w", version, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit migrations: %w", err)
	}
	return nil
}

// migrationNames returns the embedded up-migration file names in apply order.
func migrationNames() ([]string, error) {
	entries, err := migrationsFS.ReadDir(migrationDir)
	if err != nil {
		return nil, fmt.Errorf("postgres: list migrations: %w", err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), migrationSuffix) {
			continue
		}
		names = append(names, entry.Name())
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("postgres: no embedded migrations found")
	}
	slices.Sort(names)
	return names, nil
}

// migrationVersion derives the schema_migrations key from a migration file name.
func migrationVersion(name string) string {
	return strings.TrimSuffix(name, migrationSuffix)
}

// appliedVersions loads the set of already applied migration versions.
func appliedVersions(ctx context.Context, tx pgx.Tx) (map[string]bool, error) {
	rows, err := tx.Query(ctx, "select version from schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("postgres: read schema_migrations: %w", err)
	}
	defer rows.Close()

	applied := make(map[string]bool)
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			return nil, fmt.Errorf("postgres: scan schema_migrations: %w", err)
		}
		applied[version] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: read schema_migrations: %w", err)
	}
	return applied, nil
}
