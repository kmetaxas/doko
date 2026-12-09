package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kmetaxas/doko/internal/ports"
)

// reconstructPromptVersion identifies the reconstruction prompt contract.
const reconstructPromptVersion = "doko.reconstruct.v1"

var _ ports.Reconstructor = (*Client)(nil)

// sheetOut is the model's JSON shape for one sheet.
type sheetOut struct {
	Front int `json:"front"`
	Back  int `json:"back"`
}

// reconstructOut is the JSON object the model is instructed to emit.
type reconstructOut struct {
	Sheets    []sheetOut `json:"sheets"`
	Documents [][]int    `json:"documents"`
	Uncertain []string   `json:"uncertain"`
}

// Reconstruct asks the chat model to pair fronts with backs and group sheets
// into documents. The raw output is always returned in Raw, even on error.
func (c *Client) Reconstruct(ctx context.Context, req ports.ReconstructRequest) (ports.ReconstructResult, error) {
	if strings.TrimSpace(c.chatModel) == "" {
		return ports.ReconstructResult{}, errors.New("ollama: reconstruct: chat model is empty")
	}

	payload := chatRequest{
		Model:    c.chatModel,
		Messages: []chatMessage{{Role: "user", Content: buildReconstructPrompt(req.Pages)}},
		Stream:   false,
		Format:   "json",
		Options:  &chatOptions{Temperature: 0},
	}

	data, err := c.postJSON(ctx, "/api/chat", payload)
	if err != nil {
		return ports.ReconstructResult{}, err
	}

	var envelope chatResponse
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ports.ReconstructResult{}, fmt.Errorf("ollama: reconstruct: decode chat envelope: %w", err)
	}

	raw := envelope.Message.Content
	result := ports.ReconstructResult{Raw: raw}
	if strings.TrimSpace(raw) == "" {
		return result, errors.New("ollama: reconstruct: model returned empty content")
	}

	var out reconstructOut
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return result, fmt.Errorf("ollama: reconstruct: decode model output: %w", err)
	}

	result.Sheets = make([]ports.Sheet, 0, len(out.Sheets))
	for _, s := range out.Sheets {
		result.Sheets = append(result.Sheets, ports.Sheet{Front: s.Front, Back: s.Back})
	}
	result.Documents = out.Documents
	result.Uncertain = trimAll(out.Uncertain)
	return result, nil
}

// buildReconstructPrompt renders the page list and the reconstruction task.
func buildReconstructPrompt(pages []ports.PageText) string {
	var b strings.Builder
	b.WriteString("You reconstruct scanned documents from a batch.\n")
	b.WriteString("The batch is one of two shapes:\n")
	b.WriteString("- SIMPLEX: every page is the front of its own sheet; there are no backs.\n")
	b.WriteString("- DUPLEX: the fronts of all sheets come first (in order), then the backs (in REVERSE order).\n\n")
	b.WriteString("First decide which shape the batch is. A duplex batch has backs, which are often ")
	b.WriteString("blank (one-sided sheets) or whose content relates to a front in reversed order. ")
	b.WriteString("A simplex batch has only fronts.\n\n")
	b.WriteString("For each page I give its number and the OCR text. Then:\n")
	b.WriteString("1. Pair fronts with backs to form sheets. For a non-blank back, match it to its front ")
	b.WriteString("using the text and the reversed order; a blank back pairs with the mirrored front. ")
	b.WriteString("For a SIMPLEX batch, each sheet is a single front and its back is 0.\n")
	b.WriteString("2. Group consecutive sheets into documents (a document may span several sheets).\n\n")
	b.WriteString("Output a single JSON object with exactly this shape, nothing else:\n")
	b.WriteString(`{"sheets":[{"front":<page number>,"back":<page number or 0>}],"documents":[[<sheet index>...]],"uncertain":["<note>..."]}` + "\n\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Every non-blank page must be used exactly once (as a front or a back).\n")
	b.WriteString("- A simplex sheet has back 0 (no back).\n")
	b.WriteString("- \"documents\" lists groups of 0-based sheet indices in reading order.\n")
	b.WriteString("- If anything is ambiguous, put a note in \"uncertain\".\n\n")
	b.WriteString("Pages:\n")
	for _, p := range pages {
		if p.Blank || strings.TrimSpace(p.Text) == "" {
			fmt.Fprintf(&b, "page %d: [blank]\n", p.Number)
			continue
		}
		fmt.Fprintf(&b, "page %d: %s\n", p.Number, strings.TrimSpace(p.Text))
	}
	return b.String()
}
