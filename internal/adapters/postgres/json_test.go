package postgres

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
)

func TestMetadataJSONRoundTrip(t *testing.T) {
	documentDate := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	period := domain.Period{
		Start: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		End:   time.Date(2024, 3, 31, 0, 0, 0, 0, time.UTC),
	}
	want := domain.Metadata{
		DocumentType:  "statement",
		Issuer:        "Acme Bank",
		EntityID:      domain.NewID(),
		CategoryID:    domain.NewID(),
		DocumentDate:  &documentDate,
		CoveredPeriod: &period,
		TaxYear:       2024,
		References:    []string{"invoice 42", "contract 7"},
		Language:      "en",
		Title:         "March statement",
		Description:   "Monthly account statement",
	}

	encoded, err := encodeMetadata(want)
	if err != nil {
		t.Fatalf("encode metadata: %v", err)
	}
	if !json.Valid(encoded) {
		t.Fatalf("encoded metadata is not valid JSON: %s", encoded)
	}
	// Stored keys are snake_case so the jsonb documents stay readable.
	for _, key := range []string{"document_type", "covered_period", "document_date", "entity_id", "category_id"} {
		if !strings.Contains(string(encoded), `"`+key+`"`) {
			t.Errorf("encoded metadata lacks key %q: %s", key, encoded)
		}
	}

	got, err := decodeMetadata(encoded)
	if err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("metadata round trip mismatch:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestMetadataJSONRoundTripEmpty(t *testing.T) {
	encoded, err := encodeMetadata(domain.Metadata{})
	if err != nil {
		t.Fatalf("encode metadata: %v", err)
	}

	got, err := decodeMetadata(encoded)
	if err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if !reflect.DeepEqual(got, domain.Metadata{}) {
		t.Errorf("empty metadata round trip = %#v, want zero value", got)
	}
}

func TestDecodeMetadataToleratesNullAndUnknownFields(t *testing.T) {
	for _, raw := range [][]byte{nil, []byte(`null`), []byte(`{}`), []byte(`{"unexpected":true}`)} {
		got, err := decodeMetadata(raw)
		if err != nil {
			t.Fatalf("decode metadata %q: %v", raw, err)
		}
		if !reflect.DeepEqual(got, domain.Metadata{}) {
			t.Errorf("decode metadata %q = %#v, want zero value", raw, got)
		}
	}
}

func TestDecodeMetadataRejectsBadTimestamp(t *testing.T) {
	_, err := decodeMetadata([]byte(`{"document_date":"not-a-time"}`))
	if err == nil {
		t.Fatal("decode metadata with bad document_date: want error, got nil")
	}
}

func TestStringListRoundTrip(t *testing.T) {
	tests := map[string][]string{
		"nil":         nil,
		"empty":       {},
		"single":      {"*.pdf"},
		"multiple":    {"*.pdf", "*.jpg", "**/*.tiff"},
		"with spaces": {"a file with spaces.pdf"},
	}

	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			encoded, err := encodeStrings(want)
			if err != nil {
				t.Fatalf("encode strings: %v", err)
			}
			if !json.Valid(encoded) {
				t.Fatalf("encoded strings are not valid JSON: %s", encoded)
			}

			got, err := decodeStrings(encoded)
			if err != nil {
				t.Fatalf("decode strings: %v", err)
			}

			// Nil and empty both decode to an empty slice; the JSON column
			// must never contain a null list.
			if len(want) == 0 {
				if len(got) != 0 {
					t.Fatalf("decode strings = %#v, want empty", got)
				}
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("strings round trip = %#v, want %#v", got, want)
			}
		})
	}
}

func TestDecodeStringsRejectsNonArray(t *testing.T) {
	if _, err := decodeStrings([]byte(`{"include":["*.pdf"]}`)); err == nil {
		t.Fatal("decode strings from object: want error, got nil")
	}
}

func TestExtraRoundTrip(t *testing.T) {
	tests := map[string]map[string]any{
		"nil":   nil,
		"empty": {},
		"flat": {
			"account_number": "DE00 1234 5678",
			"policy_number":  "P-9001",
			"amount_due":     1234.56,
			"overdue":        true,
		},
		"nested": {
			"parties": map[string]any{"issuer": "Acme", "counterparty": "Jane"},
			"terms":   []any{"net-30", "annual"},
		},
	}

	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			encoded, err := encodeExtra(want)
			if err != nil {
				t.Fatalf("encode extra: %v", err)
			}
			if !json.Valid(encoded) {
				t.Fatalf("encoded extra is not valid JSON: %s", encoded)
			}
			if len(want) == 0 && string(encoded) != "{}" {
				t.Errorf("encode extra = %s, want empty object", encoded)
			}

			got, err := decodeExtra(encoded)
			if err != nil {
				t.Fatalf("decode extra: %v", err)
			}
			if len(want) == 0 {
				if len(got) != 0 {
					t.Fatalf("decode extra = %#v, want empty", got)
				}
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("extra round trip = %#v, want %#v", got, want)
			}
		})
	}
}

func TestDecodeExtraToleratesNull(t *testing.T) {
	for _, raw := range [][]byte{nil, []byte(`null`)} {
		got, err := decodeExtra(raw)
		if err != nil {
			t.Fatalf("decode extra %q: %v", raw, err)
		}
		if len(got) != 0 {
			t.Errorf("decode extra %q = %#v, want empty", raw, got)
		}
	}
}

func TestDecodeExtraRejectsNonObject(t *testing.T) {
	if _, err := decodeExtra([]byte(`[]`)); err == nil {
		t.Fatal("decode extra from array: want error, got nil")
	}
	if _, err := decodeExtra([]byte(`"string"`)); err == nil {
		t.Fatal("decode extra from string: want error, got nil")
	}
}

func TestDurationRoundTrip(t *testing.T) {
	for _, want := range []time.Duration{0, 500 * time.Millisecond, 30 * time.Second, 5 * time.Minute, 24 * time.Hour} {
		encoded := encodeDuration(want)
		got, err := decodeDuration(encoded)
		if err != nil {
			t.Fatalf("decode duration %q: %v", encoded, err)
		}
		if got != want {
			t.Errorf("duration round trip: got %v, want %v", got, want)
		}
	}
}

func TestDecodeDurationRejectsGarbage(t *testing.T) {
	if _, err := decodeDuration("soon"); err == nil {
		t.Fatal("decode duration \"soon\": want error, got nil")
	}
}

func TestEnsureID(t *testing.T) {
	var generated domain.ID
	if err := ensureID(&generated); err != nil {
		t.Fatalf("ensureID on empty id: %v", err)
	}
	if generated == "" {
		t.Fatal("ensureID did not assign an id")
	}
	if _, err := domain.ParseID(string(generated)); err != nil {
		t.Fatalf("generated id is not a valid domain id: %v", err)
	}

	existing := domain.NewID()
	id := existing
	if err := ensureID(&id); err != nil {
		t.Fatalf("ensureID on valid id: %v", err)
	}
	if id != existing {
		t.Errorf("ensureID replaced a valid id: %q -> %q", existing, id)
	}

	invalid := domain.ID("not-a-uuid")
	if err := ensureID(&invalid); err == nil {
		t.Fatal("ensureID on invalid id: want error, got nil")
	}
}

func TestMigrationNames(t *testing.T) {
	names, err := migrationNames()
	if err != nil {
		t.Fatalf("migration names: %v", err)
	}
	if len(names) == 0 {
		t.Fatal("no embedded migrations found")
	}
	for i, name := range names {
		if !strings.HasSuffix(name, migrationSuffix) {
			t.Errorf("migration %q does not end in %q", name, migrationSuffix)
		}
		if i > 0 && names[i-1] >= name {
			t.Errorf("migrations are not in filename order: %q before %q", names[i-1], name)
		}
	}
	if version := migrationVersion("0001_init.up.sql"); version != "0001_init" {
		t.Errorf("migrationVersion = %q, want %q", version, "0001_init")
	}
}

func TestFormatAndParseTime(t *testing.T) {
	want := time.Date(2024, 2, 29, 13, 45, 30, 123456789, time.UTC)

	got, err := parseTime(formatTime(want))
	if err != nil {
		t.Fatalf("parse time: %v", err)
	}
	if !got.Equal(want) {
		t.Errorf("time round trip = %v, want %v", got, want)
	}
	if !strings.HasSuffix(formatTime(want), "Z") {
		t.Errorf("formatTime = %q, want a UTC timestamp", formatTime(want))
	}
	if _, err := parseTime("29/02/2024"); err == nil {
		t.Error("parseTime on garbage: want error, got nil")
	}
}
