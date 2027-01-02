package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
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

func TestIngestionAcquisitionKeyDedupAndCompletion(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Ingestions()

	src := saveSource(t, store, "scans")
	assetID := insertAsset(t, store, ctx)

	saved, err := repo.Save(ctx, domain.Ingestion{
		SourceID:         src.ID,
		SourcePath:       "a.pdf",
		AssetID:          assetID,
		AcquisitionKey:   "scans:a.pdf:v1",
		CandidateRef:     "storage$space!opaque",
		CandidateVersion: `"etag-v1"`,
		CompletionAction: domain.CompletionKeep,
	})
	if err != nil {
		t.Fatalf("save keyed ingestion: %v", err)
	}

	// A retried acquisition with the same key is a conflict.
	if _, err := repo.Save(ctx, domain.Ingestion{
		SourceID:       src.ID,
		SourcePath:     "a.pdf",
		AssetID:        assetID,
		AcquisitionKey: "scans:a.pdf:v1",
	}); !errors.Is(err, ports.ErrConflict) {
		t.Fatalf("duplicate acquisition = %v, want ports.ErrConflict", err)
	}

	// Rows without a key (legacy or identity-less sources) are never
	// conflicted by the index.
	for i := 0; i < 2; i++ {
		if _, err := repo.Save(ctx, domain.Ingestion{
			SourceID:   src.ID,
			SourcePath: "a.pdf",
			AssetID:    assetID,
		}); err != nil {
			t.Fatalf("save unkeyed ingestion %d: %v", i, err)
		}
	}

	// Lookup by key.
	found, err := repo.FindByAcquisitionKey(ctx, src.ID, "scans:a.pdf:v1")
	if err != nil {
		t.Fatalf("find by acquisition key: %v", err)
	}
	if found.ID != saved.ID || found.CandidateRef != "storage$space!opaque" || found.CandidateVersion != `"etag-v1"` {
		t.Errorf("found = %+v, want the keyed ingestion with candidate identity", found)
	}
	if _, err := repo.FindByAcquisitionKey(ctx, src.ID, "missing"); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("find missing key = %v, want ports.ErrNotFound", err)
	}
	if _, err := repo.FindByAcquisitionKey(ctx, domain.NewID(), "scans:a.pdf:v1"); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("find key at wrong source = %v, want ports.ErrNotFound", err)
	}
	if _, err := repo.FindByAcquisitionKey(ctx, src.ID, ""); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("find empty key = %v, want ports.ErrNotFound", err)
	}

	// Completion marking.
	if err := repo.MarkCompletion(ctx, saved.ID, true, ""); err != nil {
		t.Fatalf("mark completion: %v", err)
	}
	found, err = repo.FindByAcquisitionKey(ctx, src.ID, "scans:a.pdf:v1")
	if err != nil {
		t.Fatal(err)
	}
	if !found.CompletionDone {
		t.Error("completion not recorded")
	}
	if err := repo.MarkCompletion(ctx, domain.NewID(), true, ""); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("mark completion on unknown id = %v, want ports.ErrNotFound", err)
	}

	// Archive completions record the archive reference.
	archived, err := repo.Save(ctx, domain.Ingestion{
		SourceID:         src.ID,
		SourcePath:       "b.pdf",
		AssetID:          assetID,
		AcquisitionKey:   "scans:b.pdf:v1",
		CompletionAction: domain.CompletionArchive,
	})
	if err != nil {
		t.Fatalf("save archived ingestion: %v", err)
	}
	if err := repo.MarkCompletion(ctx, archived.ID, true, ".processed/b.pdf"); err != nil {
		t.Fatalf("mark archive completion: %v", err)
	}
	found, err = repo.FindByAcquisitionKey(ctx, src.ID, "scans:b.pdf:v1")
	if err != nil {
		t.Fatal(err)
	}
	if !found.CompletionDone || found.ArchiveRef != ".processed/b.pdf" {
		t.Errorf("archived ingestion = %+v, want done with archive ref", found)
	}
}
