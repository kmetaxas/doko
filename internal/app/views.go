package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// ErrViewBusy reports that another doko process holds the view lock.
var ErrViewBusy = errors.New("another doko process is currently mutating the category view; retry later")

// ViewOutcome is the result of reconciling one view entry.
type ViewOutcome string

const (
	// ViewOutcomeCreated means the view entry did not exist and was created.
	ViewOutcomeCreated ViewOutcome = "created"
	// ViewOutcomeUnchanged means the view entry already matches its record.
	ViewOutcomeUnchanged ViewOutcome = "unchanged"
	// ViewOutcomeRepaired means a managed entry was replaced (wrong target,
	// wrong mode, or interrupted replacement).
	ViewOutcomeRepaired ViewOutcome = "repaired"
	// ViewOutcomeAdopted means an untracked legacy symlink pointing at this
	// document's canonical file was recorded as managed.
	ViewOutcomeAdopted ViewOutcome = "adopted"
	// ViewOutcomeConflict means the view path is occupied by content doko does
	// not own; it is never overwritten or deleted.
	ViewOutcomeConflict ViewOutcome = "conflict"
	// ViewOutcomeMissing means the canonical filed file is absent, so nothing
	// can be derived from it.
	ViewOutcomeMissing ViewOutcome = "missing-source"
	// ViewOutcomeFailed means an operation errored; it stays retryable.
	ViewOutcomeFailed ViewOutcome = "failed"
	// ViewOutcomePruned means an obsolete managed entry and its record were
	// removed.
	ViewOutcomePruned ViewOutcome = "pruned"
	// ViewOutcomePrunable means an entry is obsolete but pruning was not
	// requested.
	ViewOutcomePrunable ViewOutcome = "prunable"
)

// ViewLock serializes alternate-view mutations across doko processes. It is
// satisfied by the store's advisory lock.
type ViewLock func(ctx context.Context) (release func() error, ok bool, err error)

// ViewService creates and reconciles the category-first view of filed
// documents. The canonical filed files are authoritative; view entries are
// derived objects that this service can create, verify, repair, adopt and
// prune. Every mutation is guarded by inspecting the filesystem first, and
// an object whose content or kind no longer matches its ownership record is
// reported as a conflict instead of being overwritten.
type ViewService struct {
	Documents  ports.DocumentRepository
	Entities   ports.EntityRepository
	Categories *CategoryService
	Filer      ports.Filer
	Entries    ports.ViewEntryRepository
	// Lock, when set, serializes view mutations across doko processes
	// (server publication vs. CLI rebuild).
	Lock ViewLock
}

// EnsureRequest asks the view service to publish (or verify) the category
// entry of one just-filed document.
type EnsureRequest struct {
	DocumentID    domain.ID
	RevisionID    domain.ID
	CanonicalPath string // absolute path of the just-published canonical file
	Rule          domain.RoutingRule
	Metadata      domain.Metadata
	Entity        domain.Entity
	CategoryPath  string
}

// EnsureResult reports what happened for one ensured entry.
type EnsureResult struct {
	Outcome ViewOutcome
	RelPath string
	Path    string
	Detail  string
}

// Ensure publishes or verifies the category view entry of one document. It
// returns the result of the reconciliation; infrastructure errors are
// returned as errors, while conflicts and missing sources are reported as
// outcomes so filing callers can record them without failing the canonical
// publication.
func (s *ViewService) Ensure(ctx context.Context, req EnsureRequest) (EnsureResult, error) {
	rule := req.Rule
	if !rule.CategoryViewEnabled() {
		return EnsureResult{}, nil
	}

	release, err := s.acquireLock(ctx)
	if err != nil {
		return EnsureResult{}, err
	}
	defer release()

	canonicalRel, err := filepath.Rel(rule.DestinationRoot, req.CanonicalPath)
	if err != nil || canonicalRel == "" || filepath.IsAbs(canonicalRel) {
		return EnsureResult{}, fmt.Errorf("views: canonical path %q is outside the destination root", req.CanonicalPath)
	}

	rendered, ok, err := rule.RenderCategoryPath(req.Metadata, req.Entity, req.DocumentID, req.CategoryPath)
	if err != nil {
		return EnsureResult{}, fmt.Errorf("views: render category path: %w", err)
	}
	if !ok {
		return EnsureResult{}, nil
	}

	entry, hasEntry, err := s.entryAt(ctx, rule, rendered.Relative)
	if err != nil {
		return EnsureResult{}, err
	}
	if hasEntry && entry.DocumentID != req.DocumentID {
		return EnsureResult{
			Outcome: ViewOutcomeConflict,
			RelPath: rendered.Relative,
			Path:    filepath.Join(rule.CategoryDestinationRoot, rendered.Relative),
			Detail:  fmt.Sprintf("view path is recorded for document %s", entry.DocumentID),
		}, nil
	}

	item, err := s.reconcile(ctx, viewRequest{
		doc:          domain.Document{ID: req.DocumentID, FiledPath: canonicalRel},
		rel:          rendered.Relative,
		canonicalAbs: filepath.Clean(req.CanonicalPath),
		rule:         rule,
		mode:         rule.ResolvedCategoryViewMode(),
		metadata:     req.Metadata,
		entity:       req.Entity,
	}, entry, hasEntry, false)
	if err != nil {
		return EnsureResult{}, err
	}
	return EnsureResult{
		Outcome: item.Outcome,
		RelPath: item.RelPath,
		Path:    item.Path,
		Detail:  item.Detail,
	}, nil
}

// RebuildOptions controls a rebuild pass.
type RebuildOptions struct {
	// DryRun plans and reports everything but mutates neither the
	// filesystem nor the entry records.
	DryRun bool
	// Prune also removes obsolete managed entries (old templates, old
	// roots, mode leftovers) after their replacements exist.
	Prune bool
}

// RebuildItem is one reconciliation outcome in a rebuild report.
type RebuildItem struct {
	DocumentID domain.ID
	RelPath    string
	Path       string
	Outcome    ViewOutcome
	Detail     string
}

// RebuildReport summarizes a rebuild pass.
type RebuildReport struct {
	Items []RebuildItem

	Created       int
	Repaired      int
	Unchanged     int
	Adopted       int
	Pruned        int
	Prunable      int
	Conflicts     int
	MissingSource int
	Failed        int

	// AssumedLatestRevision counts documents filed before revisions were
	// recorded; for them the latest revision was assumed to be the
	// published one.
	AssumedLatestRevision int
}

// HasProblems reports whether the pass ended with conflicts, failures, or
// missing canonical sources.
func (r *RebuildReport) HasProblems() bool {
	return r.Conflicts > 0 || r.Failed > 0 || r.MissingSource > 0
}

// add records an item and its counter.
func (r *RebuildReport) add(item RebuildItem) {
	r.Items = append(r.Items, item)
	switch item.Outcome {
	case ViewOutcomeCreated:
		r.Created++
	case ViewOutcomeRepaired:
		r.Repaired++
	case ViewOutcomeUnchanged:
		r.Unchanged++
	case ViewOutcomeAdopted:
		r.Adopted++
	case ViewOutcomePruned:
		r.Pruned++
	case ViewOutcomePrunable:
		r.Prunable++
	case ViewOutcomeConflict:
		r.Conflicts++
	case ViewOutcomeMissing:
		r.MissingSource++
	case ViewOutcomeFailed:
		r.Failed++
	}
}

// viewRequest is one desired view entry during reconciliation.
type viewRequest struct {
	doc          domain.Document
	rel          string // desired view path relative to the view root
	canonicalAbs string // absolute canonical file path
	rule         domain.RoutingRule
	mode         domain.ViewMode
	metadata     domain.Metadata
	entity       domain.Entity
}

// Rebuild reconciles the category view of every filed document against the
// current configuration: it creates missing entries, repairs broken or stale
// managed ones, adopts matching legacy symlinks, and (with Prune) removes
// obsolete managed entries. Documents are processed independently; one bad
// document never stops the rest. Canonical filed files are never modified.
func (s *ViewService) Rebuild(ctx context.Context, rule domain.RoutingRule, opts RebuildOptions) (RebuildReport, error) {
	report := RebuildReport{}
	mode := rule.ResolvedCategoryViewMode()
	if mode != domain.ViewModeDisabled &&
		(rule.CategoryDestinationRoot == "" || rule.CategoryPathTemplate == "") {
		return report, errors.New("views: category view enabled without destination root or path template")
	}

	release, err := s.acquireLock(ctx)
	if err != nil {
		return report, err
	}
	defer release()

	docs, err := s.Documents.ListFiled(ctx)
	if err != nil {
		return report, fmt.Errorf("views: list filed documents: %w", err)
	}
	entries, err := s.Entries.ListByView(ctx, domain.CategoryView)
	if err != nil {
		return report, fmt.Errorf("views: list view entries: %w", err)
	}

	byPath := make(map[string]domain.ViewEntry, len(entries))
	for _, e := range entries {
		byPath[entryPathKey(e.Root, e.RelPath)] = e
	}

	// claimed guards against two documents rendering the same view path.
	claimed := make(map[string]domain.ID)
	// desired is the set of current entries per document (current root only);
	// anything recorded outside it is obsolete. Entries of documents whose
	// reconciliation failed this run are skipped by the prune pass, so a
	// failure can never cause a stale entry to be pruned on the same run.
	desired := make(map[domain.ID]map[string]bool)
	skipPrune := make(map[domain.ID]bool)

	for _, doc := range docs {
		if mode == domain.ViewModeDisabled {
			continue
		}
		if doc.FiledPath == "" {
			report.add(RebuildItem{DocumentID: doc.ID, Outcome: ViewOutcomeFailed,
				Detail: "filed document has no filed path"})
			skipPrune[doc.ID] = true
			continue
		}

		rev, assumed, err := s.revisionFor(ctx, doc)
		if err != nil {
			report.add(RebuildItem{DocumentID: doc.ID, Outcome: ViewOutcomeFailed,
				Detail: "load revision: " + err.Error()})
			skipPrune[doc.ID] = true
			continue
		}
		if assumed {
			report.AssumedLatestRevision++
		}

		entity, err := s.Entities.Get(ctx, rev.Metadata.EntityID)
		if err != nil || entity.Name == "" {
			report.add(RebuildItem{DocumentID: doc.ID, Outcome: ViewOutcomeFailed,
				Detail: "filed document has no owner entity"})
			skipPrune[doc.ID] = true
			continue
		}

		categoryPath := ""
		if rev.Metadata.CategoryID != "" && s.Categories != nil {
			if p, err := s.Categories.Path(ctx, rev.Metadata.CategoryID); err == nil {
				categoryPath = p
			}
		}

		rendered, ok, err := rule.RenderCategoryPath(rev.Metadata, entity, doc.ID, categoryPath)
		if err != nil {
			report.add(RebuildItem{DocumentID: doc.ID, Outcome: ViewOutcomeFailed,
				Detail: "render category path: " + err.Error()})
			skipPrune[doc.ID] = true
			continue
		}
		if !ok {
			continue
		}

		pathKey := entryPathKey(rule.CategoryDestinationRoot, rendered.Relative)
		if owner, clash := claimed[pathKey]; clash {
			report.add(RebuildItem{DocumentID: doc.ID, RelPath: rendered.Relative,
				Path:    filepath.Join(rule.CategoryDestinationRoot, rendered.Relative),
				Outcome: ViewOutcomeConflict,
				Detail:  fmt.Sprintf("view path also claimed by document %s", owner)})
			continue
		}
		claimed[pathKey] = doc.ID

		entry, hasEntry := byPath[pathKey]
		if hasEntry && entry.DocumentID != doc.ID {
			report.add(RebuildItem{DocumentID: doc.ID, RelPath: rendered.Relative,
				Path:    filepath.Join(rule.CategoryDestinationRoot, rendered.Relative),
				Outcome: ViewOutcomeConflict,
				Detail:  fmt.Sprintf("view path is recorded for document %s", entry.DocumentID)})
			skipPrune[doc.ID] = true
			continue
		}

		item, err := s.reconcile(ctx, viewRequest{
			doc:          doc,
			rel:          rendered.Relative,
			canonicalAbs: filepath.Join(rule.DestinationRoot, doc.FiledPath),
			rule:         rule,
			mode:         mode,
			metadata:     rev.Metadata,
			entity:       entity,
		}, entry, hasEntry, opts.DryRun)
		if err != nil {
			return report, err
		}
		report.add(item)

		switch item.Outcome {
		case ViewOutcomeCreated, ViewOutcomeUnchanged, ViewOutcomeRepaired, ViewOutcomeAdopted:
			if desired[doc.ID] == nil {
				desired[doc.ID] = make(map[string]bool)
			}
			desired[doc.ID][rendered.Relative] = true
		default:
			skipPrune[doc.ID] = true
		}
	}

	for _, e := range entries {
		if skipPrune[e.DocumentID] {
			continue
		}
		if mode != domain.ViewModeDisabled && e.Root == rule.CategoryDestinationRoot &&
			desired[e.DocumentID] != nil && desired[e.DocumentID][e.RelPath] {
			continue
		}
		if !opts.Prune {
			report.add(RebuildItem{DocumentID: e.DocumentID, RelPath: e.RelPath,
				Path:    filepath.Join(e.Root, e.RelPath),
				Outcome: ViewOutcomePrunable,
				Detail:  "obsolete view entry (rerun with --prune to remove)"})
			continue
		}
		item, err := s.pruneEntry(ctx, e, opts.DryRun)
		if err != nil {
			return report, err
		}
		report.add(item)
	}

	return report, nil
}

// reconcile brings one desired entry into existence, or reports why it
// cannot. The filesystem is inspected before any mutation; objects that do
// not match the ownership record are reported, never overwritten.
func (s *ViewService) reconcile(ctx context.Context, rq viewRequest, entry domain.ViewEntry, hasEntry bool, dryRun bool) (RebuildItem, error) {
	root := rq.rule.CategoryDestinationRoot
	item := RebuildItem{
		DocumentID: rq.doc.ID,
		RelPath:    rq.rel,
		Path:       filepath.Join(root, rq.rel),
	}

	// The canonical file is the source of every derived entry; without it
	// nothing can be created or verified.
	src, err := s.Filer.Inspect(ctx, rq.rule.DestinationRoot, rq.doc.FiledPath)
	if err != nil {
		return item, fmt.Errorf("views: inspect canonical file: %w", err)
	}
	if src.Kind != ports.EntryFile {
		item.Outcome = ViewOutcomeMissing
		item.Detail = "canonical filed file is missing"
		return item, nil
	}

	info, err := s.Filer.Inspect(ctx, root, rq.rel)
	if err != nil {
		return item, fmt.Errorf("views: inspect view path: %w", err)
	}

	switch rq.mode {
	case domain.ViewModeSymlink:
		return s.reconcileSymlink(ctx, rq, entry, hasEntry, dryRun, info, item)
	case domain.ViewModeCopy:
		return s.reconcileCopy(ctx, rq, entry, hasEntry, dryRun, info, item)
	default:
		return item, fmt.Errorf("views: unsupported view mode %q", rq.mode)
	}
}

// reconcileSymlink reconciles one symlink-mode entry.
func (s *ViewService) reconcileSymlink(ctx context.Context, rq viewRequest, entry domain.ViewEntry, hasEntry, dryRun bool, info ports.EntryInfo, item RebuildItem) (RebuildItem, error) {
	root := rq.rule.CategoryDestinationRoot
	targetMatches := info.Kind == ports.EntrySymlink &&
		resolveLinkTarget(root, rq.rel, info.Target) == rq.canonicalAbs

	switch {
	case info.Kind == ports.EntryAbsent:
		if dryRun {
			item.Outcome = ViewOutcomeCreated
			return item, nil
		}
		if _, err := s.Filer.Link(ctx, rq.canonicalAbs, root, rq.rel); err != nil {
			if errors.Is(err, ports.ErrAlreadyExists) {
				// Raced with another writer; the next pass re-inspects.
				item.Outcome = ViewOutcomeFailed
				item.Detail = "view path appeared while creating the symlink"
				return item, nil
			}
			return item, fmt.Errorf("views: link: %w", err)
		}
		if err := s.saveEntry(ctx, rq, entry, hasEntry, domain.ViewModeSymlink, ""); err != nil {
			return item, err
		}
		item.Outcome = ViewOutcomeCreated
		return item, nil

	case targetMatches && !hasEntry:
		// Legacy symlink from before entries were tracked: adopt it.
		if dryRun {
			item.Outcome = ViewOutcomeAdopted
			return item, nil
		}
		if err := s.saveEntry(ctx, rq, entry, false, domain.ViewModeSymlink, ""); err != nil {
			return item, err
		}
		item.Outcome = ViewOutcomeAdopted
		return item, nil

	case targetMatches && hasEntry && entry.Mode != domain.ViewModeSymlink:
		// Object is already the right symlink; only the record is stale
		// (e.g. an interrupted mode switch).
		if dryRun {
			item.Outcome = ViewOutcomeRepaired
			return item, nil
		}
		if err := s.saveEntry(ctx, rq, entry, true, domain.ViewModeSymlink, ""); err != nil {
			return item, err
		}
		item.Outcome = ViewOutcomeRepaired
		return item, nil

	case targetMatches:
		item.Outcome = ViewOutcomeUnchanged
		return item, nil

	case info.Kind == ports.EntrySymlink && hasEntry:
		// Managed symlink pointing at the wrong place: repair it.
		if dryRun {
			item.Outcome = ViewOutcomeRepaired
			return item, nil
		}
		if err := s.Filer.Remove(ctx, root, rq.rel); err != nil && !errors.Is(err, ports.ErrNotFound) {
			return item, fmt.Errorf("views: remove stale symlink: %w", err)
		}
		if _, err := s.Filer.Link(ctx, rq.canonicalAbs, root, rq.rel); err != nil {
			return item, fmt.Errorf("views: repair symlink: %w", err)
		}
		if err := s.saveEntry(ctx, rq, entry, hasEntry, domain.ViewModeSymlink, ""); err != nil {
			return item, err
		}
		item.Outcome = ViewOutcomeRepaired
		return item, nil

	case info.Kind == ports.EntryFile && hasEntry && entry.Mode == domain.ViewModeCopy:
		// Stale copy from an earlier mode switch: replace with a symlink.
		if dryRun {
			item.Outcome = ViewOutcomeRepaired
			return item, nil
		}
		if err := s.Filer.Remove(ctx, root, rq.rel); err != nil {
			return item, fmt.Errorf("views: remove stale copy: %w", err)
		}
		if _, err := s.Filer.Link(ctx, rq.canonicalAbs, root, rq.rel); err != nil {
			return item, fmt.Errorf("views: replace copy with symlink: %w", err)
		}
		if err := s.saveEntry(ctx, rq, entry, true, domain.ViewModeSymlink, ""); err != nil {
			return item, err
		}
		item.Outcome = ViewOutcomeRepaired
		return item, nil

	default:
		if info.Kind == ports.EntrySymlink {
			item.Detail = "unmanaged symlink points somewhere else"
		} else {
			item.Detail = fmt.Sprintf("view path is occupied by a %s", info.Kind)
		}
		item.Outcome = ViewOutcomeConflict
		return item, nil
	}
}

// reconcileCopy reconciles one copy-mode entry.
func (s *ViewService) reconcileCopy(ctx context.Context, rq viewRequest, entry domain.ViewEntry, hasEntry, dryRun bool, info ports.EntryInfo, item RebuildItem) (RebuildItem, error) {
	root := rq.rule.CategoryDestinationRoot

	switch info.Kind {
	case ports.EntryAbsent:
		if dryRun {
			item.Outcome = ViewOutcomeCreated
			return item, nil
		}
		fingerprint, err := s.copyCanonical(ctx, rq)
		if err != nil {
			if errors.Is(err, ports.ErrAlreadyExists) {
				item.Outcome = ViewOutcomeFailed
				item.Detail = "view path appeared while copying"
				return item, nil
			}
			return item, err
		}
		if err := s.saveEntry(ctx, rq, entry, hasEntry, domain.ViewModeCopy, fingerprint); err != nil {
			return item, err
		}
		item.Outcome = ViewOutcomeCreated
		return item, nil

	case ports.EntryFile:
		diskFingerprint, err := s.hashViewFile(ctx, root, rq.rel)
		if err != nil {
			return item, fmt.Errorf("views: hash view copy: %w", err)
		}

		if !hasEntry {
			// Copies were never published untracked; an unrecorded file at
			// the desired path is not ours to touch.
			item.Outcome = ViewOutcomeConflict
			item.Detail = "unmanaged file occupies the view path"
			return item, nil
		}

		switch {
		case entry.Mode == domain.ViewModeCopy && entry.Fingerprint == diskFingerprint:
			item.Outcome = ViewOutcomeUnchanged
			return item, nil

		case entry.Mode == domain.ViewModeSymlink:
			// An interrupted switch left a file whose content must match the
			// canonical source before it is adopted as our copy.
			canonicalFingerprint, err := s.hashViewFile(ctx, rq.rule.DestinationRoot, rq.doc.FiledPath)
			if err != nil {
				return item, fmt.Errorf("views: hash canonical file: %w", err)
			}
			if diskFingerprint != canonicalFingerprint {
				item.Outcome = ViewOutcomeConflict
				item.Detail = "view path holds content that is not the canonical file"
				return item, nil
			}
			if dryRun {
				item.Outcome = ViewOutcomeRepaired
				return item, nil
			}
			if err := s.saveEntry(ctx, rq, entry, true, domain.ViewModeCopy, diskFingerprint); err != nil {
				return item, err
			}
			item.Outcome = ViewOutcomeRepaired
			return item, nil

		default:
			// A managed copy whose content no longer matches its record was
			// modified externally; never overwrite it.
			item.Outcome = ViewOutcomeConflict
			item.Detail = "managed copy does not match its record; it may have been edited"
			return item, nil
		}

	case ports.EntrySymlink:
		if hasEntry && entry.Mode == domain.ViewModeSymlink {
			// Managed symlink to be replaced by a copy.
			if dryRun {
				item.Outcome = ViewOutcomeRepaired
				return item, nil
			}
			if err := s.Filer.Remove(ctx, root, rq.rel); err != nil && !errors.Is(err, ports.ErrNotFound) {
				return item, fmt.Errorf("views: remove symlink: %w", err)
			}
			fingerprint, err := s.copyCanonical(ctx, rq)
			if err != nil {
				return item, err
			}
			if err := s.saveEntry(ctx, rq, entry, true, domain.ViewModeCopy, fingerprint); err != nil {
				return item, err
			}
			item.Outcome = ViewOutcomeRepaired
			return item, nil
		}
		item.Outcome = ViewOutcomeConflict
		item.Detail = "unmanaged symlink occupies the view path"
		return item, nil

	default:
		item.Outcome = ViewOutcomeConflict
		item.Detail = fmt.Sprintf("view path is occupied by a %s", info.Kind)
		return item, nil
	}
}

// pruneEntry removes one obsolete managed entry: it verifies doko still owns
// the object, removes it, then deletes the record.
func (s *ViewService) pruneEntry(ctx context.Context, entry domain.ViewEntry, dryRun bool) (RebuildItem, error) {
	item := RebuildItem{
		DocumentID: entry.DocumentID,
		RelPath:    entry.RelPath,
		Path:       filepath.Join(entry.Root, entry.RelPath),
	}

	info, err := s.Filer.Inspect(ctx, entry.Root, entry.RelPath)
	if err != nil {
		return item, fmt.Errorf("views: inspect prune path: %w", err)
	}

	if info.Kind == ports.EntryAbsent {
		if dryRun {
			item.Outcome = ViewOutcomePruned
			item.Detail = "object already gone; record will be removed"
			return item, nil
		}
		if err := s.Entries.Delete(ctx, entry.ID); err != nil {
			return item, fmt.Errorf("views: delete entry record: %w", err)
		}
		item.Outcome = ViewOutcomePruned
		item.Detail = "record removed (object already gone)"
		return item, nil
	}

	owned, err := s.ownsEntry(ctx, entry, info)
	if err != nil {
		return item, err
	}
	if !owned {
		item.Outcome = ViewOutcomeConflict
		item.Detail = "unmanaged content at view path; not pruned"
		return item, nil
	}

	if dryRun {
		item.Outcome = ViewOutcomePruned
		return item, nil
	}
	if err := s.Filer.Remove(ctx, entry.Root, entry.RelPath); err != nil {
		return item, fmt.Errorf("views: prune object: %w", err)
	}
	if err := s.Entries.Delete(ctx, entry.ID); err != nil {
		return item, fmt.Errorf("views: delete entry record: %w", err)
	}
	item.Outcome = ViewOutcomePruned
	return item, nil
}

// ownsEntry reports whether the filesystem object still matches its record:
// symlinks must resolve to the recorded target; copies must still hash to
// the recorded fingerprint.
func (s *ViewService) ownsEntry(ctx context.Context, entry domain.ViewEntry, info ports.EntryInfo) (bool, error) {
	switch entry.Mode {
	case domain.ViewModeSymlink:
		if info.Kind != ports.EntrySymlink {
			return false, nil
		}
		return resolveLinkTarget(entry.Root, entry.RelPath, info.Target) == filepath.Clean(entry.Target), nil
	case domain.ViewModeCopy:
		if info.Kind != ports.EntryFile {
			return false, nil
		}
		fingerprint, err := s.hashViewFile(ctx, entry.Root, entry.RelPath)
		if err != nil {
			return false, err
		}
		return fingerprint == entry.Fingerprint, nil
	default:
		return false, nil
	}
}

// entryAt loads the ownership record for the (view, root, relPath) location.
func (s *ViewService) entryAt(ctx context.Context, rule domain.RoutingRule, rel string) (domain.ViewEntry, bool, error) {
	entry, err := s.Entries.GetByPath(ctx, domain.CategoryView, rule.CategoryDestinationRoot, rel)
	if errors.Is(err, ports.ErrNotFound) {
		return domain.ViewEntry{}, false, nil
	}
	if err != nil {
		return domain.ViewEntry{}, false, fmt.Errorf("views: load view entry: %w", err)
	}
	return entry, true, nil
}

// saveEntry upserts the ownership record for one reconciled location. The
// filesystem object is always written first, so an interrupted call leaves
// a state the next pass repairs rather than a record lying about disk.
func (s *ViewService) saveEntry(ctx context.Context, rq viewRequest, entry domain.ViewEntry, hasEntry bool, mode domain.ViewMode, fingerprint string) error {
	if !hasEntry {
		entry = domain.ViewEntry{}
	}
	entry.DocumentID = rq.doc.ID
	entry.View = domain.CategoryView
	entry.Root = rq.rule.CategoryDestinationRoot
	entry.RelPath = rq.rel
	entry.Mode = mode
	entry.Target = rq.canonicalAbs
	entry.Fingerprint = fingerprint

	if _, err := s.Entries.Save(ctx, entry); err != nil {
		return fmt.Errorf("views: save view entry: %w", err)
	}
	return nil
}

// copyCanonical streams the canonical file into the view root, publishing it
// atomically, and returns the hex SHA-256 of the copied content.
func (s *ViewService) copyCanonical(ctx context.Context, rq viewRequest) (string, error) {
	src, err := s.Filer.Open(ctx, rq.rule.DestinationRoot, rq.doc.FiledPath)
	if err != nil {
		return "", fmt.Errorf("views: open canonical file: %w", err)
	}
	defer src.Close()

	hasher := sha256.New()
	if _, err := s.Filer.Publish(ctx, io.TeeReader(src, hasher), rq.rule.CategoryDestinationRoot, rq.rel); err != nil {
		return "", fmt.Errorf("views: publish copy: %w", err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// hashViewFile returns the hex SHA-256 of a file inside root/rel.
func (s *ViewService) hashViewFile(ctx context.Context, root, rel string) (string, error) {
	rc, err := s.Filer.Open(ctx, root, rel)
	if err != nil {
		return "", err
	}
	defer rc.Close()

	hasher := sha256.New()
	if _, err := io.Copy(hasher, rc); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// revisionFor returns the revision a document was published from. For
// documents filed before revisions were recorded, the latest revision is
// assumed (reported by the caller as such).
func (s *ViewService) revisionFor(ctx context.Context, doc domain.Document) (domain.DocumentRevision, bool, error) {
	if doc.FiledRevisionID != "" {
		rev, err := s.Documents.GetRevision(ctx, doc.FiledRevisionID)
		if err != nil {
			return domain.DocumentRevision{}, false, err
		}
		return rev, false, nil
	}
	rev, err := s.Documents.LatestRevision(ctx, doc.ID)
	if err != nil {
		return domain.DocumentRevision{}, false, err
	}
	return rev, true, nil
}

// acquireLock takes the cross-process view lock, if configured.
func (s *ViewService) acquireLock(ctx context.Context) (func() error, error) {
	if s.Lock == nil {
		return func() error { return nil }, nil
	}
	release, ok, err := s.Lock(ctx)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrViewBusy
	}
	return release, nil
}

// entryPathKey identifies a view location across roots.
func entryPathKey(root, rel string) string {
	return root + "\x00" + rel
}

// resolveLinkTarget resolves a stored symlink target (absolute or relative
// to the link's directory) to an absolute path.
func resolveLinkTarget(root, rel, target string) string {
	if filepath.IsAbs(target) {
		return filepath.Clean(target)
	}
	linkDir := filepath.Dir(filepath.Join(root, rel))
	return filepath.Clean(filepath.Join(linkDir, target))
}
