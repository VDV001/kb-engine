// Command kb-desktop is the macOS window over kb-engine: поиск по базе знаний
// и по файлам на этой машине в одном окне.
//
// Окно — тонкая оболочка: интерфейс (frontend/, чистые HTML/CSS/JS, вшиты в
// бинарь) ходит только в HTTP API движка, который собирается тут же, в
// процессе, без открытых портов. Поэтому тот же интерфейс работает в браузере
// и против удаленного сервера.
package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/daniil/kb-engine/desktop/internal/ozonhandoff"
	"github.com/daniil/kb-engine/desktop/internal/setupready"
	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/extractcache"
	"github.com/daniil/kb-engine/internal/adapter/ghrelease"
	"github.com/daniil/kb-engine/internal/adapter/httpapi"
	"github.com/daniil/kb-engine/internal/adapter/marketledger"
	"github.com/daniil/kb-engine/internal/adapter/telegram"
	"github.com/daniil/kb-engine/internal/adapter/weblink"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend
var assets embed.FS

// appAssets — собранная витрина движка для модуля «Финансы» (#435, G4):
// `just desktop` копирует frontend/dist сюда; в git лежит только .keep.
//
//go:embed all:app-ui
var appAssets embed.FS

// version — тег сборки (git describe), ставится -ldflags "-X main.version=…";
// сборка без тега ("dev") обновления не ищет (#651).
var version = "dev"

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// browserAddr returns the address after -browser, or "" for the window. Only
// loopback is accepted: dev mode serves personal files without any auth.
func browserAddr(args []string) string {
	for i, a := range args {
		if a == "-browser" && i+1 < len(args) && strings.HasPrefix(args[i+1], "127.0.0.1:") {
			return args[i+1]
		}
	}
	return ""
}

// browserHandler serves the UI and the API for -browser — только этой машине,
// весь режим целиком: страница, перепривязавшая свой домен на 127.0.0.1 (DNS
// rebinding), не прочтет ни выдачу, ни записи, ни финансы.
func browserHandler(api http.Handler, ui fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.Handle("/", http.FileServerFS(ui))
	return httpapi.LocalHostOnly(mux)
}

func run() error {
	ozonLink, protocol := ozonhandoff.ParseLaunchArgs(os.Args[1:])
	if protocol && ozonLink == (ozonhandoff.Link{}) {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfgPath := desktopconfig.Path(home)
	if err := installNetworkRoutes(filepath.Join(filepath.Dir(cfgPath), networkRoutesFile)); err != nil {
		log.Printf("DVK: не удалось применить сетевые маршруты: %v", err)
	}
	if len(os.Args) == 2 && os.Args[1] == "--check-network" {
		return runNetworkProbe(context.Background(), os.Stdout, http.DefaultTransport)
	}
	cfg, firstRun, err := desktopconfig.LoadProfile(cfgPath, home)
	if err != nil {
		return err
	}
	// Текст PDF и картинок распознает kb-extract рядом с окном (kb.app/Contents/
	// MacOS); без него окно читает только то, что уже распознано.
	ext := extraction{cache: extractcache.Cache{Dir: desktopconfig.ExtractDir(cfgPath)}}
	if exe, err := os.Executable(); err == nil {
		if h, ok := extractcache.HelperNextTo(exe); ok {
			ext.helper = h
		}
	}
	api, idx, err := newAPI(cfg, desktopconfig.IndexPath(cfgPath), ext)
	if err != nil {
		return err
	}
	ui, err := fs.Sub(assets, "frontend")
	if err != nil {
		return err
	}
	appUI, err := fs.Sub(appAssets, "app-ui")
	if err != nil {
		return err
	}
	// Индекс собирается в фоне: окно открывается сразу и показывает экран
	// индексации, пока API отвечает 503. Закрытие окна отменяет обход: иначе он
	// дошел бы до конца, держа диск, уже после выхода из интерфейса.
	appContext, cancel := context.WithCancel(context.Background())
	defer cancel()
	opened, _ := desktopconfig.NormalizeRoots(cfg.FolderRoots(), home) // то же, что открыл newAPI
	settings := &folderSettings{path: cfgPath, home: home, cfg: cfg, applied: opened,
		apply: idx.applySources, countFiles: idx.files.CountByRoot, countCatalog: idx.catalog.count,
		tokens: newCachedTokens(keychainTokens()), probe: probeServer, find: findServer,
		countMatches: idx.files.CountMatches, indexing: func() bool { return idx.Status().Building }}
	settings.mountShare = mountShareCmd
	idx.reconcile = settings.reconcile // до start: горутина таймера читает поле
	settings.publish()                 // снимок для поиска: дальше он читается без f.mu
	settings.setOpen(opened)
	api = settings.searchRoute(api) // общая выдача источников — и в окне, и в -browser
	idx.start(appContext)

	// Режим разработки: тот же интерфейс и API в браузере, без окна. Интерфейс
	// правится без пересборки .app, и его можно проверить Playwright'ом.
	if addr := browserAddr(os.Args[1:]); addr != "" {
		log.Printf("kb: dev UI on http://%s", addr)
		srv := &http.Server{Addr: addr, Handler: browserHandler(api, ui), ReadHeaderTimeout: 10 * time.Second}
		return srv.ListenAndServe()
	}

	settings.localFinances = &localFinanceHost{home: home}
	defer settings.localFinances.stop()
	app := newApp(idx.files, settings, idx)
	app.firstLaunch = firstRun && !protocol
	app.ozonPreview.OfferLink(ozonLink)
	app.ozonTelegram = &ozonTelegramDesk{settings: settings, send: (telegram.Client{}).SendMessage,
		sendWithLink: (telegram.Client{}).SendMessageWithLink,
		evaluate:     app.ozonAttentionAt, now: time.Now, problems: func() problemsView { return app.Problems(true) }}
	app.update = newUpdateDesk(version, ghrelease.Client{Base: ghrelease.Releases, HTTP: &http.Client{Timeout: 5 * time.Minute}},
		releasePublicKey(), goruntime.GOOS+"-"+goruntime.GOARCH, applyBuild(app, home))
	app.update.dir = filepath.Dir(cfgPath) // метка «окно обновилось» рядом с настройками
	browserHost := newBrowserHost(settings.home)
	app.browser = newBrowserDesk(settings, browserHost)
	app.chat = newChatDesk(settings, filepath.Join(filepath.Dir(cfgPath), "chats"))
	app.chat.useSources(idx.files)
	app.google = newGoogleDesk(settings)
	settings.drive = app.google.Search
	app.chat.useAttachments(idx.files, ext, weblink.Client{}, app.google)
	app.listen = &dictation{emit: func(listenEvent) {}}
	cloud := cloudSpeech{base: gatewayAudio, client: &http.Client{Timeout: 60 * time.Second}, key: app.chat.gatewayKey, calls: app.chat.calls}
	settings.speechCalls = app.chat.calls
	app.voice = &speaker{synth: func(voice, text string) ([]byte, error) {
		return cloud.synth(voice, text, speechLang(text, app.chat.config().Accent))
	}}
	app.access = newAccessDesk(home, nil)
	app.storage = newStorageDesk(filepath.Dir(cfgPath), browserProfileDir())
	app.versions = newVersionsDesk(idx.latestSource, filepath.Join(filepath.Dir(cfgPath), "version-marks.json"))
	app.chat.versions = app.versions // чат видит те же версии, что вкладка «Артефакты»
	app.memory = newMemoryDesk(home)
	if exe, err := os.Executable(); err == nil {
		app.listen.bin = listenNextTo(exe)
		app.access.auth = authNextTo(exe)
		app.memory.auth = app.access.auth
	}
	marketReport := http.NewServeMux()
	app.marketLedger = marketledger.NewDesktopDesk(
		filepath.Join(filepath.Dir(cfgPath), "market-ledger.json"),
		filepath.Join(filepath.Dir(cfgPath), "market-ledger-demo.json"),
	)
	marketReport.Handle("/market-report/", http.StripPrefix("/market-report", app.marketLedger.Handler()))
	marketReport.Handle("/", withBrowserProxy(withAppProxy(api, newAppProxy(settings.appUpstream, builtAppUI(appUI), nil)), newBrowserProxy(settings.browserUpstream)))
	return wails.Run(&options.App{
		Title:     "DVK Desktop",
		Width:     1180,
		Height:    760,
		MinWidth:  760,
		MinHeight: 480,
		// Фон окна совпадает с фоном страницы, чтобы при открытии не мелькал
		// белый прямоугольник до первой отрисовки.
		BackgroundColour: &options.RGBA{R: 17, G: 19, B: 24, A: 255},
		AssetServer: &assetserver.Options{
			Assets: ui,
			// Все, чего нет среди файлов интерфейса: /api/* окна и /app/* модуля
			// «Финансы» (прокси на kb-сервер с токеном — только здесь, не в -browser).
			Handler: marketReport,
		},
		OnStartup: func(ctx context.Context) {
			app.startup(ctx, appContext)
			go app.ozonTelegram.run(appContext, time.Tick(ozonTelegramDailyTick))
			installMenuBar(tray{win: wailsWindow{ctx: ctx}, ctx: ctx})
		},
		// Красная кнопка прячет окно: вернуть его — ⌥Space, значок в Dock или в
		// меню-баре (menubar_darwin.m), выход — ⌘Q или из меню значка. На Windows
		// так же: ✕ прячет в трей, Ctrl+Alt+Space и значок возвращают (menubar_windows.go).
		HideWindowOnClose:  true,
		SingleInstanceLock: singleInstance(&app.ozonPreview),
		OnDomReady: func(ctx context.Context) {
			if ctx.Err() == nil {
				setupready.Signal()
			}
			app.ozonPreview.Ready(func() {
				if ctx.Err() != nil {
					return
				}
				if runtime.WindowIsMinimised(ctx) {
					runtime.WindowUnminimise(ctx)
				}
				wailsWindow{ctx: ctx}.Show()
				runtime.EventsEmit(ctx, "ozon:handoff")
				runtime.EventsEmit(ctx, "ozon-analog:preview")
			})
		},
		// Windows: без системного заголовка, «— ▢ ✕» рисует шапка окна
		// (решение владельца 15.11: на Windows окно выглядит как на Маке).
		Frameless: goruntime.GOOS == "windows",
		// Меню WebKit по правому клику — только в сборке just desktop-inspect
		// (inspector_devtools.go): Wails показывает его над полем ввода и
		// выделением, в нем Inspect Element. Без меню тег devtools недоступен.
		EnableDefaultContextMenu: inspectable,
		OnShutdown: func(context.Context) {
			cancel()
			app.filePreviews.close()
			_ = browserHost.Stop() // сервер, запущенный кнопкой, не переживает окно
			settings.localFinances.stop()
			removeMenuBar()
		},
		Bind: []any{app},
		Windows: &windows.Options{
			Theme:            windows.SystemDefault,
			BackdropType:     windows.None, // фон страницы, без Mica: на Маке стекла тоже нет
			DisablePinchZoom: true,
		},
		Mac: &mac.Options{
			TitleBar:   mac.TitleBarHiddenInset(),
			Appearance: mac.NSAppearanceNameDarkAqua,
			OnUrlOpen: func(link string) {
				app.ozonPreview.OfferLink(ozonhandoff.ParseLink(link))
			},
			About: &mac.AboutInfo{
				Title:   "DVK Desktop",
				Message: fmt.Sprintf("Поиск по базе знаний и файлам.\nКонфиг: %s", cfgPath),
			},
		},
	})
}
