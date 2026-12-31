Alternate filesystem views
==========================

Doko publishes every approved document to its canonical filed location
(``routing.destination_root``). On top of that, it can maintain a parallel,
category-first tree that mirrors the same documents for browsing by a
different mental model (category instead of owner). The canonical documents
are always authoritative; the category tree is a *derived, rebuildable
view*.

Modes
-----

``routing.category_view_mode`` selects how view entries are published:

- ``symlink`` — each view entry is a symbolic link to the canonical file.
  Nothing is duplicated on disk, but the filesystem must support symlinks.
  Plain CIFS/SMB mounts do not; NFS and local filesystems do.
- ``copy`` — each view entry is a separate file with identical content.
  This works everywhere, including plain SMB shares backed by e.g. a Hetzner
  storage box, at the cost of duplicated storage.
- ``disabled`` — no view entries are created.
- empty — the historical behavior: ``symlink`` when a category template is
  configured, ``disabled`` otherwise.

The mode applies to new publications immediately. Existing entries are left
alone until a rebuild (optionally with pruning) reconciles them, so changing
the configuration never silently deletes files.

Ownership and safety
--------------------

Every entry doko creates is recorded in the ``view_entries`` table together
with its kind, target, and (for copies) a SHA-256 fingerprint. This is the
ownership record that makes rebuilds safe:

- Missing managed entries are recreated; broken ones (e.g. a symlink whose
  target moved) are repaired.
- Objects that do not match their record — a copy edited after the fact, or
  an unmanaged file that appears at a view path — are reported as conflicts
  and never overwritten or deleted.
- Obsolete entries (left over from an old template, root, or mode) are
  removed only by an explicit prune, and only after verifying doko still
  owns them.
- Canonical filed documents are never modified, moved, or deleted by view
  maintenance.

Rebuilds
--------

``doko views rebuild`` reconciles the category view of every filed document
against the current configuration::

    doko views rebuild            # create missing entries, repair managed ones
    doko views rebuild --dry-run  # report the plan without changing anything
    doko views rebuild --prune    # also remove obsolete entries doko owns

The command reads each document's recorded published revision (not merely
the latest one), renders the current ``category_path_template``, and
converges the filesystem to it. It is safe to run repeatedly and at any
time: it is the repair path after switching storage backends, fixing broken
symlinks, changing the naming template, or switching the view mode.

Documents are processed independently: a missing canonical file or a
conflict is reported and counted, and the command exits non-zero, but every
other document is still reconciled. Filing a document whose view entry
cannot be created does not fail the canonical publication — the document is
filed and the view issue is repaired later with ``views rebuild``.

Publication and rebuilds across processes are serialized with a PostgreSQL
advisory lock, so the server and a CLI rebuild cannot interleave view
mutations.

Adoption
--------

Symlinks created before view entries were tracked are adopted when they sit
exactly at the expected current path and resolve to that document's
canonical file. Anything else — a stray symlink, a user-crafted copy — is
reported, not adopted.
