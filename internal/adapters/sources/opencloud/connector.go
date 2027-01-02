// Package opencloud implements the remote source connector for OpenCloud
// spaces.
//
// Discovery lists the configured remote directory over WebDAV but keeps
// every item's durable resource id; acquisition downloads by that id, and
// completion archives by id, so concurrent renames at the source can never
// redirect or destroy the wrong file. After acquisition the remote file can
// remain (keep, the default), be moved into a hidden archive directory
// inside the space (archive), or be deleted (delete, explicit opt-in).
package opencloud

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"

	oc "github.com/kmetaxas/doko/internal/adapters/opencloud"
	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// ErrSourceChanged reports a candidate whose etag changed between discovery
// and a destructive action.
var ErrSourceChanged = errors.New("opencloud: source changed since discovery")

// Connector is the OpenCloud source connector.
type Connector struct {
	client *oc.Client
}

// Compile-time assertion that Connector satisfies the connector port.
var _ ports.Connector = (*Connector)(nil)

// New returns an OpenCloud connector over a prepared client.
func New(client *oc.Client) *Connector { return &Connector{client: client} }

// spaceOf returns the source's space id from its settings.
func spaceOf(src domain.Source) (string, error) {
	id := src.Settings[domain.SourceSettingSpaceID]
	if id == "" {
		return "", fmt.Errorf("opencloud source %q: space_id is not configured", src.Name)
	}
	return id, nil
}

// Scan lists the configured remote directory and returns the candidates
// matching the source's patterns. The candidate identity is the OpenCloud
// resource id; the version is the observed etag. With Recursive, child
// directories are walked depth-first (bounded by scanMaxDepth).
func (c *Connector) Scan(ctx context.Context, src domain.Source) ([]ports.Candidate, error) {
	space, err := spaceOf(src)
	if err != nil {
		return nil, err
	}
	remoteRoot := strings.TrimSuffix(src.Path, "/")

	candidates := make([]ports.Candidate, 0)
	var walk func(dir, relBase string, depth int) error
	walk = func(dir, relBase string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := c.client.List(ctx, space, dir)
		if err != nil {
			if errors.Is(err, oc.ErrNotFound) {
				return fmt.Errorf("opencloud source %q: remote directory %q not found", src.Name, dir)
			}
			return fmt.Errorf("opencloud source %q: list %q: %w", src.Name, dir, err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name, ".") {
				// Hidden entries (including Doko's own staging directory)
				// are never candidates.
				continue
			}
			rel := e.Name
			if relBase != "" {
				rel = relBase + "/" + e.Name
			}
			if e.IsDir {
				if !src.Patterns.Recursive || depth >= scanMaxDepth {
					continue
				}
				if err := walk(dir+"/"+e.Name, rel, depth+1); err != nil {
					return err
				}
				continue
			}
			if !matchesPatterns(src.Patterns, rel) {
				continue
			}
			candidates = append(candidates, ports.Candidate{
				Path:    rel,
				Ref:     e.FileID,
				Version: e.ETag,
				Size:    e.Size,
				ModTime: e.ModTime,
			})
		}
		return nil
	}

	if err := walk(remoteRoot, "", 0); err != nil {
		return nil, err
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Path < candidates[j].Path })
	return candidates, nil
}

// scanMaxDepth bounds recursive directory walks so a pathological or hostile
// tree cannot wedge a scan.
const scanMaxDepth = 32

// AcquisitionKey identifies an acquisition by connection, space, item id,
// and observed version: renames keep the key (no duplicate), edits change
// it (a new acquisition).
func (c *Connector) AcquisitionKey(src domain.Source, candidate ports.Candidate) string {
	if candidate.Ref == "" {
		return ""
	}
	conn := src.Settings[domain.SourceSettingConnection]
	space := src.Settings[domain.SourceSettingSpaceID]
	return fmt.Sprintf("opencloud:%s:%s:%s:%s", conn, space, candidate.Ref, candidate.Version)
}

// Open downloads the candidate's bytes by its durable resource id.
func (c *Connector) Open(ctx context.Context, src domain.Source, candidate ports.Candidate) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if candidate.Ref == "" {
		return nil, fmt.Errorf("opencloud source %q: candidate %q has no resource id", src.Name, candidate.Path)
	}

	// Download into a pipe so the caller gets streaming semantics with the
	// client's size limit intact.
	pr, pw := io.Pipe()
	go func() {
		err := c.client.Get(ctx, candidate.Ref, "", pw)
		_ = pw.CloseWithError(err)
	}()
	return pr, nil
}

// Complete applies the recorded completion action to the remote candidate:
// keep (default) is a no-op; archive moves the file into the source's hidden
// archive directory inside the same space; delete removes it. Destructive
// actions verify the candidate's etag still matches the acquired version.
func (c *Connector) Complete(ctx context.Context, src domain.Source, candidate ports.Candidate, ing domain.Ingestion) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	space, err := spaceOf(src)
	if err != nil {
		return "", err
	}

	action := ing.CompletionAction
	if action == "" {
		action = resolvedAction(src)
	}

	switch action {
	case domain.CompletionKeep:
		return "", nil
	case domain.CompletionArchive, domain.CompletionDelete:
	default:
		return "", fmt.Errorf("opencloud source %q: unknown completion action %q", src.Name, action)
	}

	// Retry of an already-archived acquisition returns the recorded
	// reference without touching the remote.
	if action == domain.CompletionArchive && ing.ArchiveRef != "" {
		return ing.ArchiveRef, nil
	}
	if candidate.Ref == "" {
		return "", fmt.Errorf("opencloud source %q: candidate has no resource id", src.Name)
	}

	// Identity check: the remote item must still be the one that was
	// acquired, or a destructive action must refuse to run. Stating by id
	// works even if the file was renamed in place.
	stat, err := c.client.StatByRef(ctx, candidate.Ref)
	if err != nil {
		if errors.Is(err, oc.ErrNotFound) {
			// Already archived or removed: a retry after a lost response is
			// a success, not an error.
			if action == domain.CompletionDelete {
				return "", nil
			}
			if ing.ArchiveRef != "" {
				return ing.ArchiveRef, nil
			}
			return "", fmt.Errorf("opencloud source %q: candidate vanished: %w", src.Name, ErrSourceChanged)
		}
		return "", fmt.Errorf("opencloud source %q: stat candidate: %w", src.Name, err)
	}
	if ing.CandidateVersion != "" && stat.ETag != "" && stat.ETag != ing.CandidateVersion {
		return "", fmt.Errorf("opencloud source %q: %w", src.Name, ErrSourceChanged)
	}

	if action == domain.CompletionDelete {
		if err := c.client.Delete(ctx, candidate.Ref, ""); err != nil {
			if errors.Is(err, oc.ErrNotFound) {
				return "", nil // already gone
			}
			return "", fmt.Errorf("opencloud source %q: delete candidate: %w", src.Name, err)
		}
		return "", nil
	}

	// Archive: move the item, by its id, into the archive directory inside
	// the source root, preserving its relative subpath (including nested
	// parents). The returned reference is relative to the source root, like
	// the candidate's own path.
	archiveDir := src.Completion.ResolvedArchivePath()
	if err := validateArchiveDir(archiveDir); err != nil {
		return "", fmt.Errorf("opencloud source %q: %w", src.Name, err)
	}
	remoteRoot := strings.TrimSuffix(src.Path, "/")
	ref := archiveDir + "/" + candidate.Path
	remoteDest := remoteRoot + "/" + ref

	if err := c.ensureDir(ctx, space, path.Dir(remoteDest)); err != nil {
		return "", fmt.Errorf("opencloud source %q: create archive dir: %w", src.Name, err)
	}
	if err := c.client.Move(ctx, candidate.Ref, space, remoteDest, false); err != nil {
		if errors.Is(err, oc.ErrPreconditionFailed) {
			// The destination is occupied. When it is this very item (a
			// previous archive whose confirmation was lost), completing
			// idempotently is correct; a foreign file is a conflict.
			existing, statErr := c.client.Stat(ctx, space, remoteDest)
			if statErr == nil && existing.FileID == candidate.Ref {
				return ref, nil
			}
		}
		return "", fmt.Errorf("opencloud source %q: archive %q: %w", src.Name, candidate.Path, err)
	}
	return ref, nil
}

// validateArchiveDir rejects archive directories that are absolute or escape
// the source root.
func validateArchiveDir(dir string) error {
	if strings.HasPrefix(dir, "/") {
		return fmt.Errorf("archive path %q must be relative to the source root", dir)
	}
	for _, part := range strings.Split(dir, "/") {
		if part == ".." {
			return fmt.Errorf("archive path %q escapes the source root", dir)
		}
	}
	return nil
}

// ensureDir creates a remote directory and its parents, tolerating existing
// directories.
func (c *Connector) ensureDir(ctx context.Context, space, dir string) error {
	if dir == "" || dir == "/" || dir == "." {
		return nil
	}
	// Create top-down; MKCOL on an existing dir is already a success.
	parts := strings.Split(strings.Trim(dir, "/"), "/")
	for i := 1; i <= len(parts); i++ {
		p := "/" + strings.Join(parts[:i], "/")
		if err := c.client.Mkcol(ctx, space, p); err != nil {
			// 405 is handled inside Mkcol; anything else propagates.
			return err
		}
	}
	return nil
}

// PruneArchived is a no-op: Doko never deletes remote originals; retention
// at OpenCloud is the operator's decision.
func (c *Connector) PruneArchived(ctx context.Context, src domain.Source, olderThan time.Time) (int, error) {
	return 0, nil
}

// resolvedAction returns the source's configured action, defaulting to keep.
func resolvedAction(src domain.Source) domain.CompletionAction {
	switch src.Completion.Action {
	case domain.CompletionKeep, domain.CompletionArchive, domain.CompletionDelete:
		return src.Completion.Action
	default:
		return domain.CompletionKeep
	}
}

// matchesPatterns applies the source's include/exclude semantics to a
// candidate: a pattern matches when it matches either the candidate's path
// relative to the source root or its base name (so "*.pdf" selects nested
// files under Recursive, matching the local scanner's semantics); exclusion
// always wins.
func matchesPatterns(patterns domain.IncludeExclude, rel string) bool {
	base := path.Base(rel)
	matches := func(p string) bool {
		return globMatch(p, rel) || globMatch(p, base)
	}
	for _, p := range patterns.Exclude {
		if p == "" {
			continue
		}
		if matches(p) {
			return false
		}
	}
	if len(patterns.Include) == 0 {
		return true
	}
	for _, p := range patterns.Include {
		if p == "" {
			continue
		}
		if matches(p) {
			return true
		}
	}
	return false
}

// globMatch reports whether the pattern matches the name.
func globMatch(pattern, name string) bool {
	ok, err := path.Match(pattern, name)
	return err == nil && ok
}
