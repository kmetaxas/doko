-- Persist reconstruction uncertainty and review notes on the batch, so the
-- review surface can show why a batch needs attention.
alter table scan_batches
    add column if not exists notes jsonb not null default '[]'::jsonb;
