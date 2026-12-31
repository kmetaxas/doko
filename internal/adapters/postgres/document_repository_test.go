package postgres

import (
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

func TestDocumentCreateGetUpdate(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)

	created, err := repo.Create(ctx, domain.Document{BatchID: batch.ID, Title: "March statement", FiledPath: "inbox/march.pdf"})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	if created.ID == "" {
		t.Fatal("created document has no id")
	}
	if created.Status != domain.DocumentPending {
		t.Errorf("status = %q, want %q", created.Status, domain.DocumentPending)
	}
	if created.FiledPath != "inbox/march.pdf" {
		t.Errorf("filed_path = %q, want inbox/march.pdf", created.FiledPath)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Errorf("timestamps are unset: %+v", created)
	}

	got, err := repo.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get document: %v", err)
	}
	if got.ID != created.ID || got.BatchID != batch.ID || got.Title != "March statement" {
		t.Errorf("get document = %+v, want %+v", got, created)
	}
	if got.FiledPath != "inbox/march.pdf" {
		t.Errorf("filed_path = %q, want inbox/march.pdf", got.FiledPath)
	}
	if !got.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("created_at = %v, want %v", got.CreatedAt, created.CreatedAt)
	}

	created.Status = domain.DocumentReady
	created.Title = "March statement (reviewed)"
	created.FiledPath = "inbox/march_reviewed.pdf"
	if err := repo.Update(ctx, created); err != nil {
		t.Fatalf("update document: %v", err)
	}

	got, err = repo.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get document after update: %v", err)
	}
	if got.Status != domain.DocumentReady {
		t.Errorf("status = %q, want %q", got.Status, domain.DocumentReady)
	}
	if got.Title != "March statement (reviewed)" {
		t.Errorf("title = %q, want %q", got.Title, "March statement (reviewed)")
	}
	if got.FiledPath != "inbox/march_reviewed.pdf" {
		t.Errorf("filed_path = %q, want inbox/march_reviewed.pdf", got.FiledPath)
	}
	if !got.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("created_at changed on update: %v -> %v", created.CreatedAt, got.CreatedAt)
	}
	if got.UpdatedAt.Before(created.UpdatedAt) {
		t.Errorf("updated_at went backwards: %v -> %v", created.UpdatedAt, got.UpdatedAt)
	}
}

func TestDocumentNotFound(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	if _, err := repo.Get(ctx, domain.NewID()); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("get missing document: err = %v, want ports.ErrNotFound", err)
	}
	if err := repo.Update(ctx, domain.Document{ID: domain.NewID(), Status: domain.DocumentReady}); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("update missing document: err = %v, want ports.ErrNotFound", err)
	}
	if _, err := repo.LatestRevision(ctx, domain.NewID()); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("latest revision of missing document: err = %v, want ports.ErrNotFound", err)
	}
}

func TestDocumentSaveAndLoadRevisions(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc := saveDocument(t, store, batch.ID, "Statement")

	assetID := insertAsset(t, store, ctx)
	pageOne := insertSourcePage(t, store, ctx, assetID, 1)
	pageTwo := insertSourcePage(t, store, ctx, assetID, 2)
	pageThree := insertSourcePage(t, store, ctx, assetID, 3)

	documentDate := time.Date(2024, 3, 31, 0, 0, 0, 0, time.UTC)
	firstMetadata := domain.Metadata{
		DocumentType: "statement",
		Issuer:       "Acme Bank",
		EntityID:     domain.NewID(),
		DocumentDate: &documentDate,
		TaxYear:      2024,
		Language:     "en",
	}
	first, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 1,
		PageRefs:       []domain.PageRef{{PageID: pageOne}},
		Metadata:       firstMetadata,
	})
	if err != nil {
		t.Fatalf("save first revision: %v", err)
	}
	if first.ID == "" {
		t.Fatal("saved revision has no id")
	}
	if first.CreatedAt.IsZero() {
		t.Error("saved revision has no created_at")
	}

	period := domain.Period{
		Start: time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC),
		End:   time.Date(2024, 3, 31, 0, 0, 0, 0, time.UTC),
	}
	secondMetadata := domain.Metadata{
		DocumentType:  "statement",
		Issuer:        "Acme Bank",
		EntityID:      firstMetadata.EntityID,
		CoveredPeriod: &period,
		References:    []string{"account 123"},
		Title:         "March",
	}
	secondPageRefs := []domain.PageRef{
		{PageID: pageThree, Rotation: 90},
		{PageID: pageOne},
		{PageID: pageTwo, Rotation: 180},
	}
	secondExtra := map[string]any{
		"account_number": "DE00 9876 5432 1098",
		"notes":          "annual summary",
	}
	second, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 2,
		PageRefs:       secondPageRefs,
		Metadata:       secondMetadata,
		Extra:          secondExtra,
	})
	if err != nil {
		t.Fatalf("save second revision: %v", err)
	}

	latest, err := repo.LatestRevision(ctx, doc.ID)
	if err != nil {
		t.Fatalf("latest revision: %v", err)
	}
	if latest.ID != second.ID || latest.RevisionNumber != 2 {
		t.Fatalf("latest revision = (id %q, number %d), want (id %q, number 2)",
			latest.ID, latest.RevisionNumber, second.ID)
	}
	if !reflect.DeepEqual(latest.PageRefs, secondPageRefs) {
		t.Errorf("page refs = %#v, want %#v", latest.PageRefs, secondPageRefs)
	}
	if !reflect.DeepEqual(latest.Metadata, secondMetadata) {
		t.Errorf("metadata = %#v, want %#v", latest.Metadata, secondMetadata)
	}
	if !reflect.DeepEqual(latest.Extra, secondExtra) {
		t.Errorf("extra = %#v, want %#v", latest.Extra, secondExtra)
	}
	if !latest.CreatedAt.Equal(second.CreatedAt) {
		t.Errorf("created_at = %v, want %v", latest.CreatedAt, second.CreatedAt)
	}
}

func TestDocumentLatestRevisionWithoutPages(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc := saveDocument(t, store, batch.ID, "Empty")

	// A revision may carry metadata only; page refs are optional.
	if _, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 1,
		Metadata:       domain.Metadata{DocumentType: "receipt"},
	}); err != nil {
		t.Fatalf("save revision: %v", err)
	}

	latest, err := repo.LatestRevision(ctx, doc.ID)
	if err != nil {
		t.Fatalf("latest revision: %v", err)
	}
	if len(latest.PageRefs) != 0 {
		t.Errorf("page refs = %#v, want empty", latest.PageRefs)
	}
}

func TestDocumentSaveRevisionValidation(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc := saveDocument(t, store, batch.ID, "Statement")

	if _, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 0,
	}); err == nil {
		t.Error("save revision with number 0: want error, got nil")
	}

	if _, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 1,
	}); err != nil {
		t.Fatalf("save revision: %v", err)
	}
	if _, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     doc.ID,
		RevisionNumber: 1,
	}); err == nil {
		t.Error("save duplicate revision number: want error, got nil")
	}

	if _, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID:     domain.NewID(),
		RevisionNumber: 1,
	}); err == nil {
		t.Error("save revision for missing document: want error, got nil")
	}
}

func TestDocumentDelete(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc := saveDocument(t, store, batch.ID, "Discard me")

	if err := repo.Delete(ctx, doc.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.Get(ctx, doc.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("get after delete: want ErrNotFound, got %v", err)
	}
	// Deleting a non-existent document is ErrNotFound, not a silent success.
	if err := repo.Delete(ctx, doc.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("delete missing document: want ErrNotFound, got %v", err)
	}
}

func TestDocumentFiledRevisionRoundTrip(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Documents()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)

	doc, err := repo.Create(ctx, domain.Document{BatchID: batch.ID, Title: "Statement"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if doc.FiledRevisionID != "" {
		t.Fatalf("fresh document has filed revision %q", doc.FiledRevisionID)
	}

	rev, err := repo.SaveRevision(ctx, domain.DocumentRevision{
		DocumentID: doc.ID, RevisionNumber: 1,
		Metadata: domain.Metadata{DocumentType: "invoice", Issuer: "CSSF"},
	})
	if err != nil {
		t.Fatalf("save revision: %v", err)
	}

	doc.Status = domain.DocumentFiled
	doc.FiledPath = "person/acme/2025/doc.pdf"
	doc.FiledRevisionID = rev.ID
	if err := repo.Update(ctx, doc); err != nil {
		t.Fatalf("update: %v", err)
	}

	got, err := repo.Get(ctx, doc.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.FiledRevisionID != rev.ID {
		t.Fatalf("filed revision = %q, want %q", got.FiledRevisionID, rev.ID)
	}

	// GetRevision returns the recorded revision with its pages.
	asset, err := store.Assets().Save(ctx, domain.Asset{SHA256: "page-asset", Size: 9, MIMEType: "application/pdf", Path: "/page-asset.pdf"})
	if err != nil {
		t.Fatalf("save asset: %v", err)
	}
	page := domain.SourcePage{AssetID: asset.ID}
	savedPage, err := store.Pages().Save(ctx, page)
	if err != nil {
		t.Fatalf("save page: %v", err)
	}
	if _, err := store.Pool().Exec(ctx,
		`insert into document_revision_pages (revision_id, page_id, position, rotation)
		 values ($1, $2, 0, 0)`, string(rev.ID), string(savedPage.ID)); err != nil {
		t.Fatalf("link page: %v", err)
	}
	gotRev, err := repo.GetRevision(ctx, rev.ID)
	if err != nil {
		t.Fatalf("GetRevision: %v", err)
	}
	if gotRev.ID != rev.ID || len(gotRev.PageRefs) != 1 || gotRev.PageRefs[0].PageID != savedPage.ID {
		t.Fatalf("GetRevision = %+v", gotRev)
	}

	// ListFiled returns only filed documents.
	pending, err := repo.Create(ctx, domain.Document{BatchID: batch.ID, Title: "Pending"})
	if err != nil {
		t.Fatalf("create pending: %v", err)
	}
	filed, err := repo.ListFiled(ctx)
	if err != nil {
		t.Fatalf("ListFiled: %v", err)
	}
	if len(filed) != 1 || filed[0].ID != doc.ID {
		t.Fatalf("ListFiled = %+v, want only %s", filed, doc.ID)
	}
	if pending.ID == doc.ID {
		t.Fatal("unreachable")
	}
}

func TestViewEntryRepository(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.ViewEntries()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc, err := store.Documents().Create(ctx, domain.Document{BatchID: batch.ID, Status: domain.DocumentFiled})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}

	entry, err := repo.Save(ctx, domain.ViewEntry{
		DocumentID: doc.ID, View: domain.CategoryView,
		Root: "/view", RelPath: "cars/2025/doc.pdf",
		Mode: domain.ViewModeSymlink, Target: "/filed/person/acme/doc.pdf",
	})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if entry.ID == "" {
		t.Fatal("entry has no id")
	}

	got, err := repo.GetByPath(ctx, domain.CategoryView, "/view", "cars/2025/doc.pdf")
	if err != nil {
		t.Fatalf("GetByPath: %v", err)
	}
	if got.ID != entry.ID || got.Mode != domain.ViewModeSymlink || got.Target != "/filed/person/acme/doc.pdf" {
		t.Fatalf("GetByPath = %+v", got)
	}

	// Upsert by ID updates in place.
	got.Mode = domain.ViewModeCopy
	got.Fingerprint = "abc123"
	saved, err := repo.Save(ctx, got)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if saved.ID != got.ID {
		t.Fatalf("upsert changed the id: %q -> %q", got.ID, saved.ID)
	}

	// A second entry for a different document cannot steal the same path.
	doc2, err := store.Documents().Create(ctx, domain.Document{BatchID: batch.ID, Status: domain.DocumentFiled})
	if err != nil {
		t.Fatalf("create document 2: %v", err)
	}
	if _, err := repo.Save(ctx, domain.ViewEntry{
		DocumentID: doc2.ID, View: domain.CategoryView,
		Root: "/view", RelPath: "cars/2025/doc.pdf",
		Mode: domain.ViewModeSymlink,
	}); err == nil {
		t.Fatal("expected duplicate-location error")
	}

	// Entries across roots list together.
	if _, err := repo.Save(ctx, domain.ViewEntry{
		DocumentID: doc.ID, View: domain.CategoryView,
		Root: "/old-view", RelPath: "cars/doc.pdf",
		Mode: domain.ViewModeSymlink,
	}); err != nil {
		t.Fatalf("save second entry: %v", err)
	}
	entries, err := repo.ListByView(ctx, domain.CategoryView)
	if err != nil {
		t.Fatalf("ListByView: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("ListByView = %d entries, want 2", len(entries))
	}

	if err := repo.Delete(ctx, got.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := repo.GetByPath(ctx, domain.CategoryView, "/view", "cars/2025/doc.pdf"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("deleted entry still readable: %v", err)
	}
	if err := repo.Delete(ctx, got.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("Delete missing = %v, want ErrNotFound", err)
	}
}

func TestTryViewLockExcludesConcurrentHolders(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()

	release, ok, err := store.TryViewLock(ctx)
	if err != nil {
		t.Fatalf("TryViewLock: %v", err)
	}
	if !ok {
		t.Fatal("first lock acquisition failed")
	}

	// A second holder on a different connection is excluded.
	other, err := Open(ctx, Config{URL: os.Getenv("TEST_DATABASE_URL"), MaxConns: 2})
	if err != nil {
		t.Fatalf("open second store: %v", err)
	}
	defer other.Close()
	if _, ok, err := other.TryViewLock(ctx); err != nil {
		t.Fatalf("second TryViewLock: %v", err)
	} else if ok {
		t.Fatal("second lock acquisition succeeded while held")
	}

	if err := release(); err != nil {
		t.Fatalf("release: %v", err)
	}

	// The freed lock is acquirable again, and the new release path must
	// actually let go (an unreleased pooled connection would hang Close).
	release2, ok, err := other.TryViewLock(ctx)
	if err != nil || !ok {
		t.Fatalf("acquire after release: ok=%v err=%v", ok, err)
	}
	if err := release2(); err != nil {
		t.Fatalf("release second acquisition: %v", err)
	}
}
