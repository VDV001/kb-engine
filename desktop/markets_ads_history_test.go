package main

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

type observedAdsHistory struct {
	BidSnapshots []struct {
		At             time.Time `json:"at"`
		CurrentBid     string    `json:"currentBid"`
		CompetitiveBid string    `json:"competitiveBid"`
	} `json:"bidSnapshots"`
	DailyResults []struct {
		Date        string    `json:"date"`
		LoadedAt    time.Time `json:"loadedAt"`
		Impressions uint64    `json:"impressions"`
		Clicks      uint64    `json:"clicks"`
		Orders      *uint64   `json:"orders"`
		Spend       string    `json:"spend"`
		Sales       string    `json:"sales"`
		CTR         *float64  `json:"ctr"`
	} `json:"dailyResults"`
}

func adsHistoryFixture(t *testing.T, campaign, row, current, competitive string) checkEndpoints {
	t.Helper()
	path := "/api/client/campaign/" + campaign
	return checkEndpoints{HTTP: &http.Client{Transport: ozonAdsTestTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case "/api/client/token":
			body = `{"access_token":"fixture"}`
		case "/api/client/campaign":
			body = fmt.Sprintf(`{"list":[{"id":%q,"advObjectType":"SKU","paymentType":"CPC"}]}`, campaign)
		case "/api/client/statistics":
			body = `{"UUID":"fixture"}`
		case "/api/client/statistics/fixture":
			body = `{"state":"OK"}`
		case "/api/client/statistics/report":
			body = "SKU;Показы;Клики;Расход;Заказы;Продажи, ₽\n" + row + "\n"
		case path + "/v2/products":
			body = fmt.Sprintf(`{"products":[{"sku":"101","bid":%q}]}`, current)
		case path + "/products/bids/competitive":
			bids := "[]"
			if competitive != "" {
				bids = fmt.Sprintf(`[{"sku":"101","bid":%q}]`, competitive)
			}
			body = fmt.Sprintf(`{"campaignId":%q,"bids":%s}`, campaign, bids)
		default:
			t.Fatalf("unexpected request: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
}

// Decode the response as the renderer receives it to check its JSON shape.
func adsHistoryFromWindow(t *testing.T, settings *folderSettings, cabinet, campaign, sku string) observedAdsHistory {
	t.Helper()
	a := &App{settings: settings}
	value, err := a.MarketsOzonAdsHistory(cabinet, campaign, sku)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var history observedAdsHistory
	if err := json.Unmarshal(raw, &history); err != nil {
		t.Fatal(err)
	}
	return history
}

func reloadAdsSettings(t *testing.T, settings *folderSettings) *folderSettings {
	t.Helper()
	cfg, err := desktopconfig.Read(settings.path)
	if err != nil {
		t.Fatal(err)
	}
	reopened := &folderSettings{path: settings.path, home: settings.home, cfg: cfg}
	reopened.publish()
	return reopened
}

func TestOzonAdsHistoryReopensRatesAndDailyResults(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const cabinet = "ozads-observations"
	addAdsTestConnection(t, settings, cabinet)
	const date = "2026-11-03"
	first := time.Date(2026, 12, 5, 22, 0, 0, 0, time.UTC)
	fresh := first.Add(3 * time.Hour) // same Moscow day, different UTC day
	for _, input := range []struct {
		at                        time.Time
		row, current, competitive string
	}{
		{first, "101;100;10;30;2;400", "5000000", "6000000"},
		{fresh, "101;0;0;0;;0", "7000000", ""},
		{first, "101;100;10;40;9;750", "9000000", "8000000"},
	} {
		ep := adsHistoryFixture(t, "42", input.row, input.current, input.competitive)
		if _, err := settings.loadAdsReport(t.Context(), ep, cabinet, "42", date, date, func() time.Time { return input.at }); err != nil {
			t.Fatal(err)
		}
	}
	history := adsHistoryFromWindow(t, reloadAdsSettings(t, settings), cabinet, "42", "101")
	if len(history.BidSnapshots) != 1 || len(history.DailyResults) != 1 {
		t.Fatalf("want one observation in each series, history = %+v", history)
	}
	bid, day := history.BidSnapshots[0], history.DailyResults[0]
	if !bid.At.Equal(fresh) || bid.CurrentBid != "7" || bid.CompetitiveBid != "" {
		t.Errorf("latest rate snapshot = %+v", bid)
	}
	if day.Date != date || !day.LoadedAt.Equal(fresh) || day.Impressions != 0 || day.Clicks != 0 ||
		day.Spend != "0.00" || day.Sales != "0.00" || day.Orders != nil || day.CTR != nil {
		t.Errorf("daily result = %+v", day)
	}
}

func TestOzonAdsHistoryDoesNotAttributePeriodToOneDay(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const cabinet = "ozads-observations"
	addAdsTestConnection(t, settings, cabinet)
	ep := adsHistoryFixture(t, "42", "101;100;10;30;2;400", "5000000", "6000000")
	at := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	if _, err := settings.loadAdsReport(t.Context(), ep, cabinet, "42", "2026-11-01", "2026-11-03", func() time.Time { return at }); err != nil {
		t.Fatal(err)
	}
	history := adsHistoryFromWindow(t, reloadAdsSettings(t, settings), cabinet, "42", "101")
	if len(history.BidSnapshots) != 1 || !history.BidSnapshots[0].At.Equal(at) ||
		history.DailyResults == nil || len(history.DailyResults) != 0 {
		t.Fatalf("want only a rate snapshot and no daily metrics in a multi-day report: %+v", history)
	}
}

func TestOzonAdsHistoryIsScopedAndRemovedWithCabinet(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const cabinet, other = "ozads-observations", "ozads-other"
	addAdsTestConnection(t, settings, cabinet)
	addAdsTestConnection(t, settings, other)
	a := &App{settings: settings}
	for _, ids := range [][2]string{{"0", "101"}, {"42", "unknown"}, {"invalid", "101"}} {
		if _, err := a.MarketsOzonAdsHistory(cabinet, ids[0], ids[1]); err == nil {
			t.Errorf("accepted invalid identifiers: %v", ids)
		}
	}
	if _, err := a.MarketsOzonAdsHistory("ozads-missing", "42", "101"); err == nil {
		t.Error("accepted a missing cabinet")
	}
	const date = "2026-11-03"
	at := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	load := func(id, campaign, current string) {
		t.Helper()
		ep := adsHistoryFixture(t, campaign, "101;100;0;0;0;", current, "")
		if _, err := settings.loadAdsReport(t.Context(), ep, id, campaign, date, date, func() time.Time { return at }); err != nil {
			t.Fatal(err)
		}
	}
	load(cabinet, "42", "5000000")
	for _, where := range [][3]string{{other, "42", "101"}, {cabinet, "43", "101"}, {cabinet, "42", "102"}} {
		history := adsHistoryFromWindow(t, settings, where[0], where[1], where[2])
		if len(history.BidSnapshots) != 0 || len(history.DailyResults) != 0 {
			t.Errorf("observations crossed their scope at %v: %+v", where, history)
		}
	}
	load(cabinet, "43", "8000000")
	load(other, "42", "7000000")
	history := adsHistoryFromWindow(t, settings, cabinet, "42", "101")
	if len(history.BidSnapshots) != 1 || history.BidSnapshots[0].CurrentBid != "5" || len(history.DailyResults) != 1 {
		t.Fatalf("original scope changed after loading others: %+v", history)
	}
	result := history.DailyResults[0]
	if result.Orders == nil || *result.Orders != 0 || result.CTR == nil || *result.CTR != 0 || result.Sales != "" {
		t.Errorf("explicit zero and absent values lost their meaning: %+v", result)
	}
	if err := newGoogleDesk(settings).Remove(cabinet); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(settings.adsHistoryDir(cabinet)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("removed cabinet history directory still exists: %v", err)
	}
	surviving := adsHistoryFromWindow(t, settings, other, "42", "101")
	if len(surviving.BidSnapshots) != 1 || surviving.BidSnapshots[0].CurrentBid != "7" {
		t.Errorf("other cabinet lost its observations: %+v", surviving)
	}
}

func TestOzonAdsBrokenHistoryDoesNotBlockReport(t *testing.T) {
	t.Parallel()
	settings, _, _ := newSourcesSettings(t)
	const cabinet, campaign, date = "ozads-observations", "42", "2026-11-03"
	addAdsTestConnection(t, settings, cabinet)
	at := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	first := adsHistoryFixture(t, campaign, "101;100;10;30;2;400", "5000000", "6000000")
	if _, err := settings.loadAdsReport(t.Context(), first, cabinet, campaign, date, date, func() time.Time { return at }); err != nil {
		t.Fatal(err)
	}
	historyPath := settings.adsHistoryPath(cabinet, campaign)
	if err := os.WriteFile(historyPath, []byte("invalid observations"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{settings: settings}
	if _, err := a.MarketsOzonAdsHistory(cabinet, campaign, "101"); err == nil || strings.Contains(err.Error(), historyPath) {
		t.Errorf("history does not report a user-facing read error: %v", err)
	}
	second := adsHistoryFixture(t, campaign, "101;200;20;60;3;550", "7000000", "8000000")
	report, err := settings.loadAdsReport(t.Context(), second, cabinet, campaign, date, date, func() time.Time { return at.Add(time.Hour) })
	if err != nil || report.HistoryWarning == "" || len(report.Rows) != 1 || report.Rows[0].Clicks != 20 {
		t.Fatalf("new report = %+v, err = %v", report, err)
	}
	cached, err := a.MarketsOzonAdsLast(cabinet)
	if err != nil || cached == nil || len(cached.Rows) != 1 || cached.Rows[0].Clicks != 20 {
		t.Fatalf("cached report = %+v, err = %v", cached, err)
	}
	raw, err := os.ReadFile(historyPath)
	if err != nil || string(raw) != "invalid observations" {
		t.Errorf("broken file was replaced during report load: %q, %v", raw, err)
	}
}

func TestOzonAdsHistoryKeepsRecentObservationDays(t *testing.T) {
	t.Parallel()
	days := adsDaySeries[int]{}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// Repeatedly backfilling an old date must not evict a newer observation.
	for i := adsObservationDays + 5; i >= 0; i-- {
		days.put(base.AddDate(0, 0, i).Format(time.DateOnly), i)
	}
	got := days.values()
	if len(got) != adsObservationDays || got[0] != 6 || got[len(got)-1] != adsObservationDays+5 {
		t.Fatalf("retained days = %v, want last %d observations in order", got, adsObservationDays)
	}
}
