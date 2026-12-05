package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type adsHistoryView struct {
	BidSnapshots []adsBidSnapshot `json:"bidSnapshots"`
	DailyResults []adsDailyResult `json:"dailyResults"`
}

type adsBidSnapshot struct {
	At             time.Time `json:"at"`
	CurrentBid     string    `json:"currentBid,omitempty"`
	CompetitiveBid string    `json:"competitiveBid,omitempty"`
}

type adsDailyResult struct {
	Date        string    `json:"date"`
	LoadedAt    time.Time `json:"loadedAt"`
	Impressions uint64    `json:"impressions"`
	Clicks      uint64    `json:"clicks"`
	Orders      *uint64   `json:"orders,omitzero"`
	Spend       string    `json:"spend"`
	Sales       string    `json:"sales,omitempty"`
	CTR         *float64  `json:"ctr,omitzero"`
}

type adsSKUHistory struct {
	Bids    adsDaySeries[adsBidSnapshot] `json:"bids,omitempty"`
	Results adsDaySeries[adsDailyResult] `json:"results,omitempty"`
}

// ponytail: each cabinet/campaign file is rewritten on a successful load.
// Keep 90 observed days per SKU and series, and cap one campaign at 32 MiB.
// A larger installation can move the same keys to an indexed local store.
const (
	adsObservationDays = 90
	maxAdsHistorySize  = 32 << 20
)

type adsDaySeries[T any] map[string]T

func (s adsDaySeries[T]) put(day string, observation T) {
	s[day] = observation
	if len(s) > adsObservationDays {
		keys := slices.Sorted(maps.Keys(s))
		for _, stale := range keys[:len(s)-adsObservationDays] {
			delete(s, stale)
		}
	}
}

func (s adsDaySeries[T]) values() []T {
	out := make([]T, 0, len(s))
	for _, day := range slices.Sorted(maps.Keys(s)) {
		out = append(out, s[day])
	}
	return out
}

// MarketsOzonAdsHistory reads the stored observations for one campaign product.
func (a *App) MarketsOzonAdsHistory(cabinetID, campaignID, sku string) (adsHistoryView, error) {
	if !validAdsObservationID(campaignID) || !validAdsObservationID(sku) {
		return adsHistoryView{}, errors.New("история: неверный ID кампании или SKU Ozon")
	}
	f := a.settings
	f.ozonAdsMu.Lock()
	defer f.ozonAdsMu.Unlock()
	if _, err := f.ozonAdsConnection(cabinetID); err != nil {
		return adsHistoryView{}, err
	}
	history, err := readAdsHistory(f.adsHistoryPath(cabinetID, campaignID))
	if err != nil {
		return adsHistoryView{}, err
	}
	observed := history[sku]
	return adsHistoryView{BidSnapshots: observed.Bids.values(), DailyResults: observed.Results.values()}, nil
}

func validAdsObservationID(id string) bool {
	number, err := strconv.ParseUint(id, 10, 64)
	return err == nil && number != 0
}

func (f *folderSettings) adsHistoryDir(cabinetID string) string {
	return strings.TrimSuffix(f.adsReportPath(cabinetID), ".json") + "-history"
}

func (f *folderSettings) adsHistoryPath(cabinetID, campaignID string) string {
	sum := sha256.Sum256([]byte(campaignID))
	return filepath.Join(f.adsHistoryDir(cabinetID), hex.EncodeToString(sum[:])+".json")
}

func readAdsHistory(path string) (map[string]adsSKUHistory, error) {
	const readError = "не удалось прочитать локальную историю рекламных наблюдений"
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]adsSKUHistory{}, nil
	}
	if err != nil {
		return nil, errors.New(readError)
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(file, maxAdsHistorySize+1))
	if err != nil {
		return nil, errors.New(readError)
	}
	if len(raw) > maxAdsHistorySize {
		return nil, errors.New("локальная история рекламных наблюдений достигла предельного размера")
	}
	var history map[string]adsSKUHistory
	if err := jsonv2.Unmarshal(raw, &history); err != nil || history == nil {
		return nil, errors.New(readError)
	}
	return history, nil
}

// saveAdsHistory adds what the successful report already contains. Period
// totals never become a daily result. The bid snapshot is dated independently.
// Caller holds ozonAdsMu.
func (f *folderSettings) saveAdsHistory(cabinetID string, report adsReportView) error {
	daily := report.From != "" && report.From == report.To
	if len(report.Rows) == 0 || (!daily && report.BidsAt == nil) {
		return nil
	}
	if !validAdsObservationID(report.Campaign) {
		return errors.New("история: неверный ID кампании Ozon")
	}
	path := f.adsHistoryPath(cabinetID, report.Campaign)
	history, err := readAdsHistory(path)
	if err != nil {
		return err
	}
	for _, row := range report.Rows {
		observed := history[row.SKU]
		observed.add(report, row, daily)
		if len(observed.Bids)+len(observed.Results) > 0 {
			history[row.SKU] = observed
		}
	}
	raw, err := jsonv2.Marshal(history)
	if err != nil {
		return err
	}
	if len(raw) > maxAdsHistorySize {
		return errors.New("локальная история рекламных наблюдений достигла предельного размера")
	}
	return writeAdsFile(path, func(w io.Writer) error {
		_, err := w.Write(raw)
		return err
	})
}

func (o *adsSKUHistory) add(report adsReportView, row adsProduct, daily bool) {
	if report.BidsAt != nil && cmp.Or(row.CurrentBid, row.CompetitiveBid) != "" {
		at := report.BidsAt.UTC()
		day := at.In(moscow).Format(time.DateOnly)
		if !at.Before(o.Bids[day].At) {
			if o.Bids == nil {
				o.Bids = adsDaySeries[adsBidSnapshot]{}
			}
			o.Bids.put(day, adsBidSnapshot{At: at, CurrentBid: row.CurrentBid, CompetitiveBid: row.CompetitiveBid})
		}
	}
	if daily && !report.LoadedAt.Before(o.Results[report.From].LoadedAt) {
		if o.Results == nil {
			o.Results = adsDaySeries[adsDailyResult]{}
		}
		o.Results.put(report.From, adsDailyResult{
			Date: report.From, LoadedAt: report.LoadedAt.UTC(),
			Impressions: row.Impressions, Clicks: row.Clicks, Orders: row.Orders, Spend: row.Spend, Sales: row.Sales, CTR: row.CTR,
		})
	}
}
