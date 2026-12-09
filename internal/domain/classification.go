package domain

import "time"

// ClassificationStatus is the review state of a classification proposal.
type ClassificationStatus string

const (
	ClassificationPending  ClassificationStatus = "pending"
	ClassificationProposed ClassificationStatus = "proposed"
	ClassificationApproved ClassificationStatus = "approved"
	ClassificationRejected ClassificationStatus = "rejected"
)

// Classification is a structured proposal produced by an AI provider. The
// classifier never returns an executable filesystem path; routing rules
// translate approved metadata into a destination.
type Classification struct {
	ID         ID
	DocumentID ID
	Metadata   Metadata

	// Evidence lists the page references and extracted text that support the
	// proposal.
	Evidence []string

	// Ambiguities lists conflicting or missing evidence that should trigger
	// review.
	Ambiguities []string

	Model         string
	PromptVersion string
	// Confidence is the provider-reported confidence, a weak signal only.
	Confidence float64

	Status    ClassificationStatus
	CreatedAt time.Time
}
