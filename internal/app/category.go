package app

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// CategoryService manages the filing category tree and computes nested paths.
type CategoryService struct {
	Categories ports.CategoryRepository
}

// Create adds a category.
func (s *CategoryService) Create(ctx context.Context, category domain.Category) (domain.Category, error) {
	return s.Categories.Create(ctx, category)
}

// Update renames or reparents a category.
func (s *CategoryService) Update(ctx context.Context, category domain.Category) error {
	return s.Categories.Update(ctx, category)
}

// Delete removes a category.
func (s *CategoryService) Delete(ctx context.Context, id domain.ID) error {
	return s.Categories.Delete(ctx, id)
}

// CategoryWithPath is a category plus its full nested path (sanitized
// segments joined by "/").
type CategoryWithPath struct {
	ID       domain.ID
	Name     string
	ParentID domain.ID
	Path     string
}

// Path returns the full nested path of a category (ancestors then self).
func (s *CategoryService) Path(ctx context.Context, id domain.ID) (string, error) {
	categories, err := s.Categories.List(ctx)
	if err != nil {
		return "", err
	}
	byID := make(map[domain.ID]domain.Category, len(categories))
	for _, c := range categories {
		byID[c.ID] = c
	}
	category, ok := byID[id]
	if !ok {
		return "", ports.ErrNotFound
	}
	return categoryPath(category, byID)
}

// WithPaths returns every category with its nested path, ordered by path.
func (s *CategoryService) WithPaths(ctx context.Context) ([]CategoryWithPath, error) {
	categories, err := s.Categories.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[domain.ID]domain.Category, len(categories))
	for _, c := range categories {
		byID[c.ID] = c
	}

	out := make([]CategoryWithPath, 0, len(categories))
	for _, c := range categories {
		path, err := categoryPath(c, byID)
		if err != nil {
			return nil, err
		}
		out = append(out, CategoryWithPath{ID: c.ID, Name: c.Name, ParentID: c.ParentID, Path: path})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// categoryPath builds the nested path for a category by walking its ancestors.
func categoryPath(category domain.Category, byID map[domain.ID]domain.Category) (string, error) {
	var names []string
	cur := category
	for {
		names = append([]string{cur.Name}, names...)
		if cur.ParentID == "" {
			break
		}
		parent, ok := byID[cur.ParentID]
		if !ok {
			return "", fmt.Errorf("category %q has missing parent %q", category.ID, cur.ParentID)
		}
		cur = parent
	}

	segments := make([]string, 0, len(names))
	for _, n := range names {
		segments = append(segments, domain.SanitizeSegment(n))
	}
	return strings.Join(segments, "/"), nil
}
