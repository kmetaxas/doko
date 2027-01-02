// Package local implements the local-filesystem source connector.
//
// Scanning only reads directory metadata; it never opens, moves or deletes
// files. Scan walks the source root, applies the source's include/exclude
// patterns and returns the matching regular files as ports.Candidates. Open
// reads the bytes of one of those candidates for acquisition. Complete
// applies the source's completion policy after the acquisition is durably
// recorded: archived files move into a hidden processed directory, deletions
// remove the file, keep leaves it untouched.
package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// ErrPathEscapesSource reports a candidate path that would resolve outside the
// source root.
var ErrPathEscapesSource = errors.New("candidate path escapes source root")

// ErrCandidateChanged reports a candidate whose observed identity changed
// between acquisition and completion.
var ErrCandidateChanged = errors.New("candidate changed since acquisition")

// Connector is the local-filesystem source connector.
type Connector struct{}

// Compile-time assertions that Connector satisfies the connector port.
var (
	_ ports.Connector = (*Connector)(nil)
)

// processedDir is the default hidden subdirectory archived files are moved
// into. Scan skips hidden directories, so archived files are never re-scanned.
const processedDir = ".processed"

// New returns a local Connector.
func New() *Connector { return &Connector{} }

// Scan walks the local directory at src.Path and returns the regular files that
// match src.Patterns, sorted by path.
//
// Selection rules:
//
//   - Entries whose name starts with "." (hidden files and directories) are
//     skipped. A hidden directory is pruned, so its contents are never visited.
//   - Symbolic links are never followed and never returned. Both link files and
//     link directories are ignored.
//   - Only regular files are returned; device nodes, sockets and pipes are
//     skipped.
//   - When src.Patterns.Recursive is false, only entries directly inside the
//     source root are considered.
//
// Pattern semantics: a file is included when Include is empty, or when at least
// one include pattern matches. A pattern matches if it matches either the
// slash-separated path relative to the source root or the file's base name.
// Globs use path.Match (and filepath.Match) syntax, so "*" and "?" do not cross
// path separators and "**" is not special; to select nested files, either set
// Recursive with a base-name pattern such as "*.pdf", or use a pattern with an
// explicit relative path such as "incoming/*.pdf". A file is excluded when any
// exclude pattern matches either form; exclusion always wins over inclusion.
//
// Malformed patterns are reported as an error before the walk starts. The
// returned Candidate.Path is the path relative to src.Path using the OS path
// separator. If nothing matches, Scan returns an empty, non-nil slice.
func (s *Connector) Scan(ctx context.Context, src domain.Source) ([]ports.Candidate, error) {
	if strings.TrimSpace(src.Path) == "" {
		return nil, fmt.Errorf("local source %q: path is empty", sourceLabel(src))
	}
	if err := validatePatterns(src); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkRoot(src); err != nil {
		return nil, err
	}

	root := src.Path
	candidates := make([]ports.Candidate, 0)

	walkErr := filepath.WalkDir(root, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		if entry.IsDir() {
			if p == root {
				return nil
			}
			if isHidden(entry.Name()) || !src.Patterns.Recursive {
				return fs.SkipDir
			}
			return nil
		}

		candidate, ok, err := candidateFor(root, p, entry, src.Patterns)
		if err != nil {
			return err
		}
		if ok {
			candidates = append(candidates, candidate)
		}
		return nil
	})
	if walkErr != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("local source %q: walk %q: %w", sourceLabel(src), root, walkErr)
	}

	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Path < candidates[j].Path })
	return candidates, nil
}

// AcquisitionKey identifies a local acquisition by path and observed metadata.
// The same file at the same size and modification time reuses its recorded
// acquisition on retry; a changed file acquires anew. A replacement with
// identical size and mtime is indistinguishable — a documented limitation of
// path-based sources.
func (s *Connector) AcquisitionKey(src domain.Source, candidate ports.Candidate) string {
	if candidate.Path == "" {
		return ""
	}
	if candidate.Size == 0 && candidate.ModTime.IsZero() {
		// No observations: a path-only key is still better than none.
		return fmt.Sprintf("localfs:%s:%s", src.Path, filepath.ToSlash(candidate.Path))
	}
	return fmt.Sprintf("localfs:%s:%s:%d:%d",
		src.Path, filepath.ToSlash(candidate.Path), candidate.Size, candidate.ModTime.UnixNano())
}

// Open opens the candidate identified by its path for reading. The caller closes
// the returned reader.
//
// Because a caller may pass an arbitrary value, Open resolves
// filepath.Join(src.Path, candidate.Path) and then verifies with filepath.Rel
// that the result is still inside the source root; absolute paths and any path
// that escapes through ".." are rejected with ErrPathEscapesSource. A missing
// file yields an error wrapping ports.ErrNotFound.
func (s *Connector) Open(ctx context.Context, src domain.Source, candidate ports.Candidate) (io.ReadCloser, error) {
	label := sourceLabel(src)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	full, err := resolveInsideRoot(src, candidate.Path, label)
	if err != nil {
		return nil, err
	}

	file, err := os.Open(full)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("local source %q: candidate %q: %w", label, candidate.Path, ports.ErrNotFound)
		}
		return nil, fmt.Errorf("local source %q: open candidate %q: %w", label, candidate.Path, err)
	}
	return file, nil
}

// Complete applies the recorded completion action to the candidate.
//
//   - keep: no-op.
//   - archive: move the file into the source's archive directory (default
//     ".processed"), preserving its relative path. An already-archived file
//     is a no-op returning the recorded outcome. Before moving, the file's
//     current size and mtime must match the acquired candidate; a changed
//     file is left in place and reported with ErrCandidateChanged.
//   - delete: remove the file after the same identity check.
//
// The source file is never removed by archive completions.
func (s *Connector) Complete(ctx context.Context, src domain.Source, candidate ports.Candidate, ing domain.Ingestion) (string, error) {
	label := sourceLabel(src)
	if err := ctx.Err(); err != nil {
		return "", err
	}

	action := ing.CompletionAction
	if action == "" {
		if src.Completion.Action == "" {
			action = domain.CompletionArchive // historical local default
		} else {
			action = src.Completion.Action
		}
	}

	switch action {
	case domain.CompletionKeep:
		return "", nil
	case domain.CompletionArchive, domain.CompletionDelete:
	default:
		return "", fmt.Errorf("local source %q: unknown completion action %q", label, action)
	}

	if ing.ArchiveRef != "" {
		// Retry of an already-archived acquisition.
		if action == domain.CompletionArchive {
			return ing.ArchiveRef, nil
		}
		// Delete retry after archive would be a config change mid-flight;
		// refuse rather than act on a second, different policy.
		return "", fmt.Errorf("local source %q: completion action changed to %q after archive", label, action)
	}

	full, err := resolveInsideRoot(src, candidate.Path, label)
	if err != nil {
		return "", err
	}

	// Identity check: the file on disk must still be the one that was
	// acquired. A changed candidate is never destroyed.
	if err := verifyUnchanged(full, ing, candidate); err != nil {
		return "", err
	}

	if action == domain.CompletionDelete {
		if err := os.Remove(full); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return "", nil // already gone; nothing left to do
			}
			return "", fmt.Errorf("local source %q: delete %q: %w", label, candidate.Path, err)
		}
		return "", nil
	}

	archiveDir := src.Completion.ResolvedArchivePath()
	if filepath.IsAbs(archiveDir) {
		return "", fmt.Errorf("local source %q: archive path must be relative", label)
	}
	dest := filepath.Join(src.Path, filepath.FromSlash(archiveDir), candidate.Path)

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", fmt.Errorf("local source %q: create archive dir: %w", label, err)
	}
	if err := os.Rename(full, dest); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// The file vanished between the identity check and the move;
			// treat as changed, not as success.
			return "", fmt.Errorf("local source %q: candidate %q disappeared during archive: %w", label, candidate.Path, ErrCandidateChanged)
		}
		return "", fmt.Errorf("local source %q: archive %q: %w", label, candidate.Path, err)
	}
	relArchive := filepath.ToSlash(filepath.Join(archiveDir, candidate.Path))
	return relArchive, nil
}

// PruneArchived deletes archived source files older than olderThan, returning
// the number removed. It only touches files below the source's archive
// directory.
func (s *Connector) PruneArchived(ctx context.Context, src domain.Source, olderThan time.Time) (int, error) {
	dir := filepath.Join(src.Path, filepath.FromSlash(src.Completion.ResolvedArchivePath()))
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("local source %q: stat archive dir: %w", sourceLabel(src), err)
	}

	removed := 0
	err := filepath.WalkDir(dir, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(olderThan) {
			if err := os.Remove(p); err != nil {
				return err
			}
			removed++
		}
		return nil
	})
	if err != nil {
		return removed, fmt.Errorf("local source %q: prune archive: %w", sourceLabel(src), err)
	}
	return removed, nil
}

// verifyUnchanged reports whether the file at full still matches the
// acquired candidate, when observations were recorded.
func verifyUnchanged(full string, ing domain.Ingestion, candidate ports.Candidate) error {
	info, err := os.Stat(full)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("local source: candidate %q: %w", candidate.Path, ErrCandidateChanged)
		}
		return err
	}
	if candidate.Size == 0 && candidate.ModTime.IsZero() {
		// No observations were recorded; nothing to compare.
		return nil
	}
	if info.Size() != candidate.Size || !info.ModTime().Equal(candidate.ModTime) {
		return fmt.Errorf("local source: candidate %q: %w", candidate.Path, ErrCandidateChanged)
	}
	return nil
}

// resolveInsideRoot joins relPath under the source root and verifies the
// result stays inside.
func resolveInsideRoot(src domain.Source, relPath, label string) (string, error) {
	if strings.TrimSpace(src.Path) == "" {
		return "", fmt.Errorf("local source %q: path is empty", label)
	}
	if relPath == "" {
		return "", fmt.Errorf("local source %q: candidate path is empty", label)
	}
	if filepath.IsAbs(relPath) {
		return "", fmt.Errorf("local source %q: candidate path %q must be relative: %w", label, relPath, ErrPathEscapesSource)
	}

	root := filepath.Clean(src.Path)
	full := filepath.Join(root, relPath)

	rel, err := filepath.Rel(root, full)
	if err != nil {
		return "", fmt.Errorf("local source %q: resolve candidate %q: %w", label, relPath, err)
	}
	if isOutsideRoot(rel) {
		return "", fmt.Errorf("local source %q: candidate path %q escapes source root %q: %w", label, relPath, root, ErrPathEscapesSource)
	}
	return full, nil
}

// isOutsideRoot reports whether a root-relative path points outside the root.
func isOutsideRoot(rel string) bool {
	if filepath.IsAbs(rel) {
		return true
	}
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// candidateFor reports whether the walked entry is a selectable candidate and,
// if so, returns it.
func candidateFor(root, p string, entry fs.DirEntry, patterns domain.IncludeExclude) (ports.Candidate, bool, error) {
	if isHidden(entry.Name()) {
		return ports.Candidate{}, false, nil
	}
	// WalkDir does not follow symbolic links, so a link is always reported as
	// its own entry. Skip it before consulting the file type.
	if entry.Type()&fs.ModeSymlink != 0 {
		return ports.Candidate{}, false, nil
	}
	if !entry.Type().IsRegular() {
		return ports.Candidate{}, false, nil
	}

	rel, err := filepath.Rel(root, p)
	if err != nil {
		return ports.Candidate{}, false, nil
	}

	base := entry.Name()
	if matchesAny(patterns.Exclude, rel, base) {
		return ports.Candidate{}, false, nil
	}
	if len(patterns.Include) > 0 && !matchesAny(patterns.Include, rel, base) {
		return ports.Candidate{}, false, nil
	}

	info, err := entry.Info()
	if err != nil {
		return ports.Candidate{}, false, fmt.Errorf("stat %q: %w", p, err)
	}
	return ports.Candidate{
		Path:    rel,
		Size:    info.Size(),
		ModTime: info.ModTime(),
	}, true, nil
}

// matchesAny reports whether any pattern matches the relative path or the base
// name. Malformed patterns are validated up front and simply match nothing
// here.
func matchesAny(patterns []string, rel, base string) bool {
	names := []string{base, filepath.ToSlash(rel), rel}
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		for _, name := range names {
			if matched(pattern, name) {
				return true
			}
		}
	}
	return false
}

// matched reports whether pattern matches name using either glob dialect. Both
// matchers are consulted because filepath.Match follows the platform's path
// separator rules while path.Match always uses "/".
func matched(pattern, name string) bool {
	if ok, err := path.Match(pattern, name); err == nil && ok {
		return true
	}
	if ok, err := filepath.Match(pattern, name); err == nil && ok {
		return true
	}
	return false
}

// validatePatterns rejects malformed include and exclude globs early so that a
// typo is not silently treated as "matches nothing".
func validatePatterns(src domain.Source) error {
	for _, pattern := range src.Patterns.Include {
		if pattern == "" {
			continue
		}
		if _, err := path.Match(pattern, ""); err != nil {
			return fmt.Errorf("local source %q: invalid include pattern %q: %w", sourceLabel(src), pattern, err)
		}
	}
	for _, pattern := range src.Patterns.Exclude {
		if pattern == "" {
			continue
		}
		if _, err := path.Match(pattern, ""); err != nil {
			return fmt.Errorf("local source %q: invalid exclude pattern %q: %w", sourceLabel(src), pattern, err)
		}
	}
	return nil
}

// checkRoot verifies that the source path exists and is a directory.
func checkRoot(src domain.Source) error {
	info, err := os.Stat(src.Path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("local source %q: path %q does not exist: %w", sourceLabel(src), src.Path, err)
		}
		return fmt.Errorf("local source %q: stat %q: %w", sourceLabel(src), src.Path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("local source %q: path %q is not a directory", sourceLabel(src), src.Path)
	}
	return nil
}

func isHidden(name string) bool { return strings.HasPrefix(name, ".") }

func sourceLabel(src domain.Source) string {
	if src.Name != "" {
		return src.Name
	}
	return string(src.ID)
}
