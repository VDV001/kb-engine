package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/extractcache"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filesearch"
)

func TestPDFReadAndOpenVersionKeepIndependentScopeChecks(t *testing.T) {
	home := t.TempDir()
	cfgPath := filepath.Join(home, "config.json")
	cfg := desktopconfig.Config{}
	cache := extractcache.Cache{Dir: desktopconfig.ExtractDir(cfgPath)}
	makePDF := func(source, name, text string) string {
		t.Helper()
		root := filepath.Join(home, source)
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(root, name)
		if err := os.WriteFile(file, []byte("%PDF-1.4\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := cache.PutVerified(file, info.ModTime(), []byte("%PDF-1.4\n"), text); err != nil {
			t.Fatal(err)
		}
		return file
	}
	a := makePDF("a", "Смета_2026_11_03.pdf", "Первая папка")
	_ = makePDF("a", "Смета_2026_11_07.pdf", "Новая версия первой папки")
	b := makePDF("b", "Смета_2026_11_03.pdf", "Вторая папка")
	_ = makePDF("b", "Смета_2026_11_07.pdf", "Новая версия второй папки")
	nested := makePDF(filepath.Join("b", "restricted"), "Итог_2026_11_03.pdf", "Вложенная папка")
	for _, id := range []string{"a", "b"} {
		cfg.Sources = append(cfg.Sources, desktopconfig.Source{ID: id, Kind: desktopconfig.KindFolder, Path: filepath.Join(home, id), Enabled: true})
	}
	cfg.Sources = append(cfg.Sources, desktopconfig.Source{
		ID: "restricted", Kind: desktopconfig.KindFolder, Path: filepath.Dir(nested), Enabled: true,
	})
	write := func() {
		t.Helper()
		if err := desktopconfig.Write(cfgPath, cfg); err != nil {
			t.Fatal(err)
		}
	}
	write()
	x, err := newFileIndex(cfgPath, home, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = x.src.Close() })
	versions := newVersionsAgent(x)
	if text, err := x.Read(a); err != nil || text != "Первая папка" {
		t.Fatalf("previous read_file changed before policy: %q %v", text, err)
	}
	if text, err := versions.Text(t.Context(), a); err == nil {
		t.Fatalf("open_version bypassed list: %q", text)
	}
	if families, err := versions.Families(t.Context(), ""); err != nil || len(families) == 0 {
		t.Fatalf("families=%+v, error=%v", families, err)
	}
	for file, want := range map[string]string{a: "Первая папка", b: "Вторая папка"} {
		if text, err := versions.Text(t.Context(), file); err != nil || text != want {
			t.Errorf("selected version resolved to another source: %q %v, want %q", text, err, want)
		}
	}
	if err := cfg.SetCapabilityAccess(domain.ReadLocalPDFID, "a", false); err != nil {
		t.Fatal(err)
	}
	write()
	if _, err := x.Read(a); !errors.Is(err, filesearch.ErrNotAllowed) {
		t.Errorf("read_file after revoke: %v", err)
	}
	if _, err := versions.Text(t.Context(), a); !errors.Is(err, filesearch.ErrNotAllowed) {
		t.Errorf("open_version after revoke: %v", err)
	}
	if text, err := versions.Text(t.Context(), b); err != nil || text != "Вторая папка" {
		t.Errorf("revoking one source changed the other: %q %v", text, err)
	}
	if err := cfg.SetCapabilityAccess(domain.ReadLocalPDFID, "restricted", false); err != nil {
		t.Fatal(err)
	}
	write()
	if text, err := x.Read(nested); !errors.Is(err, filesearch.ErrNotAllowed) {
		t.Errorf("parent folder bypassed explicitly revoked nested source: %q %v", text, err)
	}
	if text, err := x.Read(b); err != nil || text != "Вторая папка" {
		t.Errorf("nested revocation incorrectly blocked sibling PDF: %q %v", text, err)
	}
}
