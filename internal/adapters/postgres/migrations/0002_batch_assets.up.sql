-- Associate ingested assets (scans) with their scan batch, preserving arrival
-- order. A batch may contain any number of scans; the system assumes neither a
-- fixed count nor a fixed number of pages per scan.
create table if not exists batch_assets (
    batch_id   text not null references scan_batches (id) on delete cascade,
    asset_id   text not null references assets (id) on delete cascade,
    created_at timestamptz not null default now(),
    constraint batch_assets_batch_asset_key unique (batch_id, asset_id)
);

create index if not exists batch_assets_batch_idx
    on batch_assets (batch_id, created_at);

create index if not exists batch_assets_asset_idx
    on batch_assets (asset_id);
