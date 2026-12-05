package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/extractcache"
	"github.com/daniil/kb-engine/internal/adapter/fileindexgob"
	"github.com/daniil/kb-engine/internal/adapter/localfiles"
	"github.com/daniil/kb-engine/internal/adapter/pdfread"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/filesearch"
)

const (
	// configPollEvery — как часто фоновый индекс догоняет настройки.
	// Разрешения проверяются отдельно при каждом запросе.
	configPollEvery = 30 * time.Second
	// filesRebuildEvery — как часто индекс догоняет диск. Сборка
	// инкрементальная: неизмененные файлы берутся из прошлого индекса без
	// чтения (замер #374: 1,3 с на 40 тыс. файлов).
	filesRebuildEvery = 10 * time.Minute
	// filesIdleAfter — сколько индекс живет после последнего search_files.
	// Дольше простоявшая сессия его отпускает, следующий поиск строит
	// свежий индекс из заново проверенных папок.
	filesIdleAfter = 15 * time.Minute
	// searchWaitMax — сколько первый search_files ждет сборки. Дальше агент
	// получает «еще собирается», а сборка идет своим чередом.
	searchWaitMax = 10 * time.Second
)

// fileIndex keeps the file search in step with the kb-desktop window: the
// folders come from its config.json, re-read whenever the window saves it.
//
// Индекс держится только пока сессия ищет: собирается по первому
// search_files и выгружается после filesIdleAfter без поиска. Из шести
// открытых сессий ищет обычно одна, а держала индекс каждая (~100 МБ, замер
// 03.11). read_file индекса не требует: он читает через источник.
//
// Поля без atomic и svc трогает только одна горутина (run); svc сам безопасен
// для поиска во время пересборки.
//
// ponytail: сессии, которые ищут одновременно, держат каждая свой индекс.
// Потолок: несколько активных сессий на ~/git (~1 ГБ индекса каждая). Путь:
// индекс держит один процесс (окно или serve), а MCP ходит к нему по /api/files/*.
type fileIndex struct {
	svc      *filesearch.Service
	cfgPath  string
	home     string
	stderr   io.Writer
	scope    *fileScope         // область открытого источника индекса
	src      *localfiles.Source // открытые корни текущего индекса
	builtAt  time.Time          // нулевой — индекса в памяти нет
	failedAt time.Time          // последняя упавшая сборка: повтор не чаще опроса

	vmu    sync.Mutex         // источник версий документов (versionsSource)
	vsrc   *localfiles.Source // открыт для области vscope
	vscope *fileScope
	vlast  time.Time // последний вызов версий: по нему источник отпускается при простое

	indexed atomic.Pointer[fileScope] // область опубликованного снимка статистики
	lastUse atomic.Int64              // UnixNano последнего search_files, 0 — не искали
	loaded  atomic.Bool               // индекс в памяти: поиску не нужно будить run
	wake    chan chan struct{}        // поиск просит собрать индекс и ждет закрытия канала
	stopped chan struct{}             // закрыт, когда run вышел: будить больше некого
}

// newFileIndex opens the folders named in the window's config. Индекс здесь не
// собирается: его соберет первый search_files.
func newFileIndex(cfgPath, home string, stderr io.Writer) (*fileIndex, error) {
	x := &fileIndex{cfgPath: expandHome(cfgPath, home), home: home, stderr: stderr,
		// Запрос ложится в буфер, даже если run занят сборкой: иначе поиск,
		// не дождавшийся приема, терял бы его до следующего опроса (ревью #377).
		wake: make(chan chan struct{}, 1), stopped: make(chan struct{})}
	scope, err := x.currentScope()
	if err != nil {
		return nil, err
	}
	src, err := x.openIndexScope(scope)
	if err != nil {
		return nil, err
	}
	x.src, x.scope = src, scope
	x.svc = filesearch.NewService(src, fileindexgob.Option(desktopconfig.IndexPath(x.cfgPath)))
	return x, nil
}

// versionsCloseAfter — через сколько закрывается замененный источник версий:
// вызов, который уже получил его, успевает закончиться.
//
// ponytail: срок, а не счетчик ссылок. Потолок: вызов дольше минуты (обход
// огромных папок) получит закрытый источник. Путь: счетчик ссылок в Desk.
const versionsCloseAfter = time.Minute

// dropIdleVersions lets the versions source go after filesIdleAfter without
// calls: простаивающий MCP не держит открытые папки; следующий вызов откроет их заново.
func (x *fileIndex) dropIdleVersions(now time.Time) {
	x.vmu.Lock()
	defer x.vmu.Unlock()
	if x.vsrc != nil && now.Sub(x.vlast) >= filesIdleAfter {
		x.closeLater(x.vsrc)
		x.vsrc, x.vscope = nil, nil
	}
}

// closeLater closes a replaced source after versionsCloseAfter.
func (x *fileIndex) closeLater(src *localfiles.Source) {
	time.AfterFunc(versionsCloseAfter, func() { _ = src.Close() })
}

// versionsSource opens the folders of the window's config for the versions of
// documents: свой источник, а не x.src, который трогает только run. Он держится,
// пока конфиг не изменился и пока его зовут; смена папок в окне подхватывается
// без перезапуска.
func (x *fileIndex) versionsSource() *localfiles.Source {
	x.vmu.Lock()
	defer x.vmu.Unlock()
	x.vlast = time.Now()
	scope, err := x.currentScope()
	if err != nil {
		x.setVersionsSource(nil, nil)
		return nil
	}
	if scope.sameAccess(x.vscope) {
		return x.vsrc
	}
	src, err := x.openScope(scope)
	if err != nil {
		x.setVersionsSource(nil, nil)
		return nil
	}
	x.setVersionsSource(src, scope)
	return src
}

// setVersionsSource retires the old handle without closing it under a caller.
func (x *fileIndex) setVersionsSource(src *localfiles.Source, scope *fileScope) {
	if x.vsrc != nil {
		x.closeLater(x.vsrc)
	}
	x.vsrc, x.vscope = src, scope
}

type fileScope struct {
	cfg        desktopconfig.Config
	roots      []string
	identities []os.FileInfo
	skipped    []string
}

func (scope *fileScope) sameAccess(other *fileScope) bool {
	if scope == nil || other == nil || !slices.Equal(scope.roots, other.roots) ||
		!slices.Equal(scope.cfg.Exclude, other.cfg.Exclude) ||
		!slices.Equal(scope.cfg.DeniedPDFSources, other.cfg.DeniedPDFSources) ||
		!slices.Equal(scope.cfg.Sources, other.cfg.Sources) {
		return false
	}
	return slices.EqualFunc(scope.identities, other.identities, os.SameFile)
}

func (x *fileIndex) currentScope() (*fileScope, error) {
	cfg, err := desktopconfig.Read(x.cfgPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("конфига %s нет: папки для поиска выбираются в окне kb-desktop, запустите его один раз", x.cfgPath)
	}
	if err != nil {
		return nil, err
	}
	return x.normalizedScope(cfg)
}

func (x *fileIndex) normalizedScope(cfg desktopconfig.Config) (*fileScope, error) {
	roots, skipped := desktopconfig.NormalizeRoots(cfg.FolderRoots(), x.home)
	if len(roots) == 0 {
		return nil, fmt.Errorf("в %s нет ни одной доступной папки для поиска", x.cfgPath)
	}
	identities := make([]os.FileInfo, 0, len(roots))
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil {
			return nil, err
		}
		identities = append(identities, info)
	}
	return &fileScope{cfg: cfg.WithSources(), roots: roots, identities: identities, skipped: skipped}, nil
}

func (x *fileIndex) openScope(scope *fileScope) (*localfiles.Source, error) {
	// Текст PDF и картинок распознает окно; MCP только читает его кеш.
	source, err := localfiles.New(scope.roots, scope.cfg.Exclude,
		localfiles.WithVerifiedExtracted(extractcache.Cache{Dir: desktopconfig.ExtractDir(x.cfgPath)}),
		localfiles.WithWalkAccess(func(path string) bool {
			return len(scope.cfg.DeniedPDFSources) == 0 || !pdfread.IsPDF(path) ||
				scope.cfg.PDFCapabilityAccessForFile(path, x.home).Status == domain.CapabilityAvailable
		}))
	if err != nil {
		return nil, err
	}
	if !source.MatchesRoots(scope.identities) {
		_ = source.Close()
		return nil, filesearch.ErrNotAllowed
	}
	return source, nil
}

func (x *fileIndex) openIndexScope(scope *fileScope) (*localfiles.Source, error) {
	for _, skipped := range scope.skipped {
		fmt.Fprintf(x.stderr, "kbengine-mcp: папка пропущена: %s\n", skipped)
	}
	return x.openScope(scope)
}

// openCurrentScope is the authorization snapshot for one request.
func (x *fileIndex) openCurrentScope() (*fileScope, *localfiles.Source, error) {
	scope, err := x.currentScope()
	if err != nil {
		return nil, nil, filesearch.ErrNotAllowed
	}
	src, err := x.openScope(scope)
	if err != nil {
		return nil, nil, filesearch.ErrNotAllowed
	}
	return scope, src, nil
}

// run polls the config, builds the index when a search asks for it, rebuilds
// on schedule while searches go on and drops it when they stop, until ctx ends.
func (x *fileIndex) run(ctx context.Context) {
	defer close(x.stopped)
	t := time.NewTicker(configPollEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			x.refresh(ctx, now)
		case done := <-x.wake:
			x.refresh(ctx, time.Now())
			close(done)
		}
	}
}

// refresh switches to the folders of a config the window has saved since,
// otherwise rebuilds when the index is due or the last build failed. Сессия,
// которая давно не искала, индекс отпускает.
func (x *fileIndex) refresh(ctx context.Context, now time.Time) {
	x.dropIdleVersions(now)
	scope, err := x.currentScope()
	if err != nil {
		x.revokeIndex()
		return
	}
	if !scope.sameAccess(x.scope) {
		if x.inUse(now) {
			x.reopen(ctx, now, scope)
		} else {
			x.swapIdle(scope)
		}
		return
	}
	if !x.inUse(now) {
		if !x.builtAt.IsZero() {
			x.svc.Reset(x.src)
			x.dropped()
			fmt.Fprintf(x.stderr, "kbengine-mcp: индекс файлов выгружен: поиска не было %s\n", filesIdleAfter)
		}
		return
	}
	if !x.builtAt.IsZero() && now.Sub(x.builtAt) < filesRebuildEvery {
		return
	}
	if !x.failedAt.IsZero() && now.Sub(x.failedAt) < configPollEvery {
		return
	}
	start := time.Now()
	st, err := x.buildCurrent(ctx)
	if !x.report(st, err, start) {
		x.failedAt = now
		return
	}
	x.builtAt, x.failedAt = now, time.Time{}
	x.indexed.Store(scope)
	x.loaded.Store(true)
}

func (x *fileIndex) buildCurrent(ctx context.Context) (filesearch.Stats, error) {
	if x.indexed.Load() != nil {
		return x.svc.Build(ctx)
	}
	// The desktop's shared snapshot records names and mtimes, not root IDs.
	// A cold build must not reuse postings from an unverified directory.
	return x.svc.ReplaceFresh(ctx, x.src)
}

func (x *fileIndex) scopeIsCurrent(scope *fileScope) bool {
	now, err := x.currentScope()
	return err == nil && scope.sameAccess(now)
}

// touch marks a search at now: the index stays for filesIdleAfter after it.
func (x *fileIndex) touch(now time.Time) { x.lastUse.Store(now.UnixNano()) }

func (x *fileIndex) inUse(now time.Time) bool {
	last := x.lastUse.Load()
	return last != 0 && now.Sub(time.Unix(0, last)) < filesIdleAfter
}

// swapIdle switches a session that is not searching to the folders of the
// changed config without building: read_file follows the window at once.
func (x *fileIndex) swapIdle(scope *fileScope) {
	src, err := x.openIndexScope(scope)
	if err != nil {
		fmt.Fprintf(x.stderr, "kbengine-mcp: конфиг окна изменился, но не применен: %v\n", err)
		return
	}
	old := x.src
	x.indexed.Store(nil)
	x.svc.Reset(src)
	x.src, x.scope = src, scope
	if !x.builtAt.IsZero() {
		x.dropped()
	}
	if old != nil {
		x.closeLater(old)
	}
}

// dropped records that the index left memory and hands the memory back to the
// system: без FreeOSMemory Go вернет ее не сразу, и процесс весил бы как с индексом.
func (x *fileIndex) dropped() {
	x.builtAt = time.Time{}
	x.indexed.Store(nil)
	x.loaded.Store(false)
	debug.FreeOSMemory()
}

func (x *fileIndex) revokeIndex() {
	if x.src == nil {
		return
	}
	old := x.src
	x.indexed.Store(nil)
	x.svc.Reset(nil)
	x.src, x.scope = nil, nil
	x.dropped()
	x.closeLater(old)
}

// Search answers search_files. Первый поиск сессии будит run и ждет сборки
// не дольше searchWaitMax; дальше отвечает уже собранный индекс.
func (x *fileIndex) Search(query string, limit int) ([]filesearch.Hit, error) {
	x.touch(time.Now())
	scope, err := x.currentScope()
	if err != nil {
		return nil, filesearch.ErrNotAllowed
	}
	indexed := x.indexed.Load()
	if !x.loaded.Load() || indexed == nil {
		x.awaitBuild()
		indexed = x.indexed.Load()
	}
	if !scope.sameAccess(indexed) {
		// The old corpus also determines rank and counts. Even the metadata
		// of retained hits is unsafe until the new scope has its own index.
		select {
		case x.wake <- make(chan struct{}):
		default:
		}
		return nil, filesearch.ErrNotBuilt
	}
	hits, err := x.svc.Search(query, limit)
	if !x.scopeIsCurrent(scope) {
		return nil, filesearch.ErrNotAllowed
	}
	if indexed != x.indexed.Load() {
		return nil, filesearch.ErrNotBuilt
	}
	return hits, err
}

// awaitBuild asks run for a build and waits for it, at most searchWaitMax and
// not at all once run has stopped.
func (x *fileIndex) awaitBuild() {
	// Сначала stopped: в select с буферизованным wake обе ветви готовы разом,
	// и Go выбрал бы случайную (мутация ловилась в 4 прогонах из 6).
	select {
	case <-x.stopped:
		return
	default:
	}
	done := make(chan struct{})
	timer := time.NewTimer(searchWaitMax)
	defer timer.Stop()
	select {
	case x.wake <- done:
	case <-x.stopped:
		return
	case <-timer.C:
		return
	}
	select {
	case <-done:
	case <-x.stopped:
	case <-timer.C:
	}
}

// Read answers read_file through the current source; индекс для этого не нужен.
func (x *fileIndex) Read(path string) (string, error) {
	scope, src, err := x.openCurrentScope()
	if err != nil {
		return "", err
	}
	defer func() { _ = src.Close() }()
	if pdfread.IsPDF(path) {
		if err := x.pdfAccess(scope.cfg, src, path); err != nil {
			return "", err
		}
	}
	text, err := src.ReadText(path)
	if !x.scopeIsCurrent(scope) {
		return "", filesearch.ErrNotAllowed
	}
	return text, err
}

// Stats returns counts only while the index describes the authorized folders.
func (x *fileIndex) Stats() filesearch.Stats {
	indexed := x.indexed.Load()
	scope, err := x.currentScope()
	if err != nil || !scope.sameAccess(indexed) {
		return filesearch.Stats{}
	}
	stats := x.svc.Stats()
	if indexed != x.indexed.Load() || !x.scopeIsCurrent(scope) {
		return filesearch.Stats{}
	}
	return stats
}

// reopen replaces the index after a verified folder or permission change.
func (x *fileIndex) reopen(ctx context.Context, now time.Time, scope *fileScope) {
	src, err := x.openIndexScope(scope)
	if err != nil {
		fmt.Fprintf(x.stderr, "kbengine-mcp: конфиг окна изменился, но не применен: %v\n", err)
		return
	}
	indexed := x.indexed.Swap(nil)
	start := time.Now()
	st, err := x.svc.ReplaceFresh(ctx, src)
	if !x.report(st, err, start) {
		x.indexed.Store(indexed)
		_ = src.Close()
		return
	}
	old := x.src
	x.src, x.scope, x.builtAt = src, scope, now
	x.indexed.Store(scope)
	x.loaded.Store(true)
	if old != nil {
		x.closeLater(old)
	}
}

// report prints what a build did and tells whether the index was swapped in.
func (x *fileIndex) report(st filesearch.Stats, err error, start time.Time) bool {
	if st.Warning != "" {
		fmt.Fprintf(x.stderr, "kbengine-mcp: %s\n", st.Warning)
	}
	if err != nil && !errors.Is(err, filesearch.ErrSaveFailed) {
		fmt.Fprintf(x.stderr, "kbengine-mcp: индекс файлов: %v\n", err)
		return false
	}
	if err != nil {
		fmt.Fprintf(x.stderr, "kbengine-mcp: %v\n", err) // индекс подменен, не записан только снимок
	}
	fmt.Fprintf(x.stderr, "kbengine-mcp: файлов в индексе %d (не прочитано %d, из снимка %d) за %s\n",
		st.Indexed, st.Skipped, st.Reused, time.Since(start).Round(time.Millisecond))
	return true
}

// expandHome раскрывает «~/» в пути: args MCP-конфига приходят из JSON, и shell
// их не раскрывает.
func expandHome(path, home string) string {
	if home != "" && (path == "~" || strings.HasPrefix(path, "~/")) {
		return filepath.Join(home, strings.TrimPrefix(path, "~"))
	}
	return path
}

func userHome() string {
	home, _ := os.UserHomeDir() // без домашней папки «~» просто не раскроется
	return home
}
