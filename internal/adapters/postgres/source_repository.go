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

// sourceColumns is the column list every source query selects, in the order
// scanSource expects.
const sourceColumns = `id, name, kind, path, poll_interval, include_patterns,
	exclude_patterns, recursive, routing_profile, scan_batch_mode,
	completion_action, archive_path, settings,
	created_at, updated_at`

// SourceRepository persists domain.Source values in the sources table.
type SourceRepository struct {
	pool *pgxpool.Pool
}

// NewSourceRepository builds a source repository over a connection pool.
func NewSourceRepository(pool *pgxpool.Pool) *SourceRepository {
	return &SourceRepository{pool: pool}
}

var _ ports.SourceRepository = (*SourceRepository)(nil)

// Save inserts a source or replaces the stored row for its id. An empty ID is
// assigned a new identifier. The original created_at is preserved on update;
// updated_at is stamped with the current time.
func (r *SourceRepository) Save(ctx context.Context, src domain.Source) (domain.Source, error) {
	if err := ensureID(&src.ID); err != nil {
		return domain.Source{}, err
	}
	include, err := encodeStrings(src.Patterns.Include)
	if err != nil {
		return domain.Source{}, err
	}
	exclude, err := encodeStrings(src.Patterns.Exclude)
	if err != nil {
		return domain.Source{}, err
	}
	settings, err := encodeStringMap(src.Settings)
	if err != nil {
		return domain.Source{}, err
	}

	if src.Completion.Action == "" {
		src.Completion.Action = domain.CompletionArchive
	}
	if src.Completion.ArchivePath == "" {
		src.Completion.ArchivePath = domain.DefaultArchivePath
	}

	now := time.Now().UTC()
	if src.CreatedAt.IsZero() {
		src.CreatedAt = now
	}
	src.UpdatedAt = now

	const query = `
insert into sources (
    id, name, kind, path, poll_interval, include_patterns, exclude_patterns,
    recursive, routing_profile, scan_batch_mode, completion_action,
    archive_path, settings, created_at, updated_at
) values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
on conflict (id) do update set
    name = excluded.name,
    kind = excluded.kind,
    path = excluded.path,
    poll_interval = excluded.poll_interval,
    include_patterns = excluded.include_patterns,
    exclude_patterns = excluded.exclude_patterns,
    recursive = excluded.recursive,
    routing_profile = excluded.routing_profile,
    scan_batch_mode = excluded.scan_batch_mode,
    completion_action = excluded.completion_action,
    archive_path = excluded.archive_path,
    settings = excluded.settings,
    created_at = sources.created_at,
    updated_at = excluded.updated_at
returning ` + sourceColumns

	saved, err := scanSource(r.pool.QueryRow(ctx, query,
		string(src.ID),
		src.Name,
		string(src.Kind),
		src.Path,
		encodeDuration(src.PollInterval),
		include,
		exclude,
		src.Patterns.Recursive,
		string(src.RoutingProfile),
		src.ScanBatchMode,
		string(src.Completion.Action),
		src.Completion.ArchivePath,
		settings,
		src.CreatedAt,
		src.UpdatedAt,
	))
	if err != nil {
		return domain.Source{}, fmt.Errorf("postgres: save source: %w", err)
	}
	return saved, nil
}

// Get returns the source with the given id, or ports.ErrNotFound.
func (r *SourceRepository) Get(ctx context.Context, id domain.ID) (domain.Source, error) {
	query := `select ` + sourceColumns + ` from sources where id = $1`

	src, err := scanSource(r.pool.QueryRow(ctx, query, string(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Source{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.Source{}, fmt.Errorf("postgres: get source: %w", err)
	}
	return src, nil
}

// List returns every source ordered by name, then id.
func (r *SourceRepository) List(ctx context.Context) ([]domain.Source, error) {
	query := `select ` + sourceColumns + ` from sources order by name, id`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("postgres: list sources: %w", err)
	}
	defer rows.Close()

	sources := make([]domain.Source, 0)
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan source: %w", err)
		}
		sources = append(sources, src)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list sources: %w", err)
	}
	return sources, nil
}

// Delete removes a source by id. Its ingestion history is removed by
// foreign-key cascade; batches and their documents are preserved (their
// source_id is set to NULL). Deleting a missing source is a no-op.
func (r *SourceRepository) Delete(ctx context.Context, id domain.ID) error {
	if _, err := r.pool.Exec(ctx, `delete from sources where id = $1`, string(id)); err != nil {
		return fmt.Errorf("postgres: delete source: %w", err)
	}
	return nil
}

// scanSource reads one sources row.
func scanSource(row rowScanner) (domain.Source, error) {
	var (
		src            domain.Source
		id             string
		kind           string
		pollInterval   string
		include        []byte
		exclude        []byte
		routingProfile string
		completion     string
		archivePath    string
		settings       []byte
	)

	if err := row.Scan(
		&id,
		&src.Name,
		&kind,
		&src.Path,
		&pollInterval,
		&include,
		&exclude,
		&src.Patterns.Recursive,
		&routingProfile,
		&src.ScanBatchMode,
		&completion,
		&archivePath,
		&settings,
		&src.CreatedAt,
		&src.UpdatedAt,
	); err != nil {
		return domain.Source{}, err
	}

	src.ID = domain.ID(id)
	src.Kind = domain.SourceKind(kind)
	src.Completion = domain.SourceCompletion{
		Action:      domain.CompletionAction(completion),
		ArchivePath: archivePath,
	}
	src.RoutingProfile = domain.ID(routingProfile)

	interval, err := decodeDuration(pollInterval)
	if err != nil {
		return domain.Source{}, err
	}
	src.PollInterval = interval

	if src.Patterns.Include, err = decodeStrings(include); err != nil {
		return domain.Source{}, err
	}
	if src.Patterns.Exclude, err = decodeStrings(exclude); err != nil {
		return domain.Source{}, err
	}
	if src.Settings, err = decodeStringMap(settings); err != nil {
		return domain.Source{}, err
	}
	return src, nil
}
