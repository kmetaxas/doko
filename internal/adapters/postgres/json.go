package postgres

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

// rowScanner is satisfied by both pgx.Row and pgx.Rows, which lets a single
// scan function serve Get (QueryRow) and List (Rows) queries.
type rowScanner interface {
	Scan(dest ...any) error
}

// ensureID assigns a new identifier when id is empty and validates it
// otherwise, so an invalid identifier fails before it reaches the database.
func ensureID(id *domain.ID) error {
	if *id == "" {
		*id = domain.NewID()
		return nil
	}
	if _, err := domain.ParseID(string(*id)); err != nil {
		return fmt.Errorf("postgres: invalid id %q: %w", *id, err)
	}
	return nil
}

// encodeStrings renders a string slice as JSON for a jsonb column. A nil slice
// is stored as an empty JSON array so the column can stay NOT NULL.
func encodeStrings(values []string) ([]byte, error) {
	if values == nil {
		return []byte("[]"), nil
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return nil, fmt.Errorf("postgres: encode string list: %w", err)
	}
	return encoded, nil
}

// decodeStrings reads a JSON array of strings from a jsonb column. A nil or
// JSON null value decodes to an empty slice.
func decodeStrings(raw []byte) ([]string, error) {
	if len(raw) == 0 {
		return []string{}, nil
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("postgres: decode string list: %w", err)
	}
	if values == nil {
		return []string{}, nil
	}
	return values, nil
}

// encodeStringMap renders a string map as JSON for a jsonb column. A nil
// map is stored as an empty JSON object so the column can stay NOT NULL.
func encodeStringMap(m map[string]string) ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("postgres: encode string map: %w", err)
	}
	return encoded, nil
}

// decodeStringMap reads a JSON object with string values from a jsonb
// column. A nil value decodes to an empty map.
func decodeStringMap(raw []byte) (map[string]string, error) {
	if len(raw) == 0 {
		return map[string]string{}, nil
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("postgres: decode string map: %w", err)
	}
	if m == nil {
		return map[string]string{}, nil
	}
	return m, nil
}

// encodeExtra renders ad-hoc, schema-less metadata as JSON for a jsonb column.
// A nil map is stored as an empty JSON object so the column can stay NOT NULL.
func encodeExtra(extra map[string]any) ([]byte, error) {
	if extra == nil {
		return []byte("{}"), nil
	}
	encoded, err := json.Marshal(extra)
	if err != nil {
		return nil, fmt.Errorf("postgres: encode extra metadata: %w", err)
	}
	return encoded, nil
}

// decodeExtra reads a JSON object of ad-hoc metadata from a jsonb column. An
// empty or JSON null value decodes to an empty map.
func decodeExtra(raw []byte) (map[string]any, error) {
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var extra map[string]any
	if err := json.Unmarshal(raw, &extra); err != nil {
		return nil, fmt.Errorf("postgres: decode extra metadata: %w", err)
	}
	if extra == nil {
		return map[string]any{}, nil
	}
	return extra, nil
}

// encodeDuration renders a duration in its canonical Go form ("30s", "5m0s").
func encodeDuration(d time.Duration) string {
	return d.String()
}

// decodeDuration parses a duration stored by encodeDuration.
func decodeDuration(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("postgres: decode duration %q: %w", s, err)
	}
	return parsed, nil
}

// metadataJSON is the stable JSON representation of domain.Metadata used by
// jsonb columns. Field names are snake_case so stored documents stay readable
// and independent of Go identifier casing.
type metadataJSON struct {
	DocumentType  string      `json:"document_type,omitempty"`
	Issuer        string      `json:"issuer,omitempty"`
	EntityID      string      `json:"entity_id,omitempty"`
	CategoryID    string      `json:"category_id,omitempty"`
	DocumentDate  *string     `json:"document_date,omitempty"`
	CoveredPeriod *periodJSON `json:"covered_period,omitempty"`
	TaxYear       int         `json:"tax_year,omitempty"`
	References    []string    `json:"references,omitempty"`
	Language      string      `json:"language,omitempty"`
	Title         string      `json:"title,omitempty"`
	Description   string      `json:"description,omitempty"`
}

// periodJSON is the JSON representation of domain.Period.
type periodJSON struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// encodeMetadata renders metadata as JSON for a jsonb column.
func encodeMetadata(m domain.Metadata) ([]byte, error) {
	stored := metadataJSON{
		DocumentType: m.DocumentType,
		Issuer:       m.Issuer,
		EntityID:     string(m.EntityID),
		CategoryID:   string(m.CategoryID),
		TaxYear:      m.TaxYear,
		References:   m.References,
		Language:     m.Language,
		Title:        m.Title,
		Description:  m.Description,
	}
	if m.DocumentDate != nil {
		formatted := formatTime(*m.DocumentDate)
		stored.DocumentDate = &formatted
	}
	if m.CoveredPeriod != nil {
		stored.CoveredPeriod = &periodJSON{
			Start: formatTime(m.CoveredPeriod.Start),
			End:   formatTime(m.CoveredPeriod.End),
		}
	}

	encoded, err := json.Marshal(stored)
	if err != nil {
		return nil, fmt.Errorf("postgres: encode metadata: %w", err)
	}
	return encoded, nil
}

// decodeMetadata parses metadata previously written by encodeMetadata. An empty
// or JSON null value decodes to zero metadata.
func decodeMetadata(raw []byte) (domain.Metadata, error) {
	if len(raw) == 0 {
		return domain.Metadata{}, nil
	}
	var stored metadataJSON
	if err := json.Unmarshal(raw, &stored); err != nil {
		return domain.Metadata{}, fmt.Errorf("postgres: decode metadata: %w", err)
	}

	metadata := domain.Metadata{
		DocumentType: stored.DocumentType,
		Issuer:       stored.Issuer,
		EntityID:     domain.ID(stored.EntityID),
		CategoryID:   domain.ID(stored.CategoryID),
		TaxYear:      stored.TaxYear,
		References:   stored.References,
		Language:     stored.Language,
		Title:        stored.Title,
		Description:  stored.Description,
	}
	if stored.DocumentDate != nil {
		parsed, err := parseTime(*stored.DocumentDate)
		if err != nil {
			return domain.Metadata{}, fmt.Errorf("postgres: decode metadata document_date: %w", err)
		}
		metadata.DocumentDate = &parsed
	}
	if stored.CoveredPeriod != nil {
		start, err := parseTime(stored.CoveredPeriod.Start)
		if err != nil {
			return domain.Metadata{}, fmt.Errorf("postgres: decode metadata covered_period start: %w", err)
		}
		end, err := parseTime(stored.CoveredPeriod.End)
		if err != nil {
			return domain.Metadata{}, fmt.Errorf("postgres: decode metadata covered_period end: %w", err)
		}
		metadata.CoveredPeriod = &domain.Period{Start: start, End: end}
	}
	return metadata, nil
}

// formatTime renders a timestamp in UTC using RFC 3339 with nanoseconds.
func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

// parseTime parses a timestamp written by formatTime.
func parseTime(s string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse timestamp %q: %w", s, err)
	}
	return parsed, nil
}
