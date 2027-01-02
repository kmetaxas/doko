package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// DocumentFileService retrieves the filed PDF of a document. It resolves the
// document's durable storage reference — destination plus opaque file
// reference — so retrieval never depends on a filesystem path, and
// documents stay retrievable after the user renames or moves the file at the
// destination (as long as the destination backend allows identity-based
// access).
//
// Retrieval performs lazy validation: the observation (ok, missing,
// inaccessible, content changed) is persisted on the document's location
// record without touching Doko's document intelligence. A temporary failure
// is never recorded as a deletion, and a missing or changed file never
// deletes the document's metadata or embeddings.
type DocumentFileService struct {
	Documents    ports.DocumentRepository
	Locations    ports.LocationRepository
	Destinations ports.DestinationService
	Adapters     ports.DestinationAdapters
}

// DocumentFile is a filed document's bytes, opened for serving.
type DocumentFile struct {
	// DocumentID is the logical document the bytes belong to.
	DocumentID domain.ID
	// Location is the document's storage reference with its identity fields.
	Location domain.DocumentLocation
	// Content is the file bytes. The caller closes it.
	Content io.ReadCloser
	// Size is the byte size of Content, when known.
	Size int64
	// Name is the file name to present to the client.
	Name string
}

// Open retrieves the filed PDF of a document. It returns an error wrapping
// ports.ErrNotFound when the document exists but its bytes cannot be found at
// the destination, and records the observation.
func (s *DocumentFileService) Open(ctx context.Context, documentID domain.ID) (DocumentFile, error) {
	doc, err := s.Documents.Get(ctx, documentID)
	if err != nil {
		return DocumentFile{}, fmt.Errorf("document file: load document: %w", err)
	}
	if doc.Status != domain.DocumentFiled {
		return DocumentFile{}, fmt.Errorf("document file: document is not filed: %w", ports.ErrNotFound)
	}

	loc, err := s.Locations.Get(ctx, documentID)
	if err != nil {
		// Filed before storage references existed: fall back to the legacy
		// filed path against the active destination.
		if errors.Is(err, ports.ErrNotFound) {
			return s.openLegacy(ctx, doc)
		}
		return DocumentFile{}, fmt.Errorf("document file: load location: %w", err)
	}

	dest, err := s.Destinations.ByID(ctx, loc.DestinationID)
	if err != nil {
		return DocumentFile{}, fmt.Errorf("document file: destination %q unavailable: %w", loc.DestinationID, err)
	}
	adapter, err := s.Adapters.For(ctx, dest)
	if err != nil {
		return DocumentFile{}, fmt.Errorf("document file: adapter for %s: %w", dest.Kind, err)
	}

	// Observe first: the metadata decides between missing, inaccessible, and
	// content-changed without downloading the bytes.
	stat, err := adapter.Stat(ctx, dest, loc.Ref)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			_ = s.Locations.Observe(ctx, documentID, domain.LocationMissing, time.Now().UTC())
			return DocumentFile{}, fmt.Errorf("document file: %w", ports.ErrNotFound)
		}
		// Connectivity or permission problems are transient: record
		// inaccessibility, never deletion.
		_ = s.Locations.Observe(ctx, documentID, domain.LocationInaccessible, time.Now().UTC())
		return DocumentFile{}, fmt.Errorf("document file: stat destination: %w", err)
	}

	state := domain.LocationOK
	if loc.Size > 0 && stat.Size != loc.Size {
		// The current bytes differ from what Doko published: serve them, but
		// mark the location so the UI can warn that Doko's extracted text may
		// be stale. Doko never overwrites the destination file or silently
		// reclassifies.
		state = domain.LocationContentChanged
	}

	content, err := adapter.Open(ctx, dest, loc.Ref)
	if err != nil {
		if errors.Is(err, ports.ErrNotFound) {
			_ = s.Locations.Observe(ctx, documentID, domain.LocationMissing, time.Now().UTC())
			return DocumentFile{}, fmt.Errorf("document file: %w", ports.ErrNotFound)
		}
		_ = s.Locations.Observe(ctx, documentID, domain.LocationInaccessible, time.Now().UTC())
		return DocumentFile{}, fmt.Errorf("document file: open destination: %w", err)
	}

	_ = s.Locations.Observe(ctx, documentID, state, time.Now().UTC())

	return DocumentFile{
		DocumentID: documentID,
		Location:   loc,
		Content:    content,
		Size:       stat.Size,
		Name:       fileNameOf(loc.LastKnownPath, loc.OriginalPath, string(documentID)),
	}, nil
}

// openLegacy serves documents filed before storage references existed, using
// their recorded filed path against the active destination.
func (s *DocumentFileService) openLegacy(ctx context.Context, doc domain.Document) (DocumentFile, error) {
	if doc.FiledPath == "" {
		return DocumentFile{}, fmt.Errorf("document file: %w", ports.ErrNotFound)
	}
	dest, err := s.Destinations.Active(ctx)
	if err != nil {
		return DocumentFile{}, fmt.Errorf("document file: %w: %v", ports.ErrNotFound, err)
	}
	adapter, err := s.Adapters.For(ctx, dest)
	if err != nil {
		return DocumentFile{}, fmt.Errorf("document file: adapter for %s: %w", dest.Kind, err)
	}

	content, err := adapter.Open(ctx, dest, doc.FiledPath)
	if err != nil {
		return DocumentFile{}, fmt.Errorf("document file: %w", ports.ErrNotFound)
	}
	return DocumentFile{
		DocumentID: doc.ID,
		Location: domain.DocumentLocation{
			StorageRef: domain.StorageRef{
				DestinationID: dest.ID,
				Ref:           doc.FiledPath,
				RefVersion:    domain.StorageRefV1,
				OriginalPath:  doc.FiledPath,
			},
		},
		Content: content,
		Name:    fileNameOf(doc.FiledPath, "", string(doc.ID)),
	}, nil
}

// fileNameOf picks a client-facing file name from the recorded paths,
// preferring the last known path, then the original, then a default.
func fileNameOf(paths ...string) string {
	for _, p := range paths {
		if p == "" {
			continue
		}
		if name := path.Base(p); name != "" && name != "/" && name != "." {
			return name
		}
	}
	return "document.pdf"
}
