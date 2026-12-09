package tesseract

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// testFont is a 5x7 bitmap font covering the glyphs the tests draw. Rendering
// text with a built-in font keeps these tests dependent on the standard library
// only; Tesseract reads the large, high-contrast glyphs reliably.
var testFont = map[rune][7]string{
	'H': {
		"#...#",
		"#...#",
		"#...#",
		"#####",
		"#...#",
		"#...#",
		"#...#",
	},
	'E': {
		"#####",
		"#....",
		"#....",
		"####.",
		"#....",
		"#....",
		"#####",
	},
	'L': {
		"#....",
		"#....",
		"#....",
		"#....",
		"#....",
		"#....",
		"#####",
	},
	'O': {
		".###.",
		"#...#",
		"#...#",
		"#...#",
		"#...#",
		"#...#",
		".###.",
	},
	'W': {
		"#...#",
		"#...#",
		"#...#",
		"#...#",
		"#.#.#",
		"#.#.#",
		".#.#.",
	},
	'R': {
		"####.",
		"#...#",
		"#...#",
		"####.",
		"#.#..",
		"#..#.",
		"#...#",
	},
	'D': {
		"###..",
		"#..#.",
		"#...#",
		"#...#",
		"#...#",
		"#..#.",
		"###..",
	},
	' ': {
		".....",
		".....",
		".....",
		".....",
		".....",
		".....",
		".....",
	},
}

// requireBinary skips the test when the named executable is not installed.
func requireBinary(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skipf("%s is not installed: %v", name, err)
	}
}

// newTestExtractor returns an extractor backed by the installed tesseract.
func newTestExtractor(t *testing.T) *TesseractExtractor {
	t.Helper()
	extractor, err := NewExtractor()
	if err != nil {
		t.Fatalf("NewExtractor: %v", err)
	}
	return extractor
}

// newTestRenderer returns a renderer backed by the installed pdftoppm.
func newTestRenderer(t *testing.T) *PopplerRenderer {
	t.Helper()
	renderer, err := NewRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	return renderer
}

// renderTextImage draws text with testFont onto a white PNG and returns the
// encoded bytes. scale is the pixel size of one font pixel.
func renderTextImage(t *testing.T, text string, scale int) []byte {
	t.Helper()

	const (
		glyphWidth  = 5
		glyphHeight = 7
	)
	padding := 4 * scale
	width := 2*padding + len([]rune(text))*(glyphWidth+1)*scale
	height := 2*padding + glyphHeight*scale

	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	white := &image.Uniform{C: color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}}
	black := &image.Uniform{C: color.RGBA{A: 0xFF}}
	draw.Draw(canvas, canvas.Bounds(), white, image.Point{}, draw.Src)

	x := padding
	for _, r := range text {
		glyph, ok := testFont[r]
		if !ok {
			t.Fatalf("renderTextImage: no glyph for %q", r)
		}
		for row, line := range glyph {
			for col := 0; col < glyphWidth; col++ {
				if line[col] != '#' {
					continue
				}
				rect := image.Rect(
					x+col*scale, padding+row*scale,
					x+(col+1)*scale, padding+(row+1)*scale,
				)
				draw.Draw(canvas, rect, black, image.Point{}, draw.Src)
			}
		}
		x += (glyphWidth + 1) * scale
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// writeTestPDF writes a minimal one-page PDF with a "Hello Doko" text run and
// returns its path. The cross-reference table is written with real byte offsets
// so the file is valid for strict readers.
func writeTestPDF(t *testing.T) string {
	t.Helper()

	content := "BT /F1 24 Tf 20 100 Td (Hello Doko) Tj ET\n"

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")

	offsets := make(map[int]int)
	object := func(number int, body string) {
		offsets[number] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", number, body)
	}

	object(1, "<< /Type /Catalog /Pages 2 0 R >>")
	object(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	object(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 200] "+
		"/Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>")
	object(4, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content))
	object(5, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")

	const objects = 5
	xrefOffset := buf.Len()
	buf.WriteString(fmt.Sprintf("xref\n0 %d\n", objects+1))
	buf.WriteString("0000000000 65535 f \n")
	for number := 1; number <= objects; number++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[number])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", objects+1, xrefOffset)

	path := filepath.Join(t.TempDir(), "page.pdf")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write test pdf: %v", err)
	}
	return path
}

// pngMagic is the 8-byte PNG file signature.
var pngMagic = []byte("\x89PNG\r\n\x1a\n")
