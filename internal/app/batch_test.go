package app

import (
	"context"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

func TestBatchServiceFinish(t *testing.T) {
	repo := newFakeBatchRepo()
	batch := domain.ScanBatch{
		ID:        domain.NewID(),
		SourceID:  domain.NewID(),
		Status:    domain.BatchCollecting,
		CreatedAt: time.Now(),
	}
	if _, err := repo.Create(context.Background(), batch); err != nil {
		t.Fatal(err)
	}

	svc := &BatchService{Batches: repo}
	got, err := svc.Finish(context.Background(), batch.ID)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	if got.Status != domain.BatchReadyForAnalysis {
		t.Fatalf("status = %q, want %q", got.Status, domain.BatchReadyForAnalysis)
	}
	if got.FinishedAt == nil {
		t.Fatal("FinishedAt not set")
	}
}

func TestBatchServiceFinishRejectsNonCollecting(t *testing.T) {
	repo := newFakeBatchRepo()
	batch := domain.ScanBatch{
		ID:        domain.NewID(),
		SourceID:  domain.NewID(),
		Status:    domain.BatchApproved,
		CreatedAt: time.Now(),
	}
	if _, err := repo.Create(context.Background(), batch); err != nil {
		t.Fatal(err)
	}

	svc := &BatchService{Batches: repo}
	if _, err := svc.Finish(context.Background(), batch.ID); err == nil {
		t.Fatal("expected error finishing a non-collecting batch")
	}
}

func TestBatchServiceReopen(t *testing.T) {
	repo := newFakeBatchRepo()
	now := time.Now()
	batch := domain.ScanBatch{
		ID:         domain.NewID(),
		SourceID:   domain.NewID(),
		Status:     domain.BatchAwaitingReview,
		FinishedAt: &now,
		CreatedAt:  now,
	}
	if _, err := repo.Create(context.Background(), batch); err != nil {
		t.Fatal(err)
	}

	svc := &BatchService{Batches: repo}
	got, err := svc.Reopen(context.Background(), batch.ID)
	if err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	if got.Status != domain.BatchCollecting {
		t.Fatalf("status = %q, want %q", got.Status, domain.BatchCollecting)
	}
	if got.FinishedAt != nil {
		t.Fatal("FinishedAt should be cleared on reopen")
	}
}
