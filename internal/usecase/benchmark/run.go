package benchmark

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"
)

const (
	runRunning      = "running"
	runPaused       = "paused"
	maxRunCalls     = 1000
	maxRunWorkers   = 4
	maxStoredAnswer = 16 << 10
)

func validateRunConfig(cfg Config) error {
	n := len(cfg.Models)
	if n < 2 || n > 5 || len(cfg.Dataset.Tasks) == 0 || len(cfg.Dataset.Tasks) > math.MaxInt/n {
		return errors.New("требуются задания и модели для сравнения")
	}
	if cfg.RequestLimit < 1 || cfg.RequestLimit > min(len(cfg.Dataset.Tasks)*n, maxRunCalls) {
		return errors.New("лимит запросов вне диапазона числа пар")
	}
	if cfg.Workers < 1 || cfg.Workers > maxRunWorkers {
		return errors.New("число исполнителей должно быть от 1 до 4")
	}
	if cfg.BudgetPico != nil && *cfg.BudgetPico < 0 {
		return errors.New("бюджет должен быть неотрицательным")
	}
	return validateRunModels(cfg)
}

func validateRunModels(cfg Config) error {
	seen := make(map[string]bool, len(cfg.Models))
	for _, model := range cfg.Models {
		if strings.TrimSpace(model.ID) == "" || strings.TrimSpace(model.Model) == "" || seen[model.ID] {
			return errors.New("требуются уникальные идентификаторы моделей")
		}
		seen[model.ID] = true
		if model.Unavailable != "" {
			return fmt.Errorf("модель %s недоступна", model.ID)
		}
		if cfg.BudgetPico != nil && (model.UpperPico == nil || *model.UpperPico < 0) {
			return fmt.Errorf("для модели %s нет доступного маршрута с верхней границей расходов", model.ID)
		}
	}
	return nil
}

func validateRunPairs(run Run) error {
	n := len(run.Config.Models)
	if len(run.Results) != len(run.Config.Dataset.Tasks)*n {
		return errors.New("число сохраненных пар не соответствует конфигурации")
	}
	seen := make(map[int]bool, len(run.Config.Dataset.Tasks))
	for _, task := range run.Config.Dataset.Tasks {
		if seen[task.ID] {
			return errors.New("повторяющийся идентификатор задания")
		}
		seen[task.ID] = true
	}
	for i, row := range run.Results {
		if row.TaskID != run.Config.Dataset.Tasks[i/n].ID || row.ModelID != run.Config.Models[i%n].ID {
			return errors.New("сохраненная пара не соответствует конфигурации")
		}
		switch row.State {
		case Pending:
			if !row.Started.IsZero() {
				return errors.New("у ожидающей пары уже есть время отправки")
			}
		case Reserved, Completed, Failed, Unknown:
		default:
			return errors.New("неизвестное состояние сохраненной пары")
		}
	}
	return nil
}

// Drive acquires the whole-run lease without waiting for another drive to
// finish. Each snapshot is separately locked and is readable during requests.
func (s Store) Drive(ctx context.Context, id string, send Transport) error {
	path, err := runPath(id)
	if err != nil {
		return err
	}
	if send == nil {
		return errors.New("транспорт сравнения не задан")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	// WithRootContext tries the lock once even when its acquisition deadline
	// has elapsed. The drive itself uses the caller's context.
	try, cancel := context.WithDeadline(ctx, time.Now())
	defer cancel()
	return withRunLock(try, root, path+".drive", func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		run, err := resumeSnapshot(root, path, id)
		if err != nil {
			return err
		}
		run.State, run.Reason = runRunning, ""
		if err := saveRun(root, path, &run); err != nil {
			return fmt.Errorf("сохранение начала прогона: %w", err)
		}
		return drivePairs(ctx, root, path, &run, send)
	})
}

func resumeSnapshot(root *os.Root, path, id string) (Run, error) {
	run, err := readRun(root, path, id)
	if err != nil {
		return Run{}, err
	}
	if run.Archived {
		return Run{}, errors.New("архивный прогон доступен только для чтения")
	}
	if err := validateRunConfig(run.Config); err != nil {
		return Run{}, err
	}
	dataset, err := ValidateDataset(run.Config.Dataset)
	if err != nil || dataset.Hash != run.Config.Dataset.Hash {
		return Run{}, errors.New("сохраненная версия набора не прошла проверку")
	}
	if err := validateRunPairs(run); err != nil {
		return Run{}, err
	}
	for i := range run.Results {
		row := &run.Results[i]
		if row.State == Reserved {
			row.State, row.Reason = Unknown, "исход запроса до перезапуска неизвестен"
		}
	}
	return run, nil
}

type pairReply struct {
	index int
	row   Result
}

type coordinator struct {
	root         *os.Root
	path         string
	run          *Run
	next, active int
	writeErr     error
	reason       string
	providerHalt bool
}

func (c *coordinator) reserve(ctx context.Context, send Transport, replies chan<- pairReply) bool {
	i := rotatedPair(c.next, len(c.run.Config.Models))
	c.reason = reservationBlocked(*c.run, i)
	if c.reason != "" {
		return false
	}
	row := &c.run.Results[i]
	row.State, row.Started = Reserved, time.Now().UTC()
	if err := saveRun(c.root, c.path, c.run); err != nil {
		c.writeErr = fmt.Errorf("сохранение резерва: %w", err)
	}
	if c.writeErr != nil || ctx.Err() != nil {
		// The rename may already have succeeded. Keep the hold.
		row.State, row.Reason = Unknown, "отправка не подтверждена после резервирования"
		return false
	}
	c.active++
	go sendPair(ctx, send, i, *row, c.run.Config, replies)
	c.next = nextPendingPair(*c.run, c.next+1)
	return true
}

func (c *coordinator) receive(reply pairReply) {
	c.active--
	c.run.Results[reply.index] = reply.row
	switch {
	case reply.row.Halt:
		c.providerHalt = true
		c.reason = "маршрут не подтвержден, отправка остановлена"
	case c.overranReservation(reply):
		c.providerHalt = true
		c.reason = "ответ превысил денежный резерв"
	case reply.row.StatusCode == 401 || reply.row.StatusCode == 403 || reply.row.StatusCode == 429:
		c.providerHalt = true
		c.reason = "провайдер остановил прием запросов"
	}
	if err := saveRun(c.root, c.path, c.run); err != nil {
		c.writeErr = errors.Join(c.writeErr, fmt.Errorf("сохранение ответа: %w", err))
	}
}

func (c *coordinator) overranReservation(reply pairReply) bool {
	if c.run.Config.BudgetPico == nil || reply.row.CostPico == nil {
		return false
	}
	model := c.run.Config.Models[reply.index%len(c.run.Config.Models)]
	return *reply.row.CostPico > *model.UpperPico
}

func drivePairs(ctx context.Context, root *os.Root, path string, run *Run, send Transport) error {
	workers := min(run.Config.Workers, run.Config.RequestLimit)
	replies := make(chan pairReply, workers)
	c := coordinator{root: root, path: path, run: run, next: nextPendingPair(*run, 0)}

	// The coordinator is the sole writer. Workers own only their request and
	// reply, and every in-flight upper bound is visible to the next admission.
	for {
		for c.next < len(run.Results) && c.active < workers && !c.providerHalt && c.writeErr == nil && ctx.Err() == nil {
			if !c.reserve(ctx, send, replies) {
				// A cheaper reply can release enough money for this same pair.
				break
			}
		}

		if c.active == 0 {
			break
		}
		c.receive(<-replies)
	}

	return c.finish(ctx)
}

func (c *coordinator) finish(ctx context.Context) error {
	run := c.run
	run.State, run.Reason = Completed, ""
	switch {
	case c.writeErr != nil:
		run.State, run.Reason = runPaused, "ошибка записи состояния"
	case c.providerHalt:
		run.State, run.Reason = runPaused, c.reason
	case c.next < len(run.Results) && ctx.Err() != nil:
		run.State, run.Reason = runPaused, "прогон остановлен"
	case c.next < len(run.Results):
		run.State, run.Reason = runPaused, c.reason
	}
	if err := errors.Join(c.writeErr, saveRun(c.root, c.path, run)); err != nil {
		return err
	}
	return ctx.Err()
}

func nextPendingPair(run Run, step int) int {
	for step < len(run.Results) && run.Results[rotatedPair(step, len(run.Config.Models))].State != Pending {
		step++
	}
	return step
}

// rotatedPair changes the leading model on successive tasks while leaving
// the stored matrix in task/model order.
func rotatedPair(step, models int) int {
	task := step / models
	return task*models + (step%models+task%models)%models
}

func reservationBlocked(run Run, next int) string {
	const (
		countLimit = "достигнут лимит запросов"
		moneyLimit = "остатка бюджета недостаточно для резерва"
		overrun    = "стоимость ответа превысила верхнюю границу"
	)
	left := run.Config.RequestLimit
	remaining := int64(0)
	budget := run.Config.BudgetPico
	if budget != nil {
		remaining = *budget
	}
	n := len(run.Config.Models)
	for i, row := range run.Results {
		if row.State == Pending {
			continue
		}
		left--
		if budget == nil {
			continue
		}
		upper := *run.Config.Models[i%n].UpperPico
		cost, ok := reservedCost(row, upper)
		if !ok {
			return overrun
		}
		// Decrement without summing untrusted int64 costs.
		if cost > remaining {
			return moneyLimit
		}
		remaining -= cost
	}
	if left <= 0 {
		return countLimit
	}
	if budget != nil && *run.Config.Models[next%n].UpperPico > remaining {
		return moneyLimit
	}
	return ""
}

func reservedCost(row Result, upper int64) (int64, bool) {
	if row.CostPico == nil || *row.CostPico < 0 {
		return upper, true
	}
	if *row.CostPico > upper {
		return 0, false
	}
	if row.State == Completed || row.State == Failed {
		return *row.CostPico, true
	}
	return upper, true
}

func sendPair(ctx context.Context, send Transport, index int, reservation Result, cfg Config, out chan<- pairReply) {
	if ctx.Err() != nil {
		reservation.State, reservation.Reason = Unknown, "отмена после резервирования"
		out <- pairReply{index: index, row: reservation}
		return
	}
	n := len(cfg.Models)
	model := cfg.Models[index%n]
	req := Request{
		System: SystemPrompt, Prompt: cfg.Dataset.Tasks[index/n].Prompt, Stream: cfg.Stream,
		Model: Model{ID: model.ID, Model: model.Model, Provider: model.Provider,
			Routing: model.Routing, Reasoning: model.Reasoning, MaxTokens: model.MaxTokens},
	}
	row, err := send(ctx, req)
	row.TaskID, row.ModelID, row.Started = reservation.TaskID, reservation.ModelID, reservation.Started
	switch {
	case row.StatusCode >= 300:
		row.State = Failed
		if row.Reason == "" {
			row.Reason = fmt.Sprintf("HTTP %d", row.StatusCode)
		}
	case err != nil:
		row.State = Unknown
		if row.Reason == "" {
			row.Reason = "исход запроса неизвестен"
		}
	case strings.TrimSpace(row.Answer) == "":
		row.State = Failed
		row.Reason = cmp.Or(row.Reason, "пустой ответ")
	default:
		row.State = Completed
	}
	if len(row.Answer) > maxStoredAnswer {
		row.Answer = ""
		if row.State == Completed {
			row.State, row.Reason = Failed, "ответ превышает предел сохранения"
		}
	}
	if row.CostPico != nil && *row.CostPico < 0 {
		row.CostPico = nil
	}
	out <- pairReply{index: index, row: row}
}
