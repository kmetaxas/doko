package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// documentColumns is the column list every document query selects.
const documentColumns = `id, batch_id, status, title, filed_path, filed_revision_id, created_at, updated_at`

// revisionColumns is the column list every revision query selects.
const revisionColumns = `id, document_id, revision_number, metadata, extra, created_at`

// DocumentRepository persists domain.Document values and their revisions in the
// documents, document_revisions and document_revision_pages tables.
type DocumentRepository struct {
	pool *pgxpool.Pool
}

// NewDocumentRepository builds a document repository over a connection pool.
func NewDocumentRepository(pool *pgxpool.Pool) *DocumentRepository {
	return &DocumentRepository{pool: pool}
}

var _ ports.DocumentRepository = (*DocumentRepository)(nil)

// Create inserts a document. An empty ID is assigned a new identifier, an empty
// status becomes pending, and zero timestamps become the current time.
func (r *DocumentRepository) Create(ctx context.Context, doc domain.Document) (domain.Document, error) {
	if err := ensureID(&doc.ID); err != nil {
		return domain.Document{}, err
	}
	if doc.Status == "" {
		doc.Status = domain.DocumentPending
	}

	now := time.Now().UTC()
	if doc.CreatedAt.IsZero() {
		doc.CreatedAt = now
	}
	doc.UpdatedAt = now

	const query = `
insert into documents (id, batch_id, status, title, filed_path, filed_revision_id, created_at, updated_at)
values ($1, $2, $3, $4, $5, $6, $7, $8)
returning ` + documentColumns

	row := r.pool.QueryRow(ctx, query,
		string(doc.ID),
		string(doc.BatchID),
		string(doc.Status),
		doc.Title,
		doc.FiledPath,
		sqlNullID(doc.FiledRevisionID),
		doc.CreatedAt,
		doc.UpdatedAt,
	)
	created, err := scanDocument(row)
	if err != nil {
		return domain.Document{}, fmt.Errorf("postgres: create document: %w", err)
	}
	return created, nil
}

// Get returns the document with the given id, or ports.ErrNotFound.
func (r *DocumentRepository) Get(ctx context.Context, id domain.ID) (domain.Document, error) {
	query := `select ` + documentColumns + ` from documents where id = $1`

	doc, err := scanDocument(r.pool.QueryRow(ctx, query, string(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Document{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.Document{}, fmt.Errorf("postgres: get document: %w", err)
	}
	return doc, nil
}

// Update persists the document's status, title, filed path and filed revision,
// stamping updated_at with the current time. It returns ports.ErrNotFound when
// the document does not exist.
func (r *DocumentRepository) Update(ctx context.Context, doc domain.Document) error {
	const query = `update documents set status = $2, title = $3, filed_path = $4, filed_revision_id = $5, updated_at = now() where id = $1`

	tag, err := r.pool.Exec(ctx, query,
		string(doc.ID), string(doc.Status), doc.Title, doc.FiledPath, sqlNullID(doc.FiledRevisionID))
	if err != nil {
		return fmt.Errorf("postgres: update document: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return nil
}

// Delete removes a document and, via the schema's cascade rules, its
// revisions, revision pages, classifications, and search chunks/embeddings.
// Source pages and assets are untouched.
func (r *DocumentRepository) Delete(ctx context.Context, id domain.ID) error {
	tag, err := r.pool.Exec(ctx, `delete from documents where id = $1`, string(id))
	if err != nil {
		return fmt.Errorf("postgres: delete document: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return nil
}

// ListByBatch returns the documents of a batch ordered by creation time.
func (r *DocumentRepository) ListByBatch(ctx context.Context, batchID domain.ID) ([]domain.Document, error) {
	query := `select ` + documentColumns + `
		from documents
		where batch_id = $1
		order by created_at, id`

	rows, err := r.pool.Query(ctx, query, string(batchID))
	if err != nil {
		return nil, fmt.Errorf("postgres: list documents by batch: %w", err)
	}
	defer rows.Close()

	docs := make([]domain.Document, 0)
	for rows.Next() {
		doc, err := scanDocument(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan document: %w", err)
		}
		docs = append(docs, doc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list documents by batch: %w", err)
	}
	return docs, nil
}

// ListFiled returns every filed document in creation order. Alternate-view
// rebuilds iterate this list; it is expected to be the bulk of an archive.
func (r *DocumentRepository) ListFiled(ctx context.Context) ([]domain.Document, error) {
	query := `select ` + documentColumns + `
		from documents
		where status = $1
		order by created_at, id`

	rows, err := r.pool.Query(ctx, query, string(domain.DocumentFiled))
	if err != nil {
		return nil, fmt.Errorf("postgres: list filed documents: %w", err)
	}
	defer rows.Close()

	docs := make([]domain.Document, 0)
	for rows.Next() {
		doc, err := scanDocument(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan document: %w", err)
		}
		docs = append(docs, doc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list filed documents: %w", err)
	}
	return docs, nil
}

// SaveRevision inserts a revision and its ordered page references in one
// transaction. RevisionNumber must be at least 1: revision numbering belongs to
// the caller, so an ambiguous auto-assignment is not attempted here.
//
// PageRefs are stored as document_revision_pages rows with the slice index as
// position, which is what LatestRevision uses to restore their order.
func (r *DocumentRepository) SaveRevision(ctx context.Context, rev domain.DocumentRevision) (domain.DocumentRevision, error) {
	if err := ensureID(&rev.ID); err != nil {
		return domain.DocumentRevision{}, err
	}
	if rev.RevisionNumber < 1 {
		return domain.DocumentRevision{}, fmt.Errorf(
			"postgres: save revision: revision number must be at least 1, got %d", rev.RevisionNumber)
	}

	metadata, err := encodeMetadata(rev.Metadata)
	if err != nil {
		return domain.DocumentRevision{}, err
	}
	extra, err := encodeExtra(rev.Extra)
	if err != nil {
		return domain.DocumentRevision{}, err
	}
	if rev.CreatedAt.IsZero() {
		rev.CreatedAt = time.Now().UTC()
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.DocumentRevision{}, fmt.Errorf("postgres: begin save revision: %w", err)
	}
	// Rollback is a no-op once the transaction is committed.
	defer func() { _ = tx.Rollback(ctx) }()

	const insertRevision = `
insert into document_revisions (id, document_id, revision_number, metadata, extra, created_at)
values ($1, $2, $3, $4, $5, $6)
returning created_at`

	if err := tx.QueryRow(ctx, insertRevision,
		string(rev.ID),
		string(rev.DocumentID),
		rev.RevisionNumber,
		metadata,
		extra,
		rev.CreatedAt,
	).Scan(&rev.CreatedAt); err != nil {
		return domain.DocumentRevision{}, fmt.Errorf("postgres: insert document revision: %w", err)
	}

	const insertPage = `
insert into document_revision_pages (revision_id, page_id, position, rotation)
values ($1, $2, $3, $4)`

	for position, ref := range rev.PageRefs {
		if _, err := tx.Exec(ctx, insertPage,
			string(rev.ID),
			string(ref.PageID),
			position,
			ref.Rotation,
		); err != nil {
			return domain.DocumentRevision{}, fmt.Errorf(
				"postgres: insert revision page at position %d: %w", position, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.DocumentRevision{}, fmt.Errorf("postgres: commit save revision: %w", err)
	}
	return rev, nil
}

// LatestRevision returns the highest-numbered revision of a document with its
// page references in order, or ports.ErrNotFound when the document has no
// revisions.
func (r *DocumentRepository) LatestRevision(ctx context.Context, docID domain.ID) (domain.DocumentRevision, error) {
	query := `select ` + revisionColumns + `
		from document_revisions
		where document_id = $1
		order by revision_number desc
		limit 1`

	rev, err := scanRevision(r.pool.QueryRow(ctx, query, string(docID)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DocumentRevision{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.DocumentRevision{}, fmt.Errorf("postgres: get latest revision: %w", err)
	}
	return r.loadRevisionPages(ctx, rev)
}

// GetRevision returns one revision by its ID with its page references in
// order, or ports.ErrNotFound.
func (r *DocumentRepository) GetRevision(ctx context.Context, id domain.ID) (domain.DocumentRevision, error) {
	query := `select ` + revisionColumns + `
		from document_revisions
		where id = $1`

	rev, err := scanRevision(r.pool.QueryRow(ctx, query, string(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DocumentRevision{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.DocumentRevision{}, fmt.Errorf("postgres: get revision: %w", err)
	}
	return r.loadRevisionPages(ctx, rev)
}

// loadRevisionPages attaches a revision's ordered page references.
func (r *DocumentRepository) loadRevisionPages(ctx context.Context, rev domain.DocumentRevision) (domain.DocumentRevision, error) {
	const pageQuery = `
select page_id, rotation
from document_revision_pages
where revision_id = $1
order by position`

	rows, err := r.pool.Query(ctx, pageQuery, string(rev.ID))
	if err != nil {
		return domain.DocumentRevision{}, fmt.Errorf("postgres: list revision pages: %w", err)
	}
	defer rows.Close()

	rev.PageRefs = make([]domain.PageRef, 0)
	for rows.Next() {
		var (
			pageID   string
			rotation int
		)
		if err := rows.Scan(&pageID, &rotation); err != nil {
			return domain.DocumentRevision{}, fmt.Errorf("postgres: scan revision page: %w", err)
		}
		rev.PageRefs = append(rev.PageRefs, domain.PageRef{
			PageID:   domain.ID(pageID),
			Rotation: rotation,
		})
	}
	if err := rows.Err(); err != nil {
		return domain.DocumentRevision{}, fmt.Errorf("postgres: list revision pages: %w", err)
	}
	return rev, nil
}

// scanDocument reads one documents row.
func scanDocument(row rowScanner) (domain.Document, error) {
	var (
		doc             domain.Document
		id              string
		batchID         string
		status          string
		filedRevisionID sql.NullString
	)

	if err := row.Scan(&id, &batchID, &status, &doc.Title, &doc.FiledPath, &filedRevisionID, &doc.CreatedAt, &doc.UpdatedAt); err != nil {
		return domain.Document{}, err
	}

	doc.ID = domain.ID(id)
	doc.BatchID = domain.ID(batchID)
	doc.Status = domain.DocumentStatus(status)
	doc.FiledRevisionID = domain.ID(filedRevisionID.String)
	return doc, nil
}

// sqlNullID wraps an empty domain ID as SQL NULL (older rows are nullable).
func sqlNullID(id domain.ID) sql.NullString {
	if id == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: string(id), Valid: true}
}

// scanRevision reads one document_revisions row, leaving PageRefs empty; the
// caller loads pages from document_revision_pages.
func scanRevision(row rowScanner) (domain.DocumentRevision, error) {
	var (
		rev            domain.DocumentRevision
		id             string
		documentID     string
		revisionNumber int
		metadata       []byte
		extra          []byte
	)

	if err := row.Scan(&id, &documentID, &revisionNumber, &metadata, &extra, &rev.CreatedAt); err != nil {
		return domain.DocumentRevision{}, err
	}

	rev.ID = domain.ID(id)
	rev.DocumentID = domain.ID(documentID)
	rev.RevisionNumber = revisionNumber

	decoded, err := decodeMetadata(metadata)
	if err != nil {
		return domain.DocumentRevision{}, err
	}
	rev.Metadata = decoded

	if rev.Extra, err = decodeExtra(extra); err != nil {
		return domain.DocumentRevision{}, err
	}
	return rev, nil
}
