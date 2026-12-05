package pdfread_test

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/extractcache"
	"github.com/daniil/kb-engine/internal/adapter/pdfread"
	"github.com/daniil/kb-engine/internal/domain"
)

type readerFunc func(domain.FileRef) ([]byte, error)

func (rf readerFunc) ReadFileRef(ref domain.FileRef) ([]byte, error) { return rf(ref) }

type extractorFunc func(context.Context, io.Reader, int) (extractcache.PDFPage, error)

func (f extractorFunc) PDFPage(ctx context.Context, r io.Reader, page int) (extractcache.PDFPage, error) {
	return f(ctx, r, page)
}

func TestPDFReadKeepsOriginalPageAndContinuesWithoutGap(t *testing.T) {
	ref := domain.FileRef{Path: filepath.Join(t.TempDir(), "report.pdf"), Revision: "chosen-revision"}
	source := readerFunc(func(got domain.FileRef) ([]byte, error) {
		if got != ref {
			t.Fatalf("received reference %+v", got)
		}
		return []byte("verified PDF"), nil
	})
	text := strings.Repeat("страница ", 2100) + "конец"
	helper := extractorFunc(func(_ context.Context, in io.Reader, page int) (extractcache.PDFPage, error) {
		data, err := io.ReadAll(in)
		if err != nil || string(data) != "verified PDF" || page != 2 {
			t.Fatalf("expected selected PDF and page, got %q, %d, %v", data, page, err)
		}
		return extractcache.PDFPage{Number: page, Total: 3, Status: "ocr", Text: text}, nil
	})
	chunk, err := pdfread.Read(t.Context(), source, helper, ref, 2, 0)
	if err != nil || chunk.Page != 2 || chunk.Pages != 3 || chunk.Status != "ocr" || chunk.Reference.Page != 2 || chunk.Reference.FileRef != ref || chunk.NextOffset == 0 {
		t.Fatalf("unexpected first chunk: page %d, pages %d, ref %v, next %d, err %v", chunk.Page, chunk.Pages, chunk.Reference, chunk.NextOffset, err)
	}
	last, err := pdfread.Read(t.Context(), source, helper, ref, 2, chunk.NextOffset)
	if err != nil || last.NextOffset != 0 || chunk.Text+last.Text != text {
		t.Fatalf("continuation omitted or repeated characters: next = %d, err %v", last.NextOffset, err)
	}
}

func TestPDFReadChecksReferenceBeforeExtraction(t *testing.T) {
	changed := errors.New("the source revision is gone")
	source := readerFunc(func(domain.FileRef) ([]byte, error) { return nil, changed })
	helper := extractorFunc(func(context.Context, io.Reader, int) (extractcache.PDFPage, error) {
		t.Fatal("unverified content entered the extractor")
		return extractcache.PDFPage{}, nil
	})
	if _, err := pdfread.Read(t.Context(), source, helper, domain.FileRef{Path: "report.pdf"}, 1, 0); !errors.Is(err, changed) {
		t.Fatal(err)
	}
}
