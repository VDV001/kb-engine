package main

import (
	"context"
	"path/filepath"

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
	fams, err := a.desk.Families(ctx, q, false)
	if err != nil {
		return nil, err
	}
	mayRead, closeSource := a.files.pdfSearchPolicy()
	defer closeSource()
	out := make([]mcpserver.VersionFamily, 0, len(fams))
	for _, f := range fams {
		mf := filterVersionFamily(f, mayRead)
		if len(mf.Versions) > 0 {
			out = append(out, mf)
		}
	}
	return out, nil
}

func filterVersionFamily(f versionbook.FamilyView, mayRead func(string) bool) mcpserver.VersionFamily {
	out := mcpserver.VersionFamily{Name: f.Name}
	filtered := false
	for _, v := range f.Versions {
		if pdfread.IsPDF(v.Path) && !mayRead(v.Path) {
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

// Text returns the text of a version of the last list.
func (a *versionsAgent) Text(ctx context.Context, path string) (string, error) {
	if pdfread.IsPDF(path) {
		mayRead, closeSource := a.files.pdfSearchPolicy()
		defer closeSource()
		if !mayRead(path) {
			return "", filesearch.ErrNotAllowed
		}
	}
	return a.desk.Text(ctx, path)
}
