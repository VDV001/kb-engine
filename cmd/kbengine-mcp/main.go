// Команда kbengine-mcp отдает каталог базы знаний агентам по протоколу MCP.
//
// Отдельным бинарем, а не подкомандой kbengine, по замеру: SDK протокола весит
// +4 МБ, а stdio-сервер бессмысленен внутри контейнера с витриной. Основной
// бинарь этот пакет не импортирует и не растет от него ни на байт — проверено
// сборкой обоих артефактов, а не выведено из устройства линковщика.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/catalogjson"
	"github.com/daniil/kb-engine/internal/adapter/credsjson"
	"github.com/daniil/kb-engine/internal/adapter/keychain"
	"github.com/daniil/kb-engine/internal/adapter/mcpserver"
	"github.com/daniil/kb-engine/internal/adapter/memorydir"
	"github.com/daniil/kb-engine/internal/adapter/runlogjsonl"
	"github.com/daniil/kb-engine/internal/adapter/searchsyn"
	"github.com/daniil/kb-engine/internal/usecase/creds"
	"github.com/daniil/kb-engine/internal/usecase/machines"
	"github.com/daniil/kb-engine/internal/usecase/query"
	"github.com/daniil/kb-engine/internal/usecase/search"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// version подставляется линковщиком при релизной сборке, как у kbengine.
var version = "dev"

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "kbengine-mcp: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("kbengine-mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	catalogPath := fs.String("catalog", "", "путь к catalog.json (обязателен)")
	showVersion := fs.Bool("version", false, "напечатать версию и выйти")
	// Адрес витрины задается снаружи, потому что порт выбирается при запуске
	// serve и на чужой машине он другой. Умолчания нет намеренно: без флага
	// поле view приходит пустым, и это честнее ссылки в никуда.
	viewBase := fs.String("view-base", "", "адрес витрины для поля view, например http://127.0.0.1:8097")
	// Поиск по файлам включается явно: сервер над каталогом не должен сам
	// решать, что агенту можно читать диск владельца.
	filesConfig := fs.String("files-config", "", "config.json окна kb-desktop: включает search_files и read_file по выбранным в нем папкам")
	runlogMetadataOnly := fs.Bool("runlog-metadata-only", false, "писать имя инструмента, время и исход без аргументов MCP-вызова")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Fprintln(stderr, version)
		return nil
	}
	if *catalogPath == "" {
		return fmt.Errorf("нужен --catalog: без каталога отвечать нечем")
	}

	loader := catalogjson.FileLoader{Path: *catalogPath}
	svc := query.NewService(loader)
	// Каталог читается СРАЗУ, а не при первом запросе: агент подключается
	// молча, и «сервер поднялся» с нечитаемым каталогом выглядело бы как
	// рабочее состояние вплоть до первого пустого ответа.
	if _, err := svc.Stats(); err != nil {
		return fmt.Errorf("каталог не читается: %w", err)
	}

	// Словарь необязателен, но его отсутствие называется вслух — тем же
	// сообщением, что у витрины и терминала. Молча оставшись без слоя перевода,
	// поиск выглядел бы просто плохим.
	syn, err := searchsyn.Load(searchsyn.PathNextTo(*catalogPath))
	if err != nil {
		fmt.Fprintf(stderr, "kbengine-mcp: %v — поиск ищет подстрокой, транслитерацией и с опечатками, но не переводит термины\n", err)
	}

	// Журнал вызовов — тот же файл, что у команд движка; путь спрашивается у
	// того же места (KBENGINE_RUNLOG или XDG-каталог состояния), иначе счетчик
	// писал бы в один файл, а `kbengine runs` читал другой.
	//
	// Ненайденный путь не отменяет работу сервера: отвечать агенту важнее, чем
	// считать вызовы. Но и молчать нельзя — пустой журнал неотличим от
	// «вызовов не было».
	var recorder mcpserver.Recorder
	journalPath, err := runlogjsonl.DefaultPath(os.Getenv)
	if err != nil {
		fmt.Fprintf(stderr, "kbengine-mcp: %v — вызовы не считаются\n", err)
	} else {
		journal := newJournalRecorder(journalPath, time.Now, stderr)
		journal.metadataOnly = *runlogMetadataOnly
		recorder = journal
	}

	ctx, cancel := context.WithCancel(context.Background())
	// Перед выходом сборка индекса отменяется и дожидается: иначе процесс
	// умирал посреди записи снимка, оставляя временный файл в ~100 МБ (ревью #375).
	var bg sync.WaitGroup
	defer func() { cancel(); bg.Wait() }()
	cfg := mcpserver.Config{Version: version, ViewBase: *viewBase, Recorder: recorder,
		// Доступы (#494): только карточки. Связки ключей у MCP нет вовсе — пароль
		// отсюда не достать даже по ошибке: все, что получает агент, уходит
		// провайдеру модели.
		Access: creds.Service{Cards: credsjson.Store{Path: credsjson.DefaultPath(userHome())}},
		// Машины (#549): тоже только карточки, без пароля, пути ключа и заметки.
		Machines: machines.Service{Machines: credsjson.MachineStore{Path: credsjson.MachineDefaultPath(userHome())}},
		// Память (ADR-0008): агент находит и предлагает, одобряет только человек.
		Memory: memoryAgent{dir: memorydir.DefaultPath(userHome())}}
	tools := "search_catalog · get_entry · stats · search_access · search_machines · memory_find · memory_propose"
	if *filesConfig != "" {
		files, err := newFileIndex(*filesConfig, userHome(), stderr)
		if err != nil {
			return err
		}
		bg.Go(func() { files.run(ctx) })
		cfg.Files = files
		cfg.Versions = newVersionsAgent(files)
		drive := driveCredentialSearch{tokens: keychain.Store{Service: "kb-desktop"}}
		cfg.Capabilities = capabilitiesAgent{configPath: expandHome(*filesConfig, userHome()), searchDrive: drive.search}
		cfg.CopyPlan = copyCapabilitiesAgent{configPath: expandHome(*filesConfig, userHome()), home: userHome(), now: time.Now}
		tools += " · list_capabilities · search_google_drive · plan_file_copy · get_file_copy"
		tools += " · search_files · read_file · search_versions · open_version"
		// kb-серверы из того же списка источников: search_catalog отвечает и
		// их записями, как общая выдача окна. Токены — в той же Связке ключей.
		// Свой каталог узнается в списке окна по полному пути: относительный
		// --catalog иначе не совпал бы с «~/…» окна, и каталог ответил бы
		// дважды — своим поиском и чужим.
		own, err := filepath.Abs(expandHome(*catalogPath, userHome()))
		if err != nil {
			return fmt.Errorf("путь каталога: %w", err)
		}
		cfg.Remote = remoteServers{
			cfgPath: expandHome(*filesConfig, userHome()), home: userHome(), ownCatalog: own,
			tokens: keychain.Store{Service: "kb-desktop"},
		}
	}
	srv := mcpserver.New(svc, search.New(syn), cfg)
	// Диагностика уходит в stderr намеренно: stdout занят протоколом, и любая
	// лишняя строка там ломает разбор JSON-RPC у клиента.
	fmt.Fprintf(stderr, "kbengine-mcp %s: каталог %s, инструменты %s\n", version, *catalogPath, tools)
	if recorder != nil {
		fmt.Fprintf(stderr, "kbengine-mcp: вызовы пишутся в %s, счет печатает `kbengine runs`\n", journalPath)
	}
	return srv.Run(ctx, &mcp.StdioTransport{})
}
