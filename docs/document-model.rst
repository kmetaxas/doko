Document model
==============

A scan file and a logical document are different things. One scan may contain
several letters; one letter may be reconstructed from pages spread across
several scans.

Entities
--------

.. list-table::
   :header-rows: 1

   * - Entity
     - Purpose
   * - Source
     - Monitored location and ingestion policy
   * - Ingestion
     - One observed source-file occurrence
   * - Asset
     - Immutable stored bytes, identified by checksum
   * - Scan batch
     - Related imports collected while a user finishes scanning
   * - Source page
     - Page within an original asset
   * - Document
     - Logical letter, statement, invoice, etc.
   * - Document revision
     - Ordered page references and approved metadata
   * - Extraction
     - Page text, layout information, language, and provenance
   * - Classification run
     - AI proposal, evidence, model, and prompt version
   * - Search chunk
     - Searchable text tied to document revision and pages
   * - Embedding
     - Vector tied to chunk, model, and embedding-space version
   * - Filing operation
     - Destination, policy version, status, and verification
   * - Review task
     - Ambiguity requiring a user decision
   * - Job / audit event
     - Durable processing and operational history

Reversibility and provenance
----------------------------

A document revision references original pages and their order. Producing a
merged PDF creates a **derived asset**; it never replaces the originals.

Every source page must be accounted for exactly once in a proposed
reconstruction unless a user explicitly approves another treatment. Blank pages
may be omitted from derived outputs, but remain preserved and traceable in the
originals.

Ad-hoc metadata
---------------

A document revision also carries an ``extra`` JSONB field for ad-hoc metadata
the classification model chooses per document. Unlike the structured metadata
fields (document type, issuer, dates, and so on), ``extra`` has no fixed schema:
its keys are decided by the model and vary from one document to the next, so it
is stored separately from the predictable fields.

Storage boundary
----------------

- **PostgreSQL** stores metadata, extracted text, descriptions, search chunks,
  embeddings, jobs, configuration, and audit history.
- **Managed filesystem** stores original files and derived PDFs.
- **Configured folder tree** holds published copies of approved documents.

The published tree is a projection, not the sole copy of a document. External
edits there are detected and reconciled, never silently trusted.
