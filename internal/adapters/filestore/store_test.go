package filestore_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kmetaxas/doko/internal/adapters/filestore"
	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

func newTestStore(t *testing.T) (*filestore.Store, string) {
	t.Helper()

	root := t.TempDir()
	store, err := filestore.New(root)
	if err != nil {
		t.Fatalf("New(%q): %v", root, err)
	}
	return store, root
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func countEntries(t *testing.T, dir string) int {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", dir, err)
	}
	return len(entries)
}

func TestNewRejectsEmptyRoot(t *testing.T) {
	for _, root := range []string{"", "   "} {
		if _, err := filestore.New(root); err == nil {
			t.Fatalf("New(%q) = nil error, want error", root)
		}
	}
}

func TestPutDeduplicates(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()
	data := []byte("doko doko doko")

	first, err := store.Put(ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("first Put: %v", err)
	}
	second, err := store.Put(ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("second Put: %v", err)
	}

	if first.ID == "" {
		t.Fatal("first Put returned empty ID")
	}
	if first.ID != second.ID {
		t.Fatalf("dedup failed: IDs %q and %q differ", first.ID, second.ID)
	}
	if want := sha256Hex(data); first.SHA256 != want {
		t.Fatalf("SHA256 = %q, want %q", first.SHA256, want)
	}
	if first.Size != int64(len(data)) {
		t.Fatalf("Size = %d, want %d", first.Size, len(data))
	}
	if want := filepath.ToSlash(filepath.Join("objects", first.SHA256)); first.Path != want {
		t.Fatalf("Path = %q, want %q", first.Path, want)
	}
	if first.CreatedAt.IsZero() {
		t.Fatal("CreatedAt is zero")
	}

	if got := countEntries(t, filepath.Join(root, "objects")); got != 1 {
		t.Fatalf("objects dir has %d entries, want 1", got)
	}
	if got := countEntries(t, filepath.Join(root, "meta")); got != 1 {
		t.Fatalf("meta dir has %d entries, want 1", got)
	}
	if got := countEntries(t, filepath.Join(root, "by_id")); got != 1 {
		t.Fatalf("by_id dir has %d entries, want 1", got)
	}
}

func TestPutDifferentContent(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()

	first, err := store.Put(ctx, bytes.NewReader([]byte("alpha")))
	if err != nil {
		t.Fatalf("first Put: %v", err)
	}
	second, err := store.Put(ctx, bytes.NewReader([]byte("beta")))
	if err != nil {
		t.Fatalf("second Put: %v", err)
	}

	if first.ID == second.ID {
		t.Fatalf("different content returned same ID %q", first.ID)
	}
	if first.SHA256 == second.SHA256 {
		t.Fatalf("different content returned same hash %q", first.SHA256)
	}
	if got := countEntries(t, filepath.Join(root, "objects")); got != 2 {
		t.Fatalf("objects dir has %d entries, want 2", got)
	}
	if got := countEntries(t, filepath.Join(root, "by_id")); got != 2 {
		t.Fatalf("by_id dir has %d entries, want 2", got)
	}
}

func TestOpenRoundTrip(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	data := make([]byte, 0, 1024)
	for i := 0; i < 4; i++ {
		for b := 0; b < 256; b++ {
			data = append(data, byte(b))
		}
	}

	asset, err := store.Put(ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	rc, err := store.Open(ctx, asset.ID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := io.ReadAll(rc)
	if err != nil {
		rc.Close()
		t.Fatalf("ReadAll: %v", err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if !bytes.Equal(got, data) {
		t.Fatalf("round-tripped bytes differ: got %d bytes, want %d", len(got), len(data))
	}
}

func TestOpenUnknownID(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	ids := []domain.ID{
		domain.NewID(),
		"",
		"../../etc/passwd",
		`..\..\etc\passwd`,
	}
	for _, id := range ids {
		if _, err := store.Open(ctx, id); !errors.Is(err, ports.ErrNotFound) {
			t.Fatalf("Open(%q) error = %v, want ErrNotFound", id, err)
		}
	}
}

func TestDelete(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()

	asset, err := store.Put(ctx, bytes.NewReader([]byte("to be deleted")))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	if err := store.Delete(ctx, asset.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if _, err := store.Open(ctx, asset.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("Open after Delete error = %v, want ErrNotFound", err)
	}
	if got := countEntries(t, filepath.Join(root, "objects")); got != 0 {
		t.Fatalf("objects dir has %d entries after Delete, want 0", got)
	}
	if got := countEntries(t, filepath.Join(root, "meta")); got != 0 {
		t.Fatalf("meta dir has %d entries after Delete, want 0", got)
	}
	if got := countEntries(t, filepath.Join(root, "by_id")); got != 0 {
		t.Fatalf("by_id dir has %d entries after Delete, want 0", got)
	}

	if err := store.Delete(ctx, asset.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("second Delete error = %v, want ErrNotFound", err)
	}
}

func TestMIMETypeDetection(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	tests := []struct {
		name string
		data []byte
		want string
	}{
		{
			name: "pdf",
			data: []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n"),
			want: "application/pdf",
		},
		{
			name: "text",
			data: []byte("hello from doko\nthis is plain text\n"),
			want: "text/plain",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asset, err := store.Put(ctx, bytes.NewReader(tt.data))
			if err != nil {
				t.Fatalf("Put: %v", err)
			}
			if !strings.HasPrefix(asset.MIMEType, tt.want) {
				t.Fatalf("MIMEType = %q, want prefix %q", asset.MIMEType, tt.want)
			}
		})
	}
}

func TestCorruptMetadataDoesNotPanic(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()
	data := []byte("metadata corruption subject")

	asset, err := store.Put(ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	hash := sha256Hex(data)
	metaPath := filepath.Join(root, "meta", hash+".json")

	t.Run("corrupt metadata is healed by Put", func(t *testing.T) {
		if err := os.WriteFile(metaPath, []byte("{not json"), 0o600); err != nil {
			t.Fatalf("corrupt meta: %v", err)
		}

		healed, err := store.Put(ctx, bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Put with corrupt metadata: %v", err)
		}
		if healed.SHA256 != hash {
			t.Fatalf("healed SHA256 = %q, want %q", healed.SHA256, hash)
		}

		raw, err := os.ReadFile(metaPath)
		if err != nil {
			t.Fatalf("read healed meta: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("healed meta is not valid JSON: %v", err)
		}
		if got := decoded["sha256"]; got != hash {
			t.Fatalf("healed meta sha256 = %v, want %q", got, hash)
		}

		rc, err := store.Open(ctx, healed.ID)
		if err != nil {
			t.Fatalf("Open after healing: %v", err)
		}
		defer rc.Close()
	})

	t.Run("missing metadata is recreated by Put", func(t *testing.T) {
		if err := os.Remove(metaPath); err != nil {
			t.Fatalf("remove meta: %v", err)
		}

		recreated, err := store.Put(ctx, bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Put with missing metadata: %v", err)
		}
		if recreated.SHA256 != hash {
			t.Fatalf("recreated SHA256 = %q, want %q", recreated.SHA256, hash)
		}
		if _, err := os.Stat(metaPath); err != nil {
			t.Fatalf("metadata not recreated: %v", err)
		}
	})

	t.Run("corrupt id reference returns an error", func(t *testing.T) {
		idPath := filepath.Join(root, "by_id", string(asset.ID)+".json")
		if err := os.WriteFile(idPath, []byte("not json"), 0o600); err != nil {
			t.Fatalf("corrupt id reference: %v", err)
		}

		if _, err := store.Open(ctx, asset.ID); err == nil {
			t.Fatal("Open with corrupt id reference = nil error, want error")
		} else if errors.Is(err, ports.ErrNotFound) {
			// A wrapped decode error is expected; ErrNotFound would also be safe.
			t.Logf("Open with corrupt id reference returned ErrNotFound: %v", err)
		}
	})
}

func TestConcurrentPutDeduplicates(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()
	data := []byte("contended content")

	const goroutines = 16
	var wg sync.WaitGroup
	ids := make([]domain.ID, goroutines)
	errs := make([]error, goroutines)

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			asset, err := store.Put(ctx, bytes.NewReader(data))
			ids[i], errs[i] = asset.ID, err
		}(i)
	}
	wg.Wait()

	for i := 0; i < goroutines; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d Put: %v", i, errs[i])
		}
		if ids[i] != ids[0] {
			t.Fatalf("goroutine %d ID = %q, want %q", i, ids[i], ids[0])
		}
	}
	if got := countEntries(t, filepath.Join(root, "objects")); got != 1 {
		t.Fatalf("objects dir has %d entries, want 1", got)
	}
	if got := countEntries(t, filepath.Join(root, "by_id")); got != 1 {
		t.Fatalf("by_id dir has %d entries, want 1", got)
	}
}

func TestContextCancellation(t *testing.T) {
	store, _ := newTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := store.Put(ctx, bytes.NewReader([]byte("x"))); !errors.Is(err, context.Canceled) {
		t.Fatalf("Put error = %v, want context.Canceled", err)
	}
	if _, err := store.Open(ctx, domain.NewID()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Open error = %v, want context.Canceled", err)
	}
	if err := store.Delete(ctx, domain.NewID()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Delete error = %v, want context.Canceled", err)
	}
}

func TestPutEmptyStream(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	asset, err := store.Put(ctx, bytes.NewReader(nil))
	if err != nil {
		t.Fatalf("Put(empty): %v", err)
	}
	if asset.Size != 0 {
		t.Fatalf("Size = %d, want 0", asset.Size)
	}
	if asset.SHA256 != sha256Hex(nil) {
		t.Fatalf("SHA256 = %q, want %q", asset.SHA256, sha256Hex(nil))
	}

	rc, err := store.Open(ctx, asset.ID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rc.Close()

	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("read %d bytes, want 0", len(got))
	}
}
