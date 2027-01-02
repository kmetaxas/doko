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

// OverlayPages passes the base document through: extraction tests that do
// not exercise overlays need the port satisfied.
func (f *fakePDF) OverlayPages(ctx context.Context, src io.ReadSeeker, overlays map[int][]byte, dst io.Writer) error {
	_, err := io.Copy(dst, src)
	return err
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

// fakeTextLayer returns canned embedded text per page, counting calls.
type fakeTextLayer struct {
	text  map[int]string
	err   map[int]error
	calls int
}

func (f *fakeTextLayer) InspectPage(ctx context.Context, pdfPath string, page int) (string, error) {
	f.calls++
	if err, ok := f.err[page]; ok {
		return "", err
	}
	return f.text[page], nil
}

// usableEmbedded is text that passes the conservative usability gate.
const usableEmbedded = "This is a digitally born page with real embedded prose."

func TestExtractionPrefersUsableEmbeddedText(t *testing.T) {
	assets := newFakeAssetStore()
	asset, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("pdf-bytes")))

	pages := &fakePageRepo{}
	renderer := &fakeRenderer{images: map[int][]byte{1: []byte("img1")}}
	ocr := &fakeOCR{text: map[string]ports.OCRResult{
		"img1": {Text: "OCR RECOGNIZED TEXT", Confidence: 0.4},
	}}
	inspector := &fakeTextLayer{text: map[int]string{1: usableEmbedded}}
	svc := &ExtractionService{
		Assets:         assets,
		PDF:            &fakePDF{count: 1},
		Renderer:       renderer,
		OCR:            ocr,
		TextLayer:      inspector,
		Pages:          pages,
		Languages:      []string{"eng"},
		PreferEmbedded: true,
	}

	got, err := svc.Extract(context.Background(), asset.ID)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("pages = %d, want 1", len(got))
	}
	if got[0].Text != usableEmbedded {
		t.Fatalf("text = %q, want the embedded text", got[0].Text)
	}
	if got[0].Language != "embedded" {
		t.Errorf("language = %q, want embedded", got[0].Language)
	}
	if got[0].Confidence != 1.0 {
		t.Errorf("confidence = %v, want 1 for exact embedded text", got[0].Confidence)
	}
}

func TestExtractionSkipsOCRWhenEmbeddedUsed(t *testing.T) {
	assets := newFakeAssetStore()
	asset, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("pdf-bytes")))

	// The renderer and OCR fail the test if called: a usable text layer
	// must skip the rasterize-and-OCR path entirely.
	failing := &failingRenderer{}
	failingOCR := &failingOCRExtractor{}
	svc := &ExtractionService{
		Assets:    assets,
		PDF:       &fakePDF{count: 1},
		Renderer:  failing,
		OCR:       failingOCR,
		TextLayer: &fakeTextLayer{text: map[int]string{1: usableEmbedded}},
		Pages:     &fakePageRepo{},
		Languages: []string{"eng"},

		PreferEmbedded: true,
	}

	if _, err := svc.Extract(context.Background(), asset.ID); err != nil {
		t.Fatalf("Extract: %v", err)
	}
}

// failingRenderer fails the test if the raster path is taken.
type failingRenderer struct{}

func (f *failingRenderer) RenderPage(ctx context.Context, pdfPath string, page int) ([]byte, error) {
	return nil, context.Canceled // any error aborts; the test wants it never reached
}

// failingOCRExtractor fails the test if OCR runs.
type failingOCRExtractor struct{}

func (f *failingOCRExtractor) Extract(ctx context.Context, image []byte, languages []string) (ports.OCRResult, error) {
	return ports.OCRResult{}, context.Canceled
}

func TestExtractionFallsBackToOCROnUnusableLayer(t *testing.T) {
	assets := newFakeAssetStore()
	asset, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("pdf-bytes")))

	cases := []struct {
		name       string
		embedded   string
		inspectErr error
	}{
		{"too short", "Page 1", nil},
		{"whitespace only", "   \f  ", nil},
		{"garbage heavy", strings.Repeat("\uFFFD\x01", 60), nil},
		{"inspection failed", "", context.Canceled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inspector := &fakeTextLayer{
				text: map[int]string{1: tc.embedded},
				err:  map[int]error{1: tc.inspectErr},
			}
			svc := &ExtractionService{
				Assets:   assets,
				PDF:      &fakePDF{count: 1},
				Renderer: &fakeRenderer{images: map[int][]byte{1: []byte("img1")}},
				OCR: &fakeOCR{text: map[string]ports.OCRResult{
					"img1": {Text: "OCR text of this scanned page", Confidence: 0.7},
				}},
				TextLayer:      inspector,
				Pages:          &fakePageRepo{},
				Languages:      []string{"eng"},
				PreferEmbedded: true,
			}

			got, err := svc.Extract(context.Background(), asset.ID)
			if err != nil {
				t.Fatalf("Extract: %v", err)
			}
			if len(got) != 1 || got[0].Text != "OCR text of this scanned page" {
				t.Fatalf("pages = %+v, want OCR text", got)
			}
			if got[0].Language != "eng" {
				t.Errorf("language = %q, want eng", got[0].Language)
			}
		})
	}
}

func TestExtractionAlwaysOCRPolicyIgnoresInspector(t *testing.T) {
	assets := newFakeAssetStore()
	asset, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("pdf-bytes")))

	inspector := &fakeTextLayer{text: map[int]string{1: usableEmbedded}}
	svc := &ExtractionService{
		Assets:   assets,
		PDF:      &fakePDF{count: 1},
		Renderer: &fakeRenderer{images: map[int][]byte{1: []byte("img1")}},
		OCR: &fakeOCR{text: map[string]ports.OCRResult{
			"img1": {Text: "OCR text of this scanned page", Confidence: 0.7},
		}},
		// The inspector is wired but the policy stays always_ocr.
		TextLayer: inspector,
		Pages:     &fakePageRepo{},
		Languages: []string{"eng"},
	}

	got, err := svc.Extract(context.Background(), asset.ID)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(got) != 1 || got[0].Text != "OCR text of this scanned page" {
		t.Fatalf("pages = %+v, want OCR text", got)
	}
	if inspector.calls != 0 {
		t.Fatalf("inspector called %d times under always_ocr, want 0", inspector.calls)
	}
}

func TestEmbeddedTextUsable(t *testing.T) {
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"empty", "", false},
		{"form feed only", "\f", false},
		{"single word", "invoice", false},
		{"short", "Page 1", false},
		{"few words", "a b c d", false}, // 4 words but under 40 chars
		{"real prose", usableEmbedded, true},
		{"garbage 10 percent", strings.Repeat("word ", 12) + strings.Repeat("\uFFFD", 7), false},
		{"control characters", strings.Repeat("\x00\x01\x02 ", 30), false},
		{"greek prose", "Αυτό είναι έγγραφο με πραγματικό ενσωματωμένο κείμενο στη σελίδα.", true},
	}
	for _, c := range cases {
		if got := embeddedTextUsable(c.text); got != c.want {
			t.Errorf("%s: embeddedTextUsable(%q) = %v, want %v", c.name, c.text, got, c.want)
		}
	}
}

// fakeSearchOCR returns canned single-pass results per image.
type fakeSearchOCR struct {
	results map[string]ports.OCRPage
}

func (f *fakeSearchOCR) ExtractPage(ctx context.Context, image []byte, languages []string) (ports.OCRPage, error) {
	return f.results[string(image)], nil
}

func TestExtractionSearchableStoresOverlay(t *testing.T) {
	assets := newFakeAssetStore()
	asset, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("pdf-bytes")))

	pages := &fakePageRepo{}
	svc := &ExtractionService{
		Assets:   assets,
		PDF:      &fakePDF{count: 1},
		Renderer: &fakeRenderer{images: map[int][]byte{1: []byte("img1")}},
		OCR:      &failingOCRExtractor{}, // must not be used
		SearchOCR: &fakeSearchOCR{results: map[string]ports.OCRPage{
			"img1": {Text: "recognized text of the page", Confidence: 0.8, OverlayPDF: []byte("%PDF-overlay")},
		}},
		Pages:      pages,
		Languages:  []string{"eng"},
		Searchable: true,
	}

	got, err := svc.Extract(context.Background(), asset.ID)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(got) != 1 || got[0].Text != "recognized text of the page" {
		t.Fatalf("pages = %+v", got)
	}
	if got[0].OverlayAssetID == "" {
		t.Fatal("overlay asset not referenced on the page")
	}
	// The overlay bytes are retrievable through the store.
	rc, err := assets.Open(context.Background(), got[0].OverlayAssetID)
	if err != nil {
		t.Fatalf("open overlay: %v", err)
	}
	defer rc.Close()
	overlay, _ := io.ReadAll(rc)
	if string(overlay) != "%PDF-overlay" {
		t.Fatalf("overlay = %q", overlay)
	}
}

func TestExtractionNotSearchableSkipsOverlay(t *testing.T) {
	assets := newFakeAssetStore()
	asset, _ := assets.Put(context.Background(), io.NopCloser(strings.NewReader("pdf-bytes")))

	pages := &fakePageRepo{}
	svc := &ExtractionService{
		Assets:   assets,
		PDF:      &fakePDF{count: 1},
		Renderer: &fakeRenderer{images: map[int][]byte{1: []byte("img1")}},
		OCR: &fakeOCR{text: map[string]ports.OCRResult{
			"img1": {Text: "plain ocr text of the page", Confidence: 0.8},
		}},
		Pages:     pages,
		Languages: []string{"eng"},
	}

	got, err := svc.Extract(context.Background(), asset.ID)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(got) != 1 || got[0].OverlayAssetID != "" {
		t.Fatalf("pages = %+v, want no overlay without the searchable policy", got)
	}
}
