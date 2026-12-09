0002 — Files on the filesystem
==============================

Status
   Accepted

Context
-------

Document binaries (scans and derived PDFs) are large, opaque, and already have
a natural home on disk. Storing them in PostgreSQL would bloat the database,
complicate backups, and offer little value for search (which runs on extracted
text and vectors, not raw PDF bytes).

Decision
--------

Document binaries are never stored in PostgreSQL. PostgreSQL holds metadata,
extracted text, descriptions, vectors, page references, jobs, configuration,
and audit history. Original scans, derived PDFs, and previews live on the
filesystem.

Consequences
------------

- Backups must cover both PostgreSQL and managed assets.
- The published folder tree is a projection; external edits are reconciled,
  not trusted.
- Originals are immutable and identified by checksum.
