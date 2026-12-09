package filer

import (
	"bytes"
	"context"
	"errors"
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
