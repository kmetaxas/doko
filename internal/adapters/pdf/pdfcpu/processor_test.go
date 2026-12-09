package pdfcpu

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func TestPageCount(t *testing.T) {
	tests := []struct {
		name string
		pdf  []byte
		want int
	}{
		{name: "generated single page", pdf: buildPDF([]float64{300}), want: 1},
		{name: "two page fixture", pdf: readFixture(t, "two-page.pdf"), want: 2},
		{name: "three page fixture", pdf: readFixture(t, "three-page.pdf"), want: 3},
	}

	processor := New()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			count, err := processor.PageCount(context.Background(), bytes.NewReader(tt.pdf))
			if err != nil {
				t.Fatalf("PageCount: %v", err)
			}
			if count != tt.want {
				t.Errorf("PageCount = %d, want %d", count, tt.want)
			}
		})
	}
}

func TestPageCountRejectsInvalidPDF(t *testing.T) {
	if _, err := New().PageCount(context.Background(), bytes.NewReader([]byte("not a pdf"))); err == nil {
		t.Fatal("PageCount of non-PDF input succeeded, want error")
	}
}

func TestPageCountRejectsNilReader(t *testing.T) {
	if _, err := New().PageCount(context.Background(), nil); !errors.Is(err, ErrNilReader) {
		t.Fatalf("PageCount(nil) error = %v, want %v", err, ErrNilReader)
	}
}

func TestCollectPageCountAndOrder(t *testing.T) {
	tests := []struct {
		name  string
		pages []int
		want  []float64 // expected page widths, in output order
	}{
		{name: "subset in reverse order", pages: []int{3, 1}, want: []float64{300, 100}},
		{name: "single page", pages: []int{2}, want: []float64{200}},
		{name: "duplicate page", pages: []int{2, 2, 1}, want: []float64{200, 200, 100}},
	}

	src := readFixture(t, "three-page.pdf")
	processor := New()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var dst bytes.Buffer
			if err := processor.Collect(context.Background(), bytes.NewReader(src), tt.pages, &dst); err != nil {
				t.Fatalf("Collect: %v", err)
			}

			if got := pageCount(t, dst.Bytes()); got != len(tt.pages) {
				t.Errorf("collected page count = %d, want %d", got, len(tt.pages))
			}
			if got := pageWidths(t, dst.Bytes()); !slices.Equal(got, tt.want) {
				t.Errorf("collected page widths = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCollectRejectsOutOfRangePage(t *testing.T) {
	src := readFixture(t, "three-page.pdf")
	processor := New()

	for _, page := range []int{-1, 0, 4} {
		var dst bytes.Buffer
		err := processor.Collect(context.Background(), bytes.NewReader(src), []int{page}, &dst)
		if !errors.Is(err, ErrPageOutOfRange) {
			t.Errorf("Collect(page %d) error = %v, want %v", page, err, ErrPageOutOfRange)
		}
	}
}

func TestCollectRejectsEmptyPageList(t *testing.T) {
	src := readFixture(t, "three-page.pdf")
	processor := New()

	for _, pages := range [][]int{nil, []int{}} {
		var dst bytes.Buffer
		err := processor.Collect(context.Background(), bytes.NewReader(src), pages, &dst)
		if !errors.Is(err, ErrEmptyPageList) {
			t.Errorf("Collect(%v) error = %v, want %v", pages, err, ErrEmptyPageList)
		}
	}
}

func TestCollectHonorsCanceledContext(t *testing.T) {
	src := readFixture(t, "three-page.pdf")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var dst bytes.Buffer
	err := New().Collect(ctx, bytes.NewReader(src), []int{1}, &dst)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Collect with canceled context error = %v, want context.Canceled", err)
	}
}

func TestMergeSumsPageCounts(t *testing.T) {
	first := readFixture(t, "three-page.pdf") // page widths 100, 200, 300
	second := readFixture(t, "two-page.pdf")  // page widths 400, 500
	want := []float64{100, 200, 300, 400, 500}

	var dst bytes.Buffer
	err := New().Merge(context.Background(), []io.ReadSeeker{
		bytes.NewReader(first),
		bytes.NewReader(second),
	}, &dst)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}

	if got := pageCount(t, dst.Bytes()); got != len(want) {
		t.Errorf("merged page count = %d, want %d", got, len(want))
	}
	if got := pageWidths(t, dst.Bytes()); !slices.Equal(got, want) {
		t.Errorf("merged page widths = %v, want %v", got, want)
	}
}

func TestMergeRejectsEmptySourceList(t *testing.T) {
	var dst bytes.Buffer
	for _, sources := range [][]io.ReadSeeker{nil, []io.ReadSeeker{}} {
		err := New().Merge(context.Background(), sources, &dst)
		if !errors.Is(err, ErrNoSources) {
			t.Errorf("Merge(%v) error = %v, want %v", sources, err, ErrNoSources)
		}
	}
}

func TestConcurrentUse(t *testing.T) {
	processor := New()
	src := readFixture(t, "three-page.pdf")

	const workers, iterations = 8, 5

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				if _, err := processor.PageCount(context.Background(), bytes.NewReader(src)); err != nil {
					errs <- err
					return
				}
				var dst bytes.Buffer
				if err := processor.Collect(context.Background(), bytes.NewReader(src), []int{2, 1}, &dst); err != nil {
					errs <- err
					return
				}
				if dst.Len() == 0 {
					errs <- errors.New("collect produced an empty document")
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Error(err)
	}
}

// pageCount returns the page count of an in-memory PDF using pdfcpu directly,
// independently of the adapter under test.
func pageCount(t *testing.T, pdf []byte) int {
	t.Helper()

	count, err := api.PageCount(context.Background(), bytes.NewReader(pdf), model.NewStatelessConfiguration())
	if err != nil {
		t.Fatalf("api.PageCount: %v", err)
	}

	return count
}

// pageWidths returns the MediaBox widths of an in-memory PDF in page order,
// again using pdfcpu directly. The fixture builder encodes the page number in
// the width, so this doubles as a page order check.
func pageWidths(t *testing.T, pdf []byte) []float64 {
	t.Helper()

	dims, err := api.PageDims(context.Background(), bytes.NewReader(pdf), model.NewStatelessConfiguration())
	if err != nil {
		t.Fatalf("api.PageDims: %v", err)
	}

	widths := make([]float64, len(dims))
	for i, dim := range dims {
		widths[i] = dim.Width
	}

	return widths
}
