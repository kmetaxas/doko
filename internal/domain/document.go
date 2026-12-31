package domain

import "time"

// DocumentStatus is the lifecycle position of a logical document.
type DocumentStatus string

const (
	DocumentPending     DocumentStatus = "pending"
	DocumentReady       DocumentStatus = "ready"
	DocumentFiled       DocumentStatus = "filed"
	DocumentNeedsReview DocumentStatus = "needs_review"
	DocumentFailed      DocumentStatus = "failed"
)

// PageRef is an ordered reference to a source page within a document revision,
// plus any additional rotation applied during assembly.
type PageRef struct {
	PageID   ID
	Rotation int
}

// Period is a covered time span, such as a statement period. It is distinct
// from the document date.
type Period struct {
	Start time.Time
	End   time.Time
}

// Document is a logical letter, statement, invoice, or similar. It is
// reconstructed from one or more source pages.
type Document struct {
	ID        ID
	BatchID   ID
	Status    DocumentStatus
	Title     string
	FiledPath string
	// FiledRevisionID is the revision the document was published from. It
	// lets later view rebuilds use the approved revision even if newer
	// revisions exist. It is empty for documents filed before this was
	// recorded.
	FiledRevisionID ID
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// DocumentRevision is an ordered set of page references plus approved
// metadata. Producing a merged PDF from a revision creates a derived asset and
// never replaces the originals.
type DocumentRevision struct {
	ID             ID
	DocumentID     ID
	RevisionNumber int
	PageRefs       []PageRef
	Metadata       Metadata
	// Extra is ad-hoc, schema-less metadata carried forward from the approved
	// classification. It has no fixed fields; the keys vary per document.
	Extra     map[string]any
	CreatedAt time.Time
}

// Metadata is the set of classification fields that routing uses to place a
// document.
type Metadata struct {
	DocumentType string
	Issuer       string
	EntityID     ID
	// CategoryID is the filing category the document was assigned to (empty
	// means uncategorized).
	CategoryID    ID
	DocumentDate  *time.Time
	CoveredPeriod *Period
	TaxYear       int
	References    []string
	Language      string
	Title         string
	Description   string
}
