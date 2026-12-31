Command-line reference
======================

Doko's CLI covers the whole workflow. Every command accepts ``-c/--config`` to
point at a configuration file (default ``doko.yaml``). For ``batch``
subcommands the flag goes on the parent, e.g. ``doko batch -c doko.yaml list``.

Running the server
------------------

.. code-block:: bash

    doko serve [-c doko.yaml]

Runs migrations, seeds sources from the config, and serves the REST API and Web
UI on ``server.listen``.

Sources
-------

.. code-block:: bash

    doko source list                    # list monitored sources
    doko source sync                    # (re)seed sources from doko.yaml
    doko source add \
        --name "scanner" --kind local --path "./inbox-scan" \
        --poll-interval 30s --copy-mode copy --scan-batch-mode

Entities
--------

.. code-block:: bash

    doko entity add --name "Acme S.A." --kind company
    doko entity add --name "Jane Doe"   --kind person
    doko entity list

Registering entities makes classification and routing far more accurate.

Categories
----------

.. code-block:: bash

    doko category add --name "Finance"
    doko category add --name "Bank" --parent <finance-id>   # nested
    doko category list                                       # shows nested paths

Categories are the filing folders documents land in. The AI assigns one to each
document from this list; you can also correct it during review.

Ingesting
---------

.. code-block:: bash

    doko ingest <source-id>

Scans the source, copies new files into managed storage (deduplicating by
content), and adds them to the open batch. Prints the number scanned/ingested.

Batches
-------

.. code-block:: bash

    doko batch list                    # list batches with id + status
    doko batch finish <batch-id>       # collecting → ready_for_analysis
    doko batch inspect <batch-id>      # show ingested files + documents + classifications + notes
    doko batch reopen <batch-id>       # cancel: return any batch to collecting

Analysis and filing
-------------------

.. code-block:: bash

    doko analyze <batch-id>            # reconstruct + classify (needs the AI model)
    doko approve <batch-id>            # file ready documents

``approve`` files every ``ready`` document into the destination tree and reports
how many were filed and how many were skipped (``needs_review`` or unknown
entity).

Searching
---------

.. code-block:: bash

    doko search "bank statement"             # keyword (default)
    doko search "taxes" --mode semantic      # find by meaning
    doko search "taxes" --mode hybrid        # keyword + semantic
    doko search "tva" --type tax_notice      # filter by document type
    doko search "acme" --entity <entity-id>  # filter by owner
    doko search "invoice" --limit 5          # limit results

See :doc:`search`.

Miscellaneous
-------------

.. code-block:: bash

    doko version
    doko cleanup        # delete processed sources + originals past the retention window

A typical session
-----------------

.. code-block:: bash

    doko source sync
    doko source list                      # note the source id
    # ... scan documents, drop them into ./inbox-scan ...
    doko ingest <source-id>
    doko batch list                       # note the batch id
    doko batch finish <batch-id>
    doko analyze <batch-id>
    doko batch inspect <batch-id>         # review before approving
    doko approve <batch-id>
