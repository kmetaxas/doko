package pdftotext

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kmetaxas/doko/internal/ports"
)

// twoPagePDF is the pdfcpu adapter's fixture: a two-page PDF whose pages
// carry the text "Page 1" and "Page 2".
func twoPagePDF(t *testing.T) string {
	t.Helper()
	p := filepath.Join("..", "pdfcpu", "testdata", "two-page.pdf")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("fixture missing: %v", err)
	}
	return p
}

// blankPagePDF is a minimal hand-written PDF with one empty page: no text
// objects at all, the signature of a scanned page without a text layer.
const blankPagePDF = `%PDF-1.4
1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj
2 0 obj << /Type /Pages /Kids [3 0 R] /Count 1 >> endobj
3 0 obj << /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >> endobj
trailer << /Root 1 0 R /Size 4 >>
`

func newInspector(t *testing.T) *Inspector {
	t.Helper()
	insp, err := New()
	if err != nil {
		if errors.Is(err, ErrBinaryNotFound) {
			t.Skip("pdftotext not installed")
		}
		t.Fatal(err)
	}
	return insp
}

func TestInspectPageExtractsEmbeddedText(t *testing.T) {
	insp := newInspector(t)

	got, err := insp.InspectPage(context.Background(), twoPagePDF(t), 1)
	if err != nil {
		t.Fatalf("InspectPage: %v", err)
	}
	if strings.TrimSpace(got) != "Page 1" {
		t.Fatalf("page 1 text = %q, want %q", got, "Page 1")
	}

	got, err = insp.InspectPage(context.Background(), twoPagePDF(t), 2)
	if err != nil {
		t.Fatalf("InspectPage page 2: %v", err)
	}
	if strings.TrimSpace(got) != "Page 2" {
		t.Fatalf("page 2 text = %q, want %q", got, "Page 2")
	}
}

func TestInspectPageWithoutTextLayer(t *testing.T) {
	insp := newInspector(t)
	path := filepath.Join(t.TempDir(), "blank.pdf")
	if err := os.WriteFile(path, []byte(blankPagePDF), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := insp.InspectPage(context.Background(), path, 1)
	if err != nil {
		t.Fatalf("InspectPage on a textless page: %v", err)
	}
	// No text layer is a normal observation, reported as empty text —
	// only whitespace (pdftotext always emits a trailing form feed).
	if strings.TrimSpace(got) != "" {
		t.Fatalf("textless page text = %q, want empty", got)
	}
}

func TestInspectPageErrors(t *testing.T) {
	insp := newInspector(t)
	ctx := context.Background()

	if _, err := insp.InspectPage(ctx, twoPagePDF(t), 0); !errors.Is(err, ErrInvalidPage) {
		t.Fatalf("page 0 = %v, want ErrInvalidPage", err)
	}
	if _, err := insp.InspectPage(ctx, "  ", 1); err == nil {
		t.Fatal("empty path must error")
	}
	if _, err := insp.InspectPage(ctx, filepath.Join(t.TempDir(), "missing.pdf"), 1); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("missing pdf = %v, want ports.ErrNotFound", err)
	}
	// Past the end of the document: pdftotext reports "Wrong page range".
	if _, err := insp.InspectPage(ctx, twoPagePDF(t), 3); !errors.Is(err, ErrInvalidPage) {
		t.Fatalf("page 3 of 2 = %v, want ErrInvalidPage", err)
	}
}

func TestNewWithBinaryRejectsUnknownName(t *testing.T) {
	if _, err := NewWithBinary("definitely-not-a-real-binary"); !errors.Is(err, ErrBinaryNotFound) {
		t.Fatalf("NewWithBinary = %v, want ErrBinaryNotFound", err)
	}
}
