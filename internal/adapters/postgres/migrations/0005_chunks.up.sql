-- Searchable document text. Each chunk is one page's extracted text or the
-- document's AI title/description. Keyword search uses PostgreSQL full-text
-- search (the 'simple' configuration, which is language-agnostic — documents
-- may be in French, German, English, or a mix).
--
-- TODO(embeddings): a later migration adds a vector column (pgvector) and an
-- HNSW index on these chunks for semantic search.
create table if not exists chunks (
    id          text primary key,
    document_id text not null references documents (id) on delete cascade,
    kind        text not null,
    chunk_index integer not null,
    text        text not null,
    page_refs   jsonb not null default '[]'::jsonb,
    tsv         tsvector generated always as (to_tsvector('simple', text)) stored,
    created_at  timestamptz not null default now(),
    constraint chunks_document_kind_index_key unique (document_id, kind, chunk_index)
);

create index if not exists chunks_tsv_idx on chunks using gin (tsv);
create index if not exists chunks_document_idx on chunks (document_id);
