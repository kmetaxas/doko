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

// AssetRepository persists asset metadata. The bytes themselves live on the
// filesystem via the filestore; this table holds the queryable record.
type AssetRepository struct {
	pool *pgxpool.Pool
}

// NewAssetRepository builds an asset repository over a connection pool.
func NewAssetRepository(pool *pgxpool.Pool) *AssetRepository {
	return &AssetRepository{pool: pool}
}

var _ ports.AssetRepository = (*AssetRepository)(nil)

const assetColumns = `id, sha256, size, mime_type, path, created_at`

// Save inserts the asset, or returns the existing record with the same SHA-256.
func (r *AssetRepository) Save(ctx context.Context, asset domain.Asset) (domain.Asset, error) {
	if err := ensureID(&asset.ID); err != nil {
		return domain.Asset{}, err
	}
	if asset.CreatedAt.IsZero() {
		asset.CreatedAt = time.Now().UTC()
	}

	const insert = `
insert into assets (id, sha256, size, mime_type, path, created_at)
values ($1, $2, $3, $4, $5, $6)
on conflict (sha256) do nothing
returning ` + assetColumns

	row := r.pool.QueryRow(ctx, insert,
		string(asset.ID), asset.SHA256, asset.Size, asset.MIMEType, asset.Path, asset.CreatedAt)
	if saved, err := scanAsset(row); err == nil {
		return saved, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Asset{}, fmt.Errorf("postgres: save asset: %w", err)
	}

	// Conflict on sha256: fetch the existing record.
	return r.GetBySHA256(ctx, asset.SHA256)
}

// Get returns the asset with the given id, or ports.ErrNotFound.
func (r *AssetRepository) Get(ctx context.Context, id domain.ID) (domain.Asset, error) {
	row := r.pool.QueryRow(ctx, `select `+assetColumns+` from assets where id = $1`, string(id))
	asset, err := scanAsset(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Asset{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.Asset{}, fmt.Errorf("postgres: get asset: %w", err)
	}
	return asset, nil
}

// GetBySHA256 returns the asset with the given checksum, or ports.ErrNotFound.
func (r *AssetRepository) GetBySHA256(ctx context.Context, sha256 string) (domain.Asset, error) {
	row := r.pool.QueryRow(ctx, `select `+assetColumns+` from assets where sha256 = $1`, sha256)
	asset, err := scanAsset(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Asset{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.Asset{}, fmt.Errorf("postgres: get asset by sha256: %w", err)
	}
	return asset, nil
}

func scanAsset(row rowScanner) (domain.Asset, error) {
	var (
		asset    domain.Asset
		id       string
		sha256   string
		mimeType string
	)
	if err := row.Scan(&id, &sha256, &asset.Size, &mimeType, &asset.Path, &asset.CreatedAt); err != nil {
		return domain.Asset{}, err
	}
	asset.ID = domain.ID(id)
	asset.SHA256 = sha256
	asset.MIMEType = mimeType
	return asset, nil
}
