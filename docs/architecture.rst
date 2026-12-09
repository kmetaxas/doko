Architecture
============

Doko is a **modular monolith**: a single Go application with clearly separated
layers, rather than a set of microservices. This keeps operational complexity
low while preserving clean boundaries for testing and future extraction.

Summary of decisions
--------------------

.. list-table::
   :header-rows: 1

   * - Area
     - Decision
   * - Application
     - One Go binary; no CGO in Doko
   * - Architecture
     - Modular monolith, not microservices
   * - Interfaces
     - CLI, REST API, and Web UI share application services
   * - HTTP
     - Echo for REST and the Web UI
   * - UI packaging
     - Embedded templates/assets, with an explicit disk override
   * - Database
     - PostgreSQL with ``pgvector``
   * - File storage
     - Immutable originals plus generated documents in managed storage
   * - Processing
     - Durable background jobs persisted in PostgreSQL
   * - PDF manipulation
     - Evaluate ``pdfcpu`` first; PdfCraft adapter if needed
   * - OCR
     - Pluggable external process or hosted service; not linked through CGO
   * - AI authority
     - Structured proposals only; no unrestricted filesystem tools
   * - Automation
     - Automatic filing when validated; review when ambiguous

"One binary" means one Doko application binary, not a fully self-contained
deployment: PostgreSQL, AI, and OCR capabilities still run somewhere. In
particular, AI processing is permitted to use hosted providers (see
:doc:`classification-and-routing` and :doc:`security-and-operations`).

Layer structure
---------------

.. code-block:: text

   CLI                 REST API              Web UI
    │                     │                     │
    └─────────────────────┼─────────────────────┘
                          │
                 Application services
         ingestion · batches · classification · filing
            search · review · configuration · jobs
                          │
                     Domain rules
                          │
                Infrastructure adapters
         PostgreSQL · filesystem · SFTP · PDF · OCR · AI

The dependency rule is strict: business rules must not depend on Echo,
command-line parsing, or any particular AI provider. Approving a classification
invokes the same application operation whether the request arrives through the
CLI, the REST API, or a browser form.

Proposed repository layout
--------------------------

.. code-block:: text

   cmd/doko/                  executable and dependency wiring
   internal/
     domain/                  document, batch, routing, and review rules
     app/                     shared application services
     ports/                   interfaces required by application services
     adapters/
       postgres/
       filestore/
       sources/local/
       sources/sftp/
       pdf/
       ocr/
       ai/
     jobs/                    worker orchestration
     transport/
       cli/
       httpapi/
       web/
     migrations/
   web/
     templates/
     static/
   docs/

Keep packages focused rather than introducing an interface for every type.
The core is reusable across Doko's interfaces; a public Go library can be
extracted later if external consumers actually need one.

Concurrency and ownership
-------------------------

- **Background jobs** are claimed atomically with expiring worker leases.
- **Stage-specific concurrency limits** bound how many OCR, AI, or filing
  operations run at once.
- **Optimistic revision checks** prevent two reviewers from overwriting each
  other's decisions, and idempotency keys prevent duplicate side effects.
