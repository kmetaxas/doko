package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"

	"github.com/kmetaxas/doko/internal/ports"
)

// fakeFiler records the publish call and models a tiny filesystem: files
// and symlinks created under (root, rel) keys can be inspected, opened and
// removed.
type fakeFiler struct {
	lastRel        string
	lastRoot       string
	content        []byte
	lastLinkRel    string
	lastLinkRoot   string
	lastLinkTarget string

	tree map[string]*fakeNode
}

// fakeNode is one in-memory filesystem entry.
type fakeNode struct {
	kind    ports.EntryKind
	target  string // symlink target (as stored)
	content []byte // file content
}

func newFakeFiler() *fakeFiler {
	return &fakeFiler{tree: map[string]*fakeNode{}}
}

func nodeKey(destRoot, relPath string) string {
	return destRoot + "\x00" + relPath
}

func (f *fakeFiler) Publish(ctx context.Context, src io.Reader, destRoot, relPath string) (string, error) {
	b, err := io.ReadAll(src)
	if err != nil {
		return "", err
	}
	key := nodeKey(destRoot, relPath)
	if _, exists := f.tree[key]; exists {
		return "", fmt.Errorf("filer: %w: %s", ports.ErrAlreadyExists, key)
	}
	f.content = b
	f.lastRel = relPath
	f.lastRoot = destRoot
	f.tree[key] = &fakeNode{kind: ports.EntryFile, content: b}
	return filepath.Join(destRoot, relPath), nil
}

func (f *fakeFiler) Link(ctx context.Context, target, destRoot, relPath string) (string, error) {
	key := nodeKey(destRoot, relPath)
	if _, exists := f.tree[key]; exists {
		return "", fmt.Errorf("filer: %w: %s", ports.ErrAlreadyExists, key)
	}
	f.lastLinkTarget = target
	f.lastLinkRel = relPath
	f.lastLinkRoot = destRoot
	f.tree[key] = &fakeNode{kind: ports.EntrySymlink, target: target}
	return filepath.Join(destRoot, relPath), nil
}

func (f *fakeFiler) Open(ctx context.Context, destRoot, relPath string) (io.ReadCloser, error) {
	node, ok := f.tree[nodeKey(destRoot, relPath)]
	if !ok {
		return nil, fmt.Errorf("filer: %w: %s", ports.ErrNotFound, relPath)
	}
	if node.kind != ports.EntryFile {
		return nil, fmt.Errorf("filer: not a regular file: %s", relPath)
	}
	return io.NopCloser(bytes.NewReader(node.content)), nil
}

func (f *fakeFiler) Inspect(ctx context.Context, destRoot, relPath string) (ports.EntryInfo, error) {
	node, ok := f.tree[nodeKey(destRoot, relPath)]
	if !ok {
		return ports.EntryInfo{Kind: ports.EntryAbsent}, nil
	}
	info := ports.EntryInfo{Kind: node.kind, Target: node.target}
	if node.kind == ports.EntryFile {
		info.Size = int64(len(node.content))
	}
	return info, nil
}

func (f *fakeFiler) Remove(ctx context.Context, destRoot, relPath string) error {
	key := nodeKey(destRoot, relPath)
	node, ok := f.tree[key]
	if !ok {
		return fmt.Errorf("filer: %w: %s", ports.ErrNotFound, key)
	}
	if node.kind == ports.EntryDir {
		return fmt.Errorf("filer: refusing to remove directory: %s", key)
	}
	delete(f.tree, key)
	return nil
}

// byteReader is a minimal io.Reader over a string, for the fake asset store.
type byteReader struct {
	data string
	off  int
}

func (r *byteReader) Read(p []byte) (int, error) {
	if r.off >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.off:])
	r.off += n
	return n, nil
}
