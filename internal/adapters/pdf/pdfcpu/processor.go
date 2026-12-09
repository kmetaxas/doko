// Package pdfcpu adapts the pure-Go pdfcpu library to Doko's ports.PDFProcessor.
//
// pdfcpu is a pure Go PDF processor, so this adapter keeps Doko CGO-free and
// deployable as a single static binary. It implements page counting, page
// selection ("collect") and merging; further pdfcpu-backed operations can be
// added here as the core needs them.
//
// # Concurrency
//
// A Processor is safe for concurrent use. The pdfcpu library stores the
// supplied *model.Configuration on the per-operation context and mutates it
// (for example to set the command mode), so the adapter keeps a stateless
// configuration as a template and hands each call its own clone.
//
// # Configuration
//
// The adapter deliberately uses model.NewStatelessConfiguration instead of
// model.NewDefaultConfiguration. The latter reads (and, on a first run, writes)
// a config.yml below the user's config directory; a server-side adapter should
// not depend on mutable filesystem state in $HOME. The stateless configuration
// uses pdfcpu's built-in defaults and needs no disk access at all.
package pdfcpu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

	"github.com/kmetaxas/doko/internal/ports"
)

// Sentinel errors reported by Processor. Callers can test for them with
// errors.Is; they are wrapped with the offending page number or index.
var (
	// ErrEmptyPageList reports a Collect call without any pages to select.
	ErrEmptyPageList = errors.New("pdfcpu: empty page list")
	// ErrPageOutOfRange reports a requested page outside 1..PageCount.
	ErrPageOutOfRange = errors.New("pdfcpu: page number out of range")
	// ErrNoSources reports a Merge call without any source documents.
	ErrNoSources = errors.New("pdfcpu: no sources to merge")
	// ErrNilReader reports a missing source reader.
	ErrNilReader = errors.New("pdfcpu: nil reader")
	// ErrNilWriter reports a missing destination writer.
	ErrNilWriter = errors.New("pdfcpu: nil writer")
)

// Processor is a ports.PDFProcessor backed by pdfcpu.
type Processor struct {
	// conf is a template cloned for every operation; see the package docs.
	conf *model.Configuration
}

var _ ports.PDFProcessor = (*Processor)(nil)

// New returns a ready-to-use Processor.
func New() *Processor {
	return &Processor{conf: model.NewStatelessConfiguration()}
}

// PageCount returns the number of pages in src.
func (p *Processor) PageCount(ctx context.Context, src io.ReadSeeker) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if src == nil {
		return 0, ErrNilReader
	}
	if err := seekStart(src); err != nil {
		return 0, fmt.Errorf("pdfcpu: page count: %w", err)
	}

	count, err := api.PageCount(ctx, src, p.configuration())
	if err != nil {
		return 0, fmt.Errorf("pdfcpu: page count: %w", err)
	}

	return count, nil
}

// Collect writes a new PDF containing the selected 1-based pages, in the order
// given, to dst. Pages may repeat. It returns ErrEmptyPageList for an empty
// selection and ErrPageOutOfRange for a page outside 1..PageCount.
func (p *Processor) Collect(ctx context.Context, src io.ReadSeeker, pages []int, dst io.Writer) error {
	if len(pages) == 0 {
		return ErrEmptyPageList
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if src == nil {
		return ErrNilReader
	}
	if dst == nil {
		return ErrNilWriter
	}

	// Validate against the real page count so an out-of-range request fails
	// with a descriptive error instead of a pdfcpu parse error.
	count, err := p.PageCount(ctx, src)
	if err != nil {
		return err
	}
	for _, page := range pages {
		if page < 1 || page > count {
			return fmt.Errorf("%w: page %d, document has %d page(s)", ErrPageOutOfRange, page, count)
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := seekStart(src); err != nil {
		return fmt.Errorf("pdfcpu: collect: %w", err)
	}

	if err := api.Collect(ctx, src, dst, pageSelection(pages), p.configuration()); err != nil {
		return fmt.Errorf("pdfcpu: collect: %w", err)
	}

	return nil
}

// Merge concatenates the source PDFs into dst in the given order.
func (p *Processor) Merge(ctx context.Context, sources []io.ReadSeeker, dst io.Writer) error {
	if len(sources) == 0 {
		return ErrNoSources
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dst == nil {
		return ErrNilWriter
	}

	for i, src := range sources {
		if src == nil {
			return fmt.Errorf("%w: source %d", ErrNilReader, i)
		}
		if err := seekStart(src); err != nil {
			return fmt.Errorf("pdfcpu: merge: source %d: %w", i, err)
		}
	}

	// MergeRaw is pdfcpu's io.ReadSeeker-based merge; dividerPage=false keeps
	// the output free of separator pages.
	if err := api.MergeRaw(ctx, sources, dst, false, p.configuration()); err != nil {
		return fmt.Errorf("pdfcpu: merge: %w", err)
	}

	return nil
}

// configuration returns a per-operation copy of the configuration template.
func (p *Processor) configuration() *model.Configuration {
	return p.conf.Clone()
}

// pageSelection converts 1-based page numbers to the string form pdfcpu's
// page selection parser expects (for example []int{1, 3} -> ["1", "3"]).
func pageSelection(pages []int) []string {
	selection := make([]string, len(pages))
	for i, page := range pages {
		selection[i] = strconv.Itoa(page)
	}

	return selection
}

// seekStart rewinds rs so every pdfcpu call parses from the beginning.
func seekStart(rs io.ReadSeeker) error {
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind: %w", err)
	}

	return nil
}
