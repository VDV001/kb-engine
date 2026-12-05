package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/domain"
)

func TestCopyPlanRequiresCurrentOptInAndKeepsFileForHumanConfirmation(t *testing.T) {
	home := t.TempDir()
	source, destination := filepath.Join(home, "source"), filepath.Join(home, "destination")
	for _, dir := range []string{source, destination} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	input := filepath.Join(source, "note.md")
	output := filepath.Join(destination, "note.md")
	if err := os.WriteFile(input, []byte("# exact revision\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	open, err := localfiles.New([]string{source, destination}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = open.Close() })
	card, err := open.DescribeFile(input)
	if err != nil {
		t.Fatal(err)
	}
	cfg := desktopconfig.Config{Sources: []desktopconfig.Source{
		{ID: "source", Path: source, Kind: desktopconfig.KindFolder, Enabled: true},
		{ID: "dest", Path: destination, Kind: desktopconfig.KindFolder, Enabled: true},
	}}
	configPath := filepath.Join(home, "config.json")
	write := func() {
		t.Helper()
		if err := desktopconfig.Write(configPath, cfg); err != nil {
			t.Fatal(err)
		}
	}
	write()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	agent := copyCapabilitiesAgent{configPath: configPath, home: home, now: func() time.Time { return now }}
	if result := agent.PlanCopy(card.Ref, "dest"); result.Access.Status != domain.CapabilityDenied || result.ID != "" {
		t.Fatalf("uncleared destination: %+v", result)
	}
	if err := cfg.SetCapabilityAccess(domain.CopyLocalFileID, "dest", true); err != nil {
		t.Fatal(err)
	}
	write()
	plan := agent.PlanCopy(card.Ref, "dest")
	if plan.Access.Status != domain.CapabilityAvailable || plan.State != "pending" || plan.ID == "" {
		t.Fatalf("authorized plan: %+v", plan)
	}
	operation, err := agent.service().Get(plan.ID)
	if err != nil || operation.Initiator != "agent" || operation.Destination != output {
		t.Fatalf("plan was not shared with DVK: %+v, %v", operation, err)
	}
	if _, err := os.Stat(output); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("planning wrote a file: %v", err)
	}
	if status := agent.GetCopy(plan.ID); status.State != plan.State {
		t.Fatalf("status differs: %+v", status)
	}
	if err := cfg.SetCapabilityAccess(domain.CopyLocalFileID, "dest", false); err != nil {
		t.Fatal(err)
	}
	write()
	if got := agent.GetCopy(plan.ID); got.Access.Status != domain.CapabilityDenied || got.State != "" || got.SourceName != "" {
		t.Fatalf("revoked plan details: %+v", got)
	}
	if err := cfg.SetCapabilityAccess(domain.CopyLocalFileID, "dest", true); err != nil {
		t.Fatal(err)
	}
	cfg.Sources[0].Enabled = false
	write()
	if got := agent.GetCopy(plan.ID); got.Access.Status != domain.CapabilityMissing || got.SourceName != "" {
		t.Fatalf("source removed from scope: %+v", got)
	}
}
