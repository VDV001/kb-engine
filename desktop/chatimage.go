package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/imagegen"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/usage"
	_ "golang.org/x/image/webp"
)

// A ticket identifies one displayed route, including its credential revision.
// It is spent before dispatch. No pending paid action survives a restart.
type chatImageGate struct {
	mu     sync.Mutex
	ticket string
	route  chatImageRoute
}

type chatImageOffer struct {
	Format        *desktopconfig.ImageFormat `json:"format,omitempty"`
	Profile       string                     `json:"profile"`
	Resolutions   []string                   `json:"resolutions"`
	EstimateUntil int64                      `json:"estimateUntil,omitzero"`
	EstimateUSD   string                     `json:"estimateUSD,omitempty"`
	Connection    string                     `json:"connection"`
	Ticket        string                     `json:"ticket"`
	Provider      string                     `json:"provider"`
	Model         string                     `json:"model"`
	Sizes         []string                   `json:"sizes"`
}

type chatImageRequest struct {
	Resolution string `json:"resolution"`
	Ticket     string `json:"ticket"`
	Prompt     string `json:"prompt"`
	Reference  string `json:"reference"`
	Size       string `json:"size"`
}

type chatImageResult struct {
	Connection string `json:"connection"`
	Data       string `json:"data"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Cost       string `json:"cost"`
	Created    string `json:"created"`
}

var errImageBusy = errors.New("генерация уже выполняется")
var errImageRoute = errors.New("проверьте подключение и модель изображений перед отправкой")

// ChatImageOffer reads the configured image gateway without changing Markets.
func (a *App) ChatImageOffer() (chatImageOffer, error) {
	g := &a.chatImages
	if !g.mu.TryLock() {
		return chatImageOffer{}, errImageBusy
	}
	defer g.mu.Unlock()
	g.ticket = ""
	cfg := a.settings.snapshot().cfg
	if cfg.ChatImages.Selected == "" && !cfg.Images.On() {
		return chatImageOffer{}, nil
	}
	route, err := selectedImageRoute(cfg)
	if err != nil {
		return chatImageOffer{}, errImageRoute
	}
	g.route = route
	cl, format, err := a.settings.chatImageClient(route)
	if err != nil {
		return chatImageOffer{}, errImageRoute
	}
	g.ticket = uuid.NewV4().String()
	offer := chatImageOffer{Profile: route.id, Resolutions: cl.Resolutions(), Connection: route.name, Ticket: g.ticket, Provider: hostOf(cl.URL), Model: cl.Model, Sizes: cl.Sizes()}
	if format.Updated > 0 && cl.SupportsFormat(format.Size, format.Resolution) {
		offer.Format = &format
	}
	if price, until := cl.EstimateUSD(time.Now()); price != "" {
		offer.EstimateUSD = price
		offer.EstimateUntil = until.UnixMilli()
	}
	return offer, nil
}

// CreateChatImage accepts only a prompt and an explicitly selected raster.
func (a *App) CreateChatImage(in chatImageRequest) (chatImageResult, error) {
	if a.chat == nil || a.chat.calls == nil {
		return chatImageResult{}, errors.New("журнал статистики недоступен")
	}
	return a.createChatImage(in, nil, a.chat.calls)
}

func (in chatImageRequest) inputs(cl imagegen.Client) (string, [][]byte, error) {
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" || utf8.RuneCountInString(prompt) > maxImagePrompt {
		return "", nil, errors.New("проверьте длину описания")
	}
	if !cl.SupportsFormat(in.Size, in.Resolution) {
		return "", nil, errors.New("выберите доступный формат")
	}
	if in.Reference == "" {
		return prompt, nil, nil
	}
	if len(in.Reference) > 32<<20 {
		return "", nil, imagegen.ErrTooBig
	}
	ref, err := imagegen.ParseDataURL(in.Reference)
	if err != nil {
		return "", nil, errors.New("не удалось прочитать образец")
	}
	if !validChatRaster(ref.Data) {
		return "", nil, errors.New("образец повреждён или слишком велик")
	}
	return prompt, [][]byte{ref.Data}, nil
}

// Validate both uploaded samples and returned images, with bounded decoding.
func validChatRaster(data []byte) bool {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 24_000_000/cfg.Height {
		return false
	}
	_, _, err = image.Decode(bytes.NewReader(data))
	return err == nil
}

// Validate before imageDesk records the outcome. A provider may charge for
// a malformed response, so the original cost must reach the usage recorder.
type chatImageDrawer struct{ client imagegen.Client }

func (d chatImageDrawer) Generate(ctx context.Context, prompt string, refs [][]byte) (imagegen.Image, error) {
	img, err := d.client.Generate(ctx, prompt, refs)
	if err == nil && !validChatRaster(img.Data) {
		return imagegen.Image{Cost: img.Cost}, imagegen.ErrNoImage
	}
	return img, err
}

func (a *App) createChatImage(in chatImageRequest, hc *http.Client, calls usage.Recorder) (chatImageResult, error) {
	g := &a.chatImages
	if !g.mu.TryLock() {
		return chatImageResult{}, errImageBusy
	}
	defer g.mu.Unlock()
	if g.ticket == "" || g.ticket != in.Ticket {
		return chatImageResult{}, errImageRoute
	}
	g.ticket = ""
	route := g.route
	prompt, refs, err := in.inputs(imagegen.Client{URL: route.image.URL, Model: route.image.Model})
	if err != nil {
		return chatImageResult{}, err
	}
	var result chatImageResult
	err = a.settings.withImageDispatch(func() error {
		cl, _, err := a.settings.chatImageClient(route)
		if err != nil {
			return errImageRoute
		}
		cl.Size, cl.Resolution = in.Size, in.Resolution
		result, err = a.dispatchChatImage(cl, route.name, prompt, refs, hc, calls)
		return err
	})
	return result, err
}

func (a *App) dispatchChatImage(cl imagegen.Client, name, prompt string, refs [][]byte, hc *http.Client, calls usage.Recorder) (chatImageResult, error) {
	if hc != nil {
		cl.HTTP = hc
	}
	ctx, cancel := context.WithTimeout(a.ctx, 4*time.Minute)
	defer cancel()
	host := hostOf(cl.URL)
	draw := imageDesk{draw: chatImageDrawer{client: cl}, model: cl.Model + " · " + host + " · " + name, calls: calls}
	img, err := draw.Generate(ctx, prompt, refs)
	if err != nil {
		return chatImageResult{}, safeChatImageError(err)
	}
	if _, err := domain.ParseDollars(img.Cost); err != nil {
		img.Cost = ""
	}
	return chatImageResult{Connection: name, Data: "data:" + img.MIME + ";base64," + base64.StdEncoding.EncodeToString(img.Data),
		Model: cl.Model, Provider: host, Cost: img.Cost, Created: time.Now().UTC().Format(time.RFC3339)}, nil
}

// Only stable codes cross the renderer boundary for failed provider calls.
func safeChatImageError(err error) error {
	switch {
	case errors.Is(err, imagegen.ErrKeyRefused):
		return errors.New("image:key")
	case errors.Is(err, imagegen.ErrNoCredit):
		return errors.New("image:credit")
	case errors.Is(err, imagegen.ErrRateLimited):
		return errors.New("image:rate")
	case errors.Is(err, imagegen.ErrNoImage), errors.Is(err, imagegen.ErrTooBig):
		return errors.New("image:invalid")
	default:
		return errors.New("image:unconfirmed")
	}
}
