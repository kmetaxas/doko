package ports

import (
	"context"
	"io"

	"github.com/kmetaxas/doko/internal/domain"
)

// FileStat is the observed metadata of a filed file, used for lazy
// validation during retrieval.
type FileStat struct {
	// Size is the current byte size.
	Size int64
	// ETag is the backend's change token, when available.
	ETag string
	// Path is the last known path (relative to the destination root), when
	// the backend reports one.
	Path string
}

// FileDestination publishes finalized document bytes and reads them back by
// opaque reference. It is the boundary between the application and where
// approved documents physically live (a local filesystem tree, an OpenCloud
// space, ...).
//
// Implementations must satisfy the filing contract:
//
//   - Stage writes the operation's bytes to a staging location derived
//     deterministically from the operation, so an interrupted publish can
//     always be found and retried. Staging the same operation again is safe
//     (the previous staging is overwritten).
//   - Finalize moves the staged bytes to the operation's final path without
//     ever overwriting: a foreign file at the destination is a conflict
//     (ErrAlreadyExists), never an overwrite. When the destination is
//     already occupied by this very operation's bytes (a lost response
//     from a previous finalize), Finalize verifies them and returns the
//     reference idempotently instead of reporting a conflict.
//   - Open reads the bytes behind an opaque file reference, resolving by
//     identity (not path) wherever the backend allows.
//   - Stat reports the reference's current metadata; a missing file
//     reports ErrNotFound.
type FileDestination interface {
	// Kind reports the destination kind the adapter serves.
	Kind() domain.DestinationKind

	// Stage writes r to the operation's staging location in dest and
	// returns the staging reference. The staging location must be a pure
	// function of (dest, operation id) so recovery is deterministic.
	Stage(ctx context.Context, dest domain.Destination, op domain.FilingOperation, r io.Reader) (stageRef string, err error)

	// Finalize publishes the staged bytes at the operation's final path and
	// returns the durable opaque file reference for retrieval. It refuses
	// to overwrite an existing destination file (ErrAlreadyExists) unless
	// that file is verifiably this operation's own bytes.
	Finalize(ctx context.Context, dest domain.Destination, op domain.FilingOperation) (fileRef string, err error)

	// Open returns a reader over the bytes of ref. The caller closes it.
	Open(ctx context.Context, dest domain.Destination, ref string) (io.ReadCloser, error)

	// Stat reports the current metadata of ref, or ErrNotFound when the
	// file does not exist.
	Stat(ctx context.Context, dest domain.Destination, ref string) (FileStat, error)
}

// DestinationAdapters selects the file-destination adapter for a
// destination. Historical documents stay retrievable through whatever
// adapter serves their destination, independent of the active destination
// in configuration; the adapter receives the resolved destination so
// connection-backed implementations can pick the right client.
type DestinationAdapters interface {
	// For returns the adapter serving the given destination.
	For(ctx context.Context, dest domain.Destination) (FileDestination, error)
}

// DestinationService resolves the concrete destination a filing operation
// or filed document targets: the active destination by configuration, or
// the historical destination recorded with a document.
type DestinationService interface {
	// Active returns the currently configured filing destination.
	Active(ctx context.Context) (domain.Destination, error)
	// ByID returns the registered destination by id, or ErrNotFound.
	ByID(ctx context.Context, id string) (domain.Destination, error)
}
