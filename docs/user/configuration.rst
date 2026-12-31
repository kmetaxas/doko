Configuration reference
=======================

Doko is configured by a single YAML file (``doko.yaml`` unless you pass
``-c``). Every value below has a safe default; the file only needs to override
what you want to change.

Top-level sections
------------------

``database``
    Where document metadata lives.

    ``url``
        PostgreSQL connection string, e.g.
        ``postgres://doko:doko@localhost:5432/doko?sslmode=disable``.
    ``migrations``
        Whether ``doko serve`` applies schema migrations on startup (default
        ``true``).
    ``max_conns``
        Connection-pool cap.

``storage``
    ``root`` — the directory for Doko's managed storage (immutable originals and
    derived PDFs). This is *not* the same as the published folder tree.

``server``
    ``listen`` — address the HTTP server binds (default ``127.0.0.1:8080``).
    ``web_ui_root`` — an optional directory that replaces the embedded Web UI.
    Leave empty to use the built-in UI.

``log``
    ``level`` (``debug``/``info``/``warn``/``error``) and ``format``
    (``text``/``json``).

``sources``
    A list of monitored locations. Each entry:

    ``name``
        A short, unique label.
    ``kind``
        ``local`` (a directory on the same machine). ``sftp`` is planned.
    ``path``
        The directory to monitor.
    ``poll_interval``
        How often to rescan, e.g. ``30s``.
    ``include`` / ``exclude``
        Glob patterns selecting which files to consider. Exclude wins.
    ``recursive``
        Whether to descend into subdirectories.
    ``copy_mode``
        ``copy`` (leave the source file) or ``move`` (remove it after it has
        been fully ingested). ``copy`` is the safe default.
    ``scan_batch_mode``
        ``true`` to accumulate scans into a batch until you finish it. You almost
        certainly want this.

``routing``
    How approved documents are filed.

    ``destination_root``
        The top directory of the published tree.
    ``path_template``
        The folder/file pattern. Placeholders are filled from the document's
        classification — see below.

``ai``
    ``base_url`` — the model endpoint (``https://ollama.com`` for cloud,
    ``http://localhost:11434`` for local).
    ``model`` — the chat model used for classification and reconstruction.
    ``embedding_model`` / ``embedding_base_url`` — the embedding model and its
    endpoint (may differ from the chat endpoint).
    ``min_confidence`` — below this, a classification is always routed to review
    (default ``0.7``).
    ``timeout`` — bounds a single AI request, e.g. ``20m``. Default ``10m``;
    large multi-page batches reconstructed against a hosted provider can need
    more. When unset, falls back to the ``OLLAMA_TIMEOUT`` environment variable.

``ocr``
    ``languages`` — list of Tesseract language codes, e.g. ``["eng"]`` or
    ``["eng","fra","deu"]``.

``retention``
    ``days`` — how long Doko keeps intermediate data before cleanup. After this
    many days, processed source files (the ``.processed`` folder) and managed
    originals are deleted, leaving only the filed documents. ``0`` disables
    cleanup (default ``5``). Run cleanup manually with ``doko cleanup``; the
    server also runs it on startup.

Routing placeholders
--------------------

The default template is::

    {scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}_{short_id}.pdf

Available placeholders:

``{scope}``
    ``person`` or ``company``, from the entity's kind.
``{entity}``
    The entity's name, sanitized into a path-safe segment.
``{category}``
    The document's filing category, as its nested path (e.g.
    ``finance/bank``). Categories are managed in the Web UI (or ``doko category``)
    and assigned by the AI, not configured here.
``{year}``
    The document date's year (when the document was received).
``{tax_year}``
    The tax year, when present. Distinct from ``{year}``: a tax assessment for
    2023 received in 2026 files under ``{year}`` ``2026`` with ``{tax_year}``
    ``2023``.
``{document_date}``
    The document date as ``YYYY-MM-DD``.
``{issuer}``
    The issuing organization.
``{document_type}``
    The classified type.
``{language}``
    The document language.
``{short_id}``
    A short, stable discriminator (the first 8 characters of the document ID).
    Include it so that distinct documents sharing the same issuer, type, and
    date still get distinct filenames instead of colliding. It is derived from
    the logical document ID, so re-filing the same document still produces the
    same name and is rejected rather than silently duplicated.

Every segment is sanitized (lowercased, path-unsafe characters collapsed) so a
classification can never escape the destination root. A missing required field
means the document is flagged for review rather than filed with an invented
value.

Example
-------

.. code-block:: yaml

    database:
      url: "postgres://doko:doko@localhost:5432/doko?sslmode=disable"
      migrations: true

    storage:
      root: "./data"

    server:
      listen: "127.0.0.1:8080"

    sources:
      - name: "scanner"
        kind: "local"
        path: "./inbox-scan"
        poll_interval: "30s"
        include: ["*.pdf"]
        recursive: false
        copy_mode: "copy"
        scan_batch_mode: true

    routing:
      destination_root: "./filed"
      path_template: "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}_{short_id}.pdf"

    ai:
      base_url: "https://ollama.com"
      model: "deepseek-v4.1-flash"
      embedding_model: "nomic-embed-text"
      embedding_base_url: "http://localhost:11434"
      min_confidence: 0.7
      timeout: "20m"

    ocr:
      languages: ["eng"]
