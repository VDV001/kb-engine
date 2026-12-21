package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/imagegen"
	"github.com/daniil/kb-engine/internal/domain"
)

// Модель изображений настраивается человеком: адрес, имя, ключ в Связке; в
// файл конфига ключ не попадает; пустое — отключить, ключ стирается (#678).
func TestImageSettings(t *testing.T) {
	s, tok, _ := newServerSettings(t)
	if v := s.imageSettings(); v.URL != "" || v.HasKey {
		t.Fatalf("fresh %+v", v)
	}
	if err := s.setImageSettings("https://ai-gateway.vercel.sh/v1", "google/gemini-3.1-flash-image", "k-secret"); err != nil {
		t.Fatal(err)
	}
	v := s.imageSettings()
	if v.URL != "https://ai-gateway.vercel.sh/v1" || v.Model != "google/gemini-3.1-flash-image" || !v.HasKey || tok.m[imageAccount(s.cfg.Images)] != "k-secret" {
		t.Fatalf("%+v key %q", v, tok.m[imageAccount(s.cfg.Images)])
	}
	if raw, _ := os.ReadFile(s.path); strings.Contains(string(raw), "k-secret") {
		t.Error("the key is in the config file")
	}
	if err := s.setImageSettings("https://ai-gateway.vercel.sh/v1", "other-model", ""); err != nil || tok.m[imageAccount(s.cfg.Images)] != "k-secret" {
		t.Errorf("empty key keeps the old one: %v %q", err, tok.m[imageAccount(s.cfg.Images)])
	}
	if err := s.setImageSettings("http://evil.example/v1", "m", "x"); err == nil {
		t.Error("plain http to a foreign host accepted")
	}
	if tok.m[imageAccount(s.cfg.Images)] != "k-secret" {
		t.Error("a refused save changed the key")
	}
	account := imageAccount(s.cfg.Images)
	if err := s.setImageSettings("", "", ""); err != nil {
		t.Fatal(err)
	}
	if v := s.imageSettings(); v.URL != "" || v.HasKey {
		t.Errorf("not cleared %+v", v)
	}
	if _, ok := tok.m[account]; ok {
		t.Error("the key stays after disconnecting")
	}
}

func TestImageGatewayStaysConnectedWhenKeySaveFails(t *testing.T) {
	s, tok, _ := newServerSettings(t)
	const oldURL = "https://gw-a.example/v1"
	const newURL = "https://gw-b.example/v1"
	if err := s.setImageSettings(oldURL, "old-model", "old-key"); err != nil {
		t.Fatal(err)
	}
	tok.fail = errors.New("credential storage failed")
	if err := s.setImageSettings(newURL, "new-model", "new-key"); err == nil {
		t.Fatal("failed key save was accepted")
	}
	got, err := s.imageClient()
	if err != nil || got.URL != oldURL || got.Key != "old-key" {
		t.Errorf("old gateway and key must stay paired: gateway=%q, key matches=%t, err=%v", got.URL, got.Key == "old-key", err)
	}
	cfg, err := desktopconfig.Read(s.path)
	if err != nil || cfg.Images.URL != oldURL {
		t.Errorf("saved gateway=%q, err=%v", cfg.Images.URL, err)
	}
}

func TestImageGatewayKeyPersistsAcrossRestart(t *testing.T) {
	s, tok, _ := newServerSettings(t)
	const oldURL = "https://gw-a.example/v1"
	const newURL = "https://gw-b.example/v1"
	s.cfg.Images = desktopconfig.Images{URL: oldURL, Model: "old"}
	if err := desktopconfig.Write(s.path, s.cfg); err != nil {
		t.Fatal(err)
	}
	tok.m[imageKeyAccount] = "old-key"
	if got, err := s.imageClient(); err != nil || got.Key != "old-key" {
		t.Fatalf("legacy key is unavailable: %v", err)
	}
	if err := s.setImageSettings(newURL, "new", "new-key"); err != nil {
		t.Fatal(err)
	}
	cfg, err := desktopconfig.Read(s.path)
	if err != nil {
		t.Fatal(err)
	}
	reopened := &folderSettings{cfg: cfg, tokens: tok}
	got, err := reopened.imageClient()
	if err != nil || got.URL != newURL || got.Key != "new-key" {
		t.Fatalf("reopened gateway=%q, key matches=%t, err=%v", got.URL, got.Key == "new-key", err)
	}
	if _, ok := tok.m[imageKeyAccount]; ok {
		t.Fatal("legacy key remains after switching")
	}
	// An unreadable config must leave the existing key and route untouched.
	s.path = t.TempDir()
	if err := s.setImageSettings(oldURL, "old", "replacement"); err == nil {
		t.Fatal("the failed config write was accepted")
	}
	if len(tok.m) != 1 || tok.m[imageAccount(cfg.Images)] != "new-key" || s.cfg.Images != cfg.Images {
		t.Fatal("a failed config write changed the active pair or left the new key behind")
	}
}

// Инфографика своей моделью: главное фото карточки — референс, картинка
// приходит сразу data URL, вызов попадает в журнал (#678).
func TestOwnInfographic(t *testing.T) {
	s, oz, cab, _, _ := studioFake(t, 0, 0)
	var seen string
	calls := &memCalls{}
	var gotRefs [][]byte
	draw := imageDesk{draw: refDraw{refs: &gotRefs, img: imagegen.Image{Data: []byte("PNGDATA"), MIME: "image/png", Cost: "0.068"}}, model: "m", calls: calls}
	res, err := s.ownInfographic(context.Background(), nil, oz, cab, "1234567", "  нарисуй  ", draw, fakeFetch(&seen))
	if err != nil {
		t.Fatal(err)
	}
	if seen != "https://ir.ozone.ru/p.jpg" || len(gotRefs) != 1 {
		t.Errorf("fetched %q refs %d", seen, len(gotRefs))
	}
	if !strings.HasPrefix(res.Data, "data:image/png;base64,") || res.Model != "m" {
		t.Errorf("%+v", res)
	}
	if len(calls.calls) != 1 || calls.calls[0].Purpose() != domain.CallImage {
		t.Errorf("journal %v", calls.calls)
	}
	if _, err := s.ownInfographic(context.Background(), nil, oz, cab, "1234567", "   ", draw, fakeFetch(&seen)); err == nil {
		t.Error("empty prompt accepted")
	}
	if _, err := s.ownInfographic(context.Background(), nil, oz, cab, "abc", "x", draw, fakeFetch(&seen)); err == nil {
		t.Error("a non-numeric SKU accepted")
	}
	_ = json.Marshal
}

type refDraw struct {
	refs *[][]byte
	img  imagegen.Image
}

func (r refDraw) Generate(_ context.Context, _ string, refs [][]byte) (imagegen.Image, error) {
	*r.refs = refs
	return r.img, nil
}

// Ключ не переезжает на другой хост сам: сменил адрес — введи ключ заново
// (ревью #683, п.2); тот же хост — ключ остается.
func TestImageKeyDoesNotFollowANewHost(t *testing.T) {
	s, tok, _ := newServerSettings(t)
	if err := s.setImageSettings("https://gw-a.example/v1", "m", "k-a"); err != nil {
		t.Fatal(err)
	}
	if err := s.setImageSettings("https://gw-a.example/v2", "m2", ""); err != nil {
		t.Errorf("the same host keeps the key: %v", err)
	}
	if err := s.setImageSettings("https://gw-b.example/v1", "m", ""); err == nil {
		t.Error("the old key would go to another host")
	}
	if got := s.imageSettings(); got.URL != "https://gw-a.example/v2" || tok.m[imageAccount(s.cfg.Images)] != "k-a" {
		t.Errorf("a refused save changed things: %+v key %q", got, tok.m[imageAccount(s.cfg.Images)])
	}
	if err := s.setImageSettings("https://gw-b.example/v1", "m", "k-b"); err != nil || tok.m[imageAccount(s.cfg.Images)] != "k-b" {
		t.Errorf("a new host with a new key: %v %q", err, tok.m[imageAccount(s.cfg.Images)])
	}
}

// Задание — не мегабайты текста по платному ключу (ревью #683, п.9).
func TestOwnInfographicLimitsThePrompt(t *testing.T) {
	s, oz, cab, _, _ := studioFake(t, 0, 0)
	var seen string
	draw := imageDesk{draw: refDraw{refs: new([][]byte), img: imagegen.Image{Data: []byte("p"), MIME: "image/png"}}, model: "m"}
	if _, err := s.ownInfographic(context.Background(), nil, oz, cab, "1234567", strings.Repeat("а", 8001), draw, fakeFetch(&seen)); err == nil {
		t.Error("a huge prompt accepted")
	}
}
