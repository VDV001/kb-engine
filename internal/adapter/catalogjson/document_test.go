package catalogjson_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/catalogjson"
	"github.com/daniil/kb-engine/internal/domain"
)

func TestCatalogRejectsMalformedDocumentOnReadAndAppend(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{name: "missing closing brace", raw: `{"entries":[]`},
		{name: "second document", raw: `{"entries":[]}{"entries":[]}`},
		{name: "non JSON suffix", raw: `{"entries":[]} invalid`},
		{name: "null document", raw: `null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.raw)
			if _, err := catalogjson.Decode(bytes.NewReader(raw)); err == nil {
				t.Error("Decode accepted a malformed catalog")
			}
			path := filepath.Join(t.TempDir(), "catalog.json")
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			entry := newArticleEntry(t, 1, "Synthetic article", "https://example.test/article")
			if err := catalogjson.AppendEntries(path, []domain.Entry{entry}); err == nil {
				t.Error("AppendEntries accepted a malformed catalog")
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, raw) {
				t.Errorf("failed append changed the catalog: %q (%v)", got, err)
			}
		})
	}
}
