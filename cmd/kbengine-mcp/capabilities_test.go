package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/google"
	"github.com/daniil/kb-engine/internal/domain"
)

func TestDriveCapabilityReadsLivePolicyBeforeCallingProvider(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := desktopconfig.Config{Sources: []desktopconfig.Source{
		{ID: "drive-source", Enabled: true, Kind: desktopconfig.KindGDrive,
			URL: "https://drive.google.com/drive/folders/scoped", Conn: "account"},
	}, Connections: []desktopconfig.Connection{{ID: "account", Kind: desktopconfig.ConnGoogle, Enabled: true, Share: true}}}
	change := func(enabled, share bool) {
		t.Helper()
		cfg.Connections[0].Enabled, cfg.Connections[0].Share = enabled, share
		if err := desktopconfig.Write(path, cfg); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	provider := capabilitiesAgent{configPath: path, searchDrive: func(_ context.Context, connection, folder, query string) ([]google.File, error) {
		calls++
		if connection != "account" || folder != "scoped" || query != "statement" {
			t.Fatalf("wrong search scope: %s %s %s", connection, folder, query)
		}
		if calls == 2 {
			return nil, errors.New("provider details are private")
		}
		return []google.File{{Name: "document"}}, nil
	}}
	change(true, true)
	if result := provider.SearchDrive(t.Context(), "drive-source", "statement"); result.Access.Status != domain.CapabilityAvailable || len(result.Files) != 1 {
		t.Fatalf("authorized result: %+v", result)
	}
	if result := provider.SearchDrive(t.Context(), "old-id", "statement"); result.Access.Status != domain.CapabilityMissing {
		t.Fatalf("old source id: %+v", result)
	}
	change(true, false)
	if result := provider.SearchDrive(t.Context(), "drive-source", "statement"); result.Access.Status != domain.CapabilityDenied {
		t.Fatalf("revocation: %+v", result)
	}
	change(false, true)
	if result := provider.SearchDrive(t.Context(), "drive-source", "statement"); result.Access.Status != domain.CapabilityDisabled {
		t.Fatalf("disabled account: %+v", result)
	}
	if calls != 1 {
		t.Fatalf("provider called despite access decision: %d", calls)
	}
	change(true, true)
	if result := provider.SearchDrive(t.Context(), "drive-source", "statement"); result.Access.Status != domain.CapabilityUnavailable {
		t.Fatalf("network failure: %+v", result)
	}
}
