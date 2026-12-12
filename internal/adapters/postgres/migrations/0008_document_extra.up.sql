-- Ad-hoc, schema-less metadata chosen by the classification model. Unlike the
-- structured `metadata` column, `extra` has no fixed fields: the keys vary per
-- document and are decided by the model, so it is stored in a separate column
-- from the predictable classification fields.
alter table classifications
    add column extra jsonb not null default '{}'::jsonb;

alter table document_revisions
    add column extra jsonb not null default '{}'::jsonb;
