package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

func TestSourceSaveGetList(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Sources()

	routingProfile := domain.NewID()
	saved, err := repo.Save(ctx, domain.Source{
		Name:           "scans",
		Kind:           domain.SourceOpenCloud,
		Path:           "/Inbox",
		PollInterval:   90 * time.Second,
		Patterns:       domain.IncludeExclude{Include: []string{"*.pdf", "*.jpg"}, Exclude: []string{"*.tmp"}, Recursive: true},
		Completion:     domain.SourceCompletion{Action: domain.CompletionKeep},
		RoutingProfile: routingProfile,
		ScanBatchMode:  true,
		Settings:       map[string]string{domain.SourceSettingConnection: "family-cloud", domain.SourceSettingSpaceID: "storage$space"},
	})
	if err != nil {
		t.Fatalf("save source: %v", err)
	}
	if saved.ID == "" {
		t.Fatal("saved source has no id")
	}
	if saved.CreatedAt.IsZero() || saved.UpdatedAt.IsZero() {
		t.Fatalf("saved source timestamps are unset: %+v", saved)
	}

	got, err := repo.Get(ctx, saved.ID)
	if err != nil {
		t.Fatalf("get source: %v", err)
	}
	if got.ID != saved.ID || got.Name != "scans" || got.Kind != domain.SourceOpenCloud {
		t.Errorf("get source = %+v, want %+v", got, saved)
	}
	if got.Path != "/Inbox" {
		t.Errorf("path = %q, want %q", got.Path, "/Inbox")
	}
	if got.PollInterval != 90*time.Second {
		t.Errorf("poll interval = %v, want %v", got.PollInterval, 90*time.Second)
	}
	if !got.Patterns.Recursive {
		t.Error("recursive flag was not persisted")
	}
	if len(got.Patterns.Include) != 2 || got.Patterns.Include[1] != "*.jpg" {
		t.Errorf("include patterns = %#v, want [*.pdf *.jpg]", got.Patterns.Include)
	}
	if len(got.Patterns.Exclude) != 1 || got.Patterns.Exclude[0] != "*.tmp" {
		t.Errorf("exclude patterns = %#v, want [*.tmp]", got.Patterns.Exclude)
	}
	if got.Completion.Action != domain.CompletionKeep {
		t.Errorf("completion action = %q, want keep", got.Completion.Action)
	}
	if got.Settings[domain.SourceSettingSpaceID] != "storage$space" {
		t.Errorf("settings = %#v, want space id to round-trip", got.Settings)
	}
	if got.RoutingProfile != routingProfile {
		t.Errorf("routing profile = %q, want %q", got.RoutingProfile, routingProfile)
	}
	if !got.ScanBatchMode {
		t.Error("scan batch mode was not persisted")
	}

	other := saveSource(t, store, "archive")

	list, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list sources: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list returned %d sources, want 2", len(list))
	}
	// Ordered by name: "archive" before "scans".
	if list[0].ID != other.ID || list[1].ID != saved.ID {
		t.Errorf("list order = [%q %q], want [%q %q]", list[0].Name, list[1].Name, other.Name, saved.Name)
	}
}

func TestSourceSaveUpdatesInPlace(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Sources()

	created := saveSource(t, store, "scans")

	updated := created
	updated.Name = "renamed"
	updated.Patterns.Exclude = []string{"*.bak"}
	updated.PollInterval = 2 * time.Minute

	saved, err := repo.Save(ctx, updated)
	if err != nil {
		t.Fatalf("save source again: %v", err)
	}
	if saved.ID != created.ID {
		t.Errorf("save changed the id: %q -> %q", created.ID, saved.ID)
	}
	if !saved.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("created_at changed on update: %v -> %v", created.CreatedAt, saved.CreatedAt)
	}
	if !saved.UpdatedAt.After(created.UpdatedAt) && !saved.UpdatedAt.Equal(created.UpdatedAt) {
		t.Errorf("updated_at went backwards: %v -> %v", created.UpdatedAt, saved.UpdatedAt)
	}

	list, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list sources: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("save inserted a duplicate: %d sources, want 1", len(list))
	}
	if list[0].Name != "renamed" {
		t.Errorf("name = %q, want %q", list[0].Name, "renamed")
	}
	if list[0].PollInterval != 2*time.Minute {
		t.Errorf("poll interval = %v, want %v", list[0].PollInterval, 2*time.Minute)
	}
	if len(list[0].Patterns.Exclude) != 1 || list[0].Patterns.Exclude[0] != "*.bak" {
		t.Errorf("exclude patterns = %#v, want [*.bak]", list[0].Patterns.Exclude)
	}
}

func TestSourceGetNotFound(t *testing.T) {
	store := testStore(t)

	if _, err := store.Sources().Get(t.Context(), domain.NewID()); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("get missing source: err = %v, want ports.ErrNotFound", err)
	}
}

func TestSourceSaveRejectsInvalidID(t *testing.T) {
	store := testStore(t)

	_, err := store.Sources().Save(t.Context(), domain.Source{ID: "not-a-uuid", Name: "bad"})
	if err == nil {
		t.Fatal("save source with invalid id: want error, got nil")
	}
}

func TestSourceDelete(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Sources()

	a := saveSource(t, store, "scans")
	b := saveSource(t, store, "archive")

	if err := repo.Delete(ctx, a.ID); err != nil {
		t.Fatalf("delete source: %v", err)
	}

	list, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list sources: %v", err)
	}
	if len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("after delete, sources = %+v, want only %q", list, b.ID)
	}

	if _, err := repo.Get(ctx, a.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("get deleted source: err = %v, want ports.ErrNotFound", err)
	}

	// Deleting a missing source is a no-op.
	if err := repo.Delete(ctx, a.ID); err != nil {
		t.Fatalf("delete missing source: %v", err)
	}
}

func TestSourceDeletePreservesBatchesAndDocuments(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()

	src := saveSource(t, store, "scans")
	batch := saveBatch(t, store, src.ID)
	doc := saveDocument(t, store, batch.ID, "invoice.pdf")

	if err := store.Sources().Delete(ctx, src.ID); err != nil {
		t.Fatalf("delete source: %v", err)
	}

	// The batch must survive, with its source reference cleared.
	got, err := store.Batches().Get(ctx, batch.ID)
	if err != nil {
		t.Fatalf("get batch after source delete: %v", err)
	}
	if got.SourceID != "" {
		t.Errorf("batch source_id = %q, want empty (set null)", got.SourceID)
	}

	// The document must survive.
	if _, err := store.Documents().Get(ctx, doc.ID); err != nil {
		t.Fatalf("get document after source delete: %v", err)
	}
}
