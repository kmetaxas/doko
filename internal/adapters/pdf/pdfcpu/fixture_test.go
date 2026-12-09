package pdfcpu

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// buildPDF returns a small but valid PDF with one page per entry in widths.
//
// Every page gets a distinctive MediaBox width (in points) and a "Page N" text
// label. Tests use the widths to assert page count and page order without
// relying on external tools such as pdfinfo or pdftotext.
func buildPDF(widths []float64) []byte {
	var buf bytes.Buffer
	var offsets []int

	buf.WriteString("%PDF-1.4\n")
	buf.Write([]byte{'%', 0xe2, 0xe3, 0xcf, 0xd3, '\n'})

	// writeObj appends an indirect object and records its byte offset for the
	// cross-reference table. Objects are numbered 1..n in call order.
	writeObj := func(format string, args ...any) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n", len(offsets))
		fmt.Fprintf(&buf, format, args...)
		buf.WriteString("\nendobj\n")
	}

	kids := make([]string, len(widths))
	for i := range widths {
		kids[i] = fmt.Sprintf("%d 0 R", 4+2*i)
	}

	writeObj("<< /Type /Catalog /Pages 2 0 R >>")
	writeObj("<< /Type /Pages /Kids [%s] /Count %d >>", joinStrings(kids), len(widths))
	writeObj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")

	for i, width := range widths {
		contentObj := 5 + 2*i
		writeObj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f 200] "+
			"/Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>",
			width, contentObj)

		stream := fmt.Sprintf("BT /F1 24 Tf 72 100 Td (Page %d) Tj ET\n", i+1)
		writeObj("<< /Length %d >>\nstream\n%sendstream", len(stream), stream)
	}

	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(offsets)+1)
	buf.WriteString("0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(offsets)+1, xref)

	return buf.Bytes()
}

// joinStrings joins values with single spaces.
func joinStrings(values []string) string {
	var buf bytes.Buffer
	for i, value := range values {
		if i > 0 {
			buf.WriteByte(' ')
		}
		buf.WriteString(value)
	}

	return buf.String()
}

// readFixture loads a committed PDF fixture from testdata.
func readFixture(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}

	return data
}
