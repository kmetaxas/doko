package ollama

import (
	"fmt"
	"strings"

	"github.com/kmetaxas/doko/internal/ports"
)

// buildPrompt renders the deterministic classification prompt for req.
//
// The prompt is versioned by promptVersion and must stay byte-for-byte stable
// for a given request: entity order follows req.Entities order and no maps are
// iterated. Page markers in the extracted text are preserved because evidence
// may reference them.
func buildPrompt(req ports.ClassifyRequest) string {
	var b strings.Builder

	fmt.Fprintf(&b, "You are the document classification model for Doko, a document management system.\n")
	fmt.Fprintf(&b, "Prompt version: %s\n\n", promptVersion)

	b.WriteString("TASK\n")
	b.WriteString("Read the extracted document text at the end of this prompt and return one JSON object\n")
	b.WriteString("describing the document. Respond with the JSON object only: no prose, no markdown,\n")
	b.WriteString("no code fences.\n\n")

	b.WriteString("OUTPUT SCHEMA\n")
	b.WriteString("{\n")
	b.WriteString("  \"document_type\": string,          // e.g. invoice, bank_statement, tax_assessment, contract, letter, receipt\n")
	b.WriteString("  \"issuer\": string,                 // organisation or person that issued the document\n")
	b.WriteString("  \"entity\": string,                 // the entity name — see the entity rules below\n")
	b.WriteString("  \"entity_kind\": string,            // \"person\" or \"company\" (only used when entity_is_new is true)\n")
	b.WriteString("  \"entity_is_new\": boolean,         // true when the entity is genuinely new, false when it matches KNOWN ENTITIES\n")
	b.WriteString("  \"category\": string,               // exact path from KNOWN CATEGORIES, or \"\" if none fits\n")
	b.WriteString("  \"document_date\": string|null,    // YYYY-MM-DD of the document itself\n")
	b.WriteString("  \"covered_period_start\": string|null, // YYYY-MM-DD start of the period the document covers\n")
	b.WriteString("  \"covered_period_end\": string|null,   // YYYY-MM-DD end of that period\n")
	b.WriteString("  \"tax_year\": integer,             // tax year if the document is tax related, otherwise 0\n")
	b.WriteString("  \"references\": string[],          // document, account or case reference numbers\n")
	b.WriteString("  \"language\": string,              // ISO 639-1 code of the document text, e.g. \"en\"\n")
	b.WriteString("  \"title\": string,                 // short human-readable title\n")
	b.WriteString("  \"description\": string,           // one or two sentences describing the document\n")
	b.WriteString("  \"extra\": object,                 // ad-hoc key/value metadata relevant to this document; {} when none\n")
	b.WriteString("  \"confidence\": number,             // your confidence in this classification, 0.0 to 1.0\n")
	b.WriteString("  \"evidence\": string[],            // short verbatim excerpts or page hints supporting the result\n")
	b.WriteString("  \"ambiguities\": string[]          // concerns a human should check, empty if none\n")
	b.WriteString("}\n\n")

	b.WriteString("RULES\n")
	b.WriteString("- Output valid JSON with exactly the keys above.\n")
	b.WriteString("- Use null for dates you cannot determine; never invent a date. If the\n")
	b.WriteString("  document has no explicit issue date but covers a period (e.g. a validity or\n")
	b.WriteString("  statement period), use the covered period start as document_date.\n")
	b.WriteString("- Use YYYY-MM-DD for every date.\n")
	b.WriteString("- ENTITY RULES: the entity is the ORGANISATION that issued (sent) the document —\n")
	b.WriteString("  e.g. an insurance company, bank, utility, or government body. It is NOT the\n")
	b.WriteString("  recipient or addressee: a letter addressed to a private person is still filed\n")
	b.WriteString("  under the organisation that sent it.\n")
	b.WriteString("  - If the issuer matches a KNOWN ENTITY (by name or alias), set \"entity\" to\n")
	b.WriteString("    that exact name and \"entity_is_new\" to false. Treat a department, division,\n")
	b.WriteString("    or related legal entity as its known parent: \"SWT - Strom\", \"SWT - Parken\",\n")
	b.WriteString("    and \"SWT Strom GmbH\" are all the known entity \"SWT\"; \"Allianz Direct\n")
	b.WriteString("    Versicherungs-AG\" and \"Allianz Direct Lebensversicherung\" are all \"Allianz\n")
	b.WriteString("    Direct\". Do not create a new entity for a department or legal structure.\n")
	b.WriteString("  - If the issuer is a genuinely new organisation not covered by any known\n")
	b.WriteString("    entity, set \"entity\" to a clean canonical name, \"entity_kind\" to company\n")
	b.WriteString("    (or person only if an individual, not an organisation, issued it), and\n")
	b.WriteString("    \"entity_is_new\" to true.\n")
	b.WriteString("  - If you cannot determine the issuer, set \"entity\" to \"\" and \"entity_is_new\"\n")
	b.WriteString("    to false.\n")
	b.WriteString("- \"category\" must be copied exactly from a path in KNOWN CATEGORIES, or be \"\"\n")
	b.WriteString("  when no existing category fits. Do not invent a new category.\n")
	b.WriteString("- Keep evidence excerpts short and verbatim; include page markers when present.\n")
	b.WriteString("- Write \"title\" and \"description\" in English regardless of the document's\n")
	b.WriteString("  original language; \"language\" still records the document's actual ISO 639-1\n")
	b.WriteString("  code.\n")
	b.WriteString("- \"extra\" holds document-specific facts that the fixed fields above do not\n")
	b.WriteString("  capture, such as account numbers, policy terms, rates, or deadlines. Use any\n")
	b.WriteString("  key names that fit this document; keep values short and factual. Return an\n")
	b.WriteString("  empty object {} when nothing is worth recording. Do not duplicate the fixed\n")
	b.WriteString("  fields.\n")
	b.WriteString("- Do not add fields other than \"extra\" and do not wrap the object in an array.\n\n")

	b.WriteString("KNOWN ENTITIES\n")
	if len(req.Entities) == 0 {
		b.WriteString("(none registered; every entity is new — set entity_is_new to true)\n")
	} else {
		for _, entity := range req.Entities {
			fmt.Fprintf(
				&b,
				"- name: %s | kind: %s | identifiers: %s | aliases: %s\n",
				oneLine(entity.Name),
				oneLine(string(entity.Kind)),
				oneLine(joinOrNone(entity.Identifiers)),
				oneLine(joinOrNone(entity.Aliases)),
			)
		}
	}

	b.WriteString("\nKNOWN CATEGORIES\n")
	if len(req.Categories) == 0 {
		b.WriteString("(none registered; always use \"\" for category)\n")
	} else {
		for _, category := range req.Categories {
			fmt.Fprintf(&b, "- %s\n", oneLine(category.Path))
		}
	}

	b.WriteString("\nDOCUMENT TEXT\n<<<\n")
	b.WriteString(req.ExtractedText)
	b.WriteString("\n>>>\n")

	return b.String()
}

// joinOrNone renders a list on one line, or "(none)" when it is empty.
func joinOrNone(values []string) string {
	cleaned := trimAll(values)
	if len(cleaned) == 0 {
		return "(none)"
	}
	return strings.Join(cleaned, ", ")
}

// oneLine collapses newlines so injected values cannot restructure the prompt.
func oneLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
