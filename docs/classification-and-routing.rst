Classification and routing
===========================

The classifier proposes; the application executes. The AI returns structured
interpretations, and deterministic routing rules translate approved fields into
a destination path. The model never returns an executable filesystem path.

Classifier proposal
-------------------

The classifier proposes, as separate dimensions:

- Document type.
- Issuer.
- Person/company concerned.
- Document date.
- Covered period or tax year.
- Reference identifiers.
- Language.
- Short title and description.
- Supporting page references.
- Ambiguities or conflicting evidence.

Beyond these fixed fields, the classifier also returns an ad-hoc ``extra``
object: a schema-less set of key/value facts the model judged relevant to the
specific document (for example account numbers, policy terms, or rates). Its
keys are not fixed across documents, so it is stored in a separate JSONB column
from the structured fields above rather than inside the predictable metadata.

The ``language`` field records the document's actual language, while the
``title`` and ``description`` are always written in English so you can tell at a
glance what any document is about regardless of where it came from.

The issuer alone must not determine whether a document is personal or
business. A configurable entity registry holds people, companies, aliases, and
relevant identifiers. Unknown or conflicting ownership triggers review rather
than defaulting to "personal."

Hosted AI
---------

OCR, classification, and embedding may use hosted providers. Local processing
remains possible but is not a requirement. Provider credentials stay outside
ordinary configuration exports, and provider/model versions are recorded for
reproducibility. See :doc:`security-and-operations` for the controls governing
what may leave the machine.

Deterministic routing
---------------------

Routing rules select a destination root and render a restricted path template.
For example::

    {scope}/{entity}/{category}/{year}/
    {document_date}_{issuer}_{document_type}_{short_id}.pdf

Configurable rules map approved classification fields to categories and
templates. The following behaviors are required:

- Stable entity identifiers separate from display names.
- Explicit precedence and conflict detection.
- Distinguish document date from statement period and tax year.
- Missing required fields produce review, not invented values.
- Sanitize path components and enforce destination-root confinement.
- Never silently overwrite existing files.
- Preview proposed paths before applying a rule change.
- Do not automatically relocate existing documents when configuration changes.

Parallel category view
----------------------

In addition to the primary destination, Doko can maintain a parallel,
category-first view of the same filed documents. This view is driven by the
category tree stored in the database (not by a static mapping in
``doko.yaml``). The primary filed files are authoritative; the view is a
derived, rebuildable tree (see :doc:`views`).

Configure it with ``category_destination_root``,
``category_path_template`` and ``category_view_mode`` under ``routing``::

    routing:
      destination_root: /srv/doko/filed
      path_template: "{scope}/{entity}/{category}/{year}/..."
      category_destination_root: /srv/doko/filed-by-category
      category_path_template: "{category}/{document_year}/document_{issuer}_{document_type}_{short_id}.pdf"
      category_view_mode: symlink

``category_path_template`` uses the same placeholders as ``path_template``.
``{category}`` expands to the document's full nested category path (ancestors
then self, joined with ``/``, for example ``cars/c200d/insurances``), and
``{document_year}`` is an alias for ``{year}`` (the document-date year). A
document assigned to ``Cars -> C200d -> Insurances`` received in 2025 is thus
published at ``cars/c200d/insurances/2025/document_<issuer>_<type>_<short_id>.pdf``
in the view.

``category_view_mode`` selects how each entry is published:

- ``symlink`` — a symbolic link back to the primary file, duplicating no
  bytes. Requires a symlink-capable filesystem (not plain CIFS/SMB).
- ``copy`` — a separate file with identical content, for filesystems without
  symlink support, at the cost of duplicated storage.
- ``disabled`` — no view entries.
- empty — the historical behavior: ``symlink`` when a template is set,
  ``disabled`` otherwise.

Filing a document publishes the primary file first; a view problem (a
conflict, a missing file) never fails the canonical filing but is recorded
and repaired by ``doko views rebuild``. When no ``category_path_template``
is set, the category view is disabled and no entry is created.

Automation policy
-----------------

Support per-source or per-category modes:

1. Review every proposal.
2. Automatically approve proposals meeting validated conditions.
3. Restrict automation to selected document types/entities.

LLM-reported confidence is only one signal. Ownership conflicts, missing
evidence, unexpected page counts, and invalid dates override it.

Human corrections are retained as approved examples, but do not silently
rewrite global routing rules.
