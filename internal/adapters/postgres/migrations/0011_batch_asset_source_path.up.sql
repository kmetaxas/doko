-- Record the source path of each scan on the batch-asset link, so a batch can
-- show exactly which files were ingested — before and independent of analysis.
-- The ingestion history alone is not enough: it is deleted along with its
-- source, and deduplicated bytes may be ingested from many paths.
alter table batch_assets
    add column if not exists source_path text not null default '';

-- Backfill existing rows from the most recent ingestion of their asset.
update batch_assets ba
set source_path = coalesce((
    select i.source_path
    from ingestions i
    where i.asset_id = ba.asset_id
    order by i.occurred_at desc
    limit 1
), '');
