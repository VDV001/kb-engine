package main

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/filecopyjson"
	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filecopy"
)

func (a *App) copyStore() filecopyjson.Store {
	return filecopyjson.Store{Directory: filepath.Join(filepath.Dir(a.settings.path), "file-actions")}
}

func (a *App) CopyFilePlan(ref domain.FileRef, folderID string) (filecopy.Operation, error) {
	f := a.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	src := a.index.latestSource()
	root := copyFolder(f.chatNoteFolders(), folderID)
	if src == nil || root == "" {
		return filecopy.Operation{}, errChatNoteFolder
	}
	card, err := src.DescribeFile(ref.Path)
	if err != nil {
		return filecopy.Operation{}, errors.New("исходный файл недоступен, выберите его снова")
	}
	if card.Ref != ref {
		return filecopy.Operation{}, errors.New("исходный файл изменился, откройте его карточку снова")
	}
	destination, err := src.CopyDestination(root, card.Name)
	if err != nil {
		return filecopy.Operation{}, errors.New(copyErrorText(copyErrorCode(err)))
	}
	return filecopy.New(a.copyStore(), time.Now).Plan(ref, folderID, destination, "human")
}

func copyFolder(folders []chatNoteFolder, id string) string {
	i := slices.IndexFunc(folders, func(folder chatNoteFolder) bool { return folder.ID == id })
	if i < 0 {
		return ""
	}
	return folders[i].Path
}

func (a *App) CopyFileDecision(id, action string) (filecopy.Operation, error) {
	f := a.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	svc := filecopy.New(a.copyStore(), time.Now)
	prior, err := svc.Get(id)
	src := a.index.latestSource()
	if err != nil || src == nil || !src.AllowsActionHistory(prior.Source.Path) {
		return filecopy.Operation{}, errors.New("действие недоступно для текущих источников")
	}
	op, err := svc.Resolve(id, action, func(op filecopy.Operation) string {
		src := a.index.latestSource()
		if src == nil || copyFolder(f.chatNoteFolders(), op.Folder) != filepath.Dir(op.Destination) {
			return "destination_unavailable"
		}
		if op.Initiator == "agent" && !f.agentMayCopy(op) {
			return "agent_access_revoked"
		}
		if err := src.CopyVerified(op.Source, op.Destination); err != nil {
			return copyErrorCode(err)
		}
		a.index.rerun(src)
		return ""
	})
	if err != nil {
		return filecopy.Operation{}, errors.New("итог записи недоступен, проверьте историю действий")
	}
	return op, nil
}

func (f *folderSettings) agentMayCopy(op filecopy.Operation) bool {
	_, permission := f.cfg.CopyCapabilityDestination(op.Folder)
	if permission.Status != domain.CapabilityAvailable {
		return false
	}
	return !strings.EqualFold(filepath.Ext(op.Source.Path), ".pdf") ||
		f.cfg.PDFCapabilityAccessForFile(op.Source.Path, f.home).Status == domain.CapabilityAvailable
}

func copyErrorCode(err error) string {
	switch {
	case errors.Is(err, localfiles.ErrFileChanged):
		return "source_changed"
	case errors.Is(err, localfiles.ErrCopySourceUnavailable):
		return "source_unavailable"
	case errors.Is(err, fs.ErrExist):
		return "name_conflict"
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, localfiles.ErrNotAllowed):
		return "destination_unavailable"
	case errors.Is(err, fs.ErrInvalid):
		return "invalid_name"
	default:
		return "write_failed"
	}
}

func copyErrorText(code string) string {
	switch code {
	case "source_changed":
		return "Исходный файл изменился. Откройте карточку и подготовьте новый план."
	case "name_conflict":
		return "Файл с таким именем уже есть. Выберите другую папку."
	case "destination_unavailable":
		return "Папка назначения недоступна. Проверьте подключение в настройках."
	case "invalid_name":
		return "Имя файла не подходит для этого назначения."
	default:
		return "Не удалось записать файл. Проверьте разрешения и свободное место."
	}
}

type copyHistoryItem struct {
	filecopy.Operation
	CanOpen bool `json:"canOpen"`
}

type copyHistoryPage struct {
	Items []copyHistoryItem `json:"items"`
	Next  string            `json:"next,omitempty"`
}

func (a *App) CopyFileHistory(after string) (copyHistoryPage, error) {
	f := a.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	src := a.index.latestSource()
	if src == nil {
		return copyHistoryPage{}, nil
	}
	store := a.copyStore()
	ids, next, err := store.RecentIDs(after)
	if err != nil {
		return copyHistoryPage{}, errors.New("не удалось прочитать историю")
	}
	svc := filecopy.New(store, time.Now)
	folders := f.chatNoteFolders()
	var out []copyHistoryItem
	for _, id := range ids {
		op, err := svc.Get(id)
		if err != nil || copyFolder(folders, op.Folder) != filepath.Dir(op.Destination) || !src.AllowsActionHistory(op.Source.Path) {
			continue
		}
		out = append(out, copyHistoryItem{Operation: op, CanOpen: op.State == "completed" && src.Check(op.Destination) == nil})
	}
	return copyHistoryPage{Items: out, Next: next}, nil
}
