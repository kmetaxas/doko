package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// sourcePageColumns is the column list every source page query selects, in the
// order scanSourcePage expects.
const sourcePageColumns = `id, asset_id, number, blank, rotation_degrees,
	content, confidence, language, coalesce(overlay_asset_id::text, '')`

// SourcePageRepository persists domain.SourcePage values in the source_pages
// table.
type SourcePageRepository struct {
	pool *pgxpool.Pool
}

// NewSourcePageRepository builds a source page repository over a connection
// pool.
func NewSourcePageRepository(pool *pgxpool.Pool) *SourcePageRepository {
	return &SourcePageRepository{pool: pool}
}

var _ ports.SourcePageRepository = (*SourcePageRepository)(nil)

// Save inserts a source page or replaces the stored row for its (asset_id,
// number) pair. An empty ID is assigned a new identifier.
func (r *SourcePageRepository) Save(ctx context.Context, page domain.SourcePage) (domain.SourcePage, error) {
	if err := ensureID(&page.ID); err != nil {
		return domain.SourcePage{}, err
	}

	const query = `
insert into source_pages (id, asset_id, number, blank, rotation_degrees, content, confidence, language, overlay_asset_id)
values ($1, $2, $3, $4, $5, $6, $7, $8, nullif($9, '')::uuid)
on conflict (asset_id, number) do update set
    blank = excluded.blank,
    rotation_degrees = excluded.rotation_degrees,
    content = excluded.content,
    confidence = excluded.confidence,
    language = excluded.language,
    overlay_asset_id = excluded.overlay_asset_id
returning ` + sourcePageColumns

	saved, err := scanSourcePage(r.pool.QueryRow(ctx, query,
		string(page.ID),
		string(page.AssetID),
		page.Number,
		page.Blank,
		page.RotationDegrees,
		page.Text,
		page.Confidence,
		page.Language,
		string(page.OverlayAssetID),
	))
	if err != nil {
		return domain.SourcePage{}, fmt.Errorf("postgres: save source page: %w", err)
	}
	return saved, nil
}

// Get returns a single source page by id, or ports.ErrNotFound.
func (r *SourcePageRepository) Get(ctx context.Context, id domain.ID) (domain.SourcePage, error) {
	query := `select ` + sourcePageColumns + ` from source_pages where id = $1`

	page, err := scanSourcePage(r.pool.QueryRow(ctx, query, string(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SourcePage{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.SourcePage{}, fmt.Errorf("postgres: get source page: %w", err)
	}
	return page, nil
}

// ListByAsset returns the pages of an asset ordered by page number.
func (r *SourcePageRepository) ListByAsset(ctx context.Context, assetID domain.ID) ([]domain.SourcePage, error) {
	query := `select ` + sourcePageColumns + `
		from source_pages
		where asset_id = $1
		order by number`

	rows, err := r.pool.Query(ctx, query, string(assetID))
	if err != nil {
		return nil, fmt.Errorf("postgres: list source pages: %w", err)
	}
	defer rows.Close()

	pages := make([]domain.SourcePage, 0)
	for rows.Next() {
		page, err := scanSourcePage(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan source page: %w", err)
		}
		pages = append(pages, page)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list source pages: %w", err)
	}
	return pages, nil
}

// scanSourcePage reads one source_pages row.
func scanSourcePage(row rowScanner) (domain.SourcePage, error) {
	var (
		page      domain.SourcePage
		id        string
		assetID   string
		overlayID string
	)

	if err := row.Scan(
		&id,
		&assetID,
		&page.Number,
		&page.Blank,
		&page.RotationDegrees,
		&page.Text,
		&page.Confidence,
		&page.Language,
		&overlayID,
	); err != nil {
		return domain.SourcePage{}, err
	}

	page.ID = domain.ID(id)
	page.AssetID = domain.ID(assetID)
	page.OverlayAssetID = domain.ID(overlayID)
	return page, nil
}
