package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// ErrCategoryHasChildren is returned when deleting a category that still has
// children.
var ErrCategoryHasChildren = errors.New("postgres: category has children")

// CategoryRepository persists the filing category tree.
type CategoryRepository struct {
	pool *pgxpool.Pool
}

// NewCategoryRepository builds a category repository over a connection pool.
func NewCategoryRepository(pool *pgxpool.Pool) *CategoryRepository {
	return &CategoryRepository{pool: pool}
}

var _ ports.CategoryRepository = (*CategoryRepository)(nil)

const categoryColumns = `id, name, parent_id, created_at, updated_at`

// Create inserts a category. An empty ID is assigned, and zero timestamps are
// defaulted.
func (r *CategoryRepository) Create(ctx context.Context, category domain.Category) (domain.Category, error) {
	if err := ensureID(&category.ID); err != nil {
		return domain.Category{}, err
	}
	if category.CreatedAt.IsZero() {
		category.CreatedAt = time.Now().UTC()
	}
	category.UpdatedAt = category.CreatedAt

	const query = `
insert into categories (id, name, parent_id, created_at, updated_at)
values ($1, $2, $3, $4, $5)
returning ` + categoryColumns

	row := r.pool.QueryRow(ctx, query,
		string(category.ID),
		category.Name,
		nullableID(category.ParentID),
		category.CreatedAt,
		category.UpdatedAt,
	)
	created, err := scanCategory(row)
	if err != nil {
		return domain.Category{}, fmt.Errorf("postgres: create category: %w", err)
	}
	return created, nil
}

// Get returns a category by id, or ports.ErrNotFound.
func (r *CategoryRepository) Get(ctx context.Context, id domain.ID) (domain.Category, error) {
	row := r.pool.QueryRow(ctx, `select `+categoryColumns+` from categories where id = $1`, string(id))
	category, err := scanCategory(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Category{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.Category{}, fmt.Errorf("postgres: get category: %w", err)
	}
	return category, nil
}

// List returns all categories ordered by name.
func (r *CategoryRepository) List(ctx context.Context) ([]domain.Category, error) {
	rows, err := r.pool.Query(ctx, `select `+categoryColumns+` from categories order by name`)
	if err != nil {
		return nil, fmt.Errorf("postgres: list categories: %w", err)
	}
	defer rows.Close()

	var categories []domain.Category
	for rows.Next() {
		category, err := scanCategory(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan category: %w", err)
		}
		categories = append(categories, category)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list categories: %w", err)
	}
	return categories, nil
}

// Update persists a rename or reparent.
func (r *CategoryRepository) Update(ctx context.Context, category domain.Category) error {
	const query = `update categories set name = $2, parent_id = $3, updated_at = now() where id = $1`

	tag, err := r.pool.Exec(ctx, query, string(category.ID), category.Name, nullableID(category.ParentID))
	if err != nil {
		return fmt.Errorf("postgres: update category: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return nil
}

// Delete removes a category. It returns ErrCategoryHasChildren when the
// category still has children.
func (r *CategoryRepository) Delete(ctx context.Context, id domain.ID) error {
	var childCount int
	if err := r.pool.QueryRow(ctx, `select count(*) from categories where parent_id = $1`, string(id)).Scan(&childCount); err != nil {
		return fmt.Errorf("postgres: count category children: %w", err)
	}
	if childCount > 0 {
		return ErrCategoryHasChildren
	}

	tag, err := r.pool.Exec(ctx, `delete from categories where id = $1`, string(id))
	if err != nil {
		return fmt.Errorf("postgres: delete category: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrNotFound
	}
	return nil
}

func scanCategory(row rowScanner) (domain.Category, error) {
	var (
		category domain.Category
		id       string
		parentID *string
	)
	if err := row.Scan(&id, &category.Name, &parentID, &category.CreatedAt, &category.UpdatedAt); err != nil {
		return domain.Category{}, err
	}
	category.ID = domain.ID(id)
	if parentID != nil {
		category.ParentID = domain.ID(*parentID)
	}
	return category, nil
}

// nullableID returns a *string for the given id, or nil for an empty id.
func nullableID(id domain.ID) *string {
	if id == "" {
		return nil
	}
	s := string(id)
	return &s
}
