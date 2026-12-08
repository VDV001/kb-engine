package desktopconfig_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

// A settings edit by this version must preserve unrelated settings written
// by a newer version, including payloads on an unsupported source kind.
func TestSettingsEditPreservesFutureFields(t *testing.T) {
	path := writeRaw(t, `{
		"exclude":["private"],
		"server":"https://legacy.example",
		"futureRunPolicy":{"maxBytes":9007199254740993},
		"sources":[
			{"id":"future-1","kind":"future","enabled":true,"name":"old","futureSourcePolicy":{"mode":"local"}},
			{"id":"future-2","kind":"future","enabled":true,"futureSourcePolicy":{"mode":"remove"}}
		]
	}`)
	cfg, err := desktopconfig.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Exclude = []string{"fixture-exclude"}
	// The settings window can send a fresh list of known fields. Clearing a
	// name and removing a row must still apply alongside preservation.
	cfg.Sources = []desktopconfig.Source{{ID: "future-1", Kind: "future", Enabled: true}}
	if err := desktopconfig.Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Exclude         []string
		Server          *string
		FutureRunPolicy struct {
			MaxBytes int64
		}
		Sources []struct {
			Kind               string
			Name               *string
			FutureSourcePolicy struct {
				Mode string
			}
		}
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Exclude) != 1 || stored.Exclude[0] != "fixture-exclude" {
		t.Fatalf("settings edit was not saved: %q", stored.Exclude)
	}
	if stored.Server != nil {
		t.Error("obsolete server field was restored from the stored object")
	}
	if got := stored.FutureRunPolicy.MaxBytes; got != 9007199254740993 {
		t.Errorf("unknown top-level maxBytes = %d, want 9007199254740993", got)
	}
	if len(stored.Sources) != 1 || stored.Sources[0].Kind != "future" {
		t.Fatalf("unknown source kind was not preserved: %+v", stored.Sources)
	}
	if got := stored.Sources[0].FutureSourcePolicy.Mode; got != "local" {
		t.Errorf("unknown source policy = %q, want local", got)
	}
	if stored.Sources[0].Name != nil {
		t.Error("cleared source name was restored from the stored object")
	}

	cfg.Sources = []desktopconfig.Source{{ID: "future-1", Kind: desktopconfig.KindFolder, Path: "/fixture"}}
	if err := desktopconfig.Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var replacement struct {
		Sources []map[string]json.RawMessage
	}
	if err := json.Unmarshal(raw, &replacement); err != nil {
		t.Fatal(err)
	}
	if len(replacement.Sources) != 1 || string(replacement.Sources[0]["kind"]) != `"folder"` {
		t.Fatalf("source replacement was not saved: %+v", replacement.Sources)
	}
	if _, present := replacement.Sources[0]["futureSourcePolicy"]; present {
		t.Error("replacing the source kind reused another kind's payload")
	}
}
