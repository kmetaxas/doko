package domain

import (
	"testing"
	"time"
)

func date(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		t.Fatalf("parse date %q: %v", s, err)
	}
	return d
}

func TestRenderResolvesTemplate(t *testing.T) {
	rule := RoutingRule{
		PathTemplate: "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}_{short_id}.pdf",
	}

	docDate := date(t, "2026-11-03")
	m := Metadata{
		DocumentType: "CCSS",
		Issuer:       "CSSF Luxembourg",
		DocumentDate: &docDate,
		TaxYear:      2026,
	}

	got, err := rule.Render(m, Entity{Name: "Acme S.A.", Kind: EntityPerson}, ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"), "company_statements")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	want := "person/acme_s.a/company_statements/2026/2026-11-03_cssf_luxembourg_ccss_fbd33bdb.pdf"
	if got.Relative != want {
		t.Fatalf("Relative = %q, want %q", got.Relative, want)
	}
}

func TestRenderShortIDDisambiguates(t *testing.T) {
	rule := RoutingRule{PathTemplate: "{document_date}_{issuer}_{short_id}.pdf"}
	docDate := date(t, "2026-11-03")
	m := Metadata{Issuer: "CSSF", DocumentDate: &docDate}

	a, err := rule.Render(m, Entity{Name: "Acme", Kind: EntityPerson}, ID("11111111-0000-0000-0000-000000000000"), "")
	if err != nil {
		t.Fatalf("Render a: %v", err)
	}
	b, err := rule.Render(m, Entity{Name: "Acme", Kind: EntityPerson}, ID("22222222-0000-0000-0000-000000000000"), "")
	if err != nil {
		t.Fatalf("Render b: %v", err)
	}
	if a.Relative == b.Relative {
		t.Fatalf("expected distinct names, got %q for both", a.Relative)
	}
	if a.Relative != "2026-11-03_cssf_11111111.pdf" {
		t.Fatalf("Relative a = %q", a.Relative)
	}
}

func TestRenderShortIDEmptyFailsWhenReferenced(t *testing.T) {
	rule := RoutingRule{PathTemplate: "{document_date}_{short_id}.pdf"}
	docDate := date(t, "2026-11-03")
	m := Metadata{Issuer: "CSSF", DocumentDate: &docDate}

	if _, err := rule.Render(m, Entity{Name: "Acme", Kind: EntityPerson}, ID(""), ""); err == nil {
		t.Fatal("expected ErrMissingField for empty short_id")
	}
}

func TestRenderCompanyScope(t *testing.T) {
	rule := RoutingRule{PathTemplate: "{scope}/{entity}/{year}.pdf"}
	docDate := date(t, "2026-11-03")
	m := Metadata{DocumentType: "CCSS", DocumentDate: &docDate, TaxYear: 2026}

	got, err := rule.Render(m, Entity{Name: "Acme S.A.", Kind: EntityCompany}, ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"), "")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if got.Relative != "company/acme_s.a/2026.pdf" {
		t.Fatalf("Relative = %q, want company scope", got.Relative)
	}
}

func TestRenderYearFallsBackToDocumentDate(t *testing.T) {
	rule := RoutingRule{PathTemplate: "{year}.pdf"}
	docDate := date(t, "2026-11-03")

	// No tax year: {year} is the document date's year.
	got, err := rule.Render(Metadata{DocumentDate: &docDate}, Entity{Name: "Acme", Kind: EntityPerson}, ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"), "")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if got.Relative != "2026.pdf" {
		t.Fatalf("Relative = %q, want 2026.pdf", got.Relative)
	}
}

func TestRenderYearIsDocumentDateNotTaxYear(t *testing.T) {
	rule := RoutingRule{PathTemplate: "{year}/{tax_year}.pdf"}
	docDate := date(t, "2026-08-26")

	// A tax assessment for 2023 received in 2026: {year} must be the receipt
	// (document date) year, not the tax year it pertains to.
	got, err := rule.Render(Metadata{DocumentDate: &docDate, TaxYear: 2023}, Entity{Name: "Acme", Kind: EntityPerson}, ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"), "")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if got.Relative != "2026/2023.pdf" {
		t.Fatalf("Relative = %q, want 2026/2023.pdf", got.Relative)
	}
}

func TestRenderMissingField(t *testing.T) {
	rule := RoutingRule{PathTemplate: "{entity}/{year}/x.pdf"}

	_, err := rule.Render(Metadata{}, Entity{Name: "Acme", Kind: EntityPerson}, ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"), "")
	if _, ok := err.(ErrMissingField); !ok {
		t.Fatalf("expected ErrMissingField, got %v", err)
	}
}

func TestRenderMissingEntity(t *testing.T) {
	rule := RoutingRule{PathTemplate: "{entity}/{year}.pdf"}

	if _, err := rule.Render(Metadata{TaxYear: 2026}, Entity{}, ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"), ""); err == nil {
		t.Fatal("expected error for empty entity name")
	}
}

func TestRenderCategoryPathExpandsNestedCategory(t *testing.T) {
	rule := RoutingRule{
		CategoryPathTemplate: "{category}/{document_year}/document_{issuer}_{document_type}_{short_id}.pdf",
	}

	docDate := date(t, "2025-06-15")
	m := Metadata{DocumentType: "insurance", Issuer: "CSSF", DocumentDate: &docDate}

	got, ok, err := rule.RenderCategoryPath(m, Entity{Name: "Acme", Kind: EntityPerson}, ID("fbd33bdb-c084-4924-b64e-312d50fc5ce9"), "cars/c200d/insurances")
	if err != nil {
		t.Fatalf("RenderCategoryPath: %v", err)
	}
	if !ok {
		t.Fatal("expected ok=true for configured category template")
	}
	want := "cars/c200d/insurances/2025/document_cssf_insurance_fbd33bdb.pdf"
	if got.Relative != want {
		t.Fatalf("Relative = %q, want %q", got.Relative, want)
	}
}

func TestRenderCategoryPathUnconfigured(t *testing.T) {
	rule := RoutingRule{PathTemplate: "{scope}/{entity}/{year}.pdf"}
	docDate := date(t, "2026-11-03")

	got, ok, err := rule.RenderCategoryPath(Metadata{DocumentDate: &docDate}, Entity{Name: "Acme", Kind: EntityPerson}, ID("x"), "")
	if err != nil {
		t.Fatalf("RenderCategoryPath: %v", err)
	}
	if ok {
		t.Fatal("expected ok=false when no category template is configured")
	}
	if got.Relative != "" {
		t.Fatalf("Relative = %q, want empty", got.Relative)
	}
}

func TestSanitizeSegmentConstrainsTraversal(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"../../etc", "etc"},
		{"Acme S.A.", "acme_s.a"},
		{"  leading/trailing  ", "leading_trailing"},
		{"", "_"},
		{"!!!", "_"},
	}
	for _, tc := range tests {
		if got := sanitizeSegment(tc.in); got != tc.want {
			t.Errorf("sanitizeSegment(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseIDRejectsMalformed(t *testing.T) {
	if _, err := ParseID("not-a-uuid"); err == nil {
		t.Fatal("expected error for malformed ID")
	}
	valid := NewID()
	if _, err := ParseID(string(valid)); err != nil {
		t.Fatalf("expected valid ID, got %v", err)
	}
}

func TestResolvedCategoryViewMode(t *testing.T) {
	cases := []struct {
		name    string
		rule    RoutingRule
		want    ViewMode
		enabled bool
	}{
		{
			name: "explicit copy",
			rule: RoutingRule{CategoryViewMode: "copy", CategoryDestinationRoot: "/v", CategoryPathTemplate: "{category}/doc.pdf"},
			want: ViewModeCopy, enabled: true,
		},
		{
			name: "explicit disabled even with template",
			rule: RoutingRule{CategoryViewMode: "disabled", CategoryDestinationRoot: "/v", CategoryPathTemplate: "{category}/doc.pdf"},
			want: ViewModeDisabled, enabled: false,
		},
		{
			name: "empty mode with template keeps symlink",
			rule: RoutingRule{CategoryDestinationRoot: "/v", CategoryPathTemplate: "{category}/doc.pdf"},
			want: ViewModeSymlink, enabled: true,
		},
		{
			name: "empty mode without template is disabled",
			rule: RoutingRule{CategoryDestinationRoot: "/v"},
			want: ViewModeDisabled, enabled: false,
		},
		{
			name: "symlink mode without root is not enabled",
			rule: RoutingRule{CategoryViewMode: "symlink", CategoryPathTemplate: "{category}/doc.pdf"},
			want: ViewModeSymlink, enabled: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.rule.ResolvedCategoryViewMode(); got != tc.want {
				t.Errorf("mode = %q, want %q", got, tc.want)
			}
			if got := tc.rule.CategoryViewEnabled(); got != tc.enabled {
				t.Errorf("enabled = %v, want %v", got, tc.enabled)
			}
		})
	}
}
