package app

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
)

// recordingPDF records the page lists it is asked to collect and whether it was
// asked to merge, writing minimal output so assembly can proceed.
type recordingPDF struct {
	collected [][]int
	merged    int
}

func (r *recordingPDF) PageCount(ctx context.Context, src io.ReadSeeker) (int, error) { return 0, nil }
func (r *recordingPDF) Collect(ctx context.Context, src io.ReadSeeker, pages []int, dst io.Writer) error {
	r.collected = append(r.collected, append([]int(nil), pages...))
	_, err := dst.Write([]byte("pdf"))
	return err
}
func (r *recordingPDF) Merge(ctx context.Context, sources []io.ReadSeeker, dst io.Writer) error {
	r.merged++
	_, err := dst.Write([]byte("merged"))
	return err
}

func (r *recordingPDF) OverlayPages(ctx context.Context, src io.ReadSeeker, overlays map[int][]byte, dst io.Writer) error {
	_, err := io.Copy(dst, src)
	return err
}

// overlayingPDF records the overlays each assembly stamps while otherwise
// behaving like the plain fake.
type overlayingPDF struct {
	fakePDF
	stamped []map[int][]byte
}

func (f *overlayingPDF) OverlayPages(ctx context.Context, src io.ReadSeeker, overlays map[int][]byte, dst io.Writer) error {
	f.stamped = append(f.stamped, overlays)
	_, err := io.Copy(dst, src)
	return err
}

func TestAssemblerSingleAsset(t *testing.T) {
	assets := newFakeAssetStore()
	asset, err := assets.Put(context.Background(), io.NopCloser(strings.NewReader("srcpdf")))
	if err != nil {
		t.Fatal(err)
	}

	pages := &fakePageRepo{pages: []domain.SourcePage{
		{ID: "p1", AssetID: asset.ID, Number: 1},
		{ID: "p2", AssetID: asset.ID, Number: 3},
	}}

	pdf := &recordingPDF{}
	a := &DocumentAssembler{Assets: assets, Pages: pages, PDF: pdf}

	rev := domain.DocumentRevision{PageRefs: []domain.PageRef{{PageID: "p1"}, {PageID: "p2"}}}
	got, err := a.Assemble(context.Background(), rev)
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	if got.ID == "" {
		t.Fatal("derived asset has no id")
	}
	if len(pdf.collected) != 1 {
		t.Fatalf("collected %d times, want 1", len(pdf.collected))
	}
	if !reflect.DeepEqual(pdf.collected[0], []int{1, 3}) {
		t.Fatalf("collected pages = %v, want [1 3]", pdf.collected[0])
	}
	if pdf.merged != 0 {
		t.Fatalf("merged %d times, want 0 (single asset)", pdf.merged)
	}
}

func TestAssemblerMultiAssetMerges(t *testing.T) {
	assets := newFakeAssetStore()
	assetA, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("a")))
	assetB, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("b")))

	pages := &fakePageRepo{pages: []domain.SourcePage{
		{ID: "pa", AssetID: assetA.ID, Number: 1},
		{ID: "pb", AssetID: assetB.ID, Number: 2},
	}}

	pdf := &recordingPDF{}
	a := &DocumentAssembler{Assets: assets, Pages: pages, PDF: pdf}

	rev := domain.DocumentRevision{PageRefs: []domain.PageRef{{PageID: "pa"}, {PageID: "pb"}}}
	if _, err := a.Assemble(context.Background(), rev); err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	if len(pdf.collected) != 2 {
		t.Fatalf("collected %d times, want 2", len(pdf.collected))
	}
	if pdf.merged != 1 {
		t.Fatalf("merged %d times, want 1", pdf.merged)
	}
}

func TestAssemblerEmptyRevision(t *testing.T) {
	a := &DocumentAssembler{Assets: newFakeAssetStore(), Pages: &fakePageRepo{}, PDF: &recordingPDF{}}
	if _, err := a.Assemble(context.Background(), domain.DocumentRevision{}); err == nil {
		t.Fatal("expected error for empty revision")
	}
}

func TestAssemblerStampsOverlaysInPageOrder(t *testing.T) {
	assets := newFakeAssetStore()
	asset, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("srcpdf")))
	overlay1, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("layer-1")))
	overlay3, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("layer-3")))

	pages := &fakePageRepo{pages: []domain.SourcePage{
		{ID: "p1", AssetID: asset.ID, Number: 1, OverlayAssetID: overlay1.ID},
		{ID: "p2", AssetID: asset.ID, Number: 2}, // no overlay (embedded text)
		{ID: "p3", AssetID: asset.ID, Number: 3, OverlayAssetID: overlay3.ID},
		{ID: "p4", AssetID: asset.ID, Number: 4, OverlayAssetID: "missing-overlay"},
	}}

	pdf := &overlayingPDF{}
	a := &DocumentAssembler{Assets: assets, Pages: pages, PDF: pdf}

	rev := domain.DocumentRevision{PageRefs: []domain.PageRef{
		{PageID: "p1"}, {PageID: "p2"}, {PageID: "p3"}, {PageID: "p4"},
	}}
	if _, err := a.Assemble(context.Background(), rev); err != nil {
		t.Fatalf("Assemble: %v", err)
	}

	if len(pdf.stamped) != 1 {
		t.Fatalf("OverlayPages called %d times, want 1", len(pdf.stamped))
	}
	got := pdf.stamped[0]
	if len(got) != 2 {
		t.Fatalf("overlays = %v, want the two resolvable ones", got)
	}
	if string(got[1]) != "layer-1" || string(got[3]) != "layer-3" {
		t.Fatalf("overlays = %v, want page 1 and 3 in document order", got)
	}
}

func TestAssemblerWithoutOverlaysDoesNotStamp(t *testing.T) {
	assets := newFakeAssetStore()
	asset, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("srcpdf")))

	pages := &fakePageRepo{pages: []domain.SourcePage{
		{ID: "p1", AssetID: asset.ID, Number: 1},
	}}
	pdf := &overlayingPDF{}
	a := &DocumentAssembler{Assets: assets, Pages: pages, PDF: pdf}

	rev := domain.DocumentRevision{PageRefs: []domain.PageRef{{PageID: "p1"}}}
	if _, err := a.Assemble(context.Background(), rev); err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	if len(pdf.stamped) != 0 {
		t.Fatalf("OverlayPages called %d times, want 0", len(pdf.stamped))
	}
}
