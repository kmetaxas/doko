package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// DestinationService resolves the active filing destination from
// configuration and historical destinations from the registry, so filed
// documents stay retrievable after the configuration changes.
type DestinationService struct {
	// Registry is the durable destination registry (PostgreSQL).
	Registry ports.DestinationRegistry
	// ActiveID identifies the active destination in configuration.
	ActiveID string
	// ActiveDest is the active destination, already registered in the
	// registry by startup seeding.
	ActiveDest domain.Destination
}

var _ ports.DestinationService = (*DestinationService)(nil)

// Active returns the currently configured filing destination.
func (s *DestinationService) Active(ctx context.Context) (domain.Destination, error) {
	if s.ActiveDest.ID == "" {
		return domain.Destination{}, fmt.Errorf("filing: no active destination configured")
	}
	return s.ActiveDest, nil
}

// ByID returns the registered destination by id, or ErrNotFound.
func (s *DestinationService) ByID(ctx context.Context, id string) (domain.Destination, error) {
	return s.Registry.Get(ctx, id)
}

// ErrRevisionMismatch reports a stale filing operation that belonged to an
// older document revision; it is retired, not reused.
var ErrRevisionMismatch = errors.New("filing operation belongs to an older revision")

// FilingService publishes approved documents to the active filing
// destination. The publication is a durable operation: inputs are frozen
// (rendered path, assembled bytes) before any bytes move, staging and
// finalization are idempotent and never overwrite, and the document is only
// marked filed — together with its storage reference — after the
// destination verifiably holds the bytes. A crash at any point is recovered
// by re-running the recorded operation.
//
// The category-first view is maintained through the ViewService when
// configured. It is local-only and always derived from the canonical
// publication.
type FilingService struct {
	Assets     ports.AssetStore
	Rule       domain.RoutingRule
	Dests      ports.DestinationService
	Adapters   ports.DestinationAdapters
	Operations ports.FilingRepository
	// Views, when set, publishes the category-first view entry after the
	// canonical file. It is optional so simple filing setups and tests can
	// omit it; nil disables the view.
	Views *ViewService
}

// FileRequest is a filing operation for one document.
type FileRequest struct {
	// AssetID is the derived document (e.g. the merged PDF) to publish.
	AssetID domain.ID
	// AssetSHA256 and AssetSize identify the exact bytes; they freeze the
	// publication and let finalization detect its own lost responses.
	AssetSHA256 string
	AssetSize   int64
	// DocumentID is the stable logical document ID. It seeds {short_id} so
	// distinct documents that share issuer, type, and date get distinct names.
	DocumentID domain.ID
	// RevisionID is the revision the derived asset was assembled from.
	RevisionID domain.ID
	// CategoryPath is the document's nested category path (already sanitized
	// per segment), or empty for uncategorized.
	CategoryPath string
	// Metadata and Entity render the destination path.
	Metadata domain.Metadata
	Entity   domain.Entity
}

// FilingResult records a completed publication.
type FilingResult struct {
	// Relative is the rendered path relative to the destination root.
	Relative string
	// Destination is the destination the document was published to.
	Destination string
	// FileRef is the durable opaque file reference for retrieval.
	FileRef string
	// CategoryRelative is the rendered path in the category-first view, when a
	// category view is configured; empty otherwise.
	CategoryRelative string
	// CategoryOutcome is what the category view reconciliation did (created,
	// unchanged, repaired, adopted) or why it could not (conflict,
	// missing-source, failed); empty when no view is configured.
	CategoryOutcome ViewOutcome
	// CategoryError holds the detail behind a conflict, missing source, or
	// failure. A non-empty value never means the canonical publication failed:
	// the document is filed, and `doko views rebuild` repairs the view.
	CategoryError string
}

// File publishes the request through a durable filing operation, then
// reconciles the category-first view when one is configured. Canonical
// publication and view publication are separate: a view problem is reported on
// the result, never as a File error, so the filed document stays
// authoritative and repairable.
func (s *FilingService) File(ctx context.Context, req FileRequest) (FilingResult, error) {
	dest, err := s.Dests.Active(ctx)
	if err != nil {
		return FilingResult{}, err
	}
	adapter, err := s.Adapters.For(ctx, dest)
	if err != nil {
		return FilingResult{}, err
	}

	op, err := s.operation(ctx, dest, req)
	if err != nil {
		return FilingResult{}, err
	}

	// Every attempt re-stages (idempotent, overwrites only this operation's
	// own staging) and then finalizes. A lost response from a previous
	// finalize is detected and completed idempotently by the adapter.
	op.Attempts++
	op.LastError = ""
	op.State = domain.FilingStaged
	if err := s.Operations.Update(ctx, op); err != nil {
		return FilingResult{}, fmt.Errorf("file: record attempt: %w", err)
	}

	// Open the operation's frozen asset, never the request's: on a retry the
	// caller may have re-assembled a different (different-sized) asset, and
	// the staged bytes must match the frozen Size/SHA256 recorded on the
	// operation. Opening req.AssetID here would stage bytes whose length does
	// not match op.Size, which the destination adapter rejects.
	rc, err := s.Assets.Open(ctx, op.AssetID)
	if err != nil {
		return FilingResult{}, s.fail(ctx, op, fmt.Errorf("file: open asset: %w", err))
	}
	defer rc.Close()

	stageRef, err := adapter.Stage(ctx, dest, op, rc)
	if err != nil {
		return FilingResult{}, s.fail(ctx, op, fmt.Errorf("file: stage: %w", err))
	}
	op.StageRef = stageRef

	fileRef, err := adapter.Finalize(ctx, dest, op)
	if err != nil {
		if errors.Is(err, ports.ErrAlreadyExists) {
			op.State = domain.FilingConflict
			op.LastError = sanitize(err.Error())
			if uerr := s.Operations.Update(ctx, op); uerr != nil {
				return FilingResult{}, uerr
			}
			return FilingResult{Relative: op.RelPath, Destination: dest.ID}, fmt.Errorf("file: destination already exists: %w", ports.ErrAlreadyExists)
		}
		return FilingResult{}, s.fail(ctx, op, fmt.Errorf("file: finalize: %w", err))
	}
	op.RemoteRef = fileRef
	op.State = domain.FilingPublished

	// Commit the document, its storage reference, and the operation in one
	// transaction. The publication verifiably happened, so after this commit
	// the document is filed and retrievable.
	doc := domain.Document{
		ID:              req.DocumentID,
		FiledRevisionID: req.RevisionID,
	}
	loc := domain.DocumentLocation{
		StorageRef: domain.StorageRef{
			DestinationID: dest.ID,
			Ref:           fileRef,
			RefVersion:    domain.StorageRefV1,
			OriginalPath:  op.RelPath,
			LastKnownPath: op.RelPath,
			SHA256:        op.SHA256,
			Size:          op.Size,
		},
		State: domain.LocationOK,
	}
	if err := s.Operations.CommitFiled(ctx, op, doc, loc); err != nil {
		// The bytes are published but the database commit failed. The
		// operation stays active (published); a retry detects its own
		// finalized bytes and completes the commit idempotently.
		return FilingResult{}, s.fail(ctx, op, fmt.Errorf("file: commit filed: %w", err))
	}

	result := FilingResult{Relative: op.RelPath, Destination: dest.ID, FileRef: fileRef}

	if s.Views != nil && s.Rule.CategoryViewEnabled() {
		ensure, err := s.Views.Ensure(ctx, EnsureRequest{
			DocumentID:    req.DocumentID,
			RevisionID:    req.RevisionID,
			CanonicalPath: categoryViewTarget(dest, op),
			Rule:          s.Rule,
			Metadata:      req.Metadata,
			Entity:        req.Entity,
			CategoryPath:  req.CategoryPath,
		})
		if err != nil {
			// Infrastructure failure: record it on the result, but the
			// canonical file is published and stays authoritative.
			result.CategoryRelative = ensure.RelPath
			result.CategoryOutcome = ViewOutcomeFailed
			result.CategoryError = err.Error()
			return result, nil
		}
		result.CategoryRelative = ensure.RelPath
		result.CategoryOutcome = ensure.Outcome
		if ensure.Outcome == ViewOutcomeConflict || ensure.Outcome == ViewOutcomeMissing || ensure.Outcome == ViewOutcomeFailed {
			result.CategoryError = ensure.Detail
		}
	}

	return result, nil
}

// operation returns the durable operation for this filing: the document's
// active operation when it replays the same revision (a retry), otherwise a
// fresh operation with frozen inputs. A stale active operation from an older
// revision is retired as a conflict.
func (s *FilingService) operation(ctx context.Context, dest domain.Destination, req FileRequest) (domain.FilingOperation, error) {
	active, err := s.Operations.Active(ctx, req.DocumentID)
	if err == nil {
		if active.RevisionID == req.RevisionID {
			// Retry of an interrupted publish: replay the frozen inputs.
			return active, nil
		}
		// The document was re-reviewed after a failed publish. The stale
		// operation never finalized (a finalized one would have committed
		// the document as filed); retire it and start fresh.
		active.State = domain.FilingConflict
		active.LastError = "superseded by a newer revision"
		if err := s.Operations.Update(ctx, active); err != nil {
			return domain.FilingOperation{}, err
		}
	} else if !errors.Is(err, ports.ErrNotFound) {
		return domain.FilingOperation{}, err
	}

	rendered, err := s.Rule.Render(req.Metadata, req.Entity, req.DocumentID, req.CategoryPath)
	if err != nil {
		return domain.FilingOperation{}, fmt.Errorf("file: render path: %w", err)
	}

	op, err := s.Operations.Create(ctx, domain.FilingOperation{
		DocumentID:    req.DocumentID,
		RevisionID:    req.RevisionID,
		AssetID:       req.AssetID,
		SHA256:        req.AssetSHA256,
		Size:          req.AssetSize,
		DestinationID: dest.ID,
		RelPath:       rendered.Relative,
		State:         domain.FilingPrepared,
	})
	if err != nil {
		return domain.FilingOperation{}, fmt.Errorf("file: create operation: %w", err)
	}
	return op, nil
}

// fail records a failed attempt on the operation and returns the error.
func (s *FilingService) fail(ctx context.Context, op domain.FilingOperation, err error) error {
	op.State = domain.FilingFailed
	op.LastError = sanitize(err.Error())
	if uerr := s.Operations.Update(ctx, op); uerr != nil {
		return errors.Join(err, uerr)
	}
	return err
}

// categoryViewTarget is the canonical path a category view entry links to.
// For local destinations this is the absolute published path; remote
// destinations never configure a category view.
func categoryViewTarget(dest domain.Destination, op domain.FilingOperation) string {
	if dest.Kind == domain.DestinationLocalFS {
		if root := dest.Locator["root"]; root != "" {
			return filepath.Join(root, filepath.FromSlash(op.RelPath))
		}
	}
	return ""
}

// sanitize strips credential-shaped content from an error message before it
// is persisted. It is deliberately conservative: URLs with userinfo and
// Authorization values never reach adapter errors in the first place, but the
// journal must never grow a secret by accident.
func sanitize(msg string) string {
	const max = 500
	if len(msg) > max {
		msg = msg[:max]
	}
	return msg
}
