package domain

import "time"

// DestinationKind discriminates filing destination backends.
type DestinationKind string

const (
	// DestinationLocalFS files documents into a local filesystem tree.
	DestinationLocalFS DestinationKind = "localfs"
	// DestinationOpenCloud files documents into an OpenCloud space.
	DestinationOpenCloud DestinationKind = "opencloud"
)

// StorageRefVersion is the format version of the opaque reference stored in
// a StorageRef. It lets future adapters change their reference encoding
// without silently misreading old rows.
type StorageRefVersion int

const (
	// StorageRefV1 is the initial reference format:
	//   localfs:    the filed path relative to the destination root
	//   opencloud:  the full resource id "<storage>$<space>!<opaque-id>"
	StorageRefV1 StorageRefVersion = 1
)

// StorageRef is a destination-neutral reference to a filed document's bytes.
// It is the durable record that lets Doko retrieve a filed PDF without
// knowing anything about the backend: the destination id selects the
// adapter, and Ref is opaque to everything except that adapter.
type StorageRef struct {
	// DestinationID identifies the filing destination the document was
	// published to (see domain.Destination). It is the historical registry
	// key, so documents stay retrievable after the active destination in
	// configuration changes.
	DestinationID string
	// Ref is the backend-specific opaque file reference.
	Ref string
	// RefVersion is the format version of Ref.
	RefVersion StorageRefVersion
	// OriginalPath is the rendered filing path at publication time,
	// relative to the destination root. Informational only; never required
	// for retrieval.
	OriginalPath string
	// LastKnownPath is the most recently observed path, when the backend can
	// report one. Informational only.
	LastKnownPath string
	// SHA256 is the checksum of the bytes that were published.
	SHA256 string
	// Size is the byte size that was published.
	Size int64
	// ETag is the backend etag observed at publication, when available. It
	// is a change hint, not a content proof.
	ETag string
}

// LocationState is the lazily-observed availability of a filed document's
// remote bytes. It records observation results, never Doko's document
// intelligence status.
type LocationState string

const (
	// LocationOK means the bytes were verified present and unchanged at last
	// observation.
	LocationOK LocationState = "ok"
	// LocationMissing means the file was not found at last observation. This
	// may still be a permissions artifact; it is not proof of deletion.
	LocationMissing LocationState = "missing"
	// LocationInaccessible means the file exists but could not be read.
	LocationInaccessible LocationState = "inaccessible"
	// LocationContentChanged means the file exists but its bytes differ
	// from the published ones. The document's extracted text and embeddings
	// may be stale.
	LocationContentChanged LocationState = "content_changed"
)

// DocumentLocation is a StorageRef plus its latest lazy-observation state.
// The observation fields are mutable; the identity fields are not.
type DocumentLocation struct {
	StorageRef
	// State is the last observation result.
	State LocationState
	// ObservedAt is when State was last determined.
	ObservedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// FilingState is the lifecycle position of a filing operation. It exists so
// publication to a destination that cannot participate in Doko's database
// transaction is still crash-safe: the operation row is the durable journal
// an interrupted publish is recovered from.
type FilingState string

const (
	// FilingPrepared means the operation row exists with frozen inputs
	// (rendered path, asset, checksum, staging location) but no bytes have
	// been moved yet.
	FilingPrepared FilingState = "prepared"
	// FilingStaged means the bytes were written to the operation's staging
	// location (remote staging upload or local temp file) but have not been
	// finalized to the destination path.
	FilingStaged FilingState = "staged"
	// FilingPublishing means the staged bytes are being moved to the final
	// destination path. Only the adapter knows whether the move completed.
	FilingPublishing FilingState = "publishing"
	// FilingPublished means the bytes are verifiably at the final
	// destination (or at a recorded remote reference), but the document has
	// not yet been marked filed in the documents transaction.
	FilingPublished FilingState = "published"
	// FilingFiled is the terminal success state: the document is filed and
	// its storage reference durably recorded.
	FilingFiled FilingState = "filed"
	// FilingConflict means a foreign object occupies the destination and
	// the operation cannot proceed without operator intervention.
	FilingConflict FilingState = "conflict"
	// FilingFailed means the operation errored and can be retried.
	FilingFailed FilingState = "failed"
)

// Terminal reports whether state ends the operation.
func (s FilingState) Terminal() bool {
	return s == FilingFiled || s == FilingConflict
}

// Destination is the registry record of a filing destination. It stores only
// secret-free locator data, so a filed document stays resolvable after the
// active destination in configuration changes; credentials stay out of band.
type Destination struct {
	// ID is the stable destination identifier from configuration.
	ID   string
	Kind DestinationKind
	// Locator is backend-specific, secret-free locator data as string keys:
	//   localfs:    {"root": "/srv/documents"}
	//   opencloud:  {"url": "...", "space_id": "...", "path": "/Archive"}
	Locator   map[string]string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// FilingOperation is one durable publish of a document revision to a
// destination. All inputs are frozen at creation so a retry replays the
// exact same publication instead of re-rendering or re-assembling.
type FilingOperation struct {
	// ID identifies the operation and seeds its staging location.
	ID ID
	// DocumentID and RevisionID identify what is being published.
	DocumentID ID
	RevisionID ID
	// AssetID/SHA256/Size identify the finalized bytes to publish.
	AssetID ID
	SHA256  string
	Size    int64
	// DestinationID is the filing destination, and RelPath the frozen
	// rendered destination path relative to the destination root.
	DestinationID string
	RelPath       string
	// StageRef is the adapter-specific staging location (e.g. the remote
	// staging path for opencloud, temp file name for localfs). It is chosen
	// by the application so recovery can find half-finished uploads.
	StageRef string
	// RemoteRef is the remote file reference once discovered (uploaded or
	// stat'ed), persisted before finalization so a crash between upload and
	// commit can still resolve the file.
	RemoteRef string
	State     FilingState
	// Attempts counts executions; it bounds retries.
	Attempts int
	// LastError is a sanitized error description, never credentials or
	// document content.
	LastError string
	CreatedAt time.Time
	UpdatedAt time.Time
}
