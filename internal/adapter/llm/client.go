// Package llm is a client of the OpenAI-compatible /chat/completions API —
// так говорят и Vercel AI Gateway, и Ollama, поэтому окну DVK хватает одного
// клиента на ключ владельца и на локальную модель. Без SDK: запрос и ответ —
// несколько полей JSON.
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/daniil/kb-engine/internal/usecase/chat"
)

// Отказы модели: окно называет их словами человека.
var (
	ErrUnauthorized     = errors.New("model refused the key")
	ErrForbidden        = errors.New("model access denied (403)")
	ErrNoCredit         = errors.New("no credit left for the model")
	ErrModelNotFound    = errors.New("model not found")
	ErrReasoningRequest = errors.New("model rejected the request with reasoning configured")
	ErrServer           = errors.New("model server error")
	ErrBadReply         = errors.New("model reply is not understood")
	ErrInsecureURL      = errors.New("key only goes over https or to this Mac")
)

// maxReply caps the reply body: ответ модели — текст, а не мегабайты.
const maxReply = 4 << 20

// Client asks one model at BaseURL (…/v1). Key пусто — без Authorization
// (Ollama); ключ не попадает ни в ошибки, ни в журнал.
type Client struct {
	BaseURL, Key, Model string
	HTTP                *http.Client // nil — http.DefaultClient; срок задает ctx
	Temperature         *float64     // nil leaves the provider default
	MaxTokens           int          // zero leaves the provider default
	ReasoningEffort     string       // empty leaves the provider default
	ProviderPolicy      ProviderPolicy
}

type wireToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type wireMessage struct {
	Role             string          `json:"role"`
	Content          *string         `json:"content"`
	ToolCalls        []wireToolCall  `json:"tool_calls,omitempty"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
	ProviderMetadata json.RawMessage `json:"provider_metadata,omitempty"`
}

type wireTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type wireRequest struct {
	Model       string         `json:"model"`
	Messages    []wireMessage  `json:"messages"`
	Tools       []wireTool     `json:"tools,omitempty"`
	Stream      bool           `json:"stream,omitempty"`
	Temperature *float64       `json:"temperature,omitempty"`
	MaxTokens   int            `json:"max_tokens,omitzero"`
	Reasoning   *wireReasoning `json:"reasoning,omitempty"`
	// Счет токенов в потоке OpenAI-совместимые серверы шлют только по просьбе.
	StreamOptions   *wireStreamOptions `json:"stream_options,omitempty"`
	ProviderOptions *providerOptions   `json:"providerOptions,omitempty"`
}

type wireReasoning struct {
	Effort string `json:"effort"`
}

type wireReply struct {
	Choices []struct {
		Message wireMessage `json:"message"`
		Finish  string      `json:"finish_reason"`
	} `json:"choices"`
	Error json.RawMessage `json:"error"`
	wireAccounting
}

type wireStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// Complete implements chat.Model.
func (c Client) Complete(ctx context.Context, msgs []chat.ModelMessage, tools []chat.Tool) (chat.ModelReply, error) {
	raw, err := c.post(ctx, c.request(msgs, tools))
	if err != nil {
		return c.accountingReply(err, msgs), err
	}
	reply, err := c.parse(raw)
	c.sanitizeAccounting(&reply, msgs)
	return reply, err
}

// Error bodies are never exposed to callers. Only validated usage can survive
// an HTTP error, since the provider may have billed work before returning it.
type billedHTTPError struct {
	err   error
	usage chat.Usage
}

func (e billedHTTPError) Error() string { return e.err.Error() }
func (e billedHTTPError) Unwrap() error { return e.err }

func (c Client) accountingReply(err error, msgs []chat.ModelMessage) chat.ModelReply {
	var reply chat.ModelReply
	if billed, ok := errors.AsType[billedHTTPError](err); ok {
		reply.Usage = billed.usage
	}
	c.sanitizeAccounting(&reply, msgs)
	return reply
}

func (c Client) sanitizeAccounting(reply *chat.ModelReply, msgs []chat.ModelMessage) {
	d := &reply.Usage.Details
	d.RequestModel = identifier(c.Model)
	if c.ProviderPolicy.Check() == nil {
		d.RequestedProvider = c.ProviderPolicy.Provider
	}
	removeReflectedText(&reply.Usage, reply.Content)
	for _, id := range []*string{&d.RequestModel, &d.ResponseModel, &d.Provider, &d.RequestedProvider} {
		if *id == "" {
			continue
		}
		if c.Key != "" && strings.Contains(*id, c.Key) {
			*id = ""
			continue
		}
		for _, msg := range msgs {
			if *id == strings.TrimSpace(msg.Content) {
				*id = ""
				break
			}
		}
	}
}

func removeReflectedText(u *chat.Usage, text string) {
	text = strings.TrimSpace(text)
	if u.Details.ResponseModel == text {
		u.Details.ResponseModel = ""
	}
	if u.Details.Provider == text {
		u.Details.Provider = ""
	}
}

func removeReflectedError(u *chat.Usage, raw json.RawMessage) {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var object struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &object)
		text = object.Message
	}
	removeReflectedText(u, text)
}

// post sends the request and returns the body of a 200 answer.
func (c Client) post(ctx context.Context, r wireRequest) ([]byte, error) {
	res, err := c.send(ctx, r)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxReply))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrServer, err)
	}
	return raw, nil
}

// send posts the request; ответ не 200 — ошибка, тело закрыто.
func (c Client) send(ctx context.Context, r wireRequest) (*http.Response, error) {
	if err := c.route(&r); err != nil {
		return nil, err
	}
	// Ключ уходит только по https или на этот Мак — в одном месте, где ставится заголовок.
	if c.Key != "" && !safeForKey(c.BaseURL) {
		return nil, ErrInsecureURL
	}
	body, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	if r.ProviderOptions != nil {
		local := *hc
		local.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		hc = &local
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrServer, err)
	}
	if err := c.requestStatusError(res.StatusCode, r.Reasoning != nil); err != nil {
		return nil, c.responseError(res.Body, err)
	}
	return res, nil
}

func (c Client) requestStatusError(code int, reasoning bool) error {
	err := statusErr(code)
	if err != nil {
		if c.ProviderPolicy.Mode == "strict" && (errors.Is(err, ErrServer) || errors.Is(err, ErrModelNotFound)) {
			err = errors.Join(err, ErrProviderRoute)
		}
		if reasoning && (code == http.StatusBadRequest || code == http.StatusUnprocessableEntity) {
			err = errors.Join(err, ErrReasoningRequest)
		}
	}
	return err
}

func (c Client) responseError(body io.ReadCloser, status error) error {
	defer func() { _ = body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(body, maxReply))
	if err != nil {
		return status
	}
	reply, parseErr := c.parse(raw)
	if errors.Is(parseErr, ErrProviderRoute) {
		status = errors.Join(status, ErrProviderRoute)
	}
	c.sanitizeAccounting(&reply, nil)
	u := reply.Usage
	hasRoute := c.ProviderPolicy.Mode != "" && (u.Details.Provider != "" || u.Details.ResponseModel != "")
	if u.CostPico != nil || u.Details.CostInvalid || u.Counted || hasRoute {
		return billedHTTPError{err: status, usage: u}
	}
	return status
}

// wireDelta is the piece of the reply in one streamed event.
type wireDelta struct {
	Content          *string         `json:"content"`
	ProviderMetadata json.RawMessage `json:"provider_metadata"`
	ToolCalls        []struct {
		Index    int    `json:"index"`
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls"`
}

// wireChunk is one event of a streamed reply.
type wireChunk struct {
	Choices []struct {
		Delta        wireDelta `json:"delta"`
		FinishReason *string   `json:"finish_reason"`
	} `json:"choices"`
	Error json.RawMessage `json:"error"`
	wireAccounting
}

// maxToolCalls caps the tool calls of one streamed reply: index приходит от
// модели, и без потолка битый поток раздул бы список.
const maxToolCalls = 32

// Stream implements chat.Streamer: тот же запрос со stream: true, ответ —
// строки SSE «data: {…}» до «data: [DONE]». show получает текст, накопленный
// к каждому куску; вызовы инструментов собираются из кусков по index.
func (c Client) Stream(ctx context.Context, msgs []chat.ModelMessage, tools []chat.Tool, show func(string)) (chat.ModelReply, error) {
	r := c.request(msgs, tools)
	r.Stream = true
	res, err := c.sendStream(ctx, r)
	if err != nil {
		return c.accountingReply(err, msgs), err
	}
	defer func() { _ = res.Body.Close() }()
	// Сервер, что не умеет поток, отвечает обычным JSON: это ответ целиком.
	if ct := res.Header.Get("Content-Type"); strings.HasPrefix(ct, "application/json") {
		raw, err := io.ReadAll(io.LimitReader(res.Body, maxReply))
		if err != nil {
			err = fmt.Errorf("%w: %w", ErrServer, err)
			return c.accountingReply(err, msgs), err
		}
		reply, err := c.parse(raw)
		c.sanitizeAccounting(&reply, msgs)
		if err == nil && reply.Content != "" {
			show(reply.Content)
		}
		return reply, err
	}
	render := show
	strict := c.ProviderPolicy.Mode == "strict"
	if strict {
		// Gateway routing metadata can arrive after the answer text.
		render = func(string) {}
	}
	reply, err := c.readStream(io.LimitReader(res.Body, maxReply), render)
	c.sanitizeAccounting(&reply, msgs)
	if strict && err == nil && reply.Content != "" {
		show(reply.Content)
	}
	return reply, err
}

// sendStream sends a stream request asking for the token count, если сервер
// не отказывался от stream_options раньше; отказ (400) — тот же запрос без
// поля, и ответ сервера запоминается.
func (c Client) sendStream(ctx context.Context, r wireRequest) (*http.Response, error) {
	if c.ProviderPolicy.Mode == "strict" {
		r.StreamOptions = &wireStreamOptions{IncludeUsage: true}
		return c.send(ctx, r)
	}
	takes, known := streamOptions.Load(c.BaseURL)
	if !known || takes.(bool) {
		r.StreamOptions = &wireStreamOptions{IncludeUsage: true}
	}
	res, err := c.send(ctx, r)
	accounting, hasAccounting := errors.AsType[billedHTTPError](err)
	billed := hasAccounting && accounting.usage.CostPico != nil
	switch {
	case known || billed || (r.Reasoning != nil && err != nil):
	case errors.Is(err, errBadRequest):
		// Строгий сервер не знает stream_options: поток без счета лучше отказа.
		r.StreamOptions = nil
		if res, err = c.send(ctx, r); err == nil {
			streamOptions.Store(c.BaseURL, false)
		}
	case err == nil:
		streamOptions.Store(c.BaseURL, true)
	}
	return res, err
}

// readStream reads SSE events until [DONE] or the end of the body.
func (c Client) readStream(body io.Reader, show func(string)) (chat.ModelReply, error) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64<<10), maxReply)
	var (
		acc  streamed
		got  bool
		done bool // [DONE] или finish_reason: поток кончился сам, а не оборвался
	)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue // пустая строка между событиями, «: keep-alive»
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			done = true
			break
		}
		ch, err := decodeChunk(data)
		if acc.routing.observe(c, acc.account(ch, err != nil)) {
			// Continue reading for the final usage event, discarding text and tools.
			continue
		}
		if err != nil {
			return acc.failure(), err // счет провайдер уже посчитал
		}
		got = true
		fin, err := acc.take(ch, show)
		if err != nil {
			return acc.failure(), err
		}
		done = done || fin
	}
	return acc.finish(sc.Err(), got, done)
}

func (acc *streamed) finish(scanErr error, got, done bool) (chat.ModelReply, error) {
	if acc.routing.rejected {
		if acc.routing.ambiguousProvider {
			acc.use.Details.Provider = ""
		}
		return acc.failure(), ErrProviderRoute
	}
	if scanErr != nil {
		return acc.failure(), fmt.Errorf("%w: %w", ErrServer, scanErr)
	}
	if !got {
		return chat.ModelReply{}, ErrBadReply
	}
	if !done {
		return acc.failure(), fmt.Errorf("%w: поток оборвался до конца ответа", ErrServer)
	}
	if !useful(acc.text.String(), acc.calls) {
		return acc.failure(), ErrBadReply
	}
	return chat.ModelReply{Content: acc.text.String(), ToolCalls: acc.calls, Usage: acc.use, Finish: acc.finishReason}, nil
}

// take adds one event; true — поток кончился сам (finish_reason).
func (a *streamed) take(ch wireChunk, show func(string)) (bool, error) {
	if len(ch.Choices) == 0 {
		return false, nil // кусок со счетом токенов
	}
	if err := a.add(ch.Choices[0].Delta, show); err != nil {
		return false, err
	}
	fr := ch.Choices[0].FinishReason
	if fr != nil && *fr != "" {
		a.finishReason = identifier(*fr)
	}
	return fr != nil && *fr != "", nil
}

// decodeChunk reads one event; ошибка внутри потока — отказ без ее текста (см. send).
func decodeChunk(data string) (wireChunk, error) {
	var ch wireChunk
	if err := json.Unmarshal([]byte(data), &ch); err != nil {
		return ch, ErrBadReply
	}
	if len(ch.Error) > 0 && string(ch.Error) != "null" {
		return ch, fmt.Errorf("%w: error in stream", ErrServer)
	}
	return ch, nil
}

// streamed is the reply put together from the pieces so far.
type streamed struct {
	text         strings.Builder
	calls        []chat.ToolCall
	slot         map[int]int // index потока → место в calls
	use          chat.Usage  // счет токенов: в последнем событии без choices
	costRank     int         // более точная стоимость сохраняется при повторном usage
	routing      routeCheck
	finishReason string
}

func (a *streamed) account(ch wireChunk, failed bool) replyRoute {
	if len(ch.Choices) == 0 {
		route := ch.apply(&a.use, &a.costRank, nil)
		if failed {
			removeReflectedError(&a.use, ch.Error)
		}
		return route
	}
	delta := ch.Choices[0].Delta
	route := ch.apply(&a.use, &a.costRank, delta.ProviderMetadata)
	if failed {
		removeReflectedError(&a.use, ch.Error)
	}
	if delta.Content != nil {
		removeReflectedText(&a.use, *delta.Content)
		if failed {
			removeReflectedText(&a.use, a.text.String()+*delta.Content)
		}
	}
	return route
}

func (a *streamed) failure() chat.ModelReply {
	removeReflectedText(&a.use, a.text.String())
	return chat.ModelReply{Usage: a.use, Finish: a.finishReason}
}

// slotFor returns where the pieces of call index go: новый вызов — новый index
// или тот же index с другим id (провайдер без index, он читается как 0,
// так не склеивает параллельные вызовы).
func (a *streamed) slotFor(index int, id string) (int, error) {
	if a.slot == nil {
		a.slot = map[int]int{}
	}
	pos, ok := a.slot[index]
	if ok && (id == "" || a.calls[pos].ID == "" || a.calls[pos].ID == id) {
		return pos, nil
	}
	if len(a.calls) >= maxToolCalls {
		return 0, ErrBadReply
	}
	a.calls = append(a.calls, chat.ToolCall{})
	a.slot[index] = len(a.calls) - 1
	return len(a.calls) - 1, nil
}

func (a *streamed) add(d wireDelta, show func(string)) error {
	if d.Content != nil && *d.Content != "" {
		a.text.WriteString(*d.Content)
		show(a.text.String())
	}
	for _, tc := range d.ToolCalls {
		if tc.Index < 0 || tc.Index >= maxToolCalls {
			return ErrBadReply
		}
		pos, err := a.slotFor(tc.Index, tc.ID)
		if err != nil {
			return err
		}
		cl := &a.calls[pos]
		if tc.ID != "" {
			cl.ID = tc.ID
		}
		if tc.Function.Name != "" {
			cl.Name = tc.Function.Name
		}
		cl.Arguments += tc.Function.Arguments
	}
	return nil
}

func useful(content string, calls []chat.ToolCall) bool {
	if strings.TrimSpace(content) != "" {
		return true
	}
	for _, call := range calls {
		if strings.TrimSpace(call.Name) != "" {
			return true
		}
	}
	return false
}

func (c Client) parse(raw []byte) (chat.ModelReply, error) {
	reply, route, err := parse(raw)
	var check routeCheck
	if check.observe(c, route) {
		removeReflectedText(&reply.Usage, reply.Content)
		if check.ambiguousProvider {
			reply.Usage.Details.Provider = ""
		}
		return chat.ModelReply{Usage: reply.Usage}, ErrProviderRoute
	}
	return reply, err
}

// parse reads the first choice of a reply.
func parse(raw []byte) (chat.ModelReply, replyRoute, error) {
	var w wireReply
	err := json.Unmarshal(raw, &w)
	var out chat.ModelReply
	var metadata json.RawMessage
	if len(w.Choices) > 0 {
		metadata = w.Choices[0].Message.ProviderMetadata
	}
	var costRank int
	route := w.apply(&out.Usage, &costRank, metadata)
	if len(w.Error) != 0 {
		removeReflectedError(&out.Usage, w.Error)
	}
	if err != nil || len(w.Choices) == 0 || (len(w.Error) != 0 && string(w.Error) != "null") {
		if len(w.Choices) > 0 && w.Choices[0].Message.Content != nil {
			removeReflectedText(&out.Usage, *w.Choices[0].Message.Content)
		}
		return out, route, ErrBadReply
	}
	m := w.Choices[0].Message
	out.Finish = identifier(w.Choices[0].Finish)
	if m.Content != nil {
		out.Content = *m.Content
	}
	for _, tc := range m.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, chat.ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments})
	}
	if !useful(out.Content, out.ToolCalls) {
		removeReflectedText(&out.Usage, out.Content)
		return chat.ModelReply{Usage: out.Usage, Finish: out.Finish}, route, ErrBadReply
	}
	return out, route, nil
}

func (c Client) request(msgs []chat.ModelMessage, tools []chat.Tool) wireRequest {
	r := wireRequest{
		Model: c.Model, Messages: make([]wireMessage, 0, len(msgs)),
		Temperature: c.Temperature, MaxTokens: c.MaxTokens,
	}
	if c.ReasoningEffort != "" {
		r.Reasoning = &wireReasoning{Effort: c.ReasoningEffort}
	}
	for _, m := range msgs {
		w := wireMessage{Role: string(m.Role), ToolCallID: m.ToolCallID}
		if m.Content != "" || len(m.ToolCalls) == 0 {
			content := m.Content
			w.Content = &content
		}
		for _, tc := range m.ToolCalls {
			var wt wireToolCall
			wt.ID, wt.Type = tc.ID, "function"
			wt.Function.Name, wt.Function.Arguments = tc.Name, tc.Arguments
			w.ToolCalls = append(w.ToolCalls, wt)
		}
		r.Messages = append(r.Messages, w)
	}
	for _, t := range tools {
		var wt wireTool
		wt.Type = "function"
		wt.Function.Name, wt.Function.Description, wt.Function.Parameters = t.Name, t.Description, t.Parameters
		r.Tools = append(r.Tools, wt)
	}
	return r
}

// streamOptions remembers per server whether it takes stream_options: принял
// раз — его 400 настоящая и не повторяется; отказал — поле больше не шлется.
var streamOptions sync.Map // BaseURL → bool

// errBadRequest is a 400: Stream повторяет запрос без stream_options.
var errBadRequest = errors.New("status 400")

func statusErr(code int) error {
	switch code {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusPaymentRequired:
		return ErrNoCredit
	case http.StatusNotFound:
		return ErrModelNotFound
	case http.StatusBadRequest:
		return fmt.Errorf("%w: %w", ErrServer, errBadRequest)
	default:
		return fmt.Errorf("%w: status %d", ErrServer, code)
	}
}

// safeForKey reports whether a key may go to base: https или этот Мак.
func safeForKey(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	if u.Hostname() == "localhost" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}
