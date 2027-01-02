package app

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

type fakeAssetRepo struct {
	deletable []domain.Asset
	deleted   []domain.ID
}

func (f *fakeAssetRepo) Save(ctx context.Context, a domain.Asset) (domain.Asset, error) {
	return a, nil
}
func (f *fakeAssetRepo) Get(ctx context.Context, id domain.ID) (domain.Asset, error) {
	return domain.Asset{}, ports.ErrNotFound
}
func (f *fakeAssetRepo) GetBySHA256(ctx context.Context, sha string) (domain.Asset, error) {
	return domain.Asset{}, ports.ErrNotFound
}
func (f *fakeAssetRepo) DeletableOlderThan(ctx context.Context, before time.Time) ([]domain.Asset, error) {
	return f.deletable, nil
}
func (f *fakeAssetRepo) Delete(ctx context.Context, id domain.ID) error {
	f.deleted = append(f.deleted, id)
	return nil
}

// pruningConnector counts pruned archive entries like a real connector.
type pruningConnector struct {
	fakeConnector
	pruned int
}

func (f *pruningConnector) PruneArchived(ctx context.Context, src domain.Source, olderThan time.Time) (int, error) {
	return f.pruned, nil
}

func TestCleanupDisabled(t *testing.T) {
	svc := &CleanupService{RetentionDays: 0}
	result, err := svc.Cleanup(context.Background())
	if err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if result.AssetsRemoved != 0 || result.ProcessedRemoved != 0 {
		t.Fatalf("result = %+v, want zero (disabled)", result)
	}
}

func TestCleanupRemovesAssetsAndProcessed(t *testing.T) {
	assets := newFakeAssetStore()
	assetA, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("asset-a")))
	assetB, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("asset-b")))

	repo := &fakeAssetRepo{deletable: []domain.Asset{assetA, assetB}}
	connector := &pruningConnector{pruned: 3}
	sources := newFakeSourceRepo(domain.Source{ID: domain.NewID(), Name: "scanner", Path: "/tmp/x", Kind: domain.SourceLocalFS})

	svc := &CleanupService{
		Assets:        assets,
		AssetRecords:  repo,
		Sources:       sources,
		Connectors:    &fakeRegistry{connector: connector},
		RetentionDays: 5,
	}

	result, err := svc.Cleanup(context.Background())
	if err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if result.AssetsRemoved != 2 || result.ProcessedRemoved != 3 {
		t.Fatalf("result = %+v, want assets=2 processed=3", result)
	}
	if len(repo.deleted) != 2 {
		t.Fatalf("deleted = %d, want 2", len(repo.deleted))
	}
}
