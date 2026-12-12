-- Removing a source must not delete the documents produced from it. A source is
-- only an ingestion origin; filed documents are the durable product. Break the
-- delete-cascade chain sources -> scan_batches -> documents by setting a batch's
-- source to NULL when its source is removed, instead of deleting the batch.
--
-- Ingestions still cascade-delete: they are per-source bookkeeping that loses
-- meaning once the source is gone, and they do not reference documents.

alter table scan_batches alter column source_id drop not null;

alter table scan_batches drop constraint scan_batches_source_id_fkey;

alter table scan_batches add constraint scan_batches_source_id_fkey
    foreign key (source_id) references sources (id) on delete set null;
