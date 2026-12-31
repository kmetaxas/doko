Interfaces
==========

There are three ways to interact with Doko. The application core holds as much
logic as possible in reusable services; each interface handles only its
interaction concerns. Duplication is avoided by sharing those services.

CLI
---

The CLI aims for operational completeness:

- Manage sources, entities, taxonomy, and routing.
- Import files and manage scan batches.
- Search and inspect documents.
- Review classifications and page groupings.
- Retry jobs and reprocess documents.
- Preview filing and configuration changes.
- Rebuild, repair, and prune alternate filesystem views.
- Export documents and inspect audit history.
- Diagnose database, storage, and provider health.

**Default client mode:** the CLI calls the running REST API, simplifying remote
access and centralized credentials. Server handlers invoke the same application
services as the Web UI. Any later direct/local mode must call those services
too, not reimplement operations.

REST API
--------

Versioned endpoints for sources, batches, documents, reviews, jobs, search, and
configuration.

Long-running operations return job identifiers. Mutating requests support
idempotency and revision checks to prevent duplicate work or overwriting
another user's review.

Web UI
------

Echo serves the Web UI with server-rendered HTML initially, adding JavaScript
where needed for page manipulation.

Primary screens:

- Inbox and processing status.
- Batch reconstruction/review.
- Classification approval.
- Search and document viewer.
- Sources, entities, and routing.
- Failed jobs and diagnostics.

Embedding and override
----------------------

Templates and static assets are embedded in the binary. An explicit trusted
disk directory may replace the embedded UI bundle. Document storage must never
be mixed with template overrides.
