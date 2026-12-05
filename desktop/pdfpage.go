package main

import (
	"errors"
	"os"

	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/adapter/pdfread"
	"github.com/daniil/kb-engine/internal/domain"
)

// FilePDFPage reads one original page from the PDF selected in search.
func (a *App) FilePDFPage(ref domain.FileRef, page, offset int) (pdfread.Page, error) {
	if a.index == nil {
		return pdfread.Page{}, fileCardError(nil)
	}
	src := a.index.latestSource()
	if src == nil {
		return pdfread.Page{}, fileCardError(nil)
	}
	helper, _ := a.index.ext.helper.(pdfread.Extractor)
	out, err := pdfread.Read(a.ctx, src, helper, ref, page, offset)
	if errors.Is(err, localfiles.ErrNotAllowed) || errors.Is(err, localfiles.ErrFileChanged) || errors.Is(err, os.ErrNotExist) {
		return pdfread.Page{}, fileCardError(err)
	}
	return out, err
}
