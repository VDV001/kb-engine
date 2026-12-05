package main

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/google"
	"github.com/daniil/kb-engine/internal/adapter/mcpserver"
	"github.com/daniil/kb-engine/internal/adapter/sourcelist"
	"github.com/daniil/kb-engine/internal/domain"
)

type capabilitiesAgent struct {
	configPath  string
	searchDrive func(ctx context.Context, connectionID, folderID, query string) ([]google.File, error)
}

func (a capabilitiesAgent) Capabilities(_ context.Context) ([]domain.CapabilityEntry, error) {
	cfg, err := desktopconfig.Read(a.configPath)
	if err != nil {
		return nil, errors.New("настройки DVK не прочитались — проверьте путь --files-config")
	}
	return cfg.Capabilities(), nil
}

var driveConfigUnavailable = domain.CapabilityAccess{
	Status: domain.CapabilityUnavailable, NextAction: "Проверьте путь к настройкам DVK (--files-config)",
}

func (a capabilitiesAgent) SearchDrive(ctx context.Context, sourceID, query string) mcpserver.DriveCapabilityResult {
	cfg, err := desktopconfig.Read(a.configPath)
	if err != nil {
		return mcpserver.DriveCapabilityResult{Access: driveConfigUnavailable}
	}
	source, access := cfg.DriveCapabilitySource(sourceID)
	if access.Status != domain.CapabilityAvailable {
		return mcpserver.DriveCapabilityResult{Access: access}
	}
	query = strings.TrimSpace(query)
	if query == "" || len(query) > 2048 {
		return mcpserver.DriveCapabilityResult{Access: domain.CapabilityAccess{
			Status: domain.CapabilityUnsupported, NextAction: "Укажите поисковый запрос от 1 до 2048 байт",
		}}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	files, err := a.searchDrive(ctx, source.Conn, desktopconfig.DriveFolderID(source.URL), query)
	if err != nil {
		return mcpserver.DriveCapabilityResult{Access: driveSearchError(err)}
	}
	// Permission can change while a Google request is in flight. Check again
	// before disclosing results from a source that has since changed.
	now, err := desktopconfig.Read(a.configPath)
	if err != nil {
		return mcpserver.DriveCapabilityResult{Access: driveConfigUnavailable}
	}
	current, access := now.DriveCapabilitySource(sourceID)
	if access.Status != domain.CapabilityAvailable {
		return mcpserver.DriveCapabilityResult{Access: access}
	}
	if current.Conn != source.Conn || current.URL != source.URL {
		return mcpserver.DriveCapabilityResult{Access: domain.CapabilityAccess{
			Status: domain.CapabilityUnavailable, NextAction: "Источник изменился — повторите поиск",
		}}
	}
	result := mcpserver.DriveCapabilityResult{Access: access, Files: make([]mcpserver.DriveCapabilityFile, 0, len(files))}
	for _, file := range files {
		result.Files = append(result.Files, mcpserver.DriveCapabilityFile{
			Name: file.Name, MIMEType: file.MimeType, Link: file.Link, Modified: file.Modified,
		})
	}
	return result
}

func driveSearchError(err error) domain.CapabilityAccess {
	switch {
	case errors.Is(err, google.ErrNoAccess):
		return domain.CapabilityAccess{Status: domain.CapabilityDenied, NextAction: "Проверьте доступ подключенного аккаунта к папке Диска"}
	case errors.Is(err, google.ErrReconnect):
		return domain.CapabilityAccess{Status: domain.CapabilityUnavailable, NextAction: "Подключите Google Диск заново"}
	default:
		return domain.CapabilityAccess{Status: domain.CapabilityUnavailable, NextAction: "Проверьте подключение Google Диска в DVK и повторите поиск"}
	}
}

type driveCredentialSearch struct{ tokens tokenGetter }

func (d driveCredentialSearch) search(ctx context.Context, id, folder, query string) ([]google.File, error) {
	raw, err := sourcelist.TokenWithin(ctx, d.tokens.Get, google.ClientAccount(id))
	if err != nil {
		return nil, err
	}
	var credentials google.StoredClient
	if err := json.Unmarshal([]byte(raw), &credentials); err != nil {
		return nil, err
	}
	refresh, err := sourcelist.TokenWithin(ctx, d.tokens.Get, google.RefreshAccount(id))
	if err != nil {
		return nil, err
	}
	client := google.Client{ClientID: credentials.ID, ClientSecret: credentials.Secret}
	// ponytail: refresh per call, bounded by the request deadline. If Drive
	// search becomes frequent, share an expiry-based cache with the window.
	access, err := client.Refresh(ctx, refresh)
	if err != nil {
		return nil, err
	}
	return client.Search(ctx, access, folder, query)
}
