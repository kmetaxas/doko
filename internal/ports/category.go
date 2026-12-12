package ports

import (
	"context"

	"github.com/kmetaxas/doko/internal/domain"
)

// CategoryRepository persists the filing category tree.
type CategoryRepository interface {
	Create(ctx context.Context, category domain.Category) (domain.Category, error)
	Get(ctx context.Context, id domain.ID) (domain.Category, error)
	List(ctx context.Context) ([]domain.Category, error)
	// Update persists a rename or reparent.
	Update(ctx context.Context, category domain.Category) error
	// Delete removes a category. It fails if the category still has children.
	Delete(ctx context.Context, id domain.ID) error
}
