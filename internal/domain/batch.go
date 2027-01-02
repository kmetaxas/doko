package domain

import "time"

// BatchStatus is the lifecycle position of a scan batch.
type BatchStatus string

const (
	// BatchCollecting means files are still arriving. No processing happens.
	BatchCollecting BatchStatus = "collecting"
	// BatchReadyForAnalysis means the user has declared the batch complete.
	BatchReadyForAnalysis BatchStatus = "ready_for_analysis"
	// BatchAnalyzing means analysis (orientation, pairing, boundaries,
	// classification) is in progress.
	BatchAnalyzing BatchStatus = "analyzing"
	// BatchAwaitingReview means analysis finished and a user must review.
	BatchAwaitingReview BatchStatus = "awaiting_review"
	// BatchApproved means the user approved the proposed documents.
	BatchApproved BatchStatus = "approved"
	// BatchFiled means every document has been filed (no unfiled documents
	// remain). This is the terminal state.
	BatchFiled BatchStatus = "filed"
)

// ScanBatch is a staging collection of scans belonging to one logical
// scanning session. The system cannot know how many files will arrive, so a
// batch stays in Collecting until the user explicitly finishes it.
type ScanBatch struct {
	ID        ID
	SourceID  ID
	Status    BatchStatus
	CreatedAt time.Time
	// FinishedAt is set when the user declares the batch complete.
	FinishedAt *time.Time
	// Notes carries reconstruction uncertainty and review flags surfaced by
	// analysis (e.g. ambiguous pairing or document boundaries).
	Notes []string
}

// SourcePage is a page within an original asset. Pages are the unit of
// front/back pairing and document reconstruction.
type SourcePage struct {
	ID      ID
	AssetID ID
	// Number is 1-based within the asset.
	Number int
	// Blank indicates a likely blank page (e.g. an empty back). Blank pages
	// are preserved in originals but may be omitted from derived documents.
	Blank bool
	// RotationDegrees is the detected or user-applied rotation to make the
	// page upright.
	RotationDegrees int
	// Text is the extracted/OCR'd content of the page, used for search.
	Text string
	// Confidence is the OCR average word confidence in [0,1], when reported.
	Confidence float64
	// Language is the detected/selected OCR language.
	Language string
	// OverlayAssetID references the derived asset holding the page's
	// invisible text layer: a one-page, text-only PDF that the assembler
	// stamps over the original page to make filed documents searchable.
	// Empty when the page has no overlay (embedded text, old extractions,
	// or an OCR pass without PDF output).
	OverlayAssetID ID
}
