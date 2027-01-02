-- OpenCloud integration, part 1: filing destinations, durable filing
-- operations, document storage references, and ingestion acquisition
-- bookkeeping.
--
-- Sources switch from copy_mode to explicit completion semantics and gain a
-- settings jsonb for type-specific blocks (connection name, space id). The
-- copy_mode column is dropped: sources are re-seeded from configuration at
-- startup, and the completion action replaces it.

alter table sources drop column copy_mode;

alter table sources add column completion_action text not null default 'archive';
alter table sources add column archive_path text not null default '.processed';
alter table sources add column settings jsonb not null default '{}'::jsonb;

-- Registry of filing destinations ever used, so filed documents stay
-- resolvable after the active destination in configuration changes. Only
-- secret-free locator information is stored; credentials stay out of band.
create table if not exists filing_destinations (
    id         text primary key,
    kind       text not null,
    locator    jsonb not null default '{}'::jsonb,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

-- Durable storage reference for every filed document. This is the
-- destination-neutral identity that lets Doko retrieve the PDF without
-- trusting a path: the destination id selects the adapter, ref is opaque.
create table if not exists document_locations (
    document_id     text primary key references documents (id) on delete cascade,
    destination_id  text not null references filing_destinations (id),
    ref             text not null,
    ref_version     integer not null default 1,
    original_path   text not null default '',
    last_known_path text not null default '',
    sha256          text not null default '',
    size            bigint not null default 0,
    etag            text not null default '',
    state           text not null default 'ok',
    observed_at     timestamptz,
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now()
);

-- Filing operation journal. Publication to a destination cannot join the
-- database transaction that marks a document filed, so each publish is a
-- durably recorded operation with frozen inputs that interrupted filings are
-- recovered from. One active operation per document is enforced; terminal
-- states (filed, conflict) release the document for a future operation.
create table if not exists filing_operations (
    id             text primary key,
    document_id    text not null references documents (id) on delete cascade,
    revision_id    text not null,
    asset_id       text not null,
    asset_sha256   text not null,
    asset_size     bigint not null,
    destination_id text not null references filing_destinations (id),
    rel_path       text not null,
    stage_ref      text not null default '',
    remote_ref     text not null default '',
    state          text not null,
    attempts       integer not null default 0,
    last_error     text not null default '',
    created_at     timestamptz not null default now(),
    updated_at     timestamptz not null default now()
);

create index if not exists filing_operations_document_idx
    on filing_operations (document_id);

create unique index if not exists filing_operations_one_active_per_document
    on filing_operations (document_id)
    where state not in ('filed', 'conflict');

-- Ingestion acquisition bookkeeping: a stable acquisition key makes retried
-- ingestions idempotent (one acquisition per remote item version), while
-- distinct occurrences of identical bytes keep their own rows. Candidate
-- identity/version and completion state let the ingester decide, durably,
-- whether a candidate still needs acquiring and what happened to its source.
alter table ingestions add column acquisition_key  text;
alter table ingestions add column candidate_ref     text not null default '';
alter table ingestions add column candidate_version text not null default '';
alter table ingestions add column completion_action text not null default '';
alter table ingestions add column completion_done   boolean not null default false;
alter table ingestions add column archive_ref       text not null default '';

create unique index if not exists ingestions_acquisition_key
    on ingestions (acquisition_key)
    where acquisition_key is not null and acquisition_key <> '';
