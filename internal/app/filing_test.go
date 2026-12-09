package app

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

// fakeFiler records the publish call without touching the filesystem.
type fakeFiler struct {
	lastRel  string
	lastRoot string
	content  []byte
}

func (f *fakeFiler) Publish(ctx context.Context, src io.Reader, destRoot, relPath string) (string, error) {
	b, err := io.ReadAll(src)
	if err != nil {
		return "", err
	}
	f.content = b
	f.lastRel = relPath
	f.lastRoot = destRoot
	return filepath.Join(destRoot, relPath), nil
}

func TestFilingServiceRendersAndPublishes(t *testing.T) {
	assets := newFakeAssetStore()
	asset, err := assets.Put(context.Background(), io.NopCloser(&byteReader{data: "pdf-bytes"}))
	if err != nil {
		t.Fatal(err)
	}

	d := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	filer := &fakeFiler{}
	svc := &FilingService{Assets: assets, Filer: filer}

	req := FileRequest{
		AssetID:    asset.ID,
		DocumentID: domain.ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"),
		Rule: domain.RoutingRule{
			DestinationRoot: "/inbox",
			PathTemplate:    "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}_{short_id}.pdf",
			Categories:      map[string]string{"CCSS": "statements"},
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
	svc := &FilingService{Assets: assets, Filer: &fakeFiler{}}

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
