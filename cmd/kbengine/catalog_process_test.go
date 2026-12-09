//go:build unix || windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/filelock"
)

func TestCatalogProcessHelper(t *testing.T) {
	if os.Getenv("KB_CATALOG_PROCESS_HELPER") != "1" {
		return
	}
	args := os.Args
	for args[0] != "--" {
		args = args[1:]
	}
	if err := os.WriteFile(args[1], nil, 0o600); err != nil {
		t.Fatal(err)
	}
	os.Exit(run(args[2:], os.Stdout, os.Stderr))
}

type catalogProcess struct {
	out  bytes.Buffer
	done chan struct{}
	err  error
}

func launchCatalogProcess(t *testing.T, ctx context.Context, args ...string) *catalogProcess {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(t.TempDir(), "ready")
	p := &catalogProcess{done: make(chan struct{})}
	cmd := exec.CommandContext(ctx, bin, append([]string{"-test.run=^TestCatalogProcessHelper$", "--", ready}, args...)...)
	cmd.Env = append(os.Environ(), "KB_CATALOG_PROCESS_HELPER=1")
	cmd.Stdout, cmd.Stderr = &p.out, &p.out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	for {
		if _, err := os.Stat(ready); err == nil {
			return p
		}
		select {
		case <-p.done:
			if _, err := os.Stat(ready); err == nil {
				return p // a short command may finish before the parent sees the marker
			}
			t.Fatalf("catalog child failed before ready: %v\n%s", p.err, &p.out)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestCatalogWritersShareLockAcrossProcesses(t *testing.T) {
	path := writeCatalog(t, `{"meta":{},"extension":{"keep":true},"entries":[{"id":1,"title":"Initial","url":"https://example.org/old?utm_source=x","category":"golang","status":"keep","future_field":{"value":7}}]}`)
	inbox := filepath.Join(t.TempDir(), "inbox")
	if err := os.Mkdir(inbox, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inbox, "batch.json"), []byte(`[{"title":"Inbox","url":"https://example.org/inbox","hub":"go"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	type writer struct {
		args []string
		proc *catalogProcess
	}
	writers := []writer{
		{args: []string{"add", "--catalog", path, "--category", "golang", "--title", "Added", "--url", "https://example.org/added"}},
		{args: []string{"set", "--catalog", path, "--ids", "1", "--title", "Updated"}},
		{args: []string{"inbox", "--catalog", path, "--inbox", inbox}},
		{args: []string{"migrate", "urls", "--catalog", path, "--apply"}},
	}
	if err := filelock.With(path, func() error {
		for i := range writers {
			writers[i].proc = launchCatalogProcess(t, ctx, writers[i].args...)
		}
		select {
		case <-time.After(300 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
		for _, w := range writers {
			select {
			case <-w.proc.done:
				t.Errorf("%s completed while another process held the catalog lock: %v\n%s", w.args[0], w.proc.err, &w.proc.out)
			default:
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, w := range writers {
		<-w.proc.done
		if w.proc.err != nil {
			t.Fatalf("%s: %v\n%s", w.args[0], w.proc.err, &w.proc.out)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Extension map[string]bool `json:"extension"`
		Entries   []struct {
			ID     int            `json:"id"`
			Title  string         `json:"title"`
			URL    string         `json:"url"`
			Future map[string]int `json:"future_field"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Entries) != 3 || !doc.Extension["keep"] ||
		doc.Entries[0].Title != "Updated" || doc.Entries[0].URL != "https://example.org/old" || doc.Entries[0].Future["value"] != 7 {
		t.Fatalf("lost update or unknown field: %s", raw)
	}
	ids, urls := make(map[int]bool), make(map[string]bool)
	for _, e := range doc.Entries {
		if ids[e.ID] {
			t.Fatalf("duplicate ID %d: %s", e.ID, raw)
		}
		ids[e.ID], urls[e.URL] = true, true
	}
	if !urls["https://example.org/inbox"] || !urls["https://example.org/added"] {
		t.Fatalf("one append disappeared: %s", raw)
	}
}

func TestCatalogMigrationReportsConflictAcrossProcesses(t *testing.T) {
	path := writeCatalog(t, `{"meta":{},"entries":[{"id":1,"title":"Original","url":"https://example.org/old?utm_source=x","category":"golang","status":"keep"}]}`)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	add := launchCatalogProcess(t, ctx, "add", "--catalog", path, "--category", "golang", "--title", "Existing destination", "--url", "https://example.org/old")
	<-add.done
	if add.err != nil {
		t.Fatalf("add: %v\n%s", add.err, &add.out)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	migrate := launchCatalogProcess(t, ctx, "migrate", "urls", "--catalog", path, "--apply")
	<-migrate.done
	if migrate.err == nil || !strings.Contains(migrate.out.String(), "https://example.org/old") {
		t.Fatalf("migration did not report conflict: %v\n%s", migrate.err, &migrate.out)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("migration rewrote on conflict: %v", err)
	}
}
