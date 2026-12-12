package app

import (
	"context"
	"fmt"
	"sort"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// SearchService searches indexed documents by keyword, semantic similarity, or
// both (hybrid), enriching results with classification metadata and applying
// structured filters.
type SearchService struct {
	Repo      ports.SearchRepository
	Documents ports.DocumentRepository
	Entities  ports.EntityRepository
	Embedder  ports.Embedder
}

// Search returns matching hits, enriched and filtered, ordered by relevance.
func (s *SearchService) Search(ctx context.Context, query string, filter ports.SearchFilter, mode ports.SearchMode, limit int) ([]domain.SearchHit, error) {
	if limit <= 0 {
		limit = 20
	}

	var hits []domain.SearchHit
	var err error
	switch mode {
	case "", ports.SearchKeyword:
		hits, err = s.Repo.Search(ctx, query, limit*3)
	case ports.SearchSemantic:
		hits, err = s.semanticSearch(ctx, query, limit*3)
	case ports.SearchHybrid:
		hits, err = s.hybridSearch(ctx, query, limit*3)
	default:
		return nil, fmt.Errorf("search: unknown mode %q", mode)
	}
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}

	// A document is indexed as many chunks (one per page, plus a summary), so a
	// single query can match several chunks of the same document. Collapse those
	// to one hit per document before filtering and trimming.
	hits = groupByDocument(hits)

	return s.enrichAndFilter(ctx, hits, filter, limit), nil
}

// semanticSearch embeds the query and returns nearest chunks by similarity.
func (s *SearchService) semanticSearch(ctx context.Context, query string, limit int) ([]domain.SearchHit, error) {
	if s.Embedder == nil {
		return nil, fmt.Errorf("search: semantic mode requires an embedding model")
	}
	vectors, err := s.Embedder.Embed(ctx, []string{query})
	if err != nil {
		return nil, fmt.Errorf("search: embed query: %w", err)
	}
	if len(vectors) == 0 {
		return nil, fmt.Errorf("search: empty embedding")
	}
	return s.Repo.VectorSearch(ctx, vectors[0], limit)
}

// hybridSearch runs keyword and semantic search and fuses the ranked lists.
// If one side fails, the other is used alone.
func (s *SearchService) hybridSearch(ctx context.Context, query string, limit int) ([]domain.SearchHit, error) {
	keyword, _ := s.Repo.Search(ctx, query, limit)
	semantic, _ := s.semanticSearch(ctx, query, limit)
	if len(keyword) == 0 && len(semantic) == 0 {
		return []domain.SearchHit{}, nil
	}
	return rrfFuse(keyword, semantic), nil
}

// groupByDocument collapses hits to one per document, keeping the highest-ranked
// chunk (hits arrive pre-sorted by rank) and merging that document's matched page
// references. Order of first appearance is preserved.
func groupByDocument(hits []domain.SearchHit) []domain.SearchHit {
	order := make([]domain.ID, 0, len(hits))
	reps := make(map[domain.ID]*domain.SearchHit, len(hits))
	seenRefs := make(map[domain.ID]map[domain.ID]struct{}, len(hits))

	for _, h := range hits {
		doc := h.DocumentID
		rep, ok := reps[doc]
		if !ok {
			hh := h
			hh.PageRefs = append([]domain.ID(nil), h.PageRefs...)
			reps[doc] = &hh
			order = append(order, doc)
			seenRefs[doc] = make(map[domain.ID]struct{}, len(h.PageRefs))
			rep = reps[doc]
			for _, r := range h.PageRefs {
				seenRefs[doc][r] = struct{}{}
			}
		}
		for _, r := range h.PageRefs {
			if _, exists := seenRefs[doc][r]; !exists {
				seenRefs[doc][r] = struct{}{}
				rep.PageRefs = append(rep.PageRefs, r)
			}
		}
	}

	out := make([]domain.SearchHit, 0, len(order))
	for _, doc := range order {
		out = append(out, *reps[doc])
	}
	return out
}

// enrichAndFilter fills in document metadata, applies filters, and trims.
func (s *SearchService) enrichAndFilter(ctx context.Context, hits []domain.SearchHit, filter ports.SearchFilter, limit int) []domain.SearchHit {
	out := make([]domain.SearchHit, 0, len(hits))
	for _, hit := range hits {
		if rev, err := s.Documents.LatestRevision(ctx, hit.DocumentID); err == nil {
			hit.DocumentType = rev.Metadata.DocumentType
			hit.EntityID = rev.Metadata.EntityID
			if rev.Metadata.EntityID != "" {
				if entity, err := s.Entities.Get(ctx, rev.Metadata.EntityID); err == nil {
					hit.EntityName = entity.Name
				}
			}
		}
		if doc, err := s.Documents.Get(ctx, hit.DocumentID); err == nil {
			hit.FiledPath = doc.FiledPath
		}

		if filter.EntityID != "" && hit.EntityID != filter.EntityID {
			continue
		}
		if filter.DocumentType != "" && hit.DocumentType != filter.DocumentType {
			continue
		}

		out = append(out, hit)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// rrfFuse combines two ranked result lists using reciprocal rank fusion. The
// fused list is ordered by combined score descending.
func rrfFuse(a, b []domain.SearchHit) []domain.SearchHit {
	const k = 60.0
	scores := make(map[domain.ID]float64)
	hits := make(map[domain.ID]domain.SearchHit)
	var order []domain.ID

	add := func(list []domain.SearchHit) {
		for i, h := range list {
			if _, ok := scores[h.ChunkID]; !ok {
				order = append(order, h.ChunkID)
				hits[h.ChunkID] = h
			}
			scores[h.ChunkID] += k / (float64(i+1) + k)
		}
	}
	add(a)
	add(b)

	sort.Slice(order, func(i, j int) bool { return scores[order[i]] > scores[order[j]] })

	out := make([]domain.SearchHit, 0, len(order))
	for _, id := range order {
		h := hits[id]
		h.Rank = scores[id]
		out = append(out, h)
	}
	return out
}
