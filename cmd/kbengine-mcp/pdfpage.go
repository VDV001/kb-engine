package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/extractcache"
	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/adapter/pdfread"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filesearch"
)

func (x *fileIndex) pdfAccess(cfg desktopconfig.Config, src *localfiles.Source, path string) error {
	if _, err := src.FileRoot(path); err != nil {
		return err
	}
	access := cfg.PDFCapabilityAccessForFile(path, x.home)
	if access.Status != domain.CapabilityAvailable {
		return errors.Join(filesearch.ErrNotAllowed, errors.New(access.NextAction))
	}
	return nil
}

func (x *fileIndex) installedExtractor() pdfread.Extractor {
	if exe, err := os.Executable(); err == nil {
		if helper, ok := extractcache.HelperNextTo(exe); ok {
			return helper
		}
	}
	var locations []string
	switch runtime.GOOS {
	case "darwin":
		locations = []string{filepath.Join(x.home, "Applications"), "/Applications"}
		for i, p := range locations {
			locations[i] = filepath.Join(p, "kb.app", "Contents", "MacOS", "kb")
		}
	case "windows":
		if appData := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(appData) {
			locations = []string{filepath.Join(appData, "Programs", "DVK", "kb.exe")}
		}
	}
	for _, exe := range locations {
		if helper, ok := extractcache.HelperNextTo(exe); ok {
			return helper
		}
	}
	return nil
}

// PDFPage resolves the current permissions on every page.
func (x *fileIndex) PDFPage(ctx context.Context, ref domain.FileRef, page, offset int) (pdfread.Page, error) {
	cfg, err := desktopconfig.Read(x.cfgPath)
	if err != nil {
		return pdfread.Page{}, filesearch.ErrNotAllowed
	}
	src, err := x.openConfigured(cfg)
	if err != nil {
		return pdfread.Page{}, filesearch.ErrNotAllowed
	}
	defer func() { _ = src.Close() }()
	if err := x.pdfAccess(cfg, src, ref.Path); err != nil {
		return pdfread.Page{}, err
	}
	return pdfread.Read(ctx, src, x.installedExtractor(), ref, page, offset)
}

// pdfSearchPolicy applies the current scope to each PDF derived from a cached
// result. If configuration cannot be read, PDF hits are suppressed.
func (x *fileIndex) pdfSearchPolicy() (mayRead func(string) bool, closeSource func()) {
	deny := func(string) bool { return false }
	cfg, err := desktopconfig.Read(x.cfgPath)
	if err != nil {
		return deny, func() {}
	}
	src, err := x.openConfigured(cfg)
	if err != nil {
		return deny, func() {}
	}
	return func(path string) bool { return x.pdfAccess(cfg, src, path) == nil }, func() { _ = src.Close() }
}
