package filer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// destFixture is a local destination over a temp directory.
func destFixture(t *testing.T) (domain.Destination, *LocalDestination, string) {
	t.Helper()
	root := t.TempDir()
	return domain.Destination{
		ID:      "test-local",
		Kind:    domain.DestinationLocalFS,
		Locator: map[string]string{"root": root},
	}, NewLocalDestination(), root
}

// opFixture builds a filing operation with real bytes on disk semantics.
func opFixture(t *testing.T, content, relPath string) domain.FilingOperation {
	t.Helper()
	return domain.FilingOperation{
		ID:            domain.NewID(),
		DocumentID:    domain.NewID(),
		RevisionID:    domain.NewID(),
		AssetID:       domain.NewID(),
		SHA256:        sha256Hex(t, content),
		Size:          int64(len(content)),
		DestinationID: "test-local",
		RelPath:       relPath,
		State:         domain.FilingStaged,
	}
}

// sha256Hex computes the hex sha256 of a string, mirroring how
// fileMatchesChecksum hashes files.
func sha256Hex(t *testing.T, content string) string {
	t.Helper()
	h := sha256.New()
	h.Write([]byte(content))
	return hex.EncodeToString(h.Sum(nil))
}

func TestLocalDestinationStageAndFinalize(t *testing.T) {
	dest, d, root := destFixture(t)
	op := opFixture(t, "document bytes", "company/acme/2026/invoice.pdf")

	stageRef, err := d.Stage(context.Background(), dest, op, bytes.NewReader([]byte("document bytes")))
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	if _, err := os.Stat(stageRef); err != nil {
		t.Fatalf("staged file missing: %v", err)
	}
	if filepath.Dir(stageRef) != filepath.Join(root, stagingDir) {
		t.Fatalf("stage location = %q, want inside %q", stageRef, stagingDir)
	}

	ref, err := d.Finalize(context.Background(), dest, op)
	if err != nil {
		t.Fatalf("Finalize: %v", err)
	}
	if ref != op.RelPath {
		t.Fatalf("ref = %q, want %q", ref, op.RelPath)
	}
	got, err := os.ReadFile(filepath.Join(root, "company", "acme", "2026", "invoice.pdf"))
	if err != nil || string(got) != "document bytes" {
		t.Fatalf("final file = %q, %v", got, err)
	}
	// Staging is cleaned up.
	if _, err := os.Stat(stageRef); !os.IsNotExist(err) {
		t.Fatal("staging file still present after finalize")
	}
}

func TestLocalDestinationStageIsIdempotent(t *testing.T) {
	dest, d, _ := destFixture(t)
	op := opFixture(t, "first", "a.pdf")

	if _, err := d.Stage(context.Background(), dest, op, bytes.NewReader([]byte("first"))); err != nil {
		t.Fatal(err)
	}
	// Re-staging the same operation overwrites its own staging.
	if _, err := d.Stage(context.Background(), dest, op, bytes.NewReader([]byte("second"))); err != nil {
		t.Fatal(err)
	}
	ref, err := d.Finalize(context.Background(), dest, op)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.Open(context.Background(), dest, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	b, _ := io.ReadAll(got)
	if string(b) != "second" {
		t.Fatalf("content = %q, want the latest staging", b)
	}
}

func TestLocalDestinationFinalizeConflictDoesNotOverwrite(t *testing.T) {
	dest, d, root := destFixture(t)
	op := opFixture(t, "mine", "a.pdf")

	// A foreign file occupies the destination path.
	foreign := filepath.Join(root, "a.pdf")
	if err := os.WriteFile(foreign, []byte("foreign"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Stage(context.Background(), dest, op, bytes.NewReader([]byte("mine"))); err != nil {
		t.Fatal(err)
	}
	_, err := d.Finalize(context.Background(), dest, op)
	if !errors.Is(err, ports.ErrAlreadyExists) {
		t.Fatalf("Finalize error = %v, want ErrAlreadyExists", err)
	}
	got, _ := os.ReadFile(foreign)
	if string(got) != "foreign" {
		t.Fatal("foreign file was overwritten")
	}
}

func TestLocalDestinationFinalizeRecoversLostResponse(t *testing.T) {
	dest, d, root := destFixture(t)
	op := opFixture(t, "recoverable", "a.pdf")

	// The finalize of a previous attempt succeeded, but its response (and
	// the commit) never happened: the destination already holds exactly
	// this operation's bytes.
	if err := os.MkdirAll(filepath.Join(root, stagingDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.pdf"), []byte("recoverable"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Stage(context.Background(), dest, op, bytes.NewReader([]byte("recoverable"))); err != nil {
		t.Fatal(err)
	}
	ref, err := d.Finalize(context.Background(), dest, op)
	if err != nil {
		t.Fatalf("Finalize on own bytes should be idempotent: %v", err)
	}
	if ref != "a.pdf" {
		t.Fatalf("ref = %q", ref)
	}
	got, _ := os.ReadFile(filepath.Join(root, "a.pdf"))
	if string(got) != "recoverable" {
		t.Fatal("final bytes changed during recovery")
	}
}

func TestLocalDestinationOpenAndStat(t *testing.T) {
	dest, d, root := destFixture(t)
	op := opFixture(t, "bytes", "a/b.pdf")
	if _, err := d.Stage(context.Background(), dest, op, bytes.NewReader([]byte("bytes"))); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Finalize(context.Background(), dest, op); err != nil {
		t.Fatal(err)
	}

	rc, err := d.Open(context.Background(), dest, "a/b.pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	b, _ := io.ReadAll(rc)
	if string(b) != "bytes" {
		t.Fatalf("content = %q", b)
	}

	stat, err := d.Stat(context.Background(), dest, "a/b.pdf")
	if err != nil || stat.Size != int64(len("bytes")) {
		t.Fatalf("stat = %+v, %v", stat, err)
	}
	if _, err := d.Stat(context.Background(), dest, "missing.pdf"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("missing stat = %v, want ErrNotFound", err)
	}
	if _, err := d.Open(context.Background(), dest, "../escape.pdf"); err == nil {
		t.Fatal("expected error for escaping reference")
	}

	// Symlinks are never served.
	link := filepath.Join(root, "link.pdf")
	if err := os.Symlink("/etc/passwd", link); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Open(context.Background(), dest, "link.pdf"); err == nil {
		t.Fatal("expected error opening a symlink")
	}
}
