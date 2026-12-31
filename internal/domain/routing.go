package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// RoutingRule deterministically maps approved classification metadata to a
// destination path. The AI classifier never produces a path directly; routing
// rules translate metadata fields into a predictable, confined location.
type RoutingRule struct {
	ID              ID
	Name            string
	DestinationRoot string
	// PathTemplate is a relative path with named placeholders, for example:
	//
	//	{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}.pdf
	//
	// Supported placeholders are listed in Render.
	PathTemplate string
	// CategoryDestinationRoot and CategoryPathTemplate describe an optional
	// parallel, category-first view of the same filed documents. The view
	// reuses the same placeholders as PathTemplate, with {category} expanding
	// to the full nested category path (for example
	// "cars/c200d/insurances"). How each entry is published is governed by
	// CategoryViewMode.
	CategoryDestinationRoot string
	CategoryPathTemplate    string
	// CategoryViewMode selects how view entries are published: "disabled",
	// "symlink", or "copy". Empty keeps the pre-mode behavior: symlink when a
	// category template is configured, disabled otherwise. Validation of the
	// value happens in the configuration layer.
	CategoryViewMode string
}

var (
	// unsafeSegment matches characters that are not safe in a single path
	// segment.
	unsafeSegment = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	// templateField matches a {name} placeholder.
	templateField = regexp.MustCompile(`\{([a-z_]+)\}`)
)

// RenderedPath is the result of rendering a routing rule.
type RenderedPath struct {
	// Relative is the path relative to DestinationRoot, including the file name.
	Relative string
	// Fields is the resolved placeholder values, for previews.
	Fields map[string]string
}

// ErrMissingField is returned when a required template field cannot be
// resolved from the given metadata. Missing fields must produce review, not
// invented values.
type ErrMissingField struct {
	Field string
}

func (e ErrMissingField) Error() string {
	return fmt.Sprintf("routing: missing required field %q", e.Field)
}

// Render resolves the rule's template against the given metadata, entity, and
// resolved category path. It returns an ErrMissingField if a referenced field
// is absent, and sanitizes every segment so the result stays within the
// destination root. The {scope} placeholder is derived from the entity's kind
// (person/company), {short_id} is a short, stable discriminator derived from
// docID, and {category} is the document's nested category path (already
// sanitized per segment, e.g. "finance/bank").
func (r RoutingRule) Render(m Metadata, entity Entity, docID ID, categoryPath string) (RenderedPath, error) {
	if entity.Name == "" {
		return RenderedPath{}, ErrMissingField{Field: "entity"}
	}
	if categoryPath == "" {
		categoryPath = "uncategorized"
	}

	fields := map[string]string{
		"scope":         string(entity.Scope()),
		"entity":        sanitizeSegment(entity.Name),
		"category":      categoryPath,
		"document_type": sanitizeSegment(m.DocumentType),
		"issuer":        sanitizeSegment(m.Issuer),
		"language":      sanitizeSegment(m.Language),
		"short_id":      shortID(docID),
	}
	if m.DocumentDate != nil {
		fields["document_date"] = m.DocumentDate.Format("2006-01-02")
		fields["year"] = strconv.Itoa(m.DocumentDate.Year())
		// document_year is an alias for year, so category-first templates can
		// read more naturally (e.g. "{category}/{document_year}/...").
		fields["document_year"] = fields["year"]
	}
	if m.CoveredPeriod != nil {
		fields["covered_period"] = m.CoveredPeriod.Start.Format("2006-01")
	}
	if m.TaxYear > 0 {
		fields["tax_year"] = strconv.Itoa(m.TaxYear)
	}

	out := r.PathTemplate
	for _, match := range templateField.FindAllStringSubmatch(out, -1) {
		name := match[1]
		value, ok := fields[name]
		if !ok || value == "" {
			return RenderedPath{}, ErrMissingField{Field: name}
		}
		out = strings.ReplaceAll(out, match[0], value)
	}

	return RenderedPath{Relative: out, Fields: fields}, nil
}

// RenderCategoryPath renders the category-first path template. It returns
// ok=false when no category view is configured (CategoryPathTemplate empty),
// so callers can skip the secondary symlink. The rendering uses the same
// placeholders and sanitization as Render.
func (r RoutingRule) RenderCategoryPath(m Metadata, entity Entity, docID ID, categoryPath string) (rendered RenderedPath, ok bool, err error) {
	if r.CategoryPathTemplate == "" {
		return RenderedPath{}, false, nil
	}
	rule := r
	rule.PathTemplate = r.CategoryPathTemplate
	rendered, err = rule.Render(m, entity, docID, categoryPath)
	if err != nil {
		return RenderedPath{}, true, err
	}
	return rendered, true, nil
}

// ResolvedCategoryViewMode returns the effective category view mode. An
// explicitly configured mode wins. An empty mode keeps the historical
// behavior: symlink when a category template is configured, disabled
// otherwise.
func (r RoutingRule) ResolvedCategoryViewMode() ViewMode {
	switch ViewMode(r.CategoryViewMode) {
	case ViewModeDisabled, ViewModeSymlink, ViewModeCopy:
		return ViewMode(r.CategoryViewMode)
	}
	if r.CategoryPathTemplate == "" {
		return ViewModeDisabled
	}
	return ViewModeSymlink
}

// CategoryViewEnabled reports whether the category view is active with both a
// destination root and a path template configured.
func (r RoutingRule) CategoryViewEnabled() bool {
	return r.ResolvedCategoryViewMode() != ViewModeDisabled &&
		r.CategoryDestinationRoot != "" &&
		r.CategoryPathTemplate != ""
}

// shortID returns a short, stable, path-safe discriminator derived from a
// document ID. It is the first 8 hexadecimal characters of the UUID: long
// enough to disambiguate documents that otherwise share issuer, type, and
// date, while keeping filenames readable and sortable. Because it is derived
// from the (stable) document ID rather than the per-assembly asset ID, the
// same document always renders the same name, so the filer's no-overwrite
// guard still rejects accidental duplicate filing.
func shortID(id ID) string {
	s := string(id)
	if len(s) > 8 {
		s = s[:8]
	}
	return strings.ToLower(s)
}

// sanitizeSegment collapses any run of unsafe characters into a single
// underscore, lowercases the result, and trims leading/trailing separators, so
// a segment can never escape its directory or become empty.
func sanitizeSegment(s string) string {
	return SanitizeSegment(s)
}

// SanitizeSegment sanitizes a single path segment. It is exported for use by
// the category path computation.
func SanitizeSegment(s string) string {
	s = unsafeSegment.ReplaceAllString(strings.TrimSpace(s), "_")
	s = strings.ToLower(s)
	s = strings.Trim(s, "._-")
	if s == "" {
		return "_"
	}
	return s
}
