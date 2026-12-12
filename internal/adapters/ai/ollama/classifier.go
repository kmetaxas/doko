package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// promptVersion identifies the classification prompt and its output contract.
// Bump it whenever the prompt or the JSON schema changes so stored results and
// evaluations can be attributed to a known prompt revision.
const promptVersion = "doko.classify.v4"

// dateLayout is the only date format the classifier accepts from the model.
const dateLayout = "2006-01-02"

// Compile-time assertions that Client satisfies the AI ports.
var (
	_ ports.Classifier = (*Client)(nil)
	_ ports.Embedder   = (*Client)(nil)
)

// chatRequest is the non-streaming /api/chat request body.
type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
	Format   string        `json:"format"`
	Options  *chatOptions  `json:"options,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatOptions pins temperature so repeated classifications of the same text
// with the same model are as stable as the model allows.
type chatOptions struct {
	Temperature float64 `json:"temperature"`
}

type chatResponse struct {
	Message chatMessage `json:"message"`
	Done    bool        `json:"done"`
}

// classification is the JSON object the model is instructed to emit. Date
// fields are strings because they may be null; they are parsed separately.
type classification struct {
	DocumentType       string         `json:"document_type"`
	Issuer             string         `json:"issuer"`
	Entity             string         `json:"entity"`
	EntityKind         string         `json:"entity_kind"`
	EntityIsNew        bool           `json:"entity_is_new"`
	Category           string         `json:"category"`
	DocumentDate       string         `json:"document_date"`
	CoveredPeriodStart string         `json:"covered_period_start"`
	CoveredPeriodEnd   string         `json:"covered_period_end"`
	TaxYear            int            `json:"tax_year"`
	References         []string       `json:"references"`
	Language           string         `json:"language"`
	Title              string         `json:"title"`
	Description        string         `json:"description"`
	Extra              map[string]any `json:"extra"`
	Confidence         float64        `json:"confidence"`
	Evidence           []string       `json:"evidence"`
	Ambiguities        []string       `json:"ambiguities"`
}

// Classify asks the chat model to propose structured metadata for a document.
//
// The model's raw JSON output is always returned in Raw, even on error. A parse
// failure yields an error rather than partially fabricated metadata. An entity
// name the model cannot resolve against req.Entities leaves Metadata.EntityID
// empty, which upstream treats as "ownership unknown, needs review".
func (c *Client) Classify(ctx context.Context, req ports.ClassifyRequest) (ports.ClassifyResult, error) {
	if strings.TrimSpace(c.chatModel) == "" {
		return ports.ClassifyResult{}, errors.New("ollama: classify: chat model is empty")
	}

	payload := chatRequest{
		Model:    c.chatModel,
		Messages: []chatMessage{{Role: "user", Content: buildPrompt(req)}},
		Stream:   false,
		Format:   "json",
		Options:  &chatOptions{Temperature: 0},
	}

	data, err := c.postJSON(ctx, "/api/chat", payload)
	if err != nil {
		return ports.ClassifyResult{}, err
	}

	var envelope chatResponse
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ports.ClassifyResult{}, fmt.Errorf("ollama: classify: decode chat envelope: %w", err)
	}

	raw := envelope.Message.Content
	result := ports.ClassifyResult{Raw: raw}
	if strings.TrimSpace(raw) == "" {
		return result, errors.New("ollama: classify: model returned empty content")
	}

	var out classification
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return result, fmt.Errorf("ollama: classify: decode model output: %w", err)
	}

	metadata, err := out.metadata(req.Entities, req.Categories)
	if err != nil {
		return result, fmt.Errorf("ollama: classify: %w", err)
	}

	result.Metadata = metadata
	result.Confidence = out.Confidence
	result.Evidence = trimAll(out.Evidence)
	result.Ambiguities = trimAll(out.Ambiguities)
	result.Extra = out.Extra

	if out.EntityIsNew && strings.TrimSpace(out.Entity) != "" {
		result.NewEntity = &ports.NewEntity{
			Name: strings.TrimSpace(out.Entity),
			Kind: domain.EntityKind(strings.TrimSpace(out.EntityKind)),
		}
		// The caller assigns the ID after creating the entity.
		result.Metadata.EntityID = ""
	}
	return result, nil
}

// metadata converts the model's JSON shape into domain.Metadata. Empty or null
// dates become nil (or a zero bound inside a partial period); malformed dates
// are an error.
func (o classification) metadata(entities []domain.Entity, categories []ports.CategoryRef) (domain.Metadata, error) {
	meta := domain.Metadata{
		DocumentType: strings.TrimSpace(o.DocumentType),
		Issuer:       strings.TrimSpace(o.Issuer),
		TaxYear:      o.TaxYear,
		References:   trimAll(o.References),
		Language:     strings.TrimSpace(o.Language),
		Title:        strings.TrimSpace(o.Title),
		Description:  strings.TrimSpace(o.Description),
		EntityID:     resolveEntity(o.Entity, entities),
		CategoryID:   resolveCategory(o.Category, categories),
	}

	documentDate, err := parseDate("document_date", o.DocumentDate)
	if err != nil {
		return domain.Metadata{}, err
	}
	meta.DocumentDate = documentDate

	start, err := parseDate("covered_period_start", o.CoveredPeriodStart)
	if err != nil {
		return domain.Metadata{}, err
	}
	end, err := parseDate("covered_period_end", o.CoveredPeriodEnd)
	if err != nil {
		return domain.Metadata{}, err
	}
	if start != nil || end != nil {
		period := &domain.Period{}
		if start != nil {
			period.Start = *start
		}
		if end != nil {
			period.End = *end
		}
		meta.CoveredPeriod = period
	}

	return meta, nil
}

// parseDate parses a YYYY-MM-DD date. Blank values and the literal "null" are
// treated as absent and return nil.
func parseDate(field, value string) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "null") {
		return nil, nil
	}
	parsed, err := time.Parse(dateLayout, value)
	if err != nil {
		return nil, fmt.Errorf("%s %q is not %s: %w", field, value, dateLayout, err)
	}
	return &parsed, nil
}

// resolveEntity maps a model-reported entity name to a registered entity ID by
// matching names and aliases case-insensitively. No match returns the zero ID.
func resolveEntity(name string, entities []domain.Entity) domain.ID {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	for _, entity := range entities {
		if strings.EqualFold(strings.TrimSpace(entity.Name), name) {
			return entity.ID
		}
		for _, alias := range entity.Aliases {
			if strings.EqualFold(strings.TrimSpace(alias), name) {
				return entity.ID
			}
		}
	}
	return ""
}

// resolveCategory maps a model-reported category (name or full path) to a
// category ID by case-insensitive match. No match returns the zero ID.
func resolveCategory(value string, categories []ports.CategoryRef) domain.ID {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	for _, c := range categories {
		if strings.EqualFold(c.Path, value) || strings.EqualFold(c.Name, value) {
			return c.ID
		}
	}
	return ""
}

// trimAll trims each element and drops blanks. It returns nil for no values so
// empty arrays stay distinguishable from absent ones only by omission.
func trimAll(values []string) []string {
	var trimmed []string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			trimmed = append(trimmed, value)
		}
	}
	return trimmed
}
