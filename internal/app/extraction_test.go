package app

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// fakePDF returns a fixed page count.
type fakePDF struct {
	count int
}

func (f *fakePDF) PageCount(ctx context.Context, src io.ReadSeeker) (int, error) { return f.count, nil }
func (f *fakePDF) Collect(ctx context.Context, src io.ReadSeeker, pages []int, dst io.Writer) error {
	return nil
}
func (f *fakePDF) Merge(ctx context.Context, sources []io.ReadSeeker, dst io.Writer) error {
	return nil
}

// fakeRenderer returns canned images per page.
type fakeRenderer struct {
	images map[int][]byte
}

func (f *fakeRenderer) RenderPage(ctx context.Context, pdfPath string, page int) ([]byte, error) {
	return f.images[page], nil
}

// fakeOCR returns canned text per image (keyed by the image string).
type fakeOCR struct {
	text map[string]ports.OCRResult
}

func (f *fakeOCR) Extract(ctx context.Context, image []byte, languages []string) (ports.OCRResult, error) {
	return f.text[string(image)], nil
}

// fakePageRepo records saved pages.
type fakePageRepo struct {
	pages []domain.SourcePage
}

func (f *fakePageRepo) Save(ctx context.Context, page domain.SourcePage) (domain.SourcePage, error) {
	f.pages = append(f.pages, page)
	return page, nil
}
func (f *fakePageRepo) Get(ctx context.Context, id domain.ID) (domain.SourcePage, error) {
	for _, p := range f.pages {
		if p.ID == id {
			return p, nil
		}
	}
	return domain.SourcePage{}, ports.ErrNotFound
}
func (f *fakePageRepo) ListByAsset(ctx context.Context, assetID domain.ID) ([]domain.SourcePage, error) {
	return f.pages, nil
}

func TestExtractionExtractsPagesAndBlank(t *testing.T) {
	assets := newFakeAssetStore()
	asset, err := assets.Put(context.Background(), io.NopCloser(strings.NewReader("pdf-bytes")))
	if err != nil {
		t.Fatal(err)
	}

	pages := &fakePageRepo{}
	svc := &ExtractionService{
		Assets:   assets,
		PDF:      &fakePDF{count: 3},
		Renderer: &fakeRenderer{images: map[int][]byte{1: []byte("img1"), 2: []byte("img2"), 3: []byte("img3")}},
		OCR: &fakeOCR{text: map[string]ports.OCRResult{
			"img1": {Text: "Hello this is a real page with text", Confidence: 0.9},
			"img2": {Text: "  ", Confidence: 0.0},
			"img3": {Text: "Another page of content here", Confidence: 0.85},
		}},
		Pages:     pages,
		Languages: []string{"eng"},
	}

	got, err := svc.Extract(context.Background(), asset.ID)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("pages = %d, want 3", len(got))
	}
	if got[0].Blank {
		t.Error("page 1 should not be blank")
	}
	if !got[1].Blank {
		t.Error("page 2 (whitespace only) should be blank")
	}
	if got[2].Number != 3 || got[2].Text == "" {
		t.Errorf("page 3 wrong: %+v", got[2])
	}
	if got[0].Language != "eng" {
		t.Errorf("language = %q", got[0].Language)
	}
}

func TestIsBlank(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"", true},
		{"   ", true},
		{"  \n\t  ", true},
		{"ab", true},   // fewer than 3 chars
		{"abc", false}, // exactly 3 chars
		{"Invoice 1234", false},
	}
	for _, c := range cases {
		if got := isBlank(c.text); got != c.want {
			t.Errorf("isBlank(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}
