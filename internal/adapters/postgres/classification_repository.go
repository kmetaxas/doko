package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// classificationColumns is the column list every classification query selects,
// in the order scanClassification expects.
const classificationColumns = `id, document_id, metadata, extra, evidence, ambiguities,
	model, prompt_version, confidence, status, created_at`

// ClassificationRepository persists domain.Classification values in the
// classifications table.
type ClassificationRepository struct {
	pool *pgxpool.Pool
}

// NewClassificationRepository builds a classification repository over a
// connection pool.
func NewClassificationRepository(pool *pgxpool.Pool) *ClassificationRepository {
	return &ClassificationRepository{pool: pool}
}

var _ ports.ClassificationRepository = (*ClassificationRepository)(nil)

// Save inserts a classification. An empty ID is assigned a new identifier and a
// zero CreatedAt becomes the current time.
func (r *ClassificationRepository) Save(ctx context.Context, classification domain.Classification) (domain.Classification, error) {
	if err := ensureID(&classification.ID); err != nil {
		return domain.Classification{}, err
	}
	metadata, err := encodeMetadata(classification.Metadata)
	if err != nil {
		return domain.Classification{}, err
	}
	extra, err := encodeExtra(classification.Extra)
	if err != nil {
		return domain.Classification{}, err
	}
	evidence, err := encodeStrings(classification.Evidence)
	if err != nil {
		return domain.Classification{}, err
	}
	ambiguities, err := encodeStrings(classification.Ambiguities)
	if err != nil {
		return domain.Classification{}, err
	}

	if classification.CreatedAt.IsZero() {
		classification.CreatedAt = time.Now().UTC()
	}

	const query = `
insert into classifications (
    id, document_id, metadata, extra, evidence, ambiguities,
    model, prompt_version, confidence, status, created_at
) values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
returning ` + classificationColumns

	saved, err := scanClassification(r.pool.QueryRow(ctx, query,
		string(classification.ID),
		string(classification.DocumentID),
		metadata,
		extra,
		evidence,
		ambiguities,
		classification.Model,
		classification.PromptVersion,
		classification.Confidence,
		string(classification.Status),
		classification.CreatedAt,
	))
	if err != nil {
		return domain.Classification{}, fmt.Errorf("postgres: save classification: %w", err)
	}
	return saved, nil
}

// ListByDocument returns the classifications of a document ordered by
// creation time.
func (r *ClassificationRepository) ListByDocument(ctx context.Context, documentID domain.ID) ([]domain.Classification, error) {
	query := `select ` + classificationColumns + `
		from classifications
		where document_id = $1
		order by created_at`

	rows, err := r.pool.Query(ctx, query, string(documentID))
	if err != nil {
		return nil, fmt.Errorf("postgres: list classifications: %w", err)
	}
	defer rows.Close()

	classifications := make([]domain.Classification, 0)
	for rows.Next() {
		classification, err := scanClassification(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan classification: %w", err)
		}
		classifications = append(classifications, classification)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list classifications: %w", err)
	}
	return classifications, nil
}

// scanClassification reads one classifications row.
func scanClassification(row rowScanner) (domain.Classification, error) {
	var (
		classification domain.Classification
		id             string
		documentID     string
		metadata       []byte
		extra          []byte
		evidence       []byte
		ambiguities    []byte
		status         string
	)

	if err := row.Scan(
		&id,
		&documentID,
		&metadata,
		&extra,
		&evidence,
		&ambiguities,
		&classification.Model,
		&classification.PromptVersion,
		&classification.Confidence,
		&status,
		&classification.CreatedAt,
	); err != nil {
		return domain.Classification{}, err
	}

	classification.ID = domain.ID(id)
	classification.DocumentID = domain.ID(documentID)
	classification.Status = domain.ClassificationStatus(status)

	decodedMetadata, err := decodeMetadata(metadata)
	if err != nil {
		return domain.Classification{}, err
	}
	classification.Metadata = decodedMetadata

	if classification.Extra, err = decodeExtra(extra); err != nil {
		return domain.Classification{}, err
	}

	if classification.Evidence, err = decodeStrings(evidence); err != nil {
		return domain.Classification{}, err
	}
	if classification.Ambiguities, err = decodeStrings(ambiguities); err != nil {
		return domain.Classification{}, err
	}
	return classification, nil
}
