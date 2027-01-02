package ports

import (
	"context"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

// DestinationRegistry persists the registry of filing destinations ever used.
// It holds only secret-free locator data: credentials live in configuration
// and secret references, never in the database.
type DestinationRegistry interface {
	// Upsert registers a destination by id, preserving created_at. Re-registering
	// an existing id with a different kind or locator is rejected: a
	// destination id must never silently change meaning.
	Upsert(ctx context.Context, dest domain.Destination) (domain.Destination, error)
	// Get returns the registered destination, or ports.ErrNotFound.
	Get(ctx context.Context, id string) (domain.Destination, error)
}

// FilingRepository is the durable journal of filing operations. Publication
// to a destination cannot join the transaction that marks a document filed,
// so every publish is a recorded operation an interrupted filing recovers
// from. Inputs are frozen at creation; retries replay them.
type FilingRepository interface {
	// Create records a new operation for a document. A document may have at
	// most one active (non-terminal) operation; creating another while one
	// exists is an error until the previous one is filed or conflicted.
	Create(ctx context.Context, op domain.FilingOperation) (domain.FilingOperation, error)
	// Active returns the document's active operation, or ports.ErrNotFound.
	Active(ctx context.Context, documentID domain.ID) (domain.FilingOperation, error)
	// Get returns one operation by its id, or ports.ErrNotFound.
	Get(ctx context.Context, id domain.ID) (domain.FilingOperation, error)
	// Update persists state transitions and discovery results (remote ref,
	// stage ref, attempts, last error).
	Update(ctx context.Context, op domain.FilingOperation) error
	// CommitFiled atomically marks the document filed, records its storage
	// reference, and completes the operation. Publication to a destination
	// cannot join this transaction, so it runs only after Finalize
	// verifiably succeeded; the transaction makes "document marked filed"
	// and "storage reference durably persisted" inseparable.
	CommitFiled(ctx context.Context, op domain.FilingOperation, doc domain.Document, loc domain.DocumentLocation) error
}

// LocationRepository persists the destination-neutral storage reference of
// filed documents, plus the latest lazy-observation state.
type LocationRepository interface {
	// Save records the storage reference for a document (insert or update).
	Save(ctx context.Context, documentID domain.ID, loc domain.DocumentLocation) error
	// Get returns the document's storage reference, or ports.ErrNotFound.
	Get(ctx context.Context, documentID domain.ID) (domain.DocumentLocation, error)
	// Observe persists a lazy-validation observation without touching the
	// identity fields of the reference.
	Observe(ctx context.Context, documentID domain.ID, state domain.LocationState, observedAt time.Time) error
}
