Scan reconstruction
===================

This describes how Doko turns a scan batch (fronts then backs) into logical
documents. It builds on :doc:`scan-batches` and the extraction and
classification pipeline.

The physical process
--------------------

1. A stack of sheets is scanned **front side first**, producing the fronts in
   order ``F1 .. Fn``.
2. The whole stack is turned over and scanned again, producing the backs in
   **reversed** order: ``Bn .. B1``.

Backs of one-sided sheets are blank. The number of scan *files* per pass varies
and is not significant: what matters is the *page* sequence.

Orientation is not a signal
---------------------------

Sampling of real scans showed the scanner normalizes orientation: fronts and
backs are both upright. Doko therefore does **not** use rotation to distinguish
them. Pairing relies on content and position instead.

Scanner profile
---------------

Each source carries a profile recording the known physical transformation, so a
different scanner can change it:

.. code-block:: yaml

   scanner_profile:
     back_order: "reversed"   # reversed | same

Reconstruction (LLM)
--------------------

The LLM reads every page of the batch — its OCR text and blank flag — and first
determines whether the batch is **duplex** (fronts then reversed backs) or
**simplex** (fronts only). It then proposes:

1. **Sheets**: each front page and its back. In a duplex batch the back is
   matched by content (with the known reversal; a blank back pairs with the
   mirrored front). In a simplex batch every sheet is a single front with no
   back.
2. **Document boundaries**: which consecutive sheets form one document (a
   document may span several sheets).

The LLM returns strict JSON (versioned prompt); the application validates that
every page is assigned to exactly one sheet before proceeding. Unassigned or
double-assigned pages, and the model's own ``uncertain`` notes, stop for review.

Classification and review
-------------------------

Each reconstructed document is classified by the existing pipeline (entity,
type, dates, issuer). Pairing, boundaries, and classification are all presented
for review; the user can correct them before approving. Only approved batches
are filed.

Data-model impact
-----------------

- Documents already support multi-page revisions via ``PageRefs``; a document's
  revision lists its sheets' front and back pages in reading order.
- Analysis changes from "one asset = one document" to: extract all batch pages,
  reconstruct sheets and documents, then classify each document.

Implementation order
--------------------

1. Add the reconstruction task to the AI adapter (versioned prompt + strict
   output schema).
2. Rewrite analysis to extract all batch pages, reconstruct, then classify each
   document.
3. Add deterministic validation of page coverage.
4. Review surface for correcting pairing and boundaries.
