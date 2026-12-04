package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/yandexmarket"
)

func TestYandexChatOnlyUsesAuthorizedSelectedStore(t *testing.T) {
	c := desktopconfig.Connection{ID: "store", Kind: desktopconfig.ConnYandexMarket, Enabled: true}
	cfg := desktopconfig.Config{Connections: []desktopconfig.Connection{c}}
	if len(sharedYandex(cfg, nil)) != 0 {
		t.Fatal("unshared store exposed")
	}
	cfg.Connections[0].Share = true
	if len(sharedYandex(cfg, []string{"other"})) != 0 || len(sharedYandex(cfg, []string{"store"})) != 1 {
		t.Fatal("wrong source selection")
	}
	allowed := true
	extra := yandexExtra{
		cabinets: func() []desktopconfig.Connection {
			if allowed {
				return sharedYandex(cfg, nil)
			}
			return nil
		},
		now: func() time.Time { return time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC) },
		load: func(_ context.Context, c desktopconfig.Connection, from, to string) (yandexmarket.ShopView, error) {
			if from != "2026-11-28" || to != "2026-12-04" || c.ID != "store" {
				t.Fatalf("unexpected request: %s %s %s", c.ID, from, to)
			}
			allowed = false // пользователь отозвал разрешение во время чтения
			return yandexmarket.ShopView{Stocks: []yandexmarket.Stock{{SKU: "private-sku", Available: new(11)}}}, nil
		},
	}
	result, ok := extra.Exec(t.Context(), yandexTool, []byte(`{"days":7}`))
	if !ok || strings.Contains(result, "private-sku") || !strings.Contains(result, "разрешение") {
		t.Fatalf("revoked data reached the model: %s", result)
	}
}
