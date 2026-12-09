// Package filer publishes approved documents to a local filesystem
// destination, enforcing root confinement, no-overwrite, and atomic writes.
package filer

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kmetaxas/doko/internal/ports"
)

// Local is a filesystem Filer.
type Local struct{}

// New returns a Local filer.
func New() *Local { return &Local{} }

var _ ports.Filer = (*Local)(nil)

// Publish writes src to destRoot/relPath atomically, refusing to overwrite an
// existing file and rejecting any path that escapes destRoot.
func (l *Local) Publish(ctx context.Context, src io.Reader, destRoot, relPath string) (string, error) {
	clean := filepath.Clean(relPath)
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("filer: path escapes destination: %q", relPath)
	}

	dest := filepath.Join(destRoot, clean)
	if !confined(destRoot, dest) {
		return "", fmt.Errorf("filer: path escapes destination: %q", relPath)
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}

	if _, err := os.Stat(dest); err == nil {
		return "", fmt.Errorf("filer: %w: %s", ports.ErrAlreadyExists, dest)
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", fmt.Errorf("filer: create dirs: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(dest), ".doko-*.tmp")
	if err != nil {
		return "", fmt.Errorf("filer: temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op if already renamed

	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		return "", fmt.Errorf("filer: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("filer: close: %w", err)
	}

	if err := os.Rename(tmpName, dest); err != nil {
		return "", fmt.Errorf("filer: rename: %w", err)
	}
	return dest, nil
}

// confined reports whether dest is within root (after clean).
func confined(root, dest string) bool {
	rootClean := filepath.Clean(root)
	rel, err := filepath.Rel(rootClean, dest)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
