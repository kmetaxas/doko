package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// viewEntryColumns is the column list every view_entries query selects.
const viewEntryColumns = `id, document_id, view, root, rel_path, mode, target, fingerprint, created_at, updated_at`

// ViewEntryRepository persists domain.ViewEntry values.
type ViewEntryRepository struct {
	pool *pgxpool.Pool
}

// NewViewEntryRepository builds a view entry repository over a pool.
func NewViewEntryRepository(pool *pgxpool.Pool) *ViewEntryRepository {
	return &ViewEntryRepository{pool: pool}
}

var _ ports.ViewEntryRepository = (*ViewEntryRepository)(nil)

// Save upserts an entry by ID, stamping updated_at. The (view, root, rel_path)
// uniqueness is enforced by the schema, so a save that would steal another
// entry's location fails.
func (r *ViewEntryRepository) Save(ctx context.Context, entry domain.ViewEntry) (domain.ViewEntry, error) {
	if err := ensureID(&entry.ID); err != nil {
		return domain.ViewEntry{}, err
	}
	if entry.View == "" {
		return domain.ViewEntry{}, fmt.Errorf("postgres: save view entry: view is required")
	}

	now := time.Now().UTC()
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = now
	}
	entry.UpdatedAt = now

	const query = `
insert into view_entries (id, document_id, view, root, rel_path, mode, target, fingerprint, created_at, updated_at)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
on conflict (id) do update set
    document_id = excluded.document_id,
    view        = excluded.view,
    root        = excluded.root,
    rel_path    = excluded.rel_path,
    mode        = excluded.mode,
    target      = excluded.target,
    fingerprint = excluded.fingerprint,
    updated_at  = excluded.updated_at
returning ` + viewEntryColumns

	row := r.pool.QueryRow(ctx, query,
		string(entry.ID),
		string(entry.DocumentID),
		entry.View,
		entry.Root,
		entry.RelPath,
		string(entry.Mode),
		entry.Target,
		entry.Fingerprint,
		entry.CreatedAt,
		entry.UpdatedAt,
	)

	saved, err := scanViewEntry(row)
	if err != nil {
		return domain.ViewEntry{}, fmt.Errorf("postgres: save view entry: %w", err)
	}
	return saved, nil
}

// GetByPath returns the entry recorded for (view, root, relPath), or
// ports.ErrNotFound.
func (r *ViewEntryRepository) GetByPath(ctx context.Context, view, root, relPath string) (domain.ViewEntry, error) {
	query := `select ` + viewEntryColumns + `
		from view_entries
		where view = $1 and root = $2 and rel_path = $3`

	entry, err := scanViewEntry(r.pool.QueryRow(ctx, query, view, root, relPath))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ViewEntry{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.ViewEntry{}, fmt.Errorf("postgres: get view entry: %w", err)
	}
	return entry, nil
}

// ListByView returns every entry of a view, across roots, oldest first.
func (r *ViewEntryRepository) ListByView(ctx context.Context, view string) ([]domain.ViewEntry, error) {
	query := `select ` + viewEntryColumns + `
		from view_entries
		where view = $1
		order by created_at, id`

	rows, err := r.pool.Query(ctx, query, view)
	if err != nil {
		return nil, fmt.Errorf("postgres: list view entries: %w", err)
	}
	defer rows.Close()

	entries := make([]domain.ViewEntry, 0)
	for rows.Next() {
		entry, err := scanViewEntry(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan view entry: %w", err)
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list view entries: %w", err)
	}
	return entries, nil
}

// Delete removes an entry record; the filesystem object must already be gone.
func (r *ViewEntryRepository) Delete(ctx context.Context, id domain.ID) error {
	tag, err := r.pool.Exec(ctx, `delete from view_entries where id = $1`, string(id))
	if err != nil {
		return fmt.Errorf("postgres: delete view entry: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return nil
}

// scanViewEntry reads one view_entries row.
func scanViewEntry(row rowScanner) (domain.ViewEntry, error) {
	var (
		entry domain.ViewEntry
		id    string
		docID string
		mode  string
	)

	if err := row.Scan(&id, &docID, &entry.View, &entry.Root, &entry.RelPath, &mode,
		&entry.Target, &entry.Fingerprint, &entry.CreatedAt, &entry.UpdatedAt); err != nil {
		return domain.ViewEntry{}, err
	}

	entry.ID = domain.ID(id)
	entry.DocumentID = domain.ID(docID)
	entry.Mode = domain.ViewMode(mode)
	return entry, nil
}
