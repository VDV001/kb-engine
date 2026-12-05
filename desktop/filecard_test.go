package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/extractcache"
)

func TestOpenSelectedFileUsesCheckedBytesWhenOriginalChanges(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "report.md")
	if err := os.WriteFile(path, []byte("selected bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, idx, err := newAPI(desktopconfig.Config{Roots: []string{root}}, "", extraction{})
	if err != nil {
		t.Fatal(err)
	}
	card, err := idx.latestSource().DescribeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	app := newApp(idx.files, nil, idx)
	t.Cleanup(app.filePreviews.close)
	app.run = func(_ string, args ...string) error {
		if err := os.WriteFile(path, []byte("new bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		opened := args[len(args)-1]
		data, err := os.ReadFile(opened)
		if err != nil || string(data) != "selected bytes" {
			t.Fatalf("OS received %q (original %q), read %q, %v", opened, path, data, err)
		}
		if opened == path {
			t.Fatal("OS received the mutable original path")
		}
		return nil
	}
	if err := app.OpenSelectedFile(card.Ref, false); err != nil {
		t.Fatal(err)
	}
}

// The MCP acceptance test uses the same PDFs and the same selected revision.
func TestFileCardSharedFixture(t *testing.T) {
	profile := t.TempDir()
	root := filepath.Join(profile, "documents")
	if err := os.CopyFS(root, os.DirFS("../testdata/file-card")); err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(root, "first", "Overview_2026_12_03.pdf")
	other := filepath.Join(root, "second", filepath.Base(selected))
	cache := extractcache.Cache{Dir: desktopconfig.ExtractDir(filepath.Join(profile, "config.json"))}
	info, err := os.Stat(selected)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(selected)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.PutVerified(selected, info.ModTime(), original, "Final cover Final estimate"); err != nil {
		t.Fatal(err)
	}
	ext := extraction{cache: cache}
	if helper := os.Getenv("DVK_TEST_PDF_HELPER"); helper != "" {
		ext.helper = extractcache.Helper{Bin: helper}
	}
	cfg := desktopconfig.Config{Roots: []string{root}}
	_, idx, err := newAPI(cfg, "", ext)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := idx.files.Build(ctx); err != nil {
		t.Fatal(err)
	}
	app := newApp(idx.files, nil, idx)
	app.ctx = ctx
	app.versions = newVersionsDesk(idx.latestSource, filepath.Join(profile, "version-marks.json"))
	t.Cleanup(app.filePreviews.close)
	if _, err := app.versions.Families(ctx, "", false); err != nil {
		t.Fatal(err)
	}
	if err := app.versions.SetCurrent(selected, true); err != nil {
		t.Fatal(err)
	}
	card, err := app.FileCard(selected)
	if err != nil || card.Source != root || card.Format != "pdf" || card.Ref.Path != selected ||
		card.Version.Number != 2 || !card.Version.Current || card.Index != "current" {
		t.Fatalf("selected card = %+v, err = %v", card, err)
	}
	duplicate, err := app.FileCard(other)
	if err != nil || duplicate.Ref.Path != other || duplicate.Ref.Revision == card.Ref.Revision {
		t.Fatalf("same name in another folder: card = %+v, err = %v", duplicate, err)
	}

	pdf, err := os.ReadFile(selected)
	if err != nil {
		t.Fatal(err)
	}
	app.run = func(_ string, args ...string) error {
		got, err := os.ReadFile(args[len(args)-1])
		if err != nil || !bytes.Equal(got, pdf) {
			t.Fatalf("original sent to OS = %q, err = %v", got, err)
		}
		return nil
	}
	if err := app.OpenSelectedFile(card.Ref, false); err != nil {
		t.Fatal(err)
	}
	t.Run("native page", func(t *testing.T) {
		if ext.helper == nil {
			t.Skip("set DVK_TEST_PDF_HELPER to the built native extractor")
		}
		page, err := app.FilePDFPage(card.Ref, 2, 0)
		if err != nil || page.Reference.FileRef != card.Ref || page.Reference.Page != 2 ||
			page.Pages != 2 || strings.TrimSpace(page.Text) != "Final estimate" {
			t.Fatalf("page = %+v, err = %v", page, err)
		}
	})
	if err := os.WriteFile(selected, append(pdf, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := app.FilePDFPage(card.Ref, 2, 0); err == nil {
		t.Fatal("stale revision still returned a page")
	}
	stale, err := app.FileCard(selected)
	if err != nil || stale.Index != "stale" || stale.Ref.Revision == card.Ref.Revision {
		t.Fatalf("stale card = %+v, err = %v", stale, err)
	}
}

func TestFilePreviewStoreDoesNotReopenAfterShutdown(t *testing.T) {
	var previews filePreviewStore
	t.Cleanup(previews.close)
	path, err := previews.save("report.pdf", []byte("checked"))
	if err != nil {
		t.Fatal(err)
	}
	previews.close()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("temporary preview still exists after shutdown: %v", err)
	}
	if _, err := previews.save("report.pdf", []byte("checked")); err == nil {
		t.Fatal("a late request allocated a new preview after shutdown")
	}
}

func TestFilePreviewStoreRemovesIncompleteCopy(t *testing.T) {
	var previews filePreviewStore
	t.Cleanup(previews.close)
	if _, err := previews.save(".", []byte("checked")); err == nil {
		t.Fatal("unexpected write to a directory")
	}
	dirs, err := os.ReadDir(previews.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) != 0 {
		t.Fatalf("failed save left a partial preview: %v", dirs)
	}
}
