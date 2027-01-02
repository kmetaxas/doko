package opencloud

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"testing"

	"github.com/kmetaxas/doko/internal/adapters/opencloud/mock"
	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// destFixture builds an OpenCloud destination adapter over the mock space.
func destFixture(t *testing.T) (*Destination, *mock.Space, domain.Destination, func()) {
	t.Helper()
	space, ts := mock.New()
	client, err := New(Config{
		URL:  ts.URL,
		Auth: AuthConfig{Type: AuthAppToken, Username: "doko-user", Token: "doko-token"},
	})
	if err != nil {
		t.Fatal(err)
	}
	dest := domain.Destination{
		ID:   "cloud-archive",
		Kind: domain.DestinationOpenCloud,
		Locator: map[string]string{
			"space_id":   mock.SpaceID,
			"path":       "/Archive",
			"connection": "family-cloud",
		},
	}
	return NewDestination(client), space, dest, ts.Close
}

// opFixture builds a filing operation with the given content.
func opFixture(t *testing.T, content, relPath string) domain.FilingOperation {
	t.Helper()
	sum := sha256.Sum256([]byte(content))
	return domain.FilingOperation{
		ID:            domain.NewID(),
		DocumentID:    domain.NewID(),
		RevisionID:    domain.NewID(),
		AssetID:       domain.NewID(),
		SHA256:        hex.EncodeToString(sum[:]),
		Size:          int64(len(content)),
		DestinationID: "cloud-archive",
		RelPath:       relPath,
		State:         domain.FilingStaged,
	}
}

func TestDestinationStageAndFinalize(t *testing.T) {
	d, space, dest, close := destFixture(t)
	defer close()
	ctx := context.Background()

	op := opFixture(t, "file-bytes", "company/acme/2026/a.pdf")
	stageRef, err := d.Stage(ctx, dest, op, bytes.NewReader([]byte("file-bytes")))
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	op.StageRef = stageRef
	if it, ok := space.Get("/Archive/.doko-staging/op-" + string(op.ID) + ".pdf"); !ok || string(it.Content) != "file-bytes" {
		t.Fatalf("staged = %+v, %v", it, ok)
	}

	ref, err := d.Finalize(ctx, dest, op)
	if err != nil {
		t.Fatalf("Finalize: %v", err)
	}
	if ref == "" || !bytes.Contains([]byte(ref), []byte("!")) {
		t.Fatalf("ref = %q, want a composite resource id", ref)
	}
	// The final path holds the bytes, and the ref resolves to them.
	if it, ok := space.Get("/Archive/company/acme/2026/a.pdf"); !ok || string(it.Content) != "file-bytes" {
		t.Fatalf("final file = %+v, %v", it, ok)
	}
	if p, _, ok := space.ByID(ref); !ok || p != "/Archive/company/acme/2026/a.pdf" {
		t.Fatalf("ref resolves to %q, %v", p, ok)
	}

	// Stat and Open by ref.
	stat, err := d.Stat(ctx, dest, ref)
	if err != nil || stat.Size != int64(len("file-bytes")) {
		t.Fatalf("Stat = %+v, %v", stat, err)
	}
	rc, err := d.Open(ctx, dest, ref)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "file-bytes" {
		t.Fatalf("content = %q", got)
	}
}

func TestDestinationFinalizeConflictDoesNotOverwrite(t *testing.T) {
	d, space, dest, close := destFixture(t)
	defer close()
	ctx := context.Background()

	op := opFixture(t, "mine", "a.pdf")
	space.Mkdir("/Archive")
	space.PutFile("/Archive/a.pdf", []byte("foreign"))

	stageRef, err := d.Stage(ctx, dest, op, bytes.NewReader([]byte("mine")))
	if err != nil {
		t.Fatal(err)
	}
	op.StageRef = stageRef
	if _, err := d.Finalize(ctx, dest, op); !errors.Is(err, ports.ErrAlreadyExists) {
		t.Fatalf("Finalize = %v, want ErrAlreadyExists", err)
	}
	if it, _ := space.Get("/Archive/a.pdf"); string(it.Content) != "foreign" {
		t.Fatal("foreign file was overwritten")
	}
}

func TestDestinationFinalizeRecoversLostMove(t *testing.T) {
	d, space, dest, close := destFixture(t)
	defer close()
	ctx := context.Background()

	// First attempt: stage + finalize succeed remotely, but the process
	// crashes before recording anything.
	op := opFixture(t, "recover", "a.pdf")
	stageRef, err := d.Stage(ctx, dest, op, bytes.NewReader([]byte("recover")))
	if err != nil {
		t.Fatal(err)
	}
	op.StageRef = stageRef
	ref, err := d.Finalize(ctx, dest, op)
	if err != nil {
		t.Fatal(err)
	}

	// The journal never persisted the stage ref or remote ref (both still
	// empty); the retry must complete idempotently by verifying content.
	op.StageRef = ""
	op.RemoteRef = ""
	ref2, err := d.Finalize(ctx, dest, op)
	if err != nil {
		t.Fatalf("retry Finalize: %v", err)
	}
	if ref2 != ref {
		t.Fatalf("retry ref = %q, want %q", ref2, ref)
	}
	if it, _ := space.Get("/Archive/a.pdf"); string(it.Content) != "recover" {
		t.Fatal("recovered file content changed")
	}
	// Exactly one published file exists, at the rendered path, resolving
	// to the same resource as the first finalize returned.
	if p, it, ok := space.ByID(ref); !ok || p != "/Archive/a.pdf" || string(it.Content) != "recover" {
		t.Fatalf("space after recovery: ref -> %q, %v", p, ok)
	}
}

func TestDestinationRetrievalSurvivesRename(t *testing.T) {
	d, space, dest, close := destFixture(t)
	defer close()
	ctx := context.Background()

	op := opFixture(t, "bytes", "a.pdf")
	stageRef, _ := d.Stage(ctx, dest, op, bytes.NewReader([]byte("bytes")))
	op.StageRef = stageRef
	ref, err := d.Finalize(ctx, dest, op)
	if err != nil {
		t.Fatal(err)
	}

	// A user renames and moves the file within the space.
	if p, _, ok := space.ByID(ref); !ok {
		t.Fatal("ref lost")
	} else if err := d.client.Move(ctx, ref, mock.SpaceID, "/Moved/relocated.pdf", false); err != nil {
		t.Fatalf("user move: %v", err)
	} else {
		_ = p
	}

	// Retrieval by ref still works; the identity, not the path, resolves.
	rc, err := d.Open(ctx, dest, ref)
	if err != nil {
		t.Fatalf("Open after user rename: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "bytes" {
		t.Fatalf("content after rename = %q", got)
	}
}

func TestDestinationStatMissing(t *testing.T) {
	d, _, dest, close := destFixture(t)
	defer close()

	if _, err := d.Stat(context.Background(), dest, "storage-users-1$family-space!00000000-0000-0000-0000-000000000000"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("Stat missing = %v, want ErrNotFound", err)
	}
	if _, err := d.Stat(context.Background(), dest, ""); !errors.Is(err, ports.ErrNotFound) {
		t.Fatal("Stat with empty ref must be ErrNotFound")
	}
}

func TestDestinationStageIsIdempotent(t *testing.T) {
	d, space, dest, close := destFixture(t)
	defer close()
	ctx := context.Background()

	op := opFixture(t, "one", "a.pdf")
	if _, err := d.Stage(ctx, dest, op, bytes.NewReader([]byte("one"))); err != nil {
		t.Fatal(err)
	}
	// Re-staging overwrites the same staging file.
	if _, err := d.Stage(ctx, dest, op, bytes.NewReader([]byte("two"))); err != nil {
		t.Fatal(err)
	}
	stage := "/Archive/.doko-staging/op-" + string(op.ID) + ".pdf"
	if it, _ := space.Get(stage); string(it.Content) != "two" {
		t.Fatal("staging overwrite failed")
	}
}
