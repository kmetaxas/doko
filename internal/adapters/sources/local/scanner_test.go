package local

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// writeFile creates dir/rel with the given content and returns its absolute
// path.
func writeFile(t *testing.T, dir, rel, content string) string {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

// scanSource scans the source rooted at path with the given patterns.
func scanSource(t *testing.T, path string, patterns domain.IncludeExclude) []scannedFile {
	t.Helper()
	candidates, err := New().Scan(context.Background(), domain.Source{
		Name:     "test",
		Kind:     domain.SourceLocal,
		Path:     path,
		Patterns: patterns,
	})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if candidates == nil {
		t.Fatal("Scan returned nil candidates, want empty slice")
	}
	out := make([]scannedFile, len(candidates))
	for i, c := range candidates {
		out[i] = scannedFile{Path: c.Path, Size: c.Size}
	}
	return out
}

// scannedFile mirrors the parts of ports.Candidate assertions care about, so
// failures print compactly.
type scannedFile struct {
	Path string
	Size int64
}

func pathsOf(candidates []scannedFile) []string {
	paths := make([]string, len(candidates))
	for i, c := range candidates {
		paths[i] = c.Path
	}
	return paths
}

func TestScanRecursiveCollectsNestedFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "top.pdf", "a")
	writeFile(t, root, "sub/nested.pdf", "bb")
	writeFile(t, root, "sub/deeper/deepest.pdf", "ccc")

	got := scanSource(t, root, domain.IncludeExclude{Recursive: true})

	want := []string{"sub/deeper/deepest.pdf", "sub/nested.pdf", "top.pdf"}
	if diff := pathsOf(got); !reflect.DeepEqual(diff, want) {
		t.Fatalf("paths = %v, want %v", diff, want)
	}
	if got[2].Size != 1 {
		t.Errorf("top.pdf size = %d, want 1", got[2].Size)
	}
}

func TestScanNonRecursiveCollectsOnlyTopLevel(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "top.txt", "a")
	writeFile(t, root, "sub/nested.txt", "bb")

	got := scanSource(t, root, domain.IncludeExclude{Recursive: false})

	want := []string{"top.txt"}
	if diff := pathsOf(got); !reflect.DeepEqual(diff, want) {
		t.Fatalf("paths = %v, want %v", diff, want)
	}
}

func TestScanIncludePatternFilters(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "keep.pdf", "a")
	writeFile(t, root, "drop.txt", "b")
	writeFile(t, root, "sub/keep-too.pdf", "c")

	got := scanSource(t, root, domain.IncludeExclude{
		Include:   []string{"*.pdf"},
		Recursive: true,
	})

	want := []string{"keep.pdf", filepath.Join("sub", "keep-too.pdf")}
	if diff := pathsOf(got); !reflect.DeepEqual(diff, want) {
		t.Fatalf("paths = %v, want %v", diff, want)
	}
}

func TestScanIncludePatternMatchesRelativePath(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "incoming/scan.pdf", "a")
	writeFile(t, root, "other/scan.pdf", "b")

	got := scanSource(t, root, domain.IncludeExclude{
		Include:   []string{"incoming/*"},
		Recursive: true,
	})

	want := []string{"incoming/scan.pdf"}
	if diff := pathsOf(got); !reflect.DeepEqual(diff, want) {
		t.Fatalf("paths = %v, want %v", diff, want)
	}
}

func TestScanExcludeOverridesInclude(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "keep.pdf", "a")
	writeFile(t, root, "draft.pdf", "b")
	writeFile(t, root, "skip.tmp", "c")

	got := scanSource(t, root, domain.IncludeExclude{
		Include:   []string{"*.pdf"},
		Exclude:   []string{"draft.*"},
		Recursive: true,
	})

	want := []string{"keep.pdf"}
	if diff := pathsOf(got); !reflect.DeepEqual(diff, want) {
		t.Fatalf("paths = %v, want %v", diff, want)
	}
}

func TestScanExcludeWinsWithoutInclude(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.pdf", "a")
	writeFile(t, root, "b.tmp", "b")

	got := scanSource(t, root, domain.IncludeExclude{Exclude: []string{"*.tmp"}})

	want := []string{"a.pdf"}
	if diff := pathsOf(got); !reflect.DeepEqual(diff, want) {
		t.Fatalf("paths = %v, want %v", diff, want)
	}
}

func TestScanSkipsHiddenFilesAndDirectories(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "visible.txt", "a")
	writeFile(t, root, ".hidden.txt", "b")
	writeFile(t, root, ".git/config", "c")
	writeFile(t, root, "sub/also-visible.txt", "d")
	writeFile(t, root, "sub/.hidden-nested.txt", "e")

	got := scanSource(t, root, domain.IncludeExclude{Recursive: true})

	want := []string{filepath.Join("sub", "also-visible.txt"), "visible.txt"}
	if diff := pathsOf(got); !reflect.DeepEqual(diff, want) {
		t.Fatalf("paths = %v, want %v", diff, want)
	}
}

func TestScanSkipsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks are not reliably available on Windows")
	}
	root := t.TempDir()
	target := writeFile(t, root, "real.txt", "a")

	fileLink := filepath.Join(root, "link.txt")
	if err := os.Symlink(target, fileLink); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	// A symlink to a directory outside the source root must not be followed.
	outside := t.TempDir()
	writeFile(t, outside, "outside.txt", "b")
	dirLink := filepath.Join(root, "linkdir")
	if err := os.Symlink(outside, dirLink); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	// A symlink to a file inside the root must not be reported either.
	innerDir := filepath.Join(root, "sub")
	writeFile(t, root, "sub/real2.txt", "c")
	if err := os.Symlink(filepath.Join(innerDir, "real2.txt"), filepath.Join(innerDir, "link2.txt")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	got := scanSource(t, root, domain.IncludeExclude{Recursive: true})

	want := []string{"real.txt", filepath.Join("sub", "real2.txt")}
	if diff := pathsOf(got); !reflect.DeepEqual(diff, want) {
		t.Fatalf("paths = %v, want %v", diff, want)
	}
}

func TestScanPathsAreRelativeToSourceRoot(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "one/two/three.txt", "abc")

	candidates, err := New().Scan(context.Background(), domain.Source{
		Name:     "test",
		Path:     root,
		Patterns: domain.IncludeExclude{Recursive: true},
	})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("len(candidates) = %d, want 1", len(candidates))
	}
	want := filepath.Join("one", "two", "three.txt")
	if candidates[0].Path != want {
		t.Errorf("Path = %q, want %q", candidates[0].Path, want)
	}
	if filepath.IsAbs(candidates[0].Path) {
		t.Errorf("Path is absolute: %q", candidates[0].Path)
	}
	if candidates[0].Size != 3 {
		t.Errorf("Size = %d, want 3", candidates[0].Size)
	}
	if candidates[0].ModTime.IsZero() {
		t.Error("ModTime is zero")
	}
}

func TestScanNonexistentPathReturnsError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")

	_, err := New().Scan(context.Background(), domain.Source{
		Name: "test",
		Path: missing,
	})
	if err == nil {
		t.Fatal("Scan: got nil error, want error for missing path")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("error = %v, want it to mention a missing path", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("error = %v, want it to wrap os.ErrNotExist", err)
	}
}

func TestScanFileInsteadOfDirectoryReturnsError(t *testing.T) {
	root := t.TempDir()
	file := writeFile(t, root, "plain.txt", "a")

	_, err := New().Scan(context.Background(), domain.Source{Name: "test", Path: file})
	if err == nil {
		t.Fatal("Scan: got nil error, want error for non-directory path")
	}
	if !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("error = %v, want it to mention a non-directory path", err)
	}
}

func TestScanEmptyPathReturnsError(t *testing.T) {
	_, err := New().Scan(context.Background(), domain.Source{Name: "test"})
	if err == nil {
		t.Fatal("Scan: got nil error, want error for empty path")
	}
}

func TestScanEmptyDirectoryReturnsEmptySlice(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "only.txt", "a")

	candidates, err := New().Scan(context.Background(), domain.Source{
		Path:     root,
		Patterns: domain.IncludeExclude{Include: []string{"*.pdf"}},
	})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if candidates == nil {
		t.Fatal("candidates is nil, want empty non-nil slice")
	}
	if len(candidates) != 0 {
		t.Fatalf("len(candidates) = %d, want 0", len(candidates))
	}
}

func TestScanIsDeterministicallyOrdered(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"zeta.txt", "alpha.txt", "mike.txt", "bravo.txt"} {
		writeFile(t, root, name, name)
	}

	first := pathsOf(scanSource(t, root, domain.IncludeExclude{}))
	want := []string{"alpha.txt", "bravo.txt", "mike.txt", "zeta.txt"}
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("paths = %v, want %v", first, want)
	}

	for i := 0; i < 5; i++ {
		if got := pathsOf(scanSource(t, root, domain.IncludeExclude{})); !reflect.DeepEqual(got, first) {
			t.Fatalf("run %d paths = %v, want %v", i, got, first)
		}
	}
}

func TestScanInvalidPatternReturnsError(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "a")

	_, err := New().Scan(context.Background(), domain.Source{
		Path:     root,
		Patterns: domain.IncludeExclude{Include: []string{"["}},
	})
	if err == nil {
		t.Fatal("Scan: got nil error, want error for malformed pattern")
	}
	if !strings.Contains(err.Error(), "invalid include pattern") {
		t.Errorf("error = %v, want it to mention an invalid include pattern", err)
	}
}

func TestScanHonorsCanceledContext(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", "a")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := New().Scan(ctx, domain.Source{Path: root})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Scan error = %v, want context.Canceled", err)
	}
}

func TestOpenReturnsCandidateBytes(t *testing.T) {
	root := t.TempDir()
	const content = "hello doko\nsecond line\n"
	writeFile(t, root, "sub/doc.txt", content)

	src := domain.Source{
		Name:     "test",
		Path:     root,
		Patterns: domain.IncludeExclude{Recursive: true},
	}
	candidates, err := New().Scan(context.Background(), src)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("len(candidates) = %d, want 1", len(candidates))
	}

	reader, err := New().Open(context.Background(), src, candidates[0].Path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer reader.Close()

	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(got) != content {
		t.Errorf("contents = %q, want %q", got, content)
	}
}

func TestOpenNonexistentReturnsNotFound(t *testing.T) {
	root := t.TempDir()

	_, err := New().Open(context.Background(), domain.Source{Name: "test", Path: root}, "missing.txt")
	if err == nil {
		t.Fatal("Open: got nil error, want error for a missing candidate")
	}
	if !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("error = %v, want it to wrap ports.ErrNotFound", err)
	}
}

func TestOpenRejectsEscapingPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", root, err)
	}
	writeFile(t, root, "inside.txt", "inside")
	outside := filepath.Join(filepath.Dir(root), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o644); err != nil {
		t.Fatalf("write %s: %v", outside, err)
	}

	src := domain.Source{Name: "test", Path: root}
	for _, relPath := range []string{
		"../outside.txt",
		filepath.Join("sub", "..", "..", "outside.txt"),
		outside,
	} {
		reader, err := New().Open(context.Background(), src, relPath)
		if err == nil {
			reader.Close()
			t.Errorf("Open(%q): got nil error, want escape error", relPath)
			continue
		}
		if !errors.Is(err, ErrPathEscapesSource) {
			t.Errorf("Open(%q) error = %v, want it to wrap ErrPathEscapesSource", relPath, err)
		}
	}

	reader, err := New().Open(context.Background(), src, "inside.txt")
	if err != nil {
		t.Fatalf("Open(%q): %v", "inside.txt", err)
	}
	reader.Close()
}

func TestOpenEmptyCandidatePathReturnsError(t *testing.T) {
	root := t.TempDir()

	_, err := New().Open(context.Background(), domain.Source{Name: "test", Path: root}, "")
	if err == nil {
		t.Fatal("Open: got nil error, want error for an empty candidate path")
	}
}

func TestArchiveMovesToProcessed(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.pdf", "hello")
	src := domain.Source{Name: "scanner", Path: dir, Patterns: domain.IncludeExclude{Include: []string{"*.pdf"}}}
	s := New()

	candidates, err := s.Scan(context.Background(), src)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("candidates = %d, want 1", len(candidates))
	}

	if err := s.Archive(context.Background(), src, candidates[0].Path); err != nil {
		t.Fatalf("archive: %v", err)
	}

	// The file moved into the hidden .processed dir...
	if _, err := os.Stat(filepath.Join(dir, ".processed", "a.pdf")); err != nil {
		t.Fatalf("archived file not present: %v", err)
	}

	// ...and is no longer scanned.
	candidates, err = s.Scan(context.Background(), src)
	if err != nil {
		t.Fatalf("scan after archive: %v", err)
	}
	if len(candidates) != 0 {
		t.Fatalf("candidates after archive = %d, want 0", len(candidates))
	}
}

func TestArchiveRejectsEscapingPath(t *testing.T) {
	dir := t.TempDir()
	src := domain.Source{Name: "scanner", Path: dir}
	s := New()
	if err := s.Archive(context.Background(), src, "../outside.pdf"); err == nil {
		t.Fatal("expected error archiving an escaping path")
	}
}

func TestPruneProcessedRemovesOldFiles(t *testing.T) {
	dir := t.TempDir()
	src := domain.Source{Name: "scanner", Path: dir}
	s := New()

	oldPath := writeFile(t, dir, ".processed/old.pdf", "old")
	newPath := writeFile(t, dir, ".processed/new.pdf", "new")

	old := time.Now().Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(oldPath, old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	before := time.Now().Add(-5 * 24 * time.Hour)
	removed, err := s.PruneProcessed(context.Background(), src, before)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("old file should be gone: %v", err)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("new file should remain: %v", err)
	}
}

func TestPruneProcessedMissingDir(t *testing.T) {
	s := New()
	removed, err := s.PruneProcessed(context.Background(), domain.Source{Name: "x", Path: t.TempDir()}, time.Now())
	if err != nil {
		t.Fatalf("prune missing dir: %v", err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}
}
