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
// source. It depends only on ports, never on a concrete adapter.
type Ingester struct {
	Sources      ports.SourceRepository
	Scanner      ports.SourceScanner
	Opener       ports.CandidateOpener
	Archiver     ports.CandidateArchiver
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
}

// IngestSource scans a source, stores each candidate's bytes as an immutable
// (deduplicated) asset, records the ingestion, and — in scan-batch mode —
// associates each asset with the open collecting batch for later analysis.
func (g *Ingester) IngestSource(ctx context.Context, sourceID domain.ID) (IngestResult, error) {
	src, err := g.Sources.Get(ctx, sourceID)
	if err != nil {
		return IngestResult{}, fmt.Errorf("ingest: load source: %w", err)
	}

	candidates, err := g.Scanner.Scan(ctx, src)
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
		asset, err := g.ingestCandidate(ctx, src, candidate)
		if err != nil {
			return result, err
		}
		if batchID != "" {
			if err := g.Batches.AddAsset(ctx, batchID, asset.ID, candidate.Path); err != nil {
				return result, fmt.Errorf("ingest: associate %q with batch: %w", candidate.Path, err)
			}
		}
		if g.Archiver != nil {
			if err := g.Archiver.Archive(ctx, src, candidate.Path); err != nil {
				return result, fmt.Errorf("ingest: archive %q: %w", candidate.Path, err)
			}
		}
		result.Ingested++
	}
	return result, nil
}

// ingestCandidate opens a candidate, stores its bytes and metadata, and records
// the occurrence. It returns the canonical asset.
func (g *Ingester) ingestCandidate(ctx context.Context, src domain.Source, candidate ports.Candidate) (domain.Asset, error) {
	rc, err := g.Opener.Open(ctx, src, candidate.Path)
	if err != nil {
		return domain.Asset{}, fmt.Errorf("ingest: open %q: %w", candidate.Path, err)
	}
	defer rc.Close()

	asset, err := g.Assets.Put(ctx, rc)
	if err != nil {
		return domain.Asset{}, fmt.Errorf("ingest: store %q: %w", candidate.Path, err)
	}

	if g.AssetRecords != nil {
		if _, err := g.AssetRecords.Save(ctx, asset); err != nil {
			return domain.Asset{}, fmt.Errorf("ingest: record asset %q: %w", candidate.Path, err)
		}
	}

	ing := domain.Ingestion{
		ID:         domain.NewID(),
		SourceID:   src.ID,
		SourcePath: candidate.Path,
		AssetID:    asset.ID,
		OccurredAt: time.Now(),
	}
	if _, err := g.Ingestions.Save(ctx, ing); err != nil {
		return domain.Asset{}, fmt.Errorf("ingest: record %q: %w", candidate.Path, err)
	}
	return asset, nil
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
