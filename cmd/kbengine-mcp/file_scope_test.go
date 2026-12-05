package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/extractcache"
	"github.com/daniil/kb-engine/internal/usecase/filesearch"
)

func TestFileAccessRevokesWithoutPolling(t *testing.T) {
	for _, mode := range []string{"deleted", "unreadable", "unavailable replacement", "retained folder"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			revoked := filepath.Join(dir, "revoked")
			retained := filepath.Join(dir, "retained")
			cfgPath := filepath.Join(dir, "config.json")
			note := filepath.Join(revoked, "report.md")
			public := filepath.Join(retained, "report.md")
			version := filepath.Join(revoked, "Overview_2026_12_03.docx")
			mustWrite(t, note, "topic revoked")
			mustWrite(t, public, "topic retained")
			docx(t, filepath.Join(revoked, "Overview_2026_12_01.docx"), "previous")
			docx(t, version, "selected")
			at := time.Now().Add(-time.Minute)
			saveConfig(t, cfgPath, desktopconfig.Config{Roots: []string{revoked, retained}}, at)

			x, err := newFileIndex(cfgPath, dir, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = x.src.Close() })
			ctx := t.Context()
			now := time.Now()
			x.touch(now)
			x.refresh(ctx, now)
			v := newVersionsAgent(x)
			if text, err := x.Read(note); err != nil || text != "topic revoked" {
				t.Fatalf("original read = %q, %v", text, err)
			}
			if hits, err := x.Search("topic", 10); err != nil || len(hits) != 2 {
				t.Fatalf("original search = %+v, %v", hits, err)
			}
			if fams, err := v.Families(ctx, "Overview"); err != nil || len(fams) != 1 {
				t.Fatalf("original version list = %+v, %v", fams, err)
			}
			if text, err := v.Text(ctx, version); err != nil || text != "selected\n" {
				t.Fatalf("original version = %q, %v", text, err)
			}

			switch mode {
			case "deleted":
				if err := os.Remove(cfgPath); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				if err := os.WriteFile(cfgPath, []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "unavailable replacement":
				saveConfig(t, cfgPath, desktopconfig.Config{Roots: []string{filepath.Join(dir, "missing")}}, at)
			case "retained folder":
				// A coarse or preserved mtime must not keep the old permission.
				saveConfig(t, cfgPath, desktopconfig.Config{Roots: []string{retained}}, at)
			}

			if text, err := x.Read(note); text != "" || !errors.Is(err, filesearch.ErrNotAllowed) {
				t.Errorf("revoked read = %q, %v", text, err)
			}
			if text, err := v.Text(ctx, version); text != "" || !errors.Is(err, filesearch.ErrNotAllowed) {
				t.Errorf("revoked version = %q, %v", text, err)
			}
			if fams, err := v.Families(ctx, "Overview"); len(fams) != 0 {
				t.Errorf("revoked versions listed = %+v, %v", fams, err)
			}
			if x.Stats().Indexed != 0 {
				t.Error("cached statistics included revoked documents")
			}
			hits, err := x.Search("topic", 10)
			if mode == "retained folder" {
				if len(hits) != 0 || !errors.Is(err, filesearch.ErrNotBuilt) {
					t.Errorf("previous corpus searched after scope changed = %+v, %v", hits, err)
				}
				if text, err := x.Read(public); err != nil || text != "topic retained" {
					t.Errorf("retained read = %q, %v", text, err)
				}
			} else if len(hits) != 0 || !errors.Is(err, filesearch.ErrNotAllowed) {
				t.Errorf("search with no authorized roots = %+v, %v", hits, err)
			}

			x.refresh(ctx, now.Add(configPollEvery))
			saveConfig(t, cfgPath, desktopconfig.Config{Roots: []string{retained}}, at)
			x.refresh(ctx, now.Add(configPollEvery*2))
			if text, err := x.svc.Read(note); text != "" || !errors.Is(err, filesearch.ErrNotAllowed) {
				t.Errorf("rebuilt index source kept revoked file: %q, %v", text, err)
			}
			if st := x.Stats(); st.Indexed != 1 {
				t.Errorf("recovered index has %+v, want one authorized document", st)
			}
			if kept, err := x.Search("topic", 10); err != nil || len(kept) != 1 || kept[0].Doc.Path() != public {
				t.Errorf("recovered search = %+v, %v", kept, err)
			}
		})
	}
}

func TestFileAccessHandlesConcurrentSettingsRefresh(t *testing.T) {
	dir := t.TempDir()
	retained := filepath.Join(dir, "retained")
	note := filepath.Join(retained, "report.md")
	mustWrite(t, note, "topic retained")
	docx(t, filepath.Join(retained, "Overview_2026_12_01.docx"), "previous")
	docx(t, filepath.Join(retained, "Overview_2026_12_03.docx"), "selected")
	other := filepath.Join(dir, "other")
	mustWrite(t, filepath.Join(other, "misc.md"), "another topic")
	cfgPath := filepath.Join(dir, "config.json")
	base := desktopconfig.Config{Roots: []string{retained}}
	withExtra := desktopconfig.Config{Roots: []string{retained, other}}
	saveConfig(t, cfgPath, base, time.Now())

	x, err := newFileIndex(cfgPath, dir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = x.src.Close() })
	ctx := t.Context()
	now := time.Now()
	x.touch(now)
	x.refresh(ctx, now)
	v := newVersionsAgent(x)
	var clients sync.WaitGroup
	for range 3 {
		clients.Go(func() {
			for range 6 {
				if text, err := x.Read(note); !errors.Is(err, filesearch.ErrNotAllowed) && (err != nil || text != "topic retained") {
					t.Errorf("concurrent retained read = %q, %v", text, err)
				}
				if hits, err := x.Search("topic", 10); !errors.Is(err, filesearch.ErrNotAllowed) && !errors.Is(err, filesearch.ErrNotBuilt) && (len(hits) == 0 || err != nil) {
					t.Errorf("concurrent search = %+v, %v", hits, err)
				}
				if fams, err := v.Families(ctx, "Overview"); !errors.Is(err, filesearch.ErrNotAllowed) && (len(fams) != 1 || err != nil) {
					t.Errorf("concurrent version list = %+v, %v", fams, err)
				}
				_ = x.Stats()
			}
		})
	}
	for range 6 {
		for _, cfg := range []desktopconfig.Config{withExtra, base} {
			if err := desktopconfig.Write(cfgPath, cfg); err != nil {
				t.Error(err)
				break
			}
			x.refresh(ctx, time.Now())
		}
	}
	clients.Wait()
}

func TestFileAccessRejectsPreviousRootWithSamePathAndFileStamp(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "documents")
	path := filepath.Join(root, "report.md")
	cfgPath := filepath.Join(dir, "config.json")
	now := time.Now()
	stamp := now.Add(-time.Hour)
	write := func(text string) {
		t.Helper()
		mustWrite(t, path, text)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	write("private topic")
	saveConfig(t, cfgPath, desktopconfig.Config{Roots: []string{root}}, stamp)
	x, err := newFileIndex(cfgPath, dir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = x.src.Close() })
	ctx := t.Context()
	x.touch(now)
	x.refresh(ctx, now)
	if hits, err := x.Search("private", 10); err != nil || len(hits) != 1 {
		t.Fatalf("original search = %+v, %v", hits, err)
	}
	scope, held, err := x.openCurrentScope()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	if err := os.Rename(root, filepath.Join(dir, "old-documents")); err != nil {
		t.Fatal(err)
	}
	write("visible topic")
	if text, err := held.ReadText(path); err != nil || text != "private topic" {
		t.Fatalf("in-flight handle did not retain original: %q, %v", text, err)
	}
	if x.scopeIsCurrent(scope) {
		t.Fatal("the confirmed old root was accepted after replacement")
	}
	if hits, err := x.Search("private", 10); len(hits) != 0 || !errors.Is(err, filesearch.ErrNotBuilt) {
		t.Fatalf("previous filesystem search = %+v, %v", hits, err)
	}
	if st := x.Stats(); st.Indexed != 0 {
		t.Fatalf("previous filesystem stats = %+v", st)
	}
	x.refresh(ctx, now.Add(configPollEvery))
	if hits, err := x.Search("private", 10); len(hits) != 0 || err != nil {
		t.Fatalf("rebuilt search reused private postings = %+v, %v", hits, err)
	}
	if hits, err := x.Search("visible", 10); len(hits) != 1 || err != nil {
		t.Fatalf("rebuilt search = %+v, %v", hits, err)
	}
}

func TestFileAccessRejectsLegacyOCRWithoutVerifiedRevision(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "documents")
	path := filepath.Join(root, "scan.png")
	cfgPath := filepath.Join(dir, "config.json")
	mustWrite(t, path, "first image")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	cache := extractcache.Cache{Dir: desktopconfig.ExtractDir(cfgPath)}
	if err := cache.Put(path, info.Size(), info.ModTime(), "previous private OCR"); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, path, "other image")
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	saveConfig(t, cfgPath, desktopconfig.Config{Roots: []string{root}}, time.Now())
	x, err := newFileIndex(cfgPath, dir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = x.src.Close() })
	if text, err := x.Read(path); text != "" || !errors.Is(err, filesearch.ErrNotAllowed) {
		t.Fatalf("legacy OCR exposed: %q, %v", text, err)
	}
	if err := cache.PutVerified(path, info.ModTime(), []byte("first image"), "prior verified OCR"); err != nil {
		t.Fatal(err)
	}
	if text, err := x.Read(path); text != "" || !errors.Is(err, filesearch.ErrNotAllowed) {
		t.Fatalf("OCR from the different digest was exposed: %q, %v", text, err)
	}
	if err := cache.PutVerified(path, info.ModTime(), []byte("other image"), "current verified OCR"); err != nil {
		t.Fatal(err)
	}
	if text, err := x.Read(path); text != "current verified OCR" || err != nil {
		t.Fatalf("current OCR = %q, %v", text, err)
	}
}
