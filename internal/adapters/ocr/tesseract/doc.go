// Package tesseract adapts external OCR tooling to Doko's ports.
//
// Text recognition is delegated to the Tesseract engine and PDF rasterization
// to Poppler's pdftoppm. Both are executed as subprocesses with explicit
// argument lists, so Doko itself never links against their C libraries and
// stays CGO-free.
//
// The two adapters are independent and can be used separately:
//
//	extractor, err := tesseract.NewExtractor()   // ports.OCRExtractor
//	renderer, err := tesseract.NewRenderer()     // ports.PageRenderer
//
// Both constructors resolve the binary on PATH with exec.LookPath and fail with
// ErrBinaryNotFound when it is missing, so a misconfigured deployment surfaces
// at wiring time instead of on the first scanned document.
//
// Timeouts: each subprocess invocation is bounded by DefaultTimeout unless the
// caller's context already carries an earlier deadline. Callers that need a
// different budget should pass a context with a deadline; the adapters never
// extend the caller's deadline.
package tesseract
