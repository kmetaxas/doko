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

// OCRExtractor recognizes text on an image. It is implemented by an external
// OCR engine (Tesseract first) invoked as a subprocess, so Doko itself stays
// CGO-free.
type OCRExtractor interface {
	// Extract runs OCR on an encoded image (PNG or JPEG) and returns the
	// recognized text.
	Extract(ctx context.Context, image []byte, languages []string) (OCRResult, error)
}
