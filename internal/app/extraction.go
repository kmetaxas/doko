package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// ExtractionService turns a scanned asset into source pages carrying text.
// It composes the PDF processor, rasterizer, OCR engine, and (optionally)
// the embedded-text inspector, persisting each page so its text is
// available for search.
//
// With PreferEmbedded, each page's embedded text layer is inspected first;
// when it passes Doko's conservative usability gate it is used verbatim
// and OCR is skipped for that page. Inspection failure or an unusable layer
// falls back to OCR — the safe path never loses a page to a picky gate.
//
// With Searchable, the OCR pass also produces the page's invisible text
// layer (a one-page, text-only PDF), stored as a derived asset and stamped
// over the original page when the document is assembled, making the filed
// PDF searchable. Pages whose text came from the embedded layer need no
// overlay: they are searchable already.
type ExtractionService struct {
	Assets   ports.AssetStore
	PDF      ports.PDFProcessor
	Renderer ports.PageRenderer
	OCR      ports.OCRExtractor
	// SearchOCR runs the single-pass recognition that also yields the
	// invisible text layer; used when Searchable is set.
	SearchOCR ports.SearchableOCRExtractor
	// TextLayer inspects embedded text; nil unless PreferEmbedded.
	TextLayer ports.TextLayerInspector
	Pages     ports.SourcePageRepository
	Languages []string
	// PreferEmbedded enables the embedded-text gate (ocr.text_layer_policy
	// = prefer_embedded).
	PreferEmbedded bool
	// Searchable enables persisting OCR text-layer overlays for searchable
	// filed PDFs (ocr.searchable_pdf).
	Searchable bool
}

// Extract processes every page of the asset: it renders each page, OCRs it, and
// persists a SourcePage (marking pages with little or no text as blank).
func (s *ExtractionService) Extract(ctx context.Context, assetID domain.ID) ([]domain.SourcePage, error) {
	data, err := s.readAsset(ctx, assetID)
	if err != nil {
		return nil, err
	}

	tmpPath, err := s.writeTempPDF(data)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmpPath)

	count, err := s.PDF.PageCount(ctx, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("extract: page count: %w", err)
	}

	pages := make([]domain.SourcePage, 0, count)
	for i := 1; i <= count; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		text, confidence, language, overlay, err := s.pageText(ctx, tmpPath, i)
		if err != nil {
			return nil, err
		}

		page := domain.SourcePage{
			ID:         domain.NewID(),
			AssetID:    assetID,
			Number:     i,
			Blank:      isBlank(text),
			Text:       text,
			Confidence: confidence,
			Language:   language,
		}
		if len(overlay) > 0 {
			// The overlay is a derived asset like the page image itself;
			// the assembler re-reads it by this reference at filing time.
			stored, err := s.Assets.Put(ctx, bytes.NewReader(overlay))
			if err != nil {
				return nil, fmt.Errorf("extract: store page %d overlay: %w", i, err)
			}
			page.OverlayAssetID = stored.ID
		}
		saved, err := s.Pages.Save(ctx, page)
		if err != nil {
			return nil, fmt.Errorf("extract: save page %d: %w", i, err)
		}
		pages = append(pages, saved)
	}
	return pages, nil
}

// pageText resolves one page's text: the embedded text layer when the
// policy allows it and the layer passes the usability gate, otherwise OCR
// over a rasterized page image. When searchable overlays are enabled, the
// OCR pass also yields the page's invisible text layer (nil for embedded
// text, which needs no overlay).
func (s *ExtractionService) pageText(ctx context.Context, pdfPath string, page int) (text string, confidence float64, language string, overlay []byte, err error) {
	if s.PreferEmbedded && s.TextLayer != nil {
		embedded, err := s.TextLayer.InspectPage(ctx, pdfPath, page)
		if err != nil {
			// An inspection failure must not fail the page: fall back to
			// OCR, the always-safe path.
			embedded = ""
		}
		if embeddedTextUsable(embedded) {
			// The layer is the document's own text: exact, not recognized.
			return embedded, 1.0, "embedded", nil, nil
		}
	}

	image, err := s.Renderer.RenderPage(ctx, pdfPath, page)
	if err != nil {
		return "", 0, "", nil, fmt.Errorf("extract: render page %d: %w", page, err)
	}

	if s.Searchable && s.SearchOCR != nil {
		result, err := s.SearchOCR.ExtractPage(ctx, image, s.Languages)
		if err != nil {
			return "", 0, "", nil, fmt.Errorf("extract: ocr page %d: %w", page, err)
		}
		return result.Text, result.Confidence, strings.Join(s.Languages, "+"), result.OverlayPDF, nil
	}

	result, err := s.OCR.Extract(ctx, image, s.Languages)
	if err != nil {
		return "", 0, "", nil, fmt.Errorf("extract: ocr page %d: %w", page, err)
	}
	return result.Text, result.Confidence, strings.Join(s.Languages, "+"), nil, nil
}

// embeddedTextUsable is Doko's conservative gate for trusting a page's
// embedded text over OCR: enough content to be meaningful, enough words to
// be prose, and no meaningful share of garbage characters (control
// characters or encoding replacements) that betray a broken extraction.
func embeddedTextUsable(text string) bool {
	trimmed := strings.TrimSpace(text)
	total := utf8.RuneCountInString(trimmed)
	if total < minEmbeddedChars {
		return false
	}
	if len(strings.Fields(trimmed)) < minEmbeddedWords {
		return false
	}
	bad := 0
	for _, r := range trimmed {
		if r == '�' || (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t') {
			bad++
		}
	}
	return bad*usableGarbageDenominator < total
}

// Gate thresholds: a page must carry at least 40 characters and 4 words,
// and garbage characters must stay under 5% of the text.
const (
	minEmbeddedChars         = 40
	minEmbeddedWords         = 4
	usableGarbageDenominator = 20
)

func (s *ExtractionService) readAsset(ctx context.Context, assetID domain.ID) ([]byte, error) {
	rc, err := s.Assets.Open(ctx, assetID)
	if err != nil {
		return nil, fmt.Errorf("extract: open asset: %w", err)
	}
	defer rc.Close()

	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, fmt.Errorf("extract: read asset: %w", err)
	}
	return data, nil
}

func (s *ExtractionService) writeTempPDF(data []byte) (string, error) {
	f, err := os.CreateTemp("", "doko-*.pdf")
	if err != nil {
		return "", fmt.Errorf("extract: temp file: %w", err)
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(name)
		return "", fmt.Errorf("extract: write temp: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(name)
		return "", fmt.Errorf("extract: close temp: %w", err)
	}
	return name, nil
}

// isBlank reports whether a page carries too little text to be meaningful,
// which is the common signature of an empty back during double-sided scanning.
func isBlank(text string) bool {
	return len(strings.TrimSpace(text)) < 3
}
