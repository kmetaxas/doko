package opencloud

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	oc "github.com/kmetaxas/doko/internal/adapters/opencloud"
	"github.com/kmetaxas/doko/internal/adapters/opencloud/mock"
	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// fixture wires a Connector over the in-memory DAV mock.
func fixture(t *testing.T) (*Connector, *mock.Space, func()) {
	t.Helper()
	space, ts := mock.New()
	client, err := oc.New(oc.Config{
		URL:  ts.URL,
		Auth: oc.AuthConfig{Type: oc.AuthAppToken, Username: "doko-user", Token: "doko-token"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return New(client), space, ts.Close
}

// src builds a remote source for the /Inbox directory.
func src(patterns domain.IncludeExclude, action domain.CompletionAction) domain.Source {
	return domain.Source{
		ID:         domain.NewID(),
		Name:       "cloud-inbox",
		Kind:       domain.SourceOpenCloud,
		Path:       "/Inbox",
		Patterns:   patterns,
		Completion: domain.SourceCompletion{Action: action},
		Settings: map[string]string{
			domain.SourceSettingConnection: "family-cloud",
			domain.SourceSettingSpaceID:    mock.SpaceID,
		},
	}
}

func TestScanListsCandidatesWithIdentity(t *testing.T) {
	c, space, close := fixture(t)
	defer close()
	space.Mkdir("/Inbox")
	a := space.PutFile("/Inbox/a.pdf", []byte("aaa"))
	space.PutFile("/Inbox/b.pdf", []byte("bb"))
	space.PutFile("/Inbox/notes.txt", []byte("n"))
	space.PutFile("/Inbox/.hidden.pdf", []byte("h"))
	space.Mkdir("/Inbox/sub")

	got, err := c.Scan(context.Background(), src(domain.IncludeExclude{
		Include: []string{"*.pdf"},
	}, domain.CompletionKeep))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("candidates = %d, want 2 (pattern + hidden filtered): %+v", len(got), got)
	}
	if got[0].Path != "a.pdf" || got[0].Ref != a.ID {
		t.Fatalf("candidate 0 = %+v, want identity of a.pdf", got[0])
	}
	if got[1].Path != "b.pdf" {
		t.Fatalf("candidate 1 = %+v", got[1])
	}
	if got[0].Version == "" {
		t.Fatal("no etag captured as version")
	}
	if got[0].Size != 3 {
		t.Fatalf("size = %d", got[0].Size)
	}
}

func TestScanRecursive(t *testing.T) {
	c, space, close := fixture(t)
	defer close()
	space.Mkdir("/Inbox")
	space.Mkdir("/Inbox/2026")
	space.PutFile("/Inbox/2026/deep.pdf", []byte("d"))
	space.PutFile("/Inbox/top.pdf", []byte("t"))

	got, err := c.Scan(context.Background(), src(domain.IncludeExclude{
		Include:   []string{"*.pdf"},
		Recursive: true,
	}, domain.CompletionKeep))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	paths := []string{}
	for _, cand := range got {
		paths = append(paths, cand.Path)
	}
	if len(paths) != 2 || paths[0] != "2026/deep.pdf" || paths[1] != "top.pdf" {
		t.Fatalf("paths = %v", paths)
	}
}

func TestOpenDownloadsById(t *testing.T) {
	c, space, close := fixture(t)
	defer close()
	space.Mkdir("/Inbox")
	item := space.PutFile("/Inbox/a.pdf", []byte("content"))

	s := src(domain.IncludeExclude{}, domain.CompletionKeep)
	candidate := ports.Candidate{Path: "a.pdf", Ref: item.ID, Version: item.ETag}

	rc, err := c.Open(context.Background(), s, candidate)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rc.Close()
	b, _ := io.ReadAll(rc)
	if string(b) != "content" {
		t.Fatalf("content = %q", b)
	}

	// A candidate without an identity is refused rather than guessed.
	if _, err := c.Open(context.Background(), s, ports.Candidate{Path: "a.pdf"}); err == nil {
		t.Fatal("expected error for a candidate without a resource id")
	}
}

func TestAcquisitionKeyStableAcrossRename(t *testing.T) {
	c, _, close := fixture(t)
	defer close()
	s := src(domain.IncludeExclude{}, domain.CompletionKeep)

	cand := ports.Candidate{Path: "a.pdf", Ref: "storage$space!opaque", Version: `"e1"`}
	key := c.AcquisitionKey(s, cand)

	// Same item + version: identical key (a rename of the source file does
	// not duplicate the acquisition).
	if key != c.AcquisitionKey(s, ports.Candidate{Path: "renamed.pdf", Ref: "storage$space!opaque", Version: `"e1"`}) {
		t.Fatal("key must be stable across renames")
	}
	// New version: new key.
	if key == c.AcquisitionKey(s, ports.Candidate{Path: "a.pdf", Ref: "storage$space!opaque", Version: `"e2"`}) {
		t.Fatal("key must change with the version")
	}
	// A candidate with an identity but no observed version still keys on
	// the identity alone.
	if c.AcquisitionKey(s, ports.Candidate{Path: "a.pdf", Ref: "storage$space!opaque"}) == "" {
		t.Fatal("a candidate with a resource id must produce a key")
	}
	// Without identity there is nothing safe to key on.
	if c.AcquisitionKey(s, ports.Candidate{Path: "a.pdf"}) != "" {
		t.Fatal("identity-less candidates must not produce a key")
	}
}

func TestCompleteKeepIsNoOp(t *testing.T) {
	c, space, close := fixture(t)
	defer close()
	space.Mkdir("/Inbox")
	item := space.PutFile("/Inbox/a.pdf", []byte("x"))

	s := src(domain.IncludeExclude{}, domain.CompletionKeep)
	ing := domain.Ingestion{CompletionAction: domain.CompletionKeep}

	ref, err := c.Complete(context.Background(), s, ports.Candidate{Path: "a.pdf", Ref: item.ID}, ing)
	if err != nil || ref != "" {
		t.Fatalf("Complete keep = %q, %v", ref, err)
	}
	if _, ok := space.Get("/Inbox/a.pdf"); !ok {
		t.Fatal("keep must leave the remote file untouched")
	}
}

func TestCompleteArchiveMovesWithoutDeleting(t *testing.T) {
	c, space, close := fixture(t)
	defer close()
	space.Mkdir("/Inbox")
	item := space.PutFile("/Inbox/a.pdf", []byte("x"))

	s := src(domain.IncludeExclude{}, domain.CompletionArchive)
	ing := domain.Ingestion{
		CompletionAction: domain.CompletionArchive,
		CandidateVersion: item.ETag,
	}

	ref, err := c.Complete(context.Background(), s, ports.Candidate{Path: "a.pdf", Ref: item.ID}, ing)
	if err != nil {
		t.Fatalf("Complete archive: %v", err)
	}
	if ref != ".processed/a.pdf" {
		t.Fatalf("archiveRef = %q", ref)
	}
	// The file still exists — moved, never deleted.
	if it, ok := space.Get("/Inbox/.processed/a.pdf"); !ok || string(it.Content) != "x" {
		t.Fatalf("archived file missing: %+v, %v", it, ok)
	}
	if _, ok := space.Get("/Inbox/a.pdf"); ok {
		t.Fatal("original path still occupied")
	}
	// The id survived the archive move.
	if p, _, ok := space.ByID(item.ID); !ok || p != "/Inbox/.processed/a.pdf" {
		t.Fatal("id did not survive the archive move")
	}
}

func TestCompleteArchiveRetryIsIdempotent(t *testing.T) {
	c, space, close := fixture(t)
	defer close()
	space.Mkdir("/Inbox")
	item := space.PutFile("/Inbox/a.pdf", []byte("x"))

	s := src(domain.IncludeExclude{}, domain.CompletionArchive)
	ing := domain.Ingestion{
		CompletionAction: domain.CompletionArchive,
		CandidateVersion: item.ETag,
	}

	// A previous archive attempt succeeded remotely but its outcome was
	// never recorded: the recorded retry path returns the ref.
	ing.ArchiveRef = ".processed/a.pdf"
	ref, err := c.Complete(context.Background(), s, ports.Candidate{Path: "a.pdf", Ref: item.ID}, ing)
	if err != nil || ref != ".processed/a.pdf" {
		t.Fatalf("recorded retry = %q, %v", ref, err)
	}

	// The lost-response retry: no recorded ref, the file already moved.
	ing.ArchiveRef = ""
	if err := c.client.Move(context.Background(), item.ID, mock.SpaceID, "/Inbox/.processed/a.pdf", false); err != nil {
		t.Fatalf("setup move: %v", err)
	}
	ref, err = c.Complete(context.Background(), s, ports.Candidate{Path: "a.pdf", Ref: item.ID}, ing)
	if err != nil {
		t.Fatalf("lost-response retry: %v", err)
	}
	if ref != ".processed/a.pdf" {
		t.Fatalf("retry ref = %q", ref)
	}
	// Exactly one archived copy exists.
	if it, ok := space.Get("/Inbox/.processed/a.pdf"); !ok || string(it.Content) != "x" {
		t.Fatalf("archived = %+v, %v", it, ok)
	}
}

func TestCompleteChangedCandidateRefuses(t *testing.T) {
	c, space, close := fixture(t)
	defer close()
	space.Mkdir("/Inbox")
	item := space.PutFile("/Inbox/a.pdf", []byte("x"))

	s := src(domain.IncludeExclude{}, domain.CompletionDelete)
	// The recorded version is a stale etag: the file changed since
	// acquisition, so destructive completion must refuse.
	ing := domain.Ingestion{
		CompletionAction: domain.CompletionDelete,
		CandidateVersion: `"stale-etag"`,
	}

	_, err := c.Complete(context.Background(), s, ports.Candidate{Path: "a.pdf", Ref: item.ID}, ing)
	if !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("Complete changed = %v, want ErrSourceChanged", err)
	}
	if _, ok := space.Get("/Inbox/a.pdf"); !ok {
		t.Fatal("changed candidate was destroyed")
	}
}

func TestCompleteDeleteRemoves(t *testing.T) {
	c, space, close := fixture(t)
	defer close()
	space.Mkdir("/Inbox")
	item := space.PutFile("/Inbox/a.pdf", []byte("x"))

	s := src(domain.IncludeExclude{}, domain.CompletionDelete)
	ing := domain.Ingestion{
		CompletionAction: domain.CompletionDelete,
		CandidateVersion: item.ETag,
	}

	ref, err := c.Complete(context.Background(), s, ports.Candidate{Path: "a.pdf", Ref: item.ID}, ing)
	if err != nil || ref != "" {
		t.Fatalf("Complete delete = %q, %v", ref, err)
	}
	if _, ok := space.Get("/Inbox/a.pdf"); ok {
		t.Fatal("file was not deleted")
	}

	// Retry after the file vanished is a success, not an error.
	if _, err := c.Complete(context.Background(), s, ports.Candidate{Path: "a.pdf", Ref: item.ID}, ing); err != nil {
		t.Fatalf("delete retry: %v", err)
	}
}

func TestPruneArchivedNeverDeletesRemote(t *testing.T) {
	c, space, close := fixture(t)
	defer close()
	space.PutFile("/Inbox/.processed/a.pdf", []byte("x"))

	removed, err := c.PruneArchived(context.Background(),
		src(domain.IncludeExclude{}, domain.CompletionArchive), time.Now())
	if err != nil || removed != 0 {
		t.Fatalf("PruneArchived = %d, %v; the remote is never pruned", removed, err)
	}
	if _, ok := space.Get("/Inbox/.processed/a.pdf"); !ok {
		t.Fatal("remote archived file was deleted")
	}
}
