package mcpserver_test

import (
	"context"
	json "encoding/json/v2"
	"slices"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/mcpserver"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/search"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type testCapabilityProvider struct {
	config desktopconfig.Config
}

func (p testCapabilityProvider) Capabilities(context.Context) ([]domain.CapabilityEntry, error) {
	return p.config.Capabilities(), nil
}

func (p testCapabilityProvider) SearchDrive(_ context.Context, id, _ string) mcpserver.DriveCapabilityResult {
	_, access := p.config.DriveCapabilitySource(id)
	return mcpserver.DriveCapabilityResult{Access: access}
}

func TestServer_CapabilitiesAdvertiseSharedSchemasAndScopedStatus(t *testing.T) {
	const privateAddress = "https://drive.google.com/drive/folders/private-placeholder"
	provider := testCapabilityProvider{config: desktopconfig.Config{
		Sources: []desktopconfig.Source{
			{ID: "pdf", Kind: desktopconfig.KindFolder, Path: t.TempDir(), Enabled: true},
			{ID: "drive", Kind: desktopconfig.KindGDrive, Conn: "account", URL: privateAddress, Enabled: true},
		},
		Connections: []desktopconfig.Connection{{ID: "account", Kind: desktopconfig.ConnGoogle, Enabled: true}},
	}}
	ctx := t.Context()
	srv := mcpserver.New(stubQuerier{entries: fixture(t)}, search.Matcher{}, mcpserver.Config{
		Version: "test", Capabilities: provider,
	})
	ct, st := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	for _, test := range []struct {
		format, id, field string
		status            domain.CapabilityStatus
	}{
		{"application/pdf", domain.ReadLocalPDFID, "page", domain.CapabilityAvailable},
		{"text/plain", domain.SearchGoogleDriveID, "query", domain.CapabilityDenied},
	} {
		res := callTool(t, cs, "list_capabilities", map[string]any{"format": test.format})
		raw := text(t, res)
		if res.IsError || strings.Contains(raw, privateAddress) || strings.Contains(raw, provider.config.Sources[0].Path) {
			t.Fatalf("unexpected capability response: %s", raw)
		}
		var catalog struct {
			Capabilities []domain.CapabilityEntry `json:"capabilities"`
		}
		if err := json.Unmarshal([]byte(raw), &catalog); err != nil || len(catalog.Capabilities) != 1 {
			t.Fatalf("invalid %s catalog: %s (%v)", test.format, raw, err)
		}
		entry := catalog.Capabilities[0]
		if entry.Operation.ID != test.id || entry.Operation.Version != 1 ||
			!slices.Contains(entry.Operation.Input.Required, test.field) ||
			len(entry.Scopes) != 1 || entry.Scopes[0].Agent.Status != test.status {
			t.Fatalf("catalog disagrees with expected operation and policy: %+v", entry)
		}
	}
}
