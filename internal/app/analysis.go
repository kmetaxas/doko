package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// AnalysisService drives batch analysis: extract all pages, reconstruct sheets
// and documents, then classify each document. It never files documents; filing
// happens only after the user approves the batch.
type AnalysisService struct {
	Batches         ports.BatchRepository
	Extraction      *ExtractionService
	Reconstruct     *ReconstructionService
	Classification  *ClassificationService
	Entities        ports.EntityRepository
	Documents       ports.DocumentRepository
	Classifications ports.ClassificationRepository
	Indexing        *IndexingService
}

// AnalysisResult summarizes a completed analysis.
type AnalysisResult struct {
	BatchID   domain.ID
	Documents int
	Uncertain []string
}

// AnalyzeBatch transitions a ready batch through analyzing to awaiting-review,
// producing one document proposal per reconstructed document.
//
// If analysis fails partway, the batch is restored to ready_for_analysis (with
// a note) so it can be retried instead of being left stuck in "analyzing".
func (s *AnalysisService) AnalyzeBatch(ctx context.Context, batchID domain.ID) (result AnalysisResult, err error) {
	batch, err := s.Batches.Get(ctx, batchID)
	if err != nil {
		return AnalysisResult{}, fmt.Errorf("analyze: load batch: %w", err)
	}
	if batch.Status != domain.BatchReadyForAnalysis {
		return AnalysisResult{}, fmt.Errorf("analyze: batch is %q, want %q", batch.Status, domain.BatchReadyForAnalysis)
	}

	// A ready_for_analysis batch can only carry documents left behind by a
	// previously failed analysis run: analysis is their only producer, and it
	// never completes while the batch stays in this state. Delete them so a
	// retry rebuilds from scratch instead of stacking duplicates.
	if err := s.discardBatchDocuments(ctx, batchID); err != nil {
		return AnalysisResult{}, fmt.Errorf("analyze: clear documents from previous run: %w", err)
	}

	batch.Status = domain.BatchAnalyzing
	if err := s.Batches.Update(ctx, batch); err != nil {
		return AnalysisResult{}, fmt.Errorf("analyze: mark analyzing: %w", err)
	}

	// On any failure below, put the batch back to ready_for_analysis so the user
	// can retry rather than being stuck, and delete the documents this run
	// created so a retry does not duplicate them.
	defer func() {
		if err != nil {
			_ = s.discardBatchDocuments(ctx, batchID)
			batch.Status = domain.BatchReadyForAnalysis
			batch.Notes = append(batch.Notes, "analysis failed: "+err.Error())
			_ = s.Batches.Update(ctx, batch)
		}
	}()

	assets, err := s.Batches.Assets(ctx, batchID)
	if err != nil {
		return AnalysisResult{}, fmt.Errorf("analyze: list assets: %w", err)
	}

	// Extract every page across all assets, preserving arrival order.
	var pages []domain.SourcePage
	for _, asset := range assets {
		if err := ctx.Err(); err != nil {
			return AnalysisResult{}, err
		}
		assetPages, err := s.Extraction.Extract(ctx, asset.ID)
		if err != nil {
			return AnalysisResult{}, fmt.Errorf("analyze: extract %s: %w", asset.ID, err)
		}
		pages = append(pages, assetPages...)
	}

	recon, err := s.Reconstruct.Reconstruct(ctx, pages)
	if err != nil {
		return AnalysisResult{}, fmt.Errorf("analyze: reconstruct: %w", err)
	}

	entities, err := s.Entities.List(ctx)
	if err != nil {
		return AnalysisResult{}, fmt.Errorf("analyze: list entities: %w", err)
	}

	result = AnalysisResult{BatchID: batchID, Uncertain: recon.Uncertain}
	for _, docSheets := range recon.Documents {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if err := s.analyzeDocument(ctx, batchID, pages, recon.Sheets, docSheets, entities); err != nil {
			return result, err
		}
		result.Documents++
	}

	batch.Status = domain.BatchAwaitingReview
	batch.Notes = recon.Uncertain
	if err := s.Batches.Update(ctx, batch); err != nil {
		return result, fmt.Errorf("analyze: mark awaiting review: %w", err)
	}
	return result, nil
}

// analyzeDocument classifies one reconstructed document and persists it.
func (s *AnalysisService) analyzeDocument(ctx context.Context, batchID domain.ID, pages []domain.SourcePage, sheets []ports.Sheet, docSheets []int, entities []domain.Entity) error {
	text, refs := documentPages(pages, sheets, docSheets)

	docID := domain.NewID()
	outcome, err := s.Classification.Classify(ctx, docID, text, entities)
	if err != nil {
		return fmt.Errorf("classify: %w", err)
	}

	now := time.Now()
	status := domain.DocumentReady
	if outcome.NeedsReview {
		status = domain.DocumentNeedsReview
	}
	// A reconstructed "document" with no non-blank pages has no content to
	// file; route it to review rather than leaving a ready document that can
	// never be assembled.
	if len(refs) == 0 {
		status = domain.DocumentNeedsReview
	}
	doc := domain.Document{
		ID:        docID,
		BatchID:   batchID,
		Status:    status,
		Title:     outcome.Classification.Metadata.Title,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := s.Documents.Create(ctx, doc); err != nil {
		return fmt.Errorf("create document: %w", err)
	}

	rev := domain.DocumentRevision{
		ID:             domain.NewID(),
		DocumentID:     docID,
		RevisionNumber: 1,
		PageRefs:       refs,
		Metadata:       outcome.Classification.Metadata,
		Extra:          outcome.Classification.Extra,
		CreatedAt:      now,
	}
	if _, err := s.Documents.SaveRevision(ctx, rev); err != nil {
		return fmt.Errorf("save revision: %w", err)
	}

	outcome.Classification.DocumentID = docID
	if _, err := s.Classifications.Save(ctx, outcome.Classification); err != nil {
		return fmt.Errorf("save classification: %w", err)
	}

	if s.Indexing != nil {
		if err := s.Indexing.IndexDocument(ctx, docID, refs, pages, outcome.Classification.Metadata); err != nil {
			return fmt.Errorf("index document: %w", err)
		}
	}
	return nil
}

// discardBatchDocuments deletes any documents still attached to the batch,
// cascading to their revisions, classifications, and search chunks. The source
// pages and assets are untouched, so a retry rebuilds everything from them.
func (s *AnalysisService) discardBatchDocuments(ctx context.Context, batchID domain.ID) error {
	docs, err := s.Documents.ListByBatch(ctx, batchID)
	if err != nil {
		return err
	}
	for _, doc := range docs {
		if err := s.Documents.Delete(ctx, doc.ID); err != nil && !errors.Is(err, ports.ErrNotFound) {
			return err
		}
	}
	return nil
}

// documentPages gathers a document's text and page refs in reading order
// (front then back, sheet by sheet), skipping blank pages.
func documentPages(pages []domain.SourcePage, sheets []ports.Sheet, docSheets []int) (string, []domain.PageRef) {
	byNum := make(map[int]domain.SourcePage, len(pages))
	for i, p := range pages {
		byNum[i+1] = p
	}

	var text strings.Builder
	var refs []domain.PageRef
	for _, si := range docSheets {
		if si < 0 || si >= len(sheets) {
			continue
		}
		for _, pnum := range []int{sheets[si].Front, sheets[si].Back} {
			p, ok := byNum[pnum]
			if !ok || p.Blank {
				continue
			}
			fmt.Fprintf(&text, "\n%s", p.Text)
			refs = append(refs, domain.PageRef{PageID: p.ID, Rotation: p.RotationDegrees})
		}
	}
	return text.String(), refs
}
