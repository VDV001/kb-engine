package main

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/domain"
)

type capabilityCard struct {
	Operation domain.Capability `json:"operation"`
	Scopes    []capabilityScope `json:"scopes"`
}

type capabilityScope struct {
	domain.CapabilityInstance
	Name string `json:"name,omitempty"`
}

func (a *App) CapabilityCatalog() []capabilityCard {
	cfg := a.settings.snapshot().cfg.WithSources()
	names := make(map[string]string, len(cfg.Sources))
	for _, source := range cfg.Sources {
		names[source.ID] = source.Name
		if source.Kind == desktopconfig.KindFolder && source.Name == "" {
			names[source.ID] = filepath.Base(source.Path)
		}
	}
	entries := cfg.Capabilities()
	rows := make([]capabilityCard, 0, len(entries))
	for _, entry := range entries {
		card := capabilityCard{Operation: entry.Operation, Scopes: make([]capabilityScope, 0, len(entry.Scopes))}
		for _, scope := range entry.Scopes {
			name := names[scope.SourceID]
			if name == "" && scope.ConnectionID != "" {
				if connection, ok := cfg.Connection(scope.ConnectionID); ok {
					name = connection.Name
				}
			}
			if name == "" && scope.SourceID != "" {
				name = scope.SourceID
			}
			card.Scopes = append(card.Scopes, capabilityScope{CapabilityInstance: scope, Name: name})
		}
		rows = append(rows, card)
	}
	return rows
}

func (a *App) SetCapabilityAccess(operation, id string, allowed bool) error {
	err := a.settings.updateConfigChecked(func(cfg *desktopconfig.Config) error {
		return cfg.SetCapabilityAccess(operation, id, allowed)
	})
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("источник или подключение больше недоступны — обновите список")
	}
	return err
}
