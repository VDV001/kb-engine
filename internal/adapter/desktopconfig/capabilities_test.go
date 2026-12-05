package desktopconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	json "encoding/json/v2"

	"github.com/daniil/kb-engine/internal/domain"
)

func TestCapabilitiesMatchScopeAndPreserveExistingFolderRead(t *testing.T) {
	home := t.TempDir()
	cfg := Config{Sources: []Source{
		{ID: "local", Kind: KindFolder, Path: home, Enabled: true},
		{ID: "off", Kind: KindFolder, Path: home, Enabled: false},
		{ID: "disk", Kind: KindGDrive, URL: "https://drive.google.com/drive/folders/private-address", Conn: "google", Enabled: true},
		{ID: "unknown-disk", Kind: KindGDrive, URL: "https://drive.google.com/drive/folders/private-address", Conn: "missing", Enabled: true},
	}, Connections: []Connection{{ID: "google", Kind: ConnGoogle, Account: "private@example.org", Enabled: true}}}
	if got := cfg.PDFCapabilityAccess("local"); got.Status != domain.CapabilityAvailable {
		t.Fatalf("existing folder: %+v", got)
	}
	if err := cfg.SetCapabilityAccess(domain.ReadLocalPDFID, "local", false); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, "note.pdf")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := cfg.PDFCapabilityAccessForFile(file, home); got.Status != domain.CapabilityDenied {
		t.Fatalf("revoked folder: %+v", got)
	}
	if got := cfg.PDFCapabilityAccess("off"); got.Status != domain.CapabilityDisabled {
		t.Fatalf("disabled folder: %+v", got)
	}
	if got := cfg.PDFCapabilityAccess("disk"); got.Status != domain.CapabilityMissing {
		t.Fatalf("wrong type: %+v", got)
	}
	if _, got := cfg.DriveCapabilitySource("unknown-disk"); got.Status != domain.CapabilityMissing {
		t.Fatalf("removed connection: %+v", got)
	}
	if _, got := cfg.DriveCapabilitySource("disk"); got.Status != domain.CapabilityDenied {
		t.Fatalf("unshared connection: %+v", got)
	}
	if err := cfg.SetCapabilityAccess(domain.SearchGoogleDriveID, "google", true); err != nil {
		t.Fatal(err)
	}
	if source, got := cfg.DriveCapabilitySource("disk"); got.Status != domain.CapabilityAvailable || source.ID != "disk" {
		t.Fatalf("shared configured source: %+v, %+v", source, got)
	}
	cfg.Connections[0].Enabled = false
	if _, got := cfg.DriveCapabilitySource("disk"); got.Status != domain.CapabilityDisabled {
		t.Fatalf("disabled connection: %+v", got)
	}
	raw, err := json.Marshal(cfg.Capabilities())
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{home, "private@example.org", "private-address"} {
		if strings.Contains(string(raw), private) {
			t.Errorf("catalog exposes private value %q", private)
		}
	}
	if err := cfg.SetCapabilityAccess("unknown-v99", "disk", true); err == nil {
		t.Fatal("unknown operation changed settings")
	}
}

func TestSetCapabilityAccessPreservesUnrecognizedDrivePolicy(t *testing.T) {
	conn := Connection{ID: "account", Kind: ConnGoogle, Enabled: true, AgentPolicyVersion: 99}
	cfg := Config{
		Connections: []Connection{conn},
		Sources: []Source{{
			ID: "drive", Kind: KindGDrive, Conn: conn.ID, Enabled: true,
			URL: "https://drive.google.com/drive/folders/sample",
		}},
	}
	for _, allow := range []bool{true, false} {
		if err := cfg.SetCapabilityAccess(domain.SearchGoogleDriveID, conn.ID, allow); err == nil {
			t.Errorf("allow=%t: unsupported policy accepted", allow)
		}
		if got := cfg.Connections[0]; got != conn {
			t.Errorf("allow=%t: policy changed: %+v", allow, got)
		}
	}
	for _, get := range []func(string) (Source, domain.CapabilityAccess){cfg.DriveCapabilitySource, cfg.ChatDriveCapabilitySource} {
		if _, got := get("drive"); got.Status != domain.CapabilityUnsupported {
			t.Errorf("unrecognized policy exposed an agent capability: %+v", got)
		}
	}
}
