package ports

import (
	"context"

	"github.com/kmetaxas/doko/internal/domain"
)

// ClassifyRequest is the input to classification: extracted text plus the
// entity registry the model may resolve ownership against.
type ClassifyRequest struct {
	// ExtractedText is the OCR/extracted content, with page markers retained so
	// evidence can reference pages.
	ExtractedText string
	// Entities are the known people and companies for ownership resolution.
	Entities []domain.Entity
}

// ClassifyResult is a structured classification proposal. The AI never returns
// a filesystem path; routing rules translate approved metadata into one.
type ClassifyResult struct {
	Metadata    domain.Metadata
	Confidence  float64
	Evidence    []string
	Ambiguities []string
	// Raw is the model's raw output, kept for debugging and prompt iteration.
	Raw string
}

// Classifier produces a structured classification proposal from document text.
type Classifier interface {
	Classify(ctx context.Context, req ClassifyRequest) (ClassifyResult, error)
}

// Embedder returns dense vectors for one or more text chunks. Embeddings are
// always tied to a specific model and dimension; callers must not mix spaces.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// PageText is one page's extracted text plus its blank flag, as sent to the
// reconstructor.
type PageText struct {
	Number int
	Text   string
	Blank  bool
}

// Sheet pairs a front page with its back page, by page number.
type Sheet struct {
	Front int
	Back  int
}

// ReconstructRequest is the input to scan reconstruction: every page of a
// batch, in arrival order.
type ReconstructRequest struct {
	Pages []PageText
}

// ReconstructResult is the model's pairing and boundary proposal. Documents
// reference sheet indices into Sheets.
type ReconstructResult struct {
	Sheets    []Sheet
	Documents [][]int
	Uncertain []string
	Raw       string
}

// Reconstructor proposes sheet pairing and document boundaries from page text.
// The application validates the result (every page assigned exactly once)
// before trusting it.
type Reconstructor interface {
	Reconstruct(ctx context.Context, req ReconstructRequest) (ReconstructResult, error)
}
