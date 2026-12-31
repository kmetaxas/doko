// Package filer publishes approved documents to a local filesystem
// destination, enforcing root confinement, no-overwrite, and atomic writes.
package filer

import (
	"context"
	"errors"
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
	dest, err := resolveDest(destRoot, relPath)
	if err != nil {
		return "", err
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

// Link creates a symbolic link at destRoot/relPath pointing to target. The
// link target is stored relative to the link's directory when possible so the
// whole tree remains relocatable; otherwise the absolute target is used.
func (l *Local) Link(ctx context.Context, target, destRoot, relPath string) (string, error) {
	dest, err := resolveDest(destRoot, relPath)
	if err != nil {
		return "", err
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}

	if _, err := os.Lstat(dest); err == nil {
		return "", fmt.Errorf("filer: %w: %s", ports.ErrAlreadyExists, dest)
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", fmt.Errorf("filer: create dirs: %w", err)
	}

	linkTarget := target
	if rel, err := filepath.Rel(filepath.Dir(dest), target); err == nil {
		linkTarget = rel
	}
	if err := os.Symlink(linkTarget, dest); err != nil {
		return "", fmt.Errorf("filer: symlink: %w", err)
	}
	return dest, nil
}

// Open returns a reader over the regular file at destRoot/relPath. Symlinks
// and non-regular files are rejected so a caller can never be redirected
// outside destRoot by a crafted link.
func (l *Local) Open(ctx context.Context, destRoot, relPath string) (io.ReadCloser, error) {
	dest, err := resolveDest(destRoot, relPath)
	if err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	info, err := os.Lstat(dest)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("filer: %w: %s", ports.ErrNotFound, dest)
	}
	if err != nil {
		return nil, fmt.Errorf("filer: stat: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("filer: not a regular file: %s", dest)
	}

	file, err := os.Open(dest)
	if err != nil {
		return nil, fmt.Errorf("filer: open: %w", err)
	}
	return file, nil
}

// Inspect reports the entry at destRoot/relPath without following symlinks
// (lstat semantics). A missing entry reports EntryAbsent, not an error.
func (l *Local) Inspect(ctx context.Context, destRoot, relPath string) (ports.EntryInfo, error) {
	dest, err := resolveDest(destRoot, relPath)
	if err != nil {
		return ports.EntryInfo{}, err
	}

	info, err := os.Lstat(dest)
	if errors.Is(err, os.ErrNotExist) {
		return ports.EntryInfo{Kind: ports.EntryAbsent}, nil
	}
	if err != nil {
		return ports.EntryInfo{}, fmt.Errorf("filer: stat: %w", err)
	}

	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(dest)
		if err != nil {
			return ports.EntryInfo{}, fmt.Errorf("filer: readlink: %w", err)
		}
		return ports.EntryInfo{Kind: ports.EntrySymlink, Target: target}, nil
	case info.IsDir():
		return ports.EntryInfo{Kind: ports.EntryDir}, nil
	case info.Mode().IsRegular():
		return ports.EntryInfo{Kind: ports.EntryFile, Size: info.Size()}, nil
	default:
		return ports.EntryInfo{Kind: ports.EntryOther}, nil
	}
}

// Remove deletes the regular file or symlink at destRoot/relPath, refusing
// directories so a view prune can never recurse into or remove a directory
// tree.
func (l *Local) Remove(ctx context.Context, destRoot, relPath string) error {
	dest, err := resolveDest(destRoot, relPath)
	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	info, err := os.Lstat(dest)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("filer: %w: %s", ports.ErrNotFound, dest)
	}
	if err != nil {
		return fmt.Errorf("filer: stat: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("filer: refusing to remove directory: %s", dest)
	}

	if err := os.Remove(dest); err != nil {
		return fmt.Errorf("filer: remove: %w", err)
	}
	return nil
}

// resolveDest validates relPath against destRoot and returns the joined,
// confined destination path.
func resolveDest(destRoot, relPath string) (string, error) {
	clean := filepath.Clean(relPath)
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("filer: path escapes destination: %q", relPath)
	}

	dest := filepath.Join(destRoot, clean)
	if !confined(destRoot, dest) {
		return "", fmt.Errorf("filer: path escapes destination: %q", relPath)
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
