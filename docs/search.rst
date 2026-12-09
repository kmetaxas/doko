Search
======

Doko indexes both extracted document content and AI-generated descriptions, and
offers keyword, semantic, and hybrid retrieval.

Hybrid search
-------------

Three explicit modes:

- Keyword.
- Semantic.
- Hybrid (the default).

Indexed material
----------------

1. Extracted document content, chunked with page references.
2. AI-generated title, description, and approved metadata.

Generated descriptions stay distinguishable from source text so that an
inaccurate summary cannot masquerade as documentary evidence.

Hybrid retrieval procedure
--------------------------

1. Apply authorization and structured filters.
2. Retrieve keyword candidates.
3. Retrieve vector candidates.
4. Combine ranked lists using rank fusion.
5. Group results by document.
6. Return matching snippets and page references.

Filters include person/company, issuer, type, date, covered period, tags, and
review status.

Text search notes
-----------------

Use language-aware text search where appropriate, with a conservative fallback
for mixed-language text. Important identifiers need explicit exact-match
treatment rather than relying only on linguistic search.

Embedding lifecycle
-------------------

Record provider, model, dimensions, preprocessing version, and input hash.

- Never mix incompatible embedding spaces.
- Embed queries using the matching model.
- Support background re-embedding and controlled cutover.
- Preserve keyword search when embeddings are unavailable.
- Start with exact vector search for small collections; add approximate indexes
  after measuring.

``pgvector`` index capabilities and dimension limits must be checked against the
selected model and pinned extension version.
