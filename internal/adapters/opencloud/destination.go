package opencloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// stagingDirName is the directory (inside the configured remote filing
// path) where filing operations stage their bytes. It is hidden (dot
// prefixed) so it is never a scan candidate, and its per-operation file
// names are deterministic so interrupted publishes are always recoverable.
const stagingDirName = ".doko-staging"

// Destination is the OpenCloud ports.FileDestination. Its durable file
// reference is the remote resource id (storage$space!opaque), which stays
// stable across renames and moves within the space — so retrieval never
// depends on the initial filing path.
type Destination struct {
	client *Client
}

var _ ports.FileDestination = (*Destination)(nil)

// NewDestination returns an OpenCloud filing destination adapter.
func NewDestination(client *Client) *Destination { return &Destination{client: client} }

// Kind reports the destination kind.
func (d *Destination) Kind() domain.DestinationKind { return domain.DestinationOpenCloud }

// destinationSpace returns the space id from the destination locator.
func destinationSpace(dest domain.Destination) (string, error) {
	space := dest.Locator["space_id"]
	if space == "" {
		return "", fmt.Errorf("opencloud: destination %q has no space_id", dest.ID)
	}
	return space, nil
}

// remotePath joins the destination's configured base path with a
// slash-relative path.
func remotePath(dest domain.Destination, rel string) (string, error) {
	base := strings.TrimSuffix(dest.Locator["path"], "/")
	if base == "" {
		return "", fmt.Errorf("opencloud: destination %q has no path", dest.ID)
	}
	if strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
		return "", fmt.Errorf("opencloud: filing path %q is not a safe relative path", rel)
	}
	return base + "/" + rel, nil
}

// Stage uploads the operation's bytes to its deterministic staging location.
// Re-staging the same operation overwrites its own previous upload.
func (d *Destination) Stage(ctx context.Context, dest domain.Destination, op domain.FilingOperation, r io.Reader) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	space, err := destinationSpace(dest)
	if err != nil {
		return "", err
	}
	stage, err := remotePath(dest, stagingDirName+"/op-"+string(op.ID)+".pdf")
	if err != nil {
		return "", err
	}

	if err := d.ensureDir(ctx, space, path.Dir(stage)); err != nil {
		return "", fmt.Errorf("opencloud: create staging dir: %w", err)
	}
	if err := d.client.Put(ctx, space, stage, op.Size, r); err != nil {
		return "", fmt.Errorf("opencloud: stage upload: %w", err)
	}
	return stage, nil
}

// Finalize publishes the staged bytes at the operation's final path and
// returns the durable resource id.
//
// Recovery matrix (all branches verified against a v9.3.0 server):
//
//   - staged bytes present: stat them (discovering their resource id),
//     MOVE to the final path with Overwrite: F, and return the id.
//   - staging gone but the final path holds this operation's bytes (the
//     previous MOVE succeeded but its confirmation was lost): verify by
//     resource id or content checksum and complete idempotently.
//   - anything else at the final path is a conflict, never an overwrite.
func (d *Destination) Finalize(ctx context.Context, dest domain.Destination, op domain.FilingOperation) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	space, err := destinationSpace(dest)
	if err != nil {
		return "", err
	}
	stage := op.StageRef
	final, err := remotePath(dest, op.RelPath)
	if err != nil {
		return "", err
	}

	// Discover the staged object's identity. A previous attempt may have
	// recorded it already; the id survives the move, so it remains valid.
	stagedID := op.RemoteRef
	if stagedID == "" && stage != "" {
		stat, err := d.client.Stat(ctx, space, stage)
		if err != nil {
			if !errors.Is(err, ErrNotFound) {
				return "", fmt.Errorf("opencloud: stat staged bytes: %w", err)
			}
			// Staging is gone: either a previous finalize already moved it,
			// or the staging upload never happened.
		} else {
			stagedID = stat.FileID
		}
	}

	if stagedID != "" {
		if err := d.ensureDir(ctx, space, path.Dir(final)); err != nil {
			return "", fmt.Errorf("opencloud: create destination dirs: %w", err)
		}
		if err := d.client.Move(ctx, stagedID, space, final, false); err != nil {
			if errors.Is(err, ErrPreconditionFailed) {
				// The final path is occupied. It is this operation's own
				// bytes when the occupying resource carries our staged id.
				existing, statErr := d.client.Stat(ctx, space, final)
				if statErr == nil && existing.FileID == stagedID {
					return stagedID, nil
				}
				return "", fmt.Errorf("%w: %s", ports.ErrAlreadyExists, final)
			}
			return "", fmt.Errorf("opencloud: finalize move: %w", err)
		}
		return stagedID, nil
	}

	// No staging and no recorded id: the only safe recovery is a previous
	// fully successful finalize whose commit never happened. Verify the
	// final path's content against the frozen checksum.
	existing, statErr := d.client.Stat(ctx, space, final)
	if statErr != nil {
		if errors.Is(statErr, ErrNotFound) {
			return "", fmt.Errorf("opencloud: staged bytes missing for %s", op.ID)
		}
		return "", fmt.Errorf("opencloud: stat destination: %w", statErr)
	}
	if op.SHA256 != "" && existing.Size == op.Size && d.contentMatches(ctx, space, final, op.SHA256) {
		if existing.FileID == "" {
			return "", fmt.Errorf("opencloud: destination verification returned no resource id")
		}
		return existing.FileID, nil
	}
	return "", fmt.Errorf("%w: %s", ports.ErrAlreadyExists, final)
}

// Open returns a reader over the bytes behind the resource id. The caller
// closes it.
func (d *Destination) Open(ctx context.Context, dest domain.Destination, ref string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if ref == "" {
		return nil, ports.ErrNotFound
	}
	pr, pw := io.Pipe()
	go func() {
		err := d.client.Get(ctx, ref, "", pw)
		if errors.Is(err, ErrNotFound) {
			err = ports.ErrNotFound
		}
		_ = pw.CloseWithError(err)
	}()
	return pr, nil
}

// Stat reports the reference's current metadata, or ErrNotFound.
func (d *Destination) Stat(ctx context.Context, dest domain.Destination, ref string) (ports.FileStat, error) {
	if ref == "" {
		return ports.FileStat{}, ports.ErrNotFound
	}
	stat, err := d.client.StatByRef(ctx, ref)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ports.FileStat{}, ports.ErrNotFound
		}
		return ports.FileStat{}, err
	}
	return ports.FileStat{Size: stat.Size, ETag: stat.ETag}, nil
}

// ensureDir creates a remote directory and its parents, tolerating existing
// directories.
func (d *Destination) ensureDir(ctx context.Context, space, dir string) error {
	if dir == "" || dir == "/" || dir == "." {
		return nil
	}
	parts := strings.Split(strings.Trim(dir, "/"), "/")
	for i := 1; i <= len(parts); i++ {
		p := "/" + strings.Join(parts[:i], "/")
		if err := d.client.Mkcol(ctx, space, p); err != nil {
			return err
		}
	}
	return nil
}

// contentMatches downloads the file at the given path and compares its
// SHA-256 with sum. Bounded by the client's byte limit.
func (d *Destination) contentMatches(ctx context.Context, space, remotePath, sum string) bool {
	h := sha256.New()
	if err := d.client.Get(ctx, space, remotePath, h); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == sum
}
