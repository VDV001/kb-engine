package mcpserver

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// CapabilityProvider reports current capabilities and searches an allowed Drive scope.
type CapabilityProvider interface {
	Capabilities(context.Context) ([]domain.CapabilityEntry, error)
	SearchDrive(ctx context.Context, sourceID, query string) DriveCapabilityResult
}

// DriveCapabilityResult contains the access decision and any visible Drive matches.
type DriveCapabilityResult struct {
	Access domain.CapabilityAccess `json:"access"`
	Files  []DriveCapabilityFile   `json:"files,omitempty"`
}

// DriveCapabilityFile contains fields safe to expose in a scoped search result.
type DriveCapabilityFile struct {
	Name     string    `json:"name"`
	MIMEType string    `json:"mime_type"`
	Link     string    `json:"link,omitempty"`
	Modified time.Time `json:"modified,omitzero"`
}

type capabilityArgs struct {
	Format string `json:"format,omitempty" jsonschema:"тип входных данных MIME, например application/pdf"`
}

type driveCapabilityArgs struct {
	SourceID string `json:"source_id" jsonschema:"идентификатор папки из list_capabilities"`
	Query    string `json:"query" jsonschema:"слова для поиска в этой папке Google Диска"`
}

func addCapabilityTools(s *mcp.Server, j journal, provider CapabilityProvider) {
	addToolCtx(s, j, &mcp.Tool{
		Name: "list_capabilities", Description: "Операции DVK: форматы, схемы входа и результата, доступность для каждого источника.",
	}, func(capabilityArgs) []string { return nil }, func(ctx context.Context, in capabilityArgs) (map[string]any, error) {
		catalog, err := provider.Capabilities(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]domain.CapabilityEntry, 0, len(catalog))
		for _, entry := range catalog {
			if in.Format == "" || slices.Contains(entry.Operation.Formats, strings.ToLower(strings.TrimSpace(in.Format))) {
				out = append(out, entry)
			}
		}
		return map[string]any{"capabilities": out}, nil
	})
	addToolCtx(s, j, &mcp.Tool{
		Name: domain.SearchGoogleDriveID, Description: "Поиск в разрешенной папке Google Диска. Передает поисковый запрос в Google. Доступ проверяется при каждом вызове.",
	}, func(in driveCapabilityArgs) []string { return []string{in.SourceID} }, func(ctx context.Context, in driveCapabilityArgs) (map[string]any, error) {
		result := provider.SearchDrive(ctx, in.SourceID, in.Query)
		return map[string]any{"access": result.Access, "files": result.Files}, nil
	})
}
