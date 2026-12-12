-- Filing categories, arranged as a tree via parent_id (NULL = root).
create table if not exists categories (
    id         text primary key,
    name       text not null,
    parent_id  text references categories (id) on delete restrict,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

create index if not exists categories_parent_idx on categories (parent_id);
