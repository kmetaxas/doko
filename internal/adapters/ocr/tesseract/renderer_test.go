package tesseract

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kmetaxas/doko/internal/ports"
)

func TestNewRendererWithMissingBinaryFails(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-pdftoppm")

	renderer, err := NewRendererWithBinary(missing)
	if err == nil {
		t.Fatalf("NewRendererWithBinary(%q) = %v, want error", missing, renderer)
	}
	if !errors.Is(err, ErrBinaryNotFound) {
		t.Errorf("error = %v, want it to wrap ErrBinaryNotFound", err)
	}
	if !strings.Contains(err.Error(), "pdftoppm") {
		t.Errorf("error = %v, want it to name the pdftoppm binary", err)
	}
	if !strings.Contains(err.Error(), missing) {
		t.Errorf("error = %v, want it to include the missing path", missing)
	}
}

func TestRenderPageRejectsPageBelowOne(t *testing.T) {
	// Validation must run before the binary is executed, so a bogus binary is
	// enough to prove the page check comes first.
	renderer := &PopplerRenderer{binary: "/nonexistent/pdftoppm"}

	for _, page := range []int{0, -1, -42} {
		png, err := renderer.RenderPage(context.Background(), "doc.pdf", page)
		if err == nil {
			t.Fatalf("RenderPage(page=%d) = %d bytes, want error", page, len(png))
		}
		if !errors.Is(err, ErrInvalidPage) {
			t.Errorf("RenderPage(page=%d) error = %v, want it to wrap ErrInvalidPage", page, err)
		}
	}
}

func TestRenderPageEmptyPathReturnsError(t *testing.T) {
	renderer := &PopplerRenderer{binary: "/nonexistent/pdftoppm"}

	_, err := renderer.RenderPage(context.Background(), "  ", 1)
	if err == nil {
		t.Fatal("RenderPage: got nil error, want error for an empty pdf path")
	}
}

func TestRenderPageMissingPDFReturnsNotFound(t *testing.T) {
	renderer := &PopplerRenderer{binary: "/nonexistent/pdftoppm"}
	missing := filepath.Join(t.TempDir(), "absent.pdf")

	_, err := renderer.RenderPage(context.Background(), missing, 1)
	if err == nil {
		t.Fatal("RenderPage: got nil error, want error for a missing pdf")
	}
	if !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("error = %v, want it to wrap ports.ErrNotFound", err)
	}
}

func TestRenderPageProducesPNG(t *testing.T) {
	requireBinary(t, "pdftoppm")
	renderer := newTestRenderer(t)
	pdfPath := writeTestPDF(t)

	png, err := renderer.RenderPage(context.Background(), pdfPath, 1)
	if err != nil {
		t.Fatalf("RenderPage: %v", err)
	}
	if len(png) == 0 {
		t.Fatal("RenderPage returned no bytes")
	}
	if !bytes.HasPrefix(png, pngMagic) {
		t.Fatalf("rendered page does not start with the PNG signature: %x", png[:min(len(png), len(pngMagic))])
	}
}

func TestRenderPageThenExtractText(t *testing.T) {
	requireBinary(t, "pdftoppm")
	requireBinary(t, "tesseract")
	renderer := newTestRenderer(t)
	extractor := newTestExtractor(t)

	png, err := renderer.RenderPage(context.Background(), writeTestPDF(t), 1)
	if err != nil {
		t.Fatalf("RenderPage: %v", err)
	}

	result, err := extractor.Extract(context.Background(), png, []string{"eng"})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if strings.TrimSpace(result.Text) == "" {
		t.Fatal("Extract returned empty text for a rendered page, want recognized text")
	}
	t.Logf("text = %q, confidence = %.4f", strings.TrimSpace(result.Text), result.Confidence)
}
