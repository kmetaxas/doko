package ports

import (
	"context"
	"io"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

// CandidateOpener reads the bytes of a discovered candidate for acquisition.
type CandidateOpener interface {
	// Open returns a reader over the candidate's contents. Implementations
	// must prefer the candidate's backend identity (Ref) over its path, so
	// acquisition cannot be redirected by a concurrent rename. The caller
	// closes the returned reader.
	Open(ctx context.Context, src domain.Source, candidate Candidate) (io.ReadCloser, error)
}

// CandidateCompleter performs the configured post-acquisition handling of a
// source candidate: archive it inside the source, delete it, or leave it in
// place. Completion happens only after the acquisition is durably recorded.
type CandidateCompleter interface {
	// Complete applies the completion chosen for the recorded acquisition
	// (ing.CompletionAction, falling back to src.Completion for legacy rows
	// without one) to the candidate. It returns the archive reference (the
	// path relative to the source root the file was moved to) for archive
	// completions, empty otherwise.
	//
	// Implementations must:
	//   - be retry-safe: completing an already-completed candidate is a
	//     no-op that returns the recorded outcome,
	//   - verify the candidate still matches the acquired identity/version
	//     before destructive actions; a changed candidate is left untouched
	//     and reported, never destroyed,
	//   - never delete when the action is keep or archive.
	Complete(ctx context.Context, src domain.Source, candidate Candidate, ing domain.Ingestion) (archiveRef string, err error)

	// PruneArchived deletes archived source files older than olderThan,
	// returning the number removed. It only touches files the adapter itself
	// archived (its archive directory), never arbitrary source content.
	PruneArchived(ctx context.Context, src domain.Source, olderThan time.Time) (int, error)
}

// Connector bundles the adapter operations for one source. The application
// services depend on this interface and the registry, never on a concrete
// connector, so additional source kinds require no pipeline changes.
type Connector interface {
	CandidateOpener
	CandidateCompleter

	// Scan discovers candidate files at the source.
	Scan(ctx context.Context, src domain.Source) ([]Candidate, error)

	// AcquisitionKey returns the durable retry-identity of a candidate at
	// this source: the same item at the same version must always produce the
	// same key, a changed version a different one. It is "" when the backend
	// cannot provide a stable identity (retries then fall back to path and
	// observed metadata, with documented limits).
	AcquisitionKey(src domain.Source, candidate Candidate) string
}

// ConnectorRegistry selects the connector for a source.
type ConnectorRegistry interface {
	// For returns the connector handling src's kind, or an error when the
	// kind is unknown or its configuration is incomplete.
	For(ctx context.Context, src domain.Source) (Connector, error)
}
