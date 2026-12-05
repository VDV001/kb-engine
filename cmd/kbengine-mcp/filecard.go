package main

import (
	"context"
	"path/filepath"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/adapter/pdfread"
	"github.com/daniil/kb-engine/internal/adapter/versionbook"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filesearch"
)

// FileCard resolves the chosen path using the current configuration.
func (x *fileIndex) FileCard(ctx context.Context, path string) (domain.FileCard, error) {
	cfg, err := desktopconfig.Read(x.cfgPath)
	if err != nil {
		return domain.FileCard{}, filesearch.ErrNotAllowed
	}
	src, err := x.openConfigured(cfg)
	if err != nil {
		return domain.FileCard{}, filesearch.ErrNotAllowed
	}
	defer func() { _ = src.Close() }()
	if pdfread.IsPDF(path) {
		if err := x.pdfAccess(cfg, src, path); err != nil {
			return domain.FileCard{}, err
		}
	}
	desk := versionbook.New(func() *localfiles.Source { return src }, filepath.Join(filepath.Dir(x.cfgPath), "version-marks.json"))
	return desk.FileCard(ctx, src, x.svc, path)
}
