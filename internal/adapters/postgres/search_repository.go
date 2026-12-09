package postgres

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// SearchRepository stores and queries searchable document chunks.
type SearchRepository struct {
	pool *pgxpool.Pool
}

// NewSearchRepository builds a search repository over a connection pool.
func NewSearchRepository(pool *pgxpool.Pool) *SearchRepository {
	return &SearchRepository{pool: pool}
}

var _ ports.SearchRepository = (*SearchRepository)(nil)

// IndexChunks inserts chunks. The tsvector column is generated from text.
func (r *SearchRepository) IndexChunks(ctx context.Context, chunks []domain.Chunk) error {
	const query = `
insert into chunks (id, document_id, kind, chunk_index, text, page_refs)
values ($1, $2, $3, $4, $5, $6)
on conflict (document_id, kind, chunk_index) do update set
    text = excluded.text,
    page_refs = excluded.page_refs`

	for _, c := range chunks {
		if err := ensureID(&c.ID); err != nil {
			return err
		}
		pageRefs, err := encodeStrings(idStrings(c.PageRefs))
		if err != nil {
			return err
		}
		if _, err := r.pool.Exec(ctx, query,
			string(c.ID),
			string(c.DocumentID),
			string(c.Kind),
			c.Index,
			c.Text,
			pageRefs,
		); err != nil {
			return fmt.Errorf("postgres: index chunk: %w", err)
		}
	}
	return nil
}

// ClearDocument removes all chunks for a document.
func (r *SearchRepository) ClearDocument(ctx context.Context, documentID domain.ID) error {
	if _, err := r.pool.Exec(ctx, `delete from chunks where document_id = $1`, string(documentID)); err != nil {
		return fmt.Errorf("postgres: clear chunks: %w", err)
	}
	return nil
}

// Search returns matching chunks ordered by relevance, with a headline snippet.
// It uses the 'simple' text-search configuration (language-agnostic).
func (r *SearchRepository) Search(ctx context.Context, query string, limit int) ([]domain.SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []domain.SearchHit{}, nil
	}

	const sql = `
select c.id, c.document_id, c.kind, c.page_refs,
       ts_headline('simple', c.text, plainto_tsquery('simple', $1),
                   'StartSel=<mark>, StopSel=</mark>, MaxWords=40, MinWords=20') as snippet,
       ts_rank(c.tsv, plainto_tsquery('simple', $1)) as rank,
       d.title
from chunks c
join documents d on d.id = c.document_id
where c.tsv @@ plainto_tsquery('simple', $1)
order by rank desc
limit $2`

	rows, err := r.pool.Query(ctx, sql, query, limit)
	if err != nil {
		return nil, fmt.Errorf("postgres: search: %w", err)
	}
	defer rows.Close()

	var hits []domain.SearchHit
	for rows.Next() {
		hit, err := scanSearchHit(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan search hit: %w", err)
		}
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: search: %w", err)
	}
	return hits, nil
}

func scanSearchHit(row rowScanner) (domain.SearchHit, error) {
	var (
		hit      domain.SearchHit
		chunkID  string
		docID    string
		kind     string
		pageRefs []byte
	)
	if err := row.Scan(&chunkID, &docID, &kind, &pageRefs, &hit.Snippet, &hit.Rank, &hit.Title); err != nil {
		return domain.SearchHit{}, err
	}
	hit.ChunkID = domain.ID(chunkID)
	hit.DocumentID = domain.ID(docID)
	hit.Kind = domain.ChunkKind(kind)

	ids, err := decodeStrings(pageRefs)
	if err != nil {
		return domain.SearchHit{}, err
	}
	hit.PageRefs = stringIDs(ids)
	return hit, nil
}

// idStrings converts []domain.ID to []string.
func idStrings(ids []domain.ID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = string(id)
	}
	return out
}

// stringIDs converts []string to []domain.ID.
func stringIDs(ids []string) []domain.ID {
	out := make([]domain.ID, len(ids))
	for i, id := range ids {
		out[i] = domain.ID(id)
	}
	return out
}

// IndexEmbeddings stores embeddings for chunks (upsert by chunk id).
func (r *SearchRepository) IndexEmbeddings(ctx context.Context, embeddings []domain.Embedding) error {
	const query = `
insert into chunk_embeddings (chunk_id, model, dimensions, embedding)
values ($1, $2, $3, $4::vector)
on conflict (chunk_id) do update set
    model = excluded.model,
    dimensions = excluded.dimensions,
    embedding = excluded.embedding`

	for _, e := range embeddings {
		if _, err := r.pool.Exec(ctx, query,
			string(e.ChunkID),
			e.Model,
			e.Dimensions,
			vectorString(e.Vector),
		); err != nil {
			return fmt.Errorf("postgres: index embedding: %w", err)
		}
	}
	return nil
}

// VectorSearch returns chunks nearest to the query vector by cosine similarity,
// ordered most-similar first.
func (r *SearchRepository) VectorSearch(ctx context.Context, vector []float32, limit int) ([]domain.SearchHit, error) {
	if len(vector) == 0 {
		return []domain.SearchHit{}, nil
	}

	const sql = `
select c.id, c.document_id, c.kind, c.page_refs,
       left(c.text, 300) as snippet,
       1 - (e.embedding <=> $1::vector) as rank,
       d.title
from chunk_embeddings e
join chunks c on c.id = e.chunk_id
join documents d on d.id = c.document_id
order by e.embedding <=> $1::vector
limit $2`

	rows, err := r.pool.Query(ctx, sql, vectorString(vector), limit)
	if err != nil {
		return nil, fmt.Errorf("postgres: vector search: %w", err)
	}
	defer rows.Close()

	var hits []domain.SearchHit
	for rows.Next() {
		hit, err := scanSearchHit(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan vector hit: %w", err)
		}
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: vector search: %w", err)
	}
	return hits, nil
}

// vectorString renders a float32 slice in pgvector's text format, e.g.
// "[1,2,3]".
func vectorString(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, f := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(f), 'f', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}
