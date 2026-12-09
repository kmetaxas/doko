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
// the two passes (text and confidence) in sync.
const DefaultLanguage = "eng"

// TesseractExtractor recognizes text with the Tesseract OCR engine, invoked as a
// subprocess.
type TesseractExtractor struct {
	binary string
}

var _ ports.OCRExtractor = (*TesseractExtractor)(nil)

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

// Extract writes the image to a temporary file and runs tesseract on it twice:
// once to read the text and once with the "tsv" config to average word
// confidences.
//
// The image format is inferred from its magic bytes; PNG and JPEG are written
// with a matching file extension. languages are joined with "+" as tesseract
// expects (for example "eng+deu"); when the slice is empty DefaultLanguage is
// used. A confidence pass that fails for any reason leaves Confidence at 0 but
// does not discard text that was recognized successfully.
func (e *TesseractExtractor) Extract(ctx context.Context, image []byte, languages []string) (ports.OCRResult, error) {
	if len(image) == 0 {
		return ports.OCRResult{}, errors.New("tesseract: image is empty")
	}
	if err := ctx.Err(); err != nil {
		return ports.OCRResult{}, err
	}

	dir, err := os.MkdirTemp("", "doko-tesseract-")
	if err != nil {
		return ports.OCRResult{}, fmt.Errorf("tesseract: create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	imgPath := filepath.Join(dir, "page"+imageExtension(image))
	if err := os.WriteFile(imgPath, image, 0o600); err != nil {
		return ports.OCRResult{}, fmt.Errorf("tesseract: write image: %w", err)
	}

	text, err := e.invoke(ctx, imgPath, languages)
	if err != nil {
		return ports.OCRResult{}, err
	}

	result := ports.OCRResult{Text: string(text)}
	// Confidence is best effort: a broken TSV pass must not throw away text
	// that was already recognized.
	if confidence, err := e.confidence(ctx, imgPath, languages); err == nil {
		result.Confidence = confidence
	}
	return result, nil
}

// confidence runs the TSV pass and averages the word confidences.
func (e *TesseractExtractor) confidence(ctx context.Context, imgPath string, languages []string) (float64, error) {
	out, err := e.invoke(ctx, imgPath, languages, "tsv")
	if err != nil {
		return 0, err
	}
	return parseTSVConfidence(out)
}

// invoke runs "tesseract <image> stdout [-l <langs>] [configs...]".
func (e *TesseractExtractor) invoke(ctx context.Context, imgPath string, languages []string, configs ...string) ([]byte, error) {
	args := make([]string, 0, 4+len(configs))
	args = append(args, imgPath, "stdout")
	if lang := languageSpec(languages); lang != "" {
		args = append(args, "-l", lang)
	}
	args = append(args, configs...)

	out, err := run(ctx, DefaultTimeout, e.binary, args...)
	if err != nil {
		return nil, fmt.Errorf("tesseract: recognize %q: %w", filepath.Base(imgPath), err)
	}
	return out, nil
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
