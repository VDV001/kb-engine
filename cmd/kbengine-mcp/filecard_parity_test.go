package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/extractcache"
	"github.com/daniil/kb-engine/internal/adapter/mcpserver"
	"github.com/daniil/kb-engine/internal/adapter/pdfread"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/search"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The desktop acceptance test uses the same PDFs and the same selected revision.
func TestMCPFileCardSharedFixture(t *testing.T) {
	profile := t.TempDir()
	root := filepath.Join(profile, "documents")
	if err := os.CopyFS(root, os.DirFS("../../testdata/file-card")); err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(root, "first", "Overview_2026_12_03.pdf")
	other := filepath.Join(root, "second", filepath.Base(selected))
	cfgPath := filepath.Join(profile, "config.json")
	cfg := desktopconfig.Config{Roots: []string{root}}
	if err := desktopconfig.Write(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(selected)
	if err != nil {
		t.Fatal(err)
	}
	cache := extractcache.Cache{Dir: desktopconfig.ExtractDir(cfgPath)}
	original, err := os.ReadFile(selected)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.PutVerified(selected, info.ModTime(), original, "Final cover Final estimate"); err != nil {
		t.Fatal(err)
	}
	x, err := newFileIndex(cfgPath, profile, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = x.src.Close() })
	ctx := t.Context()
	now := time.Now()
	x.touch(now)
	x.refresh(ctx, now)
	versions := newVersionsAgent(x)
	if _, err := versions.Families(ctx, "Overview"); err != nil {
		t.Fatal(err)
	}
	if err := versions.desk.SetCurrent(selected, true); err != nil {
		t.Fatal(err)
	}

	server := mcpserver.New(nil, search.Matcher{}, mcpserver.Config{Version: "test", Files: x, Versions: versions})
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	call := func(tool string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		out, err := client.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	describe := func(path string) domain.FileCard {
		t.Helper()
		var card domain.FileCard
		out := call("describe_file", map[string]any{"path": path})
		readCardFixtureJSON(t, out, &card)
		return card
	}
	card := describe(selected)
	if card.Source != root || card.Format != "pdf" || card.Ref.Path != selected ||
		card.Version.Number != 2 || !card.Version.Current || card.Index != "current" {
		t.Fatalf("selected card = %+v", card)
	}
	duplicate := describe(other)
	if duplicate.Ref.Path != other || duplicate.Ref.Revision == card.Ref.Revision {
		t.Fatalf("same name in another folder: card = %+v", duplicate)
	}
	raw, err := os.ReadFile(selected)
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(profile, "outside.pdf")
	if err := os.WriteFile(outside, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := call("describe_file", map[string]any{"path": outside}); !got.IsError || got.StructuredContent != nil {
		t.Fatalf("outside metadata was not denied: %+v", got)
	}
	pageArgs := map[string]any{"path": card.Ref.Path, "revision": card.Ref.Revision, "page": 2}
	t.Run("native page", func(t *testing.T) {
		if os.Getenv("DVK_TEST_PDF_HELPER") == "" {
			t.Skip("build the test binary next to the native extractor and set DVK_TEST_PDF_HELPER")
		}
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := extractcache.HelperNextTo(exe); !ok {
			t.Fatal("build the test binary next to kb-extract")
		}
		var page pdfread.Page
		readCardFixtureJSON(t, call("read_pdf_page", pageArgs), &page)
		if page.Reference.FileRef != card.Ref || page.Reference.Page != 2 ||
			page.Pages != 2 || strings.TrimSpace(page.Text) != "Final estimate" {
			t.Fatalf("page = %+v", page)
		}
	})
	if err := os.WriteFile(selected, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := call("read_pdf_page", pageArgs); !got.IsError || got.StructuredContent != nil {
		t.Fatalf("stale revision still returned a page: %+v", got)
	}
	if stale := describe(selected); stale.Index != "stale" || stale.Ref.Revision == card.Ref.Revision {
		t.Fatalf("stale card = %+v", stale)
	}
}

func readCardFixtureJSON(t *testing.T, out *mcp.CallToolResult, target any) {
	t.Helper()
	if len(out.Content) != 1 {
		t.Fatalf("expected a single JSON response: %+v", out)
	}
	body, ok := out.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("unexpected MCP content: %T", out.Content[0])
	}
	if out.IsError {
		t.Fatalf("MCP tool failed: %s", body.Text)
	}
	if err := json.Unmarshal([]byte(body.Text), target); err != nil {
		t.Fatalf("not JSON: %v (%s)", err, body.Text)
	}
}
