Getting started
===============

What Doko does
--------------

Doko watches a folder for scanned documents, reads them with OCR, and uses an
AI model to work out what each document is (a bank statement, a tax letter, an
invoice, ...), who it concerns, and where it should be filed. It then files a
clean copy into a predictable folder tree.

The pieces you need
-------------------

- **Go** 1.26+ (or the Nix dev shell, which provides everything).
- **PostgreSQL** — where Doko stores document metadata, extracted text, and its
  work queue. Document *files* live on disk, never in the database. Semantic
  search additionally needs the **pgvector** extension (included in the Nix
  dev shell's PostgreSQL).
- **Tesseract** and **pdftoppm** (Poppler) — for OCR and rendering scanned pages.
- **Ollama** — for the AI model that classifies documents. Either a local Ollama
  or Ollama Cloud.

Using the Nix flake is the easiest way to get a consistent toolchain::

    nix develop

brings Go, Tesseract, Poppler, and PostgreSQL onto your ``PATH``. (Local Ollama
is intentionally *not* part of the flake — it runs on your host at
``http://localhost:11434``.)

Building
--------

.. code-block:: bash

    make build          # produces ./bin/doko

or, in one step with the dev environment::

    nix develop -c make build

Configuration
-------------

Doko reads a single YAML file (``doko.yaml`` by default). A minimal example::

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
        scan_batch_mode: true
        copy_mode: "copy"

    routing:
      destination_root: "./filed"
      path_template: "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}_{short_id}.pdf"

    ai:
      base_url: "https://ollama.com"       # or http://localhost:11434 for local
      model: "deepseek-v4.1-flash"
      embedding_model: "nomic-embed-text"
      embedding_base_url: "http://localhost:11434"
      min_confidence: 0.7
      timeout: "20m"                        # how long a single AI request may take

    ocr:
      languages: ["eng"]

See :doc:`configuration` for every option.

Starting the database
---------------------

Doko ships a small helper for its local PostgreSQL::

    make db-up        # init (once) + start + create the doko database
    make db-down      # stop it
    make db-status    # is it running?

or run the script directly::

    ./scripts/db.sh up

Inside ``nix develop`` these use the flake's PostgreSQL; outside they use
whatever ``initdb``/``pg_ctl`` are on your ``PATH``. Be consistent: a database
cluster is tied to the version that created it.

Running Doko
------------

Start the server (runs migrations and serves the Web UI and REST API)::

    ./bin/doko serve -c doko.yaml

or the whole thing at once::

    nix develop -c make dev

Then open the web interface at ``http://127.0.0.1:8080``.

First-run checks
----------------

- ``./bin/doko version`` prints the version.
- ``./bin/doko source list`` shows the sources declared in ``doko.yaml``.
- ``curl http://127.0.0.1:8080/healthz`` should return ``{"status":"ok", ...}``.

Environment variables
---------------------

- ``OLLAMA_API_KEY`` — required when using Ollama Cloud; export it before
  classifying documents. Local Ollama needs no key.
- ``OLLAMA_TIMEOUT`` — fallback for the AI request timeout when ``ai.timeout``
  is not set in the config file. Prefer ``ai.timeout`` in YAML.

Troubleshooting
---------------

- ``connection refused`` on port 5432 — PostgreSQL isn't running; run
  ``make db-up``.
- ``serve`` exits immediately with no output — an error was hidden; run it again
  (recent builds print the error). The cause is usually the database.
- ``tesseract``/``pdftoppm`` not found — install them or use ``nix develop``.
- ``analysis failed: ... context deadline exceeded (Client.Timeout exceeded``
  — the AI request took longer than the allowed timeout, usually when
  reconstructing a large multi-page batch against a hosted provider. Raise
  ``ai.timeout`` in the config file (e.g. ``timeout: "20m"``) and retry.
