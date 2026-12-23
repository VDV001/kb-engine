package desktopconfig_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

func TestFirstRunUsesProfileCreation(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	_, first, err := desktopconfig.LoadProfile(path, home)
	if err != nil || !first {
		t.Fatalf("first load: created=%t error=%v", first, err)
	}
	// An old profile may have no folders and no training preference.
	if err := os.WriteFile(path, []byte(`{"sources":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, first, err = desktopconfig.LoadProfile(path, home)
	if err != nil || first {
		t.Fatalf("existing profile: created=%t error=%v", first, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, first, err = desktopconfig.LoadProfile(path, home); err == nil || first {
		t.Fatal("invalid profile treated as new")
	}
}

// Start with the same filesystem a new user would have. Never remove a
// configured source just because its volume is missing at the next launch.
func TestFirstRunDiscoversLocalSources(t *testing.T) {
	for _, tc := range []struct {
		name            string
		folder, catalog bool
	}{
		{"empty", false, false}, {"file-instead-of-folder", false, false}, {"folder", true, false}, {"directory-instead-of-catalog", true, false}, {"both", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			root := filepath.Join(home, "claude-cowork")
			path := filepath.Join(home, "profile.json")
			catalog := filepath.Join(root, "knowledge-base", "_data", "catalog.json")
			if tc.folder {
				if err := os.MkdirAll(root, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "file-instead-of-folder" {
				if err := os.WriteFile(root, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "directory-instead-of-catalog" {
				if err := os.MkdirAll(catalog, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.catalog {
				makeFirstCatalog(t, home)
			}
			cfg, first, err := desktopconfig.LoadProfile(path, home)
			if err != nil || !first {
				t.Fatalf("first=%t err=%v", first, err)
			}
			if tc.folder {
				if err := os.Rename(root, root+".offline"); err != nil {
					t.Fatal(err)
				}
			}
			again, first, err := desktopconfig.LoadProfile(path, home)
			if err != nil || first {
				t.Fatalf("reopen first=%t err=%v", first, err)
			}
			for _, c := range []desktopconfig.Config{cfg, again} {
				if (len(c.FolderRoots()) != 0) != tc.folder || (c.CatalogPath() != "") != tc.catalog || len(c.Exclude) != 1 || c.Exclude[0] != "finances" {
					t.Fatalf("unexpected sources %v exclusions %v", c.Sources, c.Exclude)
				}
			}
		})
	}
}

func makeFirstCatalog(t *testing.T, home string) {
	t.Helper()
	dir := filepath.Join(home, "claude-cowork", "knowledge-base", "_data")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "catalog.json"), []byte(`{"entries":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
}
