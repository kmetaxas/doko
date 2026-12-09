0003 — Hosted AI is permitted
=============================

Status
   Accepted

Context
-------

Good OCR and classification results are hard to achieve without the current
generation of hosted models. Requiring fully local processing would raise the
bar for quality and deployment significantly.

Decision
--------

OCR, classification, and embedding adapters may use hosted providers. Local
processing remains possible but is not a requirement.

Consequences
------------

- Provider credentials stay outside ordinary configuration exports.
- Provider/model versions are recorded for reproducibility.
- Provider policies control which documents may leave the machine, with
  separate controls for OCR, classification, and embedding.
- Document content is never logged or sent to telemetry.
