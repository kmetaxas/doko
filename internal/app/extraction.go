package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// ExtractionService turns a scanned asset into source pages carrying OCR'd
// text. It composes the PDF processor, rasterizer, and OCR engine, persisting
// each page so its text is available for search.
type ExtractionService struct {
	Assets    ports.AssetStore
	PDF       ports.PDFProcessor
	Renderer  ports.PageRenderer
	OCR       ports.OCRExtractor
	Pages     ports.SourcePageRepository
	Languages []string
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

		image, err := s.Renderer.RenderPage(ctx, tmpPath, i)
		if err != nil {
			return nil, fmt.Errorf("extract: render page %d: %w", i, err)
		}

		result, err := s.OCR.Extract(ctx, image, s.Languages)
		if err != nil {
			return nil, fmt.Errorf("extract: ocr page %d: %w", i, err)
		}

		page := domain.SourcePage{
			ID:         domain.NewID(),
			AssetID:    assetID,
			Number:     i,
			Blank:      isBlank(result.Text),
			Text:       result.Text,
			Confidence: result.Confidence,
			Language:   strings.Join(s.Languages, "+"),
		}
		saved, err := s.Pages.Save(ctx, page)
		if err != nil {
			return nil, fmt.Errorf("extract: save page %d: %w", i, err)
		}
		pages = append(pages, saved)
	}
	return pages, nil
}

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
