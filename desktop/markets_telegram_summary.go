package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"net/url"
	"slices"
	"time"

	"github.com/daniil/kb-engine/desktop/internal/ozonhandoff"
	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/usecase/markets"
)

var errOzonTelegramSummaryUnavailable = errors.New("сводка Ozon недоступна в этом DVK или срок ссылки истёк")

func stageOzonTelegramSummary(cfg *desktopconfig.OzonTelegram, batch markets.AttentionNotification, now time.Time) string {
	var random [16]byte
	_, _ = rand.Read(random[:])
	ref := hex.EncodeToString(random[:])
	entry := desktopconfig.OzonTelegramSummary{
		ExpiresAt: now.Add(ozonTelegramKeep),
		ServerID:  cfg.LinkServerID,
		Items:     slices.Clone(batch.Items),
	}
	if batch.Shop > 0 {
		entry.ShopID = cfg.ShopID
	}
	if batch.Ads > 0 {
		entry.AdsID = cfg.AdsID
	}
	// ponytail: summary references share the delivery journal's retention.
	// A longer history would need a separate bounded store beside the snapshots.
	summaries := make(map[string]desktopconfig.OzonTelegramSummary, len(cfg.Summaries)+1)
	maps.Copy(summaries, cfg.Summaries)
	maps.DeleteFunc(summaries, func(_ string, item desktopconfig.OzonTelegramSummary) bool {
		return !item.ExpiresAt.After(now)
	})
	summaries[ref] = entry
	cfg.Summaries = summaries
	return ref
}

func ozonSummaryOrigin(cfg desktopconfig.Config, id string) *url.URL {
	for _, source := range cfg.WithSources().Sources {
		if source.ID == id {
			return summaryOrigin(source)
		}
	}
	return nil
}

func summaryOrigin(source desktopconfig.Source) *url.URL {
	if source.Kind != desktopconfig.KindServer || !source.Enabled {
		return nil
	}
	u, err := url.Parse(source.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" ||
		(u.Path != "" && u.Path != "/") {
		return nil
	}
	return u
}

type telegramLinkServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func linkServers(cfg desktopconfig.Config) []telegramLinkServer {
	var servers []telegramLinkServer
	for _, source := range cfg.WithSources().Sources {
		if origin := summaryOrigin(source); origin != nil {
			name := source.Name
			if name == "" {
				name = origin.Host
			}
			servers = append(servers, telegramLinkServer{ID: source.ID, Name: name})
		}
	}
	return servers
}

func (d *ozonTelegramDesk) summary(ref string) (desktopconfig.OzonTelegramSummary, error) {
	if ozonhandoff.SummaryURL(ref) == "" {
		return desktopconfig.OzonTelegramSummary{}, errOzonTelegramSummaryUnavailable
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	entry, ok := d.config().Summaries[ref]
	if !ok || !entry.ExpiresAt.After(d.now()) {
		return desktopconfig.OzonTelegramSummary{}, errOzonTelegramSummaryUnavailable
	}
	return entry, nil
}

func (a *App) preparePhoneOzonSummary(server, ref string) func() bool {
	if a.ozonTelegram == nil || server == "" {
		return nil
	}
	entry, err := a.ozonTelegram.summary(ref)
	if err != nil || entry.ServerID != server {
		return nil
	}
	return func() bool { return a.ozonPreview.OfferPhoneSummary(ref) }
}
