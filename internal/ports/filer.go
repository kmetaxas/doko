package ports

import (
	"context"
	"errors"
	"io"
)

// ErrAlreadyExists is returned by a Filer when the destination file already
// exists. Filing must never silently overwrite.
var ErrAlreadyExists = errors.New("destination already exists")

// EntryKind describes what exists at a path inside a destination root.
type EntryKind string

const (
	// EntryAbsent means nothing exists at the path.
	EntryAbsent EntryKind = "absent"
	// EntryFile is a regular file.
	EntryFile EntryKind = "file"
	// EntrySymlink is a symbolic link (not followed).
	EntrySymlink EntryKind = "symlink"
	// EntryDir is a directory.
	EntryDir EntryKind = "dir"
	// EntryOther is any other filesystem entry (device, socket, ...).
	EntryOther EntryKind = "other"
)

// EntryInfo describes the filesystem entry at destRoot/relPath, without
// following symlinks.
type EntryInfo struct {
	Kind EntryKind
	// Target is the symlink target exactly as stored (possibly relative);
	// empty for other kinds.
	Target string
	// Size is the file size in bytes for regular files; zero otherwise.
	Size int64
}

// Filer publishes a document's bytes to its configured destination. It is the
// boundary between the application and the filesystem/SFTP destination where
// approved documents land.
type Filer interface {
	// Publish writes src to destRoot/relPath, creating parent directories.
	// It must:
	//   - refuse to overwrite an existing file (return ErrAlreadyExists),
	//   - keep the result confined to destRoot (reject path escape),
	//   - write atomically (temp file then rename).
	// It returns the absolute destination path.
	Publish(ctx context.Context, src io.Reader, destRoot, relPath string) (string, error)

	// Link creates a symbolic link at destRoot/relPath whose target is target
	// (an already-published file, typically absolute). It must:
	//   - refuse to overwrite an existing entry (return ErrAlreadyExists),
	//   - keep the link confined to destRoot (reject path escape),
	//   - create parent directories.
	// It returns the absolute link path.
	Link(ctx context.Context, target, destRoot, relPath string) (string, error)

	// Open returns a reader over the regular file at destRoot/relPath. It
	// must keep the path confined to destRoot (reject path escape), reject
	// symlinks and non-regular files, and return ErrNotFound when the file
	// does not exist. The caller closes the reader.
	Open(ctx context.Context, destRoot, relPath string) (io.ReadCloser, error)

	// Inspect reports the entry at destRoot/relPath without following
	// symlinks (lstat semantics). A missing entry reports EntryAbsent, not
	// an error. The path must stay confined to destRoot.
	Inspect(ctx context.Context, destRoot, relPath string) (EntryInfo, error)

	// Remove deletes the regular file or symlink at destRoot/relPath. It
	// refuses directories, returns ErrNotFound when nothing exists, and
	// keeps the path confined to destRoot.
	Remove(ctx context.Context, destRoot, relPath string) error
}
