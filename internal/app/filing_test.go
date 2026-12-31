package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// fakeFiler records the publish call and models a tiny filesystem: files
// and symlinks created under (root, rel) keys can be inspected, opened and
// removed.
type fakeFiler struct {
	lastRel        string
	lastRoot       string
	content        []byte
	lastLinkRel    string
	lastLinkRoot   string
	lastLinkTarget string

	tree map[string]*fakeNode
}

// fakeNode is one in-memory filesystem entry.
type fakeNode struct {
	kind    ports.EntryKind
	target  string // symlink target (as stored)
	content []byte // file content
}

func newFakeFiler() *fakeFiler {
	return &fakeFiler{tree: map[string]*fakeNode{}}
}

func nodeKey(destRoot, relPath string) string {
	return destRoot + "\x00" + relPath
}

func (f *fakeFiler) Publish(ctx context.Context, src io.Reader, destRoot, relPath string) (string, error) {
	b, err := io.ReadAll(src)
	if err != nil {
		return "", err
	}
	key := nodeKey(destRoot, relPath)
	if _, exists := f.tree[key]; exists {
		return "", fmt.Errorf("filer: %w: %s", ports.ErrAlreadyExists, key)
	}
	f.content = b
	f.lastRel = relPath
	f.lastRoot = destRoot
	f.tree[key] = &fakeNode{kind: ports.EntryFile, content: b}
	return filepath.Join(destRoot, relPath), nil
}

func (f *fakeFiler) Link(ctx context.Context, target, destRoot, relPath string) (string, error) {
	key := nodeKey(destRoot, relPath)
	if _, exists := f.tree[key]; exists {
		return "", fmt.Errorf("filer: %w: %s", ports.ErrAlreadyExists, key)
	}
	f.lastLinkTarget = target
	f.lastLinkRel = relPath
	f.lastLinkRoot = destRoot
	f.tree[key] = &fakeNode{kind: ports.EntrySymlink, target: target}
	return filepath.Join(destRoot, relPath), nil
}

func (f *fakeFiler) Open(ctx context.Context, destRoot, relPath string) (io.ReadCloser, error) {
	node, ok := f.tree[nodeKey(destRoot, relPath)]
	if !ok {
		return nil, fmt.Errorf("filer: %w: %s", ports.ErrNotFound, relPath)
	}
	if node.kind != ports.EntryFile {
		return nil, fmt.Errorf("filer: not a regular file: %s", relPath)
	}
	return io.NopCloser(bytes.NewReader(node.content)), nil
}

func (f *fakeFiler) Inspect(ctx context.Context, destRoot, relPath string) (ports.EntryInfo, error) {
	node, ok := f.tree[nodeKey(destRoot, relPath)]
	if !ok {
		return ports.EntryInfo{Kind: ports.EntryAbsent}, nil
	}
	info := ports.EntryInfo{Kind: node.kind, Target: node.target}
	if node.kind == ports.EntryFile {
		info.Size = int64(len(node.content))
	}
	return info, nil
}

func (f *fakeFiler) Remove(ctx context.Context, destRoot, relPath string) error {
	key := nodeKey(destRoot, relPath)
	node, ok := f.tree[key]
	if !ok {
		return fmt.Errorf("filer: %w: %s", ports.ErrNotFound, key)
	}
	if node.kind == ports.EntryDir {
		return fmt.Errorf("filer: refusing to remove directory: %s", key)
	}
	delete(f.tree, key)
	return nil
}

func TestFilingServiceRendersAndPublishes(t *testing.T) {
	assets := newFakeAssetStore()
	asset, err := assets.Put(context.Background(), io.NopCloser(&byteReader{data: "pdf-bytes"}))
	if err != nil {
		t.Fatal(err)
	}

	d := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	filer := newFakeFiler()
	svc := &FilingService{Assets: assets, Filer: filer}

	req := FileRequest{
		AssetID:      asset.ID,
		DocumentID:   domain.ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"),
		CategoryPath: "statements",
		Rule: domain.RoutingRule{
			DestinationRoot: "/inbox",
			PathTemplate:    "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}_{short_id}.pdf",
		},
		Metadata: domain.Metadata{
			DocumentType: "CCSS",
			Issuer:       "CSSF",
			DocumentDate: &d,
			TaxYear:      2026,
		},
		Entity: domain.Entity{Name: "Acme S.A.", Kind: domain.EntityPerson},
	}

	result, err := svc.File(context.Background(), req)
	if err != nil {
		t.Fatalf("File: %v", err)
	}
	if result.Relative != "person/acme_s.a/statements/2026/2026-11-03_cssf_ccss_fbd33bdb.pdf" {
		t.Fatalf("Relative = %q", result.Relative)
	}
	if filer.content == nil {
		t.Fatal("filer did not receive content")
	}
}

func TestFilingServiceMissingFieldFails(t *testing.T) {
	assets := newFakeAssetStore()
	asset, _ := assets.Put(context.Background(), io.NopCloser(&byteReader{data: "x"}))
	svc := &FilingService{Assets: assets, Filer: newFakeFiler()}

	req := FileRequest{
		AssetID:  asset.ID,
		Rule:     domain.RoutingRule{PathTemplate: "{entity}/{year}.pdf"},
		Metadata: domain.Metadata{}, // no date, no tax year
		Entity:   domain.Entity{Name: "Acme", Kind: domain.EntityPerson},
	}
	if _, err := svc.File(context.Background(), req); err == nil {
		t.Fatal("expected error for missing field")
	}
}

func TestFilingServiceCreatesCategoryLink(t *testing.T) {
	assets := newFakeAssetStore()
	asset, err := assets.Put(context.Background(), io.NopCloser(&byteReader{data: "pdf-bytes"}))
	if err != nil {
		t.Fatal(err)
	}

	d := time.Date(2025, 6, 15, 0, 0, 0, 0, time.UTC)
	filer := newFakeFiler()
	entries := newFakeViewEntries()
	svc := &FilingService{Assets: assets, Filer: filer, Views: &ViewService{
		Filer: filer, Entries: entries,
	}}

	req := FileRequest{
		AssetID:      asset.ID,
		DocumentID:   domain.ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"),
		RevisionID:   domain.ID("11111111-2222-3333-4444-555555555555"),
		CategoryPath: "cars/c200d/insurances",
		Rule: domain.RoutingRule{
			DestinationRoot:         "/filed",
			PathTemplate:            "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}_{short_id}.pdf",
			CategoryDestinationRoot: "/filed-by-category",
			CategoryPathTemplate:    "{category}/{document_year}/document_{issuer}_{document_type}_{short_id}.pdf",
		},
		Metadata: domain.Metadata{
			DocumentType: "insurance",
			Issuer:       "CSSF",
			DocumentDate: &d,
		},
		Entity: domain.Entity{Name: "Acme S.A.", Kind: domain.EntityPerson},
	}

	result, err := svc.File(context.Background(), req)
	if err != nil {
		t.Fatalf("File: %v", err)
	}

	if result.CategoryRelative != "cars/c200d/insurances/2025/document_cssf_insurance_fbd33bdb.pdf" {
		t.Fatalf("CategoryRelative = %q", result.CategoryRelative)
	}
	if result.CategoryOutcome != ViewOutcomeCreated {
		t.Fatalf("CategoryOutcome = %q, want created", result.CategoryOutcome)
	}
	if result.CategoryError != "" {
		t.Fatalf("CategoryError = %q, want empty", result.CategoryError)
	}
	node, ok := filer.tree[nodeKey("/filed-by-category", result.CategoryRelative)]
	if !ok {
		t.Fatal("category view entry was not created")
	}
	if node.kind != ports.EntrySymlink || node.target != result.Destination {
		t.Fatalf("view entry = %+v, want a symlink to %s", node, result.Destination)
	}
	saved, err := entries.GetByPath(context.Background(), domain.CategoryView, "/filed-by-category", result.CategoryRelative)
	if err != nil {
		t.Fatalf("saved entry: %v", err)
	}
	if saved.DocumentID != req.DocumentID || saved.Mode != domain.ViewModeSymlink || saved.Target != result.Destination {
		t.Fatalf("saved entry = %+v", saved)
	}
}

func TestFilingServiceSkipsCategoryLinkWhenUnconfigured(t *testing.T) {
	assets := newFakeAssetStore()
	asset, _ := assets.Put(context.Background(), io.NopCloser(&byteReader{data: "x"}))

	d := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	filer := newFakeFiler()
	svc := &FilingService{Assets: assets, Filer: filer}

	req := FileRequest{
		AssetID:      asset.ID,
		DocumentID:   domain.ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"),
		CategoryPath: "cars",
		Rule: domain.RoutingRule{
			DestinationRoot: "/filed",
			PathTemplate:    "{scope}/{entity}/{year}.pdf",
		},
		Metadata: domain.Metadata{DocumentType: "invoice", DocumentDate: &d},
		Entity:   domain.Entity{Name: "Acme", Kind: domain.EntityPerson},
	}

	result, err := svc.File(context.Background(), req)
	if err != nil {
		t.Fatalf("File: %v", err)
	}
	if result.CategoryRelative != "" {
		t.Fatalf("CategoryRelative = %q, want empty", result.CategoryRelative)
	}
	if result.CategoryOutcome != "" {
		t.Fatalf("CategoryOutcome = %q, want empty", result.CategoryOutcome)
	}
	if filer.lastLinkRel != "" {
		t.Fatalf("unexpected link call: %q", filer.lastLinkRel)
	}
}

// byteReader is a minimal io.Reader over a string, for the fake asset store.
type byteReader struct {
	data string
	off  int
}

func (r *byteReader) Read(p []byte) (int, error) {
	if r.off >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.off:])
	r.off += n
	return n, nil
}
