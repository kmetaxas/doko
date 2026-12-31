-- Alternate filesystem views (category-first view) of filed documents.
--
-- The canonical filed documents stay authoritative; view entries are derived,
-- rebuildable objects. The view_entries table is the ownership record that
-- makes rebuilds and prunes safe: only objects with a matching record may be
-- replaced or removed.

-- Record which revision a document was published from, so view rebuilds use
-- the approved revision even if newer revisions exist later.
alter table documents add column filed_revision_id text references document_revisions (id) on delete set null;

create table if not exists view_entries (
    id          text primary key,
    document_id text not null references documents (id) on delete cascade,
    view        text not null,
    root        text not null,
    rel_path    text not null,
    mode        text not null,
    target      text not null default '',
    fingerprint text not null default '',
    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now(),
    -- One filesystem location carries exactly one entry, so a conflicting
    -- save fails loudly instead of silently stealing another object.
    unique (view, root, rel_path)
);

create index if not exists view_entries_view_idx on view_entries (view);
