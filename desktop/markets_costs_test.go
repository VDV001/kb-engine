package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

func TestRowsWithMoneyFillsUnitExpensesOnlyForCompletePeriods(t *testing.T) {
	t.Parallel()
	acc := []markets.OzonAccrual{
		{SKU: "11", Kind: markets.AccrualSale, Qty: 1, Amount: domain.NewMoney(100000)},
		{SKU: "11", Kind: markets.AccrualCommission, Amount: domain.NewMoney(-15000)},
	}
	for _, tc := range []struct {
		name string
		view shopView
		want bool
	}{
		{name: "complete", want: true},
		{name: "gap", view: shopView{Gaps: []string{"часть периода недоступна"}}},
		{name: "finance unavailable", view: shopView{Economy: &economyView{Err: "начисления недоступны"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.view.Products = []shopRow{{SKU: "11"}}
			rowsWithMoney(&tc.view, acc, nil)
			commission, ok := tc.view.Products[0].UnitExpenses["commission"]
			if ok != tc.want || (ok && commission != 15) {
				t.Fatalf("commission = %v (present %v), want present %v", commission, ok, tc.want)
			}
		})
	}
}

func TestOzonShopShowsSavedCostsForPaddedArticles(t *testing.T) {
	settings, _, _ := newServerSettings(t)
	cabinet, err := settings.AddOzon("Fixture", "42", "fake-key", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settings.SetCost(cabinet.ID, "  article-11  ", "125,50"); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.SetCost(cabinet.ID, "article-22", "260"); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	load := shopLoad{
		Name: "Fixture", From: at, To: at, Now: at,
		Stock: []markets.OzonStock{
			{SKU: "11", Article: "  article-11  ", Name: "Item with accruals", Qty: 1},
			{SKU: "22", Article: "\u00a0article-22 ", Name: "Item without accruals", Qty: 1},
		},
		Acc: []markets.OzonAccrual{
			{SKU: "11", Kind: markets.AccrualSale, Qty: 1, Amount: domain.NewMoney(30000)},
		},
	}
	view, err := settings.shopFor(cabinet.ID, load, at, at)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Products) != 2 {
		t.Fatalf("got %d products, want 2", len(view.Products))
	}
	wantCosts := map[string]float64{"11": 125.50, "22": 260}
	for _, product := range view.Products {
		if product.Money == nil || !product.Money.HasCost || product.Money.UnitCost != wantCosts[product.SKU] {
			t.Errorf("SKU %s saved cost = %+v, want %.2f", product.SKU, product.Money, wantCosts[product.SKU])
		}
		if want := "article-" + product.SKU; product.Article != want {
			t.Errorf("article = %q, want %q for cost actions", product.Article, want)
		}
	}
}

// Себестоимость (#580): файлом или вводом, по артикулу, у каждого кабинета своя;
// «Магазин» кабинета считает на счет и прибыль товара до рекламы.
func TestMarketsCosts(t *testing.T) {
	s, _, _ := newServerSettings(t)
	row, err := s.AddOzon("Тестовый магазин", "42", "k-1", false)
	if err != nil {
		t.Fatal(err)
	}
	csv := filepath.Join(t.TempDir(), "costs.csv")
	if err := os.WriteFile(csv, []byte("Артикул;Себестоимость\n100_46;350\n300_M;дорого\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	imp, err := s.ImportCosts(row.ID, csv)
	if err != nil || imp.Read != 1 || len(imp.Problems) != 1 || imp.Problems[0].Row != 3 {
		t.Fatalf("import = %+v, %v", imp, err)
	}
	if _, err := s.SetCost(row.ID, "100_46", "400"); err != nil { // ввод в карточке поверх файла
		t.Fatal(err)
	}
	if _, err := s.SetCost(row.ID, "200_L", "минус"); err == nil {
		t.Error("a cost that is not a number saved")
	}
	if _, err := s.SetCost("нет-такого", "100_46", "400"); err == nil {
		t.Error("a cost for an unknown cabinet saved")
	}
	srv := fakeOzon(t)
	v, err := s.ozonShop(context.Background(), srv.URL, srv.Client(), row.ID, time.Date(2026, 11, 13, 15, 0, 0, 0, time.Local), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Брюки: продажа 12.11 — на счет 462,50, себестоимость 400, прибыль 62,50.
	p := v.Products[0]
	if p.SKU != "11" || p.Money == nil || p.Money.Units != 1 || p.Money.Total != 462.5 || !p.Money.HasCost || p.Money.Cost != 400 ||
		p.OnAccount != 462.5 || p.Profit == nil || *p.Profit != 62.5 {
		t.Errorf("trousers = %+v, money %+v", p, p.Money)
	}
	// Пижама без начислений и без себестоимости: прибыли нет, а не ноль.
	if q := v.Products[1]; q.Profit != nil {
		t.Errorf("pajamas profit = %v, want none", *q.Profit)
	}
	// Себестоимость живет рядом с настройками и переживает перезапуск; ключей там нет.
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(s.path), "costs.json"))
	if err != nil || !strings.Contains(string(raw), "100_46") || strings.Contains(string(raw), "k-1") {
		t.Errorf("costs.json = %s, %v", raw, err)
	}
	if _, err := s.SetCost(row.ID, "100_46", ""); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.costsOf(row.ID); len(c) != 0 {
		t.Errorf("costs after clearing = %v", c)
	}
}

// Ревью #598: себестоимость не ломает загрузку и видна без начислений; ввод
// отдает сохраненное значение; файл отдает принятые артикулы.
func TestMarketsCosts_review598(t *testing.T) {
	s, _, _ := newServerSettings(t)
	row, err := s.AddOzon("Тестовый магазин", "42", "k-1", false)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := s.SetCost(row.ID, "100_46", "480 руб"); err != nil || v != 480 {
		t.Errorf("SetCost = %v, %v; want the stored 480", v, err)
	}
	csv := filepath.Join(t.TempDir(), "costs.csv")
	if err := os.WriteFile(csv, []byte("Артикул;Себестоимость\n300_M;250\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if imp, err := s.ImportCosts(row.ID, csv); err != nil || imp.Costs["300_M"] != 250 {
		t.Errorf("import = %+v, %v; want the accepted costs back", imp, err)
	}
	srv := fakeOzon(t)
	now := time.Date(2026, 11, 13, 15, 0, 0, 0, time.Local)
	// Начисления не загрузились — себестоимость товара все равно видна.
	noFin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/finance/accrual/by-day" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		srv.Config.Handler.ServeHTTP(w, r)
	}))
	defer noFin.Close()
	v, err := s.ozonShop(context.Background(), noFin.URL, noFin.Client(), row.ID, now, nil)
	if err != nil || v.Products[0].Money == nil || v.Products[0].Money.UnitCost != 480 {
		t.Errorf("without accruals: err %v, money %+v", err, v.Products[0].Money)
	}
	// Испорченный costs.json — товары есть, причина названа.
	if err := os.WriteFile(filepath.Join(filepath.Dir(s.path), "costs.json"), []byte("{не json"), 0o600); err != nil {
		t.Fatal(err)
	}
	v, err = s.ozonShop(context.Background(), srv.URL, srv.Client(), row.ID, now, nil)
	if err != nil || len(v.Products) != 2 || !strings.Contains(v.CostsErr, "себестоимость") {
		t.Errorf("broken costs.json: err %v, products %d, costsErr %q", err, len(v.Products), v.CostsErr)
	}
}
