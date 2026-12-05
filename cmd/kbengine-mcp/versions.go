package main

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/adapter/mcpserver"
	"github.com/daniil/kb-engine/internal/adapter/pdfread"
	"github.com/daniil/kb-engine/internal/adapter/versionbook"
	"github.com/daniil/kb-engine/internal/usecase/filesearch"
)

// versionsAgent gives the agent the versions of documents of the window folders:
// те же семейства, подписи и заметки, что на вкладке «Артефакты» (заметки окно
// пишет рядом с config.json). Агент только читает.
type versionsAgent struct {
	desk  *versionbook.Desk
	files *fileIndex
}

func newVersionsAgent(x *fileIndex) *versionsAgent {
	return &versionsAgent{files: x, desk: versionbook.New(x.versionsSource, filepath.Join(filepath.Dir(x.cfgPath), "version-marks.json"))}
}

// Families returns the families matching q.
func (a *versionsAgent) Families(ctx context.Context, q string) ([]mcpserver.VersionFamily, error) {
	scope, src, err := a.files.openCurrentScope()
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()
	fams, listErr := a.desk.FamiliesFromSource(ctx, src, q, false)
	if listErr != nil {
		return nil, errors.New("не удалось прочитать список версий")
	}
	mayRead := func(path string) bool { return a.mayRead(scope, src, path) }
	out := make([]mcpserver.VersionFamily, 0, len(fams))
	for _, f := range fams {
		mf := filterVersionFamily(f, mayRead)
		if len(mf.Versions) > 0 {
			out = append(out, mf)
		}
	}
	if !a.files.scopeIsCurrent(scope) {
		return nil, filesearch.ErrNotAllowed
	}
	return out, nil
}

func filterVersionFamily(f versionbook.FamilyView, mayRead func(string) bool) mcpserver.VersionFamily {
	out := mcpserver.VersionFamily{Name: f.Name}
	filtered := false
	for _, v := range f.Versions {
		if !mayRead(v.Path) {
			filtered = true
			continue
		}
		out.Versions = append(out.Versions, mcpserver.VersionEntry{Path: v.Path, Date: v.Date, Note: v.Note, Mark: v.Mark, Size: v.Size, Current: v.Current})
	}
	if filtered {
		// The name and generated descriptions may use a denied version.
		out.Name = ""
		for i := range out.Versions {
			out.Versions[i].Note = ""
		}
		if len(out.Versions) > 0 {
			out.Name = filepath.Base(out.Versions[0].Path)
		}
	}
	return out
}

func (a *versionsAgent) mayRead(scope *fileScope, src *localfiles.Source, path string) bool {
	if pdfread.IsPDF(path) {
		return a.files.pdfAccess(scope.cfg, src, path) == nil
	}
	_, err := src.FileRoot(path)
	return err == nil
}

// Text returns the text of a version of the last list, through current roots.
func (a *versionsAgent) Text(ctx context.Context, path string) (string, error) {
	scope, src, err := a.files.openCurrentScope()
	if err != nil {
		return "", err
	}
	defer func() { _ = src.Close() }()
	if !a.mayRead(scope, src, path) {
		return "", filesearch.ErrNotAllowed
	}
	text, err := a.desk.TextFromSource(ctx, src, path)
	if !a.files.scopeIsCurrent(scope) {
		return "", filesearch.ErrNotAllowed
	}
	return text, err
}
