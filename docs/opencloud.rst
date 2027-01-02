OpenCloud integration
=====================

Doko integrates with `OpenCloud`_ 9.3 as both an **ingestion source** and a
**filing destination**, over the same WebDAV-based file API. The integration
is identity-first: every remote file is tracked by OpenCloud's durable
resource id, never by its path, so documents stay retrievable and source
completion stays safe after users rename or move files in the web UI.

.. _OpenCloud: https://opencloud-eu.org/

Overview
--------

**As a source**, a Doko source of kind ``opencloud`` watches a directory
inside an OpenCloud space. Files are discovered by listing, downloaded by
resource id, and — once their acquisition is durably recorded — completed
with one of three actions: ``keep`` (default; the remote file stays
untouched), ``archive`` (moved into a hidden ``.processed`` directory inside
the source directory), or ``delete`` (explicit opt-in only).

**As a filing destination**, approved documents are published into a
directory inside a space. Publication is journaled and crash-safe: Doko
stages the document in a hidden staging directory, finalizes with a
no-overwrite move, and records the resulting resource id as the document's
storage reference. Retrieval goes through that id, so a user renaming or
reorganizing files in OpenCloud never breaks the "Open file" link.

Configuration
-------------

Connections
~~~~~~~~~~~

Each named connection under ``connections`` describes one OpenCloud
deployment:

.. code-block:: yaml

   connections:
     family-cloud:
       url: "https://cloud.example.com"
       auth:
         type: app_token            # or client_credentials
         username: "11f2f0c2-..."   # OpenCloud user id (UUID)
         token:
           env: DOKO_OC_TOKEN       # app token, resolved out of band
       tls:
         ca_file: ""                # optional custom CA bundle
         insecure: false           # never in production
       request_timeout: 60s
       max_file_bytes: 524288000    # 500 MiB download guard

Secrets never live in the configuration file: tokens and client secrets are
referenced by environment variable or file path and resolved at startup.

Source
~~~~~~

.. code-block:: yaml

   sources:
     - name: cloud-inbox
       type: opencloud
       connection: family-cloud
       space_id: "storage-users-1$family-space"   # composite <storage>$<space>
       path: "/Inbox"
       patterns:
         include: ["*.pdf"]
         recursive: true
       completion: keep          # keep | archive | delete

Filing destination
~~~~~~~~~~~~~~~~~~

.. code-block:: yaml

   filing:
     id: family-archive
     type: opencloud
     opencloud:
       connection: family-cloud
       space_id: "storage-users-1$family-space"
       path: "/Archive"

One destination is active at a time; destinations used in the past stay
registered in the database with their secret-free locator, so documents
filed there remain retrievable after the active destination changes.

Browser access
~~~~~~~~~~~~~~

Doko's own web UI can be gated behind an external OIDC identity provider
(Kanidm first) with an optional group restriction:

.. code-block:: yaml

   auth:
     oidc:
       issuer: "https://idm.example.com/oauth2/openid/doko"
       client_id: "doko"
       redirect_url: "https://doko.example.com/oidc/callback"
     allowed_groups: ["00000000-0000-0000-0000-000000000000"]

The login uses the authorization-code flow with PKCE; sessions are signed
cookies, and Doko stores no server-side session state. ID tokens are
verified against the issuer's published keys.

.. warning::

   The ``allowed_groups`` values are compared verbatim against the
   configured groups claim (``groups`` by default). **Kanidm emits group
   UUIDs in that claim**, not group names: use the UUID of the group.

Verified wire behavior (OpenCloud 9.3.0)
-----------------------------------------

All of the following was verified against the OpenCloud 9.3.0 source
(tag ``v9.3.0``, reva under ``vendor/github.com/opencloud-eu/reva/v3/``)
before the integration was built:

- **WebDAV spaces API.** Files are addressed under
  ``/dav/spaces/<storage>$<space>`` by path, or by the composite resource id
  ``<storage>$<space>!<opaque>`` carried in the ``oc:id``/``oc:fileid``
  PROPFIND properties. The id survives moves within the space, including
  moves into and out of the trash: restoring a trashed file reconstitutes
  the original id.
- **GET and PROPFIND by resource id work**, with an empty path — this is
  the rename-proof retrieval path.
- **MOVE with ``Overwrite: F``** fails with ``412 Precondition Failed`` and
  leaves the destination untouched; cross-space moves are rejected by the
  server (``502``). Both facts underpin the no-overwrite publication
  strategy.
- **``PUT`` does not support create-only semantics** (``If-None-Match: *``)
  in 9.3.0 — only conditional updates via ``If-Match`` exist. Publication
  therefore uses upload-to-staging followed by a no-overwrite MOVE, never
  direct PUT at the final path.
- **App tokens authenticate via HTTP basic auth**, with the OpenCloud user
  id (UUID) as the username.
- ``425 Too Early`` is returned while an internal propagation window is
  still open; Doko treats it as a retryable condition.

Source completion semantics
---------------------------

Completion runs only after the acquisition is durably recorded, and only
against the file that was actually acquired:

- The candidate's etag at discovery is recorded with the ingestion. Before
  any destructive action (archive, delete) Doko re-states the file **by
  resource id** and refuses with a "source changed" error if the etag
  differs. A file that was renamed in place is still found and completed
  correctly; a file that was replaced is never destroyed.
- ``keep`` (the default for remote sources) touches nothing. Retention at
  OpenCloud is the operator's decision.
- ``archive`` moves the file — by id — into ``<source>/.processed/``,
  creating the directory if needed. A retried archive after a lost
  response is idempotent: when the destination already holds this very
  file (verified by resource id), the retry reports success; a foreign file
  is a conflict.
- ``delete`` removes the file; a retry after the file vanished is a
  success.
- Doko **never prunes remote originals on its own**; the archived-file
  cleanup that runs for local sources is a no-op for OpenCloud sources.

Filing semantics
----------------

Publication is a journaled operation (``filing_operations``) with frozen
inputs:

1. **Stage.** The document PDF is uploaded to
   ``<destination>/.doko-staging/op-<operation-id>.pdf``. Re-staging after a
   crash overwrites the same staging file.
2. **Finalize.** The staged file is MOVE'd to its final path with
   ``Overwrite: F``. An existing destination is a conflict, never an
   overwrite. A MOVE that succeeded but whose response was lost is
   recovered by verifying content and identity at the destination.
3. **Commit.** Document, storage reference, and operation state are
   committed in one transaction. A crash before the commit leaves the
   operation recoverable by a retry.

The recorded storage reference is the destination id plus the OpenCloud
resource id. Retrieval states the file by id, so renames and moves within
the space are transparent; the last observation (``ok``, ``missing``,
``inaccessible``, ``content_changed``) is surfaced to the UI, and a file
that changed after filing is served as-is with a warning — Doko never
overwrites destination content or silently re-classifies.

Documents filed to the local filesystem keep working unchanged; documents
filed before storage references existed fall back to their recorded path
against the active destination.

Authentication
--------------

``app_token`` (verified)
~~~~~~~~~~~~~~~~~~~~~~~~

The verified default. Create an OpenCloud user for Doko (or use an existing
one), generate an app token in the web UI, and configure the user id plus
the token secret. With an autoprovisioning identity provider behind
OpenCloud, the username must be the user's UUID (the ``sub`` claim),
because OpenCloud's autoprovisioning provisions accounts by that value.

``client_credentials`` (experimental)
~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~

OAuth2 client-credentials against the same issuer is implemented and
tested, but **has not been verified against a live Kanidm + OpenCloud
deployment**. Three interactions must be checked first:

1. OpenCloud's ``CreateUserFromClaims`` autoprovisioning hard-requires a
   ``displayName`` claim; a Kanidm client-credentials token must carry one
   (Kanidm can be configured to include claims for the client).
2. The token's ``sub`` is the client's UUID; OpenCloud would provision the
   service account under that UUID, so the account name will not be human.
3. If OpenCloud runs with ``PROXY_OIDC_SKIP_USER_INFO=true``, claims must
   arrive in the token itself, not from the userinfo endpoint.

Runbook for live verification:

#. Create an OAuth2 client in Kanidm with the ``client_credentials`` grant.
#. Ensure the issued token carries ``displayName`` (and, if needed, group
   claims) for the client.
#. Configure the connection with
   ``auth.type: client_credentials``, ``client_id``, ``client_secret``
   (env/file secret), and the issuer's token endpoint as ``token_url``.
#. Run a source scan (``doko ingest <source>``) and a test filing. If the
   OpenCloud user is not provisioned automatically, pre-create a user whose
   username equals the client's UUID, or keep ``app_token``.

Until this runbook passes on your deployment, prefer ``app_token``.

Limitations
-----------

- The category view (``category_view``) is implemented for localfs
  destinations only; an OpenCloud destination rejects it.
- Cross-space moves are not possible (the server rejects them); the
  archive directory always lives inside the source directory.
- Publication is not atomic against a user uploading the same final path
  at the same moment: the staging + no-overwrite MOVE strategy turns that
  race into a conflict to resolve, never data loss.
- The integration targets OpenCloud 9.3.x. The wire behavior above was
  verified at that version; newer versions are expected to remain
  compatible (they add, not remove, semantics such as create-only PUT).
