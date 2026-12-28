package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/llm"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/benchmark"
	"github.com/daniil/kb-engine/internal/usecase/chat"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const comparisonArchive = "archive"

type comparisonDesk struct {
	mu          sync.Mutex
	preview     comparisonPreview
	id          string
	cancel      context.CancelFunc
	lastErrorID string
	lastError   string
	revision    uint64
}

type comparisonSelection struct {
	DatasetID    string   `json:"datasetId"`
	Version      int      `json:"version"`
	ModelIDs     []string `json:"modelIds"`
	RequestLimit int      `json:"requestLimit"`
	Budget       string   `json:"budget"`
	Stream       bool     `json:"stream"`
	Replay       bool     `json:"replay"`
}

type comparisonPreview struct {
	Token     string           `json:"token"`
	Config    benchmark.Config `json:"config"`
	Requests  int              `json:"requests"`
	Bytes     int              `json:"bytes"`
	UpperPico *int64           `json:"upperPico,omitempty"`
	Note      string           `json:"note,omitempty"`
	expires   time.Time
}

type comparisonRunSummary struct {
	ID      string    `json:"id"`
	State   string    `json:"state"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
}

type comparisonHome struct {
	Datasets     []benchmark.Dataset    `json:"datasets"`
	Runs         []comparisonRunSummary `json:"runs"`
	Models       []benchmark.Model      `json:"models"`
	ReplayModels []benchmark.Model      `json:"replayModels"`
	Archive      string                 `json:"archive"`
	System       string                 `json:"system"`
}

type comparisonRunView struct {
	Run        benchmark.Run    `json:"run"`
	Report     benchmark.Report `json:"report"`
	Active     bool             `json:"active"`
	Error      string           `json:"error,omitempty"`
	References map[int]string   `json:"references"`
}

func comparisonStore(settings *folderSettings) benchmark.Store {
	return benchmark.Store{Dir: filepath.Join(comparisonPath(settings), "runs")}
}

// BenchmarkHome opens saved reports and the local model catalogue without sending prompts.
func (a *App) BenchmarkHome() (comparisonHome, error) {
	datasets, err := comparisonDatasets(a.settings)
	if err != nil {
		return comparisonHome{}, err
	}
	runs, err := comparisonStore(a.settings).List()
	if err != nil {
		return comparisonHome{}, err
	}
	h := comparisonHome{Datasets: datasets, Runs: []comparisonRunSummary{}, Models: a.comparisonModels(),
		Archive: comparisonArchive, System: benchmark.SystemPrompt}
	archive, err := benchmark.Archive()
	if err != nil {
		return comparisonHome{}, err
	}
	h.ReplayModels = archive.Config.Models
	for _, run := range runs {
		h.Runs = append(h.Runs, comparisonRunSummary{ID: run.ID, State: run.State, Name: run.Config.Dataset.Name, Created: run.Created})
	}
	return h, nil
}

func (a *App) comparisonModels() []benchmark.Model {
	d := a.chat
	if d == nil {
		return []benchmark.Model{}
	}
	f := d.settings
	f.mu.Lock()
	c := f.cfg.Chat.WithDefaults()
	cfg := f.cfg
	f.mu.Unlock()
	ids := map[string]string{c.Model: c.Model}
	if routingGateway(c.URL) {
		saved, _ := gatewayPriceCache(d.dir).CachedCatalog()
		for id, name := range saved.Names {
			ids[id] = name
		}
	}
	endpoint := pickerEndpoint(f.path, c.URL)
	for _, id := range cfg.ChatPicker.Favorites[endpoint] {
		if _, ok := ids[id]; !ok {
			ids[id] = id
		}
	}
	models := make([]benchmark.Model, 0, len(ids))
	for id, name := range ids {
		cfgModel := c
		cfgModel.Model = id
		models = append(models, comparisonModel(cfg, f.path, cfgModel, name))
	}
	slices.SortFunc(models, func(a, b benchmark.Model) int { return strings.Compare(a.ID, b.ID) })
	return models
}

func comparisonModel(cfg desktopconfig.Config, path string, c desktopconfig.Chat, name string) benchmark.Model {
	endpoint := pickerEndpoint(path, c.URL)
	p := cfg.ChatProviders[endpoint][c.Model]
	m := benchmark.Model{ID: c.Model, Model: c.Model, Name: name, Connection: chatConnection(c.URL),
		Provider: p.Provider, Routing: p.Mode, Reasoning: cfg.ChatReasoning[endpoint][c.Model], MaxTokens: 1024}
	if m.Name == "" {
		m.Name = m.ID
	}
	if cfg.ChatKeyPending {
		m.Unavailable = "Нужно заново сохранить ключ модели."
	}
	return m
}

func (a *App) comparisonConnection(pin bool) (desktopconfig.Config, string, string, error) {
	d := a.chat
	if d == nil {
		return desktopconfig.Config{}, "", "", errors.New("подключение модели недоступно")
	}
	f := d.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.cfg.Chat.WithDefaults()
	key, err := f.chatKeyForLocked(c.URL)
	key, err = modelKeyResult(c, key, err)
	if err != nil {
		return desktopconfig.Config{}, "", "", err
	}
	if pin && f.cfg.ChatPicker.Revision == "" {
		next := f.cfg
		next.ChatPicker.Revision = rand.Text()
		if err := f.saveConfigLocked(next); err != nil {
			return desktopconfig.Config{}, "", "", err
		}
	}
	return f.cfg, d.pickerScopeLocked(), key, nil
}

// BenchmarkPrepare validates the selection before any questions can be submitted.
func (a *App) BenchmarkPrepare(s comparisonSelection) (comparisonPreview, error) {
	b := &a.comparison
	b.mu.Lock()
	b.revision++
	revision := b.revision
	b.preview = comparisonPreview{}
	b.mu.Unlock()
	ds, err := comparisonDataset(a.settings, s.DatasetID, s.Version)
	if err != nil {
		return comparisonPreview{}, err
	}
	if len(s.ModelIDs) < 2 || len(s.ModelIDs) > 5 {
		return comparisonPreview{}, errors.New("выберите от двух до пяти разных моделей")
	}
	if s.RequestLimit < 1 || s.RequestLimit > min(len(ds.Tasks)*len(s.ModelIDs), 1000) {
		return comparisonPreview{}, errors.New("лимит вызовов должен быть от 1 до 1000 и не превышать число выбранных пар")
	}
	budget, err := comparisonBudget(s.Budget)
	if err != nil {
		return comparisonPreview{}, err
	}
	models, scope, err := a.comparisonPlanModels(s, ds, budget)
	if err != nil {
		return comparisonPreview{}, err
	}
	requestBytes := 0
	for step := range s.RequestLimit {
		requestBytes += len(ds.Tasks[step/len(models)].Prompt) + len(benchmark.SystemPrompt)
	}
	v := comparisonPreview{
		Config: benchmark.Config{Dataset: ds, Models: models, RequestLimit: s.RequestLimit, BudgetPico: budget, Stream: s.Stream, Replay: s.Replay, Workers: 2, ConnectionScope: scope},
		Token:  rand.Text(), Requests: s.RequestLimit, Bytes: requestBytes, expires: time.Now().Add(5 * time.Minute),
	}
	v.UpperPico = comparisonUpper(models, len(ds.Tasks), s.RequestLimit)
	v.Note = comparisonModeNote(v.Config)
	b.mu.Lock()
	defer b.mu.Unlock()
	if revision != b.revision {
		return comparisonPreview{}, errors.New("выбор изменился, обновите предпросмотр")
	}
	b.preview = v
	// The renderer needs the actual prompts for confirmation, but never the scope token.
	v.Config.ConnectionScope = ""
	return v, nil
}

var errComparisonLiveCap = errors.New("шлюз не фиксирует цену запроса. Жесткий денежный лимит доступен при повторе архива")

func (a *App) comparisonPlanModels(s comparisonSelection, ds benchmark.Dataset, budget *int64) ([]benchmark.Model, string, error) {
	if s.Replay {
		if s.Stream {
			return nil, "", errors.New("в архиве сохранены ответы без потока")
		}
		models, err := comparisonReplayModels(ds, s.ModelIDs)
		return models, "", err
	}
	if budget != nil {
		return nil, "", errComparisonLiveCap
	}
	cfg, scope, _, err := a.comparisonConnection(true)
	if err != nil {
		return nil, "", err
	}
	models, err := a.comparisonChooseModels(cfg, s.ModelIDs)
	return models, scope, err
}

func comparisonModeNote(c benchmark.Config) string {
	if c.Replay {
		return "Локальный повтор архива. Для проверки бюджета используются сохраненные цены. Новых списаний нет."
	}
	parts := []string{}
	if c.BudgetPico == nil {
		parts = append(parts, "Денежный лимит не задан.")
	}
	for _, m := range c.Models[1:] {
		if m.Reasoning != c.Models[0].Reasoning {
			parts = append(parts, "Глубина рассуждения у моделей различается. Итог сравнивает эти настройки.")
			break
		}
	}
	return strings.Join(parts, " ")
}

func comparisonBudget(raw string) (*int64, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	pico, err := domain.ParseDollars(raw)
	if err != nil {
		return nil, errors.New("укажите денежный лимит в долларах или оставьте поле пустым")
	}
	return new(pico), nil
}

func (a *App) comparisonChooseModels(cfg desktopconfig.Config, ids []string) ([]benchmark.Model, error) {
	c := cfg.Chat.WithDefaults()
	path := a.chat.settings.path
	choices := a.comparisonModels()
	models := make([]benchmark.Model, 0, len(ids))
	used := map[string]bool{}
	for _, id := range ids {
		i := slices.IndexFunc(choices, func(x benchmark.Model) bool { return x.ID == id })
		if used[id] || i < 0 {
			return nil, errors.New("выберите разные модели из каталога текущего подключения")
		}
		used[id] = true
		c.Model = id
		m := comparisonModel(cfg, path, c, choices[i].Name)
		if m.Unavailable != "" || (m.Routing != "" && !routingGateway(c.URL)) {
			return nil, errors.New("одна из моделей недоступна на сохраненном подключении")
		}
		if err := (llm.ProviderPolicy{Mode: m.Routing, Provider: m.Provider}).Check(); err != nil {
			return nil, errors.New("обновите настройку поставщика несовместимой модели")
		}
		if m.Reasoning != "" {
			options, err := a.chat.reasoningOptions(context.Background(), c)
			if err != nil || !slices.Contains(options, m.Reasoning) {
				return nil, errReasoningUnconfirmed
			}
		}
		models = append(models, m)
	}
	return models, nil
}

func comparisonUpper(models []benchmark.Model, tasks, limit int) *int64 {
	costs := make([]int64, 0, len(models))
	for _, m := range models {
		if m.UpperPico == nil {
			return nil
		}
		costs = append(costs, *m.UpperPico)
	}
	slices.Sort(costs)
	slices.Reverse(costs)
	var sum int64
	for _, upper := range costs {
		n := int64(min(tasks, limit))
		if n > 0 && upper > ((1<<63-1)-sum)/n {
			return nil
		}
		sum += upper * n
		limit -= int(n)
	}
	return &sum
}

// BenchmarkStart starts only the immutable selection the user just confirmed.
func (a *App) BenchmarkStart(token string) (string, error) {
	b := &a.comparison
	b.mu.Lock()
	defer b.mu.Unlock()
	v := b.preview
	if token == "" || token != v.Token || !time.Now().Before(v.expires) {
		return "", errors.New("сначала обновите предпросмотр запуска")
	}
	if b.id != "" {
		return "", errors.New("сравнение уже выполняется")
	}
	send, err := a.comparisonSender(v.Config)
	if err != nil {
		return "", err
	}
	run, err := comparisonStore(a.settings).Create(v.Config)
	if err != nil {
		return "", err
	}
	b.preview = comparisonPreview{}
	a.driveComparisonLocked(run.ID, send)
	return run.ID, nil
}

func (a *App) comparisonClient(cfg benchmark.Config) (llm.Client, error) {
	if cfg.BudgetPico != nil {
		return llm.Client{}, errComparisonLiveCap
	}
	current, scope, key, err := a.comparisonConnection(false)
	if err != nil {
		return llm.Client{}, err
	}
	if scope != cfg.ConnectionScope {
		return llm.Client{}, errors.New("подключение изменилось после подготовки прогона")
	}
	c := current.Chat.WithDefaults()
	for _, before := range cfg.Models {
		c.Model = before.Model
		now := comparisonModel(current, a.chat.settings.path, c, before.Name)
		if now.Provider != before.Provider || now.Routing != before.Routing || now.Reasoning != before.Reasoning {
			return llm.Client{}, errors.New("маршрут или режим модели изменился. Подготовьте новый прогон")
		}
	}
	_, latest, _, err := a.comparisonConnection(false)
	if err != nil || latest != scope {
		return llm.Client{}, errors.New("подключение изменилось перед запуском")
	}
	return llm.Client{BaseURL: strings.TrimRight(c.URL, "/"), Key: key}, nil
}

func (a *App) comparisonSender(cfg benchmark.Config) (benchmark.Transport, error) {
	if cfg.Replay {
		return comparisonReplayTransport(cfg.Dataset)
	}
	c, err := a.comparisonClient(cfg)
	if err != nil {
		return nil, err
	}
	return comparisonTransport(c), nil
}

func (a *App) driveComparisonLocked(id string, send benchmark.Transport) {
	b := &a.comparison
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancel(ctx)
	b.id, b.cancel = id, cancel
	b.lastErrorID, b.lastError = "", ""
	go func() {
		defer cancel()
		err := comparisonStore(a.settings).Drive(ctx, id, send)
		b.mu.Lock()
		b.id, b.cancel = "", nil
		if err != nil && !errors.Is(err, context.Canceled) {
			b.lastErrorID, b.lastError = id, "Прогон остановился. Проверьте состояние перед продолжением."
		}
		b.mu.Unlock()
		if err != nil && !errors.Is(err, context.Canceled) && a.ctx != nil {
			runtime.EventsEmit(a.ctx, "comparison:error", "Не удалось завершить запись прогона. Проверьте состояние перед продолжением.")
		}
	}()
}

// BenchmarkStop cancels the running comparison; the durable reservation survives cancellation.
func (a *App) BenchmarkStop(id string) error {
	b := &a.comparison
	b.mu.Lock()
	defer b.mu.Unlock()
	if id != b.id || b.cancel == nil {
		return errors.New("сравнение уже остановлено")
	}
	b.cancel()
	return nil
}

// BenchmarkResume explicitly continues only unsent pairs.
func (a *App) BenchmarkResume(id string) error {
	b := &a.comparison
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.id != "" {
		return errors.New("сравнение уже выполняется")
	}
	run, err := comparisonStore(a.settings).Load(id)
	if err != nil {
		return err
	}
	send, err := a.comparisonSender(run.Config)
	if err != nil {
		return err
	}
	a.driveComparisonLocked(id, send)
	return nil
}

func comparisonTransport(base llm.Client) benchmark.Transport {
	return func(parent context.Context, req benchmark.Request) (benchmark.Result, error) {
		c := base
		c.Model, c.MaxTokens, c.ReasoningEffort = req.Model.Model, req.Model.MaxTokens, req.Model.Reasoning
		c.ProviderPolicy = llm.ProviderPolicy{Mode: req.Model.Routing, Provider: req.Model.Provider}
		ctx, cancel := context.WithTimeout(parent, askTimeout)
		defer cancel()
		msg := []chat.ModelMessage{{Role: chat.RoleSystem, Content: req.System}, {Role: chat.RoleUser, Content: req.Prompt}}
		measurement, err := c.Compare(ctx, msg, req.Stream)
		reply := measurement.Reply
		row := benchmark.Result{Answer: reply.Content, Finish: reply.Finish, ResponseModel: reply.Usage.Details.ResponseModel,
			Provider: reply.Usage.Details.Provider, StatusCode: measurement.Code, TotalMS: new(measurement.Total.Milliseconds()), CostPico: reply.Usage.CostPico}
		row.Halt = errors.Is(err, llm.ErrProviderRoute)
		if measurement.First != nil {
			row.FirstMS = new(measurement.First.Milliseconds())
		}
		if reply.Usage.Counted {
			row.Input, row.Output = new(reply.Usage.In), new(reply.Usage.Out)
		}
		if err != nil {
			row.Reason = comparisonFailure(measurement.Code, err)
		}
		return row, err
	}
}

func comparisonFailure(code int, err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "отмена во время запроса"
	case errors.Is(err, context.DeadlineExceeded):
		return "истекло время ожидания ответа"
	case code == http.StatusUnauthorized:
		return "сервер не принял ключ"
	case code == http.StatusForbidden:
		return modelForbidden
	case code == http.StatusTooManyRequests:
		return "сервер ограничил частоту запросов"
	case code != 0 && code != http.StatusOK:
		return "HTTP " + strconv.Itoa(code)
	case errors.Is(err, llm.ErrBadReply):
		return "пустой или неполный ответ"
	default:
		return cmp.Or(networkNote(err), "ответ не получен полностью")
	}
}

func (a *App) comparisonRun(id string) (benchmark.Run, error) {
	if id == comparisonArchive {
		return benchmark.Archive()
	}
	return comparisonStore(a.settings).Load(id)
}

// BenchmarkRun reports a locally stored result for the selected grouping.
func (a *App) BenchmarkRun(id string, filter benchmark.Filter) (comparisonRunView, error) {
	run, err := a.comparisonRun(id)
	if err != nil {
		return comparisonRunView{}, err
	}
	a.comparison.mu.Lock()
	active := a.comparison.id == id
	var failure string
	if a.comparison.lastErrorID == id {
		failure = a.comparison.lastError
	}
	a.comparison.mu.Unlock()
	run.Config.ConnectionScope = ""
	if !active && run.State == "running" {
		run.State = "paused"
		for i := range run.Results {
			if run.Results[i].State == benchmark.Reserved {
				run.Results[i].State = benchmark.Unknown
				run.Results[i].Reason = "исход запроса до перезапуска неизвестен"
			}
		}
	}
	refs := make(map[int]string, len(run.Config.Dataset.Tasks))
	for _, task := range run.Config.Dataset.Tasks {
		refs[task.ID] = string(task.Answer)
	}
	return comparisonRunView{Run: run, Report: benchmark.Evaluate(run, filter), Active: active, Error: failure, References: refs}, nil
}

// BenchmarkExport saves an explicitly selected local export.
func (a *App) BenchmarkExport(id string, filter benchmark.Filter, format string, includeText bool) (string, error) {
	run, err := a.comparisonRun(id)
	if err != nil {
		return "", err
	}
	raw, err := benchmark.Export(run, filter, format, includeText)
	if err != nil {
		return "", err
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title: "Сохранить сравнение моделей", DefaultFilename: "Сравнение DVK." + format,
	})
	if err != nil || path == "" {
		return "", err
	}
	return path, comparisonWrite(path, raw)
}
