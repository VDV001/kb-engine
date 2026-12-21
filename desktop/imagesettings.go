package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/filelock"
	"github.com/daniil/kb-engine/internal/adapter/imagegen"
)

// maxImagePrompt — предел задания: платный вызов по ключу человека не должен
// уносить мегабайты текста.
const maxImagePrompt = 8000

// hostOf is the host of a gateway address, for «тот же шлюз»; кривой адрес — он сам.
func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return strings.ToLower(u.Host)
	}
	return raw
}

// imageKeyAccount — учетка ключа модели изображений в Связке ключей окна (#678).
const imageKeyAccount = "images"

func imageAccount(im desktopconfig.Images) string {
	if im.KeyID == "" {
		return imageKeyAccount
	}
	return imageKeyAccount + "-" + im.KeyID
}

type imageSettingsView struct {
	URL    string `json:"url"`
	Model  string `json:"model"`
	HasKey bool   `json:"hasKey"`
}

// ownImage is a picture of the person's own image model: сразу data URL, без
// скачивания по адресу из ответа.
type ownImage struct {
	Data  string `json:"data"`
	Cost  string `json:"cost"`
	Model string `json:"model"`
}

// imageSettings is the image model as the page shows it; ключ — только «есть».
func (f *folderSettings) imageSettings() imageSettingsView {
	f.mu.Lock()
	defer f.mu.Unlock()
	im := f.cfg.Images
	if !im.On() {
		return imageSettingsView{}
	}
	_, err := f.tokens.Get(imageAccount(im))
	return imageSettingsView{URL: im.URL, Model: im.Model, HasKey: err == nil}
}

// setImageSettings connects (или, при пустых адресе и имени, отключает и стирает
// ключ) the image model; пустой key при подключении оставляет прежний.
func (f *folderSettings) setImageSettings(url, model, key string) error {
	return f.withImageDispatch(func() error { return f.storeImageSettings(url, model, key) })
}

func (f *folderSettings) storeImageSettings(url, model, key string) error {
	im := desktopconfig.Images{URL: strings.TrimSpace(url), Model: strings.TrimSpace(model)}
	if err := im.Check(); err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	f.mu.Lock()
	defer f.mu.Unlock()
	old := f.cfg.Images
	if im.On() && key == "" && old.On() && hostOf(old.URL) != hostOf(im.URL) {
		return errors.New("адрес шлюза другой: введите ключ этого шлюза, прежний на него не уйдет")
	}
	if im.On() {
		im.KeyID = old.KeyID
		if key != "" {
			im.KeyID = uuid.NewV4().String()
		}
	}
	return filelock.With(f.path, func() error { return f.commitImageSettings(im, key) })
}

func (f *folderSettings) commitImageSettings(im desktopconfig.Images, key string) error {
	next, err := desktopconfig.Read(f.path)
	if err != nil || !sameImageSettings(next, f.cfg) {
		return errors.New("проверьте настройки изображений и откройте DVK заново")
	}
	old := f.cfg.Images
	// Записываем новый ключ отдельно. Только сохранённый конфиг делает его
	// активным, поэтому любой отказ оставляет прежние адрес и ключ парой.
	replacing := im.On() && key != ""
	if replacing {
		if err := f.tokens.Set(imageAccount(im), key); err != nil {
			_ = f.tokens.Delete(imageAccount(im))
			return fmt.Errorf("ключ не сохранен в Связке ключей: %w", err)
		}
	}
	next.Images = im
	if err := desktopconfig.Write(f.path, next); err != nil {
		if replacing {
			_ = f.tokens.Delete(imageAccount(im))
		}
		return err
	}
	f.cfg.Images = im
	f.publishLocked(false)
	if replacing || !im.On() {
		// ponytail: сбой очистки или остановка процесса может оставить
		// неактивный ключ. Для очистки таких записей нужен список ключей.
		_ = f.tokens.Delete(imageAccount(old))
	}
	return nil
}

// imageClient returns the client of the connected image model, with its key.
func (f *folderSettings) imageClient() (imagegen.Client, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.imageClientLocked(f.cfg.Images, imageAccount(f.cfg.Images))
}

func (f *folderSettings) imageClientLocked(im desktopconfig.Images, account string) (imagegen.Client, error) {
	if !im.On() {
		return imagegen.Client{}, errors.New("модель изображений не подключена: адрес, имя и ключ — в «Чат и модель»")
	}
	key, err := f.tokens.Get(account)
	if err != nil || key == "" {
		return imagegen.Client{}, errors.New("нет ключа модели изображений — введите его в «Чат и модель»")
	}
	return imagegen.Client{URL: im.URL, Model: im.Model, Key: key, HTTP: &http.Client{Timeout: 3 * time.Minute}}, nil
}

// ownInfographic draws the card's infographic with the person's image model:
// главное фото карточки — референс (#678). Платный вызов — только по кнопке
// после показа цены; здесь вызов один, и он идет в журнал расходов.
func (f *folderSettings) ownInfographic(ctx context.Context, hc *http.Client, base, cab, sku, prompt string, draw imageDesk, fetch func(context.Context, string) ([]byte, error)) (ownImage, error) {
	if prompt = strings.TrimSpace(prompt); prompt == "" {
		return ownImage{}, errors.New("пустое задание — напишите его или попросите модель окна")
	}
	if utf8.RuneCountInString(prompt) > maxImagePrompt {
		return ownImage{}, fmt.Errorf("задание длиннее %d знаков: сократите его", maxImagePrompt)
	}
	id, err := strconv.ParseInt(strings.TrimSpace(sku), 10, 64)
	if err != nil || id <= 0 {
		return ownImage{}, errors.New("инфографика рисуется для товара Ozon с числовым SKU")
	}
	card, err := f.ozonCard(ctx, hc, base, cab, id)
	if err != nil {
		return ownImage{}, err
	}
	if len(card.Photos) == 0 {
		return ownImage{}, errors.New("у карточки нет фото — не с чего рисовать товар")
	}
	photo, err := fetch(ctx, card.Photos[0])
	if err != nil {
		return ownImage{}, err
	}
	img, err := draw.Generate(ctx, prompt, [][]byte{photo})
	if err != nil {
		return ownImage{}, err
	}
	return ownImage{Data: "data:" + img.MIME + ";base64," + base64.StdEncoding.EncodeToString(img.Data), Cost: img.Cost, Model: draw.model}, nil
}
