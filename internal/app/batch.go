package app

import (
	"context"
	"fmt"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// BatchService manages the scan-batch lifecycle. It is the application-level
// authority for transitions such as finishing a batch, which moves it from
// Collecting to ReadyForAnalysis.
type BatchService struct {
	Batches ports.BatchRepository
}

// Finish marks a collecting batch as complete and ready for analysis. No
// timeout closes a batch automatically: this is always an explicit user action.
func (s *BatchService) Finish(ctx context.Context, batchID domain.ID) (domain.ScanBatch, error) {
	batch, err := s.Batches.Get(ctx, batchID)
	if err != nil {
		return domain.ScanBatch{}, fmt.Errorf("batch: load: %w", err)
	}
	if batch.Status != domain.BatchCollecting {
		return domain.ScanBatch{}, fmt.Errorf("batch: cannot finish a batch in status %q", batch.Status)
	}

	now := time.Now()
	batch.Status = domain.BatchReadyForAnalysis
	batch.FinishedAt = &now

	if err := s.Batches.Update(ctx, batch); err != nil {
		return domain.ScanBatch{}, fmt.Errorf("batch: finish: %w", err)
	}
	return batch, nil
}

// Reopen invalidates a prior proposal and returns the batch to collecting so
// additional scans can be added. It must not silently alter a batch under
// review without an explicit user intent.
func (s *BatchService) Reopen(ctx context.Context, batchID domain.ID) (domain.ScanBatch, error) {
	batch, err := s.Batches.Get(ctx, batchID)
	if err != nil {
		return domain.ScanBatch{}, fmt.Errorf("batch: load: %w", err)
	}

	batch.Status = domain.BatchCollecting
	batch.FinishedAt = nil

	if err := s.Batches.Update(ctx, batch); err != nil {
		return domain.ScanBatch{}, fmt.Errorf("batch: reopen: %w", err)
	}
	return batch, nil
}

// Approve marks a reviewed batch as approved, after which its ready documents
// may be filed (see PublishService).
func (s *BatchService) Approve(ctx context.Context, batchID domain.ID) (domain.ScanBatch, error) {
	batch, err := s.Batches.Get(ctx, batchID)
	if err != nil {
		return domain.ScanBatch{}, fmt.Errorf("batch: load: %w", err)
	}
	if batch.Status != domain.BatchAwaitingReview {
		return domain.ScanBatch{}, fmt.Errorf("batch: cannot approve a batch in status %q", batch.Status)
	}

	batch.Status = domain.BatchApproved
	if err := s.Batches.Update(ctx, batch); err != nil {
		return domain.ScanBatch{}, fmt.Errorf("batch: approve: %w", err)
	}
	return batch, nil
}
