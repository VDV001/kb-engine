package mcpserver

import (
	"context"
	"errors"
	"os"

	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/adapter/pdfread"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filesearch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type pdfPageReader interface {
	PDFPage(context.Context, domain.FileRef, int, int) (pdfread.Page, error)
}

type pdfPageArgs struct {
	Path     string `json:"path" jsonschema:"ref.path из describe_file"`
	Revision string `json:"revision" jsonschema:"ref.revision из describe_file"`
	Page     int    `json:"page" jsonschema:"номер страницы PDF, начиная с 1"`
	Offset   int    `json:"offset,omitempty" jsonschema:"next_offset прошлого ответа для этой же страницы"`
}

func addPDFPageTool(s *mcp.Server, j journal, reader pdfPageReader) {
	addToolCtx(s, j, &mcp.Tool{
		Name: domain.ReadLocalPDFID,
		Description: "Читает одну страницу локального PDF выбранной версии. " +
			"Цитируйте с reference и номером страницы. При next_offset продолжите с того же page; " +
			"статусы ocr, empty и partial показывают качество извлечения.",
	}, func(in pdfPageArgs) []string { return []string{in.Path} },
		func(ctx context.Context, in pdfPageArgs) (pdfread.Page, error) {
			ref := domain.FileRef{Path: in.Path, Revision: in.Revision}
			out, err := reader.PDFPage(ctx, ref, in.Page, in.Offset)
			switch {
			case errors.Is(err, filesearch.ErrNotAllowed):
				return pdfread.Page{}, errNotAllowed
			case errors.Is(err, os.ErrNotExist):
				return pdfread.Page{}, errNotFound
			case errors.Is(err, localfiles.ErrFileChanged):
				return pdfread.Page{}, errors.New("файл изменился; получите новую карточку через describe_file")
			}
			return out, err
		})
}
