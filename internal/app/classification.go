package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// ClassificationService turns raw AI output into a structured classification
// proposal and decides whether it needs human review. It is the deterministic
// authority over what the model proposes; the model's confidence is only one
// signal among several.
type ClassificationService struct {
	Classifier    ports.Classifier
	Model         string
	PromptVersion string
	// Categories supplies the filing category tree for the model to assign from.
	Categories *CategoryService
	// Entities persists the entity registry, so the model can auto-create new
	// entities.
	Entities ports.EntityRepository
	// MinConfidence is the provider-confidence threshold below which review is
	// always required.
	MinConfidence float64
}

// ClassificationOutcome is a proposal plus the review decision.
type ClassificationOutcome struct {
	Classification domain.Classification
	NeedsReview    bool
	Reasons        []string
}

// Classify produces a classification proposal for a document from its extracted
// text, the known entity registry, and the category tree.
func (s *ClassificationService) Classify(ctx context.Context, documentID domain.ID, extractedText string, entities []domain.Entity) (ClassificationOutcome, error) {
	categories, err := s.categoryRefs(ctx)
	if err != nil {
		return ClassificationOutcome{}, fmt.Errorf("classify: load categories: %w", err)
	}

	result, err := s.Classifier.Classify(ctx, ports.ClassifyRequest{
		ExtractedText: extractedText,
		Entities:      entities,
		Categories:    categories,
	})
	if err != nil {
		return ClassificationOutcome{}, fmt.Errorf("classify: %w", err)
	}

	if result.NewEntity != nil {
		entityID, err := s.resolveOrCreateEntity(ctx, result.NewEntity)
		if err != nil {
			return ClassificationOutcome{}, fmt.Errorf("classify: create entity: %w", err)
		}
		result.Metadata.EntityID = entityID
	}

	// Fall back to the covered-period start when the document has no explicit
	// issue date (e.g. an insurance card with only a validity period).
	if result.Metadata.DocumentDate == nil && result.Metadata.CoveredPeriod != nil {
		start := result.Metadata.CoveredPeriod.Start
		if !start.IsZero() {
			result.Metadata.DocumentDate = &start
		}
	}

	proposal := domain.Classification{
		ID:            domain.NewID(),
		DocumentID:    documentID,
		Metadata:      result.Metadata,
		Extra:         result.Extra,
		Evidence:      result.Evidence,
		Ambiguities:   result.Ambiguities,
		Model:         s.Model,
		PromptVersion: s.PromptVersion,
		Confidence:    result.Confidence,
		Status:        domain.ClassificationProposed,
		CreatedAt:     time.Now(),
	}

	reasons := reviewReasons(result)
	if result.Confidence < s.MinConfidence {
		reasons = append(reasons, fmt.Sprintf("low confidence %.2f", result.Confidence))
	}
	return ClassificationOutcome{
		Classification: proposal,
		NeedsReview:    len(reasons) > 0,
		Reasons:        reasons,
	}, nil
}

// reviewReasons lists the structural reasons a proposal requires human review.
// Ownership conflicts, missing evidence, and missing required fields all
// override the model's confidence.
func reviewReasons(result ports.ClassifyResult) []string {
	var reasons []string
	if len(result.Ambiguities) > 0 {
		reasons = append(reasons, "ambiguities reported")
	}
	if result.Metadata.EntityID == "" {
		reasons = append(reasons, "unknown ownership")
	}
	if result.Metadata.DocumentType == "" {
		reasons = append(reasons, "missing document type")
	}
	if result.Metadata.DocumentDate == nil {
		reasons = append(reasons, "missing document date")
	}
	return reasons
}

// categoryRefs loads the category tree as classifier references, or nil when
// no category service is configured.
func (s *ClassificationService) categoryRefs(ctx context.Context) ([]ports.CategoryRef, error) {
	if s.Categories == nil {
		return nil, nil
	}
	categories, err := s.Categories.WithPaths(ctx)
	if err != nil {
		return nil, err
	}
	refs := make([]ports.CategoryRef, 0, len(categories))
	for _, c := range categories {
		refs = append(refs, ports.CategoryRef{ID: c.ID, Path: c.Path, Name: c.Name})
	}
	return refs, nil
}

// resolveOrCreateEntity returns the ID of an entity with the proposed name,
// creating it if it does not already exist. Matching is case-insensitive, so a
// duplicate proposal (e.g. a variant spelling) reuses the existing entity.
func (s *ClassificationService) resolveOrCreateEntity(ctx context.Context, new *ports.NewEntity) (domain.ID, error) {
	name := strings.TrimSpace(new.Name)
	if name == "" {
		return "", nil
	}

	if s.Entities != nil {
		existing, err := s.Entities.List(ctx)
		if err != nil {
			return "", err
		}
		for _, e := range existing {
			if strings.EqualFold(strings.TrimSpace(e.Name), name) {
				return e.ID, nil
			}
		}
	}

	kind := new.Kind
	if kind != domain.EntityPerson && kind != domain.EntityCompany {
		kind = domain.EntityCompany
	}
	entity, err := s.Entities.Save(ctx, domain.Entity{
		ID:        domain.NewID(),
		Kind:      kind,
		Name:      name,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	})
	if err != nil {
		return "", err
	}
	return entity.ID, nil
}
