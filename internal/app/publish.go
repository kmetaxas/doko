package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// PublishService files the approved documents of a batch: for each ready
// document it assembles the merged PDF and publishes it to the configured
// destination. Documents that still need review are skipped, never filed.
//
// A filing failure for one document never stops the others: publication is
// per-document, journaled, and retryable, so a partially failed batch is
// recovered by running publish again.
type PublishService struct {
	Batches    ports.BatchRepository
	Documents  ports.DocumentRepository
	Entities   ports.EntityRepository
	Assembler  *DocumentAssembler
	Filing     *FilingService
	Categories *CategoryService
}

// PublishResult summarizes a batch publication.
type PublishResult struct {
	BatchID domain.ID
	Filed   int
	Skipped int
	// SkippedNoOwner counts documents skipped because no owner (entity) is
	// assigned. These are the most common skip and worth surfacing to the user
	// as a distinct, actionable reason.
	SkippedNoOwner int
	// SkippedNoPages counts documents skipped because their revision has no
	// pages (a reconstruction artifact), so no PDF can be assembled.
	SkippedNoPages int
	// ViewIssues counts documents whose canonical publication succeeded but
	// whose category view entry did not (conflict, missing source, or
	// failure). They are filed and repaired with `doko views rebuild`.
	ViewIssues int
	// Failed counts documents whose filing errored; their operations remain
	// active and a publish retry recovers them.
	Failed int
	// Conflicts counts documents whose destination already had a foreign
	// file; they need operator attention before a retry.
	Conflicts int
}

// ApproveAndPublish approves the batch (if not already) and files its ready
// documents. It is safe to call again on an already-approved batch: already
// filed documents are skipped and any remaining ready documents are filed.
func (s *PublishService) ApproveAndPublish(ctx context.Context, batchID domain.ID) (PublishResult, error) {
	batch, err := s.Batches.Get(ctx, batchID)
	if err != nil {
		return PublishResult{}, fmt.Errorf("publish: load batch: %w", err)
	}
	switch batch.Status {
	case domain.BatchAwaitingReview:
		batch.Status = domain.BatchApproved
		if err := s.Batches.Update(ctx, batch); err != nil {
			return PublishResult{}, fmt.Errorf("publish: approve: %w", err)
		}
	case domain.BatchApproved:
		// already approved; filing any remaining ready documents is fine
	default:
		return PublishResult{}, fmt.Errorf("publish: batch is %q, want %q", batch.Status, domain.BatchAwaitingReview)
	}
	return s.PublishBatch(ctx, batchID)
}

// PublishBatch files every ready document in an approved batch. When no
// unfiled documents remain, it marks the batch filed (terminal).
func (s *PublishService) PublishBatch(ctx context.Context, batchID domain.ID) (PublishResult, error) {
	batch, err := s.Batches.Get(ctx, batchID)
	if err != nil {
		return PublishResult{}, fmt.Errorf("publish: load batch: %w", err)
	}
	if batch.Status != domain.BatchApproved {
		return PublishResult{}, fmt.Errorf("publish: batch is %q, want %q", batch.Status, domain.BatchApproved)
	}

	docs, err := s.Documents.ListByBatch(ctx, batchID)
	if err != nil {
		return PublishResult{}, fmt.Errorf("publish: list documents: %w", err)
	}

	result := PublishResult{BatchID: batchID}
	pending := 0
	for _, doc := range docs {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		switch doc.Status {
		case domain.DocumentReady:
			if s.publishDocument(ctx, doc, &result) {
				pending++
			}
		case domain.DocumentNeedsReview:
			result.Skipped++
			pending++
		case domain.DocumentFiled:
			// already filed; nothing to do
		default:
			result.Skipped++
		}
	}

	if pending == 0 {
		batch.Status = domain.BatchFiled
		if err := s.Batches.Update(ctx, batch); err != nil {
			return result, fmt.Errorf("publish: mark batch filed: %w", err)
		}
	}
	return result, nil
}

// publishDocument assembles and files one ready document, recording the
// outcome on the result. It reports whether the document remains unfiled.
// A filing error is recorded, never fatal to the batch: the operation
// journal keeps the attempt recoverable.
func (s *PublishService) publishDocument(ctx context.Context, doc domain.Document, result *PublishResult) bool {
	rev, err := s.Documents.LatestRevision(ctx, doc.ID)
	if err != nil {
		result.Failed++
		slog.Error("file document failed", "document_id", doc.ID, "error", fmt.Errorf("load revision: %w", err))
		return true
	}

	// A document with no pages (a reconstruction artifact) cannot be
	// assembled into a PDF. Skip it rather than abort the whole batch.
	if len(rev.PageRefs) == 0 {
		result.Skipped++
		result.SkippedNoPages++
		return true
	}

	entity, err := s.Entities.Get(ctx, rev.Metadata.EntityID)
	if err != nil || entity.Name == "" {
		// Unknown ownership must never be filed silently.
		result.Skipped++
		result.SkippedNoOwner++
		return true
	}

	asset, err := s.Assembler.Assemble(ctx, rev)
	if err != nil {
		result.Failed++
		slog.Error("file document failed", "document_id", doc.ID, "error", err)
		return true
	}

	categoryPath := ""
	if rev.Metadata.CategoryID != "" && s.Categories != nil {
		if p, err := s.Categories.Path(ctx, rev.Metadata.CategoryID); err == nil {
			categoryPath = p
		}
	}

	filingResult, err := s.Filing.File(ctx, FileRequest{
		AssetID:      asset.ID,
		AssetSHA256:  asset.SHA256,
		AssetSize:    asset.Size,
		DocumentID:   doc.ID,
		RevisionID:   rev.ID,
		CategoryPath: categoryPath,
		Metadata:     rev.Metadata,
		Entity:       entity,
	})
	if err != nil {
		if errors.Is(err, ports.ErrAlreadyExists) {
			result.Conflicts++
			slog.Error("file document: destination conflict", "document_id", doc.ID, "error", err)
			return true
		}
		result.Failed++
		slog.Error("file document failed", "document_id", doc.ID, "error", err)
		return true
	}

	result.Filed++
	if filingResult.CategoryError != "" {
		result.ViewIssues++
	}
	return false
}
