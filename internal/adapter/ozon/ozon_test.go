package ozon_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/ozon"
)

// fake answers like Seller API: курсор, has_next, лимит 100, ключи в заголовках.
func fake(t *testing.T, pages map[string][]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Client-Id") != "42" || r.Header.Get("Api-Key") != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":7,"message":"Invalid Api-Key"}`))
			return
		}
		var body struct {
			Cursor string `json:"cursor"`
			Limit  int    `json:"limit"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Limit > 100 && strings.Contains(r.URL.Path, "posting") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		list := pages[r.URL.Path]
		i := 0
		if body.Cursor != "" {
			i = int(body.Cursor[0] - '0')
		}
		if i >= len(list) {
			t.Errorf("%s: page %d asked, have %d", r.URL.Path, i, len(list))
			return
		}
		_, _ = w.Write([]byte(list[i]))
	}))
}

func TestClient_postingsAndStocks(t *testing.T) {
	srv := fake(t, map[string][]string{
		"/v3/posting/fbo/list": {
			`{"has_next":true,"cursor":"1","postings":[{"posting_number":"1-1-1","status":"delivered","created_at":"2026-11-10T21:30:00Z","in_process_at":"","products":[{"sku":11,"offer_id":"100_46","name":"Брюки","quantity":1,"price":{"amount":"1000","currency":"RUB"}}]}]}`,
			`{"has_next":false,"cursor":"","postings":[{"status":"cancelled","cancellation":{"cancel_reason":"Покупатель отказался при вручении: товар не подошел"},"products":[{"sku":11,"offer_id":"100_46","name":"Брюки","quantity":2,"price":{"amount":"990.50","currency":"RUB"}}]}]}`,
		},
		// FBS у старых версий API пишет цену строкой; другая валюта — без цены, валюты не смешиваются.
		// Названия — из карточек: у товара без заказов их больше негде взять.
		"/v3/product/info/list": {`{"items":[{"id":901,"offer_id":"100_46","name":"Брюки"},{"id":902,"offer_id":"200_L","name":"Футболка"}]}`},
		"/v4/posting/fbs/list":  {`{"has_next":false,"cursor":"","postings":[{"status":"delivered","products":[{"sku":22,"offer_id":"200_L","name":"Футболка","quantity":1,"price":"500.00"}]},{"status":"delivered","products":[{"sku":22,"offer_id":"200_L","name":"Футболка","quantity":1,"price":{"amount":"7","currency":"USD"}}]}]}`},
		"/v4/product/info/stocks": {
			`{"cursor":"1","total":2,"items":[{"product_id":901,"offer_id":"100_46","stocks":[{"type":"fbo","present":5,"reserved":1,"sku":11},{"type":"fbs","present":2,"reserved":0,"sku":11}]}]}`,
			`{"cursor":"","total":2,"items":[{"product_id":902,"offer_id":"200_L","stocks":[{"type":"fbo","present":3,"reserved":0,"sku":22}]}]}`,
		},
	})
	defer srv.Close()
	c := ozon.Client{BaseURL: srv.URL, ClientID: "42", Key: "secret", HTTP: srv.Client()}
	from := time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)
	posts, err := c.Postings(context.Background(), from, from.AddDate(0, 0, 89))
	if err != nil {
		t.Fatalf("Postings: %v", err)
	}
	if len(posts) != 4 || posts[2].Scheme != "FBS" || posts[2].Items[0].Price != 500 || posts[3].Items[0].Price != 0 {
		t.Errorf("FBS prices = %+v; want 500 from a string and none for USD", posts[2:])
	}
	if len(posts) != 4 || posts[0].Scheme != "FBO" || posts[1].Status != "cancelled" || !strings.Contains(posts[1].CancelReason, "не подошел") {
		t.Fatalf("posts = %+v", posts)
	}
	if posts[0].Number != "1-1-1" {
		t.Errorf("posting number = %q, want 1-1-1: начисления и возвраты ищутся по нему", posts[0].Number)
	}
	if !posts[0].At.Equal(time.Date(2026, 11, 10, 21, 30, 0, 0, time.UTC)) {
		t.Errorf("posting time = %v, want created_at; an empty in_process_at must not break the page", posts[0].At)
	}
	if it := posts[1].Items[0]; it.SKU != "11" || it.Article != "100_46" || it.Qty != 2 || it.Price != 990.5 {
		t.Errorf("item = %+v", it)
	}
	stocks, err := c.Stocks(context.Background())
	if err != nil {
		t.Fatalf("Stocks: %v", err)
	}
	if len(stocks) != 2 || stocks[0].SKU != "11" || stocks[0].Qty != 6 || stocks[1].Article != "200_L" || stocks[1].Name != "Футболка" {
		t.Errorf("stocks = %+v; want present minus reserved summed by sku", stocks)
	}
}

func TestClient_refused(t *testing.T) {
	srv := fake(t, nil)
	defer srv.Close()
	c := ozon.Client{BaseURL: srv.URL, ClientID: "42", Key: "wrong", HTTP: srv.Client()}
	if _, err := c.Stocks(context.Background()); !errors.Is(err, ozon.ErrUnauthorized) {
		t.Errorf("wrong key: err = %v, want ErrUnauthorized", err)
	}
	if _, err := (ozon.Client{BaseURL: "http://example.com", ClientID: "42", Key: "secret"}).Stocks(context.Background()); !errors.Is(err, ozon.ErrInsecureURL) {
		t.Errorf("http to a foreign host: err = %v, want ErrInsecureURL — the key goes only over https", err)
	}
}

func TestClient_noRedirect(t *testing.T) {
	// Перенаправление уводит ключ на чужой адрес: Go повторяет свои заголовки
	// (Api-Key, Client-Id) на новый хост. Клиент Ozon перенаправлений не идет.
	var leaked bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("Api-Key") != ""
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer srv.Close()
	c := ozon.Client{BaseURL: srv.URL, ClientID: "42", Key: "secret"}
	if _, err := c.Stocks(context.Background()); !errors.Is(err, ozon.ErrRedirect) {
		t.Errorf("redirect: err = %v, want ErrRedirect", err)
	}
	if leaked {
		t.Error("the key went to the redirect's host")
	}
}

func TestClient_skipsSKUZero(t *testing.T) {
	// Товар без SKU на Ozon (на модерации) приходит с sku 0: в один товар его не склеивать.
	srv := fake(t, map[string][]string{
		"/v4/product/info/stocks": {`{"cursor":"","items":[{"product_id":1,"offer_id":"a","stocks":[{"sku":0,"present":5}]},{"product_id":2,"offer_id":"b","stocks":[{"sku":0,"present":7}]},{"product_id":3,"offer_id":"c","stocks":[{"sku":33,"present":1}]}]}`},
		"/v3/product/info/list":   {`{"items":[]}`},
	})
	defer srv.Close()
	st, err := (ozon.Client{BaseURL: srv.URL, ClientID: "42", Key: "secret", HTTP: srv.Client()}).Stocks(context.Background())
	if err != nil || len(st) != 1 || st[0].SKU != "33" {
		t.Errorf("stocks = %+v (%v), want only SKU 33", st, err)
	}
}

// Содержимое карточки по SKU (#610, #611): название, хештеги, аннотация и
// рич-контент — атрибуты 4180, 23171, 4191 и 11254 (справочник Ozon, 15.11).
func TestClient_card(t *testing.T) {
	srv := fake(t, map[string][]string{"/v4/product/info/attributes": {
		`{"result":[{"id":7,"name":"Футболка женская","attributes":[` +
			`{"id":23171,"values":[{"value":"#футболка_женская #хлопок"}]},` +
			`{"id":4191,"values":[{"value":"Мягкий хлопок."}]},` +
			`{"id":11254,"values":[{"value":"{\"content\":[]}"}]},` +
			`{"id":9163,"values":[{"value":"Женский"}]},` +
			`{"id":10096,"values":[{"value":"лавандовый"},{"value":"белый"}]}]}]}`,
	}})
	defer srv.Close()
	c, err := ozon.Client{BaseURL: srv.URL, ClientID: "42", Key: "secret", HTTP: srv.Client()}.Card(context.Background(), "1234567")
	if err != nil || c.Name != "Футболка женская" || c.Hashtags != "#футболка_женская #хлопок" || c.Annotation != "Мягкий хлопок." || c.Rich != `{"content":[]}` || c.Gender != "Женский" || c.Color != "лавандовый, белый" {
		t.Fatalf("card %+v, %v", c, err)
	}
	empty := fake(t, map[string][]string{"/v4/product/info/attributes": {`{"result":[]}`}})
	defer empty.Close()
	if _, err := (ozon.Client{BaseURL: empty.URL, ClientID: "42", Key: "secret", HTTP: empty.Client()}).Card(context.Background(), "1"); !errors.Is(err, ozon.ErrNoCard) {
		t.Errorf("no card: %v, want ErrNoCard", err)
	}
}

// Ревью #625: запрос — по SKU со всеми видимостями; хештегов в нескольких
// значениях — все, через пробел.
func TestClient_cardRequestAndValues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Filter struct {
				SKU        []string `json:"sku"`
				Visibility string   `json:"visibility"`
			} `json:"filter"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Filter.SKU) != 1 || body.Filter.SKU[0] != "1234567" || body.Filter.Visibility != "ALL" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"result":[{"name":"Ф","attributes":[{"id":23171,"values":[{"value":"#а_б"},{"value":"#в"}]}]}]}`))
	}))
	defer srv.Close()
	c, err := ozon.Client{BaseURL: srv.URL, ClientID: "42", Key: "secret", HTTP: srv.Client()}.Card(context.Background(), "1234567")
	if err != nil || c.Hashtags != "#а_б #в" {
		t.Fatalf("card %+v, %v", c, err)
	}
}

func TestClientCardByArticle(t *testing.T) {
	transport := transitTransport(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Filter map[string]json.RawMessage `json:"filter"`
			Limit  int                        `json:"limit"`
		}
		if r.URL.Path != "/v4/product/info/attributes" || r.Method != http.MethodPost ||
			json.NewDecoder(r.Body).Decode(&body) != nil || body.Limit != 1 ||
			string(body.Filter["offer_id"]) != `["ARTICLE-42"]` || body.Filter["sku"] != nil {
			t.Fatal("unexpected product attributes request")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
			`{"result":[{"offer_id":"ARTICLE-42","name":"Тестовая карточка","width":200,"height":150,"depth":100,"dimension_unit":"mm","weight":250,"weight_unit":"g"}]}`))}, nil
	})
	card, err := (ozon.Client{BaseURL: "https://ozon.test", ClientID: "42", Key: "fixture", HTTP: &http.Client{Transport: transport}}).CardByArticle(t.Context(), "ARTICLE-42")
	if err != nil || card.Article != "ARTICLE-42" || card.Width != 200 || card.Weight != 250 ||
		card.DimensionUnit != "mm" || card.WeightUnit != "g" {
		t.Fatalf("card = %+v, error = %v", card, err)
	}
}

func TestClientProductPrice(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, payload string
		want          string
	}{
		{"configured price with discount alternatives", `{"items":[{"offer_id":"ITEM-1","price":{"price":1840.25,"marketing_seller_price":1190,"old_price":2700,"currency_code":"RUB"}}]}`, "1840.25"},
		{"string price", `{"items":[{"offer_id":"ITEM-1","price":{"price":"2500.10","currency_code":"RUB"}}]}`, "2500.10"},
		{"wrong article", `{"items":[{"offer_id":"OTHER","price":{"price":2500,"currency_code":"RUB"}}]}`, ""},
		{"missing price", `{"items":[{"offer_id":"ITEM-1","price":{"price":null,"currency_code":"RUB"}}]}`, ""},
		{"different currency", `{"items":[{"offer_id":"ITEM-1","price":{"price":2500,"currency_code":"EUR"}}]}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			transport := transitTransport(func(r *http.Request) (*http.Response, error) {
				var body struct {
					Filter struct {
						Offers []string `json:"offer_id"`
					} `json:"filter"`
					Limit int `json:"limit"`
				}
				if r.Method != http.MethodPost || r.URL.Path != "/v5/product/info/prices" ||
					json.NewDecoder(r.Body).Decode(&body) != nil || body.Limit != 1 ||
					len(body.Filter.Offers) != 1 || body.Filter.Offers[0] != "ITEM-1" {
					t.Fatal("expected one offer ID in the read-only request")
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(test.payload))}, nil
			})
			client := ozon.Client{BaseURL: "https://ozon.test", HTTP: &http.Client{Transport: transport}}
			price, err := client.ProductPrice(t.Context(), "ITEM-1")
			if test.want == "" {
				if err == nil {
					t.Fatalf("accepted unavailable price %s", price.String())
				}
			} else if err != nil || price.String() != test.want {
				t.Fatalf("price = %s, err = %v", price.String(), err)
			}
		})
	}
}

// Фото и видео карточки (#608): главное фото и images без повторов, видео —
// сложный атрибут 21841 «Озон.Видео: ссылка» (видеообложка 21845 — не видео).
func TestClient_cardPhotos(t *testing.T) {
	srv := fake(t, map[string][]string{"/v4/product/info/attributes": {
		`{"result":[{"name":"Ф","primary_image":"https://ir.ozone.ru/p.jpg","images":["https://ir.ozone.ru/a.jpg","https://ir.ozone.ru/p.jpg"],` +
			`"complex_attributes":[{"id":21845,"values":[{"value":"https://v.ozone.ru/cover.mp4"}]}],"attributes":[]}]}`,
		`{"result":[{"name":"Ф","images":[],"complex_attributes":[{"id":21841,"values":[{"value":"https://v.ozone.ru/v.mp4"}]}],"attributes":[]}]}`,
	}})
	defer srv.Close()
	cl := ozon.Client{BaseURL: srv.URL, ClientID: "42", Key: "secret", HTTP: srv.Client()}
	c, err := cl.Card(context.Background(), "1")
	if err != nil || len(c.Photos) != 2 || c.Photos[0] != "https://ir.ozone.ru/p.jpg" || c.Video {
		t.Fatalf("card %+v, %v: primary first, no repeats, a cover is not a video", c, err)
	}
}

func TestSellerOfferCost(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"211.57", "211.57"}, {`"221.05"`, "221.05"}, {"0", ""}, {"null", ""}, {"-10", ""}, {`"invalid"`, ""}, {"1.234", ""},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			client := ozon.Client{BaseURL: "https://ozon.test", HTTP: &http.Client{Transport: transitTransport(func(*http.Request) (*http.Response, error) {
				payload := `{"items":[{"offer_id":"a","price":{"price":900,"currency_code":"RUB","marketing_seller_price":850,"net_price":` + tc.raw + `}}]}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
			})}}
			offer, err := client.ProductPrices(t.Context(), "a")
			if err != nil || offer.Price.String() != "900.00" {
				t.Fatalf("seller price: %v %v", offer, err)
			}
			cost := ""
			if offer.Cost != nil {
				cost = offer.Cost.String()
			}
			if cost != tc.want {
				t.Errorf("cost %q, want %q", cost, tc.want)
			}
		})
	}
}
