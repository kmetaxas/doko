package app

import (
	"testing"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

func TestValidateSheetsClean(t *testing.T) {
	pages := []domain.SourcePage{
		{Number: 1, Text: "front", Blank: false},
		{Number: 2, Text: "", Blank: true},
	}
	issues := validateSheets([]ports.Sheet{{Front: 1, Back: 2}}, pages)
	if len(issues) != 0 {
		t.Fatalf("issues = %v, want none", issues)
	}
}

func TestValidateSheetsMissingNonBlank(t *testing.T) {
	pages := []domain.SourcePage{
		{Number: 1, Text: "front", Blank: false},
		{Number: 2, Text: "another", Blank: false},
	}
	// Sheet only covers page 1; page 2 is non-blank and unassigned.
	issues := validateSheets([]ports.Sheet{{Front: 1, Back: 1}}, pages)
	if len(issues) == 0 {
		t.Fatal("expected issues for unassigned non-blank page")
	}
}

func TestValidateSheetsDoubleAssignment(t *testing.T) {
	pages := []domain.SourcePage{
		{Number: 1, Text: "front", Blank: false},
		{Number: 2, Text: "", Blank: true},
	}
	issues := validateSheets([]ports.Sheet{{Front: 1, Back: 2}, {Front: 2, Back: 1}}, pages)
	if len(issues) == 0 {
		t.Fatal("expected issues for double assignment")
	}
}

func TestValidateSheetsOutOfRange(t *testing.T) {
	pages := []domain.SourcePage{{Number: 1, Text: "front", Blank: false}}
	issues := validateSheets([]ports.Sheet{{Front: 1, Back: 99}}, pages)
	if len(issues) == 0 {
		t.Fatal("expected issues for out-of-range page")
	}
}
