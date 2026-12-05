package mcpserver

import (
	"context"
	"errors"
	"os"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filesearch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fileCardReader interface {
	FileCard(context.Context, string) (domain.FileCard, error)
}

type fileCardArgs struct {
	Path string `json:"path" jsonschema:"точный путь одного кандидата из search_files или search_versions"`
}

func addFileCardTool(s *mcp.Server, j journal, reader fileCardReader) {
	addToolCtx(s, j, &mcp.Tool{
		Name: "describe_file",
		Description: "Карточка выбранного файла: источник, формат, версия и состояние индекса. " +
			"При совпадении имен покажите найденные search_files пути и попросите выбрать. ref хранит путь и контрольную сумму выбранного содержимого.",
	}, func(in fileCardArgs) []string { return []string{in.Path} },
		func(ctx context.Context, in fileCardArgs) (domain.FileCard, error) {
			card, err := reader.FileCard(ctx, in.Path)
			switch {
			case errors.Is(err, filesearch.ErrNotAllowed):
				return domain.FileCard{}, errNotAllowed
			case errors.Is(err, os.ErrNotExist):
				return domain.FileCard{}, errNotFound
			case err != nil:
				return domain.FileCard{}, errors.New("карточка недоступна; обновите поиск и выберите файл снова")
			}
			return card, nil
		})
}
