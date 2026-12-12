package ports

import (
	"context"

	"github.com/kmetaxas/doko/internal/domain"
)

// CategoryRef is a filing category offered to the classifier, with its nested
// path.
type CategoryRef struct {
	ID   domain.ID
	Path string
	Name string
}

// ClassifyRequest is the input to classification: extracted text plus the
// entity registry and category tree the model may resolve against.
type ClassifyRequest struct {
	// ExtractedText is the OCR/extracted content, with page markers retained so
	// evidence can reference pages.
	ExtractedText string
	// Entities are the known people and companies for ownership resolution.
	Entities []domain.Entity
	// Categories are the existing filing categories the model may assign.
	Categories []CategoryRef
}

// NewEntity is a proposal to create an entity that did not already exist.
type NewEntity struct {
	Name string
	Kind domain.EntityKind
}

// ClassifyResult is a structured classification proposal. The AI never returns
// a filesystem path; routing rules translate approved metadata into one.
type ClassifyResult struct {
	Metadata   domain.Metadata
	Confidence float64
	Evidence   []string
	// Extra is ad-hoc, schema-less metadata the model judged relevant to the
	// document. It has no fixed fields; keys vary per document.
	Extra       map[string]any
	Ambiguities []string
	// NewEntity, when set, proposes creating a new entity (the model judged no
	// existing entity matched). The caller may still deduplicate by name.
	NewEntity *NewEntity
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
