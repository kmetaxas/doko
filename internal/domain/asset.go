package domain

import "time"

// Asset is immutable stored bytes, identified by checksum. Originals are never
// modified; derived documents are stored as separate assets.
type Asset struct {
	ID       ID
	SHA256   string
	Size     int64
	MIMEType string
	// Path is the location within managed storage.
	Path      string
	CreatedAt time.Time
}

// Ingestion records one observed occurrence of a file at a source, even when
// the underlying bytes are deduplicated into an existing asset.
type Ingestion struct {
	ID         ID
	SourceID   ID
	SourcePath string
	AssetID    ID
	OccurredAt time.Time

	// AcquisitionKey identifies the acquisition this row belongs to, when the
	// source can provide one ("<identity-namespace>:<candidate-ref>:<version>").
	// A retry of the same acquisition reuses the row instead of duplicating
	// it; a distinct occurrence (different item or version) gets its own.
	AcquisitionKey string

	// CandidateRef is the backend-specific identity of the acquired item
	// (e.g. the OpenCloud resource id), recorded for provenance.
	CandidateRef string
	// CandidateVersion is the observed version token at acquisition time
	// (e.g. an etag), when available.
	CandidateVersion string

	// CompletionAction is the source-completion action chosen for this
	// acquisition; CompletionDone records whether it was performed. They
	// survive restarts so a failed cleanup never re-ingests the file.
	CompletionAction CompletionAction
	CompletionDone   bool
	// ArchiveRef is the archived location (relative to the source root) for
	// archived acquisitions, once completion succeeded.
	ArchiveRef string
}
