package postgres

import (
	"errors"
	"reflect"
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

func TestEntitySaveGetList(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Entities()

	saved, err := repo.Save(ctx, domain.Entity{
		Kind:        domain.EntityCompany,
		Name:        "Acme Bank",
		Aliases:     []string{"Acme", "Acme Banking"},
		Identifiers: []string{"DE89370400440532013000", "ACME-42"},
	})
	if err != nil {
		t.Fatalf("save entity: %v", err)
	}
	if saved.ID == "" {
		t.Fatal("saved entity has no id")
	}
	if saved.CreatedAt.IsZero() || saved.UpdatedAt.IsZero() {
		t.Fatalf("saved entity timestamps are unset: %+v", saved)
	}

	got, err := repo.Get(ctx, saved.ID)
	if err != nil {
		t.Fatalf("get entity: %v", err)
	}
	if got.ID != saved.ID || got.Kind != domain.EntityCompany || got.Name != "Acme Bank" {
		t.Errorf("get entity = %+v, want %+v", got, saved)
	}
	if !reflect.DeepEqual(got.Aliases, []string{"Acme", "Acme Banking"}) {
		t.Errorf("aliases = %#v, want [Acme Acme Banking]", got.Aliases)
	}
	if !reflect.DeepEqual(got.Identifiers, []string{"DE89370400440532013000", "ACME-42"}) {
		t.Errorf("identifiers = %#v, want the saved identifiers", got.Identifiers)
	}
	if !got.CreatedAt.Equal(saved.CreatedAt) {
		t.Errorf("created_at = %v, want %v", got.CreatedAt, saved.CreatedAt)
	}

	other := saveEntity(t, store, "Zeta Consulting")

	list, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list entities: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list returned %d entities, want 2", len(list))
	}
	// Ordered by name: "Acme Bank" before "Zeta Consulting".
	if list[0].ID != saved.ID || list[1].ID != other.ID {
		t.Errorf("list order = [%q %q], want [%q %q]", list[0].Name, list[1].Name, saved.Name, other.Name)
	}

	if _, err := repo.Get(ctx, domain.NewID()); !errors.Is(err, ports.ErrNotFound) {
		t.Errorf("get missing entity: err = %v, want ports.ErrNotFound", err)
	}
}

func TestEntitySaveUpdatesInPlace(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Entities()

	created := saveEntity(t, store, "Acme Bank")

	updated := created
	updated.Name = "Acme Bank (renamed)"
	updated.Aliases = []string{"Acme"}
	updated.Identifiers = []string{"ACME-99"}

	saved, err := repo.Save(ctx, updated)
	if err != nil {
		t.Fatalf("save entity again: %v", err)
	}
	if saved.ID != created.ID {
		t.Errorf("save changed the id: %q -> %q", created.ID, saved.ID)
	}
	if !saved.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("created_at changed on update: %v -> %v", created.CreatedAt, saved.CreatedAt)
	}
	if saved.UpdatedAt.Before(created.UpdatedAt) {
		t.Errorf("updated_at went backwards: %v -> %v", created.UpdatedAt, saved.UpdatedAt)
	}

	list, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list entities: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("save inserted a duplicate: %d entities, want 1", len(list))
	}
	if list[0].Name != "Acme Bank (renamed)" {
		t.Errorf("name = %q, want %q", list[0].Name, "Acme Bank (renamed)")
	}
	if !reflect.DeepEqual(list[0].Aliases, []string{"Acme"}) {
		t.Errorf("aliases = %#v, want [Acme]", list[0].Aliases)
	}
	if !reflect.DeepEqual(list[0].Identifiers, []string{"ACME-99"}) {
		t.Errorf("identifiers = %#v, want [ACME-99]", list[0].Identifiers)
	}
}

// saveEntity stores a company entity with the given name and returns it.
func saveEntity(t *testing.T, store *Store, name string) domain.Entity {
	t.Helper()

	entity, err := store.Entities().Save(t.Context(), domain.Entity{
		Kind: domain.EntityCompany,
		Name: name,
	})
	if err != nil {
		t.Fatalf("save entity %q: %v", name, err)
	}
	return entity
}
