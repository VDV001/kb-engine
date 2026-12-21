package ozonads

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestReportOrderVariantsAndUnknowns(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, fields, values string
		orders               uint64
		sold                 *uint64
		unknown              bool
		carts                *uint64
	}{
		{"units", "Продажи, шт.;Продажи, ₽;В корзину", "2;400;0", 0, new(uint64(2)), true, new(uint64(0))},
		{"qualified", "Заказы (шт.);Сумма заказов, ₽;Добавления в корзину", "3;400;5", 3, nil, false, new(uint64(5))},
		{"model only", "Заказы модели;Продажи, ₽", "8;400", 0, nil, true, nil},
		{"empty cells", "Заказы;Продажи, ₽;В корзину", "—;400;", 0, nil, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := parseCSV(fmt.Appendf(nil, "SKU;Показы;Клики;Расход, ₽;%s\n101;100;10;30;%s\n", tc.fields, tc.values))
			if err != nil || len(rows) != 1 {
				t.Fatalf("rows = %+v, err = %v", rows, err)
			}
			row := rows[0]
			if row.Orders != tc.orders || row.OrdersUnavailable != tc.unknown || row.Sales.Kopecks() != 40_000 {
				t.Errorf("row = %+v", row)
			}
			if row.SoldUnits == nil && tc.sold != nil || row.SoldUnits != nil && (tc.sold == nil || *row.SoldUnits != *tc.sold) {
				t.Errorf("units = %v, want %v", row.SoldUnits, tc.sold)
			}
			if row.Carts == nil && tc.carts != nil || row.Carts != nil && (tc.carts == nil || *row.Carts != *tc.carts) {
				t.Errorf("carts = %v, want %v", row.Carts, tc.carts)
			}
		})
	}
	_, err := parseCSV([]byte("SKU;Показы;Клики;Расход;Заказы;Выручка\n101;100;10;30;unknown;400\n"))
	if err == nil {
		t.Fatal("malformed count was accepted")
	}
}

func TestReportRetailAndPromotedDRRAreSeparate(t *testing.T) {
	t.Parallel()
	report := "SKU;Показы;Клики;Расход;Продано товаров;Продажи в продвижении;ДРР в продвижении;ДРР;Добавление в корзину;Заказано на сумму\n" +
		"101;100;10;30;2;400;7,5%;2,5%;0;1200\n" +
		"102;100;10;0;0;—;—;0%;0;—\n"
	rows, err := parseCSV([]byte(report))
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
	got := rows[0]
	if !got.OrdersUnavailable || got.SoldUnits == nil || *got.SoldUnits != 2 ||
		got.ReportedDRR == nil || *got.ReportedDRR != 7.5 || got.OverallDRR == nil || *got.OverallDRR != 2.5 ||
		got.OverallSales == nil || got.OverallSales.Kopecks() != 120_000 {
		t.Errorf("metrics = %+v", got)
	}
	if !rows[1].SalesUnavailable || rows[1].ReportedDRR != nil || rows[1].OverallDRR == nil || *rows[1].OverallDRR != 0 {
		t.Errorf("missing and zero metrics conflated: %+v", rows[1])
	}
	rows, err = parseCSV([]byte("SKU;Показы;Клики;Расход;ДРР;Заказано на сумму;Общий ДРР\n101;100;10;30;7,5;1200;2,5\n"))
	if err != nil || len(rows) != 1 || !rows[0].SalesUnavailable || *rows[0].ReportedDRR != 7.5 || *rows[0].OverallDRR != 2.5 {
		t.Fatalf("historical report = %+v, err = %v", rows, err)
	}
	rows, err = parseCSV([]byte("SKU;Показы;Клики;Расход;Продажи в продвижении;ДРР\n101;100;10;30;400;2,5\n"))
	if err != nil || len(rows) != 1 || rows[0].OverallDRR == nil || *rows[0].OverallDRR != 2.5 ||
		rows[0].ReportedDRR != nil || rows[0].SalesUnavailable || rows[0].Sales.Kopecks() != 40_000 {
		t.Fatalf("current cabinet labels = %+v, err = %v", rows, err)
	}
}

func TestReportAddsDirectAndModelAttribution(t *testing.T) {
	t.Parallel()
	report := "SKU;Показы;Клики;Расход;Продано товаров;Продажи в продвижении, ₽;Продано товаров модели;Продажи в продвижении с заказов модели, ₽;ДРР в продвижении, %;ДРР, %\n" +
		"101;300;120;40;0;0;1;64;62,5;20\n" +
		"102;300;120;40;2;250;3;150;10;3\n" +
		"103;300;120;40;0;0;0;0;—;0\n" +
		"104;300;120;40;0;0;—;—;62,5;20\n"
	rows, err := parseCSV([]byte(report))
	if err != nil || len(rows) != 4 {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
	for i, want := range []struct {
		units uint64
		sales int64
	}{{1, 6400}, {5, 40000}, {0, 0}} {
		row := rows[i]
		if row.SalesUnavailable || row.Sales.Kopecks() != want.sales || row.SoldUnits == nil || *row.SoldUnits != want.units {
			t.Errorf("row %d = %+v, want %d units and %d kopecks", i, row, want.units, want.sales)
		}
	}
	if row := rows[0]; !row.OrdersUnavailable || row.ModelSales == nil || row.ModelSales.Kopecks() != 6400 ||
		row.ReportedDRR == nil || *row.ReportedDRR != 62.5 || row.OverallDRR == nil || *row.OverallDRR != 20 {
		t.Errorf("attribution and ratios = %+v", row)
	}
	if row := rows[3]; !row.SalesUnavailable || row.SoldUnits != nil {
		t.Errorf("missing model columns silently counted as zero: %+v", row)
	}

	rows, err = parseCSV([]byte("SKU;Показы;Клики;Расход;Заказы;Выручка, Р;Заказы модели;Выручка с заказов модели, Р;ДРР, %\n101;300;120;40;0;0;1;64;62,5\n"))
	if err != nil || len(rows) != 1 {
		t.Fatalf("legacy rows = %+v, err = %v", rows, err)
	}
	row := rows[0]
	if row.SalesUnavailable || row.Sales.Kopecks() != 6400 || row.OrdersUnavailable || row.Orders != 0 ||
		row.ModelOrders == nil || *row.ModelOrders != 1 || row.SoldUnits != nil {
		t.Errorf("legacy model orders and units = %+v", row)
	}
}

func TestBidsReadPagedProductsAndBatchedCompetitive(t *testing.T) {
	t.Parallel()
	skus := make([]string, 201)
	for i := range skus {
		skus[i] = strconv.Itoa(1000 + i)
	}
	var pages, batches int
	client := Client{ClientID: "fixture", Secret: "fixture", HTTP: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		body := ""
		if r.URL.Path != "/api/client/token" && (r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture") {
			t.Fatalf("unexpected bid request: %s %s", r.Method, r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/client/token":
			body = `{"access_token":"fixture"}`
		case "/api/client/campaign/42/v2/products":
			pages++
			if q.Get("page") != strconv.Itoa(pages) || q.Get("pageSize") != "100" {
				t.Fatalf("pagination = %v", q)
			}
			products := make([]string, 0, 100)
			switch pages {
			case 1:
				for _, sku := range skus[:100] {
					products = append(products, fmt.Sprintf(`{"sku":%q,"bid":"5000000"}`, sku))
				}
			case 2:
				products = append(products, `{"sku":"1200","bid":"10999500"}`, `{"sku":"1199","bid":"0"}`)
			default:
				t.Fatal("unexpected product page")
			}
			body = `{"products":[` + strings.Join(products, ",") + ` ]}`
		case "/api/client/campaign/42/products/bids/competitive":
			batches++
			switch batches {
			case 1:
				if !slices.Equal(q["skus"], skus[:200]) {
					t.Fatal("wrong first batch")
				}
				body = `{"campaignId":"42","bids":[{"sku":"1000","bid":"11000000"},{"sku":"1001","bid":"0"}]}`
			case 2:
				if !slices.Equal(q["skus"], skus[200:]) {
					t.Fatal("wrong last batch")
				}
				return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(""))}, nil
			default:
				t.Fatal("unexpected competitive batch")
			}
		default:
			t.Fatalf("unexpected request: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	got := client.Bids(t.Context(), "42", append(skus, skus[0]))
	if !got.Members["1199"] || got.Members["1101"] || pages != 2 || batches != 2 || got.CurrentErr != nil || got.CompetitiveErr == nil ||
		got.Current["1000"] != "5" || got.Current["1200"] != "10.9995" || got.Current["1199"] != "" ||
		got.Competitive["1000"] != "11" || got.Competitive["1001"] != "" {
		t.Fatalf("pages=%d batches=%d result=%+v", pages, batches, got)
	}
}

func TestRejectAmbiguousSpend(t *testing.T) {
	for _, csv := range []string{
		"SKU;Показы;Клики;Расход, ₽;Расход, ₽\n101;100;1;10;20\n",
		"SKU;Показы;Клики;Расход, ₽\n101;100;1;10\nИтого;100;1;20\n",
	} {
		if _, err := parseCSV([]byte(csv)); err == nil {
			t.Fatal("ambiguous spend accepted")
		}
	}
}

func TestCampaignHeaderAndSpendInKopecks(t *testing.T) {
	data := []byte(";Кампания №42\nSKU;Показы;Клики;Расход, ₽\n101;100;1;10,01\n102;0;0;0,02\nИтого;100;1;10,03\n")
	if _, err := parseCampaignCSV(data, reportScope{campaign: "43"}); err == nil {
		t.Fatal("wrong campaign accepted")
	}
	rows, err := parseCampaignCSV(data, reportScope{campaign: "42"})
	if err != nil || len(rows) != 2 || rows[0].Spend.Kopecks() != 1001 || rows[1].Spend.Kopecks() != 2 {
		t.Fatalf("spend mismatch: %v", err)
	}
}

func TestMembershipDoesNotTreatMissingBidsAsAbsence(t *testing.T) {
	snapshot := BidSnapshot{Members: map[string]bool{"42": true}}
	if p := snapshot.Membership("42"); p == nil || !*p {
		t.Fatal("member missing")
	}
	if p := snapshot.Membership("43"); p == nil || *p {
		t.Fatal("non-member included")
	}
	snapshot.CurrentErr = io.ErrUnexpectedEOF
	if snapshot.Membership("43") != nil {
		t.Fatal("partial list cannot prove absence")
	}
	if (BidSnapshot{}).Membership("43") != nil {
		t.Fatal("absent list cannot prove absence")
	}
}

func TestResumeChecksCampaignAndPeriodInExport(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		valid        bool
	}{
		{"real format", "Кампания по продвижению товаров № 42, период 01.10.2026-03.10.2026", true},
		{"other campaign", "Кампания по продвижению товаров № 43, период 01.10.2026-03.10.2026", false},
		{"other start", "Кампания по продвижению товаров № 42, период 02.10.2026-03.10.2026", false},
		{"other end", "Кампания №42, период 01.10.2026–04.10.2026", false},
		{"legacy", "Кампания №42", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Client{ClientID: "client", Secret: "fixture", HTTP: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/client/token":
					return response(200, `{"access_token":"fixture"}`), nil
				case "/api/client/statistics/job-42":
					return response(200, `{"state":"OK"}`), nil
				case "/api/client/statistics/report":
					return response(200, ";"+tc.header+"\nsku;Показы;Клики;Расход, ₽, с НДС\n101;10;1;2,01\nВсего;10;1;2,01\n"), nil
				default:
					t.Fatalf("unexpected path %s", r.URL.Path)
					return nil, nil
				}
			})}}
			rows, err := c.ResumeReport(t.Context(), "42", "2026-10-01", "2026-10-03", "job-42", nil)
			if (err == nil) != tc.valid || tc.valid && len(rows) != 1 || !tc.valid && rows != nil {
				t.Fatalf("rows=%d error=%v", len(rows), err)
			}
		})
	}
}
