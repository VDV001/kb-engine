package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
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
