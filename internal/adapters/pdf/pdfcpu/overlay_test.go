package pdfcpu

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// skipWithoutTools skips tests that need the real Poppler and Tesseract
// binaries on PATH.
func skipWithoutTools(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
}

// scannedPagePDF rasterizes page 1 of the two-page fixture with pdftoppm
// and wraps the PNG in an image-only PDF (the signature of a scanned page:
// no text layer at all). It also returns the rasterized PNG for OCR.
func scannedPagePDF(t *testing.T) (basePDF []byte, pagePNG []byte) {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join("testdata", "two-page.pdf")

	cmd := exec.Command("pdftoppm", "-png", "-singlefile", "-f", "1", "-l", "1",
		"-r", "150", src, filepath.Join(dir, "page"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pdftoppm: %v: %s", err, out)
	}
	png, err := os.ReadFile(filepath.Join(dir, "page.png"))
	if err != nil {
		t.Fatal(err)
	}

	// Wrap the image in a one-page PDF: pdfcpu imports images into a new
	// document when the base reader is nil.
	var pdfBuf bytes.Buffer
	conf := model.NewStatelessConfiguration()
	if err := api.ImportImages(context.Background(), nil, &pdfBuf,
		[]io.Reader{bytes.NewReader(png)}, nil, conf); err != nil {
		t.Fatalf("import image: %v", err)
	}
	return pdfBuf.Bytes(), png
}

// overlayFor OCRs the PNG with tesseract into a text-only overlay PDF.
func overlayFor(t *testing.T, png []byte) []byte {
	t.Helper()
	dir := t.TempDir()
	img := filepath.Join(dir, "page.png")
	if err := os.WriteFile(img, png, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("tesseract", img, filepath.Join(dir, "out"),
		"-c", "textonly_pdf=1", "pdf").CombinedOutput(); err != nil {
		t.Fatalf("tesseract: %v: %s", err, out)
	}
	overlay, err := os.ReadFile(filepath.Join(dir, "out.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	return overlay
}

// textOfPDF extracts a PDF's text with pdftotext. -raw reads in content
// order: with two overlapping text layers (original + stamped overlay)
// pdftotext's layout heuristics interleave glyphs, which says nothing about
// searchability; content order is what text indexers consume.
func textOfPDF(t *testing.T, pdf []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "doc.pdf")
	if err := os.WriteFile(path, pdf, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("pdftotext", "-raw", "-enc", "UTF-8", path, "-").CombinedOutput()
	if err != nil {
		t.Fatalf("pdftotext: %v: %s", err, out)
	}
	return string(out)
}

func TestOverlayPagesMakesScannedPDFSearchable(t *testing.T) {
	skipWithoutTools(t, "pdftoppm", "tesseract", "pdftotext")
	base, png := scannedPagePDF(t)

	// Sanity: the image-only base carries no text.
	if text := textOfPDF(t, base); strings.TrimSpace(text) != "" {
		t.Fatalf("image-only base unexpectedly has text: %q", text)
	}

	overlay := overlayFor(t, png)
	if len(overlay) == 0 {
		t.Fatal("no overlay produced")
	}

	p := New()
	var out bytes.Buffer
	if err := p.OverlayPages(context.Background(), bytes.NewReader(base),
		map[int][]byte{1: overlay}, &out); err != nil {
		t.Fatalf("OverlayPages: %v", err)
	}

	stamped := out.Bytes()
	count, err := p.PageCount(context.Background(), bytes.NewReader(stamped))
	if err != nil || count != 1 {
		t.Fatalf("page count = %d, %v, want 1", count, err)
	}
	// The stamped document carries the recognized text: it is searchable.
	if text := textOfPDF(t, stamped); !strings.Contains(strings.ToUpper(text), "PAGE") {
		t.Fatalf("stamped text = %q, want the page's recognized text", text)
	}
}

func TestOverlayPagesValidatesInput(t *testing.T) {
	p := New()
	src := bytes.NewReader([]byte("%PDF-1.4 garbage"))
	ctx := context.Background()

	if err := p.OverlayPages(ctx, src, nil, &bytes.Buffer{}); err != ErrNoOverlays {
		t.Fatalf("no overlays = %v, want ErrNoOverlays", err)
	}

	base, _ := os.ReadFile(filepath.Join("testdata", "two-page.pdf"))
	if err := p.OverlayPages(ctx, bytes.NewReader(base),
		map[int][]byte{3: []byte("%PDF-1.4")}, &bytes.Buffer{}); err == nil {
		t.Fatal("overlay for a page past the end must fail")
	}
}
