Web interface
=============

Run ``doko serve`` and open ``http://127.0.0.1:8080``. The interface is a small
single-page app with three sections, reached from the top navigation.

Batches
-------

The main view lists your scan batches, newest first, with a status badge, how
many files each has ingested, and how many notes (uncertainty flags) it
carries. Click a batch to open it.

Batch detail is the review screen:

- The batch **status** is shown at the top.
- **Scanned files** lists the names of the files ingested into the batch, so
  you can see what is about to be analyzed before any documents exist. The
  names are recorded on the batch itself and survive even if the source is
  later removed.
- Any **notes** appear as an amber "needs your attention" panel — these are
  reconstruction uncertainties worth checking before you approve.
- Each **document** is listed with its title, type, entity, date, issuer, and
  page count, plus the AI-written English description beneath the title.
  Documents the model could not confidently classify are marked
  ``needs_review`` and highlighted.

The available actions depend on the batch status:

- **Finish** — when ``collecting``. Marks the batch complete so it can be
  analyzed.
- **Analyze** — when ``ready_for_analysis``. Runs reconstruction and
  classification.
- **Approve** — when ``awaiting_review``. Asks for confirmation, then files the
  ready documents and shows how many were filed and skipped.

Reviewing a document
--------------------

Documents the model could not confidently classify are marked ``needs_review``.
To fix one, click its **Review** action and:

1. Assign an **entity** (the person or company it belongs to) — this is the
   most common correction, and filing requires an owner.
2. Optionally correct the document type, issuer, or date.
3. **Mark ready**.

Once reviewed, the document becomes ``ready`` and will be filed on the next
approve.

Document detail
---------------

Clicking a document (in a batch, or a search result) opens its detail view,
showing everything Doko knows: the English AI-written description, document
type, issuer, dates, owner, language, tax year, covered period, references, and
page count. Filed documents also show their location in the folder tree and an
**Open file** link that opens the PDF.

Sources
-------

A list of the monitored locations, each with an **Ingest** action. Clicking it
scans that source's folder, copies new files into managed storage, moves the
source files into a ``.processed`` subfolder, and adds them to the open batch.
A toast reports how many files were ingested.

Entities
--------

The people and companies whose documents Doko files. Add one with the **Add
entity** form (name + person/company). Documents cannot be filed until they
have an owner, so registering your entities is the first thing to do — and the
review screen uses this list to let you assign ownership.

Notes
-----

- Review is text-based today: you see the proposal and correct its metadata,
  then approve. Visual page-by-page review (thumbnails with drag-to-reorder) is
  planned but not yet implemented.
