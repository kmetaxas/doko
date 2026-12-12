package app

import (
	"context"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// fakeClassifier returns a fixed result.
type fakeClassifier struct {
	result ports.ClassifyResult
	err    error
}

func (f *fakeClassifier) Classify(ctx context.Context, req ports.ClassifyRequest) (ports.ClassifyResult, error) {
	return f.result, f.err
}

func entity(name string) domain.Entity {
	return domain.Entity{ID: domain.NewID(), Name: name, Kind: domain.EntityPerson}
}

func TestClassificationServiceCleanApproval(t *testing.T) {
	d := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	svc := &ClassificationService{
		Classifier: &fakeClassifier{result: ports.ClassifyResult{
			Metadata:   domain.Metadata{DocumentType: "CCSS", Issuer: "CSSF", EntityID: "person-1", DocumentDate: &d},
			Confidence: 0.95,
		}},
		Model:         "test-model",
		PromptVersion: "v1",
		MinConfidence: 0.7,
	}

	outcome, err := svc.Classify(context.Background(), domain.NewID(), "some text", []domain.Entity{entity("person-1")})
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if outcome.NeedsReview {
		t.Fatalf("expected no review, got reasons %v", outcome.Reasons)
	}
	if outcome.Classification.Model != "test-model" || outcome.Classification.PromptVersion != "v1" {
		t.Fatalf("model/version not recorded: %+v", outcome.Classification)
	}
	if outcome.Classification.Status != domain.ClassificationProposed {
		t.Fatalf("status = %q", outcome.Classification.Status)
	}
}

func TestClassificationServiceUnknownOwnershipForcesReview(t *testing.T) {
	svc := &ClassificationService{
		Classifier: &fakeClassifier{result: ports.ClassifyResult{
			Metadata:   domain.Metadata{DocumentType: "CCSS"}, // EntityID empty
			Confidence: 0.99,
		}},
		MinConfidence: 0.7,
	}

	outcome, err := svc.Classify(context.Background(), domain.NewID(), "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.NeedsReview {
		t.Fatal("expected review for unknown ownership")
	}
	if !containsReason(outcome.Reasons, "unknown ownership") {
		t.Fatalf("reasons = %v", outcome.Reasons)
	}
}

func TestClassificationServiceLowConfidenceForcesReview(t *testing.T) {
	d := time.Now()
	svc := &ClassificationService{
		Classifier: &fakeClassifier{result: ports.ClassifyResult{
			Metadata:   domain.Metadata{DocumentType: "CCSS", EntityID: "person-1", DocumentDate: &d},
			Confidence: 0.2,
		}},
		MinConfidence: 0.7,
	}

	outcome, err := svc.Classify(context.Background(), domain.NewID(), "text", []domain.Entity{entity("person-1")})
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.NeedsReview {
		t.Fatal("expected review for low confidence")
	}
}

func TestClassificationServiceAmbiguityForcesReview(t *testing.T) {
	d := time.Now()
	svc := &ClassificationService{
		Classifier: &fakeClassifier{result: ports.ClassifyResult{
			Metadata:    domain.Metadata{DocumentType: "CCSS", EntityID: "person-1", DocumentDate: &d},
			Confidence:  0.9,
			Ambiguities: []string{"two possible issuers"},
		}},
		MinConfidence: 0.7,
	}

	outcome, err := svc.Classify(context.Background(), domain.NewID(), "text", []domain.Entity{entity("person-1")})
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.NeedsReview {
		t.Fatal("expected review for reported ambiguity")
	}
}

func containsReason(reasons []string, want string) bool {
	for _, r := range reasons {
		if r == want {
			return true
		}
	}
	return false
}

func TestClassifyDateFallsBackToCoveredPeriod(t *testing.T) {
	start := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	svc := &ClassificationService{
		Classifier: &fakeClassifier{result: ports.ClassifyResult{
			Metadata: domain.Metadata{
				DocumentType:  "insurance_card",
				EntityID:      "allianz",
				CoveredPeriod: &domain.Period{Start: start},
				// DocumentDate intentionally nil — the LLM found no issue date.
			},
			Confidence: 0.9,
		}},
		MinConfidence: 0.7,
	}

	outcome, err := svc.Classify(context.Background(), domain.NewID(), "text", nil)
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if outcome.Classification.Metadata.DocumentDate == nil {
		t.Fatal("expected a fallback document date")
	}
	if !outcome.Classification.Metadata.DocumentDate.Equal(start) {
		t.Fatalf("date = %v, want %v", outcome.Classification.Metadata.DocumentDate, start)
	}
	if outcome.NeedsReview {
		t.Fatalf("unexpected needs_review: %v", outcome.Reasons)
	}
}
