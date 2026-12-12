The document workflow
=====================

This is the end-to-end flow: from a pile of paper to a filed archive. Read this
first; the :doc:`cli` and :doc:`web-ui` pages are the detailed references.

Key concepts
------------

Source
    A monitored folder Doko looks at for incoming scans.
Batch
    One scanning session. Scans accumulate in a batch until you tell Doko you
    are done, because Doko cannot know in advance how many files are coming.
Document
    One logical piece of mail (a statement, a letter, an invoice). One batch
    may contain many documents, and one document may span several sheets.
Entity
    A person or company whose documents Doko files. Doko uses this to decide
    whether a document is "personal" or "company" and which folder it goes into.
Routing
    The rule that turns a document's classification into a folder path.

The lifecycle of a batch
------------------------

.. code-block:: text

    collecting → ready_for_analysis → analyzing → awaiting_review → approved → filed
                                                        ↑
                                          you review the proposal here

Step by step
------------

1. **Scan.** Scan the fronts of your mail, then turn the stack over and scan the
   backs. It does not matter whether this produces one file or several, or
   whether some backs are blank — Doko figures out the pairing.

2. **Drop the files** into the monitored folder (``./inbox-scan`` by default).

3. **Ingest.** Doko copies the files into managed storage (deduplicating by
   content), records them in the current batch, and moves the source files into
   a ``.processed`` subfolder so they are not picked up again::

       doko ingest <source-id>

   (Find the source id with ``doko source list``.)

4. **Finish.** When you have scanned everything, mark the batch complete::

       doko batch finish <batch-id>

   Until you do this, the batch stays open and no analysis happens.

5. **Analyze.** Doko reads every page, pairs fronts with backs, groups pages
   into documents, and classifies each one::

       doko analyze <batch-id>

   This calls the AI model (needs ``OLLAMA_API_KEY`` for Ollama Cloud).

6. **Review.** Inspect what Doko proposed::

       doko batch inspect <batch-id>

   Documents the model is unsure about are marked ``needs_review``, and any
   uncertainty is listed as notes. Everything waits for your approval — nothing
   is filed automatically.

7. **Approve.** When you are satisfied, file the batch::

       doko approve <batch-id>

   Ready documents are filed into the destination tree; ``needs_review``
   documents are skipped (they stay for you to sort out).

What happens during analysis
----------------------------

- **Reconstruction.** Doko works out whether the batch is *duplex* (fronts then
  backs, reversed) or *simplex* (fronts only), pairs fronts with their backs,
  and groups sheets into documents.
- **Classification.** For each document, the model proposes the type (bank
  statement, invoice, ...), the issuer, the person/company it concerns, the
  date, and a short title and description.
- **Validation.** Doko checks that every page is accounted for exactly once. A
  model that mis-pairs pages or leaves gaps is flagged for review, not trusted.

Review is a safety gate: Doko never files a document without your approval, and
never overwrites an existing file.

The entity registry
-------------------

Doko keeps a registry of the people and companies your documents concern.
Classification resolves each document's ownership against this list — and when
no registered entity fits, the AI **creates a new one automatically** (no
approval needed). It is instructed to recognize that a department, division, or
related legal entity is the same parent ("SWT - Strom" and "SWT - Parken" are
both just "SWT"; "Allianz Direct Lebensversicherung" is "Allianz Direct"), so it
does not create duplicates for corporate structure.

You can still add or correct entities yourself::

    doko entity add --name "Acme S.A." --kind company
    doko entity add --name "Jane Doe" --kind person

and you can change any auto-assigned entity during review. A document the model
cannot attribute to anyone at all is flagged ``needs_review``.
