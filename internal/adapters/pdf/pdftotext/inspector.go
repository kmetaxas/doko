// Package pdftotext extracts the text embedded in PDFs with Poppler's
// pdftotext, invoked as a subprocess. Doko stays CGO-free; the binary is
// resolved on PATH at construction.
package pdftotext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/kmetaxas/doko/internal/ports"
)

// DefaultTimeout bounds a single pdftotext invocation when the caller's
// context carries no deadline of its own.
const DefaultTimeout = time.Minute

// ErrBinaryNotFound reports that pdftotext is not on PATH (or is not
// executable), so the adapter cannot be constructed.
var ErrBinaryNotFound = errors.New("pdftotext binary not found")

// ErrInvalidPage reports a page number below 1. Pages are 1-based, matching
// pdftotext's own -f/-l numbering.
var ErrInvalidPage = errors.New("page number must be at least 1")

// Inspector extracts embedded text with Poppler's pdftotext.
type Inspector struct {
	binary string
}

var _ ports.TextLayerInspector = (*Inspector)(nil)

// New returns an Inspector backed by the "pdftotext" binary found on PATH.
func New() (*Inspector, error) {
	return NewWithBinary("pdftotext")
}

// NewWithBinary returns an Inspector backed by the named binary. name may
// be a bare executable name resolved on PATH or an absolute path.
func NewWithBinary(name string) (*Inspector, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return nil, fmt.Errorf("pdftotext: %w: %q: %v", ErrBinaryNotFound, name, err)
	}
	return &Inspector{binary: path}, nil
}

// InspectPage returns the embedded text of the 1-based page of the PDF at
// pdfPath, or "" when the page has no text layer. The text is extracted
// with -layout so multi-column pages keep a sane reading order.
//
// A page below 1 is rejected with ErrInvalidPage, a missing PDF with
// ports.ErrNotFound, and a page past the end of the document (pdftotext's
// "Wrong page range") with ErrInvalidPage. Extraction failures include
// pdftotext's stderr.
func (r *Inspector) InspectPage(ctx context.Context, pdfPath string, page int) (string, error) {
	if page < 1 {
		return "", fmt.Errorf("pdftotext: %w: got %d", ErrInvalidPage, page)
	}
	if strings.TrimSpace(pdfPath) == "" {
		return "", errors.New("pdftotext: pdf path is empty")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	info, err := os.Stat(pdfPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("pdftotext: pdf %q: %w", pdfPath, ports.ErrNotFound)
		}
		return "", fmt.Errorf("pdftotext: stat pdf %q: %w", pdfPath, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("pdftotext: pdf %q is a directory", pdfPath)
	}

	ctx, cancel := contextWithTimeout(ctx, DefaultTimeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, r.binary,
		"-f", strconv.Itoa(page),
		"-l", strconv.Itoa(page),
		"-enc", "UTF-8",
		"-layout",
		pdfPath,
		"-", // text to stdout
	)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", fmt.Errorf("pdftotext: %w", ctxErr)
		}
		if msg := strings.TrimSpace(stderr.String()); strings.Contains(msg, "Wrong page range") {
			return "", fmt.Errorf("pdftotext: %w: page %d", ErrInvalidPage, page)
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("pdftotext: inspect page %d: %w: %s", page, err, msg)
		}
		return "", fmt.Errorf("pdftotext: inspect page %d: %w", page, err)
	}
	return stdout.String(), nil
}

// contextWithTimeout returns ctx unchanged when it already carries a
// deadline, otherwise it derives a bounded context from it.
func contextWithTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return ctx, func() {}
	}
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}
