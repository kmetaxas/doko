-- Doko PostgreSQL schema, version 1.
--
-- Identifier convention: every identifier column is `text` and holds the UUID
-- string produced by the domain layer (domain.NewID). Keeping ids as text
-- avoids a second identifier representation in the adapter and keeps the
-- domain the single authority on id format.
--
-- Duration convention: sources.poll_interval stores a Go duration string such
-- as '30s' or '5m'. Durations do not round-trip through an integer number of
-- seconds without loss, so the canonical string form is stored instead.
--
-- TODO(embeddings): a later migration adds pgvector support (for example an
-- `embedding vector(1536)` column on assets plus an HNSW index). This schema
-- deliberately does not depend on the pgvector extension yet; no embeddings
-- are stored in this increment.

create table if not exists sources (
    id               text primary key,
    name             text not null,
    kind             text not null,
    path             text not null,
    poll_interval    text not null,
    include_patterns jsonb not null default '[]'::jsonb,
    exclude_patterns jsonb not null default '[]'::jsonb,
    recursive        boolean not null default false,
    copy_mode        text not null,
    routing_profile  text not null,
    scan_batch_mode  boolean not null default false,
    created_at       timestamptz not null default now(),
    updated_at       timestamptz not null default now()
);

create table if not exists assets (
    id         text primary key,
    sha256     text not null,
    size       bigint not null,
    mime_type  text not null,
    path       text not null,
    created_at timestamptz not null default now(),
    constraint assets_sha256_key unique (sha256)
);

create table if not exists ingestions (
    id          text primary key,
    source_id   text not null references sources (id) on delete cascade,
    source_path text not null,
    asset_id    text not null references assets (id) on delete restrict,
    occurred_at timestamptz not null default now()
);

create index if not exists ingestions_source_idx
    on ingestions (source_id, occurred_at);

create index if not exists ingestions_asset_idx
    on ingestions (asset_id);

create table if not exists scan_batches (
    id          text primary key,
    source_id   text not null references sources (id) on delete cascade,
    status      text not null,
    created_at  timestamptz not null default now(),
    finished_at timestamptz
);

create index if not exists scan_batches_source_idx
    on scan_batches (source_id);

-- A source may have at most one batch currently collecting. This is what lets
-- BatchRepository.OpenForSource identify the open batch unambiguously.
create unique index if not exists scan_batches_one_collecting_per_source
    on scan_batches (source_id) where status = 'collecting';

create table if not exists source_pages (
    id               text primary key,
    asset_id         text not null references assets (id) on delete cascade,
    number           integer not null,
    blank            boolean not null default false,
    rotation_degrees integer not null default 0,
    constraint source_pages_asset_number_key unique (asset_id, number)
);

create index if not exists source_pages_asset_idx
    on source_pages (asset_id);

create table if not exists documents (
    id         text primary key,
    batch_id   text not null references scan_batches (id) on delete cascade,
    status     text not null,
    title      text not null default '',
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

create index if not exists documents_batch_idx
    on documents (batch_id);

create table if not exists document_revisions (
    id              text primary key,
    document_id     text not null references documents (id) on delete cascade,
    revision_number integer not null,
    metadata        jsonb not null default '{}'::jsonb,
    created_at      timestamptz not null default now(),
    constraint document_revisions_document_number_key
        unique (document_id, revision_number)
);

create table if not exists document_revision_pages (
    revision_id text not null references document_revisions (id) on delete cascade,
    page_id     text not null references source_pages (id) on delete cascade,
    position    integer not null,
    rotation    integer not null default 0,
    constraint document_revision_pages_pkey primary key (revision_id, position)
);

create index if not exists document_revision_pages_page_idx
    on document_revision_pages (page_id);

create table if not exists classifications (
    id             text primary key,
    document_id    text not null references documents (id) on delete cascade,
    metadata       jsonb not null default '{}'::jsonb,
    evidence       jsonb not null default '[]'::jsonb,
    ambiguities    jsonb not null default '[]'::jsonb,
    model          text not null,
    prompt_version text not null,
    confidence     double precision not null default 0,
    status         text not null,
    created_at     timestamptz not null default now()
);

create index if not exists classifications_document_idx
    on classifications (document_id, created_at);
