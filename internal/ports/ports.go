// Package ports defines the interfaces that application services depend on.
//
// Adapters in internal/adapters implement these interfaces; application
// services and transports depend only on ports and domain, never on a concrete
// adapter. Keep interfaces small and focused: introduce a new one only when a
// service genuinely needs to vary behavior.
package ports

import (
	"context"
	"io"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

// ErrNotFound is returned when a requested entity does not exist.
var ErrNotFound = errorString("not found")

// ErrConflict reports a uniqueness conflict, for example a concurrently
// recorded acquisition or a document that already has an active filing
// operation.
var ErrConflict = errorString("conflict")

type errorString string

func (e errorString) Error() string { return string(e) }

// AssetStore stores and retrieves immutable assets, deduplicating by content
// checksum. Originals are never modified; a Put of identical bytes returns the
// existing asset.
type AssetStore interface {
	// Put reads all of r, computes its SHA-256, and returns the (possibly
	// already existing) asset. It must tolerate an empty stream only if
	// documented by the caller.
	Put(ctx context.Context, r io.Reader) (domain.Asset, error)
	// Open returns a reader over the asset's stored bytes.
	Open(ctx context.Context, id domain.ID) (io.ReadCloser, error)
	// Delete removes an asset. It is used only for staging/temporary cleanup;
	// originals are never deleted through this path.
	Delete(ctx context.Context, id domain.ID) error
}

// SourceRepository persists monitored sources.
type SourceRepository interface {
	Save(ctx context.Context, src domain.Source) (domain.Source, error)
	Get(ctx context.Context, id domain.ID) (domain.Source, error)
	List(ctx context.Context) ([]domain.Source, error)
	// Delete removes a source and its ingestion history. Batches and their
	// documents are preserved (their source_id becomes empty); deleting a
	// missing source is a no-op.
	Delete(ctx context.Context, id domain.ID) error
}

// IngestionRepository records observed source-file occurrences.
type IngestionRepository interface {
	Save(ctx context.Context, ing domain.Ingestion) (domain.Ingestion, error)
	List(ctx context.Context, sourceID domain.ID) ([]domain.Ingestion, error)
	// FindByAcquisitionKey returns the recorded acquisition for the given
	// source and key, or ports.ErrNotFound. It is the retry-safety lookup:
	// a candidate whose acquisition is already recorded does not need to be
	// acquired again.
	FindByAcquisitionKey(ctx context.Context, sourceID domain.ID, key string) (domain.Ingestion, error)
	// MarkCompletion persists the source-completion outcome of an
	// acquisition so a retry never repeats remote side effects.
	MarkCompletion(ctx context.Context, id domain.ID, done bool, archiveRef string) error
}

// BatchRepository persists scan batches.
type BatchRepository interface {
	Create(ctx context.Context, batch domain.ScanBatch) (domain.ScanBatch, error)
	Get(ctx context.Context, id domain.ID) (domain.ScanBatch, error)
	// Update persists a transition (e.g. finishing a batch).
	Update(ctx context.Context, batch domain.ScanBatch) error
	// List returns all batches, most recent first.
	List(ctx context.Context) ([]domain.ScanBatch, error)
	// OpenForSource returns the batch currently collecting for a source, if any.
	OpenForSource(ctx context.Context, sourceID domain.ID) (domain.ScanBatch, error)
	// AddAsset associates an ingested asset (scan) with a batch, preserving
	// arrival order. sourcePath is the path of the scanned file at its source,
	// recorded so the batch can show what was ingested. It is idempotent for a
	// repeated (batch, asset) pair.
	AddAsset(ctx context.Context, batchID, assetID domain.ID, sourcePath string) error
	// Assets returns the assets associated with a batch in arrival order.
	Assets(ctx context.Context, batchID domain.ID) ([]domain.Asset, error)
	// FileNames returns the source paths of the scans ingested into a batch,
	// in arrival order. Entries recorded before names were tracked may be
	// empty strings.
	FileNames(ctx context.Context, batchID domain.ID) ([]string, error)
}

// AssetRepository persists asset metadata (the queryable record of an asset).
// Bytes live on the filesystem via AssetStore; this stores the metadata that
// search and filtering need.
type AssetRepository interface {
	// Save upserts an asset by its SHA-256, returning the canonical record.
	Save(ctx context.Context, asset domain.Asset) (domain.Asset, error)
	Get(ctx context.Context, id domain.ID) (domain.Asset, error)
	GetBySHA256(ctx context.Context, sha256 string) (domain.Asset, error)
	// DeletableOlderThan returns assets created before `before` that are not
	// referenced by any unfiled document or active batch (safe to remove).
	DeletableOlderThan(ctx context.Context, before time.Time) ([]domain.Asset, error)
	// Delete removes the asset record.
	Delete(ctx context.Context, id domain.ID) error
}

// EntityRepository persists the entity registry (people and companies that
// documents can concern).
type EntityRepository interface {
	Save(ctx context.Context, entity domain.Entity) (domain.Entity, error)
	Get(ctx context.Context, id domain.ID) (domain.Entity, error)
	List(ctx context.Context) ([]domain.Entity, error)
}

// SourcePageRepository persists source pages and their extracted text.
type SourcePageRepository interface {
	Save(ctx context.Context, page domain.SourcePage) (domain.SourcePage, error)
	Get(ctx context.Context, id domain.ID) (domain.SourcePage, error)
	ListByAsset(ctx context.Context, assetID domain.ID) ([]domain.SourcePage, error)
}

// ClassificationRepository persists classification proposals.
type ClassificationRepository interface {
	Save(ctx context.Context, classification domain.Classification) (domain.Classification, error)
	ListByDocument(ctx context.Context, documentID domain.ID) ([]domain.Classification, error)
}

// DocumentRepository persists logical documents and their revisions.
type DocumentRepository interface {
	Create(ctx context.Context, doc domain.Document) (domain.Document, error)
	Get(ctx context.Context, id domain.ID) (domain.Document, error)
	Update(ctx context.Context, doc domain.Document) error
	// Delete removes a document and, via cascade, its revisions, revision
	// pages, classifications, and search chunks/embeddings. It does not touch
	// the underlying source pages or assets. Returns ports.ErrNotFound when the
	// document does not exist.
	Delete(ctx context.Context, id domain.ID) error
	ListByBatch(ctx context.Context, batchID domain.ID) ([]domain.Document, error)
	// ListFiled returns every filed document in creation order.
	ListFiled(ctx context.Context) ([]domain.Document, error)
	SaveRevision(ctx context.Context, rev domain.DocumentRevision) (domain.DocumentRevision, error)
	// LatestRevision returns the most recent revision of a document.
	LatestRevision(ctx context.Context, docID domain.ID) (domain.DocumentRevision, error)
	// GetRevision returns one revision by its ID with its page references
	// in order, or ports.ErrNotFound.
	GetRevision(ctx context.Context, id domain.ID) (domain.DocumentRevision, error)
}

// ViewEntryRepository records the filesystem objects doko created in alternate
// views (see domain.ViewEntry). Entries are the ownership record that makes
// views safely rebuildable and prunable: only objects with a matching record
// may be replaced or removed.
type ViewEntryRepository interface {
	// Save upserts an entry by ID. The (view, root, relPath) key must be
	// unique; saving a conflicting entry for the same path is an error.
	Save(ctx context.Context, entry domain.ViewEntry) (domain.ViewEntry, error)
	// GetByPath returns the entry recorded for (view, root, relPath), or
	// ports.ErrNotFound.
	GetByPath(ctx context.Context, view, root, relPath string) (domain.ViewEntry, error)
	// ListByView returns every entry of a view, across roots, oldest first.
	ListByView(ctx context.Context, view string) ([]domain.ViewEntry, error)
	// Delete removes an entry record. The filesystem object must already be
	// gone; deleting the record is the final step of a prune.
	Delete(ctx context.Context, id domain.ID) error
}

// Candidate is a file discovered at a source, before acquisition.
type Candidate struct {
	// Path is the path relative to the source root. It identifies the
	// candidate for display, ordering, and path-based backends.
	Path string
	// Ref is the backend-specific stable identity of the candidate (for
	// example the OpenCloud resource id), when the backend has one. It is
	// preferred over Path for acquisition and completion.
	Ref string
	// Version is the backend's change token observed at discovery (for
	// example an etag). Empty when the backend does not expose one.
	Version string
	Size    int64
	ModTime time.Time
}

// SourceScanner discovers candidate files at a source. Implemented by
// connectors; the application consumes the Connector interface.
type SourceScanner interface {
	Scan(ctx context.Context, src domain.Source) ([]Candidate, error)
}
