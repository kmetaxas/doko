// Package filer publishes approved documents to a local filesystem
// destination, enforcing root confinement, no-overwrite, and atomic writes.
package filer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// stagingDir is the directory (inside the destination root) where filing
// operations stage their bytes before the final, no-overwrite publish. Scan
// sources and the category view never live inside the destination root, so
// staging files are never observed elsewhere.
const stagingDir = ".doko-staging"

// LocalDestination is the local-filesystem ports.FileDestination. File
// references are paths relative to the destination root.
type LocalDestination struct{}

// NewLocalDestination returns a LocalDestination.
func NewLocalDestination() *LocalDestination { return &LocalDestination{} }

var _ ports.FileDestination = (*LocalDestination)(nil)

// Kind reports the destination kind.
func (d *LocalDestination) Kind() domain.DestinationKind { return domain.DestinationLocalFS }

// root returns the destination root from its (secret-free) locator.
func (d *LocalDestination) root(dest domain.Destination) (string, error) {
	root := dest.Locator["root"]
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("filer: destination %q has no root", dest.ID)
	}
	return filepath.Clean(root), nil
}

// Stage writes r to the operation's staging file under the destination root.
// The staging location is a pure function of the destination root and the
// operation id, so retries and crash recovery find it deterministically.
func (d *LocalDestination) Stage(ctx context.Context, dest domain.Destination, op domain.FilingOperation, r io.Reader) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root, err := d.root(dest)
	if err != nil {
		return "", err
	}
	stage := d.stagePath(root, op)

	if err := os.MkdirAll(filepath.Dir(stage), 0o755); err != nil {
		return "", fmt.Errorf("filer: create staging dir: %w", err)
	}

	// Overwriting our own previous staging of the same operation is safe.
	f, err := os.Create(stage)
	if err != nil {
		return "", fmt.Errorf("filer: create staging file: %w", err)
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return "", fmt.Errorf("filer: write staging file: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("filer: close staging file: %w", err)
	}
	return stage, nil
}

// stagePath returns the operation's staging file path.
func (d *LocalDestination) stagePath(root string, op domain.FilingOperation) string {
	return filepath.Join(root, stagingDir, fmt.Sprintf("op-%s.pdf", op.ID))
}

// Finalize publishes the staged bytes at the operation's final path without
// ever overwriting. Hard-linking is used for the no-replace publish where the
// filesystem supports it; on filesystems without link support (e.g. plain
// CIFS/SMB mounts) it falls back to a checked rename.
func (d *LocalDestination) Finalize(ctx context.Context, dest domain.Destination, op domain.FilingOperation) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root, err := d.root(dest)
	if err != nil {
		return "", err
	}
	stage := d.stagePath(root, op)
	final, err := resolveDest(root, op.RelPath)
	if err != nil {
		return "", err
	}

	if _, err := os.Stat(stage); err != nil {
		return "", fmt.Errorf("filer: staged bytes missing: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return "", fmt.Errorf("filer: create dirs: %w", err)
	}

	// Preferred path: a hard link never replaces an existing file.
	if err := os.Link(stage, final); err == nil {
		if err := os.Remove(stage); err != nil {
			// The publication succeeded; a leftover staging file is
			// harmless cleanup, not a failure.
			_ = err
		}
		return op.RelPath, nil
	} else if !errors.Is(err, fs.ErrExist) && !isLinkUnsupported(err) {
		return "", fmt.Errorf("filer: link staged file: %w", err)
	}

	// The destination exists (EEXIST) or links are unsupported. A foreign
	// file is a conflict; this operation's own bytes from a lost response
	// verify and complete idempotently.
	if info, statErr := os.Stat(final); statErr == nil {
		if info.Mode().IsRegular() && op.SHA256 != "" && info.Size() == op.Size && fileMatchesChecksum(final, op.SHA256) {
			_ = os.Remove(stage)
			return op.RelPath, nil
		}
		return "", fmt.Errorf("%w: %s", ports.ErrAlreadyExists, final)
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		return "", fmt.Errorf("filer: stat destination: %w", statErr)
	}

	// Filesystems without link support fall back to a checked rename. The
	// existence check above narrows the race window to concurrent writers,
	// the same guarantee the previous check-then-rename had.
	if err := os.Rename(stage, final); err != nil {
		return "", fmt.Errorf("filer: rename staged file: %w", err)
	}
	return op.RelPath, nil
}

// Open returns a reader over the regular file at the reference (a path
// relative to the destination root), rejecting symlinks and escapes.
func (d *LocalDestination) Open(ctx context.Context, dest domain.Destination, ref string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := d.root(dest)
	if err != nil {
		return nil, err
	}
	full, err := resolveDest(root, ref)
	if err != nil {
		return nil, err
	}

	info, err := os.Lstat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("filer: %w: %s", ports.ErrNotFound, full)
	}
	if err != nil {
		return nil, fmt.Errorf("filer: stat: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("filer: not a regular file: %s", full)
	}

	f, err := os.Open(full)
	if err != nil {
		return nil, fmt.Errorf("filer: open: %w", err)
	}
	return f, nil
}

// Stat reports the reference's metadata, or ErrNotFound.
func (d *LocalDestination) Stat(ctx context.Context, dest domain.Destination, ref string) (ports.FileStat, error) {
	root, err := d.root(dest)
	if err != nil {
		return ports.FileStat{}, err
	}
	full, err := resolveDest(root, ref)
	if err != nil {
		return ports.FileStat{}, err
	}

	info, err := os.Lstat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return ports.FileStat{}, ports.ErrNotFound
	}
	if err != nil {
		return ports.FileStat{}, fmt.Errorf("filer: stat: %w", err)
	}
	return ports.FileStat{Size: info.Size(), Path: ref}, nil
}

// isLinkUnsupported reports whether the filesystem rejected the link
// operation because it does not support hard links.
func isLinkUnsupported(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch errno {
		case syscall.EPERM, syscall.EOPNOTSUPP:
			return true
		}
	}
	return false
}

// fileMatchesChecksum reports whether the file's SHA-256 equals sum.
func fileMatchesChecksum(path, sum string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == sum
}
