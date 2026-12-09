// Package filestore implements a disk-backed, content-addressed asset store.
//
// Assets are deduplicated by the SHA-256 hash of their bytes. The on-disk
// layout beneath the store root is:
//
//	<root>/objects/<sha256>      raw object bytes
//	<root>/meta/<sha256>.json    asset metadata record
//	<root>/by_id/<id>.json       id -> sha256 lookup
//	<root>/tmp/                  scratch space for atomic writes
//
// Object, metadata, and lookup files are written to a temporary file and
// renamed into place, so readers never observe partial content.
//
// The store is safe for concurrent use within a single process: a mutex
// serializes all mutations. It is not safe for multiple processes writing to
// the same root concurrently; cross-process coordination is out of scope for
// the first increment.
package filestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// Directory names beneath the store root.
const (
	objectsDir = "objects"
	metaDir    = "meta"
	byIDDir    = "by_id"
	tmpDir     = "tmp"
)

// sniffLen is the number of leading bytes inspected for MIME detection,
// matching the window used by net/http.DetectContentType.
const sniffLen = 512

// Store is a disk-backed, content-addressed ports.AssetStore.
type Store struct {
	root string

	// mu serializes writes (Put and Delete). Reads do not take the lock: object
	// files are published with an atomic rename, so a reader either sees a
	// complete object or no object at all.
	mu sync.Mutex
}

var _ ports.AssetStore = (*Store)(nil)

// New creates a store rooted at root, creating the directory layout if needed.
func New(root string) (*Store, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("filestore: root path is empty")
	}

	for _, dir := range []string{objectsDir, metaDir, byIDDir, tmpDir} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o750); err != nil {
			return nil, fmt.Errorf("filestore: create %s directory: %w", dir, err)
		}
	}

	return &Store{root: root}, nil
}

// Put reads all of r, computes its SHA-256, and stores the content if it is not
// already present. Content is deduplicated by hash: a Put of previously stored
// bytes returns the existing asset without rewriting the object. The whole
// stream is buffered in memory before hashing; callers should not use Put for
// unbounded streams.
//
// An empty stream is stored like any other content (the hash of zero bytes).
func (s *Store) Put(ctx context.Context, r io.Reader) (domain.Asset, error) {
	if err := ctx.Err(); err != nil {
		return domain.Asset{}, err
	}

	data, err := io.ReadAll(r)
	if err != nil {
		return domain.Asset{}, fmt.Errorf("filestore: read content: %w", err)
	}

	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return domain.Asset{}, err
	}

	existing, found, err := s.loadMeta(hash)
	if err != nil {
		return domain.Asset{}, err
	}
	if found {
		return existing, nil
	}

	// The object may already exist even without metadata (for example after a
	// crash between the two writes). Reuse it rather than rewriting the bytes.
	objectPath := s.objectPath(hash)
	if _, err := os.Stat(objectPath); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return domain.Asset{}, fmt.Errorf("filestore: stat object: %w", err)
		}
		if err := s.writeFileAtomic(objectPath, data); err != nil {
			return domain.Asset{}, err
		}
	}

	asset := domain.Asset{
		ID:        domain.NewID(),
		SHA256:    hash,
		Size:      int64(len(data)),
		MIMEType:  http.DetectContentType(sniff(data)),
		Path:      filepath.ToSlash(filepath.Join(objectsDir, hash)),
		CreatedAt: time.Now().UTC(),
	}

	metaData, err := json.Marshal(newAssetMeta(asset))
	if err != nil {
		return domain.Asset{}, fmt.Errorf("filestore: encode metadata: %w", err)
	}
	if err := s.writeFileAtomic(s.metaPath(hash), metaData); err != nil {
		return domain.Asset{}, err
	}

	refData, err := json.Marshal(idRef{SHA256: hash})
	if err != nil {
		return domain.Asset{}, fmt.Errorf("filestore: encode id reference: %w", err)
	}
	if err := s.writeFileAtomic(s.byIDPath(asset.ID), refData); err != nil {
		// Roll back the metadata so a later Put can retry cleanly. The object is
		// content-addressed and harmless to leave behind.
		_ = os.Remove(s.metaPath(hash))
		return domain.Asset{}, err
	}

	return asset, nil
}

// Open returns a reader over the asset's stored bytes. It returns
// ports.ErrNotFound when the ID is unknown.
func (s *Store) Open(ctx context.Context, id domain.ID) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	hash, err := s.resolveID(id)
	if err != nil {
		return nil, err
	}

	f, err := os.Open(s.objectPath(hash))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ports.ErrNotFound
		}
		return nil, fmt.Errorf("filestore: open object: %w", err)
	}
	return f, nil
}

// Delete removes an asset's object, metadata, and ID lookup. It returns
// ports.ErrNotFound when the ID is unknown.
func (s *Store) Delete(ctx context.Context, id domain.ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	hash, err := s.resolveID(id)
	if err != nil {
		return err
	}

	var errs []error
	for _, path := range []string{s.objectPath(hash), s.metaPath(hash), s.byIDPath(id)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("filestore: delete asset %s: %w", id, errors.Join(errs...))
	}
	return nil
}

// assetMeta is the JSON representation of an asset in the metadata sidecar.
type assetMeta struct {
	ID        domain.ID `json:"id"`
	SHA256    string    `json:"sha256"`
	Size      int64     `json:"size"`
	MIMEType  string    `json:"mime_type"`
	Path      string    `json:"path"`
	CreatedAt time.Time `json:"created_at"`
}

func newAssetMeta(a domain.Asset) assetMeta {
	return assetMeta{
		ID:        a.ID,
		SHA256:    a.SHA256,
		Size:      a.Size,
		MIMEType:  a.MIMEType,
		Path:      a.Path,
		CreatedAt: a.CreatedAt,
	}
}

func (m assetMeta) asset() domain.Asset {
	return domain.Asset{
		ID:        m.ID,
		SHA256:    m.SHA256,
		Size:      m.Size,
		MIMEType:  m.MIMEType,
		Path:      m.Path,
		CreatedAt: m.CreatedAt,
	}
}

// idRef is the JSON representation of an ID-to-hash lookup sidecar.
type idRef struct {
	SHA256 string `json:"sha256"`
}

// loadMeta reads the metadata sidecar for hash. It reports found=false when the
// sidecar is missing, unreadable, or does not describe this hash; such
// metadata is treated as absent so a later Put can heal it.
func (s *Store) loadMeta(hash string) (domain.Asset, bool, error) {
	data, err := os.ReadFile(s.metaPath(hash))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return domain.Asset{}, false, nil
		}
		return domain.Asset{}, false, fmt.Errorf("filestore: read metadata: %w", err)
	}

	var meta assetMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return domain.Asset{}, false, nil
	}
	if meta.ID == "" || meta.SHA256 != hash {
		return domain.Asset{}, false, nil
	}
	return meta.asset(), true, nil
}

// resolveID maps an asset ID to its content hash via the by_id sidecar.
func (s *Store) resolveID(id domain.ID) (string, error) {
	if !safeID(id) {
		return "", ports.ErrNotFound
	}

	data, err := os.ReadFile(s.byIDPath(id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ports.ErrNotFound
		}
		return "", fmt.Errorf("filestore: read id reference: %w", err)
	}

	var ref idRef
	if err := json.Unmarshal(data, &ref); err != nil {
		return "", fmt.Errorf("filestore: decode id reference %s: %w", id, err)
	}
	if ref.SHA256 == "" {
		return "", fmt.Errorf("filestore: id reference %s has no sha256", id)
	}
	return ref.SHA256, nil
}

// safeID reports whether id can be used as a single path element. It rejects
// empty identifiers, dot paths, and anything containing a path separator to
// prevent escaping the store root.
func safeID(id domain.ID) bool {
	name := string(id)
	switch name {
	case "", ".", "..":
		return false
	}
	return !strings.ContainsAny(name, `/\`)
}

func (s *Store) objectPath(hash string) string {
	return filepath.Join(s.root, objectsDir, hash)
}

func (s *Store) metaPath(hash string) string {
	return filepath.Join(s.root, metaDir, hash+".json")
}

func (s *Store) byIDPath(id domain.ID) string {
	return filepath.Join(s.root, byIDDir, string(id)+".json")
}

// writeFileAtomic writes data to dst via a temporary file in <root>/tmp,
// syncing before the rename that publishes it.
func (s *Store) writeFileAtomic(dst string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Join(s.root, tmpDir), "write-*")
	if err != nil {
		return fmt.Errorf("filestore: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	// No-op once the rename below has moved the file.
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("filestore: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("filestore: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("filestore: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return fmt.Errorf("filestore: rename temp file: %w", err)
	}
	return nil
}

// sniff returns at most the first sniffLen bytes of data.
func sniff(data []byte) []byte {
	if len(data) > sniffLen {
		return data[:sniffLen]
	}
	return data
}
