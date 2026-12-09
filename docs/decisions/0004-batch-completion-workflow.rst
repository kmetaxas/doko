0004 — Batch completion workflow
================================

Status
   Accepted

Context
-------

Documents are scanned in a first pass, then the whole stack is turned upside
down and scanned again. The system cannot know in advance how many scans will
arrive, and the second pass may contain many blank pages.

Decision
--------

Incoming files accumulate in a scan batch staging area until the user
explicitly selects **Finish scanning**. Doko then analyzes the complete batch
(orientation, blank pages, front/back pairing, page order, document
boundaries, classification) and the user reviews the result before any filing
or source deletion occurs.

Consequences
------------

- A batch may contain any number of scans; no fixed page or file count is
  assumed.
- No timeout closes a batch automatically.
- Blank pages are preserved in originals even when omitted from derived
  documents.
- Reopening a batch invalidates its previous proposal and triggers fresh
  analysis.
