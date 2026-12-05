package extractcache_test

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/extractcache"
)

func TestPDFPageProtocolReturnsSelectedPageAndKeepsBoundaries(t *testing.T) {
	h := extractcache.Helper{Bin: fakeHelper(t, `
		[ "$1:$2:$3" = "-:pdf-page:2" ] || exit 8
		[ "$(cat)" = "%PDF-example" ] || exit 9
		printf '%s' '{"page":2,"pages":3,"status":"text","text":"Страница вторая"}'
	`)}
	p, err := h.PDFPage(t.Context(), strings.NewReader("%PDF-example"), 2)
	if err != nil || p.Number != 2 || p.Total != 3 || p.Status != "text" || p.Text != "Страница вторая" {
		t.Fatalf("got %+v, %v", p, err)
	}
}

func TestPDFPageProtocolDistinguishesInvalidInputs(t *testing.T) {
	for _, cs := range []struct {
		script string
		err    error
	}{
		{"exit 2", extractcache.ErrUnreadable},
		{"exit 4", extractcache.ErrPDFPageRange},
		{`printf '%s' '{"page":1,"pages":3,"status":"text","text":"wrong page"}'`, extractcache.ErrPDFPageProtocol},
		{`printf '%s' '{"page":2,"pages":3,"status":"unknown"}'`, extractcache.ErrPDFPageProtocol},
	} {
		h := extractcache.Helper{Bin: fakeHelper(t, cs.script)}
		if _, err := h.PDFPage(t.Context(), strings.NewReader("%PDF-example"), 2); !errors.Is(err, cs.err) {
			t.Fatalf("%s: %v, want %v", cs.script, err, cs.err)
		}
	}
}

func TestNativePDFBlankPageDoesNotRequireOCR(t *testing.T) {
	bin := os.Getenv("DVK_TEST_PDF_HELPER")
	if runtime.GOOS != "darwin" || bin == "" {
		t.Skip("set DVK_TEST_PDF_HELPER to the built macOS extractor")
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>",
		"<< /Length 0 >>\nstream\n\nendstream",
	}
	var pdf strings.Builder
	pdf.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, len(objects))
	for n, body := range objects {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", n+1, body)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	page, err := (extractcache.Helper{Bin: bin}).PDFPage(t.Context(), strings.NewReader(pdf.String()), 1)
	if err != nil || page.Number != 1 || page.Total != 1 || page.Status != "empty" || page.Text != "" {
		t.Fatalf("blank page = %+v, error %v", page, err)
	}
}
