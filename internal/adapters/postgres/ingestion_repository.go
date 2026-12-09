package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// ingestionColumns is the column list every ingestion query selects.
const ingestionColumns = `id, source_id, source_path, asset_id, occurred_at`

// IngestionRepository records observed source-file occurrences in the
// ingestions table. Rows are append-only; the same bytes may be ingested many
// times from different paths.
type IngestionRepository struct {
	pool *pgxpool.Pool
}

// NewIngestionRepository builds an ingestion repository over a connection pool.
func NewIngestionRepository(pool *pgxpool.Pool) *IngestionRepository {
	return &IngestionRepository{pool: pool}
}

var _ ports.IngestionRepository = (*IngestionRepository)(nil)

// Save inserts an ingestion. An empty ID is assigned a new identifier and a
// zero OccurredAt is replaced with the current time.
func (r *IngestionRepository) Save(ctx context.Context, ing domain.Ingestion) (domain.Ingestion, error) {
	if err := ensureID(&ing.ID); err != nil {
		return domain.Ingestion{}, err
	}
	if ing.OccurredAt.IsZero() {
		ing.OccurredAt = time.Now().UTC()
	}

	const query = `
insert into ingestions (id, source_id, source_path, asset_id, occurred_at)
values ($1, $2, $3, $4, $5)
returning ` + ingestionColumns

	row := r.pool.QueryRow(ctx, query,
		string(ing.ID),
		string(ing.SourceID),
		ing.SourcePath,
		string(ing.AssetID),
		ing.OccurredAt,
	)
	saved, err := scanIngestion(row)
	if err != nil {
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

// scanIngestion reads one ingestions row.
func scanIngestion(row rowScanner) (domain.Ingestion, error) {
	var (
		ing      domain.Ingestion
		id       string
		sourceID string
		assetID  string
	)

	if err := row.Scan(&id, &sourceID, &ing.SourcePath, &assetID, &ing.OccurredAt); err != nil {
		return domain.Ingestion{}, err
	}

	ing.ID = domain.ID(id)
	ing.SourceID = domain.ID(sourceID)
	ing.AssetID = domain.ID(assetID)
	return ing, nil
}
