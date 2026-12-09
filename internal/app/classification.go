package app

import (
	"context"
	"fmt"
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
// text and the known entity registry.
func (s *ClassificationService) Classify(ctx context.Context, documentID domain.ID, extractedText string, entities []domain.Entity) (ClassificationOutcome, error) {
	result, err := s.Classifier.Classify(ctx, ports.ClassifyRequest{
		ExtractedText: extractedText,
		Entities:      entities,
	})
	if err != nil {
		return ClassificationOutcome{}, fmt.Errorf("classify: %w", err)
	}

	proposal := domain.Classification{
		ID:            domain.NewID(),
		DocumentID:    documentID,
		Metadata:      result.Metadata,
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
