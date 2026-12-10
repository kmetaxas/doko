package ports

import (
	"context"
	"io"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

// CandidateOpener reads the bytes of a discovered candidate for acquisition.
// It is implemented by the same connector that provides SourceScanner (local
// directory, SFTP, ...), keeping acquisition connector-specific while the
// application service stays transport-agnostic.
type CandidateOpener interface {
	// Open returns a reader over the candidate's contents. The caller closes
	// the returned reader.
	Open(ctx context.Context, src domain.Source, relPath string) (io.ReadCloser, error)
}

// CandidateArchiver moves an ingested candidate out of the watched location so
// it is not re-processed on the next scan.
type CandidateArchiver interface {
	// Archive moves the candidate at relPath out of the monitored area.
	Archive(ctx context.Context, src domain.Source, relPath string) error
	// PruneProcessed deletes archived source files older than olderThan,
	// returning the number removed.
	PruneProcessed(ctx context.Context, src domain.Source, olderThan time.Time) (int, error)
}
