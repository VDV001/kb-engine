package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

func TestChatNoteFileAndIndexAfterRestart(t *testing.T) {
	dir := t.TempDir()
	source := desktopconfig.Source{ID: "notes", Kind: desktopconfig.KindFolder, Path: dir, Enabled: true}
	cfg := desktopconfig.Config{Sources: []desktopconfig.Source{source}}
	_, idx, err := newAPI(cfg, "", extraction{})
	if err != nil {
		t.Fatal(err)
	}
	idx.start(t.Context())
	waitIdle(t, idx)

	var opened string
	a := &App{
		files: idx.files, index: idx,
		settings: &folderSettings{cfg: cfg, applied: []string{dir}},
		run: func(_ string, args ...string) error {
			opened = args[len(args)-1]
			return nil
		},
	}
	const title, body = "Дневник планирования", "Сапфировый экспедиционный маяк."
	got, err := a.SaveChatNote(source.ID, title, body)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, title+".md")
	if got != path {
		t.Fatalf("saved at %q, want %q", got, path)
	}
	if _, err := a.SaveChatNote(source.ID, title, "дубль"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("duplicate save: %v", err)
	}
	if err := a.Open(path); err != nil || opened != path {
		t.Fatalf("open %q, err=%v", opened, err)
	}
	want := "# " + title + "\n\n" + body + "\n"
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Fatalf("saved %q, err=%v", data, err)
	}

	assertSearch := func(ix *indexer) {
		t.Helper()
		if st := waitIdle(t, ix); st.Error != "" {
			t.Fatalf("index build failed: %s", st.Error)
		}
		for _, q := range []string{title, "сапфировый экспедиционный"} {
			hits, err := ix.files.Search(q, 5)
			if err != nil || len(hits) != 1 || hits[0].Doc.Path() != path {
				t.Fatalf("search %q: %v, err=%v", q, hits, err)
			}
		}
	}
	assertSearch(idx)
	if state := a.ChatNoteIndex(path); state.Status != "ready" {
		t.Fatalf("saved note index: %+v", state)
	}

	_, restarted, err := newAPI(cfg, "", extraction{})
	if err != nil {
		t.Fatal(err)
	}
	restarted.start(t.Context())
	assertSearch(restarted)
}

func TestChatNoteRejectsInvalidOrDisconnectedDestinations(t *testing.T) {
	dir, unconnected := t.TempDir(), t.TempDir()
	on := desktopconfig.Source{ID: "notes", Kind: desktopconfig.KindFolder, Path: dir, Enabled: true}
	off := desktopconfig.Source{ID: "off", Kind: desktopconfig.KindFolder, Path: unconnected}
	cfg := desktopconfig.Config{Sources: []desktopconfig.Source{on, off}}
	_, idx, err := newAPI(cfg, "", extraction{})
	if err != nil {
		t.Fatal(err)
	}
	a := &App{files: idx.files, index: idx, settings: &folderSettings{cfg: cfg, applied: []string{dir}}}
	for _, tc := range []struct{ id, title, text string }{
		{"notes", "../за пределами", "текст"},
		{"notes", "CON", "текст"},
		{"notes", "Скрытая.bak", "текст"},
		{"notes", "Заметка", "  "},
		{"off", "Заметка", "текст"},
		{unconnected, "Заметка", "текст"},
	} {
		if path, err := a.SaveChatNote(tc.id, tc.title, tc.text); err == nil || path != "" {
			t.Errorf("saved unexpectedly: %+v -> %q, %v", tc, path, err)
		}
	}
	for _, folder := range []string{dir, unconnected} {
		if entries, err := os.ReadDir(folder); err != nil || len(entries) > 0 {
			t.Errorf("unexpected files in %q: %v, err=%v", folder, entries, err)
		}
	}
}
