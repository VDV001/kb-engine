package usage

import (
	"cmp"
	"math/big"
	"slices"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
)

// PurposeCost is the month's spend of one purpose.
type PurposeCost struct {
	Purpose domain.CallPurpose
	Calls   int
	Spend   SpendBreakdown
}

// ChatCost is the month's spend of one chat (#541).
type ChatCost struct {
	Chat  string
	Calls int
	Spend SpendBreakdown
}

// ModelCost is the month's spend of one model; Priced — цена модели известна.
type ModelCost struct {
	LogIDs  []string // исходные имена для перехода в журнал
	Model   string
	Route   domain.ModelRoute
	Calls   int
	Counted int  // вызовов со счетом токенов: только у них цена модели что-то меняет
	Billed  int  // вызовов с ценой от провайдера: цена модели им не нужна
	Priced  bool // расход известен хотя бы для одного вызова
	Spend   SpendBreakdown
}

// add counts one call, независимо от порядка строк журнала.
func (mc *ModelCost) add(c domain.ModelCall, cost CallCost) {
	mc.Calls++
	mc.Spend.add(cost)
	switch {
	case c.Billed():
		mc.Billed++
	case c.Counted():
		mc.Counted++ // only estimates can change when a rate is edited
	}
	mc.Priced = mc.Priced || cost.Source != CostUnknown
}

// Money is the spend of the current month in the person's time zone (экран
// «Деньги», #493): по вызовам со счетом и ценой модели и по вызовам с ценой
// от провайдера (облачная речь у шлюза, цена модели им не нужна); без счета и
// без цены — отдельными числами, чтобы «неизвестно» не выглядело бесплатным.
type Money struct {
	Month                   string // ГГГГ-ММ
	DaysPassed, DaysInMonth int
	Spend                   SpendBreakdown
	DaySpend                []SpendBreakdown
	Journal                 []PricedCall // rows priced under the same snapshot as the monthly totals
	Purposes                []PurposeCost
	Models                  []ModelCost
	Chats                   []ChatCost // от дорогих к дешевым; вызовы вне чата сюда не входят
	Uncounted, Unpriced     int
}

// ForecastPico extrapolates the known expense to the end of the month.
func (m Money) ForecastPico() *big.Int {
	pico := m.Spend.TotalPico()
	pico.Mul(pico, big.NewInt(int64(m.DaysInMonth)))
	return pico.Quo(pico, big.NewInt(int64(m.DaysPassed)))
}

// NewMoney builds the month's spend up to now. Прогноз — средний расход
// прошедших дней (сегодня считается), растянутый на весь месяц.
func NewMoney(calls []domain.ModelCall, now time.Time, prices PriceBook) Money {
	loc := now.Location()
	y, mo, d := now.Date()
	start := time.Date(y, mo, 1, 0, 0, 0, 0, loc)
	m := Money{Month: start.Format("2006-01"), DaysPassed: d, DaysInMonth: start.AddDate(0, 1, -1).Day(), DaySpend: make([]SpendBreakdown, d)}
	byPurpose := map[domain.CallPurpose]*PurposeCost{}
	type modelKey struct {
		id    string
		route domain.ModelRoute
	}
	byModel := map[modelKey]*ModelCost{}
	byChat := map[string]*ChatCost{}
	for _, c := range calls {
		at := c.At().In(loc)
		if !inMonth(at, start, d) {
			continue // прошлый месяц или из будущего: часы Мака сбились
		}
		pc := entry(byPurpose, c.Purpose(), PurposeCost{Purpose: c.Purpose()})
		id := prices.ReportingModel(c)
		mc := entry(byModel, modelKey{id, c.Route()}, ModelCost{Model: id, Route: c.Route()})
		if !slices.Contains(mc.LogIDs, c.Model()) {
			mc.LogIDs = append(mc.LogIDs, c.Model())
		}
		pc.Calls++
		var cc *ChatCost
		if c.Chat() != "" {
			cc = entry(byChat, c.Chat(), ChatCost{Chat: c.Chat()})
			cc.Calls++
		}
		cost := PriceCall(c, prices)
		m.Journal = append(m.Journal, PricedCall{ModelCall: c, Price: cost, ReportingModel: id})
		mc.add(c, cost)
		m.Spend.add(cost)
		m.DaySpend[at.Day()-1].add(cost)
		pc.Spend.add(cost)
		if cc != nil {
			cc.Spend.add(cost)
		}
		if cost.Source == CostUnknown {
			if c.Counted() {
				m.Unpriced++
			} else {
				m.Uncounted++
			}
		}
	}
	sortJournal(m.Journal)
	for _, p := range byPurpose {
		m.Purposes = append(m.Purposes, *p)
	}
	slices.SortFunc(m.Purposes, func(a, b PurposeCost) int {
		return cmp.Or(b.Spend.TotalPico().Cmp(a.Spend.TotalPico()), cmp.Compare(b.Calls, a.Calls), cmp.Compare(a.Purpose, b.Purpose))
	})
	for _, x := range byChat {
		m.Chats = append(m.Chats, *x)
	}
	slices.SortFunc(m.Chats, func(a, b ChatCost) int {
		return cmp.Or(b.Spend.TotalPico().Cmp(a.Spend.TotalPico()), cmp.Compare(b.Calls, a.Calls), cmp.Compare(a.Chat, b.Chat))
	})
	for _, x := range byModel {
		m.Models = append(m.Models, *x)
	}
	slices.SortFunc(m.Models, func(a, b ModelCost) int {
		return cmp.Or(b.Spend.TotalPico().Cmp(a.Spend.TotalPico()), cmp.Compare(b.Calls, a.Calls), cmp.Compare(a.Model, b.Model), cmp.Compare(a.Route, b.Route))
	})
	return m
}

// inMonth reports whether at falls in the month that starts at start, on a day
// up to day (сегодня).
func inMonth(at, start time.Time, day int) bool {
	return !at.Before(start) && at.Year() == start.Year() && at.Month() == start.Month() && at.Day() <= day
}

// entry returns the item of m under key, adding zero when there is none.
func entry[K comparable, V any](m map[K]*V, key K, zero V) *V {
	if v := m[key]; v != nil {
		return v
	}
	m[key] = &zero
	return &zero
}
