package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/telegram"
)

const problemsUnconfirmed = "Доставка не подтверждена. Этот снимок повторно не отправляется."

type problemsTelegramInput struct {
	Enabled             bool   `json:"enabled"`
	DailyTime           string `json:"dailyTime"`
	TimeZone            string `json:"timeZone"`
	DestinationRevision uint64 `json:"destinationRevision"`
}

type problemsTelegramView struct {
	Enabled             bool   `json:"enabled"`
	DailyTime           string `json:"dailyTime"`
	TimeZone            string `json:"timeZone"`
	DestinationRevision uint64 `json:"destinationRevision"`
	Status              string `json:"status"`
	LastSent            string `json:"lastSent"`
}

// ProblemsTelegram returns the current subscription and delivery status.
func (a *App) ProblemsTelegram() problemsTelegramView { return a.ozonTelegram.problemsView() }

// ProblemsTelegramSave changes subscription settings without changing the recipient.
func (a *App) ProblemsTelegramSave(in problemsTelegramInput) error {
	return a.ozonTelegram.saveProblems(in)
}

func (d *ozonTelegramDesk) problemsView() problemsTelegramView {
	d.mu.Lock()
	defer d.mu.Unlock()
	current := d.settings.snapshot().cfg
	revision := current.TelegramDestination().Revision
	cfg := current.ProblemsTelegram
	if cfg.DestinationRevision != revision {
		cfg.ResetDestination(revision)
	}
	out := problemsTelegramView{Enabled: cfg.Enabled, DailyTime: cfg.DailyTime, TimeZone: cfg.TimeZone, DestinationRevision: revision, Status: cfg.Status}
	if !cfg.LastSent.IsZero() {
		out.LastSent = cfg.LastSent.Format(time.RFC3339)
	}
	if !cfg.Enabled {
		out.Status = "Подписка выключена."
	} else if d.problemsStatus != "" {
		out.Status = d.problemsStatus
	} else if out.Status == "" {
		out.Status = "Ожидаю снимок проблем."
	}
	return out
}

func (d *ozonTelegramDesk) saveProblems(in problemsTelegramInput) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, err := ozonDailySchedule(in.DailyTime, in.TimeZone); err != nil {
		return err
	}
	f := d.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	next := f.cfg
	destination := next.TelegramDestination()
	if in.DestinationRevision != destination.Revision {
		return errors.New("подключение Telegram изменилось — обновите настройки подписки")
	}
	if in.Enabled {
		if destination.ChatID == 0 {
			return errors.New("сначала сохраните подключение Telegram")
		}
		if _, err := d.token(); err != nil {
			return err
		}
	}
	next.Telegram = &destination
	next.OzonTelegram.ChatID = destination.ChatID
	cfg := &next.ProblemsTelegram
	if cfg.DestinationRevision != destination.Revision {
		cfg.ResetDestination(destination.Revision)
	}
	cfg.Enabled, cfg.DailyTime, cfg.TimeZone = in.Enabled, in.DailyTime, in.TimeZone
	if cfg.Paused {
		cfg.Paused, cfg.Status = false, ""
	}
	if err := f.saveConfigLocked(next); err != nil {
		return errors.New("не удалось сохранить подписку в DVK")
	}
	d.problemsStatus = ""
	return nil
}

func (d *ozonTelegramDesk) checkProblems(ctx context.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()
	current := d.settings.snapshot().cfg
	cfg, destination := current.ProblemsTelegram, current.TelegramDestination()
	if ctx.Err() != nil || d.problems == nil || !problemsEnabled(cfg, destination) {
		return
	}
	day, due := problemsDue(cfg, d.now())
	if !due {
		return
	}
	aggregate := aggregateProblems(d.problems())
	if aggregate.Total == 0 {
		if cfg.LastSnapshot.Total != 0 || cfg.Status != "Проблем нет." {
			cfg.LastSnapshot, cfg.Status = desktopconfig.ProblemsAggregate{}, "Проблем нет."
			_ = d.writeProblems(cfg)
		}
		return
	}
	if aggregate == cfg.LastSnapshot {
		return
	}
	token, err := d.token()
	if err != nil {
		d.problemsStatus = "Токен Telegram недоступен. Проверьте подключение."
		return
	}
	previous := cfg
	// Record before dispatch; an interrupted request must never be replayed automatically.
	cfg.LastSnapshot, cfg.Status = aggregate, problemsUnconfirmed
	cfg.LastDay = cmp.Or(day, cfg.LastDay)
	if err := d.writeProblems(cfg); err != nil {
		return
	}
	d.finishProblems(ctx, token, destination.ChatID, cfg, previous, day != "")
}

func problemsEnabled(cfg desktopconfig.ProblemsTelegram, destination desktopconfig.TelegramConnection) bool {
	return cfg.Enabled && !cfg.Paused && destination.ChatID != 0 && cfg.DestinationRevision == destination.Revision
}

func problemsDue(cfg desktopconfig.ProblemsTelegram, now time.Time) (string, bool) {
	schedule, err := ozonDailySchedule(cfg.DailyTime, cfg.TimeZone)
	if err != nil {
		return "", false
	}
	if schedule == nil {
		return "", true
	}
	day := schedule.DueDay(now)
	return day, day != "" && day > cfg.LastDay
}

func aggregateProblems(snapshot problemsView) desktopconfig.ProblemsAggregate {
	aggregate := desktopconfig.ProblemsAggregate{Total: snapshot.Total, Level: levelRank(snapshot.Level)}
	identities := make([]string, 0, len(snapshot.Problems))
	for _, problem := range snapshot.Problems {
		identities = append(identities, strings.Join([]string{problem.Source, problem.Path, problem.Level, problem.What}, "\x00"))
		switch problem.Level {
		case levelError:
			aggregate.Errors++
		case levelWarn:
			aggregate.Warnings++
		case levelInfo:
			aggregate.Info++
		}
	}
	if aggregate.Total > 0 {
		slices.Sort(identities)
		// ponytail: the index exposes only its first 100 skipped rows. Equal-count
		// changes outside the available identities cannot be detected until the index
		// exposes a complete fingerprint.
		// Local identity only. A changed set with identical counts must still
		// be detectable, without transmitting source names or paths.
		sum := sha256.Sum256([]byte(strings.Join(identities, "\x01")))
		aggregate.Fingerprint = hex.EncodeToString(sum[:])
	}
	return aggregate
}

func problemsMessage(aggregate desktopconfig.ProblemsAggregate, daily bool) string {
	level := "не указан"
	switch aggregate.Level {
	case 3:
		level = "ошибка"
	case 2:
		level = "предупреждение"
	case 1:
		level = "информация"
	}
	title := "DVK · Проблемы"
	if daily {
		title += " — дневная сводка"
	}
	message := fmt.Sprintf("%s\nВсего проблем: %d\nХудший уровень: %s\nОшибки: %d\nПредупреждения: %d\nИнформация: %d", title, aggregate.Total, level, aggregate.Errors, aggregate.Warnings, aggregate.Info)
	if other := aggregate.Total - aggregate.Errors - aggregate.Warnings - aggregate.Info; other > 0 {
		message += fmt.Sprintf("\nБез детализации уровня: %d", other)
	}
	return message
}

func (d *ozonTelegramDesk) finishProblems(ctx context.Context, token string, chat int64, cfg, previous desktopconfig.ProblemsTelegram, daily bool) {
	err := d.send(ctx, token, chat, problemsMessage(cfg.LastSnapshot, daily))
	switch {
	case err == nil:
		cfg.LastSent, cfg.Status = d.now(), "Telegram принял сообщение."
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		cfg = previous
	default:
		if _, rejected := errors.AsType[telegram.Rejection](err); rejected {
			cfg = previous
			cfg.Paused, cfg.Status = true, "Telegram отклонил сообщение. Проверьте подключение и сохраните подписку снова."
		}
	}
	_ = d.writeProblems(cfg)
}

func (d *ozonTelegramDesk) writeProblems(cfg desktopconfig.ProblemsTelegram) error {
	f := d.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	next := f.cfg
	next.ProblemsTelegram = cfg
	err := f.saveConfigLocked(next)
	if err != nil {
		d.problemsStatus = "Не удалось записать статус в DVK."
	} else {
		d.problemsStatus = ""
	}
	return err
}
