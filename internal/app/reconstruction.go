package app

import (
	"context"
	"fmt"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// ReconstructionService turns batch pages into a validated sheet/document
// proposal. It delegates the pairing to the LLM but validates page coverage
// deterministically, so an unvalidated pairing is never trusted.
type ReconstructionService struct {
	Reconstructor ports.Reconstructor
}

// Reconstruction is a validated pairing and boundary proposal. Sheet front/back
// are 1-based global page numbers (position in the batch's page sequence).
type Reconstruction struct {
	Sheets    []ports.Sheet
	Documents [][]int // groups of sheet indices into Sheets
	Uncertain []string
}

// Reconstruct proposes sheets and documents for the batch's pages (in arrival
// order). Validation issues are appended to Uncertain.
func (s *ReconstructionService) Reconstruct(ctx context.Context, pages []domain.SourcePage) (Reconstruction, error) {
	req := ports.ReconstructRequest{Pages: make([]ports.PageText, 0, len(pages))}
	for i, p := range pages {
		req.Pages = append(req.Pages, ports.PageText{Number: i + 1, Text: p.Text, Blank: p.Blank})
	}

	result, err := s.Reconstructor.Reconstruct(ctx, req)
	if err != nil {
		return Reconstruction{}, fmt.Errorf("reconstruct: %w", err)
	}

	uncertain := append([]string{}, result.Uncertain...)
	uncertain = append(uncertain, validateSheets(result.Sheets, pages)...)

	return Reconstruction{
		Sheets:    result.Sheets,
		Documents: result.Documents,
		Uncertain: uncertain,
	}, nil
}

// validateSheets checks that every non-blank page is assigned exactly once and
// that no sheet references an out-of-range page or pairs a page with itself.
func validateSheets(sheets []ports.Sheet, pages []domain.SourcePage) []string {
	n := len(pages)
	used := make(map[int]int, n)
	var issues []string

	for _, s := range sheets {
		nums := []int{s.Front}
		if s.Back != 0 {
			nums = append(nums, s.Back)
		}
		for _, pnum := range nums {
			if pnum < 1 || pnum > n {
				issues = append(issues, fmt.Sprintf("sheet references page %d out of range (1..%d)", pnum, n))
				continue
			}
			used[pnum]++
		}
		if s.Back != 0 && s.Front == s.Back {
			issues = append(issues, fmt.Sprintf("sheet pairs page %d with itself", s.Front))
		}
	}

	for pnum, count := range used {
		if count > 1 {
			issues = append(issues, fmt.Sprintf("page %d assigned %d times", pnum, count))
		}
	}
	for i, p := range pages {
		if p.Blank {
			continue
		}
		if used[i+1] == 0 {
			issues = append(issues, fmt.Sprintf("non-blank page %d not assigned to any sheet", i+1))
		}
	}
	return issues
}
