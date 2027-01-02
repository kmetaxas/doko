package tesseract

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewExtractorWithMissingBinaryFails(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-tesseract")

	extractor, err := NewExtractorWithBinary(missing)
	if err == nil {
		t.Fatalf("NewExtractorWithBinary(%q) = %v, want error", missing, extractor)
	}
	if !errors.Is(err, ErrBinaryNotFound) {
		t.Errorf("error = %v, want it to wrap ErrBinaryNotFound", err)
	}
	if !strings.Contains(err.Error(), "tesseract") {
		t.Errorf("error = %v, want it to name the tesseract binary", err)
	}
	if !strings.Contains(err.Error(), missing) {
		t.Errorf("error = %v, want it to include the missing path", err)
	}
}

func TestExtractEmptyImageReturnsError(t *testing.T) {
	extractor := &TesseractExtractor{binary: "/nonexistent/tesseract"}

	_, err := extractor.Extract(context.Background(), nil, []string{"eng"})
	if err == nil {
		t.Fatal("Extract: got nil error, want error for an empty image")
	}
	if !strings.Contains(err.Error(), "empty") {
		t.Errorf("error = %v, want it to mention an empty image", err)
	}
}

func TestExtractHonorsCanceledContext(t *testing.T) {
	extractor := &TesseractExtractor{binary: "/nonexistent/tesseract"}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := extractor.Extract(ctx, []byte("\x89PNG\r\n\x1a\n"), []string{"eng"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Extract error = %v, want context.Canceled", err)
	}
}

func TestExtractReadsRenderedText(t *testing.T) {
	requireBinary(t, "tesseract")
	extractor := newTestExtractor(t)

	image := renderTextImage(t, "HELLO WORLD", 12)

	result, err := extractor.Extract(context.Background(), image, []string{"eng"})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	got := strings.ToUpper(result.Text)
	if !containsAny(got, "HELLO", "HE11O", "HELL", "WORLD", "W0RLD") {
		t.Fatalf("Extract text = %q, want it to contain a recognizable word", result.Text)
	}
	if result.Confidence < 0 || result.Confidence > 1 {
		t.Errorf("Confidence = %v, want a value in [0, 1]", result.Confidence)
	}
	t.Logf("text = %q, confidence = %.4f", strings.TrimSpace(result.Text), result.Confidence)
}

func TestExtractDefaultsToEnglishWithoutLanguages(t *testing.T) {
	requireBinary(t, "tesseract")
	extractor := newTestExtractor(t)

	result, err := extractor.Extract(context.Background(), renderTextImage(t, "HELLO", 12), nil)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if strings.TrimSpace(result.Text) == "" {
		t.Fatal("Extract returned empty text, want the default language to be used")
	}
}

func TestLanguageSpec(t *testing.T) {
	tests := []struct {
		name      string
		languages []string
		want      string
	}{
		{name: "nil defaults to english", languages: nil, want: DefaultLanguage},
		{name: "empty slice defaults to english", languages: []string{}, want: DefaultLanguage},
		{name: "single language", languages: []string{"eng"}, want: "eng"},
		{name: "joined with plus", languages: []string{"eng", "deu"}, want: "eng+deu"},
		{name: "blank entries are dropped", languages: []string{" eng ", "", "  "}, want: "eng"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := languageSpec(test.languages); got != test.want {
				t.Errorf("languageSpec(%q) = %q, want %q", test.languages, got, test.want)
			}
		})
	}
}

func TestParseTSVConfidenceAveragesWordRows(t *testing.T) {
	tsv := strings.Join([]string{
		"level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext",
		"1\t1\t0\t0\t0\t0\t0\t0\t800\t120\t-1\t",
		"5\t1\t1\t1\t1\t1\t20\t20\t100\t40\t96.5\tHELLO",
		"5\t1\t1\t1\t1\t2\t140\t20\t100\t40\t90\tWORLD",
		"5\t1\t1\t1\t1\t3\t260\t20\t100\t40\t-1\t",
	}, "\n")

	got, err := parseTSVConfidence([]byte(tsv))
	if err != nil {
		t.Fatalf("parseTSVConfidence: %v", err)
	}
	const want = 0.9325
	if diff := got - want; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("confidence = %v, want %v", got, want)
	}
}

func TestParseTSVConfidenceWithoutWordRowsReturnsError(t *testing.T) {
	for name, tsv := range map[string]string{
		"empty":     "",
		"header":    "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext",
		"no words":  "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n1\t1\t0\t0\t0\t0\t0\t0\t1\t1\t-1\t",
		"short row": "header\n5\t1",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseTSVConfidence([]byte(tsv)); err == nil {
				t.Fatal("parseTSVConfidence: got nil error, want error")
			}
		})
	}
}

func TestImageExtension(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n0000")
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00}

	tests := []struct {
		name  string
		image []byte
		want  string
	}{
		{name: "png", image: png, want: ".png"},
		{name: "jpeg", image: jpeg, want: ".jpg"},
		{name: "unknown", image: []byte("GIF89a"), want: ".img"},
		{name: "empty", image: nil, want: ".img"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := imageExtension(test.image); got != test.want {
				t.Errorf("imageExtension(%q) = %q, want %q", test.image, got, test.want)
			}
		})
	}
}

// containsAny reports whether s contains at least one of the candidates.
func containsAny(s string, candidates ...string) bool {
	for _, candidate := range candidates {
		if strings.Contains(s, candidate) {
			return true
		}
	}
	return false
}

func TestExtractPageProducesTextConfidenceAndOverlay(t *testing.T) {
	extractor, err := NewExtractor()
	if err != nil {
		t.Skipf("tesseract not installed: %v", err)
	}

	result, err := extractor.ExtractPage(context.Background(), renderTextImage(t, "HELLO", 12), []string{"eng"})
	if err != nil {
		t.Fatalf("ExtractPage: %v", err)
	}
	if !strings.Contains(strings.ToUpper(result.Text), "HELLO") {
		t.Fatalf("text = %q, want HELLO", result.Text)
	}
	if result.Confidence <= 0 {
		t.Fatalf("confidence = %v, want > 0", result.Confidence)
	}
	if len(result.OverlayPDF) == 0 {
		t.Fatal("no overlay PDF produced")
	}
	if string(result.OverlayPDF[:5]) != "%PDF-" {
		t.Fatalf("overlay = %q..., want a PDF", string(result.OverlayPDF[:5]))
	}
}

func TestExtractPageFallsBackWhenOverlayUnavailable(t *testing.T) {
	// A fake tesseract that behaves normally but fails whenever the
	// text-only PDF pass is requested: the page's text must still come
	// through, with no overlay.
	script := `#!/bin/sh
skip=0
n=0
base=""
for arg in "$@"; do
	case "$arg" in
	-c|-l) skip=1 ;;
	textonly_pdf=1) exit 1 ;;
	*)
		if [ "$skip" = "1" ]; then skip=0; else
			n=$((n+1))
			if [ "$n" = "2" ]; then base="$arg"; fi
		fi
		;;
	esac
done
printf 'FAKE RECOGNIZED TEXT\n' > "$base.txt"
printf 'level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\n' > "$base.tsv"
printf '5\t1\t1\t1\t1\t1\t0\t0\t100\t50\t96\n' >> "$base.tsv"
`
	bin := filepath.Join(t.TempDir(), "fake-tesseract")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	extractor, err := NewExtractorWithBinary(bin)
	if err != nil {
		t.Fatal(err)
	}

	result, err := extractor.ExtractPage(context.Background(), []byte("\x89PNG\r\n\x1a\n"), []string{"eng"})
	if err != nil {
		t.Fatalf("ExtractPage with broken pdf output: %v", err)
	}
	if result.Text != "FAKE RECOGNIZED TEXT\n" {
		t.Fatalf("text = %q", result.Text)
	}
	if result.Confidence != 0.96 {
		t.Fatalf("confidence = %v, want 0.96", result.Confidence)
	}
	if result.OverlayPDF != nil {
		t.Fatal("overlay must be absent when the pdf pass fails")
	}

	// The plain two-output pass against the same binary works too.
	plain, err := extractor.Extract(context.Background(), []byte("\x89PNG\r\n\x1a\n"), []string{"eng"})
	if err != nil || plain.Text != "FAKE RECOGNIZED TEXT\n" {
		t.Fatalf("Extract = %+v, %v", plain, err)
	}
}
