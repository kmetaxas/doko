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
