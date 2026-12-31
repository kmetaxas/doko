package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

func TestBatchCreateGetOpen(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Batches()

	src := saveSource(t, store, "scans")

	created, err := repo.Create(ctx, domain.ScanBatch{SourceID: src.ID})
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	if created.ID == "" {
		t.Fatal("created batch has no id")
	}
	if created.Status != domain.BatchCollecting {
		t.Errorf("status = %q, want %q", created.Status, domain.BatchCollecting)
	}
	if created.CreatedAt.IsZero() {
		t.Error("created_at was not defaulted")
	}
	if created.FinishedAt != nil {
		t.Errorf("finished_at = %v, want nil", created.FinishedAt)
	}

	got, err := repo.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get batch: %v", err)
	}
	if got.ID != created.ID || got.SourceID != created.SourceID {
		t.Errorf("get batch = %+v, want id %q of source %q", got, created.ID, created.SourceID)
	}
	if got.Status != created.Status {
		t.Errorf("status = %q, want %q", got.Status, created.Status)
	}
	if !got.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("created_at = %v, want %v", got.CreatedAt, created.CreatedAt)
	}
	if got.FinishedAt != nil {
		t.Errorf("finished_at = %v, want nil", got.FinishedAt)
	}

	open, err := repo.OpenForSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("open batch for source: %v", err)
	}
	if open.ID != created.ID {
		t.Errorf("open batch = %q, want %q", open.ID, created.ID)
	}
}

func TestBatchOneCollectingPerSource(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Batches()

	src := saveSource(t, store, "scans")
	first := saveBatch(t, store, src.ID)

	if _, err := repo.Create(ctx, domain.ScanBatch{SourceID: src.ID}); !errors.Is(err, ErrOpenBatchExists) {
		t.Fatalf("creating a second collecting batch: err = %v, want ErrOpenBatchExists", err)
	}

	// A non-collecting batch does not occupy the slot.
	other, err := repo.Create(ctx, domain.ScanBatch{SourceID: src.ID, Status: domain.BatchReadyForAnalysis})
	if err != nil {
		t.Fatalf("create non-collecting batch: %v", err)
	}
	if other.ID == first.ID {
		t.Fatalf("repository reused the collecting batch id %q", other.ID)
	}
	if open, err := repo.OpenForSource(ctx, src.ID); err != nil {
		t.Fatalf("open batch for source: %v", err)
	} else if open.ID != first.ID {
		t.Fatalf("open batch = %q, want the collecting batch %q", open.ID, first.ID)
	}

	// Finishing the collecting batch releases the slot.
	finishedAt := time.Now().UTC().Truncate(time.Microsecond)
	first.Status = domain.BatchReadyForAnalysis
	first.FinishedAt = &finishedAt
	if err := repo.Update(ctx, first); err != nil {
		t.Fatalf("update batch: %v", err)
	}
	if _, err := repo.OpenForSource(ctx, src.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("open batch after finish: err = %v, want ports.ErrNotFound", err)
	}

	reopened, err := repo.Create(ctx, domain.ScanBatch{SourceID: src.ID})
	if err != nil {
		t.Fatalf("create collecting batch after finishing the previous one: %v", err)
	}
	if reopened.Status != domain.BatchCollecting {
		t.Errorf("reopened status = %q, want %q", reopened.Status, domain.BatchCollecting)
	}
}

func TestBatchUpdatePersistsTransition(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Batches()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)

	finishedAt := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)
	batch.Status = domain.BatchApproved
	batch.FinishedAt = &finishedAt
	if err := repo.Update(ctx, batch); err != nil {
		t.Fatalf("update batch: %v", err)
	}

	got, err := repo.Get(ctx, batch.ID)
	if err != nil {
		t.Fatalf("get batch: %v", err)
	}
	if got.Status != domain.BatchApproved {
		t.Errorf("status = %q, want %q", got.Status, domain.BatchApproved)
	}
	if got.FinishedAt == nil || !got.FinishedAt.Equal(finishedAt) {
		t.Errorf("finished_at = %v, want %v", got.FinishedAt, finishedAt)
	}

	// Clearing the timestamp must also persist.
	batch.FinishedAt = nil
	batch.Status = domain.BatchAnalyzing
	if err := repo.Update(ctx, batch); err != nil {
		t.Fatalf("update batch again: %v", err)
	}
	got, err = repo.Get(ctx, batch.ID)
	if err != nil {
		t.Fatalf("get batch again: %v", err)
	}
	if got.FinishedAt != nil {
		t.Errorf("finished_at = %v, want nil", got.FinishedAt)
	}
	if got.Status != domain.BatchAnalyzing {
		t.Errorf("status = %q, want %q", got.Status, domain.BatchAnalyzing)
	}
}

func TestBatchNotFound(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Batches()

	if _, err := repo.Get(ctx, domain.NewID()); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("get missing batch: err = %v, want ports.ErrNotFound", err)
	}
	if _, err := repo.OpenForSource(ctx, domain.NewID()); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("open missing batch: err = %v, want ports.ErrNotFound", err)
	}
	if err := repo.Update(ctx, domain.ScanBatch{ID: domain.NewID(), Status: domain.BatchAnalyzing}); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("update missing batch: err = %v, want ports.ErrNotFound", err)
	}
}

func TestBatchAddAssetAndAssets(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Batches()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)

	asset, err := store.Assets().Save(ctx, domain.Asset{
		SHA256:   "abc123",
		Size:     42,
		MIMEType: "application/pdf",
		Path:     "/data/objects/abc123",
	})
	if err != nil {
		t.Fatalf("save asset: %v", err)
	}

	if err := repo.AddAsset(ctx, batch.ID, asset.ID, "scans/2026/invoice.pdf"); err != nil {
		t.Fatalf("add asset: %v", err)
	}
	// Adding the same asset again is idempotent and keeps the first name.
	if err := repo.AddAsset(ctx, batch.ID, asset.ID, "renamed.pdf"); err != nil {
		t.Fatalf("add asset again: %v", err)
	}

	assets, err := repo.Assets(ctx, batch.ID)
	if err != nil {
		t.Fatalf("list assets: %v", err)
	}
	if len(assets) != 1 {
		t.Fatalf("assets = %d, want 1", len(assets))
	}
	if assets[0].ID != asset.ID || assets[0].SHA256 != "abc123" || assets[0].Size != 42 {
		t.Fatalf("asset = %+v, want id %q sha256 %q", assets[0], asset.ID, "abc123")
	}

	names, err := repo.FileNames(ctx, batch.ID)
	if err != nil {
		t.Fatalf("file names: %v", err)
	}
	if len(names) != 1 || names[0] != "scans/2026/invoice.pdf" {
		t.Fatalf("file names = %v, want [scans/2026/invoice.pdf]", names)
	}
}
