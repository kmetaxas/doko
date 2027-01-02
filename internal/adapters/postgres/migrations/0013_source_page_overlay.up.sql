-- Searchable PDFs: the OCR text layer overlay produced for each scanned
-- page in the same single tesseract pass as the text itself. The overlay is
-- a one-page, text-only PDF (no image) stored as a derived asset; it is
-- stamped over the original page when the document is assembled for
-- filing, making the filed PDF searchable without altering its look.
--
-- Nullable: pages extracted before the feature, pages whose text came from
-- the embedded layer (already searchable), and pages whose OCR pass could
-- not produce an overlay have none.

alter table source_pages add column overlay_asset_id uuid;
