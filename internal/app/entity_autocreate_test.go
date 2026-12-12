package app

import (
	"context"
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

func TestResolveOrCreateEntityCreatesNew(t *testing.T) {
	repo := &fakeEntityRepo{}
	svc := &ClassificationService{Entities: repo}

	id, err := svc.resolveOrCreateEntity(context.Background(), &ports.NewEntity{Name: "Barmer", Kind: domain.EntityCompany})
	if err != nil {
		t.Fatalf("resolveOrCreateEntity: %v", err)
	}
	if id == "" {
		t.Fatal("expected a new entity id")
	}
	if len(repo.entities) != 1 {
		t.Fatalf("entities = %d, want 1", len(repo.entities))
	}
	if repo.entities[0].Name != "Barmer" || repo.entities[0].Kind != domain.EntityCompany {
		t.Fatalf("entity = %+v", repo.entities[0])
	}
}

func TestResolveOrCreateEntityDedupes(t *testing.T) {
	existing := domain.Entity{ID: "barmer-id", Name: "Barmer", Kind: domain.EntityCompany}
	repo := &fakeEntityRepo{entities: []domain.Entity{existing}}
	svc := &ClassificationService{Entities: repo}

	// A variant spelling reuses the existing entity rather than creating a dup.
	id, err := svc.resolveOrCreateEntity(context.Background(), &ports.NewEntity{Name: "barmer", Kind: domain.EntityCompany})
	if err != nil {
		t.Fatalf("resolveOrCreateEntity: %v", err)
	}
	if id != "barmer-id" {
		t.Fatalf("id = %q, want existing barmer-id", id)
	}
	if len(repo.entities) != 1 {
		t.Fatalf("entities = %d, want 1 (no duplicate)", len(repo.entities))
	}
}

func TestResolveOrCreateEntityDefaultKind(t *testing.T) {
	repo := &fakeEntityRepo{}
	svc := &ClassificationService{Entities: repo}

	if _, err := svc.resolveOrCreateEntity(context.Background(), &ports.NewEntity{Name: "ACME", Kind: ""}); err != nil {
		t.Fatalf("resolveOrCreateEntity: %v", err)
	}
	if repo.entities[0].Kind != domain.EntityCompany {
		t.Fatalf("kind = %q, want company (default)", repo.entities[0].Kind)
	}
}

func TestResolveOrCreateEntityEmptyName(t *testing.T) {
	repo := &fakeEntityRepo{}
	svc := &ClassificationService{Entities: repo}

	id, err := svc.resolveOrCreateEntity(context.Background(), &ports.NewEntity{Name: "  "})
	if err != nil {
		t.Fatalf("resolveOrCreateEntity: %v", err)
	}
	if id != "" {
		t.Fatalf("id = %q, want empty", id)
	}
	if len(repo.entities) != 0 {
		t.Fatalf("entities = %d, want 0", len(repo.entities))
	}
}
