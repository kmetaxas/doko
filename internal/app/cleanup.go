package app

import (
	"context"
	"errors"
	"time"

	"github.com/kmetaxas/doko/internal/ports"
)

// CleanupService enforces retention: it removes processed source files and
// managed originals older than the configured retention window, leaving only
// filed documents.
type CleanupService struct {
	Assets        ports.AssetStore
	AssetRecords  ports.AssetRepository
	Sources       ports.SourceRepository
	Archiver      ports.CandidateArchiver
	RetentionDays int
}

// CleanupResult reports what was removed.
type CleanupResult struct {
	ProcessedRemoved int
	AssetsRemoved    int
}

// Cleanup deletes processed sources and managed assets older than the
// retention window. RetentionDays <= 0 disables cleanup.
func (s *CleanupService) Cleanup(ctx context.Context) (CleanupResult, error) {
	var result CleanupResult
	if s.RetentionDays <= 0 {
		return result, nil
	}
	before := time.Now().AddDate(0, 0, -s.RetentionDays)

	if s.Archiver != nil && s.Sources != nil {
		sources, err := s.Sources.List(ctx)
		if err != nil {
			return result, err
		}
		for _, src := range sources {
			removed, err := s.Archiver.PruneProcessed(ctx, src, before)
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
