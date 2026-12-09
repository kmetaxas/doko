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

// entityColumns is the column list every entity query selects, in the order
// scanEntity expects.
const entityColumns = `id, kind, name, aliases, identifiers, created_at, updated_at`

// EntityRepository persists domain.Entity values in the entities table.
type EntityRepository struct {
	pool *pgxpool.Pool
}

// NewEntityRepository builds an entity repository over a connection pool.
func NewEntityRepository(pool *pgxpool.Pool) *EntityRepository {
	return &EntityRepository{pool: pool}
}

var _ ports.EntityRepository = (*EntityRepository)(nil)

// Save inserts an entity or replaces the stored row for its id. An empty ID is
// assigned a new identifier. The original created_at is preserved on update;
// updated_at is stamped with the current time.
func (r *EntityRepository) Save(ctx context.Context, entity domain.Entity) (domain.Entity, error) {
	if err := ensureID(&entity.ID); err != nil {
		return domain.Entity{}, err
	}
	aliases, err := encodeStrings(entity.Aliases)
	if err != nil {
		return domain.Entity{}, err
	}
	identifiers, err := encodeStrings(entity.Identifiers)
	if err != nil {
		return domain.Entity{}, err
	}

	now := time.Now().UTC()
	if entity.CreatedAt.IsZero() {
		entity.CreatedAt = now
	}
	entity.UpdatedAt = now

	const query = `
insert into entities (id, kind, name, aliases, identifiers, created_at, updated_at)
values ($1, $2, $3, $4, $5, $6, $7)
on conflict (id) do update set
    kind = excluded.kind,
    name = excluded.name,
    aliases = excluded.aliases,
    identifiers = excluded.identifiers,
    created_at = entities.created_at,
    updated_at = excluded.updated_at
returning ` + entityColumns

	saved, err := scanEntity(r.pool.QueryRow(ctx, query,
		string(entity.ID),
		string(entity.Kind),
		entity.Name,
		aliases,
		identifiers,
		entity.CreatedAt,
		entity.UpdatedAt,
	))
	if err != nil {
		return domain.Entity{}, fmt.Errorf("postgres: save entity: %w", err)
	}
	return saved, nil
}

// Get returns the entity with the given id, or ports.ErrNotFound.
func (r *EntityRepository) Get(ctx context.Context, id domain.ID) (domain.Entity, error) {
	query := `select ` + entityColumns + ` from entities where id = $1`

	entity, err := scanEntity(r.pool.QueryRow(ctx, query, string(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Entity{}, ports.ErrNotFound
	}
	if err != nil {
		return domain.Entity{}, fmt.Errorf("postgres: get entity: %w", err)
	}
	return entity, nil
}

// List returns every entity ordered by name, then id.
func (r *EntityRepository) List(ctx context.Context) ([]domain.Entity, error) {
	query := `select ` + entityColumns + ` from entities order by name, id`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("postgres: list entities: %w", err)
	}
	defer rows.Close()

	entities := make([]domain.Entity, 0)
	for rows.Next() {
		entity, err := scanEntity(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan entity: %w", err)
		}
		entities = append(entities, entity)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list entities: %w", err)
	}
	return entities, nil
}

// scanEntity reads one entities row.
func scanEntity(row rowScanner) (domain.Entity, error) {
	var (
		entity      domain.Entity
		id          string
		kind        string
		aliases     []byte
		identifiers []byte
	)

	if err := row.Scan(
		&id,
		&kind,
		&entity.Name,
		&aliases,
		&identifiers,
		&entity.CreatedAt,
		&entity.UpdatedAt,
	); err != nil {
		return domain.Entity{}, err
	}

	entity.ID = domain.ID(id)
	entity.Kind = domain.EntityKind(kind)

	decodedAliases, err := decodeStrings(aliases)
	if err != nil {
		return domain.Entity{}, err
	}
	entity.Aliases = decodedAliases

	decodedIdentifiers, err := decodeStrings(identifiers)
	if err != nil {
		return domain.Entity{}, err
	}
	entity.Identifiers = decodedIdentifiers
	return entity, nil
}
