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
}
