package app

import (
	"context"
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

type fakeCategoryRepo struct {
	categories map[domain.ID]domain.Category
}

func newFakeCategoryRepo() *fakeCategoryRepo {
	return &fakeCategoryRepo{categories: map[domain.ID]domain.Category{}}
}

func (f *fakeCategoryRepo) Create(ctx context.Context, c domain.Category) (domain.Category, error) {
	if c.ID == "" {
		c.ID = domain.NewID()
	}
	f.categories[c.ID] = c
	return c, nil
}
func (f *fakeCategoryRepo) Get(ctx context.Context, id domain.ID) (domain.Category, error) {
	c, ok := f.categories[id]
	if !ok {
		return domain.Category{}, ports.ErrNotFound
	}
	return c, nil
}
func (f *fakeCategoryRepo) List(ctx context.Context) ([]domain.Category, error) {
	var out []domain.Category
	for _, c := range f.categories {
		out = append(out, c)
	}
	return out, nil
}
func (f *fakeCategoryRepo) Update(ctx context.Context, c domain.Category) error {
	f.categories[c.ID] = c
	return nil
}
func (f *fakeCategoryRepo) Delete(ctx context.Context, id domain.ID) error {
	delete(f.categories, id)
	return nil
}

func TestCategoryPathNested(t *testing.T) {
	repo := newFakeCategoryRepo()
	finance, _ := repo.Create(context.Background(), domain.Category{Name: "Finance"})
	bank, _ := repo.Create(context.Background(), domain.Category{Name: "Bank", ParentID: finance.ID})
	statements, _ := repo.Create(context.Background(), domain.Category{Name: "Statements", ParentID: bank.ID})

	svc := &CategoryService{Categories: repo}
	path, err := svc.Path(context.Background(), statements.ID)
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	if path != "finance/bank/statements" {
		t.Fatalf("path = %q, want finance/bank/statements", path)
	}
}

func TestCategoryWithPaths(t *testing.T) {
	repo := newFakeCategoryRepo()
	finance, _ := repo.Create(context.Background(), domain.Category{Name: "Finance"})
	bank, _ := repo.Create(context.Background(), domain.Category{Name: "Bank", ParentID: finance.ID})

	svc := &CategoryService{Categories: repo}
	paths, err := svc.WithPaths(context.Background())
	if err != nil {
		t.Fatalf("WithPaths: %v", err)
	}
	if len(paths) != 2 {
		t.Fatalf("paths = %d, want 2", len(paths))
	}
	byID := map[domain.ID]string{}
	for _, p := range paths {
		byID[p.ID] = p.Path
	}
	if byID[finance.ID] != "finance" || byID[bank.ID] != "finance/bank" {
		t.Fatalf("paths = %v", byID)
	}
}

func TestCategoryPathMissing(t *testing.T) {
	svc := &CategoryService{Categories: newFakeCategoryRepo()}
	if _, err := svc.Path(context.Background(), "missing"); err == nil {
		t.Fatal("expected error for missing category")
	}
}
