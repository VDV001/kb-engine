// Package imagegen is the client of an OpenAI-compatible gateway that draws
// pictures (#678): модель изображений человек подключает сам — адрес, ключ и
// имя, баланс пополняет сам.
package imagegen

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Отказы клиента; тексты — для человека.
var (
	ErrRateLimited = errors.New("шлюз ограничил частоту запросов")
	ErrNoCredit    = errors.New("на балансе шлюза нет средств для изображений: пополните его")
	ErrKeyRefused  = errors.New("шлюз не принял ключ или его лимит исчерпан: проверьте ключ и лимит")
	ErrNoImage     = errors.New("модель не вернула картинку")
	ErrTooBig      = errors.New("ответ шлюза больше предела")
)

// Client uses the gateway endpoint appropriate for the configured image model.
type Client struct {
	Resolution string // Optional output tier, validated against the selected route.
	URL        string // адрес шлюза с /v1
	Model      string
	Key        string
	Size       string // Optional explicit size for a supported image endpoint.
	HTTP       *http.Client
	MaxBytes   int64 // предел ответа; 0 выбирает предел по разрешению
}

// Image is a generated picture.
type Image struct {
	Data []byte
	MIME string
	Cost string // цена вызова от шлюза, доллары; пусто — шлюз не прислал
}

const defaultMax = 32 << 20

// MaxEncoded4K covers a base64 encoded 4096 x 4096 RGBA file with PNG overhead.
const MaxEncoded4K = 96 << 20

func (c Client) replyLimit() int64 {
	if c.MaxBytes > 0 {
		return c.MaxBytes
	}
	if c.Resolution == "4K" {
		return MaxEncoded4K + 1<<20
	}
	return defaultMax
}

type part struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *imageURL `json:"image_url,omitempty"`
}

type imageURL struct {
	URL string `json:"url"`
}

type reply struct {
	Data []struct {
		Base64 string `json:"b64_json"`
	} `json:"data"`
	ProviderMetadata struct {
		Gateway struct {
			Cost json.RawMessage `json:"cost"`
		} `json:"gateway"`
	} `json:"providerMetadata"`
	Usage struct {
		Cost json.RawMessage `json:"cost"`
	} `json:"usage"`
	Choices []struct {
		Message struct {
			Images []struct {
				ImageURL imageURL `json:"image_url"`
			} `json:"images"`
		} `json:"message"`
	} `json:"choices"`
}

func (c Client) vercelSeedream() bool {
	return strings.TrimRight(c.URL, "/") == "https://ai-gateway.vercel.sh/v1" && c.Model == "bytedance/seedream-4.5"
}

// SupportsSize is restricted to the native image endpoint used by the desktop.
func (c Client) SupportsSize() bool { return c.vercelSeedream() }

// EstimateUSD returns a reference price for one output, never a recorded charge.
// ponytail: bound the public rate snapshot to 30 days until a live per-image
// catalog is available. https://vercel.com/ai-gateway/models/bytedance/seedream-4.5
func (c Client) EstimateUSD(now time.Time) (string, time.Time) {
	verified := time.Date(2026, time.December, 21, 0, 0, 0, 0, time.UTC)
	until := verified.AddDate(0, 0, 30)
	if !c.vercelSeedream() || now.Before(verified) || !now.Before(until) {
		return "", time.Time{}
	}
	return "0.04", until
}

func (c Client) routerGemini() bool {
	return strings.TrimRight(c.URL, "/") == "https://openrouter.ai/api/v1" &&
		(c.Model == "google/gemini-3-pro-image" || c.Model == "google/gemini-3.1-flash-image")
}

// Resolutions returns output tiers supported by this gateway and model.
func (c Client) Resolutions() []string {
	switch {
	case c.vercelSeedream():
		return []string{"2K", "4K"}
	case c.routerGemini():
		return []string{"1K", "2K", "4K"}
	}
	return nil
}

// SupportsFormat validates the renderer's choices before billing or dispatch.
func (c Client) SupportsFormat(size, resolution string) bool {
	return (size == "" || slices.Contains(c.Sizes(), size)) &&
		(resolution == "" || slices.Contains(c.Resolutions(), resolution))
}

// Sizes returns the explicit formats exposed by the desktop for this route.
func (c Client) Sizes() []string {
	if c.SupportsSize() {
		return []string{"1728x2304", "2048x2048"}
	}
	if c.routerGemini() {
		return []string{"3:4", "1:1"}
	}
	return nil
}

// Generate sends one request. Never retry a paid edit through a different endpoint.
func (c Client) Generate(ctx context.Context, prompt string, refs [][]byte) (Image, error) {
	base := strings.TrimRight(c.URL, "/")
	edit := c.SupportsSize()
	if !c.SupportsFormat(c.Size, c.Resolution) {
		return Image{}, errors.New("неподдерживаемый размер изображения")
	}
	endpoint, payload := c.payload(edit, prompt, refs)
	body, err := json.Marshal(payload)
	if err != nil {
		return Image{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+endpoint, bytes.NewReader(body))
	if err != nil {
		return Image{}, err
	}
	return c.send(req, edit)
}

// The 4K portrait preset in the BytePlus Seedream 4.5 resolution table is
// approximate. The export controls check the actual returned dimensions.
func (c Client) seedreamPixels() string {
	if c.Resolution == "4K" {
		if c.Size == "2048x2048" {
			return "4096x4096"
		}
		return "3520x4704"
	}
	if c.Size != "" {
		return c.Size
	}
	return "1728x2304"
}

func (c Client) payload(edit bool, prompt string, refs [][]byte) (string, map[string]any) {
	images := make([]imageURL, 0, len(refs))
	for _, r := range refs {
		images = append(images, imageURL{URL: "data:" + http.DetectContentType(r) + ";base64," + base64.StdEncoding.EncodeToString(r)})
	}
	if edit {
		options := map[string]any{"model": c.Model, "prompt": prompt, "size": c.seedreamPixels(), "n": 1}
		if len(images) == 0 {
			return "/images/generations", options
		}
		inputs := make([]map[string]string, len(images))
		for i, im := range images {
			inputs[i] = map[string]string{"image_url": im.URL}
		}
		options["images"] = inputs
		return "/images/edits", options
	}
	content := []part{{Type: "text", Text: prompt}}
	for i := range images {
		content = append(content, part{Type: "image_url", ImageURL: &images[i]})
	}
	payload := map[string]any{"model": c.Model, "modalities": []string{"text", "image"}, "messages": []map[string]any{{"role": "user", "content": content}}}
	if c.routerGemini() && (c.Size != "" || c.Resolution != "") {
		cfg := map[string]string{}
		if c.Size != "" {
			cfg["aspect_ratio"] = c.Size
		}
		if c.Resolution != "" {
			cfg["image_size"] = c.Resolution
		}
		payload["image_config"] = cfg
	}
	return "/chat/completions", payload
}

func (c Client) send(req *http.Request, edit bool) (Image, error) {
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Content-Type", "application/json")
	// Редирект не идет: ключ и фото не уходят ни на чужой хост, ни на тот же по http (ревью #683).
	h := http.Client{}
	if c.HTTP != nil {
		h = *c.HTTP
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := h.Do(req)
	if err != nil {
		return Image{}, errors.New("шлюз не ответил: " + redactKey(err.Error(), c.Key))
	}
	defer func() { _ = resp.Body.Close() }()
	if err := statusError(resp.StatusCode); err != nil {
		return Image{}, err
	}
	raw, err := readLimited(resp.Body, c.replyLimit())
	if err != nil {
		return Image{}, err
	}
	var r reply
	if json.Unmarshal(raw, &r) != nil {
		return Image{}, ErrNoImage
	}
	return r.image(edit)
}

func (r reply) image(edit bool) (Image, error) {
	if edit {
		img := Image{Cost: r.cost()}
		if len(r.Data) == 0 {
			return img, ErrNoImage
		}
		data, err := base64.StdEncoding.DecodeString(r.Data[0].Base64)
		mime := http.DetectContentType(data)
		if err != nil || !slices.Contains(rasterTypes, mime) {
			return img, ErrNoImage
		}
		img.Data, img.MIME = data, mime
		return img, nil
	}
	if len(r.Choices) == 0 || len(r.Choices[0].Message.Images) == 0 {
		return Image{Cost: r.cost()}, ErrNoImage // шлюз мог списать за вызов без картинки: цена — в журнал
	}
	img, err := ParseDataURL(r.Choices[0].Message.Images[0].ImageURL.URL)
	img.Cost = r.cost()
	return img, err
}

// cost returns the gateway price as text — строка или число; иначе пусто:
// цена — учет, и ее странный тип не должен ломать получение картинки.
func (r reply) cost() string {
	for _, raw := range []json.RawMessage{r.ProviderMetadata.Gateway.Cost, r.Usage.Cost} {
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
		var n json.Number
		if json.Unmarshal(raw, &n) == nil && n != "" {
			return n.String()
		}
	}
	return ""
}

// statusError turns the gateway's code into words for the person.
func statusError(code int) error {
	switch code {
	case http.StatusOK:
		return nil
	case http.StatusTooManyRequests:
		return ErrRateLimited
	case http.StatusPaymentRequired:
		return ErrNoCredit
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrKeyRefused
	}
	return fmt.Errorf("шлюз ответил кодом %d", code)
}

// readLimited reads the reply up to limit bytes (0 — по умолчанию): больше — ErrTooBig.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = defaultMax
	}
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, ErrTooBig
	}
	return raw, nil
}

// rasterTypes — типы, которые принимает окно; всё остальное (svg, gif) — не картинка модели.
var rasterTypes = []string{"image/png", "image/jpeg", "image/webp"}

// ParseDataURL reads data:<mime>;base64,<...>: ссылка на чужой адрес не
// скачивается — окно не ходит по адресам из ответа модели.
func ParseDataURL(u string) (Image, error) {
	head, b64, ok := strings.Cut(u, ",")
	mime, enc, _ := strings.Cut(strings.TrimPrefix(head, "data:"), ";")
	if !ok || !strings.HasPrefix(head, "data:") || !slices.Contains(rasterTypes, mime) || enc != "base64" {
		return Image{}, ErrNoImage
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	// Байты — то, чем названы: svg и html под видом картинки не принимаются (ревью #683).
	if err != nil || len(data) == 0 || http.DetectContentType(data) != mime {
		return Image{}, ErrNoImage
	}
	return Image{Data: data, MIME: mime}, nil
}

// redactKey keeps the key out of an error text.
func redactKey(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "***")
}
