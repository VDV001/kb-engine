package main

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/domain"
)

func fileCardError(err error) error {
	switch {
	case errors.Is(err, localfiles.ErrFileChanged):
		return errors.New("Файл изменился. Выберите его снова.")
	case errors.Is(err, os.ErrNotExist):
		return errors.New("Файл перемещен или удален. Обновите поиск.")
	default:
		return errors.New("Файл недоступен. Проверьте подключенную папку.")
	}
}

// FileCard describes a file selected in search.
func (a *App) FileCard(path string) (domain.FileCard, error) {
	if a.index == nil || a.versions == nil {
		return domain.FileCard{}, fileCardError(nil)
	}
	card, err := a.versions.FileCard(a.ctx, a.index.latestSource(), a.index.files, path)
	if err != nil {
		return domain.FileCard{}, fileCardError(err)
	}
	return card, nil
}

// OpenSelectedFile opens the exact checked bytes or shows the original's
// containing folder. Launching the mutable original path would reopen the
// race between revision verification and the OS opening the document.
func (a *App) OpenSelectedFile(ref domain.FileRef, reveal bool) error {
	if a.index == nil {
		return fileCardError(nil)
	}
	src := a.index.latestSource()
	if src == nil {
		return fileCardError(nil)
	}
	data, err := src.ReadFileRef(ref)
	if err != nil {
		return fileCardError(err)
	}
	if reveal {
		return revealResult(a.runArgv(openCmd(filepath.Dir(ref.Path))))
	}
	path, err := a.filePreviews.save(filepath.Base(ref.Path), data)
	if err != nil {
		return errors.New("Не удалось подготовить копию выбранной версии.")
	}
	return a.runArgv(openCmd(path))
}

type filePreviewStore struct {
	mu     sync.Mutex
	dir    string
	closed bool
}

func (p *filePreviewStore) save(name string, data []byte) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return "", os.ErrClosed
	}
	if p.dir == "" {
		dir, err := os.MkdirTemp("", "dvk-checked-versions-")
		if err != nil {
			return "", err
		}
		p.dir = dir
	}
	dir, err := os.MkdirTemp(p.dir, "version-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", errors.Join(err, os.RemoveAll(dir))
	}
	// ponytail: viewers receive only a path and may read it after launch.
	// Keep successful copies until shutdown. Earlier reclamation needs a
	// viewer lifecycle that confirms the path is no longer in use.
	return path, nil
}

func (p *filePreviewStore) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.dir != "" {
		_ = os.RemoveAll(p.dir)
		p.dir = ""
	}
}
