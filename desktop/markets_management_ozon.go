package main

import (
	"context"
	"errors"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/ozon"
	usecase "github.com/daniil/kb-engine/internal/usecase/marketledger"
)

type managementOzonAccount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type managementOzonRequest struct {
	Account string `json:"account"`
	Day     string `json:"day"`
	Refresh bool   `json:"refresh"`
}

// MarketsManagementOzonAccounts lists enabled Seller cabinets without credentials.
func (a *App) MarketsManagementOzonAccounts() []managementOzonAccount {
	accounts := []managementOzonAccount{}
	if a.settings == nil {
		return accounts
	}
	a.settings.mu.Lock()
	defer a.settings.mu.Unlock()
	for _, c := range a.settings.cfg.Connections {
		if c.Kind == desktopconfig.ConnOzon && c.Enabled {
			accounts = append(accounts, managementOzonAccount{ID: c.ID, Name: c.Name})
		}
	}
	return accounts
}

// MarketsManagementOzonJournal reads or refreshes one day of Seller accruals.
func (a *App) MarketsManagementOzonJournal(req managementOzonRequest) (usecase.OzonJournalDay, error) {
	day, err := time.Parse(time.DateOnly, req.Day)
	if err != nil || day.Year() < 1900 {
		return usecase.OzonJournalDay{}, errors.New("Выберите дату начислений Ozon")
	}
	if a.marketLedger == nil || a.settings == nil {
		return usecase.OzonJournalDay{}, errors.New("Журнал начислений недоступен")
	}
	if !req.Refresh {
		return a.marketLedger.OzonJournal(req.Account, day)
	}
	checkedAt := time.Now()
	ctx, cancel := context.WithTimeout(a.ctx, ozonTimeout)
	defer cancel()
	client, _, err := a.settings.ozonCabinet(req.Account, ozon.DefaultURL, nil)
	if err != nil {
		return usecase.OzonJournalDay{}, errors.New("Не удалось открыть кабинет Ozon. Проверьте подключение в настройках")
	}
	docs, err := client.AccrualDocuments(ctx, day, day)
	if err != nil {
		return usecase.OzonJournalDay{}, managementOzonLoadError(err)
	}
	return a.marketLedger.ReplaceOzonJournal(req.Account, day, checkedAt, docs)
}

func managementOzonLoadError(err error) error {
	switch {
	case errors.Is(err, ozon.ErrUnauthorized):
		return errors.New("Ozon не принял Client-Id или ключ. Проверьте подключение Seller API")
	case errors.Is(err, ozon.ErrKeyDeactivated):
		return errOzonSellerKeyDeactivated
	case errors.Is(err, ozon.ErrForbidden):
		return ozon.ErrForbidden
	case errors.Is(err, ozon.ErrCurrency):
		return ozon.ErrCurrency
	default:
		if note := networkNote(err); note != "" {
			return errors.New(note)
		}
		return errors.New("Не удалось прочитать начисления Ozon. Последняя сверенная версия сохранена")
	}
}
