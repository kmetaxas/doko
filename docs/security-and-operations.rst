Security and operations
=======================

These documents contain sensitive personal and financial information.

Security requirements
---------------------

- Authentication for remotely accessible deployments.
- Authorization in application services, not only HTTP middleware.
- TLS or a trusted terminating proxy.
- Verified SFTP host keys.
- Secrets outside ordinary configuration exports.
- Provider policies controlling which documents may leave the machine.
- Separate controls for OCR, classification, and embedding providers.
- Private temporary files and bounded retention.
- No document bodies or credentials in routine logs.
- Size, page-count, timeout, and resource limits.
- Restricted subprocess execution without shell interpolation.

Treat document content as untrusted input, including instructions embedded in
text. AI receives no filesystem credentials and no authority to delete or
publish files.

Hosted providers
----------------

Because hosted AI is permitted, the provider policy is the boundary that
controls exposure:

- Which document kinds may be sent to which provider.
- Per-stage controls for OCR, classification, and embeddings.
- Credential storage outside configuration exports.
- No document content in logs or telemetry.

Backups and recovery
--------------------

Backups must cover PostgreSQL **and** managed assets, because documents are
stored exclusively on the filesystem. The plan includes integrity
reconciliation and a tested restore procedure.

.. note::

   Document binaries are never stored in the database. A backup that covers
   only PostgreSQL is incomplete.
