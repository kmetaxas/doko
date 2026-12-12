package postgres

import (
	"errors"
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

func TestCategoryCRUD(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	repo := store.Categories()

	root, err := repo.Create(ctx, domain.Category{Name: "Finance"})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	if root.ID == "" {
		t.Fatal("created category has no id")
	}
	if root.ParentID != "" {
		t.Fatalf("root parent = %q, want empty", root.ParentID)
	}

	child, err := repo.Create(ctx, domain.Category{Name: "Bank", ParentID: root.ID})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	if child.ParentID != root.ID {
		t.Fatalf("child parent = %q, want %q", child.ParentID, root.ID)
	}

	// List returns both.
	all, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("list = %d, want 2", len(all))
	}

	// Rename.
	if err := repo.Update(ctx, domain.Category{ID: root.ID, Name: "Finances", ParentID: ""}); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, err := repo.Get(ctx, root.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name != "Finances" {
		t.Fatalf("name = %q, want Finances", got.Name)
	}

	// Delete a parent with children fails.
	if err := repo.Delete(ctx, root.ID); !errors.Is(err, ErrCategoryHasChildren) {
		t.Fatalf("delete parent: err = %v, want ErrCategoryHasChildren", err)
	}

	// Delete the child, then the parent succeeds.
	if err := repo.Delete(ctx, child.ID); err != nil {
		t.Fatalf("delete child: %v", err)
	}
	if err := repo.Delete(ctx, root.ID); err != nil {
		t.Fatalf("delete root: %v", err)
	}
	if _, err := repo.Get(ctx, root.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("get deleted: err = %v, want ErrNotFound", err)
	}
}
