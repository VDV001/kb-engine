package marketledger

import (
	"archive/zip"
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestDOCXKeepsTablesAndNumbers(t *testing.T) {
	d := NewDesk(filepath.Join(t.TempDir(), "check.json"))
	if err := d.ledger.ImportWithBindings(fakeRecords(), fakeBindings()); err != nil {
		t.Fatal(err)
	}
	result, err := d.Export(t.Context(), Query{From: "2026-12-06", To: "2026-12-06", Channel: "Wildberries"}, "docx")
	if err != nil {
		t.Fatal(err)
	}
	content, err := zip.NewReader(bytes.NewReader(result.Data), int64(len(result.Data)))
	if err != nil {
		t.Fatal(err)
	}
	body, err := content.Open("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := body.Close(); err != nil {
			t.Errorf("close word/document.xml: %v", err)
		}
	}()
	raw, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"<w:tbl>", "Wildberries", "1500.00", "1000.00", "200.00", "Списание FIFO"} {
		if !strings.Contains(string(raw), word) {
			t.Errorf("missing %q in Word report", word)
		}
	}
}
