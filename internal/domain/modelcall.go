package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Вызов модели для статистики окна DVK (решение владельца 07.11): зачем
// звали, какая модель, сколько токенов ушло и пришло, как быстро. Текста
// вопроса и ответа здесь нет по устройству.

// ErrModelNotForPhone — модель не разрешена телефону («Телефону: разрешить», #657).
var ErrModelNotForPhone = errors.New("эта модель не разрешена телефону: «Телефону: разрешить» у модели в «Чат и модель» окна")

// ErrNoChatModel — модель не выбрана (#657).
var ErrNoChatModel = errors.New("модель не выбрана")

// ErrNoChatSources — у суженного с телефона чата не осталось разрешенных источников (#657).
var ErrNoChatSources = errors.New("у чата не осталось источников, разрешенных в окне: выберите источники на телефоне или в окне")

// ErrInvalidModelCall — вызов нарушает инвариант (нет модели, токены < 0…).
var ErrInvalidModelCall = errors.New("invalid model call")

// CallPurpose — зачем окно позвало модель.
type CallPurpose string

// Назначения — только те, что окно уже зовет.
const (
	CallAnswer    CallPurpose = "answer"   // ответ в чате
	CallSearch    CallPurpose = "search"   // шаг, где модель ищет и читает документы
	CallExtract   CallPurpose = "extract"  // разбор ответа для портрета
	CallCompress  CallPurpose = "compress" // сжатие портрета или чата
	CallListen    CallPurpose = "listen"   // облачное распознавание диктовки
	CallSpeak     CallPurpose = "speak"    // облачный голос
	CallDescribe  CallPurpose = "describe" // описание версии документа (#547)
	CallForecast  CallPurpose = "forecast" // прогноз продаж моделью в «Маркетах» (#580)
	CallCardText  CallPurpose = "cardtext" // новое описание карточки товара (#611)
	CallReviews   CallPurpose = "reviews"  // выводы из отзывов о товаре (#612)
	CallImage     CallPurpose = "image"    // изображение моделью изображений (#678)
	CallBenchmark CallPurpose = "benchmark"
)

var callPurposes = []CallPurpose{CallAnswer, CallSearch, CallExtract, CallCompress, CallListen, CallSpeak, CallDescribe, CallForecast, CallCardText, CallReviews, CallImage, CallBenchmark}

// ModelRoute distinguishes gateway IDs from another server's private namespace.
type ModelRoute string

// Routes identify whether a text call used the gateway or a custom endpoint.
const (
	GatewayRoute ModelRoute = "gateway"
	CustomRoute  ModelRoute = "custom"
)

// ModelCall is one request to a model.
type ModelCall struct {
	at         time.Time
	purpose    CallPurpose
	model      string
	route      ModelRoute
	in, out    int
	counted    bool // провайдер прислал счет; нет — in/out неизвестны, а не нули
	billed     bool // провайдер прислал цену вызова (текст, речь, изображения)
	details    CallDetails
	cost       int64 // пикодолларов; только при billed
	firstToken time.Duration
	took       time.Duration
	failed     bool
	chat       string // чат окна, из которого вызов; пусто — вызов вне чата (портрет)
}

// NewModelCall validates a call: counted — провайдер прислал счет токенов;
// firstToken — до первого слова ответа (без потока — весь ответ), took — до
// конца; первое слово не позже конца.
func NewModelCall(at time.Time, purpose CallPurpose, model string, in, out int, counted bool, firstToken, took time.Duration, failed bool) (ModelCall, error) {
	model = strings.TrimSpace(model)
	switch {
	case at.IsZero():
		return ModelCall{}, fmt.Errorf("%w: time is required", ErrInvalidModelCall)
	case !slices.Contains(callPurposes, purpose):
		return ModelCall{}, fmt.Errorf("%w: purpose %q", ErrInvalidModelCall, purpose)
	case model == "":
		return ModelCall{}, fmt.Errorf("%w: model is required", ErrInvalidModelCall)
	case in < 0 || out < 0:
		return ModelCall{}, fmt.Errorf("%w: tokens %d/%d", ErrInvalidModelCall, in, out)
	case took < 0 || firstToken < 0 || firstToken > took:
		return ModelCall{}, fmt.Errorf("%w: durations %v/%v", ErrInvalidModelCall, firstToken, took)
	}
	if !counted {
		in, out = 0, 0 // счета нет — токены неизвестны, а не числа из строки
	}
	return ModelCall{at: at, purpose: purpose, model: model, in: in, out: out, counted: counted, firstToken: firstToken, took: took, failed: failed}, nil
}

// NewBilledModelCall validates a call the provider billed in money, а не в
// токенах: шлюз за облачную речь присылает цену вызова (замер 07.11,
// providerMetadata.gateway.cost). Ответ не потоком — первое слово в конце.
func NewBilledModelCall(at time.Time, purpose CallPurpose, model string, cost int64, took time.Duration, failed bool) (ModelCall, error) {
	c, err := NewModelCall(at, purpose, model, 0, 0, false, took, took, failed)
	if err != nil {
		return ModelCall{}, err
	}
	return c.WithCost(cost)
}

// WithCost adds a provider price independently of token counts and timings.
func (c ModelCall) WithCost(cost int64) (ModelCall, error) {
	if cost < 0 {
		return ModelCall{}, fmt.Errorf("%w: cost %d", ErrInvalidModelCall, cost)
	}
	c.billed, c.cost = true, cost
	return c, nil
}

// WithRoute marks the pricing scope without recording the server URL or key.
func (c ModelCall) WithRoute(route ModelRoute) ModelCall {
	c.route = route
	return c
}

// Route is empty for older journal records.
func (c ModelCall) Route() ModelRoute { return c.route }

// CallDetails contains only optional accounting metadata.
// A nil count means unknown. Breakdown tokens are already part of the totals.
type CallDetails struct {
	RequestModel  string `json:"request_model,omitempty"`
	ResponseModel string `json:"response_model,omitempty"`
	Provider      string `json:"provider,omitempty"`
	CostInvalid   bool   `json:"cost_invalid,omitempty"` // reported value could not be represented as a charge
	Reasoning     *int   `json:"reasoning_tokens,omitzero"`
	CacheRead     *int   `json:"cache_read_tokens,omitzero"`
	CacheWrite    *int   `json:"cache_write_tokens,omitzero"`

	RequestedProvider string `json:"requested_provider,omitempty"`
	FirstTokenUnknown bool   `json:"first_token_unknown,omitzero"`
}

// WithDetails keeps a snapshot of the provider's optional counters.
func (c ModelCall) WithDetails(d CallDetails) ModelCall {
	c.details = d.snapshot()
	return c
}

// Details returns a copy of the reported metadata.
func (c ModelCall) Details() CallDetails { return c.details.snapshot() }

func (d CallDetails) snapshot() CallDetails {
	d.Reasoning = copyCount(d.Reasoning)
	d.CacheRead = copyCount(d.CacheRead)
	d.CacheWrite = copyCount(d.CacheWrite)
	return d
}

func copyCount(n *int) *int {
	if n == nil || *n < 0 {
		return nil
	}
	return new(*n)
}

// WithChat returns the call tied to chat id (расход по чатам, #541).
func (c ModelCall) WithChat(id string) ModelCall {
	c.chat = strings.TrimSpace(id)
	return c
}

// Chat returns the chat the call was made for; "" — вне чата.
func (c ModelCall) Chat() string { return c.chat }

// At returns when the call started.
func (c ModelCall) At() time.Time { return c.at }

// Purpose returns why the window called the model.
func (c ModelCall) Purpose() CallPurpose { return c.purpose }

// Model returns the model name from the settings.
func (c ModelCall) Model() string { return c.model }

// In returns the input tokens the provider counted.
func (c ModelCall) In() int { return c.in }

// Out returns the output tokens the provider counted.
func (c ModelCall) Out() int { return c.out }

// Counted reports whether the provider sent its token count.
func (c ModelCall) Counted() bool { return c.counted }

// Billed reports whether the provider sent the price of the call.
func (c ModelCall) Billed() bool { return c.billed }

// Cost returns the price the provider billed, in picodollars.
func (c ModelCall) Cost() int64 { return c.cost }

// FirstToken returns the time to the first word of the answer.
func (c ModelCall) FirstToken() time.Duration { return c.firstToken }

// Took returns the time of the whole call.
func (c ModelCall) Took() time.Duration { return c.took }

// Failed reports whether the call ended with an error.
func (c ModelCall) Failed() bool { return c.failed }
