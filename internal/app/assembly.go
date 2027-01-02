package app

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// DocumentAssembler produces a derived PDF asset from a document revision: it
// collects the revision's referenced pages (in order) from their source assets
// and merges them into a single PDF. The result is stored as a new asset; the
// originals are never modified.
type DocumentAssembler struct {
	Assets       ports.AssetStore
	AssetRecords ports.AssetRepository
	Pages        ports.SourcePageRepository
	PDF          ports.PDFProcessor
}

// Assemble returns a derived asset holding the merged document PDF.
func (a *DocumentAssembler) Assemble(ctx context.Context, rev domain.DocumentRevision) (domain.Asset, error) {
	if len(rev.PageRefs) == 0 {
		return domain.Asset{}, fmt.Errorf("assemble: revision has no pages")
	}

	// Resolve page refs to (asset, page number, overlay) in document order.
	type located struct {
		assetID domain.ID
		number  int
		overlay domain.ID
	}
	var ordered []located
	for _, ref := range rev.PageRefs {
		page, err := a.Pages.Get(ctx, ref.PageID)
		if err != nil {
			return domain.Asset{}, fmt.Errorf("assemble: page %s: %w", ref.PageID, err)
		}
		ordered = append(ordered, located{page.AssetID, page.Number, page.OverlayAssetID})
	}

	// Group page numbers by asset, preserving first-appearance order.
	var assetOrder []domain.ID
	pagesByAsset := make(map[domain.ID][]int)
	for _, l := range ordered {
		if _, ok := pagesByAsset[l.assetID]; !ok {
			assetOrder = append(assetOrder, l.assetID)
		}
		pagesByAsset[l.assetID] = append(pagesByAsset[l.assetID], l.number)
	}

	// Collect each asset's pages into a per-asset PDF.
	var perAsset [][]byte
	for _, assetID := range assetOrder {
		rc, err := a.Assets.Open(ctx, assetID)
		if err != nil {
			return domain.Asset{}, fmt.Errorf("assemble: open asset %s: %w", assetID, err)
		}
		assetBytes, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return domain.Asset{}, fmt.Errorf("assemble: read asset %s: %w", assetID, err)
		}

		var buf bytes.Buffer
		if err := a.PDF.Collect(ctx, bytes.NewReader(assetBytes), pagesByAsset[assetID], &buf); err != nil {
			return domain.Asset{}, fmt.Errorf("assemble: collect pages: %w", err)
		}
		perAsset = append(perAsset, buf.Bytes())
	}

	// Merge into a single PDF.
	var final []byte
	switch len(perAsset) {
	case 0:
		return domain.Asset{}, fmt.Errorf("assemble: no pages collected")
	case 1:
		final = perAsset[0]
	default:
		sources := make([]io.ReadSeeker, 0, len(perAsset))
		for _, b := range perAsset {
			sources = append(sources, bytes.NewReader(b))
		}
		var buf bytes.Buffer
		if err := a.PDF.Merge(ctx, sources, &buf); err != nil {
			return domain.Asset{}, fmt.Errorf("assemble: merge: %w", err)
		}
		final = buf.Bytes()
	}

	// Stamp the invisible OCR text layers over the assembled pages: the
	// filed document becomes searchable while looking exactly the same.
	// Overlays are best-effort per page (a page that never got one —
	// embedded text, old extraction, blank scan — simply passes through);
	// the stamping itself is a real failure: it means the final PDF could
	// not be processed at all.
	overlays := make(map[int][]byte)
	for i, l := range ordered {
		if l.overlay == "" {
			continue
		}
		rc, err := a.Assets.Open(ctx, l.overlay)
		if err != nil {
			continue
		}
		overlay, err := io.ReadAll(rc)
		rc.Close()
		if err != nil || len(overlay) == 0 {
			continue
		}
		overlays[i+1] = overlay
	}
	if len(overlays) > 0 {
		var buf bytes.Buffer
		if err := a.PDF.OverlayPages(ctx, bytes.NewReader(final), overlays, &buf); err != nil {
			return domain.Asset{}, fmt.Errorf("assemble: overlay text layers: %w", err)
		}
		final = buf.Bytes()
	}

	asset, err := a.Assets.Put(ctx, bytes.NewReader(final))
	if err != nil {
		return domain.Asset{}, fmt.Errorf("assemble: store derived asset: %w", err)
	}
	if a.AssetRecords != nil {
		if _, err := a.AssetRecords.Save(ctx, asset); err != nil {
			return domain.Asset{}, fmt.Errorf("assemble: record derived asset: %w", err)
		}
	}
	return asset, nil
}
