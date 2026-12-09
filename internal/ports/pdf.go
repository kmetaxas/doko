package ports

import (
	"context"
	"io"
)

// PDFProcessor manipulates PDF documents: page counting, assembly, merging, and
// rotation. It is the boundary behind which a concrete PDF library (pdfcpu
// first, a PdfCraft adapter if needed) sits, so the core never depends on a
// particular PDF engine.
type PDFProcessor interface {
	// PageCount returns the number of pages in the PDF.
	PageCount(ctx context.Context, src io.ReadSeeker) (int, error)
	// Collect writes a new PDF containing the selected 1-based pages, in the
	// order given, to dst.
	Collect(ctx context.Context, src io.ReadSeeker, pages []int, dst io.Writer) error
	// Merge concatenates the source PDFs into dst in the given order.
	Merge(ctx context.Context, sources []io.ReadSeeker, dst io.Writer) error
}
