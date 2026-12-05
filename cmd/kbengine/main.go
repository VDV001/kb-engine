// Command kbengine is the CLI entry point for the KB engine.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	root "github.com/daniil/kb-engine"
	"github.com/daniil/kb-engine/internal/adapter/analyticsconfig"
	"github.com/daniil/kb-engine/internal/adapter/archmap"
	"github.com/daniil/kb-engine/internal/adapter/artefactfs"
	"github.com/daniil/kb-engine/internal/adapter/balancestate"
	"github.com/daniil/kb-engine/internal/adapter/catalogjson"
	"github.com/daniil/kb-engine/internal/adapter/changelog"
	"github.com/daniil/kb-engine/internal/adapter/financejsonl"
	"github.com/daniil/kb-engine/internal/adapter/financevocab"
	"github.com/daniil/kb-engine/internal/adapter/financexlsx"
	"github.com/daniil/kb-engine/internal/adapter/httpapi"
	"github.com/daniil/kb-engine/internal/adapter/searchsyn"
	"github.com/daniil/kb-engine/internal/adapter/tui"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/analytics"
	"github.com/daniil/kb-engine/internal/usecase/audit"
	"github.com/daniil/kb-engine/internal/usecase/finance"
	"github.com/daniil/kb-engine/internal/usecase/query"
	"github.com/daniil/kb-engine/internal/usecase/search"
)

// version is the build version. It defaults to "dev" and is overridden at
// release time via -ldflags "-X main.version=<tag>" (see .goreleaser.yaml).
var version = "dev"

func main() {
	os.Exit(runLogged(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// parseFlags разбирает флаги и превращает исход в код возврата.
//
// Ответа три, а не два: помощь — успех (человек получил ровно то, что просил,
// и ошибки не совершал), ошибка разбора — код 2, удачный разбор — работаем
// дальше. До этого помощь и ошибка были снаружи неотличимы: обе давали 2, и
// журнал прогонов считал каждую просьбу о помощи отказом.
//
// Текст помощи остается в stderr, как и был. flag печатает его в fs.Output()
// ДО того, как вернет ErrHelp, поэтому увести помощь в stdout, не уведя туда
// же сообщения об ошибках, можно только через буфер в каждой команде — цена
// выше пользы, пока `--help | less` никому не понадобился.
func parseFlags(fs *flag.FlagSet, args []string) (code int, stop bool) {
	err := fs.Parse(args)
	switch {
	case err == nil:
		return 0, false
	case errors.Is(err, flag.ErrHelp):
		return 0, true
	default:
		return 2, true
	}
}

// run dispatches a subcommand and returns the process exit code. It takes its
// I/O as parameters so it is testable without touching os globals.
// commands maps a verb to its handler. A table rather than a switch: every new
// command was making the dispatcher itself more complex, though dispatching
// never got harder.
//
// Обработчик получает stdin ПАРАМЕТРОМ, а не берет os.Stdin сам. Раньше так
// делал audit-tasks — и был единственной командой, которую нельзя прогнать
// через run() в тесте: ответ на ее вопрос приходилось бы подсовывать через
// глобаль. Подтверждение удаления той же природы, и заводить вторую такую
// команду значило бы закрепить исключение.
var commands = map[string]func(args []string, stdin io.Reader, stdout, stderr io.Writer) int{
	"add":         withoutStdin(runAdd),
	"set":         withoutStdin(runSet),
	"audit":       withoutStdin(runAudit),
	"audit-tasks": runAuditTasks,
	"browser":     withoutStdin(runBrowser),
	"changelog":   withoutStdin(runChangelog),
	"creds":       runCreds,
	"dedup":       withoutStdin(runDedup),
	"drift":       withoutStdin(runDrift),
	"fin":         runFin,
	"inbox":       withoutStdin(runInbox),
	"memory":      withoutStdin(runMemory),
	"migrate":     withoutStdin(runMigrate),
	"release":     withoutStdin(runRelease),
	"serve":       withoutStdin(runServe),
	"users":       withoutStdin(runUsers),
	"tui":         withoutStdin(runTUI),
	"version":     withoutStdin(runVersion),
}

// withoutStdin адаптирует команду, которая ни о чем не спрашивает. Отдельный
// помощник вместо тринадцати одинаковых замыканий: у большинства команд вопроса
// нет, и подчеркнуто пустой аргумент читается лучше, чем повторенная обвязка.
func withoutStdin(f func(args []string, stdout, stderr io.Writer) int,
) func([]string, io.Reader, io.Writer, io.Writer) int {
	return func(a []string, _ io.Reader, o, e io.Writer) int { return f(a, o, e) }
}

// usageLine lists the verbs in a stable order, so the help text does not
// reshuffle itself between runs the way a map iteration would.
func usageLine() string {
	verbs := slices.Sorted(maps.Keys(commands))
	return "usage: kbengine <command> [flags]\ncommands: " + strings.Join(verbs, ", ")
}

// run dispatches a subcommand and returns the process exit code. It takes its
// I/O as parameters so it is testable without touching os globals.
func run(args []string, stdout, stderr io.Writer) int {
	// Команда без вопросов читать stdin не должна вовсе: пустой источник честнее
	// os.Stdin, потому что случайно прочитанный ввод — это тихая пропажа данных.
	return runWithStdin(args, strings.NewReader(""), stdout, stderr)
}

// runWithStdin — то же самое, но с источником ответов на вопросы команды.
func runWithStdin(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usageLine())
		return 2
	}
	// Помощь узнается до реестра: `--help` не команда, и без этой проверки
	// диспетчер честно отвечает «неизвестная команда» на просьбу о помощи.
	if args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(stdout, usageLine())
		return 0
	}
	// То же и с версией: ее спрашивают первой на незнакомом бинаре, и до этой
	// строки ответом было «неизвестная команда». Печатает ее тот же runVersion,
	// что и `kbengine version`, — двум ответам на один вопрос расходиться не с
	// чего.
	if args[0] == "--version" || args[0] == "-v" {
		return runVersion(nil, stdout, stderr)
	}
	// Private startup protocol for the bundled desktop engine.
	if args[0] == "serve-local-finances" {
		return runServeLocalFinances(args[1:], stdin, stdout, stderr)
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		return 2
	}
	return cmd(args[1:], stdin, stdout, stderr)
}

// buildInfo — версия, коммит и время сборки текущего бинаря. Одно место на
// весь процесс: их печатает `kbengine version` и их же отдает /api/engine,
// и расходиться этим двум ответам не с чего.
func buildInfo() httpapi.EngineInfo {
	e := httpapi.EngineInfo{Version: version}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return e
	}
	if e.Version == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
		e.Version = info.Main.Version
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			e.Commit = s.Value
		case "vcs.time":
			e.Built = s.Value
		}
	}
	return e
}

// runVersion prints the build version, plus VCS revision and build time when
// the binary carries Go module build info (e.g. installed via `go install`).
func runVersion(args []string, stdout, stderr io.Writer) int {
	// FlagSet у команды без флагов заведен не для флагов, а ради `--help`:
	// без него version молча проглатывала любые аргументы, и проверка «помощь
	// работает у каждой команды» проходила бы у нее по неверной причине.
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if code, stop := parseFlags(fs, args); stop {
		return code
	}
	e := buildInfo()
	fmt.Fprintf(stdout, "kbengine %s\n", e.Version)
	if e.Commit != "" {
		fmt.Fprintf(stdout, "commit: %s\n", e.Commit)
	}
	if e.Built != "" {
		fmt.Fprintf(stdout, "built:  %s\n", e.Built)
	}
	return 0
}

// changelogWarning — текст предупреждения, когда из указанного файла не вышло
// ни одного релиза. Пустая строка означает «все в порядке».
//
// Молчать здесь нельзя: пустой разбор доезжает до страницы как «v0.0.0 · —»,
// то есть выглядит фактом о базе, а не сообщением о том, что движок не понял
// файл. Ошибкой это тоже не сделать — у молодого проекта CHANGELOG.md без
// релизов законен, и падать на нем значит требовать релиз ради запуска.
func changelogWarning(path string, releases int) string {
	if releases > 0 {
		return ""
	}
	msg := fmt.Sprintf("changelog: в %s не нашлось ни одного релиза — «Что нового» будет пустым", path)
	if strings.HasSuffix(strings.ToLower(path), ".json") {
		msg += "\n  --changelog ждет CHANGELOG.md (сам markdown), а не changelog.json, собранный из него"
	}
	return msg
}

// runTUI opens the catalog in the terminal. It is the second face on the same
// use cases the dashboard serves — reading goes through the same query service,
// so the two surfaces cannot disagree about what the catalog says.
func runTUI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	fs.SetOutput(stderr)
	catalogPath := fs.String("catalog", "", "path to catalog.json")
	ledgerPath := fs.String("ledger", "", "path to the finance ledger (enables the finances screen)")
	workbookPath := fs.String("from", "", "optional path to Учет_финансов.xlsx (enables the sync key)")
	if code, stop := parseFlags(fs, args); stop {
		return code
	}
	if *catalogPath == "" {
		fmt.Fprintln(stderr, "tui: --catalog is required")
		return 2
	}
	// Same refusal serve makes: the workbook is only ever synced against the
	// ledger, so a workbook without one is a mistake in the command rather than
	// a key that quietly does nothing.
	if *workbookPath != "" && *ledgerPath == "" {
		fmt.Fprintln(stderr, "tui: --from needs --ledger (the workbook is synced against the ledger)")
		return 2
	}
	// No ledger means no finances key at all, rather than a key that opens an
	// empty screen. The same ledgerFinances the HTTP API uses, so both surfaces
	// total the same way.
	var fin tui.FinanceLoader
	var ledger tui.FinanceWriter
	var syncer tui.WorkbookSyncer
	var vocab tui.VocabularySource
	// Balances come from the workbook, so without --from there is no source for
	// them and the key is absent rather than opening a form that cannot write.
	var accounts tui.AccountsSource
	// Правка живет там же, где леджер: без него нечего ни показывать, ни менять.
	var editor tui.EntryEditor
	if *ledgerPath != "" {
		l := ledgerFinances{ledgerPath: *ledgerPath, workbookPath: *workbookPath}
		fin, ledger, vocab, editor = l, l, l, l
		if *workbookPath != "" {
			syncer, accounts = l, l
		}
	}
	loader := catalogjson.FileLoader{Path: *catalogPath}
	svc := query.NewService(loader)
	// Словарь синонимов необязателен, но его отсутствие называется вслух:
	// молча оставшись без слоя перевода, поиск выглядел бы просто плохим.
	synPath := searchsyn.PathNextTo(*catalogPath)
	syn, synErr := searchsyn.Load(synPath)
	if synErr != nil {
		fmt.Fprintf(stderr, "tui: %v — поиск ищет подстрокой, транслитерацией и с опечатками, но не переводит термины\n", synErr)
	}
	screen := tui.Sources{
		Synonyms: search.New(syn),
		Entries:  svc,
		// The audit reads the same catalog the screen lists, through the same
		// service the dashboard uses — so the two cannot report different health
		// for one file.
		Health:   audit.NewService(loader),
		Saver:    catalogWriter{path: *catalogPath},
		Finances: fin,
		Ledger:   ledger,
		Workbook: syncer,
		Words:    vocab,
		Accounts: accounts,
		Editor:   editor,
	}
	if err := tui.Run(screen, os.Stdin, stdout); err != nil {
		fmt.Fprintf(stderr, "tui: %v\n", err)
		return 1
	}
	return 0
}

// catalogWriter turns an edit made on a card into the same call the set command
// makes. One write path for both surfaces: a second one would eventually apply
// different rules to the same file.
type catalogWriter struct{ path string }

func (w catalogWriter) Save(e tui.Edit) error {
	_, err := catalogjson.SetFields(w.path, []int{e.ID}, catalogjson.Changes{
		Lifecycle: e.Lifecycle,
		Verdict:   e.Verdict,
	})
	return err
}

func runServe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	catalogPath := fs.String("catalog", "", "path to catalog.json, or s3://bucket/key in Yandex Object Storage")
	// IAM-токен к бакету с Мака (`yc iam create-token` в файл 0600). В Serverless
	// Container не нужен: токен сервисного аккаунта дает сервис метаданных.
	s3TokenFile := fs.String("s3-token-file", "", "optional file with an IAM token for --catalog s3://… (mode 0600); without it the token comes from the cloud metadata service")
	configPath := fs.String("analytics-config", "", "optional path to analytics_config.json (semantic layer)")
	ledgerPath := fs.String("ledger", "", "optional path to transactions.jsonl (enables the finances view)")
	workbookPath := fs.String("from", "", "optional path to Учет_финансов.xlsx (account balances)")
	changelogPath := fs.String("changelog", "", "optional path to CHANGELOG.md («Что нового» in Settings)")
	nowPath := fs.String("now", "", "optional path to active-pipeline.md (the Now view)")
	teamPath := fs.String("team", "", "optional path to team.json (the Team view)")
	projectsPath := fs.String("projects", "", "optional path to projects.json (the Projects view)")
	mediaPath := fs.String("media", "", "optional path to a directory of the owner's images, served at /media/")
	// Повторяемый, а не список через запятую: карты живут в разных деревьях, и
	// любой разделитель внутри одного аргумента однажды встретится в самом пути.
	var mapPaths repeatedPath
	fs.Var(&mapPaths, "maps", "optional path to an architecture map's map.json (repeat the flag for several maps)")
	// Loopback by default. With --ledger this process serves four years of
	// personal transactions with places, notes and balances; ":8080" would hand
	// them to anyone on the network. Binding wider stays possible, but as a
	// choice someone makes rather than one they inherit.
	addr := fs.String("addr", "127.0.0.1:8080", "address to listen on")
	// Разбивка ответа по шагам. Выключена по умолчанию по той же причине, что
	// и профилировщик: заголовок рассказывает, из чего состоит обработка, а
	// витрину можно отдать наружу.
	timing := fs.Bool("server-timing", false, "add a Server-Timing header breaking each response into steps (catalog, search, ledger)")
	// Профилировщик выключен, пока не назван адрес: он отдает дампы кучи и
	// стеки всех горутин, и висеть по умолчанию рядом с личными финансами
	// ему нечего. Слушатель отдельный — см. cmd/kbengine/pprof.go.
	pprofAddr := fs.String("pprof", "", "optional address for the pprof profiler (e.g. 127.0.0.1:6060); empty means off")
	// Поиск по файлам на этой машине (kb-desktop). Повторяемые флаги, как у карт.
	var filesRoots, filesExclude repeatedPath
	fs.Var(&filesRoots, "files-root", "optional folder to index for /api/files/* (repeat for several)")
	fs.Var(&filesExclude, "files-exclude", "folder name the file index never enters (repeat for several)")
	filesIndex := fs.String("files-index", "", "optional file to keep the file index in between runs (rebuild then rereads only changed files)")
	// Доступ из сети (kb-desktop на другом Mac, VPS, Yandex Cloud): токен из
	// файла 0600 и TLS. Адрес не на loopback без них — отказ при запуске.
	tokenFile := fs.String("token-file", "", "optional file with a bearer token (mode 0600, ≥32 chars); every request then needs it in X-KB-Token or Authorization: Bearer")
	tlsCert := fs.String("tls-cert", "", "optional TLS certificate (PEM); with --tls-key serves HTTPS")
	tlsKey := fs.String("tls-key", "", "optional TLS private key (PEM), paired with --tls-cert")
	allowOpen := fs.Bool("allow-open", false, "allow a network address without --token-file or TLS: access and TLS are handled by the platform (ingress, docker -p 127.0.0.1:...)")
	// Несколько людей из одного хранилища: у каждого своя база под users/<id>/,
	// вход по личному токену из auth/users.json (kbengine users add).
	tenantsLoc := fs.String("tenants", "", "optional s3://bucket or directory holding several people's bases (users/<id>/kb/…) and their token hashes (auth/users.json); replaces --catalog and --token-file")
	if code, stop := parseFlags(fs, args); stop {
		return code
	}
	if *tenantsLoc != "" {
		// Источники ниже — личные файлы одного человека с этого Мака. Сервер
		// на нескольких людей отдал бы их всем, поэтому вместе они не берутся.
		set := map[string]bool{
			"--catalog": *catalogPath != "", "--token-file": *tokenFile != "",
			"--ledger": *ledgerPath != "", "--from": *workbookPath != "", "--analytics-config": *configPath != "",
			"--changelog": *changelogPath != "", "--now": *nowPath != "", "--team": *teamPath != "",
			"--projects": *projectsPath != "", "--media": *mediaPath != "", "--maps": len(mapPaths) > 0,
			"--files-root": len(filesRoots) > 0, "--files-exclude": len(filesExclude) > 0,
			"--files-index": *filesIndex != "", "--server-timing": *timing,
		}
		return runServeTenants(*tenantsLoc, *s3TokenFile, *addr, *pprofAddr, *tlsCert, *tlsKey, *allowOpen, set, stdout, stderr)
	}
	if *catalogPath == "" {
		fmt.Fprintln(stderr, "serve: --catalog is required")
		return 2
	}
	// The workbook holds account balances, and balances are only ever shown beside
	// ledger rows. Without --ledger there is nothing to attach them to, so the
	// flag used to be taken and dropped: /api/finances answered 200 with no
	// balances and nothing said the file had been ignored. A flag that cannot take
	// effect is a mistake in the command, so it stops here instead of at the point
	// where someone wonders why the balances are missing.
	if *workbookPath != "" && *ledgerPath == "" {
		fmt.Fprintln(stderr, "serve: --from needs --ledger (the workbook holds account balances; the rows come from the ledger)")
		return 2
	}
	token, tlsCfg, err := serveAccess(*addr, *pprofAddr, *tokenFile, *tlsCert, *tlsKey, *allowOpen, false)
	if err != nil {
		fmt.Fprintf(stderr, "serve: %v\n", err)
		return 2
	}

	// Сборка индекса файлов живет столько же, сколько процесс: у serve нет
	// мягкой остановки, и выход процесса обрывает обход вместе со всем прочим.
	ctx := context.Background()
	src, err := openCatalogSource(ctx, *catalogPath, *s3TokenFile, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "serve: %v\n", err)
		return 1
	}
	serveOpts, err := serveOptions(ctx, *timing, filesRoots, filesExclude, *filesIndex, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "serve: %v\n", err)
		return 1
	}

	handler, err := buildServeHandlerFrom(src, *configPath, *ledgerPath, *workbookPath, *changelogPath, *nowPath, *teamPath, *projectsPath, *mediaPath, mapPaths,
		serveOpts...)
	if err != nil {
		fmt.Fprintf(stderr, "serve: %v\n", err)
		return 1
	}
	// Разбор changelog проверяется на старте, а не при первом запросе: увидеть
	// предупреждение в момент запуска можно, а поймать его посреди работы —
	// уже нет, потому что смотрят в этот момент на страницу, а не в терминал.
	warnChangelog(*changelogPath, stderr)
	srv := newServeServer(*addr, handler, token, tlsCfg)
	fmt.Fprintf(stdout, "kbengine: serving dashboard on %s (catalog %s; token %s, TLS %s)\n", *addr, *catalogPath, onOff(token != ""), onOff(tlsCfg != nil))
	startPprof(*pprofAddr, stdout, stderr)
	// Печатается до ListenAndServe, потому что после него терминал уже занят, а
	// смотреть в него будут ровно в этот момент.
	for _, line := range startupSources(serveSources(*configPath, *ledgerPath, *workbookPath,
		*changelogPath, *nowPath, *teamPath, *projectsPath, *mediaPath, mapPaths)) {
		fmt.Fprintln(stdout, line)
	}
	if err := listenAndServe(srv); err != nil {
		fmt.Fprintf(stderr, "serve: %v\n", err)
		return 1
	}
	return 0
}

// warnChangelog prints the changelog parse warning at startup, if any.
func warnChangelog(path string, stderr io.Writer) {
	if path == "" {
		return
	}
	if raw, err := os.ReadFile(path); err == nil {
		if w := changelogWarning(path, len(changelog.Parse(string(raw)).Releases)); w != "" {
			fmt.Fprintln(stderr, w)
		}
	}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// ledgerFinances reads the two sources the Finances view needs. The rows live
// in the ledger; the account balances exist only in the workbook, so a
// deployment can have rows and no balances (workbook path empty) but not the
// other way round.
//
// Both files are read per request rather than cached: they are edited by hand
// while the dashboard is open, and a stale balance is worse than a re-read.
type ledgerFinances struct{ ledgerPath, workbookPath string }

func (f ledgerFinances) Finances() (httpapi.Finances, error) {
	recs, err := financejsonl.Load(f.ledgerPath, time.Now)
	if err != nil {
		return httpapi.Finances{}, err
	}
	out := httpapi.Finances{Transactions: make([]domain.Transaction, 0, len(recs))}
	for _, r := range recs {
		out.Transactions = append(out.Transactions, r.Transaction())
	}
	if f.workbookPath != "" {
		led, err := financexlsx.Read(f.workbookPath, time.Now)
		if err != nil {
			return httpapi.Finances{}, err
		}
		out.Accounts = led.Accounts
		// Момент подтверждения решает спор внутри дня. Испорченное состояние —
		// отказ, а не тихий возврат к приблизительному правилу: расчет тогда
		// завысит остаток, и снаружи это неотличимо от точного числа.
		confs, err := balancestate.Load(balancestate.PathNextTo(f.workbookPath))
		if err != nil {
			return httpapi.Finances{}, err
		}
		out.Confirmations = confs
	}
	return out, nil
}

// Summary totals the months asked for. Re-reads per request for the same reason
// Finances does, and takes the period as an argument rather than handing the
// whole history over: that keeps the arithmetic on this side of the wire.
func (f ledgerFinances) Summary(months []string) (finance.Summary, error) {
	recs, err := financejsonl.Load(f.ledgerPath, time.Now)
	if err != nil {
		return finance.Summary{}, err
	}
	return finance.Summarize(finance.Match(recs, finance.Filter{Months: months})), nil
}

// Add records one entry typed in the terminal. It goes through the same
// append the fin add command uses, so the two surfaces write the ledger the
// same way — including the id source, the sort order and the save.
//
// The workbook is deliberately left alone: writing it here would be a third
// path into the spreadsheet, and the screen says out loud that the book is
// behind rather than quietly touching it.
func (f ledgerFinances) Add(p finance.AddParams) ([]finance.Correction, error) {
	p.Accounts = f.accountsOrNone()
	var fixed []finance.Correction
	// warn=nil осознанно: эта функция обслуживает формы TUI, а печатать в
	// stdout под живым экраном значит испортить раскладку. Конфликт словаря
	// терминал показывает на своем пути — при быстром вводе, где словарь и
	// спрашивают.
	_, err := appendChecked(f.ledgerPath, p, false, func(c finance.Correction) {
		fixed = append(fixed, c)
	}, nil)
	return fixed, err
}

// Recent returns the last n entries, newest first: правят почти всегда только
// что записанное, а список от старых к новым заставлял бы листать до конца.
func (f ledgerFinances) Recent(n int) ([]finance.Record, error) {
	recs, err := financejsonl.Load(f.ledgerPath, time.Now)
	if err != nil {
		return nil, err
	}
	// Порядок тот же, что на витрине: внутри дня сверху та строка, что записана
	// позже. Раньше здесь стоял Sort + Reverse, то есть сравнение сырого id, и
	// строка без момента записи вставала наверх списка.
	finance.SortByRecency(recs)
	if len(recs) > n {
		recs = recs[:n]
	}
	return recs, nil
}

// EditEntry rewrites one entry through the same path the fin edit command uses.
// A second copy of load → edit → sort → save is how the ledger ends up with
// rows only one surface can read.
func (f ledgerFinances) EditEntry(id string, p finance.EditParams) error {
	p.Accounts = f.accountsOrNone()
	_, err := editInLedger(f.ledgerPath, id, p)
	return err
}

// accountsOrNone gives the terminal's entry forms the book's accounts, or none
// when the book cannot be read right now. Writing the ledger has never depended
// on the book, and a damaged Счета sheet must not stop a rouble spend from
// being recorded; without accounts nothing is taken or checked here, and the
// sync is where a currency that contradicts its account stops.
func (f ledgerFinances) accountsOrNone() []domain.Account {
	accs, err := bookAccounts(f.workbookPath)
	if err != nil {
		return nil
	}
	return accs
}

// Vocabulary reads the words the owner types for accounts and places. Re-read
// per call, like everything else here: the file is edited by hand and written
// by the assistant in the chat, so a cached copy would be stale exactly when a
// new shop is added.
func (f ledgerFinances) Vocabulary() (finance.Vocabulary, error) {
	return financevocab.Load(financevocab.PathNextTo(f.ledgerPath))
}

// Remember teaches one new word. It goes into the same file the chat reads, so
// a shop named once in the terminal is known in both places afterwards.
func (f ledgerFinances) Remember(word string, rule finance.PlaceRule) error {
	return financevocab.RememberPlace(financevocab.PathNextTo(f.ledgerPath), word, rule)
}

// Accounts reads what the banks hold. Balances live in the workbook rather than
// the ledger: one is a snapshot of what a bank says today, and nothing in a list
// of transactions produces it.
func (f ledgerFinances) Accounts() ([]domain.Account, error) {
	led, err := financexlsx.Read(f.workbookPath, time.Now)
	if err != nil {
		return nil, err
	}
	return led.Accounts, nil
}

// Balances считает остаток каждого счета на сейчас: подтвержденное число минус
// траты, записанные после подтверждения.
//
// Считает usecase, а не поверхность. Терминал и веб зовут одно и то же, поэтому
// не могут показать разные остатки для одной книги — та же причина, по которой
// период передается аргументом в Summary, а не считается на каждой стороне.
func (f ledgerFinances) Balances() ([]finance.AccountBalance, error) {
	accounts, err := f.Accounts()
	if err != nil {
		return nil, err
	}
	recs, err := financejsonl.Load(f.ledgerPath, time.Now)
	if err != nil {
		return nil, err
	}
	txs := make([]domain.Transaction, 0, len(recs))
	for _, r := range recs {
		txs = append(txs, r.Transaction())
	}
	// Терминал и веб читают одно состояние по той же причине, по которой считают
	// одним usecase: два ответа на «когда подтверждали» разошлись бы молча.
	confs, err := balancestate.Load(balancestate.PathNextTo(f.workbookPath))
	if err != nil {
		return nil, err
	}
	return finance.CurrentBalances(accounts, txs, confs), nil
}

// SetBalance records a new balance through the same writer fin balance uses, so
// the terminal and the command cannot file it differently.
//
// This is the one write to the workbook outside a sync, and it can be: the
// Счета sheet carries no transactions, so nothing written here can disagree
// with the ledger.
func (f ledgerFinances) SetBalance(bank string, amount domain.Money) error {
	at := time.Now()
	seen, err := balanceSnapshot(f.workbookPath, f.ledgerPath, bank, at)
	if err != nil {
		return err
	}
	return financexlsx.SetBalance(f.workbookPath, bank, amount, func() time.Time { return at }, seen...)
}

// AddAccount заводит счет тем же вызовом, что и `fin balance --create`: экран и
// команда пополняют словарь книги одной функцией, иначе одна из них однажды
// научилась бы заводить то, что вторая отвергает.
func (f ledgerFinances) AddAccount(bank string, amount domain.Money) error {
	// Валюта здесь не передается намеренно: TUI ее не спрашивает, а счет в
	// валюте книги — умолчание по конструкции. Заводить валютный счет можно
	// командой `fin balance --currency`; когда экран научится спрашивать, сюда
	// приедут те же два значения.
	at := time.Now()
	seen, err := balanceSnapshot(f.workbookPath, f.ledgerPath, bank, at)
	if err != nil {
		return err
	}
	return financexlsx.AddAccount(f.workbookPath, bank, amount, domain.Currency{}, domain.UnknownRate(), func() time.Time { return at }, seen...)
}

// Sync runs the very sync the fin sync command runs — the same function, handed
// buffers instead of the terminal. A second implementation would eventually
// resolve a conflict differently from the command, and the person would have no
// way of telling which rules applied to their book.
func (f ledgerFinances) Sync() (string, error) {
	var out, errOut bytes.Buffer
	if code := syncWorkbookAndLedger(f.workbookPath, f.ledgerPath, finance.DirectionNone, false, &out, &errOut); code != 0 {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(out.String()), nil
}

// repeatedPath — флаг, который можно указать несколько раз. Стандартный
// flag.String хранит последнее значение и молча теряет предыдущие, а карт у
// движка бывает больше одной.
type repeatedPath []string

func (p *repeatedPath) String() string { return strings.Join(*p, ", ") }

func (p *repeatedPath) Set(v string) error {
	if v == "" {
		return errors.New("path is empty")
	}
	*p = append(*p, v)
	return nil
}

// mapsLoader разбирает карты сразу и отдает загрузчик, читающий их заново на
// каждый запрос.
//
// Разбор при старте нужен затем же, зачем он есть у журнала и семантического
// слоя: опечатка в пути и битый json должны остановить запуск, пока на
// терминал еще смотрят. Перечитывание на запрос — затем, что правку карты
// видно по перезагрузке страницы, как правку каталога.
func mapsLoader(paths []string) (httpapi.MapsLoader, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	if _, err := archmap.LoadAll(paths); err != nil {
		return nil, err
	}
	return func() ([]archmap.Map, error) { return archmap.LoadAll(paths) }, nil
}

func buildServeHandler(catalogPath, configPath, ledgerPath, workbookPath, changelogPath, nowPath, teamPath, projectsPath, mediaPath string, mapPaths []string, opts ...httpapi.Option) (http.Handler, error) {
	return buildServeHandlerFrom(diskCatalogSource(catalogPath, io.Discard), configPath, ledgerPath, workbookPath, changelogPath, nowPath, teamPath, projectsPath, mediaPath, mapPaths, opts...)
}

// buildServeHandlerFrom is buildServeHandler for a catalog from any source:
// файл на диске или ключ в хранилище (serve_store.go). Словарь синонимов
// источника применяется здесь, а не вызывающим: иначе забытая опция молча
// отключала бы перевод терминов.
func buildServeHandlerFrom(src catalogSource, configPath, ledgerPath, workbookPath, changelogPath, nowPath, teamPath, projectsPath, mediaPath string, mapPaths []string, opts ...httpapi.Option) (http.Handler, error) {
	loader := src.loader
	front, err := root.Frontend()
	if err != nil {
		return nil, err
	}
	// Перечитывается на каждый запрос — как и каталог. Отсутствие пути — не
	// ошибка, а пустой семантический слой; падение при старте проверяет, что
	// файл хотя бы читается сейчас.
	cfg := func() (analyticsconfig.Config, error) { return analyticsconfig.Config{}, nil }
	if configPath != "" {
		if _, err := analyticsconfig.Load(configPath); err != nil {
			return nil, err
		}
		cfg = func() (analyticsconfig.Config, error) { return analyticsconfig.Load(configPath) }
	}
	// Nil, not an empty struct: the handler distinguishes "no ledger configured"
	// from "ledger configured and unreadable", and only the second is an error.
	// Финансы источника (журнал в хранилище) или, как раньше, из --ledger.
	fin := src.fin
	if ledgerPath != "" {
		// Read once here for the same reason the analytics config is: the file is
		// re-read per request, so this proves nothing about later reads, but it
		// turns a typo in --from from a 500 on one tab into a refusal to start.
		// Without it the engine printed its usual serving line and answered every
		// other view, and the mistake only surfaced as «finances unavailable».
		if workbookPath != "" {
			if _, err := financexlsx.Read(workbookPath, time.Now); err != nil {
				// Names the flag and nothing else: the reader already says "open
				// workbook" and the path, and a third layer of prose around it
				// reads worse than the failure it describes.
				return nil, fmt.Errorf("--from: %w", err)
			}
		}
		fin = ledgerFinances{ledgerPath: ledgerPath, workbookPath: workbookPath}
		// И запись тоже: иначе POST писал бы в журнал хранилища, а чтение и
		// проверка повтора шли бы по файлу — два журнала у одного человека.
		src.finWriter = nil
	}
	opts = append(src.options(), opts...)
	docs, err := buildDocuments(nowPath, teamPath, projectsPath, mediaPath)
	if err != nil {
		return nil, err
	}
	if docs.Maps, err = mapsLoader(mapPaths); err != nil {
		return nil, err
	}

	var chlog httpapi.ChangelogLoader
	if changelogPath != "" {
		if _, err := os.ReadFile(changelogPath); err != nil {
			return nil, fmt.Errorf("changelog: %w", err)
		}
		chlog = func() (changelog.Document, error) {
			raw, err := os.ReadFile(changelogPath)
			if err != nil {
				return changelog.Document{}, err
			}
			return changelog.Parse(string(raw)), nil
		}
	}
	// Тот же список, из которого печатается строка запуска: страница задает
	// движку тот же вопрос, что и терминал, и ответ обязан совпадать.
	engine := buildInfo()
	engine.Sources = sourceStatuses(serveSources(configPath, ledgerPath, workbookPath,
		changelogPath, nowPath, teamPath, projectsPath, mediaPath, mapPaths))
	markJournal(engine.Sources, fin != nil)
	docs.Artefacts = src.artefacts
	return httpapi.NewServer(query.NewService(loader), audit.NewService(loader),
		analytics.NewService(loader), fin, cfg, chlog, docs, engine, front, opts...), nil
}

// readNowDoc читает документ вместе со временем его последней правки.
//
// Обе величины берутся одним вызовом: страница сравнивает себя с тем, что
// случилось после нее, и без даты сравнивать не с чем. Ошибка stat страницу не
// роняет — документ показывается, а проверка честно говорит «не знаю».
func readNowDoc(path string) (httpapi.NowDoc, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return httpapi.NowDoc{}, err
	}
	doc := httpapi.NowDoc{Markdown: string(raw)}
	if st, err := os.Stat(path); err == nil {
		doc.EditedAt = st.ModTime()
	}
	return doc, nil
}

// readFileDoc читает файл владельца вместе со временем его правки — тем же
// вызовом, что и содержимое: страницы сверяют себя по этой дате, и разъехаться
// две половины одного знания не должны.
func readFileDoc(path string) (httpapi.FileDoc, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return httpapi.FileDoc{}, err
	}
	doc := httpapi.FileDoc{Bytes: raw}
	if st, err := os.Stat(path); err == nil {
		doc.EditedAt = st.ModTime()
	}
	return doc, nil
}

// buildDocuments wires the owner's personal views. Each path is optional;
// a configured one is read once at startup so a typo fails at serve time,
// then re-read per request so edits show up on reload.
func buildDocuments(nowPath, teamPath, projectsPath, mediaPath string) (httpapi.Documents, error) {
	var docs httpapi.Documents
	if nowPath != "" {
		if _, err := os.ReadFile(nowPath); err != nil {
			return httpapi.Documents{}, fmt.Errorf("now: %w", err)
		}
		docs.Now = func() (httpapi.NowDoc, error) { return readNowDoc(nowPath) }
	}
	fileJSON := func(name, path string) (func() (httpapi.FileDoc, error), error) {
		if _, err := os.ReadFile(path); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		return func() (httpapi.FileDoc, error) { return readFileDoc(path) }, nil
	}
	if teamPath != "" {
		var err error
		if docs.Team, err = fileJSON("team", teamPath); err != nil {
			return httpapi.Documents{}, err
		}
	}
	if projectsPath != "" {
		var err error
		if docs.Projects, err = fileJSON("projects", projectsPath); err != nil {
			return httpapi.Documents{}, err
		}
	}
	// Каталог проверяется тем же правилом, что и файлы выше: опечатка в пути
	// должна падать при старте, а не превращаться в страницу с пустыми
	// рамками вместо скриншотов.
	if mediaPath != "" {
		info, err := os.Stat(mediaPath)
		if err != nil {
			return httpapi.Documents{}, fmt.Errorf("media: %w", err)
		}
		if !info.IsDir() {
			return httpapi.Documents{}, fmt.Errorf("media: %s is not a directory", mediaPath)
		}
		docs.Media = os.DirFS(mediaPath)
	}
	return docs, nil
}

// artefactsFS — дерево базы знаний, из которого маршрут /kb/ отдает собственные
// артефакты. Корень выводится из пути к каталогу тем же правилом, каким его уже
// выводит `audit --check files`: поле file у записи задано относительно базы, и
// второй способ узнать корень однажды разошелся бы с первым.
//
// Отдельного флага намеренно нет. Флаг, который забыли, дает пустую вкладку —
// а здесь источник выводится из обязательного --catalog, и забыть его нельзя.
func artefactsFS(catalogPath string) fs.FS {
	root := artefactRoot(catalogPath)
	if root == "" {
		return nil
	}
	return os.DirFS(root)
}

func runDedup(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dedup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	catalogPath := fs.String("catalog", "", "path to catalog.json")
	if code, stop := parseFlags(fs, args); stop {
		return code
	}
	if *catalogPath == "" {
		fmt.Fprintln(stderr, "dedup: --catalog is required")
		return 2
	}

	svc := audit.NewService(catalogjson.FileLoader{Path: *catalogPath})
	groups, err := svc.Duplicates()
	if err != nil {
		fmt.Fprintf(stderr, "dedup: %v\n", err)
		return 1
	}
	for _, g := range groups {
		fmt.Fprintf(stdout, "[%s] ids=%v key=%q\n", g.Kind, g.EntryIDs, g.Key)
	}
	fmt.Fprintf(stdout, "%d duplicate group(s)\n", len(groups))
	return 0
}

func runAudit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	catalogPath := fs.String("catalog", "", "path to catalog.json")
	check := fs.String("check", "all", "which audit to run: outdated|canonical|canonical-health|supersession|integrity|versions|files|batch|categories|links|age|all")
	if code, stop := parseFlags(fs, args); stop {
		return code
	}
	if *catalogPath == "" {
		fmt.Fprintln(stderr, "audit: --catalog is required")
		return 2
	}

	svc := audit.NewService(catalogjson.FileLoader{Path: *catalogPath})
	// Artefact paths in the catalog are relative to the KB root, which is the
	// parent of the _data directory the catalog lives in.
	artefacts := artefactfs.Reader{Root: artefactRoot(*catalogPath)}
	svc.WithArtefactVersions(artefacts)
	svc.WithArtefactFiles(artefacts)
	selected, ok := selectAudits(*check, svc, time.Now())
	if !ok {
		fmt.Fprintf(stderr, "audit: unknown --check %q (want outdated|canonical|canonical-health|supersession|integrity|versions|files|batch|categories|links|age|all)\n", *check)
		return 2
	}

	total := 0
	for _, a := range selected {
		findings, err := a.run()
		if err != nil {
			// «Сверять не с чем» не должно убивать остальные восемь проверок:
			// каталог без meta.categories — это меньшая база, а не поломка. Но
			// молчать тоже нельзя, иначе `all` выглядел бы полным. Когда проверку
			// спросили поименно, отказ остается отказом: человек просил именно ее.
			if errors.Is(err, audit.ErrNoDeclaredCategories) && *check == "all" {
				fmt.Fprintf(stdout, "[%s] пропущена: каталог не объявляет ни одной категории — сверять не с чем\n", a.name)
				continue
			}
			fmt.Fprintf(stderr, "audit: %v\n", err)
			return 1
		}
		for _, f := range findings {
			fmt.Fprintf(stdout, "[%s] id=%d lifecycle=%s reasons=%v title=%q\n",
				a.name, f.EntryID, f.Current, f.Reasons, f.Title)
		}
		total += len(findings)
	}
	fmt.Fprintf(stdout, "%d finding(s)\n", total)

	// Link coverage is a different genre: it is not a lifecycle decision but a
	// statement about what the base has not looked at. Listing 527 entries here
	// would bury the findings that need one, so --check all says it in a line.
	if *check == "all" {
		if s := linkCoverageLine(svc, time.Now()); s != "" {
			fmt.Fprintln(stdout, s)
		}
		// Обратная сторона проверки категорий и намеренно не находка: объявленная
		// категория без записей законна. Строкой — потому что находка на каждый
		// пустой раздел приучила бы пролистывать те, что важны.
		if s := unusedCategoriesLine(svc); s != "" {
			fmt.Fprintln(stdout, s)
		}
	}
	return 0
}

// unusedCategoriesLine называет объявленные категории, которых нет ни у одной
// записи. Пустая строка означает, что каждая объявленная категория заполнена,
// либо что сверять не с чем — второе уже сказано строкой самой проверки.
func unusedCategoriesLine(svc *audit.Service) string {
	unused, err := svc.UnusedCategories()
	if err != nil || len(unused) == 0 {
		return ""
	}
	return fmt.Sprintf("категории: объявлено, но не используется — %s", strings.Join(unused, ", "))
}

// linkCoverageLine summarises what the base does not know about its own links.
// An empty string means every link was checked recently — the only case where
// saying nothing is honest.
func linkCoverageLine(svc *audit.Service, now time.Time) string {
	findings, err := svc.UncheckedLinkIssues(now)
	if err != nil || len(findings) == 0 {
		return ""
	}
	never, stale := 0, 0
	for _, f := range findings {
		if strings.Contains(strings.Join(f.Reasons, " "), "ни разу") {
			never++
			continue
		}
		stale++
	}
	return fmt.Sprintf("ссылки: %d не проверялись ни разу, %d проверялись больше двух месяцев назад — kbengine audit --check links",
		never, stale)
}

type namedAudit struct {
	name string
	run  func() ([]audit.Finding, error)
}

func selectAudits(check string, svc *audit.Service, now time.Time) ([]namedAudit, bool) {
	all := []namedAudit{
		{"outdated", svc.OutdatedCandidates},
		{"canonical", svc.CanonicalCandidates},
		{"canonical-health", svc.CanonicalHealthIssues},
		{"supersession", svc.SupersessionIssues},
		{"integrity", svc.IntegrityIssues},
		{"versions", svc.VersionDriftIssues},
		{"files", svc.MissingFileIssues},
		{"batch", svc.BatchConsistencyIssues},
		{"categories", svc.UndeclaredCategoryIssues},
		{"age", func() ([]audit.Finding, error) { return svc.AgeCandidates(now) }},
	}
	if check == "all" {
		return all, true
	}
	if check == "links" {
		return []namedAudit{{"links", func() ([]audit.Finding, error) { return svc.UncheckedLinkIssues(now) }}}, true
	}
	for _, a := range all {
		if a.name == check {
			return []namedAudit{a}, true
		}
	}
	return nil, false
}

// runSet edits entries already in the catalog. Until it existed the engine could
// only append: every change to a lifecycle, a tag or a link went through a
// script that read the file into a map and wrote it back, which is precisely how
// fields the domain does not model get lost quietly.
//
// Flags mirror what the catalog is actually curated with. --status is absent on
// purpose: the legacy status field conflates verdict, read-state and publish
// stage, and a flag that writes it back as one string would undo the split the
// loader performs on read.
func runSet(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	catalogPath := fs.String("catalog", "", "path to catalog.json")
	ids := fs.String("ids", "", "comma-separated entry ids to change")
	lifecycle := fs.String("lifecycle", "", "new lifecycle: active|outdated|canonical|superseded|dead-end")
	addTags := fs.String("add-tag", "", "comma-separated tags to add")
	removeTags := fs.String("remove-tag", "", "comma-separated tags to remove")
	related := fs.String("related", "", "comma-separated ids replacing related_ids (empty list clears it: --related=)")
	version := fs.String("version", "", "semver of an own artefact, e.g. 1.5.1 (clears revision)")
	revision := fs.Int("revision", 0, "edition counter of a card for someone else's material (clears version)")
	verdict := fs.String("verdict", "", "triage verdict: keep|consider|skip|skip-unavailable")
	notesFile := fs.String("file", "", "path to the write-up, relative to the knowledge base")
	category := fs.String("category", "", "catalog category to move the entry into")
	sourceURL := fs.String("url", "", "http(s) address of the original material (--url= removes it)")
	notes := fs.String("notes", "", "free-text note on the entry")
	author := fs.String("author", "", "author of the material")
	source := fs.String("source", "", "where the entry came from: digest|bot-inbox|batch|ad-hoc|internal")
	title := fs.String("title", "", "entry title (one id at a time)")
	description := fs.String("description", "", "one or two sentences on what this is (one id at a time)")
	supersedes := fs.Int("supersedes", 0, "id of the entry this one replaces (one id at a time)")
	if code, stop := parseFlags(fs, args); stop {
		return code
	}
	if *catalogPath == "" {
		fmt.Fprintln(stderr, "set: --catalog is required")
		return 2
	}
	parsed, err := parseIDs(*ids)
	if err != nil {
		fmt.Fprintf(stderr, "set: --ids: %v\n", err)
		return 2
	}
	if err := checkArtefactExists(*catalogPath, *notesFile); err != nil {
		fmt.Fprintf(stderr, "set: --file: %v\n", err)
		return 2
	}

	ch := catalogjson.Changes{
		Lifecycle:   *lifecycle,
		AddTags:     splitList(*addTags),
		RemoveTags:  splitList(*removeTags),
		Version:     *version,
		Revision:    *revision,
		Verdict:     *verdict,
		NotesFile:   *notesFile,
		Category:    *category,
		URL:         *sourceURL,
		Notes:       *notes,
		Author:      *author,
		Source:      *source,
		Title:       *title,
		Description: *description,
	}
	if isFlagSet(fs, "supersedes") {
		ch.SupersedesID = supersedes
	}
	// "--url=" passed with nothing after it is an instruction to remove the
	// address; "--url" not passed at all is not. Both look like "".
	if isFlagSet(fs, "url") && *sourceURL == "" {
		ch.ClearURL = true
	}
	// Distinguishes "--related was not passed" from "--related= was passed to
	// clear the list": both look like an empty string, and only the second is an
	// instruction.
	if isFlagSet(fs, "related") {
		ch.Related, err = parseIDs(*related)
		if err != nil {
			fmt.Fprintf(stderr, "set: --related: %v\n", err)
			return 2
		}
		if ch.Related == nil {
			ch.Related = []int{}
		}
	}

	n, err := catalogjson.SetFields(*catalogPath, parsed, ch)
	return reportSet(n, err, stdout, stderr)
}

// reportSet отвечает за то, чтобы правка не соврала о своем итоге.
//
// Ноль изменений — не успех: записи нашлись (иначе была бы ошибка), но значения
// в них уже такие, какие просили поставить. Промолчать здесь значит отчитаться
// о правке, которой не было, а после «выполнено» никто не приходит проверять.
func reportSet(n int, err error, stdout, stderr io.Writer) int {
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "set: %v\n", err)
		return 1
	case n == 0:
		fmt.Fprintln(stderr, "set: записи уже в этом состоянии — ничего не изменилось")
		return 1
	default:
		fmt.Fprintf(stdout, "%d entry(ies) updated\n", n)
		return 0
	}
}

func isFlagSet(fs *flag.FlagSet, name string) bool {
	seen := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			seen = true
		}
	})
	return seen
}

func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseIDs(s string) ([]int, error) {
	var out []int
	for _, p := range splitList(s) {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, fmt.Errorf("%q is not an entry id", p)
		}
		out = append(out, n)
	}
	return out, nil
}
