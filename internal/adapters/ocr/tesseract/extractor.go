package tesseract

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kmetaxas/doko/internal/ports"
)

// DefaultLanguage is passed to tesseract when the caller does not request any
// language. Tesseract's own default is "eng" as well; naming it explicitly keeps
// the recognition in sync across all output passes.
const DefaultLanguage = "eng"

// TesseractExtractor recognizes text with the Tesseract OCR engine, invoked as a
// subprocess.
type TesseractExtractor struct {
	binary string
}

var (
	_ ports.OCRExtractor           = (*TesseractExtractor)(nil)
	_ ports.SearchableOCRExtractor = (*TesseractExtractor)(nil)
)

// NewExtractor returns a TesseractExtractor backed by the "tesseract" binary found
// on PATH.
func NewExtractor() (*TesseractExtractor, error) {
	return NewExtractorWithBinary("tesseract")
}

// NewExtractorWithBinary returns a TesseractExtractor backed by the named binary.
// name may be a bare executable name resolved on PATH or an absolute path. A
// missing binary is reported with ErrBinaryNotFound.
func NewExtractorWithBinary(name string) (*TesseractExtractor, error) {
	path, err := locateBinary("tesseract", name)
	if err != nil {
		return nil, err
	}
	return &TesseractExtractor{binary: path}, nil
}

// Extract writes the image to a temporary file and runs a single tesseract
// pass producing the text (txt) and word confidences (tsv).
//
// The image format is inferred from its magic bytes; PNG and JPEG are written
// with a matching file extension. languages are joined with "+" as tesseract
// expects (for example "eng+deu"); when the slice is empty DefaultLanguage is
// used. A TSV output that fails to parse leaves Confidence at 0 but does not
// discard text that was recognized successfully.
func (e *TesseractExtractor) Extract(ctx context.Context, image []byte, languages []string) (ports.OCRResult, error) {
	page, err := e.recognize(ctx, image, languages, false)
	if err != nil {
		return ports.OCRResult{}, err
	}
	return ports.OCRResult{Text: page.Text, Confidence: page.Confidence}, nil
}

// ExtractPage runs a single tesseract pass producing, in one invocation, the
// text (txt), word confidences (tsv), and an invisible text-only PDF page
// (pdf with textonly_pdf=1) whose geometry matches the source image. The
// overlay makes the filed document searchable when stamped over the original
// page.
//
// When the PDF output pass fails (for example a tesseract installation
// without its pdf.ttf), recognition is retried once without it: the page's
// text still flows into Doko, only the searchable layer is lost.
func (e *TesseractExtractor) ExtractPage(ctx context.Context, image []byte, languages []string) (ports.OCRPage, error) {
	page, err := e.recognize(ctx, image, languages, true)
	if errors.Is(err, errOverlayUnavailable) {
		page, err = e.recognize(ctx, image, languages, false)
	}
	if err != nil {
		return ports.OCRPage{}, err
	}
	return page, nil
}

// errOverlayUnavailable reports that the text-only PDF pass failed while the
// plain outputs were never attempted.
var errOverlayUnavailable = errors.New("tesseract: text-only pdf output unavailable")

// recognize runs one tesseract invocation over the image, reading the
// requested outputs from the produced files.
func (e *TesseractExtractor) recognize(ctx context.Context, image []byte, languages []string, wantOverlay bool) (ports.OCRPage, error) {
	if len(image) == 0 {
		return ports.OCRPage{}, errors.New("tesseract: image is empty")
	}
	if err := ctx.Err(); err != nil {
		return ports.OCRPage{}, err
	}

	dir, err := os.MkdirTemp("", "doko-tesseract-")
	if err != nil {
		return ports.OCRPage{}, fmt.Errorf("tesseract: create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	imgPath := filepath.Join(dir, "page"+imageExtension(image))
	if err := os.WriteFile(imgPath, image, 0o600); err != nil {
		return ports.OCRPage{}, fmt.Errorf("tesseract: write image: %w", err)
	}
	outBase := filepath.Join(dir, "out")

	configs := []string{"txt", "tsv"}
	if wantOverlay {
		configs = append(configs, "pdf")
	}
	args := make([]string, 0, 8+len(configs))
	args = append(args, imgPath, outBase)
	if lang := languageSpec(languages); lang != "" {
		args = append(args, "-l", lang)
	}
	if wantOverlay {
		// textonly_pdf omits the source image from the PDF: the output is
		// purely the invisible text layer, which is stamped over the
		// original page later.
		args = append(args, "-c", "textonly_pdf=1")
	}
	args = append(args, configs...)

	if _, err := run(ctx, DefaultTimeout, e.binary, args...); err != nil {
		if wantOverlay {
			// The whole pass (including pdf) failed. Whether the pdf
			// config or recognition itself is to blame decides between
			// degrading and failing.
			return ports.OCRPage{}, fmt.Errorf("%w: %v", errOverlayUnavailable, err)
		}
		return ports.OCRPage{}, fmt.Errorf("tesseract: recognize %q: %w", filepath.Base(imgPath), err)
	}

	page := ports.OCRPage{}
	text, err := os.ReadFile(outBase + ".txt")
	if err != nil {
		return ports.OCRPage{}, fmt.Errorf("tesseract: read text output: %w", err)
	}
	page.Text = string(text)

	// Confidence is best effort: an unparsable TSV must not throw away text
	// that was already recognized.
	if tsv, err := os.ReadFile(outBase + ".tsv"); err == nil {
		if confidence, err := parseTSVConfidence(tsv); err == nil {
			page.Confidence = confidence
		}
	}

	if wantOverlay {
		overlay, err := os.ReadFile(outBase + ".pdf")
		if err != nil || len(overlay) == 0 {
			// The page carries no text or the PDF writer stayed silent:
			// nothing to stamp, but recognition still counts.
			return page, nil
		}
		page.OverlayPDF = overlay
	}
	return page, nil
}

// languageSpec turns the requested languages into tesseract's "lang1+lang2"
// form. Blank entries are dropped; an empty result means DefaultLanguage.
func languageSpec(languages []string) string {
	cleaned := make([]string, 0, len(languages))
	for _, language := range languages {
		language = strings.TrimSpace(language)
		if language == "" {
			continue
		}
		cleaned = append(cleaned, language)
	}
	if len(cleaned) == 0 {
		return DefaultLanguage
	}
	return strings.Join(cleaned, "+")
}

// imageExtension returns a file extension for the encoded image based on its
// magic bytes. Tesseract sniffs the format itself, but a correct extension keeps
// diagnostics readable.
func imageExtension(image []byte) string {
	switch {
	case len(image) >= 8 && string(image[:8]) == "\x89PNG\r\n\x1a\n":
		return ".png"
	case len(image) >= 3 && image[0] == 0xFF && image[1] == 0xD8 && image[2] == 0xFF:
		return ".jpg"
	default:
		return ".img"
	}
}

// parseTSVConfidence averages the "conf" column over the word rows of a
// tesseract TSV dump. The output starts with a header line; word rows have
// level 5. Rows with an unparsable or negative confidence (tesseract writes -1
// for non-text rows) are ignored. The returned value is in [0, 1], matching
// ports.OCRResult.Confidence; tesseract reports percentages.
func parseTSVConfidence(data []byte) (float64, error) {
	const (
		levelColumn = 0
		confColumn  = 10
		wordLevel   = 5
	)

	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 2 {
		return 0, errors.New("tesseract: tsv output has no rows")
	}

	var sum float64
	var count int
	for _, line := range lines[1:] {
		fields := strings.Split(line, "\t")
		if len(fields) <= confColumn {
			continue
		}
		level, err := strconv.Atoi(strings.TrimSpace(fields[levelColumn]))
		if err != nil || level != wordLevel {
			continue
		}
		conf, err := strconv.ParseFloat(strings.TrimSpace(fields[confColumn]), 64)
		if err != nil || conf < 0 {
			continue
		}
		sum += conf
		count++
	}
	if count == 0 {
		return 0, errors.New("tesseract: tsv output has no word confidences")
	}

	confidence := sum / float64(count) / 100
	if confidence > 1 {
		confidence = 1
	}
	return confidence, nil
}
