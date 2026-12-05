package extractcache_test

import (
	"errors"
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
