Search
======

Once documents have been analyzed, Doko can find them by keyword and by meaning.
Search covers both the extracted page text and the AI-written title/description,
and results show a snippet with the matching page.

Search modes
------------

Doko supports three modes:

- **keyword** — matches exact words via full-text search (the default).
- **semantic** — finds documents by *meaning* using embeddings, even when the
  words differ (e.g. "the letter about my taxes").
- **hybrid** — combines both and fuses the rankings, which is usually the most
  useful.

Searching (Web UI)
------------------

Open **Search** in the navigation, type a query, and press Enter. Results show
the document title, type, owner, and a highlighted snippet. You can optionally
narrow results by document type.

Click a result to open the document's detail view, which shows everything Doko
knows about it (its English AI-written description, type, issuer, dates, owner,
and more). Filed documents also show an **Open file** link that opens the actual
PDF in a new tab.

Searching (CLI)
---------------

.. code-block:: bash

    doko search "bank statement"                    # keyword (default)
    doko search "letter about taxes" --mode hybrid  # keyword + semantic
    doko search "fees" --mode semantic              # meaning, not exact words
    doko search "tva" --type tax_notice --limit 10

See :doc:`cli` for the full command.

How it works
------------

- After analysis, each document's text is split into searchable chunks: one per
  non-blank page, plus a chunk for the AI title and description.
- Keyword search uses PostgreSQL full-text search with a language-agnostic
  configuration, so it works across the French, German, and English documents
  Doko typically handles.
- Semantic search embeds each chunk (and your query) with the configured
  embedding model and finds nearest neighbours in PostgreSQL using pgvector.
- Hybrid search combines both ranked lists with reciprocal rank fusion.

Requirements
------------

Semantic and hybrid search require the **pgvector** PostgreSQL extension, which
the :doc:`getting-started` Nix dev shell provides. If your database does not
have pgvector, keyword search still works, but migrations will ask for it.
