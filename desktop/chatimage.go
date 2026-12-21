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
	"slices"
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
	route  desktopconfig.Images
}

type chatImageOffer struct {
	Ticket   string   `json:"ticket"`
	Provider string   `json:"provider"`
	Model    string   `json:"model"`
	Sizes    []string `json:"sizes"`
}

type chatImageRequest struct {
	Ticket    string `json:"ticket"`
	Prompt    string `json:"prompt"`
	Reference string `json:"reference"`
	Size      string `json:"size"`
}

type chatImageResult struct {
	Data     string `json:"data"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Cost     string `json:"cost"`
	Created  string `json:"created"`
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
	g.route = a.settings.snapshot().cfg.Images
	if !g.route.On() {
		return chatImageOffer{}, nil
	}
	cl, err := a.settings.imageClientFor(&g.route)
	if err != nil {
		return chatImageOffer{}, errImageRoute
	}
	g.ticket = uuid.NewV4().String()
	return chatImageOffer{Ticket: g.ticket, Provider: hostOf(cl.URL), Model: cl.Model, Sizes: cl.Sizes()}, nil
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
	if in.Size != "" && !slices.Contains(cl.Sizes(), in.Size) {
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
	cl, err := a.settings.imageClientFor(&g.route)
	if err != nil {
		return chatImageResult{}, errImageRoute
	}
	prompt, refs, err := in.inputs(cl)
	if err != nil {
		return chatImageResult{}, err
	}
	cl.Size = in.Size
	if hc != nil {
		cl.HTTP = hc
	}
	ctx, cancel := context.WithTimeout(a.ctx, 4*time.Minute)
	defer cancel()
	host := hostOf(cl.URL)
	draw := imageDesk{draw: chatImageDrawer{client: cl}, model: cl.Model + " · " + host, calls: calls}
	img, err := draw.Generate(ctx, prompt, refs)
	if err != nil {
		return chatImageResult{}, safeChatImageError(err)
	}
	if _, err := domain.ParseDollars(img.Cost); err != nil {
		img.Cost = ""
	}
	return chatImageResult{Data: "data:" + img.MIME + ";base64," + base64.StdEncoding.EncodeToString(img.Data),
		Model: cl.Model, Provider: host, Cost: img.Cost, Created: time.Now().UTC().Format(time.RFC3339)}, nil
}

func safeChatImageError(err error) error {
	for _, safe := range []error{imagegen.ErrNoCredit, imagegen.ErrKeyRefused, imagegen.ErrNoImage, imagegen.ErrTooBig} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	return errors.New("нет подтверждения от шлюза. Перед повтором проверьте расходы")
}
