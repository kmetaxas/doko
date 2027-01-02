package httpapi

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kmetaxas/doko/internal/domain"
	"github.com/kmetaxas/doko/internal/ports"
)

// fakeSourcePageRepo is a minimal in-memory SourcePageRepository for testing
// resolvePageTexts.
type fakeSourcePageRepo struct {
	pages map[domain.ID]domain.SourcePage
	err   error
}

func (f *fakeSourcePageRepo) Save(ctx context.Context, page domain.SourcePage) (domain.SourcePage, error) {
	return domain.SourcePage{}, nil
}

func (f *fakeSourcePageRepo) Get(ctx context.Context, id domain.ID) (domain.SourcePage, error) {
	if f.err != nil {
		return domain.SourcePage{}, f.err
	}
	p, ok := f.pages[id]
	if !ok {
		return domain.SourcePage{}, ports.ErrNotFound
	}
	return p, nil
}

func (f *fakeSourcePageRepo) ListByAsset(ctx context.Context, assetID domain.ID) ([]domain.SourcePage, error) {
	return nil, nil
}

func TestResolvePageTexts(t *testing.T) {
	p1 := domain.NewID()
	p2 := domain.NewID()
	p3 := domain.NewID()

	pages := &fakeSourcePageRepo{pages: map[domain.ID]domain.SourcePage{
		p1: {ID: p1, Text: "hello world", Blank: false, Confidence: 0.9},
		p2: {ID: p2, Text: "", Blank: true},
		p3: {ID: p3, Text: "third page", Blank: false, Confidence: 0.5},
	}}

	refs := []domain.PageRef{
		{PageID: p1},
		{PageID: p2},
		{PageID: p3},
	}

	got, err := resolvePageTexts(context.Background(), pages, refs)
	if err != nil {
		t.Fatalf("resolvePageTexts returned error: %v", err)
	}

	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}

	if got[0].Number != 1 || got[0].Text != "hello world" || got[0].Blank || got[0].Confidence != 0.9 {
		t.Errorf("page 0 = %+v, want number=1 text=hello world blank=false confidence=0.9", got[0])
	}
	if got[1].Number != 2 || got[1].Text != "" || !got[1].Blank {
		t.Errorf("page 1 = %+v, want number=2 text=\"\" blank=true", got[1])
	}
	if got[2].Number != 3 || got[2].Text != "third page" || got[2].Confidence != 0.5 {
		t.Errorf("page 2 = %+v, want number=3 text=third page confidence=0.5", got[2])
	}
}

func TestResolvePageTextsSkipsNotFound(t *testing.T) {
	p1 := domain.NewID()
	missing := domain.NewID()

	pages := &fakeSourcePageRepo{pages: map[domain.ID]domain.SourcePage{
		p1: {ID: p1, Text: "kept"},
	}}

	refs := []domain.PageRef{
		{PageID: p1},
		{PageID: missing},
	}

	got, err := resolvePageTexts(context.Background(), pages, refs)
	if err != nil {
		t.Fatalf("resolvePageTexts returned error: %v", err)
	}

	if len(got) != 1 {
		t.Fatalf("len = %d, want 1 (missing page skipped)", len(got))
	}
	if got[0].Number != 1 || got[0].Text != "kept" {
		t.Errorf("got %+v, want number=1 text=kept", got[0])
	}
}

func TestResolvePageTextsPropagatesError(t *testing.T) {
	want := errors.New("boom")
	pages := &fakeSourcePageRepo{pages: map[domain.ID]domain.SourcePage{}, err: want}

	_, err := resolvePageTexts(context.Background(), pages, []domain.PageRef{{PageID: domain.NewID()}})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}

// fakeLocationRepo is a minimal in-memory LocationRepository for testing
// filedFileState.
type fakeLocationRepo struct {
	locs map[domain.ID]domain.DocumentLocation
}

func (f *fakeLocationRepo) Save(ctx context.Context, documentID domain.ID, loc domain.DocumentLocation) error {
	return nil
}

func (f *fakeLocationRepo) Get(ctx context.Context, documentID domain.ID) (domain.DocumentLocation, error) {
	loc, ok := f.locs[documentID]
	if !ok {
		return domain.DocumentLocation{}, ports.ErrNotFound
	}
	return loc, nil
}

func (f *fakeLocationRepo) Observe(ctx context.Context, documentID domain.ID, state domain.LocationState, observedAt time.Time) error {
	return nil
}

func TestFiledFileState(t *testing.T) {
	id := domain.NewID()
	repo := &fakeLocationRepo{locs: map[domain.ID]domain.DocumentLocation{
		id: {State: domain.LocationContentChanged},
	}}

	if got := filedFileState(context.Background(), repo, id); got != "content_changed" {
		t.Fatalf("state = %q, want content_changed", got)
	}
	// No storage reference (filed before references existed).
	if got := filedFileState(context.Background(), repo, domain.NewID()); got != "unknown" {
		t.Fatalf("state = %q, want unknown", got)
	}
}
