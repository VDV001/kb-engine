package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/usage"
)

// callLog keeps model calls and reads them back for the statistics screen.
type callLog interface {
	usage.Recorder
	Load() ([]domain.ModelCall, int, error)
}

// purposeTitles are the call purposes as the person reads them.
var purposeTitles = map[domain.CallPurpose]string{
	domain.CallBenchmark: "Сравнение моделей",
	domain.CallAnswer:    "Ответ в чате", domain.CallSearch: "Поиск моделью",
	domain.CallExtract: "Разбор портрета", domain.CallCompress: "Сжатие портрета",
	domain.CallListen: "Распознавание речи", domain.CallSpeak: "Облачный голос",
	domain.CallDescribe: "Описание версий",
	domain.CallForecast: "Прогноз продаж",
	domain.CallCardText: "Описание карточки",
	domain.CallReviews:  "Выводы из отзывов",
	domain.CallImage:    "Изображения",
}

// maxStatsDays bounds the period: экран предлагает 7, 30 и 90 дней.
const maxStatsDays = 366

// statsTotals is usage.Totals for the page.
type statsTotals struct {
	Calls     int                `json:"calls"`
	Failed    int                `json:"failed"`
	Uncounted int                `json:"uncounted"` // без счета от провайдера: токены неизвестны
	In        int                `json:"in"`
	Out       int                `json:"out"`
	Spend     spendBreakdownView `json:"spend"`
}

type statsDay struct {
	Date string `json:"date"`
	statsTotals
}

type statsGroup struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	statsTotals
}

// statsCall is one call for the journal screen; текста вопроса нет и в журнале.
type statsCall struct {
	BilledUSD         *float64          `json:"billedUSD,omitempty"` // nil when the provider did not report a price
	At                string            `json:"at"`                  // RFC 3339 в поясе Мака
	Purpose           string            `json:"purpose"`
	Title             string            `json:"title"`
	Model             string            `json:"model"`
	ReportingModel    string            `json:"reportingModel"`
	ResponseModel     string            `json:"responseModel,omitempty"`
	RequestedProvider string            `json:"requestedProvider,omitempty"`
	Provider          string            `json:"provider,omitempty"`
	Route             domain.ModelRoute `json:"route"`
	In                int               `json:"in"`
	Out               int               `json:"out"`
	Counted           bool              `json:"counted"`
	FirstMS           int64             `json:"firstMs"`
	FirstTokenUnknown bool              `json:"firstTokenUnknown,omitempty"`
	TookMS            int64             `json:"tookMs"`
	Failed            bool              `json:"failed"`
	Chat              string            `json:"chat,omitempty"` // чат окна (#541); пусто — вызов вне чата
	Price             statsCallPrice    `json:"price"`
}

type statsCallPrice struct {
	Source usage.CostSource `json:"source"`
	Pico   string           `json:"pico,omitempty"`
}

// statsView is the statistics of the last days for the page.
type statsView struct {
	Days      []statsDay        `json:"days"`
	Purposes  []statsGroup      `json:"purposes"`
	Models    []statsGroup      `json:"models"`
	Total     statsTotals       `json:"total"`
	Prev      statsTotals       `json:"prev"`
	Calls     []statsCall       `json:"calls"`
	Chats     map[string]string `json:"chats"` // названия чатов из Calls: Журнал фильтрует по чату (#541)
	Bad       int               `json:"bad"`   // нечитаемых строк журнала
	PriceNote string            `json:"priceNote,omitempty"`
}

func totalsView(t usage.Totals) statsTotals {
	return statsTotals{Calls: t.Calls, Failed: t.Failed, Uncounted: t.Uncounted, In: t.In, Out: t.Out, Spend: spendView(t.Spend)}
}

// Stats returns the statistics of the last days days.
func (d *chatDesk) Stats(days int) (statsView, error) {
	if days < 1 || days > maxStatsDays {
		return statsView{}, fmt.Errorf("период %d дней: можно от 1 до %d", days, maxStatsDays)
	}
	if d.calls == nil {
		return statsView{}, errors.New("журнал вызовов модели не ведется")
	}
	calls, bad, err := d.accountedCalls()
	if err != nil {
		return statsView{}, err
	}
	now := d.now()
	spend, chatURL := d.spendConfig()
	start := time.Date(now.Year(), now.Month(), now.Day()-2*days+1, 0, 0, 0, 0, now.Location())
	end := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	needsCatalog := slices.ContainsFunc(calls, func(c domain.ModelCall) bool {
		return c.Route() == domain.GatewayRoute && c.Counted() && !c.Billed() && !c.At().Before(start) && c.At().Before(end)
	})
	if !needsCatalog {
		chatURL = ""
	}
	book, note := d.modelBook(chatURL, spend, needsCatalog)
	r := usage.NewReport(calls, now, days, book)
	v := statsView{Total: totalsView(r.Total), Prev: totalsView(r.Prev), Bad: bad,
		PriceNote: note,
		Days:      make([]statsDay, 0, len(r.Days)), Purposes: []statsGroup{}, Models: []statsGroup{}, Calls: make([]statsCall, 0, len(r.Calls)), Chats: map[string]string{}}
	for _, x := range r.Days {
		v.Days = append(v.Days, statsDay{x.Date, totalsView(x.Totals)})
	}
	for _, x := range r.Purposes {
		v.Purposes = append(v.Purposes, statsGroup{string(x.Purpose), purposeTitles[x.Purpose], totalsView(x.Totals)})
	}
	for _, x := range r.Models {
		v.Models = append(v.Models, statsGroup{x.Model, x.Model, totalsView(x.Totals)})
	}
	for _, c := range r.Calls {
		v.Calls = append(v.Calls, statsCallView(c, now.Location()))
		if id := c.Chat(); id != "" {
			if _, ok := v.Chats[id]; !ok {
				v.Chats[id] = d.chatTitle(id)
			}
		}
	}
	return v, nil
}

func statsCallView(c usage.PricedCall, loc *time.Location) statsCall {
	details := c.Details()
	row := statsCall{
		At:      c.At().In(loc).Format(time.RFC3339),
		Purpose: string(c.Purpose()), Title: purposeTitles[c.Purpose()], Model: c.Model(), Route: c.Route(),
		ReportingModel: c.ReportingModel, ResponseModel: details.ResponseModel,
		RequestedProvider: details.RequestedProvider, Provider: details.Provider,
		In: c.In(), Out: c.Out(), Counted: c.Counted(),
		FirstMS: c.FirstToken().Milliseconds(), FirstTokenUnknown: details.FirstTokenUnknown, TookMS: c.Took().Milliseconds(),
		Failed: c.Failed(), Chat: c.Chat(),
		Price: statsCallPrice{Source: c.Price.Source},
	}
	if c.Price.Source != usage.CostUnknown {
		row.Price.Pico = strconv.FormatInt(c.Price.Pico, 10)
	}
	if c.Billed() {
		row.BilledUSD = new(dollars(c.Cost()))
	}
	return row
}
