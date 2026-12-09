package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/usecase/drift"
)

func TestRecordDriftRejectsURLChangedAfterScan(t *testing.T) {
	path := writeCatalog(t, `{"entries":[{"id":1,"title":"Edited","category":"golang","status":"keep","url":"https://example.org/new"}]}`)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rep := drift.Report{Results: []drift.Result{{
		EntryID: 1, URL: "https://example.org/old", Code: 301,
		Location: "https://example.org/redirect", CheckedAt: time.Now(),
	}}}
	var out, stderr bytes.Buffer
	if exit := recordDrift(rep, path, true, &out, &stderr); exit != 1 || !strings.Contains(stderr.String(), "changed since scan") {
		t.Errorf("exit=%d stdout=%s stderr=%s", exit, &out, &stderr)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("stale result changed the catalog: %s, %v", after, err)
	}
}

func TestRecordDriftAcceptsLegacyWhitespaceInURL(t *testing.T) {
	path := writeCatalog(t, `{"entries":[{"id":1,"title":"Entry","category":"golang","status":"keep","url":"https://example.org/page "}]}`)
	rep := drift.Report{Results: []drift.Result{{
		EntryID: 1, URL: "https://example.org/page ", Code: 200, CheckedAt: time.Now(),
	}}}
	var out, stderr bytes.Buffer
	if exit := recordDrift(rep, path, false, &out, &stderr); exit != 0 {
		t.Errorf("exit=%d stdout=%s stderr=%s", exit, &out, &stderr)
	}
}
