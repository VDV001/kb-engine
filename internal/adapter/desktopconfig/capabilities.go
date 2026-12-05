package desktopconfig

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/daniil/kb-engine/internal/domain"
)

// Version zero keeps legacy arrangements. Version one applies an explicit
// decision to both MCP and the window's chat.
const driveAgentPolicyVersion = 1

func supportsDriveAgentPolicy(version int) bool {
	return version == 0 || version == driveAgentPolicyVersion
}

var (
	capAvailable          = domain.CapabilityAccess{Status: domain.CapabilityAvailable}
	capDisabledSource     = domain.CapabilityAccess{Status: domain.CapabilityDisabled, NextAction: "Включите источник в «Источниках»"}
	capMissingFolder      = domain.CapabilityAccess{Status: domain.CapabilityMissing, NextAction: "Выберите подключенную локальную папку"}
	capMissingDriveSource = domain.CapabilityAccess{Status: domain.CapabilityMissing, NextAction: "Добавьте папку Google Диска в «Источниках»"}
	capMissingGoogle      = domain.CapabilityAccess{Status: domain.CapabilityMissing, NextAction: "Подключите Google Диск в «Подключениях»"}
	capDisabledGoogle     = domain.CapabilityAccess{Status: domain.CapabilityDisabled, NextAction: "Включите Google Диск в «Подключениях»"}
	capCopyDenied         = domain.CapabilityAccess{Status: domain.CapabilityDenied, NextAction: "Разрешите агенту предлагать копирование в эту папку"}
	capCopyUnsupported    = domain.CapabilityAccess{Status: domain.CapabilityUnsupported, NextAction: "Выберите локальную папку на устройстве"}
	capUnsupportedPolicy  = domain.CapabilityAccess{Status: domain.CapabilityUnsupported, NextAction: "Обновите DVK для этой версии разрешений"}
	capDenied             = domain.CapabilityAccess{Status: domain.CapabilityDenied, NextAction: "Разрешите чтение агенту в «Подключениях»"}
)

// Capabilities reports the current scopes of built-in operations.
func (c Config) Capabilities() []domain.CapabilityEntry {
	c = c.WithSources()
	operations := domain.BuiltinCapabilities()
	catalog := []domain.CapabilityEntry{{Operation: operations[0]}, {Operation: operations[1]}, {Operation: operations[2]}}
	for _, source := range c.Sources {
		switch source.Kind {
		case KindFolder:
			human := capAvailable
			if !source.Enabled {
				human = capDisabledSource
			}
			catalog[0].Scopes = append(catalog[0].Scopes, domain.CapabilityInstance{
				SourceID: source.ID, Human: human, Agent: c.PDFCapabilityAccess(source.ID),
			})
			if source.URL == "" {
				_, agent := c.CopyCapabilityDestination(source.ID)
				catalog[2].Scopes = append(catalog[2].Scopes, domain.CapabilityInstance{SourceID: source.ID, Human: human, Agent: agent})
			}
		case KindGDrive:
			human, agent := c.driveAccess(source)
			scope := domain.CapabilityInstance{SourceID: source.ID, ConnectionID: source.Conn, Human: human, Agent: agent}
			if chat := c.driveChatAccess(source, human, agent); chat != agent {
				scope.Chat = new(chat)
			}
			catalog[1].Scopes = append(catalog[1].Scopes, scope)
		}
	}
	if len(catalog[0].Scopes) == 0 {
		catalog[0].Scopes = []domain.CapabilityInstance{{Human: capMissingFolder, Agent: capMissingFolder}}
	}
	catalog[1].Scopes = c.withUnconfiguredDriveConnections(catalog[1].Scopes)
	if len(catalog[2].Scopes) == 0 {
		catalog[2].Scopes = []domain.CapabilityInstance{{Human: capMissingFolder, Agent: capMissingFolder}}
	}
	return catalog
}

func (c Config) withUnconfiguredDriveConnections(scopes []domain.CapabilityInstance) []domain.CapabilityInstance {
	for _, conn := range c.Connections {
		if conn.Kind != ConnGoogle || slices.ContainsFunc(scopes, func(scope domain.CapabilityInstance) bool { return scope.ConnectionID == conn.ID }) {
			continue
		}
		human := capMissingDriveSource
		if !conn.Enabled {
			human = capDisabledGoogle
		}
		scopes = append(scopes, domain.CapabilityInstance{ConnectionID: conn.ID, Human: human, Agent: human})
	}
	if len(scopes) == 0 {
		return []domain.CapabilityInstance{{Human: capMissingGoogle, Agent: capMissingGoogle}}
	}
	return scopes
}

// PDFCapabilityAccess reports whether an agent may read PDFs from a source.
func (c Config) PDFCapabilityAccess(sourceID string) domain.CapabilityAccess {
	for _, source := range c.WithSources().Sources {
		if source.Kind != KindFolder || source.ID != sourceID {
			continue
		}
		if !source.Enabled {
			return capDisabledSource
		}
		if slices.Contains(c.DeniedPDFSources, sourceID) {
			return capDenied
		}
		return capAvailable
	}
	return capMissingFolder
}

// PDFCapabilityAccessForFile matches the most specific active folder in the
// current config. A broader folder cannot bypass the policy on a nested source.
func (c Config) PDFCapabilityAccessForFile(path, home string) domain.CapabilityAccess {
	if !filepath.IsAbs(path) {
		return capMissingFolder
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return capMissingFolder
	}
	depth, decision := 0, capMissingFolder
	for _, source := range c.WithSources().Sources {
		size := pdfRootDepth(source, path, home)
		if size == 0 || size < depth || (size == depth && decision.Status == domain.CapabilityDenied) {
			continue
		}
		depth, decision = size, c.PDFCapabilityAccess(source.ID)
	}
	return decision
}

func pdfRootDepth(source Source, path, home string) int {
	if source.Kind != KindFolder || !source.Enabled {
		return 0
	}
	root, err := filepath.EvalSymlinks(ExpandHome(source.Path, home))
	if err != nil {
		return 0
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return 0
	}
	return len(root)
}

// DriveCapabilitySource resolves a configured Drive source and its current agent access.
func (c Config) DriveCapabilitySource(id string) (Source, domain.CapabilityAccess) {
	for _, source := range c.WithSources().Sources {
		if source.ID == id && source.Kind == KindGDrive {
			_, agent := c.driveAccess(source)
			return source, agent
		}
	}
	return Source{}, capMissingDriveSource
}

func (c Config) driveAccess(source Source) (human, agent domain.CapabilityAccess) {
	conn, exists := c.Connection(source.Conn)
	switch {
	case !source.Enabled:
		return capDisabledSource, capDisabledSource
	case !exists || conn.Kind != ConnGoogle:
		return capMissingGoogle, capMissingGoogle
	case !conn.Enabled:
		return capDisabledGoogle, capDisabledGoogle
	case !supportsDriveAgentPolicy(conn.AgentPolicyVersion):
		return capAvailable, capUnsupportedPolicy
	case !conn.Share:
		return capAvailable, capDenied
	default:
		return capAvailable, capAvailable
	}
}

// ChatDriveCapabilitySource preserves previous window access until the owner
// explicitly sets the policy, and then applies the same decision as MCP.
func (c Config) ChatDriveCapabilitySource(id string) (Source, domain.CapabilityAccess) {
	source, agent := c.DriveCapabilitySource(id)
	if source.ID == "" {
		return source, agent
	}
	human, _ := c.driveAccess(source)
	return source, c.driveChatAccess(source, human, agent)
}

func (c Config) driveChatAccess(source Source, human, agent domain.CapabilityAccess) domain.CapabilityAccess {
	conn, ok := c.Connection(source.Conn)
	if ok && conn.AgentPolicyVersion == 0 {
		return human
	}
	return agent
}

// CopyCapabilityDestination authorizes planning, never execution of a copy.
func (c Config) CopyCapabilityDestination(id string) (Source, domain.CapabilityAccess) {
	for _, source := range c.WithSources().Sources {
		if source.ID != id || source.Kind != KindFolder {
			continue
		}
		switch {
		case source.URL != "":
			return Source{}, capCopyUnsupported
		case !source.Enabled:
			return Source{}, capDisabledSource
		case !slices.Contains(c.AgentCopySources, id):
			return Source{}, capCopyDenied
		default:
			return source, capAvailable
		}
	}
	return Source{}, capMissingFolder
}

// SetCapabilityAccess changes only the recognized scope of an operation.
func (c *Config) SetCapabilityAccess(operation, scope string, allowed bool) error {
	switch operation {
	case domain.ReadLocalPDFID, domain.CopyLocalFileID:
		return c.setFolderCapability(operation, scope, allowed)
	case domain.SearchGoogleDriveID:
		for i, conn := range c.Connections {
			if conn.ID == scope && conn.Kind == ConnGoogle {
				if !supportsDriveAgentPolicy(conn.AgentPolicyVersion) {
					return errors.New(capUnsupportedPolicy.NextAction)
				}
				c.Connections[i].Share = allowed
				c.Connections[i].AgentPolicyVersion = driveAgentPolicyVersion
				return nil
			}
		}
	default:
		return errors.New("версия операции не поддерживается этой сборкой")
	}
	return os.ErrNotExist
}

func (c *Config) setFolderCapability(operation, scope string, allowed bool) error {
	for _, source := range c.WithSources().Sources {
		if source.ID != scope || source.Kind != KindFolder {
			continue
		}
		if operation == domain.ReadLocalPDFID {
			c.DeniedPDFSources = setScope(c.DeniedPDFSources, scope, !allowed)
			return nil
		}
		if source.URL == "" {
			c.AgentCopySources = setScope(c.AgentCopySources, scope, allowed)
			return nil
		}
	}
	return os.ErrNotExist
}

func setScope(scopes []string, scope string, include bool) []string {
	scopes = slices.DeleteFunc(slices.Clone(scopes), func(id string) bool { return id == scope })
	if include {
		return append(scopes, scope)
	}
	return scopes
}
