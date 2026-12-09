package postgres

import (
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

func TestIngestionSaveList(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Ingestions()

	src := saveSource(t, store, "scans")
	other := saveSource(t, store, "archive")
	assetID := insertAsset(t, store, ctx)

	base := time.Date(2024, 5, 1, 9, 0, 0, 0, time.UTC)
	first, err := repo.Save(ctx, domain.Ingestion{
		SourceID:   src.ID,
		SourcePath: "2024/may/a.pdf",
		AssetID:    assetID,
		OccurredAt: base,
	})
	if err != nil {
		t.Fatalf("save first ingestion: %v", err)
	}
	if first.ID == "" {
		t.Fatal("saved ingestion has no id")
	}

	// The same asset may be ingested again from another path.
	second, err := repo.Save(ctx, domain.Ingestion{
		SourceID:   src.ID,
		SourcePath: "2024/may/b.pdf",
		AssetID:    assetID,
		OccurredAt: base.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("save second ingestion: %v", err)
	}

	if _, err := repo.Save(ctx, domain.Ingestion{
		SourceID:   other.ID,
		SourcePath: "unrelated.pdf",
		AssetID:    assetID,
	}); err != nil {
		t.Fatalf("save ingestion for other source: %v", err)
	}

	list, err := repo.List(ctx, src.ID)
	if err != nil {
		t.Fatalf("list ingestions: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list returned %d ingestions, want 2", len(list))
	}
	if list[0].ID != first.ID || list[1].ID != second.ID {
		t.Errorf("list order = [%q %q], want [%q %q]", list[0].ID, list[1].ID, first.ID, second.ID)
	}
	if list[0].SourcePath != "2024/may/a.pdf" {
		t.Errorf("source path = %q, want %q", list[0].SourcePath, "2024/may/a.pdf")
	}
	if list[0].SourceID != src.ID {
		t.Errorf("source id = %q, want %q", list[0].SourceID, src.ID)
	}
	if list[0].AssetID != assetID {
		t.Errorf("asset id = %q, want %q", list[0].AssetID, assetID)
	}
	if !list[1].OccurredAt.Equal(base.Add(time.Minute)) {
		t.Errorf("occurred at = %v, want %v", list[1].OccurredAt, base.Add(time.Minute))
	}

	empty, err := repo.List(ctx, domain.NewID())
	if err != nil {
		t.Fatalf("list ingestions for unknown source: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("list for unknown source returned %d rows, want 0", len(empty))
	}
}

func TestIngestionSaveDefaultsOccurredAt(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()

	src := saveSource(t, store, "scans")
	assetID := insertAsset(t, store, ctx)

	saved, err := store.Ingestions().Save(ctx, domain.Ingestion{
		SourceID:   src.ID,
		SourcePath: "a.pdf",
		AssetID:    assetID,
	})
	if err != nil {
		t.Fatalf("save ingestion: %v", err)
	}
	if saved.OccurredAt.IsZero() {
		t.Error("occurred_at was not defaulted")
	}
}
