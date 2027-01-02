Doko documentation
==================

Doko is a document management system that uses AI to classify, describe, and
organize incoming scanned documents. It monitors configured locations for new
files, extracts their text, proposes how pages group into logical documents,
classifies each document, and files it into a predictable, configurable folder
structure.

.. toctree::
   :maxdepth: 1
   :caption: User guide

   user/index

This documentation describes the architecture and design of Doko. It is a
living specification: implementers should keep it aligned with the code, and
record significant decisions under :doc:`decisions/index`.

.. toctree::
   :maxdepth: 2
   :caption: Architecture and design

   architecture
   document-model
   ingestion-and-processing
   scan-batches
   scan-reconstruction
   classification-and-routing
   views
   search
   opencloud
   interfaces
   deployment
   security-and-operations
   implementation-plan
   decisions/index

Guiding principles
------------------

- **Files belong on filesystems.** Document binaries are never stored in the
  database. PostgreSQL holds metadata, extracted text, descriptions, vectors,
  page references, jobs, and audit history.
- **AI proposes, the application disposes.** Models return structured
  proposals only; deterministic application logic validates and executes
  every action.
- **Review before commit.** Ambiguous classification or page grouping stops for
  human review rather than guessing.
- **Originals are immutable.** Processing generates derived documents but never
  modifies or destroys the source scans.
- **One core, three faces.** The CLI, REST API, and Web UI all call the same
  application services.
