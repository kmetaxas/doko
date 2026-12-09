-- Semantic search: a pgvector embedding per chunk. The vector dimension is
-- fixed at 768 to match nomic-embed-text (the configured embedding model).
create extension if not exists vector;

create table if not exists chunk_embeddings (
    chunk_id   text primary key references chunks (id) on delete cascade,
    model      text not null,
    dimensions integer not null,
    embedding  vector(768),
    created_at timestamptz not null default now()
);

create index if not exists chunk_embeddings_hnsw
    on chunk_embeddings using hnsw (embedding vector_cosine_ops);
