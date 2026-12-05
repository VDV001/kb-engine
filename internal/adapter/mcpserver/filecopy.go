package mcpserver

import (
	"context"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// CopyPlanProvider prepares copy proposals and reads decisions for the current scope.
type CopyPlanProvider interface {
	PlanCopy(domain.FileRef, string) CopyCapabilityResult
	GetCopy(string) CopyCapabilityResult
}

// CopyCapabilityResult contains the operation fields visible to the agent.
type CopyCapabilityResult struct {
	Access          domain.CapabilityAccess `json:"access"`
	ID              string                  `json:"id,omitempty"`
	State           string                  `json:"state,omitempty"`
	Reason          string                  `json:"reason,omitempty"`
	SourceName      string                  `json:"source_name,omitempty"`
	DestinationName string                  `json:"destination_name,omitempty"`
	FolderID        string                  `json:"destination_source_id,omitempty"`
	Expires         time.Time               `json:"expires,omitzero"`
	Confirmed       bool                    `json:"confirmed"`
}

type planCopyArgs struct {
	Path                string `json:"path" jsonschema:"путь из describe_file"`
	Revision            string `json:"revision" jsonschema:"выбранная ревизия из describe_file"`
	DestinationSourceID string `json:"destination_source_id" jsonschema:"локальный источник назначения из list_capabilities"`
}

type copyStatusArgs struct {
	ID string `json:"id" jsonschema:"ID из plan_file_copy"`
}

func addCopyTools(s *mcp.Server, j journal, provider CopyPlanProvider) {
	addToolCtx(s, j, &mcp.Tool{
		Name: "plan_file_copy", Description: "Подготовить копирование одной выбранной ревизии файла. Файл создается только после подтверждения человеком в DVK.",
	}, func(in planCopyArgs) []string { return []string{in.DestinationSourceID} }, func(_ context.Context, in planCopyArgs) (map[string]any, error) {
		return map[string]any{"result": provider.PlanCopy(domain.FileRef{Path: in.Path, Revision: in.Revision}, in.DestinationSourceID)}, nil
	})
	addToolCtx(s, j, &mcp.Tool{
		Name: "get_file_copy", Description: "Узнать сохраненное состояние плана копирования по его ID. Источники и разрешение проверяются заново.",
	}, func(copyStatusArgs) []string { return nil }, func(_ context.Context, in copyStatusArgs) (map[string]any, error) {
		return map[string]any{"result": provider.GetCopy(in.ID)}, nil
	})
}
