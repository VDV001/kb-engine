package main

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/filecopyjson"
	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/adapter/mcpserver"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filecopy"
)

type copyCapabilitiesAgent struct {
	configPath string
	home       string
	now        func() time.Time
}

func (a copyCapabilitiesAgent) service() *filecopy.Service {
	store := filecopyjson.Store{Directory: filepath.Join(filepath.Dir(a.configPath), "file-actions")}
	return filecopy.New(store, a.now)
}

func copyAccess(status domain.CapabilityStatus, next string) mcpserver.CopyCapabilityResult {
	return mcpserver.CopyCapabilityResult{Access: domain.CapabilityAccess{Status: status, NextAction: next}}
}

func (a copyCapabilitiesAgent) open(cfg desktopconfig.Config) (*localfiles.Source, error) {
	roots, _ := desktopconfig.NormalizeRoots(cfg.FolderRoots(), a.home)
	if len(roots) == 0 {
		return nil, fs.ErrNotExist
	}
	return localfiles.New(roots, cfg.Exclude)
}

func (a copyCapabilitiesAgent) PlanCopy(ref domain.FileRef, folderID string) mcpserver.CopyCapabilityResult {
	cfg, err := desktopconfig.Read(a.configPath)
	if err != nil {
		return copyAccess(domain.CapabilityUnavailable, "Проверьте настройки источников DVK")
	}
	folder, access := cfg.CopyCapabilityDestination(folderID)
	if access.Status != domain.CapabilityAvailable {
		return mcpserver.CopyCapabilityResult{Access: access}
	}
	src, err := a.open(cfg)
	if err != nil {
		return copyAccess(domain.CapabilityUnavailable, "Проверьте доступность локальных папок")
	}
	defer func() { _ = src.Close() }()
	card, err := src.DescribeFile(ref.Path)
	if err != nil {
		return copyAccess(domain.CapabilityMissing, "Выберите файл из текущих источников")
	}
	if strings.EqualFold(filepath.Ext(card.Ref.Path), ".pdf") {
		if read := cfg.PDFCapabilityAccessForFile(card.Ref.Path, a.home); read.Status != domain.CapabilityAvailable {
			return mcpserver.CopyCapabilityResult{Access: read}
		}
	}
	if card.Ref != ref {
		return copyAccess(domain.CapabilityUnavailable, "Файл изменился — откройте карточку и выберите ревизию заново")
	}
	dest, err := src.CopyDestination(desktopconfig.ExpandHome(folder.Path, a.home), card.Name)
	if errors.Is(err, fs.ErrExist) {
		result := copyAccess(domain.CapabilityUnavailable, "Это имя занято — выберите другую папку")
		result.Reason = "name_conflict"
		return result
	}
	if err != nil {
		return copyAccess(domain.CapabilityUnavailable, "Проверьте имя файла и доступность папки назначения")
	}
	op, err := a.service().Plan(ref, folderID, dest, "agent")
	if err != nil {
		return copyAccess(domain.CapabilityUnavailable, "План не сохранен — проверьте место и доступ к профилю DVK")
	}
	return copyOperation(op, access)
}

func (a copyCapabilitiesAgent) GetCopy(id string) mcpserver.CopyCapabilityResult {
	cfg, err := desktopconfig.Read(a.configPath)
	if err != nil {
		return copyAccess(domain.CapabilityUnavailable, "Проверьте настройки источников DVK")
	}
	op, err := a.service().Get(id)
	if err != nil || op.Initiator != "agent" {
		return copyAccess(domain.CapabilityMissing, "Проверьте идентификатор из plan_file_copy")
	}
	folder, access := cfg.CopyCapabilityDestination(op.Folder)
	if access.Status != domain.CapabilityAvailable {
		return mcpserver.CopyCapabilityResult{Access: access}
	}
	if filepath.Clean(desktopconfig.ExpandHome(folder.Path, a.home)) != filepath.Dir(op.Destination) {
		return copyAccess(domain.CapabilityMissing, "Папка назначения изменилась")
	}
	src, err := a.open(cfg)
	if err != nil {
		return copyAccess(domain.CapabilityUnavailable, "Проверьте доступность локальных папок")
	}
	defer func() { _ = src.Close() }()
	if !src.AllowsActionHistory(op.Source.Path) || !src.AllowsActionHistory(op.Destination) {
		return copyAccess(domain.CapabilityMissing, "Файл или папка вне текущей области доступа")
	}
	if strings.EqualFold(filepath.Ext(op.Source.Path), ".pdf") {
		if read := cfg.PDFCapabilityAccessForFile(op.Source.Path, a.home); read.Status != domain.CapabilityAvailable {
			return mcpserver.CopyCapabilityResult{Access: read}
		}
	}
	return copyOperation(op, access)
}

func copyOperation(op filecopy.Operation, access domain.CapabilityAccess) mcpserver.CopyCapabilityResult {
	return mcpserver.CopyCapabilityResult{
		Access: access, ID: op.ID, State: op.State, Reason: op.Reason,
		SourceName: filepath.Base(op.Source.Path), DestinationName: filepath.Base(op.Destination),
		FolderID: op.Folder, Expires: op.Expires, Confirmed: op.Confirmed,
	}
}
