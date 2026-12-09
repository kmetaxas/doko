-- Persist the filed path (relative to the destination root) on the document
-- so it can be served back without re-deriving the routing path.
alter table documents add column filed_path text not null default '';
