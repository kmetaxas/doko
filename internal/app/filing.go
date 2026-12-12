package app

import (
	"context"
	"fmt"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// FilingService publishes approved documents to their configured destination.
// It renders the routing path deterministically (never trusting the AI to name
// files) and refuses to overwrite existing files.
type FilingService struct {
	Assets ports.AssetStore
	Filer  ports.Filer
}

// FileRequest is a filing operation for one document.
type FileRequest struct {
	// AssetID is the derived document (e.g. the merged PDF) to publish.
	AssetID domain.ID
	// DocumentID is the stable logical document ID. It seeds {short_id} so
	// distinct documents that share issuer, type, and date get distinct names,
	// while re-filing the same document still collides (and is rejected).
	DocumentID domain.ID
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
}

// File renders the routing path and publishes the asset.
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

	return FilingResult{Relative: rendered.Relative, Destination: dest}, nil
}
