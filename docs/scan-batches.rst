Scan batches
============

Scanning workflow
-----------------

Documents are scanned in a first pass, then the whole stack is turned upside
down and scanned again. This can generate many empty back pages. Because the
system cannot know in advance how many scans will arrive, files accumulate in a
**scan batch staging area** until the user declares the batch complete.

Batch lifecycle
---------------

.. code-block:: text

   Collecting → Ready for analysis → Analyzing → Awaiting review
                                                  ↓
                                               Approved
                                                  ↓
                                           Filing + indexing
                                                  ↓
                                                Filed

- Incoming files accumulate in a scan batch, preserving originals and arrival
  order.
- A batch may contain any number of scans; the system assumes neither two files
  nor a fixed page count.
- The user selects **Finish scanning** when the batch is complete. No timeout
  automatically closes it.
- Doko then analyzes the complete batch: orientation, blank pages, front/back
  pairing, page order, document boundaries, and classification.
- The user reviews the proposed documents, correcting pairing, ordering,
  rotation, splitting, merging, and classification as needed.
- No final filing or source deletion occurs before approval.
- New scans cannot silently alter a batch under review. A batch can be
  explicitly reopened, which invalidates the previous proposal and triggers
  fresh analysis.

Analysis responsibilities
-------------------------

Doko is responsible for:

1. Importing pages into an open batch.
2. Reconstructing physical sheet order.
3. Detecting orientation and likely blank pages.
4. Proposing logical document boundaries.
5. Validating page coverage and ordering.
6. Presenting uncertain results for review.
7. Generating separate logical documents.

**Do not rely solely on AI to pair arbitrary fronts and backs.** Known scanner
ordering is more reliable. Missing pages or mismatched counts stop automatic
completion.

Back-page order and rotation are configurable per scanner profile. Because the
stack is turned upside down, both page order and orientation may be affected;
the exact transformation should be established from one representative scan
pair rather than assumed.

Blank pages
-----------

Blank pages are detected and may be omitted from generated documents, but they
are never removed from the originals. Their presence is preserved for
traceability.

Review surface
--------------

The review UI shows thumbnails with actions to reorder, rotate, split, merge,
and undo. The CLI and REST API expose equivalent operations so that all three
interfaces share the same capabilities.
