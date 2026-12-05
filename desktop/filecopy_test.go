package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filecopy"
)

func TestFileCopyDecisionAndHistoryAfterRestart(t *testing.T) {
	root, target := t.TempDir(), t.TempDir()
	cfg := desktopconfig.Config{Sources: []desktopconfig.Source{
		{ID: "src", Kind: desktopconfig.KindFolder, Path: root, Enabled: true},
		{ID: "dst", Kind: desktopconfig.KindFolder, Path: target, Enabled: true},
	}}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	makeApp := func() *App {
		t.Helper()
		_, ix, err := newAPI(cfg, "", extraction{})
		if err != nil {
			t.Fatal(err)
		}
		ix.start(t.Context())
		waitIdle(t, ix)
		settings := &folderSettings{cfg: cfg, path: cfgPath, applied: []string{root, target}}
		return newApp(ix.files, settings, ix)
	}
	app := makeApp()
	t.Run("agent access revoked", func(t *testing.T) {
		source := filepath.Join(root, "proposal.md")
		destination := filepath.Join(target, "proposal.md")
		if err := os.WriteFile(source, []byte("proposal"), 0o600); err != nil {
			t.Fatal(err)
		}
		card, err := app.index.latestSource().DescribeFile(source)
		if err != nil {
			t.Fatal(err)
		}
		op, err := filecopy.New(app.copyStore(), time.Now).Plan(card.Ref, "dst", destination, "agent")
		if err != nil {
			t.Fatal(err)
		}
		got, err := app.CopyFileDecision(op.ID, "confirm")
		if err != nil || got.State != "failed" || got.Reason != "agent_access_revoked" {
			t.Fatalf("revoked confirmation = %+v, %v", got, err)
		}
		if _, err := os.Stat(destination); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("revoked agent created destination: %v", err)
		}
	})
	t.Run("PDF read permission revoked after proposal", func(t *testing.T) {
		folderSettings := app.settings
		if err := folderSettings.cfg.SetCapabilityAccess(domain.CopyLocalFileID, "dst", true); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { folderSettings.cfg = cfg })
		source := filepath.Join(root, "proposal.pdf")
		destination := filepath.Join(target, "proposal.pdf")
		if err := os.WriteFile(source, []byte("%PDF-1.4"), 0o600); err != nil {
			t.Fatal(err)
		}
		card, err := app.index.latestSource().DescribeFile(source)
		if err != nil {
			t.Fatal(err)
		}
		op, err := filecopy.New(app.copyStore(), time.Now).Plan(card.Ref, "dst", destination, "agent")
		if err != nil {
			t.Fatal(err)
		}
		if err := folderSettings.cfg.SetCapabilityAccess(domain.ReadLocalPDFID, "src", false); err != nil {
			t.Fatal(err)
		}
		got, err := app.CopyFileDecision(op.ID, "confirm")
		if err != nil || got.State != "failed" || got.Reason != "agent_access_revoked" {
			t.Fatalf("revoked PDF confirmation = %+v, %v", got, err)
		}
		if _, err := os.Stat(destination); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("revoked PDF access created destination: %v", err)
		}
	})
	for _, tt := range []struct {
		name, action, outcome, reason string
		alterSource, createTarget     bool
	}{
		{"normal", "confirm", "completed", "", false, false},
		{"cancel", "cancel", "cancelled", "", false, false},
		{"changed", "confirm", "failed", "source_changed", true, false},
		{"collision", "confirm", "failed", "name_conflict", false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source := filepath.Join(root, tt.name+".md")
			dest := filepath.Join(target, filepath.Base(source))
			if err := os.WriteFile(source, []byte("selected bytes"), 0o600); err != nil {
				t.Fatal(err)
			}
			card, err := app.index.latestSource().DescribeFile(source)
			if err != nil {
				t.Fatal(err)
			}
			op, err := app.CopyFilePlan(card.Ref, "dst")
			if err != nil || op.State != "pending" {
				t.Fatalf("plan = %+v, %v", op, err)
			}
			if _, err := os.Stat(dest); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("plan created destination: %v", err)
			}
			if tt.alterSource {
				if err := os.WriteFile(source, []byte("new bytes"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.createTarget {
				if err := os.WriteFile(dest, []byte("existing bytes"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := app.CopyFileDecision(op.ID, tt.action)
			if err != nil || got.State != tt.outcome || got.Reason != tt.reason {
				t.Fatalf("result = %+v, %v", got, err)
			}
			reopened := makeApp()
			repeat, err := reopened.CopyFileDecision(op.ID, "confirm")
			if err != nil || repeat.ID != op.ID || repeat.State != tt.outcome {
				t.Fatalf("repeat = %+v, %v", repeat, err)
			}
			page, err := reopened.CopyFileHistory("")
			history := page.Items
			if err != nil || len(history) == 0 || history[0].ID != op.ID || history[0].State != tt.outcome {
				t.Fatalf("history after restart = %+v, %v", history, err)
			}
			data, err := os.ReadFile(dest)
			switch {
			case got.State == "completed":
				if err != nil || string(data) != "selected bytes" || !history[0].CanOpen {
					t.Fatalf("copy = %q, %v, open=%v", data, err, history[0].CanOpen)
				}
			case tt.createTarget:
				if err != nil || string(data) != "existing bytes" {
					t.Fatalf("existing file = %q, %v", data, err)
				}
			case !errors.Is(err, fs.ErrNotExist):
				t.Fatalf("destination should be absent: %v", err)
			}
		})
	}
}
