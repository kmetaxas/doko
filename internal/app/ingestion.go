// Package app contains Doko's application services: the shared orchestration
// logic used by the CLI, REST API, and Web UI alike.
package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// Ingester orchestrates the acquisition of new documents from a monitored
// source. It depends only on ports, never on a concrete connector.
//
// Acquisition is idempotent: a candidate whose acquisition is durably recorded
// (same acquisition key) is never acquired twice, so a retry after a partial
// failure — or a scan racing a completed batch — reuses the stored asset
// instead of duplicating the ingestion. Source completion is performed only
// after the acquisition and its batch attachment are committed.
type Ingester struct {
	Sources      ports.SourceRepository
	Connectors   ports.ConnectorRegistry
	Assets       ports.AssetStore
	AssetRecords ports.AssetRepository
	Ingestions   ports.IngestionRepository
	Batches      ports.BatchRepository
}

// IngestResult summarizes a single source scan.
type IngestResult struct {
	SourceID domain.ID
	Scanned  int
	Ingested int
	// Skipped counts candidates already durably acquired (idempotent retries).
	Skipped int
	// Completed counts successfully executed source completions.
	Completed int
}

// IngestSource scans a source, stores each candidate's bytes as an immutable
// (deduplicated) asset, records the acquisition, and — in scan-batch mode —
// associates each asset with the open collecting batch for later analysis.
func (g *Ingester) IngestSource(ctx context.Context, sourceID domain.ID) (IngestResult, error) {
	src, err := g.Sources.Get(ctx, sourceID)
	if err != nil {
		return IngestResult{}, fmt.Errorf("ingest: load source: %w", err)
	}

	connector, err := g.Connectors.For(ctx, src)
	if err != nil {
		return IngestResult{}, fmt.Errorf("ingest: connector for %q: %w", src.Name, err)
	}

	candidates, err := connector.Scan(ctx, src)
	if err != nil {
		return IngestResult{}, fmt.Errorf("ingest: scan %q: %w", src.Name, err)
	}

	var batchID domain.ID
	if src.ScanBatchMode {
		batchID, err = g.ensureOpenBatch(ctx, src)
		if err != nil {
			return IngestResult{}, err
		}
	}

	result := IngestResult{SourceID: sourceID, Scanned: len(candidates)}
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return result, err
		}

		asset, ing, skipped, err := g.acquire(ctx, connector, src, candidate)
		if err != nil {
			return result, err
		}
		if skipped {
			result.Skipped++
		} else {
			result.Ingested++
		}

		if batchID != "" {
			if err := g.Batches.AddAsset(ctx, batchID, asset.ID, candidate.Path); err != nil {
				return result, fmt.Errorf("ingest: associate %q with batch: %w", candidate.Path, err)
			}
		}

		// Completion runs after the acquisition and batch attachment are
		// durably recorded, so a completion failure can never lose a scan.
		// Skipped candidates with a pending completion are retried here too.
		if !ing.CompletionDone {
			archiveRef, err := connector.Complete(ctx, src, candidate, ing)
			if err != nil {
				return result, fmt.Errorf("ingest: complete %q: %w", candidate.Path, err)
			}
			if err := g.Ingestions.MarkCompletion(ctx, ing.ID, true, archiveRef); err != nil {
				return result, fmt.Errorf("ingest: record completion %q: %w", candidate.Path, err)
			}
			result.Completed++
		}
	}
	return result, nil
}

// acquire stores a candidate's bytes and durably records the acquisition. It
// returns the canonical asset, the recorded ingestion, and whether the
// candidate was skipped as already acquired. A non-nil error aborts the scan;
// already-accomplished candidates are never errors.
func (g *Ingester) acquire(ctx context.Context, connector ports.Connector, src domain.Source, candidate ports.Candidate) (domain.Asset, domain.Ingestion, bool, error) {
	key := connector.AcquisitionKey(src, candidate)
	if key != "" {
		existing, err := g.Ingestions.FindByAcquisitionKey(ctx, src.ID, key)
		if err == nil {
			// The acquisition is already durably recorded. Reuse its asset;
			// the caller still retries a pending completion if needed.
			asset, err := g.resolveAsset(ctx, existing.AssetID)
			if err != nil {
				return domain.Asset{}, domain.Ingestion{}, false, err
			}
			return asset, existing, true, nil
		}
		if !errors.Is(err, ports.ErrNotFound) {
			return domain.Asset{}, domain.Ingestion{}, false, fmt.Errorf("ingest: lookup acquisition %q: %w", candidate.Path, err)
		}
	}

	rc, err := connector.Open(ctx, src, candidate)
	if err != nil {
		return domain.Asset{}, domain.Ingestion{}, false, fmt.Errorf("ingest: open %q: %w", candidate.Path, err)
	}
	defer rc.Close()

	asset, err := g.Assets.Put(ctx, rc)
	if err != nil {
		return domain.Asset{}, domain.Ingestion{}, false, fmt.Errorf("ingest: store %q: %w", candidate.Path, err)
	}

	if g.AssetRecords != nil {
		if _, err := g.AssetRecords.Save(ctx, asset); err != nil {
			return domain.Asset{}, domain.Ingestion{}, false, fmt.Errorf("ingest: record asset %q: %w", candidate.Path, err)
		}
	}

	ing := domain.Ingestion{
		ID:               domain.NewID(),
		SourceID:         src.ID,
		SourcePath:       candidate.Path,
		AssetID:          asset.ID,
		OccurredAt:       time.Now(),
		AcquisitionKey:   key,
		CandidateRef:     candidate.Ref,
		CandidateVersion: candidate.Version,
		CompletionAction: resolvedCompletion(src).Action,
	}
	saved, err := g.Ingestions.Save(ctx, ing)
	if err != nil {
		return domain.Asset{}, domain.Ingestion{}, false, fmt.Errorf("ingest: record %q: %w", candidate.Path, err)
	}
	return asset, saved, false, nil
}

// resolveAsset loads the asset an earlier acquisition stored.
func (g *Ingester) resolveAsset(ctx context.Context, assetID domain.ID) (domain.Asset, error) {
	if g.AssetRecords == nil {
		// Without a metadata store, fall back to the deduplicated bytes in
		// the asset store: the ID is unknown there, so put a placeholder is
		// not possible. The container always wires a store; this branch
		// keeps minimal test setups honest by failing loudly.
		return domain.Asset{}, fmt.Errorf("ingest: asset records unavailable; cannot resolve %s", assetID)
	}
	return g.AssetRecords.Get(ctx, assetID)
}

// resolvedCompletion returns the source's completion policy with defaults.
func resolvedCompletion(src domain.Source) domain.SourceCompletion {
	action := src.Completion.Action
	switch action {
	case domain.CompletionKeep, domain.CompletionArchive, domain.CompletionDelete:
	default:
		// Unset: local sources keep the historical archive behavior; remote
		// sources default to keep (retention is the operator's business).
		if src.Kind == domain.SourceOpenCloud {
			action = domain.CompletionKeep
		} else {
			action = domain.CompletionArchive
		}
	}
	return domain.SourceCompletion{Action: action, ArchivePath: src.Completion.ArchivePath}
}

// ensureOpenBatch returns the id of the batch currently collecting for the
// source, creating one if none exists.
func (g *Ingester) ensureOpenBatch(ctx context.Context, src domain.Source) (domain.ID, error) {
	batch, err := g.Batches.OpenForSource(ctx, src.ID)
	if err == nil {
		return batch.ID, nil
	}
	if !errors.Is(err, ports.ErrNotFound) {
		return "", fmt.Errorf("ingest: open batch for %q: %w", src.Name, err)
	}

	batch, err = g.Batches.Create(ctx, domain.ScanBatch{
		ID:        domain.NewID(),
		SourceID:  src.ID,
		Status:    domain.BatchCollecting,
		CreatedAt: time.Now(),
	})
	if err != nil {
		return "", fmt.Errorf("ingest: create batch for %q: %w", src.Name, err)
	}
	return batch.ID, nil
}
