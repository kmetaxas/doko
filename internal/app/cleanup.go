// Package app contains Doko's application services: the shared orchestration
// logic used by the CLI, REST API, and Web UI alike.
package app

import (
	"context"
	"errors"
	"time"

	"github.com/kmetaxas/doko/internal/ports"
)

// CleanupService enforces retention: it removes archived source files and
// managed originals older than the configured retention window. Filed
// documents are never touched.
type CleanupService struct {
	Assets        ports.AssetStore
	AssetRecords  ports.AssetRepository
	Sources       ports.SourceRepository
	Connectors    ports.ConnectorRegistry
	RetentionDays int
}

// CleanupResult reports what was removed.
type CleanupResult struct {
	ProcessedRemoved int
	AssetsRemoved    int
}

// Cleanup deletes archived sources and managed assets older than the retention
// window. RetentionDays <= 0 disables cleanup.
func (s *CleanupService) Cleanup(ctx context.Context) (CleanupResult, error) {
	var result CleanupResult
	if s.RetentionDays <= 0 {
		return result, nil
	}
	before := time.Now().AddDate(0, 0, -s.RetentionDays)

	if s.Connectors != nil && s.Sources != nil {
		sources, err := s.Sources.List(ctx)
		if err != nil {
			return result, err
		}
		for _, src := range sources {
			connector, err := s.Connectors.For(ctx, src)
			if err != nil {
				// An unconfigurable source must not block cleanup of the
				// rest; its files simply stay.
				continue
			}
			removed, err := connector.PruneArchived(ctx, src, before)
			if err != nil {
				return result, err
			}
			result.ProcessedRemoved += removed
		}
	}

	assets, err := s.AssetRecords.DeletableOlderThan(ctx, before)
	if err != nil {
		return result, err
	}
	for _, asset := range assets {
		if err := s.Assets.Delete(ctx, asset.ID); err != nil && !errors.Is(err, ports.ErrNotFound) {
			return result, err
		}
		if err := s.AssetRecords.Delete(ctx, asset.ID); err != nil && !errors.Is(err, ports.ErrNotFound) {
			return result, err
		}
		result.AssetsRemoved++
	}
	return result, nil
}
