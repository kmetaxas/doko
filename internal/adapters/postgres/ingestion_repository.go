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

// ingestionColumns is the column list every ingestion query selects.
const ingestionColumns = `id, source_id, source_path, asset_id, occurred_at,
	acquisition_key, candidate_ref, candidate_version, completion_action,
	completion_done, archive_ref`

// IngestionRepository records observed source-file occurrences in the
// ingestions table. Rows with an acquisition key are the durable record that
// makes retried acquisitions idempotent; rows without one (legacy or
// identity-less sources) are plain occurrences.
type IngestionRepository struct {
	pool *pgxpool.Pool
}

// NewIngestionRepository builds an ingestion repository over a connection pool.
func NewIngestionRepository(pool *pgxpool.Pool) *IngestionRepository {
	return &IngestionRepository{pool: pool}
}

var _ ports.IngestionRepository = (*IngestionRepository)(nil)

// Save inserts an ingestion. An empty ID is assigned a new identifier and a
// zero OccurredAt is replaced with the current time. An empty acquisition key
// is stored as NULL so the uniqueness index only constrains keyed retries.
func (r *IngestionRepository) Save(ctx context.Context, ing domain.Ingestion) (domain.Ingestion, error) {
	if err := ensureID(&ing.ID); err != nil {
		return domain.Ingestion{}, err
	}
	if ing.OccurredAt.IsZero() {
		ing.OccurredAt = time.Now().UTC()
	}
	var acquisitionKey any
	if ing.AcquisitionKey != "" {
		acquisitionKey = ing.AcquisitionKey
	}

	const query = `
insert into ingestions (
    id, source_id, source_path, asset_id, occurred_at,
    acquisition_key, candidate_ref, candidate_version, completion_action,
    completion_done, archive_ref
) values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
returning ` + ingestionColumns

	row := r.pool.QueryRow(ctx, query,
		string(ing.ID),
		string(ing.SourceID),
		ing.SourcePath,
		string(ing.AssetID),
		ing.OccurredAt,
		acquisitionKey,
		ing.CandidateRef,
		ing.CandidateVersion,
		string(ing.CompletionAction),
		ing.CompletionDone,
		ing.ArchiveRef,
	)
	saved, err := scanIngestion(row)
	if err != nil {
		// A unique violation on acquisition_key means a concurrent worker
		// recorded the same acquisition first; surface it distinctly.
		var pgErr interface{ SQLState() string }
		if errors.As(err, &pgErr) && pgErr.SQLState() == "23505" {
			return domain.Ingestion{}, fmt.Errorf("postgres: save ingestion: acquisition already recorded: %w", ports.ErrConflict)
		}
		return domain.Ingestion{}, fmt.Errorf("postgres: save ingestion: %w", err)
	}
	return saved, nil
}

// List returns the ingestions of one source in occurrence order.
func (r *IngestionRepository) List(ctx context.Context, sourceID domain.ID) ([]domain.Ingestion, error) {
	const query = `select ` + ingestionColumns + `
		from ingestions
		where source_id = $1
		order by occurred_at, id`

	rows, err := r.pool.Query(ctx, query, string(sourceID))
	if err != nil {
		return nil, fmt.Errorf("postgres: list ingestions: %w", err)
	}
	defer rows.Close()

	ingestions := make([]domain.Ingestion, 0)
	for rows.Next() {
		ing, err := scanIngestion(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan ingestion: %w", err)
		}
		ingestions = append(ingestions, ing)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list ingestions: %w", err)
	}
	return ingestions, nil
}

// FindByAcquisitionKey returns the recorded acquisition for the given source
// and key, or ports.ErrNotFound.
func (r *IngestionRepository) FindByAcquisitionKey(ctx context.Context, sourceID domain.ID, key string) (domain.Ingestion, error) {
	if key == "" {
		return domain.Ingestion{}, ports.ErrNotFound
	}
	const query = `select ` + ingestionColumns + `
		from ingestions
		where source_id = $1 and acquisition_key = $2
		order by occurred_at desc
		limit 1`

	ing, err := scanIngestion(r.pool.QueryRow(ctx, query, string(sourceID), key))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Ingestion{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.Ingestion{}, fmt.Errorf("postgres: find acquisition: %w", err)
	}
	return ing, nil
}

// MarkCompletion persists the source-completion outcome of an acquisition.
func (r *IngestionRepository) MarkCompletion(ctx context.Context, id domain.ID, done bool, archiveRef string) error {
	tag, err := r.pool.Exec(ctx, `
update ingestions
set completion_done = $2, archive_ref = $3
where id = $1`,
		string(id), done, archiveRef)
	if err != nil {
		return fmt.Errorf("postgres: mark ingestion completion: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return nil
}

// scanIngestion reads one ingestions row.
func scanIngestion(row rowScanner) (domain.Ingestion, error) {
	var (
		ing              domain.Ingestion
		id               string
		sourceID         string
		assetID          string
		acquisitionKey   *string
		completionAction string
	)

	if err := row.Scan(
		&id,
		&sourceID,
		&ing.SourcePath,
		&assetID,
		&ing.OccurredAt,
		&acquisitionKey,
		&ing.CandidateRef,
		&ing.CandidateVersion,
		&completionAction,
		&ing.CompletionDone,
		&ing.ArchiveRef,
	); err != nil {
		return domain.Ingestion{}, err
	}

	ing.ID = domain.ID(id)
	ing.SourceID = domain.ID(sourceID)
	ing.AssetID = domain.ID(assetID)
	if acquisitionKey != nil {
		ing.AcquisitionKey = *acquisitionKey
	}
	ing.CompletionAction = domain.CompletionAction(completionAction)
	return ing, nil
}
