package main

import (
	"slices"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/domain"
)

func TestCapabilityAccessSettingPersistsAndKeepsHumanAccess(t *testing.T) {
	settings, _, _ := newServerSettings(t)
	app := &App{settings: settings}
	const accountID = "google-account"
	if err := settings.updateConfig(func(c *desktopconfig.Config) {
		c.Connections = append(c.Connections, desktopconfig.Connection{ID: accountID, Kind: desktopconfig.ConnGoogle, Enabled: true})
		c.Sources = append(c.Sources, desktopconfig.Source{
			ID: "drive", Kind: desktopconfig.KindGDrive, Conn: accountID,
			URL: "https://drive.google.com/drive/folders/sample", Name: "Рабочая папка", Enabled: true,
		})
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetCapabilityAccess(domain.SearchGoogleDriveID, "unknown", true); err == nil {
		t.Fatal("unknown connection accepted")
	}
	if err := app.SetCapabilityAccess(domain.SearchGoogleDriveID, accountID, true); err != nil {
		t.Fatal(err)
	}
	check := func(want domain.CapabilityStatus) {
		t.Helper()
		cfg, err := desktopconfig.Read(settings.path)
		if err != nil {
			t.Fatal(err)
		}
		_, status := cfg.DriveCapabilitySource("drive")
		if status.Status != want {
			t.Fatalf("persisted decision = %+v, want %s", status, want)
		}
		rows := app.CapabilityCatalog()
		drive := slices.IndexFunc(rows, func(row capabilityCard) bool { return row.Operation.ID == domain.SearchGoogleDriveID })
		if drive < 0 || rows[drive].Scopes[0].Human.Status != domain.CapabilityAvailable ||
			rows[drive].Scopes[0].Agent.Status != want || rows[drive].Scopes[0].Name != "Рабочая папка" {
			t.Fatalf("catalog disagrees with policy: %+v", rows)
		}
	}
	check(domain.CapabilityAvailable)
	if err := app.SetCapabilityAccess(domain.SearchGoogleDriveID, accountID, false); err != nil {
		t.Fatal(err)
	}
	check(domain.CapabilityDenied)
}
