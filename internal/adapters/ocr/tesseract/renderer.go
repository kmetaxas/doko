package tesseract

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kmetaxas/doko/internal/ports"
)

// ErrInvalidPage reports a page number below 1. Pages are 1-based, matching
// pdftoppm's own numbering.
var ErrInvalidPage = errors.New("page number must be at least 1")

// PopplerRenderer rasterizes PDF pages with Poppler's pdftoppm, invoked as a
// subprocess.
type PopplerRenderer struct {
	binary string
}

var _ ports.PageRenderer = (*PopplerRenderer)(nil)

// NewRenderer returns a PopplerRenderer backed by the "pdftoppm" binary found on
// PATH.
func NewRenderer() (*PopplerRenderer, error) {
	return NewRendererWithBinary("pdftoppm")
}

// NewRendererWithBinary returns a PopplerRenderer backed by the named binary.
// name may be a bare executable name resolved on PATH or an absolute path. A
// missing binary is reported with ErrBinaryNotFound.
func NewRendererWithBinary(name string) (*PopplerRenderer, error) {
	path, err := locateBinary("pdftoppm", name)
	if err != nil {
		return nil, err
	}
	return &PopplerRenderer{binary: path}, nil
}

// RenderPage rasterizes the 1-based page of the PDF at pdfPath to PNG bytes.
//
// Each call renders into a fresh temporary directory that is removed before
// returning, so concurrent calls for the same PDF never share output files. The
// page is rendered with pdftoppm's default resolution; a caller that needs a
// different one should render and scale upstream.
//
// A page below 1 is rejected with ErrInvalidPage, a missing PDF with
// ports.ErrNotFound. Rendering failures include pdftoppm's stderr.
func (r *PopplerRenderer) RenderPage(ctx context.Context, pdfPath string, page int) ([]byte, error) {
	if page < 1 {
		return nil, fmt.Errorf("pdftoppm: %w: got %d", ErrInvalidPage, page)
	}
	if strings.TrimSpace(pdfPath) == "" {
		return nil, errors.New("pdftoppm: pdf path is empty")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	info, err := os.Stat(pdfPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("pdftoppm: pdf %q: %w", pdfPath, ports.ErrNotFound)
		}
		return nil, fmt.Errorf("pdftoppm: stat pdf %q: %w", pdfPath, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("pdftoppm: pdf %q is a directory", pdfPath)
	}

	dir, err := os.MkdirTemp("", "doko-pdftoppm-")
	if err != nil {
		return nil, fmt.Errorf("pdftoppm: create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	prefix := filepath.Join(dir, "page")
	args := []string{
		"-f", strconv.Itoa(page),
		"-l", strconv.Itoa(page),
		"-png",
		"-singlefile",
		pdfPath,
		prefix,
	}
	if _, err := run(ctx, DefaultTimeout, r.binary, args...); err != nil {
		return nil, fmt.Errorf("pdftoppm: render page %d: %w", page, err)
	}

	// With -singlefile pdftoppm writes exactly "<prefix>.png".
	png, err := os.ReadFile(prefix + ".png")
	if err != nil {
		return nil, fmt.Errorf("pdftoppm: read rendered page %d: %w", page, err)
	}
	if len(png) == 0 {
		return nil, fmt.Errorf("pdftoppm: rendered page %d is empty", page)
	}
	return png, nil
}
