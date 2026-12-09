-- Entity registry and per-page extraction text.
--
-- The source_pages table from 0001 held only structural columns (number, blank,
-- rotation). Extraction (OCR/text) is per page and is stored alongside so that
-- a page carries its searchable content without a separate entity.

create table if not exists entities (
    id          text primary key,
    kind        text not null,
    name        text not null,
    aliases     jsonb not null default '[]'::jsonb,
    identifiers jsonb not null default '[]'::jsonb,
    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now()
);

create index if not exists entities_name_idx on entities (name);

alter table source_pages
    add column if not exists content    text not null default '',
    add column if not exists confidence double precision not null default 0,
    add column if not exists language   text not null default '';
