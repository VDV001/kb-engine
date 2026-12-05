package main

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

var errChatNoteFolder = errors.New("выберите включенную папку в «Настройки → Источники»")

type chatNoteFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// ChatNoteFolders offers local roots that are currently open for indexing.
func (a *App) ChatNoteFolders() []chatNoteFolder {
	f := a.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chatNoteFolders()
}

func (f *folderSettings) chatNoteFolders() []chatNoteFolder {
	var folders []chatNoteFolder
	for _, src := range f.cfg.WithSources().Sources {
		if src.Kind != desktopconfig.KindFolder || !src.Enabled || src.URL != "" {
			continue
		}
		path := desktopconfig.ExpandHome(src.Path, f.home)
		if slices.Contains(f.applied, path) {
			folders = append(folders, chatNoteFolder{ID: src.ID, Name: src.Name, Path: path})
		}
	}
	return folders
}

// SaveChatNote stores the confirmed draft and starts an immediate index refresh.
// The renderer sends a configured source ID, not an absolute destination path.
func (a *App) SaveChatNote(id, title, body string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" || strings.TrimSpace(body) == "" {
		return "", errors.New("введите заголовок и текст заметки")
	}
	name := title + ".md"
	if strings.HasSuffix(strings.ToLower(title), ".md") {
		name = title
		title = title[:len(title)-len(".md")]
	}
	text := "# " + title + "\n\n" + strings.TrimRight(body, "\r\n") + "\n"
	f := a.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	folders := f.chatNoteFolders()
	i := slices.IndexFunc(folders, func(folder chatNoteFolder) bool { return folder.ID == id })
	if i < 0 {
		return "", errChatNoteFolder
	}
	root := folders[i].Path
	src := a.index.latestSource()
	if src == nil {
		return "", errChatNoteFolder
	}
	path, err := src.PublishIndexed(root, name, text)
	switch {
	case errors.Is(err, fs.ErrExist):
		return "", fmt.Errorf("файл с таким именем уже есть, измените заголовок: %w", fs.ErrExist)
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("папка уже недоступна, выберите другую: %w", err)
	case errors.Is(err, fs.ErrPermission):
		return "", fmt.Errorf("нет доступа к записи, проверьте разрешения папки: %w", err)
	case err != nil:
		return "", err
	}
	a.index.rerun(src)
	return path, nil
}

type chatNoteIndex struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// ChatNoteIndex distinguishes a successful save from a searchable note.
func (a *App) ChatNoteIndex(path string) chatNoteIndex {
	st := a.index.Status()
	if st.Building {
		return chatNoteIndex{Status: "building"}
	}
	if st.Error != "" {
		return chatNoteIndex{Status: "failed", Error: st.Error}
	}
	if a.files.Check(path) == nil && a.index.files.HasIndexed(path) {
		return chatNoteIndex{Status: "ready"}
	}
	return chatNoteIndex{Status: "failed", Error: "заметки пока нет в поиске, проверьте подключение папки"}
}

// RefreshChatNoteIndex retries indexing without writing another file.
func (a *App) RefreshChatNoteIndex() {
	if src := a.index.latestSource(); src != nil {
		a.index.rerun(src)
	}
}
