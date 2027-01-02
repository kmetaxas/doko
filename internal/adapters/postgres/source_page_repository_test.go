package postgres

import (
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
)

func TestSourcePageSaveListByAsset(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Pages()

	assetID := insertAsset(t, store, ctx)

	// Insert out of order; ListByAsset must order by page number.
	second, err := repo.Save(ctx, domain.SourcePage{
		AssetID:         assetID,
		Number:          2,
		Blank:           true,
		RotationDegrees: 90,
		Text:            "page two text",
		Confidence:      0.87,
		Language:        "de",
	})
	if err != nil {
		t.Fatalf("save page two: %v", err)
	}
	if second.ID == "" {
		t.Fatal("saved page has no id")
	}

	first, err := repo.Save(ctx, domain.SourcePage{
		AssetID:         assetID,
		Number:          1,
		RotationDegrees: 180,
		Text:            "page one text",
		Confidence:      0.95,
		Language:        "en",
	})
	if err != nil {
		t.Fatalf("save page one: %v", err)
	}

	pages, err := repo.ListByAsset(ctx, assetID)
	if err != nil {
		t.Fatalf("list pages: %v", err)
	}
	if len(pages) != 2 {
		t.Fatalf("list returned %d pages, want 2", len(pages))
	}
	if pages[0].ID != first.ID || pages[1].ID != second.ID {
		t.Errorf("list order = [%d %d], want [1 2]", pages[0].Number, pages[1].Number)
	}
	if pages[0].Text != "page one text" || pages[0].Language != "en" {
		t.Errorf("page one = %+v, want text and language round-tripped", pages[0])
	}
	if pages[0].Confidence != 0.95 {
		t.Errorf("confidence = %v, want 0.95", pages[0].Confidence)
	}
	if pages[0].RotationDegrees != 180 {
		t.Errorf("rotation = %d, want 180", pages[0].RotationDegrees)
	}
	if !pages[1].Blank || pages[1].Text != "page two text" || pages[1].Language != "de" {
		t.Errorf("page two = %+v, want blank/text/language round-tripped", pages[1])
	}
	if pages[1].Confidence != 0.87 {
		t.Errorf("page two confidence = %v, want 0.87", pages[1].Confidence)
	}
}

func TestSourcePageSaveUpsertsByAssetAndNumber(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Pages()

	assetID := insertAsset(t, store, ctx)

	created, err := repo.Save(ctx, domain.SourcePage{
		AssetID:    assetID,
		Number:     1,
		Text:       "initial text",
		Confidence: 0.5,
		Language:   "en",
	})
	if err != nil {
		t.Fatalf("save page: %v", err)
	}

	// Re-saving the same (asset, number) must update in place, not insert a
	// new row.
	updated, err := repo.Save(ctx, domain.SourcePage{
		AssetID:    assetID,
		Number:     1,
		Text:       "corrected text",
		Confidence: 0.99,
		Language:   "fr",
	})
	if err != nil {
		t.Fatalf("save page again: %v", err)
	}
	if updated.ID != created.ID {
		t.Errorf("upsert changed the id: %q -> %q", created.ID, updated.ID)
	}

	pages, err := repo.ListByAsset(ctx, assetID)
	if err != nil {
		t.Fatalf("list pages: %v", err)
	}
	if len(pages) != 1 {
		t.Fatalf("upsert inserted a duplicate: %d pages, want 1", len(pages))
	}
	if pages[0].Text != "corrected text" || pages[0].Confidence != 0.99 || pages[0].Language != "fr" {
		t.Errorf("page after upsert = %+v, want corrected text/confidence/language", pages[0])
	}
}

func TestSourcePageListByAssetEmpty(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()

	pages, err := store.Pages().ListByAsset(ctx, domain.NewID())
	if err != nil {
		t.Fatalf("list pages for unknown asset: %v", err)
	}
	if len(pages) != 0 {
		t.Errorf("list for unknown asset returned %d rows, want 0", len(pages))
	}
}

func TestSourcePageOverlayAssetIDRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	store := testStore(t)
	ctx := t.Context()
	repo := store.Pages()

	assetID := insertAsset(t, store, ctx)

	saved, err := repo.Save(ctx, domain.SourcePage{
		AssetID:        assetID,
		Number:         1,
		Text:           "page one",
		OverlayAssetID: domain.NewID(),
	})
	if err != nil {
		t.Fatalf("save with overlay: %v", err)
	}
	got, err := repo.Get(ctx, saved.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.OverlayAssetID != saved.OverlayAssetID {
		t.Errorf("overlay id = %q, want %q", got.OverlayAssetID, saved.OverlayAssetID)
	}

	// Upserting without an overlay clears the reference.
	if _, err := repo.Save(ctx, domain.SourcePage{
		AssetID: assetID,
		Number:  1,
		Text:    "page one re-extracted",
	}); err != nil {
		t.Fatalf("upsert without overlay: %v", err)
	}
	got, err = repo.Get(ctx, saved.ID)
	if err != nil {
		t.Fatalf("get after upsert: %v", err)
	}
	if got.OverlayAssetID != "" {
		t.Errorf("overlay id after upsert = %q, want cleared", got.OverlayAssetID)
	}
}
