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
	b.WriteString("  \"entity\": string,                 // exact name of a known entity from KNOWN ENTITIES, or \"\" if none/unknown\n")
	b.WriteString("  \"document_date\": string|null,    // YYYY-MM-DD of the document itself\n")
	b.WriteString("  \"covered_period_start\": string|null, // YYYY-MM-DD start of the period the document covers\n")
	b.WriteString("  \"covered_period_end\": string|null,   // YYYY-MM-DD end of that period\n")
	b.WriteString("  \"tax_year\": integer,             // tax year if the document is tax related, otherwise 0\n")
	b.WriteString("  \"references\": string[],          // document, account or case reference numbers\n")
	b.WriteString("  \"language\": string,              // ISO 639-1 code of the document text, e.g. \"en\"\n")
	b.WriteString("  \"title\": string,                 // short human-readable title\n")
	b.WriteString("  \"description\": string,           // one or two sentences describing the document\n")
	b.WriteString("  \"confidence\": number,             // your confidence in this classification, 0.0 to 1.0\n")
	b.WriteString("  \"evidence\": string[],            // short verbatim excerpts or page hints supporting the result\n")
	b.WriteString("  \"ambiguities\": string[]          // concerns a human should check, empty if none\n")
	b.WriteString("}\n\n")

	b.WriteString("RULES\n")
	b.WriteString("- Output valid JSON with exactly the keys above.\n")
	b.WriteString("- Use null for dates you cannot determine; never invent a date.\n")
	b.WriteString("- Use YYYY-MM-DD for every date.\n")
	b.WriteString("- \"entity\" must be copied exactly from a name in KNOWN ENTITIES, or be \"\" when\n")
	b.WriteString("  ownership is unknown or no registered entity matches.\n")
	b.WriteString("- The issuer alone does not determine ownership; prefer the account holder or\n")
	b.WriteString("  addressee, and record doubt in \"ambiguities\".\n")
	b.WriteString("- Keep evidence excerpts short and verbatim; include page markers when present.\n")
	b.WriteString("- Write \"title\" and \"description\" in English regardless of the document's\n")
	b.WriteString("  original language; \"language\" still records the document's actual ISO 639-1\n")
	b.WriteString("  code.\n")
	b.WriteString("- Do not add fields and do not wrap the object in an array.\n\n")

	b.WriteString("KNOWN ENTITIES\n")
	if len(req.Entities) == 0 {
		b.WriteString("(none registered; always use \"\" for entity)\n")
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
