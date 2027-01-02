package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// DestinationRegistryImpl persists the registry of filing destinations in
// the filing_destinations table. Only secret-free locator data is stored.
type DestinationRegistryImpl struct {
	pool *pgxpool.Pool
}

// NewDestinationRegistry builds a destination registry over a pool.
func NewDestinationRegistry(pool *pgxpool.Pool) *DestinationRegistryImpl {
	return &DestinationRegistryImpl{pool: pool}
}

var _ ports.DestinationRegistry = (*DestinationRegistryImpl)(nil)

const destinationColumns = `id, kind, locator, created_at, updated_at`

// Upsert registers a destination by id. Re-registering an existing id with
// a different kind or locator is rejected: a destination id must never
// silently change meaning. An identical re-registration is a no-op.
func (r *DestinationRegistryImpl) Upsert(ctx context.Context, dest domain.Destination) (domain.Destination, error) {
	if dest.ID == "" {
		return domain.Destination{}, fmt.Errorf("postgres: destination id is empty")
	}
	locator, err := encodeStringMap(dest.Locator)
	if err != nil {
		return domain.Destination{}, err
	}

	now := time.Now().UTC()
	if dest.CreatedAt.IsZero() {
		dest.CreatedAt = now
	}
	dest.UpdatedAt = now

	// Insert without ever overwriting: an existing registration is compared
	// against the requested one instead of silently replaced.
	const insert = `
insert into filing_destinations (id, kind, locator, created_at, updated_at)
values ($1, $2, $3, $4, $5)
on conflict (id) do nothing
returning ` + destinationColumns

	saved, err := scanDestination(r.pool.QueryRow(ctx, insert,
		dest.ID, string(dest.Kind), locator, dest.CreatedAt, dest.UpdatedAt))
	if err == nil {
		return saved, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Destination{}, fmt.Errorf("postgres: upsert destination: %w", err)
	}

	// A row already exists: it must match the requested registration.
	existing, err := r.Get(ctx, dest.ID)
	if err != nil {
		return domain.Destination{}, fmt.Errorf("postgres: upsert destination: %w", err)
	}
	if existing.Kind != dest.Kind || !sameLocator(existing.Locator, dest.Locator) {
		return domain.Destination{}, fmt.Errorf("postgres: destination %q is already registered with a different kind or locator: %w",
			dest.ID, ports.ErrConflict)
	}
	return existing, nil
}

// Get returns the registered destination, or ports.ErrNotFound.
func (r *DestinationRegistryImpl) Get(ctx context.Context, id string) (domain.Destination, error) {
	saved, err := scanDestination(r.pool.QueryRow(ctx,
		`select `+destinationColumns+` from filing_destinations where id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Destination{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.Destination{}, fmt.Errorf("postgres: get destination: %w", err)
	}
	return saved, nil
}

func scanDestination(row rowScanner) (domain.Destination, error) {
	var (
		dest    domain.Destination
		kind    string
		locator []byte
	)
	if err := row.Scan(&dest.ID, &kind, &locator, &dest.CreatedAt, &dest.UpdatedAt); err != nil {
		return domain.Destination{}, err
	}
	dest.Kind = domain.DestinationKind(kind)
	m, err := decodeStringMap(locator)
	if err != nil {
		return domain.Destination{}, err
	}
	dest.Locator = m
	return dest, nil
}

// sameLocator compares two locators for drift detection.
func sameLocator(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// FilingRepositoryImpl persists filing operations in the filing_operations
// table. It is the durable journal interrupted publications recover from.
type FilingRepositoryImpl struct {
	pool *pgxpool.Pool
}

// NewFilingRepository builds a filing repository over a pool.
func NewFilingRepository(pool *pgxpool.Pool) *FilingRepositoryImpl {
	return &FilingRepositoryImpl{pool: pool}
}

var _ ports.FilingRepository = (*FilingRepositoryImpl)(nil)

const operationColumns = `id, document_id, revision_id, asset_id, asset_sha256,
	asset_size, destination_id, rel_path, stage_ref, remote_ref, state,
	attempts, last_error, created_at, updated_at`

// Create records a new operation. A document may have at most one active
// (non-terminal) operation; the partial unique index enforces this against
// concurrent creators.
func (r *FilingRepositoryImpl) Create(ctx context.Context, op domain.FilingOperation) (domain.FilingOperation, error) {
	if err := ensureID(&op.ID); err != nil {
		return domain.FilingOperation{}, err
	}
	now := time.Now().UTC()
	if op.CreatedAt.IsZero() {
		op.CreatedAt = now
	}
	op.UpdatedAt = now
	if op.State == "" {
		op.State = domain.FilingPrepared
	}

	const query = `
insert into filing_operations (
    id, document_id, revision_id, asset_id, asset_sha256, asset_size,
    destination_id, rel_path, stage_ref, remote_ref, state, attempts,
    last_error, created_at, updated_at
) values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
returning ` + operationColumns

	saved, err := scanOperation(r.pool.QueryRow(ctx, query,
		string(op.ID),
		string(op.DocumentID),
		string(op.RevisionID),
		string(op.AssetID),
		op.SHA256,
		op.Size,
		op.DestinationID,
		op.RelPath,
		op.StageRef,
		op.RemoteRef,
		string(op.State),
		op.Attempts,
		op.LastError,
		op.CreatedAt,
		op.UpdatedAt,
	))
	if err != nil {
		var pgErr interface{ SQLState() string }
		if errors.As(err, &pgErr) && pgErr.SQLState() == "23505" {
			return domain.FilingOperation{}, fmt.Errorf("postgres: create filing operation: document already has an active operation: %w", ports.ErrConflict)
		}
		return domain.FilingOperation{}, fmt.Errorf("postgres: create filing operation: %w", err)
	}
	return saved, nil
}

// Active returns the document's active operation, or ports.ErrNotFound.
func (r *FilingRepositoryImpl) Active(ctx context.Context, documentID domain.ID) (domain.FilingOperation, error) {
	const query = `select ` + operationColumns + `
		from filing_operations
		where document_id = $1 and state not in ('filed', 'conflict')
		order by created_at desc
		limit 1`

	op, err := scanOperation(r.pool.QueryRow(ctx, query, string(documentID)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.FilingOperation{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.FilingOperation{}, fmt.Errorf("postgres: active filing operation: %w", err)
	}
	return op, nil
}

// Get returns one operation by its id, or ports.ErrNotFound.
func (r *FilingRepositoryImpl) Get(ctx context.Context, id domain.ID) (domain.FilingOperation, error) {
	op, err := scanOperation(r.pool.QueryRow(ctx,
		`select `+operationColumns+` from filing_operations where id = $1`, string(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.FilingOperation{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.FilingOperation{}, fmt.Errorf("postgres: get filing operation: %w", err)
	}
	return op, nil
}

// Update persists state transitions and discovery results.
func (r *FilingRepositoryImpl) Update(ctx context.Context, op domain.FilingOperation) error {
	tag, err := r.pool.Exec(ctx, `
update filing_operations set
    state = $2,
    stage_ref = $3,
    remote_ref = $4,
    attempts = $5,
    last_error = $6,
    updated_at = now()
where id = $1`,
		string(op.ID),
		string(op.State),
		op.StageRef,
		op.RemoteRef,
		op.Attempts,
		op.LastError,
	)
	if err != nil {
		return fmt.Errorf("postgres: update filing operation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return nil
}

// CommitFiled atomically marks the document filed, records its storage
// reference, and completes the operation.
func (r *FilingRepositoryImpl) CommitFiled(ctx context.Context, op domain.FilingOperation, doc domain.Document, loc domain.DocumentLocation) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin commit filed: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Mark the document filed.
	tag, err := tx.Exec(ctx, `
update documents set
    status = $2,
    title = $3,
    filed_path = $4,
    filed_revision_id = $5,
    updated_at = now()
where id = $1`,
		string(doc.ID),
		string(domain.DocumentFiled),
		doc.Title,
		op.RelPath,
		string(doc.FiledRevisionID),
	)
	if err != nil {
		return fmt.Errorf("postgres: commit filed: mark document: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}

	// Record the storage reference.
	if err := saveLocationTx(ctx, tx, doc.ID, loc); err != nil {
		return err
	}

	// Complete the operation.
	tag, err = tx.Exec(ctx, `
update filing_operations set
    state = $2,
    remote_ref = $3,
    last_error = '',
    updated_at = now()
where id = $1`,
		string(op.ID),
		string(domain.FilingFiled),
		op.RemoteRef,
	)
	if err != nil {
		return fmt.Errorf("postgres: commit filed: complete operation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit filed: %w", err)
	}
	return nil
}

// saveLocationTx records a document storage reference inside a transaction.
func saveLocationTx(ctx context.Context, tx pgx.Tx, documentID domain.ID, loc domain.DocumentLocation) error {
	if documentID == "" || loc.Ref == "" || loc.DestinationID == "" {
		return fmt.Errorf("postgres: save document location: document, ref, and destination are required")
	}
	if loc.RefVersion == 0 {
		loc.RefVersion = domain.StorageRefV1
	}

	const query = `
insert into document_locations (
    document_id, destination_id, ref, ref_version, original_path,
    last_known_path, sha256, size, etag, state, observed_at, created_at,
    updated_at
) values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,now(),now())
on conflict (document_id) do update set
    destination_id = excluded.destination_id,
    ref = excluded.ref,
    ref_version = excluded.ref_version,
    original_path = excluded.original_path,
    last_known_path = excluded.last_known_path,
    sha256 = excluded.sha256,
    size = excluded.size,
    etag = excluded.etag,
    state = excluded.state,
    observed_at = excluded.observed_at,
    created_at = document_locations.created_at,
    updated_at = now()`

	if _, err := tx.Exec(ctx, query,
		string(documentID),
		loc.DestinationID,
		loc.Ref,
		int(loc.RefVersion),
		loc.OriginalPath,
		loc.LastKnownPath,
		loc.SHA256,
		loc.Size,
		loc.ETag,
		string(loc.State),
		loc.ObservedAt,
	); err != nil {
		return fmt.Errorf("postgres: commit filed: save location: %w", err)
	}
	return nil
}

func scanOperation(row rowScanner) (domain.FilingOperation, error) {
	var (
		op      domain.FilingOperation
		id      string
		docID   string
		revID   string
		assetID string
		state   string
	)
	if err := row.Scan(
		&id, &docID, &revID, &assetID,
		&op.SHA256, &op.Size,
		&op.DestinationID, &op.RelPath, &op.StageRef, &op.RemoteRef,
		&state, &op.Attempts, &op.LastError,
		&op.CreatedAt, &op.UpdatedAt,
	); err != nil {
		return domain.FilingOperation{}, err
	}
	op.ID = domain.ID(id)
	op.DocumentID = domain.ID(docID)
	op.RevisionID = domain.ID(revID)
	op.AssetID = domain.ID(assetID)
	op.State = domain.FilingState(state)
	return op, nil
}

// LocationRepositoryImpl persists document storage references in the
// document_locations table.
type LocationRepositoryImpl struct {
	pool *pgxpool.Pool
}

// NewLocationRepository builds a location repository over a pool.
func NewLocationRepository(pool *pgxpool.Pool) *LocationRepositoryImpl {
	return &LocationRepositoryImpl{pool: pool}
}

var _ ports.LocationRepository = (*LocationRepositoryImpl)(nil)

const locationColumns = `document_id, destination_id, ref, ref_version,
	original_path, last_known_path, sha256, size, etag, state, observed_at,
	created_at, updated_at`

// Save records the storage reference for a document (insert or update).
func (r *LocationRepositoryImpl) Save(ctx context.Context, documentID domain.ID, loc domain.DocumentLocation) error {
	if documentID == "" {
		return fmt.Errorf("postgres: save location: document id is empty")
	}
	if loc.Ref == "" || loc.DestinationID == "" {
		return fmt.Errorf("postgres: save location: ref and destination are required")
	}
	if loc.RefVersion == 0 {
		loc.RefVersion = domain.StorageRefV1
	}
	now := time.Now().UTC()
	if loc.CreatedAt.IsZero() {
		loc.CreatedAt = now
	}

	const query = `
insert into document_locations (
    document_id, destination_id, ref, ref_version, original_path,
    last_known_path, sha256, size, etag, state, observed_at, created_at,
    updated_at
) values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,now())
on conflict (document_id) do update set
    destination_id = excluded.destination_id,
    ref = excluded.ref,
    ref_version = excluded.ref_version,
    original_path = excluded.original_path,
    last_known_path = excluded.last_known_path,
    sha256 = excluded.sha256,
    size = excluded.size,
    etag = excluded.etag,
    state = excluded.state,
    observed_at = excluded.observed_at,
    created_at = document_locations.created_at,
    updated_at = now()`

	_, err := r.pool.Exec(ctx, query,
		string(documentID),
		loc.DestinationID,
		loc.Ref,
		int(loc.RefVersion),
		loc.OriginalPath,
		loc.LastKnownPath,
		loc.SHA256,
		loc.Size,
		loc.ETag,
		string(loc.State),
		loc.ObservedAt,
		loc.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("postgres: save document location: %w", err)
	}
	return nil
}

// Get returns the document's storage reference, or ports.ErrNotFound.
func (r *LocationRepositoryImpl) Get(ctx context.Context, documentID domain.ID) (domain.DocumentLocation, error) {
	loc, err := scanLocation(r.pool.QueryRow(ctx,
		`select `+locationColumns+` from document_locations where document_id = $1`,
		string(documentID)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DocumentLocation{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.DocumentLocation{}, fmt.Errorf("postgres: get document location: %w", err)
	}
	return loc, nil
}

// Observe persists a lazy-validation observation without touching the
// identity fields of the reference.
func (r *LocationRepositoryImpl) Observe(ctx context.Context, documentID domain.ID, state domain.LocationState, observedAt time.Time) error {
	tag, err := r.pool.Exec(ctx, `
update document_locations set
    state = $2,
    observed_at = $3,
    updated_at = now()
where document_id = $1`,
		string(documentID), string(state), observedAt)
	if err != nil {
		return fmt.Errorf("postgres: observe document location: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return nil
}

func scanLocation(row rowScanner) (domain.DocumentLocation, error) {
	var (
		loc        domain.DocumentLocation
		docID      string
		refVersion int
		state      string
	)
	if err := row.Scan(
		&docID,
		&loc.DestinationID,
		&loc.Ref,
		&refVersion,
		&loc.OriginalPath,
		&loc.LastKnownPath,
		&loc.SHA256,
		&loc.Size,
		&loc.ETag,
		&state,
		&loc.ObservedAt,
		&loc.CreatedAt,
		&loc.UpdatedAt,
	); err != nil {
		return domain.DocumentLocation{}, err
	}
	loc.RefVersion = domain.StorageRefVersion(refVersion)
	loc.State = domain.LocationState(state)
	return loc, nil
}
