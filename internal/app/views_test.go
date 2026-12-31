package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// fakeViewEntries is an in-memory ports.ViewEntryRepository.
type fakeViewEntries struct {
	byID   map[domain.ID]domain.ViewEntry
	nextID int
}

func newFakeViewEntries() *fakeViewEntries {
	return &fakeViewEntries{byID: map[domain.ID]domain.ViewEntry{}}
}

func (f *fakeViewEntries) Save(ctx context.Context, entry domain.ViewEntry) (domain.ViewEntry, error) {
	if entry.View == "" {
		return domain.ViewEntry{}, fmt.Errorf("view is required")
	}
	if entry.ID == "" {
		f.nextID++
		entry.ID = domain.ID(fmt.Sprintf("entry-%d", f.nextID))
	}
	for id, other := range f.byID {
		if id != entry.ID && other.View == entry.View && other.Root == entry.Root && other.RelPath == entry.RelPath {
			return domain.ViewEntry{}, fmt.Errorf("duplicate view location: %w", ports.ErrAlreadyExists)
		}
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}
	entry.UpdatedAt = time.Now()
	f.byID[entry.ID] = entry
	return entry, nil
}

func (f *fakeViewEntries) GetByPath(ctx context.Context, view, root, relPath string) (domain.ViewEntry, error) {
	for _, e := range f.byID {
		if e.View == view && e.Root == root && e.RelPath == relPath {
			return e, nil
		}
	}
	return domain.ViewEntry{}, ports.ErrNotFound
}

func (f *fakeViewEntries) ListByView(ctx context.Context, view string) ([]domain.ViewEntry, error) {
	var out []domain.ViewEntry
	for _, e := range f.byID {
		if e.View == view {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeViewEntries) Delete(ctx context.Context, id domain.ID) error {
	if _, ok := f.byID[id]; !ok {
		return ports.ErrNotFound
	}
	delete(f.byID, id)
	return nil
}

// newViewCategoryRepo seeds the shared fake category repo with the tree:
// cars > c200d > insurances, plus a sibling "other".
func newViewCategoryRepo() *fakeCategoryRepo {
	repo := newFakeCategoryRepo()
	repo.Create(context.Background(), domain.Category{ID: "cat-cars", Name: "Cars"})
	repo.Create(context.Background(), domain.Category{ID: "cat-c200d", Name: "C200D", ParentID: "cat-cars"})
	repo.Create(context.Background(), domain.Category{ID: "cat-ins", Name: "Insurances", ParentID: "cat-c200d"})
	repo.Create(context.Background(), domain.Category{ID: "cat-other", Name: "Other"})
	return repo
}

// viewHarness wires a ViewService over fakes with a fixed layout: canonical
// documents under /filed, the category view under /view. Filed documents are
// categorized under cars/c200d/insurances.
type viewHarness struct {
	svc      *ViewService
	docs     *fakeDocRepo
	entities *fakeEntityRepo
	filer    *fakeFiler
	entries  *fakeViewEntries
	rule     domain.RoutingRule
}

const (
	viewDestRoot = "/filed"
	viewViewRoot = "/view"
)

func newViewHarness(mode domain.ViewMode, template string) *viewHarness {
	docs := newFakeDocRepo()
	entities := &fakeEntityRepo{}
	filer := newFakeFiler()
	entries := newFakeViewEntries()

	entity := domain.Entity{ID: "e1", Name: "Acme S.A.", Kind: domain.EntityPerson}
	entities.Save(context.Background(), entity)

	rule := domain.RoutingRule{
		ID:                      "r1",
		DestinationRoot:         viewDestRoot,
		PathTemplate:            "{scope}/{entity}/{year}/{document_date}_{issuer}_{document_type}_{short_id}.pdf",
		CategoryDestinationRoot: viewViewRoot,
		CategoryPathTemplate:    template,
		CategoryViewMode:        string(mode),
	}

	svc := &ViewService{
		Documents:  docs,
		Entities:   entities,
		Categories: &CategoryService{Categories: newViewCategoryRepo()},
		Filer:      filer,
		Entries:    entries,
	}
	return &viewHarness{svc: svc, docs: docs, entities: entities, filer: filer, entries: entries, rule: rule}
}

// fileDoc registers one filed document with a canonical file on the filer.
func (h *viewHarness) fileDoc(t *testing.T, docID, canonicalRel string) domain.Document {
	t.Helper()
	ctx := context.Background()

	content := []byte("pdf:" + string(docID))
	if _, err := h.filer.Publish(ctx, newByteReader(string(content)), viewDestRoot, canonicalRel); err != nil {
		t.Fatalf("publish canonical: %v", err)
	}

	rev := domain.DocumentRevision{
		ID:             domain.ID(docID + "-rev"),
		DocumentID:     domain.ID(docID),
		RevisionNumber: 1,
		Metadata: domain.Metadata{
			DocumentType: "invoice",
			Issuer:       "CSSF",
			EntityID:     "e1",
			CategoryID:   "cat-ins",
			DocumentDate: viewDate(2025),
		},
	}
	if _, err := h.docs.SaveRevision(ctx, rev); err != nil {
		t.Fatalf("save revision: %v", err)
	}

	doc, err := h.docs.Create(ctx, domain.Document{
		ID: domain.ID(docID), BatchID: "b1", Status: domain.DocumentFiled,
		FiledPath: canonicalRel, FiledRevisionID: rev.ID,
	})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	return doc
}

func newByteReader(s string) *byteReader { return &byteReader{data: s} }

func viewDate(year int) *time.Time {
	d := time.Date(year, 6, 15, 0, 0, 0, 0, time.UTC)
	return &d
}

// desiredRel renders the harness template exactly as the service does for a
// filed document (published revision, category from the category tree).
func (h *viewHarness) desiredRel(t *testing.T, docID string) string {
	t.Helper()
	doc, err := h.docs.Get(context.Background(), domain.ID(docID))
	if err != nil {
		t.Fatalf("get doc: %v", err)
	}
	rev, err := h.docs.GetRevision(context.Background(), doc.FiledRevisionID)
	if err != nil {
		t.Fatalf("get revision: %v", err)
	}
	entity, _ := h.entities.Get(context.Background(), rev.Metadata.EntityID)
	categoryPath, err := h.svc.Categories.Path(context.Background(), rev.Metadata.CategoryID)
	if err != nil {
		t.Fatalf("category path: %v", err)
	}
	rendered, ok, err := h.rule.RenderCategoryPath(rev.Metadata, entity, domain.ID(docID), categoryPath)
	if err != nil || !ok {
		t.Fatalf("render category path: ok=%v err=%v", ok, err)
	}
	return rendered.Relative
}

func TestRebuildCreatesMissingSymlinkAndIsIdempotent(t *testing.T) {
	h := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme_s.a/2025/doc1.pdf")
	rel := h.desiredRel(t, "doc1")

	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if report.Created != 1 {
		t.Fatalf("created = %d, want 1", report.Created)
	}
	node, ok := h.filer.tree[nodeKey(viewViewRoot, rel)]
	if !ok || node.kind != ports.EntrySymlink || node.target != viewDestRoot+"/person/acme_s.a/2025/doc1.pdf" {
		t.Fatalf("view entry = %+v, ok=%v", node, ok)
	}

	report, err = h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild again: %v", err)
	}
	if report.Unchanged != 1 || report.Created != 0 || report.Repaired != 0 {
		t.Fatalf("second pass = created %d, repaired %d, unchanged %d; want 0/0/1",
			report.Created, report.Repaired, report.Unchanged)
	}
}

func TestRebuildCreatesCopyAndDetectsEdits(t *testing.T) {
	h := newViewHarness(domain.ViewModeCopy, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	rel := h.desiredRel(t, "doc1")

	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if report.Created != 1 {
		t.Fatalf("created = %d, want 1", report.Created)
	}
	node, ok := h.filer.tree[nodeKey(viewViewRoot, rel)]
	if !ok || node.kind != ports.EntryFile || string(node.content) != "pdf:doc1" {
		t.Fatalf("view copy = %+v, ok=%v", node, ok)
	}

	// An unchanged pass stays unchanged.
	report, _ = h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if report.Unchanged != 1 {
		t.Fatalf("unchanged = %d, want 1", report.Unchanged)
	}

	// A user-edited copy is a conflict; doko never overwrites it.
	h.filer.tree[nodeKey(viewViewRoot, rel)].content = []byte("edited")
	report, err = h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if report.Conflicts != 1 {
		t.Fatalf("conflicts = %d, want 1", report.Conflicts)
	}
	if got := h.filer.tree[nodeKey(viewViewRoot, rel)].content; string(got) != "edited" {
		t.Fatalf("edited copy was overwritten: %q", got)
	}
}

func TestRebuildRepairsDeletedSymlink(t *testing.T) {
	h := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	rel := h.desiredRel(t, "doc1")

	if _, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{}); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if err := h.filer.Remove(context.Background(), viewViewRoot, rel); err != nil {
		t.Fatalf("delete symlink: %v", err)
	}

	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if report.Created != 1 || report.Unchanged != 0 {
		t.Fatalf("repair pass = created %d unchanged %d, want 1/0", report.Created, report.Unchanged)
	}
	if node := h.filer.tree[nodeKey(viewViewRoot, rel)]; node == nil || node.kind != ports.EntrySymlink {
		t.Fatalf("symlink not restored: %+v", node)
	}
}

func TestRebuildModeSwitchPreservesCanonical(t *testing.T) {
	h := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	rel := h.desiredRel(t, "doc1")

	if _, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{}); err != nil {
		t.Fatalf("symlink rebuild: %v", err)
	}

	// Switch to copy mode: the managed symlink is replaced by a copy.
	h.rule.CategoryViewMode = string(domain.ViewModeCopy)
	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("copy rebuild: %v", err)
	}
	if report.Repaired != 1 {
		t.Fatalf("repaired = %d, want 1 (report %+v)", report.Repaired, report)
	}
	node := h.filer.tree[nodeKey(viewViewRoot, rel)]
	if node == nil || node.kind != ports.EntryFile || string(node.content) != "pdf:doc1" {
		t.Fatalf("copy after switch = %+v", node)
	}

	// Switch back to symlink mode.
	h.rule.CategoryViewMode = string(domain.ViewModeSymlink)
	report, err = h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("symlink rebuild 2: %v", err)
	}
	if report.Repaired != 1 {
		t.Fatalf("repaired = %d, want 1", report.Repaired)
	}
	node = h.filer.tree[nodeKey(viewViewRoot, rel)]
	if node == nil || node.kind != ports.EntrySymlink {
		t.Fatalf("symlink after switch back = %+v", node)
	}

	// The canonical file was never touched.
	if got := h.filer.tree[nodeKey(viewDestRoot, "person/acme/2025/doc1.pdf")].content; string(got) != "pdf:doc1" {
		t.Fatalf("canonical changed: %q", got)
	}
}

func TestRebuildTemplateChangePrunesOnlyOldManagedEntry(t *testing.T) {
	h := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	oldRel := h.desiredRel(t, "doc1")

	if _, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{}); err != nil {
		t.Fatalf("rebuild: %v", err)
	}

	// Change the naming template.
	h.rule.CategoryPathTemplate = "{category}/{document_year}/doc_{issuer}_{short_id}.pdf"
	newRel := h.desiredRel(t, "doc1")

	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if report.Created != 1 || report.Prunable != 1 {
		t.Fatalf("after template change = created %d, prunable %d, want 1/1", report.Created, report.Prunable)
	}
	if _, ok := h.filer.tree[nodeKey(viewViewRoot, oldRel)]; !ok {
		t.Fatal("old entry vanished without --prune")
	}

	// An unrelated user file must survive the prune.
	unmanaged := "somebody-else/file.txt"
	if _, err := h.filer.Publish(context.Background(), newByteReader("mine"), viewViewRoot, unmanaged); err != nil {
		t.Fatalf("publish unmanaged: %v", err)
	}

	report, err = h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{Prune: true})
	if err != nil {
		t.Fatalf("prune rebuild: %v", err)
	}
	if report.Pruned != 1 {
		t.Fatalf("pruned = %d, want 1 (report %+v)", report.Pruned, report)
	}
	if _, ok := h.filer.tree[nodeKey(viewViewRoot, oldRel)]; ok {
		t.Fatal("old managed entry still exists after prune")
	}
	if _, ok := h.filer.tree[nodeKey(viewViewRoot, newRel)]; !ok {
		t.Fatal("new managed entry missing after prune")
	}
	if got := h.filer.tree[nodeKey(viewViewRoot, unmanaged)].content; string(got) != "mine" {
		t.Fatalf("unmanaged file was modified: %q", got)
	}
}

func TestRebuildAdoptsLegacySymlinkAndConflictsOnOthers(t *testing.T) {
	h := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	rel := h.desiredRel(t, "doc1")

	// A pre-tracking symlink pointing at this document's canonical file.
	if _, err := h.filer.Link(context.Background(), viewDestRoot+"/person/acme/2025/doc1.pdf", viewViewRoot, rel); err != nil {
		t.Fatalf("legacy link: %v", err)
	}

	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if report.Adopted != 1 {
		t.Fatalf("adopted = %d, want 1 (report %+v)", report.Adopted, report)
	}

	// A symlink pointing elsewhere is a conflict, never repaired.
	h2 := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h2.fileDoc(t, "doc2", "person/acme/2025/doc2.pdf")
	rel2 := h2.desiredRel(t, "doc2")
	if _, err := h2.filer.Link(context.Background(), viewDestRoot+"/somewhere/else.pdf", viewViewRoot, rel2); err != nil {
		t.Fatalf("foreign link: %v", err)
	}
	report, err = h2.svc.Rebuild(context.Background(), h2.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild 2: %v", err)
	}
	node := h2.filer.tree[nodeKey(viewViewRoot, rel2)]
	if report.Conflicts != 1 || node == nil || node.target != viewDestRoot+"/somewhere/else.pdf" {
		t.Fatalf("foreign link was touched: conflicts=%d node=%+v", report.Conflicts, node)
	}
}

func TestRebuildDryRunMutatesNothing(t *testing.T) {
	h := newViewHarness(domain.ViewModeCopy, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	rel := h.desiredRel(t, "doc1")

	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if report.Created != 1 {
		t.Fatalf("dry-run created = %d, want 1", report.Created)
	}
	if _, ok := h.filer.tree[nodeKey(viewViewRoot, rel)]; ok {
		t.Fatal("dry run wrote to the filesystem")
	}
	if entries, _ := h.entries.ListByView(context.Background(), domain.CategoryView); len(entries) != 0 {
		t.Fatal("dry run wrote view entries")
	}
}

func TestRebuildReportsMissingCanonicalAndKeepsEntry(t *testing.T) {
	h := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")

	// File the view entry, then remove the canonical file behind doko's back.
	if _, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{}); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if err := h.filer.Remove(context.Background(), viewDestRoot, "person/acme/2025/doc1.pdf"); err != nil {
		t.Fatalf("remove canonical: %v", err)
	}

	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if report.MissingSource != 1 || !report.HasProblems() {
		t.Fatalf("missing = %d, want 1 (report %+v)", report.MissingSource, report)
	}
}

func TestRebuildDisabledModePrunesOnlyWithPrune(t *testing.T) {
	h := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	rel := h.desiredRel(t, "doc1")

	if _, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{}); err != nil {
		t.Fatalf("rebuild: %v", err)
	}

	h.rule.CategoryViewMode = string(domain.ViewModeDisabled)
	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("disabled rebuild: %v", err)
	}
	if report.Prunable != 1 {
		t.Fatalf("prunable = %d, want 1", report.Prunable)
	}
	if _, ok := h.filer.tree[nodeKey(viewViewRoot, rel)]; !ok {
		t.Fatal("entry removed without --prune")
	}

	report, err = h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{Prune: true})
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if report.Pruned != 1 {
		t.Fatalf("pruned = %d, want 1", report.Pruned)
	}
	if _, ok := h.filer.tree[nodeKey(viewViewRoot, rel)]; ok {
		t.Fatal("entry still exists after prune")
	}
}

func TestRebuildRecoversInterruptedModeSwitch(t *testing.T) {
	// The filesystem object was replaced but the record update never
	// happened: the row still describes the old mode.
	h := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	rel := h.desiredRel(t, "doc1")

	if _, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{}); err != nil {
		t.Fatalf("rebuild: %v", err)
	}

	// Simulate the interrupted switch to copy: replace the symlink with a
	// file holding the canonical content, but leave the record as symlink.
	if err := h.filer.Remove(context.Background(), viewViewRoot, rel); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := h.filer.Publish(context.Background(), newByteReader("pdf:doc1"), viewViewRoot, rel); err != nil {
		t.Fatalf("publish: %v", err)
	}

	h.rule.CategoryViewMode = string(domain.ViewModeCopy)
	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if report.Repaired != 1 || report.Unchanged != 0 {
		t.Fatalf("interrupted switch = repaired %d unchanged %d, want 1/0", report.Repaired, report.Unchanged)
	}

	// Same interrupted state, but the file is not the canonical content:
	// a conflict, never overwritten.
	h2 := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h2.fileDoc(t, "doc9", "person/acme/2025/doc9.pdf")
	rel9 := h2.desiredRel(t, "doc9")
	if _, err := h2.svc.Rebuild(context.Background(), h2.rule, RebuildOptions{}); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	h2.filer.Remove(context.Background(), viewViewRoot, rel9)
	h2.filer.Publish(context.Background(), newByteReader("someone else's data"), viewViewRoot, rel9)
	h2.rule.CategoryViewMode = string(domain.ViewModeCopy)
	report, err = h2.svc.Rebuild(context.Background(), h2.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild 2: %v", err)
	}
	if report.Conflicts != 1 {
		t.Fatalf("conflicts = %d, want 1", report.Conflicts)
	}
	if got := h2.filer.tree[nodeKey(viewViewRoot, rel9)].content; string(got) != "someone else's data" {
		t.Fatalf("foreign content overwritten: %q", got)
	}
}

func TestRebuildRejectsPathCollisionBetweenDocuments(t *testing.T) {
	// Two documents whose view template renders the same path.
	h := newViewHarness(domain.ViewModeSymlink, "{category}/one.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	h.fileDoc(t, "doc2", "person/acme/2025/doc2.pdf")

	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if report.Created != 1 || report.Conflicts != 1 {
		t.Fatalf("collision pass = created %d conflicts %d, want 1/1", report.Created, report.Conflicts)
	}
}

func TestRebuildUsesFiledRevisionNotLatest(t *testing.T) {
	h := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	rel := h.desiredRel(t, "doc1")

	// A later, unfiled revision moves the document into another category.
	rev2 := domain.DocumentRevision{
		ID: domain.ID("doc1-rev2"), DocumentID: "doc1", RevisionNumber: 2,
		Metadata: domain.Metadata{
			DocumentType: "invoice",
			Issuer:       "CSSF",
			EntityID:     "e1",
			CategoryID:   "cat-other",
			DocumentDate: viewDate(2025),
		},
	}
	if _, err := h.docs.SaveRevision(context.Background(), rev2); err != nil {
		t.Fatalf("save revision 2: %v", err)
	}

	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	// The entry must reflect the published revision's category, not the newer one.
	if _, ok := h.filer.tree[nodeKey(viewViewRoot, rel)]; !ok {
		t.Fatalf("entry for published revision missing (report %+v)", report)
	}
	if report.AssumedLatestRevision != 0 {
		t.Fatalf("assumed latest = %d, want 0", report.AssumedLatestRevision)
	}
}

func TestRebuildAssumesLatestRevisionForLegacyDocuments(t *testing.T) {
	h := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	doc := h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	rel := h.desiredRel(t, "doc1")

	// Simulate a document filed before revisions were recorded.
	doc.FiledRevisionID = ""
	h.docs.Update(context.Background(), doc)

	report, err := h.svc.Rebuild(context.Background(), h.rule, RebuildOptions{})
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if report.Created != 1 || report.AssumedLatestRevision != 1 {
		t.Fatalf("legacy pass = created %d, assumed %d, want 1/1", report.Created, report.AssumedLatestRevision)
	}
	if _, ok := h.filer.tree[nodeKey(viewViewRoot, rel)]; !ok {
		t.Fatal("entry for legacy document missing")
	}
}

func TestEnsureConflictingPathDoesNotFailCanonicalFiling(t *testing.T) {
	h := newViewHarness(domain.ViewModeSymlink, "{category}/{document_year}/doc_{short_id}.pdf")
	h.fileDoc(t, "doc1", "person/acme/2025/doc1.pdf")
	rel := h.desiredRel(t, "doc1")

	// An unmanaged file sits at the desired view path.
	h.filer.Publish(context.Background(), newByteReader("not ours"), viewViewRoot, rel)

	doc, _ := h.docs.Get(context.Background(), "doc1")
	rev, _ := h.docs.GetRevision(context.Background(), doc.FiledRevisionID)
	entity, _ := h.entities.Get(context.Background(), rev.Metadata.EntityID)
	categoryPath, _ := h.svc.Categories.Path(context.Background(), rev.Metadata.CategoryID)

	result, err := h.svc.Ensure(context.Background(), EnsureRequest{
		DocumentID:    doc.ID,
		RevisionID:    rev.ID,
		CanonicalPath: viewDestRoot + "/person/acme/2025/doc1.pdf",
		Rule:          h.rule,
		Metadata:      rev.Metadata,
		Entity:        entity,
		CategoryPath:  categoryPath,
	})
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if result.Outcome != ViewOutcomeConflict {
		t.Fatalf("outcome = %q, want conflict", result.Outcome)
	}
	if got := h.filer.tree[nodeKey(viewViewRoot, rel)].content; string(got) != "not ours" {
		t.Fatalf("unmanaged file overwritten: %q", got)
	}
}
