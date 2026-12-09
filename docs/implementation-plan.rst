Implementation plan
====================

Phases
------

Phase 1 — Prove the risky parts
~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~

Create an approved, anonymized fixture corpus covering:

- Separate front/back scans in both back-page orders.
- Blank backs, missing pages, and count mismatches.
- Several documents in one scan.
- Personal/business ambiguity.
- Mixed languages and poor scan quality.
- Digitally signed, encrypted, and malformed PDFs.

Evaluate PDF assembly, rendering/OCR quality, classification accuracy, page
grouping, latency, and provider cost.

**Gate:** every page remains traceable; uncertain cases stop for review;
originals remain unchanged.

Phase 2 — Reliable foundation
~~~~~~~~~~~~~~~~~~~~~~~~~~~~~

Implement managed storage, the PostgreSQL schema, job processing, local
ingestion, document provenance, basic CLI/API, and keyword search.

Phase 3 — AI and review
~~~~~~~~~~~~~~~~~~~~~~~~

Add extraction/OCR adapters, classification proposals, entity resolution,
routing previews, approval workflows, and safe publication.

Phase 4 — Scan reconstruction and semantic search
~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~

Add batch pairing, page review, logical-document assembly, embeddings, and
hybrid search.

Phase 5 — Complete operations
~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~

Add SFTP, remaining Web UI/CLI parity, access controls, observability,
backup/restore, and recovery hardening.

Verification strategy
---------------------

Automated tests should cover:

- Domain rules.
- Real PostgreSQL integration.
- Connector behavior.
- Filesystem failures.
- Crash recovery.
- Concurrent approvals.
- Interface parity.

Live AI evaluation is separate from deterministic unit tests.

PDF and OCR
-----------

- **PDF manipulation:** evaluate ``pdfcpu`` first, verifying that Doko builds
  with CGO disabled, page ordering and rotation are correct, scanner PDFs
  survive processing, and malformed or encrypted files fail safely. PDF
  assembly does not by itself establish OCR, rendering, or high-quality text
  extraction.
- **PdfCraft fallback:** if ``pdfcpu`` is insufficient, integrate PdfCraft
  through a bounded CLI interface executing application-approved operations.
  Keep the adapter behind the same PDF interface so the core does not depend
  on PdfCraft.
- **OCR:** prefer an external OCR executable or hosted service plus a PDF
  rasterizer. Tesseract's CLI can produce text, word positions/confidence, and
  searchable PDFs. Using it as a subprocess avoids CGO inside Doko but
  introduces an external native dependency. A searchable PDF text layer is
  optional; database text indexing remains required.
