package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/adapter/marketledger"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type managementExportRequest struct {
	marketledger.Query
	Format string `json:"format"`
}

// MarketsSaveManagementReport uses the visible report filters and native Save As.
func (a *App) MarketsSaveManagementReport(req managementExportRequest) (string, error) {
	if a.marketLedger == nil {
		return "", errors.New("отчёт недоступен")
	}
	file, err := a.marketLedger.Export(a.ctx, req.Query, req.Format)
	if err != nil {
		return "", err
	}
	extension := filepath.Ext(file.Name)
	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title: "Сохранить отчёт Маркетов", DefaultFilename: file.Name,
		Filters: []runtime.FileFilter{{DisplayName: strings.ToUpper(req.Format), Pattern: "*" + extension}},
	})
	if err != nil || dest == "" {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(dest), extension) {
		dest += extension
	}
	dir, err := os.OpenRoot(filepath.Dir(dest))
	if err != nil {
		return "", err
	}
	defer func() { _ = dir.Close() }()
	err = localfiles.PublishNew(dir, filepath.Base(dest), 0600, func(w io.Writer) error {
		_, err := w.Write(file.Data)
		return err
	})
	if errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("файл %s уже существует, выберите другое имя", filepath.Base(dest))
	}
	if err != nil {
		return "", err
	}
	return filepath.Base(dest), nil
}
