package app

import (
	"context"
	"fmt"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// FilingService publishes approved documents to their configured destination.
// It renders the routing path deterministically (never trusting the AI to name
// files) and refuses to overwrite existing files. The category-first view is
// maintained through the ViewService when configured.
type FilingService struct {
	Assets ports.AssetStore
	Filer  ports.Filer
	// Views, when set, publishes the category-first view entry after the
	// canonical file. It is optional so simple filing setups and tests can
	// omit it; nil disables the view.
	Views *ViewService
}

// FileRequest is a filing operation for one document.
type FileRequest struct {
	// AssetID is the derived document (e.g. the merged PDF) to publish.
	AssetID domain.ID
	// DocumentID is the stable logical document ID. It seeds {short_id} so
	// distinct documents that share issuer, type, and date get distinct names,
	// while re-filing the same document still collides (and is rejected).
	DocumentID domain.ID
	// RevisionID is the revision the derived asset was assembled from. It is
	// recorded on the document so later view rebuilds use the approved
	// revision.
	RevisionID domain.ID
	// CategoryPath is the document's nested category path (already sanitized
	// per segment), or empty for uncategorized.
	CategoryPath string
	Rule         domain.RoutingRule
	Metadata     domain.Metadata
	Entity       domain.Entity
}

// FilingResult records a completed publication.
type FilingResult struct {
	// Relative is the rendered path relative to the destination root.
	Relative string
	// Destination is the absolute published path.
	Destination string
	// CategoryRelative is the rendered path in the category-first view, when a
	// category view is configured; empty otherwise.
	CategoryRelative string
	// CategoryOutcome is what the category view reconciliation did (created,
	// unchanged, repaired, adopted) or why it could not (conflict,
	// missing-source, failed); empty when no view is configured.
	CategoryOutcome ViewOutcome
	// CategoryError holds the detail behind a conflict, missing source, or
	// failure. A non-empty value never means the canonical publication failed:
	// the document is filed, and `doko views rebuild` repairs the view.
	CategoryError string
}

// File renders the routing path and publishes the asset, then reconciles the
// category-first view when one is configured. Canonical publication and view
// publication are separate: a view problem is reported on the result, never as
// a File error, so the filed document stays authoritative and repairable.
func (s *FilingService) File(ctx context.Context, req FileRequest) (FilingResult, error) {
	rendered, err := req.Rule.Render(req.Metadata, req.Entity, req.DocumentID, req.CategoryPath)
	if err != nil {
		return FilingResult{}, fmt.Errorf("file: render path: %w", err)
	}

	rc, err := s.Assets.Open(ctx, req.AssetID)
	if err != nil {
		return FilingResult{}, fmt.Errorf("file: open asset: %w", err)
	}
	defer rc.Close()

	dest, err := s.Filer.Publish(ctx, rc, req.Rule.DestinationRoot, rendered.Relative)
	if err != nil {
		return FilingResult{}, fmt.Errorf("file: publish: %w", err)
	}

	result := FilingResult{Relative: rendered.Relative, Destination: dest}

	if s.Views != nil && req.Rule.CategoryViewEnabled() {
		ensure, err := s.Views.Ensure(ctx, EnsureRequest{
			DocumentID:    req.DocumentID,
			RevisionID:    req.RevisionID,
			CanonicalPath: dest,
			Rule:          req.Rule,
			Metadata:      req.Metadata,
			Entity:        req.Entity,
			CategoryPath:  req.CategoryPath,
		})
		if err != nil {
			// Infrastructure failure: record it on the result, but the
			// canonical file is published and stays authoritative.
			result.CategoryRelative = ensure.RelPath
			result.CategoryOutcome = ViewOutcomeFailed
			result.CategoryError = err.Error()
			return result, nil
		}
		result.CategoryRelative = ensure.RelPath
		result.CategoryOutcome = ensure.Outcome
		if ensure.Outcome == ViewOutcomeConflict || ensure.Outcome == ViewOutcomeMissing || ensure.Outcome == ViewOutcomeFailed {
			result.CategoryError = ensure.Detail
		}
	}

	return result, nil
}
