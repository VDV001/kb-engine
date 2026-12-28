package mpstats

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/daniil/kb-engine/internal/usecase/markets"
)

// MCPURL — MCP MPStats (#607): ключевые слова ниши и карточка товара Ozon есть
// в нем с описанием инструментов (tools/list, замер 14.11), а REST-адреса
// этих отчетов видны только в документации за входом. Ключ — в адресе
// (?token=), так его выдает MPStats.
const MCPURL = "https://mcp.mpstats.io/mcp"

// ErrNotFound — MPStats ответил пусто: товара или ниши у него нет.
var ErrNotFound = errors.New("MPStats не знает этого товара")

// maxMCPBody — ключевые слова ниши — 5000 запросов и 2500 слов, 4,5 МБ (замер 14.11).
const maxMCPBody = 16 << 20

// MCP calls MPStats tools over MCP with a token.
type MCP struct {
	SingleAttempt bool // No automatic repeat of a potentially metered tool call.
	URL           string
	Token         string
	HTTP          *http.Client // nil — свой, с пределом в полторы минуты
	// Tries — считает каждый вызов инструмента, и повтор после сбоя (nil — не
	// считать): окно пишет под проверкой, сколько ушло в MPStats (ревью #674).
	Tries *atomic.Int64
}

// Card — карточка товара Ozon в MPStats: путь ниши, бренд, продавец,
// главное фото (250 px) и сколько фото всего.
type Card struct {
	Name, Niche, Brand, Seller string
	Photo                      string
	Photos                     int
}

// Card reads sku's card (ozon_sku report=full).
func (m MCP) Card(ctx context.Context, sku int64) (Card, error) {
	var raw struct {
		Name  string `json:"name"`
		Brand string `json:"brand"`
		Niche struct {
			Name string `json:"name"`
		} `json:"niche"`
		Seller struct {
			Name string `json:"name"`
		} `json:"seller"`
		Photo struct {
			Count int `json:"count"`
			List  []struct {
				M string `json:"m"`
			} `json:"list"`
		} `json:"photo"`
	}
	if err := m.call(ctx, "ozon_sku", map[string]any{"sku": sku, "report": "full"}, &raw); err != nil {
		return Card{}, err
	}
	c := Card{Name: raw.Name, Niche: raw.Niche.Name, Brand: raw.Brand, Seller: raw.Seller.Name, Photos: raw.Photo.Count}
	if len(raw.Photo.List) > 0 {
		c.Photo = raw.Photo.List[0].M
	}
	return c, nil
}

// CardQueries reads the queries sku is found by in days from..to (ozon_sku
// report=keywords): у каждого места по дням — 0, где товара в выдаче не было.
func (m MCP) CardQueries(ctx context.Context, sku int64, from, to time.Time) ([]markets.OwnQuery, error) {
	var rows []struct {
		Query     string     `json:"query"`
		Count     int        `json:"count"`
		Position  float64    `json:"avg_position"`
		Positions []*float64 `json:"positions"`
	}
	if err := m.call(ctx, "ozon_sku", map[string]any{"sku": sku, "report": "keywords", "d1": isoDay(from), "d2": isoDay(to)}, &rows); err != nil {
		return nil, err
	}
	out := make([]markets.OwnQuery, 0, len(rows))
	for _, r := range rows {
		q := markets.OwnQuery{Text: r.Query, Count: r.Count, Position: int(math.Round(r.Position)), Days: make([]int, len(r.Positions))}
		for i, p := range r.Positions {
			if p != nil {
				q.Days[i] = int(math.Round(*p))
			}
		}
		out = append(out, q)
	}
	return out, nil
}

// SearchStats reads how sku is seen in search in from..to and the same span
// before it (ozon_sku report=search_stats; null — 0).
func (m MCP) SearchStats(ctx context.Context, sku int64, from, to time.Time) (markets.SearchStats, error) {
	var raw struct {
		Words       float64  `json:"search_words_count"`
		WordsBefore float64  `json:"search_words_count_previous"`
		Avg         *float64 `json:"search_position_avg"`
		AvgBefore   *float64 `json:"search_position_avg_previous"`
	}
	if err := m.call(ctx, "ozon_sku", map[string]any{"sku": sku, "report": "search_stats", "d1": isoDay(from), "d2": isoDay(to)}, &raw); err != nil {
		return markets.SearchStats{}, err
	}
	st := markets.SearchStats{Words: int(raw.Words), WordsBefore: int(raw.WordsBefore)}
	if raw.Avg != nil {
		st.Avg = int(math.Round(*raw.Avg))
	}
	if raw.AvgBefore != nil {
		st.AvgBefore = int(math.Round(*raw.AvgBefore))
	}
	return st, nil
}

func isoDay(t time.Time) string { return t.Format(time.DateOnly) }

// NicheQueries reads niche path's search queries and word forms in 30 days to
// yesterday (ozon_category report=keywords).
func (m MCP) NicheQueries(ctx context.Context, path string) ([]markets.NicheQuery, []markets.WordForms, error) {
	var raw struct {
		Queries []struct {
			Word  string `json:"word"`
			Count int    `json:"count"`
			Items int    `json:"items_count"`
		} `json:"queries"`
		Words []struct {
			Word  string   `json:"word"`
			Forms []string `json:"words"`
		} `json:"words"`
	}
	if err := m.call(ctx, "ozon_category", map[string]any{"path": path, "report": "keywords"}, &raw); err != nil {
		return nil, nil, err
	}
	qs := make([]markets.NicheQuery, 0, len(raw.Queries))
	for _, q := range raw.Queries {
		qs = append(qs, markets.NicheQuery{Text: q.Word, Count: q.Count, Items: q.Items})
	}
	ws := make([]markets.WordForms, 0, len(raw.Words))
	for _, w := range raw.Words {
		ws = append(ws, markets.WordForms{Word: w.Word, Forms: w.Forms})
	}
	return qs, ws, nil
}

// NicheProducts reads niche path's products by revenue in 30 days to
// yesterday (ozon_category report=products, до 500 за вызов): фото, видео, отзывы.
func (m MCP) NicheProducts(ctx context.Context, path string, limit int) ([]markets.NicheProduct, error) {
	var raw struct {
		Data []struct {
			ID       int64   `json:"id"`
			Name     string  `json:"name"`
			Seller   string  `json:"seller"`
			Revenue  float64 `json:"revenue"`
			Price    float64 `json:"final_price"`
			Rating   float64 `json:"rating"`
			Comments int     `json:"comments"`
			Pics     int     `json:"picscount"`
			Video    int     `json:"hasvideo"`
		} `json:"data"`
	}
	if err := m.call(ctx, "ozon_category", map[string]any{"path": path, "report": "products", "limit": limit}, &raw); err != nil {
		return nil, err
	}
	out := make([]markets.NicheProduct, 0, len(raw.Data))
	for _, p := range raw.Data {
		out = append(out, markets.NicheProduct{SKU: p.ID, Name: p.Name, Seller: p.Seller, Revenue: p.Revenue, Price: p.Price,
			Rating: p.Rating, Comments: p.Comments, Photos: p.Pics, Video: p.Video > 0})
	}
	return out, nil
}

// NicheBrands reads niche path's brands in 30 days to yesterday (ozon_category
// report=brands, до 200 по выручке, замер 14.11 — 7 с, 240 КБ).
func (m MCP) NicheBrands(ctx context.Context, path string) ([]string, error) {
	var raw struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := m.call(ctx, "ozon_category", map[string]any{"path": path, "report": "brands"}, &raw); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(raw.Data))
	for _, b := range raw.Data {
		out = append(out, b.Name)
	}
	return out, nil
}

// call calls tool with args, the tool's text JSON goes into out; обрыв и 502/504 повторяются.
// ponytail: сессия на каждый вызов — три лишних коротких запроса (initialize,
// уведомление, закрытие; квоту не тратят); потолок — частые вызовы подряд,
// апгрейд — одна сессия на проверку.
func (m MCP) call(ctx context.Context, tool string, args map[string]any, out any) error {
	for try := 0; ; try++ {
		err := m.callOnce(ctx, tool, args, out)
		if m.SingleAttempt || !errors.Is(err, ErrDropped) || try == retries || ctx.Err() != nil { // занятый MPStats повторяется, как в REST (ревью #621)
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(try+1) * time.Second):
		}
	}
}

// callOnce opens a session, calls tool and closes the session.
func (m MCP) callOnce(ctx context.Context, tool string, args map[string]any, out any) error {
	s, err := m.open(ctx)
	if err != nil {
		return err
	}
	if m.Tries != nil {
		m.Tries.Add(1)
	}
	defer s.close()
	body, _, err := s.post(map[string]any{"id": 2, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	if err != nil {
		return err
	}
	var res toolAnswer
	if err := rpcResult(bytes.NewReader(body), 2, &res); err != nil {
		return err
	}
	return res.decode(out)
}

// mcpSession — открытая сессия MCP: адрес с ключом и Mcp-Session-Id.
type mcpSession struct {
	singleAttempt bool
	ctx           context.Context
	client        *http.Client
	target        string
	sid           string
}

// open checks the address, then initialize → Mcp-Session-Id → notifications/initialized.
func (m MCP) open(ctx context.Context) (*mcpSession, error) {
	if !safeForKey(m.URL) {
		return nil, ErrInsecureURL
	}
	u, err := url.Parse(m.URL)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("token", m.Token)
	u.RawQuery = q.Encode()
	client := &http.Client{Timeout: 90 * time.Second} // ключевые слова ниши — 8 с, запас на загруженный MPStats
	if m.HTTP != nil {
		cp := *m.HTTP
		client = &cp
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrRedirect } // ключ — только на URL
	s := &mcpSession{singleAttempt: m.SingleAttempt, ctx: ctx, client: client, target: u.String()}
	body, h, err := s.post(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "kb-desktop", "version": "1"}}})
	if err != nil {
		return nil, err
	}
	if err := rpcResult(bytes.NewReader(body), 1, &json.RawMessage{}); err != nil {
		return nil, err
	}
	s.sid = h.Get("Mcp-Session-Id")
	if _, _, err := s.post(map[string]any{"method": "notifications/initialized"}); err != nil {
		return nil, err
	}
	return s, nil
}

// close ends the session on the server (DELETE с Mcp-Session-Id): иначе сессии
// копятся до таймаута сервера (ревью #621). Отказ закрытия проверку не портит.
func (s *mcpSession) close() {
	if s.sid == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, s.target, nil)
	if err != nil {
		return
	}
	req.Header.Set("Mcp-Session-Id", s.sid)
	if resp, err := s.client.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

// post sends one JSON-RPC message; ответ 2xx — тело и заголовки, иначе причина.
func (s *mcpSession) post(msg map[string]any) ([]byte, http.Header, error) {
	msg["jsonrpc"] = "2.0"
	b, err := json.Marshal(msg)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(s.ctx, http.MethodPost, s.target, bytes.NewReader(b))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if s.sid != "" {
		req.Header.Set("Mcp-Session-Id", s.sid)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, nil, transportErr(s.ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 { // уведомление — 202
		return nil, nil, statusErr(resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPBody+1))
	if err != nil {
		if s.ctx.Err() != nil {
			return nil, nil, s.ctx.Err()
		}
		if s.singleAttempt && errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, ErrTimeout
		}
		return nil, nil, ErrDropped
	}
	if len(data) > maxMCPBody { // обрезанный ответ выглядел бы как «ответа нет» (ревью #621)
		return nil, nil, fmt.Errorf("ответ MPStats больше %d МБ — окно его не читает", maxMCPBody>>20)
	}
	return data, resp.Header, nil
}

// toolAnswer — результат tools/call: текст инструмента и признак ошибки.
type toolAnswer struct {
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// decode puts the tool's JSON text into out and recognizes known tool refusals.
func (a toolAnswer) decode(out any) error {
	if len(a.Content) == 0 || strings.TrimSpace(a.Content[0].Text) == "" {
		return ErrNotFound
	}
	text := a.Content[0].Text
	if a.IsError {
		switch {
		case strings.Contains(text, "not_found"): // ответ ozon_sku для незнакомого товара
			return ErrNotFound
		case strings.Contains(strings.ToLower(text), "лимит тарифа исчерпан"):
			// ponytail: распознаем известную формулировку. Используем код ошибки, когда MPStats добавит его в ответ инструмента.
			return ErrQuota
		}
		return fmt.Errorf("MPStats: %s", clip(text, 200))
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		return fmt.Errorf("MPStats ответил не так, как ожидалось: %s", clip(text, 120))
	}
	return nil
}

// rpcResult finds the JSON-RPC answer id in a JSON or SSE body and decodes its result.
func rpcResult(body io.Reader, id int, out any) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return ErrDropped
	}
	msgs := [][]byte{data}
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) { // SSE: строки «data: {…}»
		msgs = nil
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(nil, maxMCPBody)
		for sc.Scan() {
			if line, ok := bytes.CutPrefix(sc.Bytes(), []byte("data:")); ok {
				msgs = append(msgs, bytes.Clone(bytes.TrimSpace(line)))
			}
		}
	}
	for _, b := range msgs {
		var msg struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(b, &msg) != nil || msg.ID != id {
			continue
		}
		if msg.Error != nil {
			return fmt.Errorf("MPStats: %s", clip(msg.Error.Message, 200))
		}
		return json.Unmarshal(msg.Result, out)
	}
	return errors.New("MPStats не прислал ответа")
}

// clip shortens s to n runes for an error message.
func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// Comments reads sku's reviews (ozon_sku report=comments, замер 17.11:
// [{date, valuation, likes, text}], текст бывает пустым). Период MPStats
// не ограничивает — отдается все, что есть.
func (m MCP) Comments(ctx context.Context, sku int64) ([]markets.Review, error) {
	var rows []struct {
		Date      string  `json:"date"`
		Valuation float64 `json:"valuation"`
		Text      string  `json:"text"`
	}
	if err := m.call(ctx, "ozon_sku", map[string]any{"sku": sku, "report": "comments"}, &rows); err != nil {
		return nil, err
	}
	out := make([]markets.Review, 0, len(rows))
	for _, r := range rows {
		d, err := time.Parse(time.DateOnly, r.Date)
		if err != nil {
			return nil, fmt.Errorf("MPStats: дата отзыва %q не ГГГГ-ММ-ДД", clip(r.Date, 20))
		}
		out = append(out, markets.Review{Day: d, Rating: int(math.Round(r.Valuation)), Text: r.Text})
	}
	return out, nil
}
