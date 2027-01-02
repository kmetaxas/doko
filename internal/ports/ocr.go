package ports

import "context"

// PageRenderer rasterizes PDF pages to images. It is the seam that lets OCR run
// on scanned pages regardless of which rasterizer (pdftoppm, a hosted service,
// ...) is configured.
type PageRenderer interface {
	// RenderPage renders the 1-based page of the PDF at pdfPath to a PNG image
	// and returns the encoded bytes.
	RenderPage(ctx context.Context, pdfPath string, page int) ([]byte, error)
}

// OCRResult is the outcome of recognizing text on a page image.
type OCRResult struct {
	Text string
	// Confidence is the average word confidence in [0, 1], when reported.
	Confidence float64
}

// OCRPage is the full single-pass outcome of recognizing one page: the
// text, its confidence, and — when the engine can produce it — an
// invisible text-only PDF page whose geometry matches the source image.
type OCRPage struct {
	Text       string
	Confidence float64
	// OverlayPDF is a one-page, text-only PDF (no image) carrying the
	// recognized text as an invisible layer. It is stamped over the
	// original page to make filed documents searchable. Nil when the engine
	// cannot produce one or the page carries no text.
	OverlayPDF []byte
}

// OCRExtractor recognizes text on an image. It is implemented by an external
// OCR engine (Tesseract first) invoked as a subprocess, so Doko itself stays
// CGO-free.
type OCRExtractor interface {
	// Extract runs OCR on an encoded image (PNG or JPEG) and returns the
	// recognized text.
	Extract(ctx context.Context, image []byte, languages []string) (OCRResult, error)
}

// SearchableOCRExtractor runs OCR producing, in one pass, the page's text
// and an invisible text-only PDF page for searchable-PDF assembly.
type SearchableOCRExtractor interface {
	// ExtractPage recognizes one page and returns text, confidence, and
	// the text-only overlay PDF for the page.
	ExtractPage(ctx context.Context, image []byte, languages []string) (OCRPage, error)
}

// TextLayerInspector extracts the text embedded in a PDF's own text layer.
// It is the seam behind pdftotext (Poppler) first: whether a page's embedded
// text is trusted over OCR is Doko's policy decision, not the inspector's —
// the inspector only reports what is there.
type TextLayerInspector interface {
	// InspectPage returns the embedded text of the 1-based page, or ""
	// when the page carries no text layer. An error means the inspection
	// itself failed (unreadable PDF, bad page range), never "no text".
	InspectPage(ctx context.Context, pdfPath string, page int) (string, error)
}
