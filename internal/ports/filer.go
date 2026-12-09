package ports

import (
	"context"
	"errors"
	"io"
)

// ErrAlreadyExists is returned by a Filer when the destination file already
// exists. Filing must never silently overwrite.
var ErrAlreadyExists = errors.New("destination already exists")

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
}
