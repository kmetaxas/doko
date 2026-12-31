package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// ErrOpenBatchExists is returned by BatchRepository.Create when the source
// already has a batch in the collecting state. Only one batch per source may
// collect at a time.
var ErrOpenBatchExists = errors.New("postgres: source already has a collecting batch")

// collectingBatchConstraint is the partial unique index that enforces the
// one-collecting-batch-per-source rule.
const collectingBatchConstraint = "scan_batches_one_collecting_per_source"

// uniqueViolation is the PostgreSQL SQLSTATE for a unique constraint violation.
const uniqueViolation = "23505"

// batchColumns is the column list every scan batch query selects.
const batchColumns = `id, source_id, status, created_at, finished_at, notes`

// BatchRepository persists domain.ScanBatch values in the scan_batches table.
type BatchRepository struct {
	pool *pgxpool.Pool
}

// NewBatchRepository builds a scan batch repository over a connection pool.
func NewBatchRepository(pool *pgxpool.Pool) *BatchRepository {
	return &BatchRepository{pool: pool}
}

var _ ports.BatchRepository = (*BatchRepository)(nil)

// Create inserts a batch. An empty ID is assigned a new identifier, an empty
// status becomes collecting, and a zero CreatedAt becomes the current time.
//
// It returns ErrOpenBatchExists when the source already has a collecting batch,
// which the schema enforces with a partial unique index.
func (r *BatchRepository) Create(ctx context.Context, batch domain.ScanBatch) (domain.ScanBatch, error) {
	if err := ensureID(&batch.ID); err != nil {
		return domain.ScanBatch{}, err
	}
	if batch.Status == "" {
		batch.Status = domain.BatchCollecting
	}
	if batch.CreatedAt.IsZero() {
		batch.CreatedAt = time.Now().UTC()
	}
	notes, err := encodeStrings(batch.Notes)
	if err != nil {
		return domain.ScanBatch{}, err
	}

	const query = `
insert into scan_batches (id, source_id, status, created_at, finished_at, notes)
values ($1, $2, $3, $4, $5, $6)
returning ` + batchColumns

	row := r.pool.QueryRow(ctx, query,
		string(batch.ID),
		string(batch.SourceID),
		string(batch.Status),
		batch.CreatedAt,
		batch.FinishedAt,
		notes,
	)
	created, err := scanBatch(row)
	if err != nil {
		if isCollectingConflict(err) {
			return domain.ScanBatch{}, ErrOpenBatchExists
		}
		return domain.ScanBatch{}, fmt.Errorf("postgres: create scan batch: %w", err)
	}
	return created, nil
}

// Get returns the batch with the given id, or ports.ErrNotFound.
func (r *BatchRepository) Get(ctx context.Context, id domain.ID) (domain.ScanBatch, error) {
	query := `select ` + batchColumns + ` from scan_batches where id = $1`

	batch, err := scanBatch(r.pool.QueryRow(ctx, query, string(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ScanBatch{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.ScanBatch{}, fmt.Errorf("postgres: get scan batch: %w", err)
	}
	return batch, nil
}

// Update persists the batch's status, finished_at, and notes. It returns
// ports.ErrNotFound when the batch does not exist.
func (r *BatchRepository) Update(ctx context.Context, batch domain.ScanBatch) error {
	notes, err := encodeStrings(batch.Notes)
	if err != nil {
		return err
	}

	const query = `update scan_batches set status = $2, finished_at = $3, notes = $4 where id = $1`

	tag, err := r.pool.Exec(ctx, query, string(batch.ID), string(batch.Status), batch.FinishedAt, notes)
	if err != nil {
		if isCollectingConflict(err) {
			return ErrOpenBatchExists
		}
		return fmt.Errorf("postgres: update scan batch: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return nil
}

// OpenForSource returns the batch currently collecting for a source, or
// ports.ErrNotFound when the source has no open batch.
func (r *BatchRepository) OpenForSource(ctx context.Context, sourceID domain.ID) (domain.ScanBatch, error) {
	query := `select ` + batchColumns + `
		from scan_batches
		where source_id = $1 and status = $2
		order by created_at desc
		limit 1`

	batch, err := scanBatch(r.pool.QueryRow(ctx, query, string(sourceID), string(domain.BatchCollecting)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ScanBatch{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.ScanBatch{}, fmt.Errorf("postgres: open scan batch: %w", err)
	}
	return batch, nil
}

// List returns all batches, most recent first.
func (r *BatchRepository) List(ctx context.Context) ([]domain.ScanBatch, error) {
	query := `select ` + batchColumns + ` from scan_batches order by created_at desc`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("postgres: list scan batches: %w", err)
	}
	defer rows.Close()

	var batches []domain.ScanBatch
	for rows.Next() {
		batch, err := scanBatch(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan batch: %w", err)
		}
		batches = append(batches, batch)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list scan batches: %w", err)
	}
	return batches, nil
}

// AddAsset associates an asset with a batch, preserving arrival order and
// recording the path of the scanned file at its source. It is idempotent:
// re-adding the same asset does nothing (the first recorded name is kept).
func (r *BatchRepository) AddAsset(ctx context.Context, batchID, assetID domain.ID, sourcePath string) error {
	const query = `
insert into batch_assets (batch_id, asset_id, source_path)
values ($1, $2, $3)
on conflict (batch_id, asset_id) do nothing`

	if _, err := r.pool.Exec(ctx, query, string(batchID), string(assetID), sourcePath); err != nil {
		return fmt.Errorf("postgres: add batch asset: %w", err)
	}
	return nil
}

// Assets returns the assets associated with a batch in arrival order.
func (r *BatchRepository) Assets(ctx context.Context, batchID domain.ID) ([]domain.Asset, error) {
	const query = `
select a.id, a.sha256, a.size, a.mime_type, a.path, a.created_at
from assets a
join batch_assets ba on ba.asset_id = a.id
where ba.batch_id = $1
order by ba.created_at, a.created_at`

	rows, err := r.pool.Query(ctx, query, string(batchID))
	if err != nil {
		return nil, fmt.Errorf("postgres: list batch assets: %w", err)
	}
	defer rows.Close()

	var assets []domain.Asset
	for rows.Next() {
		asset, err := scanAsset(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan batch asset: %w", err)
		}
		assets = append(assets, asset)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate batch assets: %w", err)
	}
	return assets, nil
}

// FileNames returns the source paths of the scans ingested into a batch, in
// arrival order. Rows recorded before names were tracked (or backfilled with
// no ingestion history to draw from) yield an empty string.
func (r *BatchRepository) FileNames(ctx context.Context, batchID domain.ID) ([]string, error) {
	const query = `
select source_path
from batch_assets
where batch_id = $1
order by created_at, asset_id`

	rows, err := r.pool.Query(ctx, query, string(batchID))
	if err != nil {
		return nil, fmt.Errorf("postgres: list batch file names: %w", err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("postgres: scan batch file name: %w", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate batch file names: %w", err)
	}
	return names, nil
}

// scanBatch reads one scan_batches row. source_id is nullable: a source may be
// removed after producing batches, in which case the batch survives with an
// empty SourceID rather than being cascade-deleted.
func scanBatch(row rowScanner) (domain.ScanBatch, error) {
	var (
		batch    domain.ScanBatch
		id       string
		sourceID *string
		status   string
		notes    []byte
	)

	if err := row.Scan(&id, &sourceID, &status, &batch.CreatedAt, &batch.FinishedAt, &notes); err != nil {
		return domain.ScanBatch{}, err
	}

	batch.ID = domain.ID(id)
	if sourceID != nil {
		batch.SourceID = domain.ID(*sourceID)
	}
	batch.Status = domain.BatchStatus(status)
	decoded, err := decodeStrings(notes)
	if err != nil {
		return domain.ScanBatch{}, err
	}
	batch.Notes = decoded
	return batch, nil
}

// isCollectingConflict reports whether err is the unique violation raised by
// the one-collecting-batch-per-source index.
func isCollectingConflict(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == uniqueViolation && pgErr.ConstraintName == collectingBatchConstraint
}
