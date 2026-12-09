0005 — Scan reconstruction (front/back pairing + document boundaries)
=====================================================================

Status
   Accepted (amended)

Context
-------

Documents are scanned in two physical passes: all fronts first, then the whole
stack is turned over and the backs are scanned (reversed order). Backs of
one-sided sheets are blank, and the number of scan files per pass varies.

Sampling of real scans showed that the scanner **normalizes orientation**:
fronts and backs are both upright, so orientation cannot distinguish them.
Pairing must therefore rely on content and position, not rotation.

Decision
--------

- A per-source **scanner profile** records ``back_order = reversed`` (the known
  physical fact); rotation is not relied on because the scanner normalizes it.
- **Front/back pairing is proposed by the LLM** from page content plus the known
  reversal. The LLM reads every page (text and blank flag) and returns which
  pages pair as a sheet and where documents begin and end. Blank backs are
  paired positionally against the mirrored front.
- Pairing is **validated deterministically**: every page must be assigned to
  exactly one sheet. Unassigned or double-assigned pages stop for review.
- Each resulting document is classified by the existing pipeline, and the whole
  reconstruction (pairing, boundaries, classification) is presented for review
  before any filing.

Consequences
------------

- The OCR adapter does not need orientation detection or rotation.
- Analysis changes from "one asset = one document" to a two-stage flow: extract
  all batch pages, then ask the LLM to reconstruct sheets and documents, then
  classify each document.
- The reconstruction prompt is versioned and its output schema is strict; the
  application validates page coverage and never trusts an unvalidated pairing.
