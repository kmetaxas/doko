package pdfcpu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/api"

	"github.com/kmetaxas/doko/internal/ports"
)

// ErrNoOverlays reports an OverlayPages call without any overlays to apply.
var ErrNoOverlays = errors.New("pdfcpu: no overlays to apply")

// overlayDesc configures pdfcpu's PDF stamping for text layers: centered,
// scaled to fill the target page (the overlay is an invisible text layer
// whose own page geometry matches the scanned page, so relative scaling
// corrects the sub-point drift of rasterizer rounding), with no offset.
const overlayDesc = "pos: c, scalefactor: 1.0 rel, offset: 0 0"

// OverlayPages stamps one-page PDF overlays on top of the corresponding
// pages of src, writing the result to dst. It works on a temporary copy of
// src, stamping each overlaid page in ascending order; pages without an
// overlay pass through untouched. An overlay for a page outside
// 1..PageCount is an error, not a silent skip.
func (p *Processor) OverlayPages(ctx context.Context, src io.ReadSeeker, overlays map[int][]byte, dst io.Writer) error {
	if len(overlays) == 0 {
		return ErrNoOverlays
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if src == nil {
		return ErrNilReader
	}
	if dst == nil {
		return ErrNilWriter
	}

	// Ascending page order keeps the output deterministic.
	pages := make([]int, 0, len(overlays))
	for page := range overlays {
		pages = append(pages, page)
	}
	sort.Ints(pages)

	count, err := p.PageCount(ctx, src)
	if err != nil {
		return err
	}
	for _, page := range pages {
		if page < 1 || page > count {
			return fmt.Errorf("%w: overlay for page %d, document has %d page(s)", ErrPageOutOfRange, page, count)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// pdfcpu's stamping API is file-based; stage the base document and the
	// overlays in a temporary directory and stamp page by page.
	dir, err := os.MkdirTemp("", "doko-overlay-")
	if err != nil {
		return fmt.Errorf("pdfcpu: overlay: temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	if err := seekStart(src); err != nil {
		return fmt.Errorf("pdfcpu: overlay: %w", err)
	}
	basePath := filepath.Join(dir, "base.pdf")
	if err := writeToFile(src, basePath); err != nil {
		return err
	}

	current := basePath
	for _, page := range pages {
		overlayPath := filepath.Join(dir, "overlay-"+strconv.Itoa(page)+".pdf")
		if err := os.WriteFile(overlayPath, overlays[page], 0o600); err != nil {
			return fmt.Errorf("pdfcpu: overlay: write overlay page %d: %w", page, err)
		}
		next := filepath.Join(dir, "stamped-"+strconv.Itoa(page)+".pdf")
		if err := api.AddPDFWatermarksFile(ctx, current, next,
			[]string{strconv.Itoa(page)}, true, overlayPath, overlayDesc, p.configuration()); err != nil {
			return fmt.Errorf("pdfcpu: overlay: stamp page %d: %w", page, err)
		}
		if current != basePath {
			_ = os.Remove(current)
		}
		current = next
	}

	stamped, err := os.Open(current)
	if err != nil {
		return fmt.Errorf("pdfcpu: overlay: open result: %w", err)
	}
	defer stamped.Close()
	if _, err := io.Copy(dst, stamped); err != nil {
		return fmt.Errorf("pdfcpu: overlay: read result: %w", err)
	}
	return nil
}

// writeToFile drains rs into path.
func writeToFile(rs io.Reader, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("pdfcpu: create %s: %w", filepath.Base(path), err)
	}
	defer f.Close()
	if _, err := io.Copy(f, rs); err != nil {
		return fmt.Errorf("pdfcpu: write %s: %w", filepath.Base(path), err)
	}
	return nil
}

// compile-time assertion that OverlayPages belongs to the port contract.
var _ ports.PDFProcessor = (*Processor)(nil)
