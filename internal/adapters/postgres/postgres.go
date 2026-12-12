// Package postgres implements Doko's persistence ports on top of PostgreSQL.
//
// The adapter uses pgx and pgxpool (both pure Go, no CGO). It stores the domain
// entities declared in internal/domain and satisfies ports.SourceRepository,
// ports.IngestionRepository, ports.BatchRepository and
// ports.DocumentRepository.
//
// Schema migrations are embedded SQL files under migrations/ and are applied by
// Store.Migrate in filename order. Identifiers are stored as text holding the
// domain's UUID strings; see migrations/0001_init.up.sql for the full
// conventions.
package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Config configures a Store.
type Config struct {
	// URL is a PostgreSQL connection string, for example
	// "postgres://doko:doko@localhost:5432/doko?sslmode=disable".
	URL string

	// MaxConns caps the connection pool size. Zero keeps the pgx default.
	MaxConns int32
}

// Store owns a PostgreSQL connection pool and hands out the repositories that
// implement the persistence ports. A Store is safe for concurrent use.
type Store struct {
	pool *pgxpool.Pool
}

// Open connects to PostgreSQL and verifies the connection. It does not apply
// migrations; call Migrate for that.
func Open(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.URL == "" {
		return nil, fmt.Errorf("postgres: database url is required")
	}

	poolCfg, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("postgres: parse database url: %w", err)
	}
	if cfg.MaxConns > 0 {
		poolCfg.MaxConns = cfg.MaxConns
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: ping: %w", err)
	}

	return &Store{pool: pool}, nil
}

// Close releases the connection pool.
func (s *Store) Close() { s.pool.Close() }

// Pool exposes the underlying pool. Repositories and tests that need direct
// access to SQL use it; application code should prefer the repositories.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// Sources returns the source repository.
func (s *Store) Sources() *SourceRepository { return NewSourceRepository(s.pool) }

// Ingestions returns the ingestion repository.
func (s *Store) Ingestions() *IngestionRepository { return NewIngestionRepository(s.pool) }

// Batches returns the scan batch repository.
func (s *Store) Batches() *BatchRepository { return NewBatchRepository(s.pool) }

// Documents returns the document repository.
func (s *Store) Documents() *DocumentRepository { return NewDocumentRepository(s.pool) }

// Assets returns the asset metadata repository.
func (s *Store) Assets() *AssetRepository { return NewAssetRepository(s.pool) }

// Search returns the search repository.
func (s *Store) Search() *SearchRepository { return NewSearchRepository(s.pool) }

// Categories returns the category repository.
func (s *Store) Categories() *CategoryRepository { return NewCategoryRepository(s.pool) }

// Entities returns the entity registry repository.
func (s *Store) Entities() *EntityRepository { return NewEntityRepository(s.pool) }

// Pages returns the source page repository.
func (s *Store) Pages() *SourcePageRepository { return NewSourcePageRepository(s.pool) }

// Classifications returns the classification repository.
func (s *Store) Classifications() *ClassificationRepository {
	return NewClassificationRepository(s.pool)
}
