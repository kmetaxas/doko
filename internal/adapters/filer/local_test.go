package filer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kmetaxas/doko/internal/ports"
)

func TestPublishWritesFile(t *testing.T) {
	root := t.TempDir()
	f := New()

	dest, err := f.Publish(context.Background(), strings.NewReader("hello"), root, "a/b/doc.pdf")
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if dest != filepath.Join(root, "a/b/doc.pdf") {
		t.Fatalf("dest = %q", dest)
	}
	b, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "hello" {
		t.Fatalf("content = %q", b)
	}
}

func TestPublishRefusesOverwrite(t *testing.T) {
	root := t.TempDir()
	f := New()
	if _, err := f.Publish(context.Background(), strings.NewReader("first"), root, "doc.pdf"); err != nil {
		t.Fatal(err)
	}

	_, err := f.Publish(context.Background(), strings.NewReader("second"), root, "doc.pdf")
	if !errors.Is(err, ports.ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists, got %v", err)
	}
}

func TestPublishRejectsPathEscape(t *testing.T) {
	root := t.TempDir()
	f := New()

	for _, rel := range []string{"../escape.pdf", "a/../../escape.pdf", "/etc/passwd"} {
		if _, err := f.Publish(context.Background(), strings.NewReader("x"), root, rel); err == nil {
			t.Errorf("expected error for relPath %q", rel)
		}
	}
}

func TestConfined(t *testing.T) {
	if !confined("/root", "/root/a/b") {
		t.Error("expected confined true")
	}
	if confined("/root", "/root2/x") {
		t.Error("expected confined false (prefix not boundary)")
	}
	if confined("/root", "/etc/passwd") {
		t.Error("expected confined false")
	}
}

func TestPublishEmptyContent(t *testing.T) {
	root := t.TempDir()
	f := New()
	if _, err := f.Publish(context.Background(), bytes.NewReader(nil), root, "empty.pdf"); err != nil {
		t.Fatalf("Publish: %v", err)
	}
}

func TestLinkCreatesSymlinkToTarget(t *testing.T) {
	primary := t.TempDir()
	category := t.TempDir()
	f := New()

	target, err := f.Publish(context.Background(), strings.NewReader("hello"), primary, "person/acme/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}

	link, err := f.Link(context.Background(), target, category, "cars/2025/doc.pdf")
	if err != nil {
		t.Fatalf("Link: %v", err)
	}
	if link != filepath.Join(category, "cars/2025/doc.pdf") {
		t.Fatalf("link = %q", link)
	}

	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	if resolved != target {
		t.Fatalf("symlink resolves to %q, want %q", resolved, target)
	}
}

func TestLinkRefusesOverwrite(t *testing.T) {
	root := t.TempDir()
	f := New()

	target, err := f.Publish(context.Background(), strings.NewReader("x"), root, "primary/doc.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Link(context.Background(), target, root, "link/doc.pdf"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Link(context.Background(), target, root, "link/doc.pdf"); !errors.Is(err, ports.ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists, got %v", err)
	}
}

func TestLinkRejectsPathEscape(t *testing.T) {
	root := t.TempDir()
	f := New()
	for _, rel := range []string{"../escape.pdf", "a/../../escape.pdf", "/etc/passwd"} {
		if _, err := f.Link(context.Background(), "/some/target", root, rel); err == nil {
			t.Errorf("expected error for relPath %q", rel)
		}
	}
}

func TestInspectReportsAbsentsSymlinksAndFiles(t *testing.T) {
	root := t.TempDir()
	f := New()
	ctx := context.Background()

	info, err := f.Inspect(ctx, root, "missing/doc.pdf")
	if err != nil {
		t.Fatalf("Inspect missing: %v", err)
	}
	if info.Kind != ports.EntryAbsent {
		t.Fatalf("kind = %q, want absent", info.Kind)
	}

	if _, err := f.Publish(ctx, strings.NewReader("hello"), root, "a/doc.pdf"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Link(ctx, filepath.Join(root, "a/doc.pdf"), root, "a/link.pdf"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "a/dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	info, err = f.Inspect(ctx, root, "a/doc.pdf")
	if err != nil || info.Kind != ports.EntryFile || info.Size != 5 {
		t.Fatalf("file info = %+v, %v", info, err)
	}
	info, err = f.Inspect(ctx, root, "a/link.pdf")
	if err != nil || info.Kind != ports.EntrySymlink || info.Target != "doc.pdf" {
		t.Fatalf("link info = %+v, %v", info, err)
	}
	info, err = f.Inspect(ctx, root, "a/dir")
	if err != nil || info.Kind != ports.EntryDir {
		t.Fatalf("dir info = %+v, %v", info, err)
	}

	// Path escapes are rejected.
	if _, err := f.Inspect(ctx, root, "../escape"); err == nil {
		t.Fatal("expected escape rejection")
	}
}

func TestOpenRejectsSymlinksAndMissing(t *testing.T) {
	root := t.TempDir()
	f := New()
	ctx := context.Background()

	if _, err := f.Publish(ctx, strings.NewReader("hello"), root, "doc.pdf"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Link(ctx, filepath.Join(root, "doc.pdf"), root, "link.pdf"); err != nil {
		t.Fatal(err)
	}

	rc, err := f.Open(ctx, root, "doc.pdf")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "hello" {
		t.Fatalf("content = %q", b)
	}

	if _, err := f.Open(ctx, root, "link.pdf"); err == nil {
		t.Fatal("expected symlink rejection")
	}
	if _, err := f.Open(ctx, root, "missing.pdf"); err == nil {
		t.Fatal("expected missing rejection")
	}
}

func TestRemoveRefusesDirectoriesAndMissing(t *testing.T) {
	root := t.TempDir()
	f := New()
	ctx := context.Background()

	if _, err := f.Publish(ctx, strings.NewReader("hello"), root, "doc.pdf"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Link(ctx, filepath.Join(root, "doc.pdf"), root, "link.pdf"); err != nil {
		t.Fatal(err)
	}

	if err := f.Remove(ctx, root, "link.pdf"); err != nil {
		t.Fatalf("Remove link: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "link.pdf")); !os.IsNotExist(err) {
		t.Fatalf("link still exists: %v", err)
	}

	if err := f.Remove(ctx, root, "doc.pdf"); err != nil {
		t.Fatalf("Remove file: %v", err)
	}

	if err := f.Remove(ctx, root, "doc.pdf"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("Remove missing = %v, want ErrNotFound", err)
	}

	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.Remove(ctx, root, "dir"); err == nil {
		t.Fatal("expected directory refusal")
	}

	if err := f.Remove(ctx, root, "../escape"); err == nil {
		t.Fatal("expected escape rejection")
	}
}
