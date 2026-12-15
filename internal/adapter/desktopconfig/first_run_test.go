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
