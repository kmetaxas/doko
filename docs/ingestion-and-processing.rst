Ingestion and processing
========================

Incoming document monitoring
----------------------------

Each source defines:

- Connector: local directory (``localfs``) or OpenCloud space directory
  (``opencloud``); see :doc:`opencloud` for the remote variant.
- Inclusion/exclusion patterns and recursion.
- Polling interval and file-readiness rules.
- Completion policy: ``keep`` (remote default), ``archive`` (move into a
  hidden ``.processed`` directory; local default), or ``delete``
  (explicit opt-in only).
- Scan-batch mode.
- Permitted processing providers.
- Destination routing profile.

Ingestion flow
--------------

1. Discover a candidate.
2. Wait until it appears complete.
3. Copy it into private staging while calculating a checksum.
4. Verify that the source did not change during acquisition.
5. Persist the managed original and ingestion record.
6. Queue processing.
7. Perform source cleanup only when the configured completion condition is met.

Prefer a producer convention such as uploading under a temporary name and
renaming when complete. Stable size/modification time is a fallback, not proof.

For local sources, filesystem notifications can improve responsiveness, but
periodic reconciliation remains authoritative. SFTP uses polling, verified host
keys, and separate credentials.

Safety rules
------------

- Exclude staging, managed storage, and filing destinations from monitoring
  loops.
- Never follow source symlinks outside permitted roots.
- Record repeated ingestion occurrences even when bytes are deduplicated.
- Do not delete changed source files: remote completion verifies the
  candidate's identity (resource id and etag) before any destructive
  action and refuses when the file changed.
- Remote originals are never pruned by Doko; retention at the remote
  system is the operator's decision.

Text extraction policy
----------------------

``ocr.text_layer_policy`` controls when text embedded in an incoming PDF is
trusted over OCR:

- ``always_ocr`` (the default) rasterizes and OCRs every page. Safe: OCR
  quality is uniform and predictable, at the cost of re-recognizing
  digitally born pages.
- ``prefer_embedded`` inspects each page's embedded text layer first
  (Poppler ``pdftotext``) and uses it verbatim when it passes a
  conservative usability gate: enough content and words to be prose, and no
  meaningful share of garbage characters. Inspection failure or an unusable
  layer falls back to OCR, so a picky gate can never lose a page.

With ``ocr.searchable_pdf`` enabled, the OCR pass also produces each page's
invisible text layer (a text-only PDF from the same single tesseract
invocation). When a document is assembled for filing, the layers are
stamped over the original pages: the filed PDF looks exactly the same but
is full-text searchable. Pages whose text came from the embedded layer need
no overlay — they are searchable already.

Processing pipeline
-------------------

.. code-block:: text

   Acquire original
         ↓
   Inspect and inventory pages
         ↓
   Extract usable existing text / OCR missing or poor text
         ↓
   Reconstruct batch order and propose document boundaries
         ↓
   Validate or review page grouping
         ↓
   Classify and describe each logical document
         ↓
   Validate or review metadata and route
         ↓
   Generate final document revision
         ↓
   Index text and embeddings
         ↓
   Publish to configured destination
         ↓
   Verify publication and, if permitted, remove source

OCR and classification are complementary: extraction records what the pages
contain, while classification interprets document type, ownership, dates, and
meaning. Classification may also inspect page images when text alone is
insufficient. Neither OCR nor LLM output is treated as unquestionable truth.

Search indexing and filing have separate statuses. An embedding-provider outage
should not prevent keyword search or cause repeated file publication.

Durable execution
-----------------

Use PostgreSQL-backed jobs with:

- Atomic job claiming and expiring worker leases.
- Retry schedules and bounded attempts.
- Stage-specific concurrency limits.
- Explicit permanent-failure/review states.
- Idempotency keys based on inputs and processing versions.

Database transactions cannot atomically commit filesystem or SFTP changes.
Filing therefore uses a recorded operation, temporary output, verification,
publication, and reconciliation after crashes.
