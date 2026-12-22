package imagegen_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/imagegen"
)

const pngB64 = "iVBORw0KGgoAAAANSUhEUg==" // сигнатура PNG: клиент сверяет байты с названным типом

func gateway(t *testing.T, status int, body string, seen *map[string]any, auth *string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path %s", r.URL.Path)
		}
		if auth != nil {
			*auth = r.Header.Get("Authorization")
		}
		if seen != nil {
			_ = json.NewDecoder(r.Body).Decode(seen)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
}

// Запрос — как у чата шлюза: модальности текст+картинка, ключ в заголовке,
// референсы — data URL; ответ — первая картинка choices[0].message.images (#678).
func TestGenerate(t *testing.T) {
	var seen map[string]any
	var auth string
	srv := gateway(t, 200, `{"choices":[{"message":{"images":[{"image_url":{"url":"data:image/png;base64,`+pngB64+`"}}]}}]}`, &seen, &auth)
	defer srv.Close()
	c := imagegen.Client{URL: srv.URL + "/v1", Model: "google/gemini-3.1-flash-image", Key: "k-secret", HTTP: srv.Client()}
	img, err := c.Generate(context.Background(), "инфографика", [][]byte{[]byte("ref")})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := base64.StdEncoding.DecodeString(pngB64)
	if string(img.Data) != string(want) || img.MIME != "image/png" {
		t.Errorf("image %q %q", img.Data, img.MIME)
	}
	if auth != "Bearer k-secret" {
		t.Errorf("auth %q", auth)
	}
	if seen["model"] != "google/gemini-3.1-flash-image" || len(seen["modalities"].([]any)) != 2 {
		t.Errorf("request %v", seen)
	}
	content := seen["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if len(content) != 2 || !strings.HasPrefix(content[1].(map[string]any)["image_url"].(map[string]any)["url"].(string), "data:") {
		t.Errorf("content %v — prompt then the reference as a data URL", content)
	}
}

// Отказы шлюза — словами для человека; ключ в текст не попадает.
func TestGenerateRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"no credit":  {402, `{"error":{"message":"insufficient credits"}}`, imagegen.ErrNoCredit},
		"key limit":  {403, `{"error":{"message":"key limit"}}`, imagegen.ErrKeyRefused},
		"bad key":    {401, `{}`, imagegen.ErrKeyRefused},
		"no image":   {200, `{"choices":[{"message":{"content":"только текст"}}]}`, imagegen.ErrNoImage},
		"empty":      {200, `{"choices":[]}`, imagegen.ErrNoImage},
		"not base64": {200, `{"choices":[{"message":{"images":[{"image_url":{"url":"https://evil/x.png"}}]}}]}`, imagegen.ErrNoImage},
	} {
		srv := gateway(t, c.status, c.body, nil, nil)
		cl := imagegen.Client{URL: srv.URL + "/v1", Model: "m", Key: "k-secret", HTTP: srv.Client()}
		_, err := cl.Generate(context.Background(), "x", nil)
		srv.Close()
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), "k-secret") {
			t.Errorf("%s: the key is in the error", name)
		}
	}
}

// Ответ больше предела отбрасывается, а не копится в памяти.
func TestGenerateLimitsTheReply(t *testing.T) {
	srv := gateway(t, 200, `{"choices":[{"message":{"images":[{"image_url":{"url":"data:image/png;base64,`+strings.Repeat("A", 1<<20)+`"}}]}}]}`, nil, nil)
	defer srv.Close()
	c := imagegen.Client{URL: srv.URL + "/v1", Model: "m", Key: "k", HTTP: srv.Client(), MaxBytes: 1 << 16}
	if _, err := c.Generate(context.Background(), "x", nil); !errors.Is(err, imagegen.ErrTooBig) {
		t.Errorf("%v", err)
	}
}

// Цена вызова приходит от шлюза (providerMetadata.gateway.cost, строкой или
// числом); нет — пусто, а не ноль (вызов «без счета», а не бесплатный).
func TestGenerateCost(t *testing.T) {
	for name, c := range map[string]struct{ meta, want string }{
		"string": {`"providerMetadata":{"gateway":{"cost":"0.068"}},`, "0.068"},
		"number": {`"providerMetadata":{"gateway":{"cost":0.139}},`, "0.139"},
		"none":   {``, ""},
		"null":   {`"providerMetadata":{"gateway":{"cost":null}},`, ""},
	} {
		srv := gateway(t, 200, `{`+c.meta+`"choices":[{"message":{"images":[{"image_url":{"url":"data:image/png;base64,`+pngB64+`"}}]}}]}`, nil, nil)
		cl := imagegen.Client{URL: srv.URL + "/v1", Model: "m", Key: "k", HTTP: srv.Client()}
		img, err := cl.Generate(context.Background(), "x", nil)
		srv.Close()
		if err != nil || img.Cost != c.want {
			t.Errorf("%s: cost %q, %v", name, img.Cost, err)
		}
	}
}

// Шлюз не уводит ключ и данные редиректом: ни на чужой хост, ни на тот же по
// http (ревью #683, п.1).
func TestGenerateDoesNotFollowRedirects(t *testing.T) {
	hit := false
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer evil.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c := imagegen.Client{URL: srv.URL + "/v1", Model: "m", Key: "k-secret"} // HTTP по умолчанию
	if _, err := c.Generate(context.Background(), "x", [][]byte{[]byte("photo")}); err == nil {
		t.Error("a redirect was followed")
	}
	if hit {
		t.Error("the request reached the redirect target")
	}
}

// Цена списанного вызова читается, даже когда картинки нет (ревью #683, п.7).
func TestGenerateKeepsTheCostWithoutAnImage(t *testing.T) {
	srv := gateway(t, 200, `{"providerMetadata":{"gateway":{"cost":"0.068"}},"choices":[{"message":{"content":"только текст"}}]}`, nil, nil)
	defer srv.Close()
	c := imagegen.Client{URL: srv.URL + "/v1", Model: "m", Key: "k", HTTP: srv.Client()}
	img, err := c.Generate(context.Background(), "x", nil)
	if !errors.Is(err, imagegen.ErrNoImage) || img.Cost != "0.068" {
		t.Errorf("cost %q, %v", img.Cost, err)
	}
}

// Только png, jpeg и webp, и байты должны быть тем, чем названы: svg и html под
// видом картинки не принимаются (ревью #683, п.4).
func TestGenerateAcceptsOnlyRealRasterImages(t *testing.T) {
	png := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000"))
	for name, c := range map[string]struct {
		url string
		ok  bool
	}{
		"real png":      {png, true},
		"svg":           {"data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte("<svg onload=alert(1)>")), false},
		"html as png":   {"data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("<html><script>1</script>")), false},
		"gif":           {"data:image/gif;base64," + base64.StdEncoding.EncodeToString([]byte("GIF89a000")), false},
		"mime mismatch": {"data:image/jpeg;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000")), false},
	} {
		srv := gateway(t, 200, `{"choices":[{"message":{"images":[{"image_url":{"url":"`+c.url+`"}}]}}]}`, nil, nil)
		cl := imagegen.Client{URL: srv.URL + "/v1", Model: "m", Key: "k", HTTP: srv.Client()}
		_, err := cl.Generate(context.Background(), "x", nil)
		srv.Close()
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

type imageGatewayTransport func(*http.Request) (*http.Response, error)

func (fn imageGatewayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestGenerateReadsOpenRouterUsageCost(t *testing.T) {
	client := imagegen.Client{
		URL: "https://openrouter.ai/api/v1", Model: "google/gemini-3-pro-image", Key: "test-key",
		HTTP: &http.Client{Transport: imageGatewayTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() != "https://openrouter.ai/api/v1/chat/completions" ||
				req.Header.Get("Authorization") != "Bearer test-key" {
				t.Error("unexpected OpenRouter endpoint or authorization")
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"cost":0.042},"choices":[{"message":{"images":[{"image_url":{"url":"data:image/png;base64,` + pngB64 + `"}}]}}]}`)),
			}, nil
		})},
	}
	got, err := client.Generate(t.Context(), "инфографика", nil)
	if err != nil || got.MIME != "image/png" || got.Cost != "0.042" {
		t.Fatalf("generated image: mime=%q cost=%q err=%v", got.MIME, got.Cost, err)
	}
}

func TestSeedreamVercel(t *testing.T) {
	ref, err := base64.StdEncoding.DecodeString(pngB64)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []bool{false, true} {
		calls := 0
		client := imagegen.Client{URL: "https://ai-gateway.vercel.sh/v1/", Model: "bytedance/seedream-4.5", Key: "fixture", HTTP: &http.Client{Transport: imageGatewayTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Method != "POST" || req.URL.Path != "/v1/images/edits" || req.Header.Get("Authorization") != "Bearer fixture" {
				t.Error("wrong route")
			}
			var payload struct {
				Model, Prompt, Size string
				Images              []struct {
					URL string `json:"image_url"`
				}
				N int
			}
			if json.NewDecoder(req.Body).Decode(&payload) != nil || payload.Model != "bytedance/seedream-4.5" || payload.Prompt != "Товар" || payload.N != 1 || payload.Size != "1728x2304" || len(payload.Images) != 1 || payload.Images[0].URL != "data:image/png;base64,"+pngB64 {
				t.Error("invalid input")
			}
			encoded := pngB64
			if bad {
				encoded = base64.StdEncoding.EncodeToString([]byte("<svg/>"))
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"usage":{"cost":0.04},"data":[{"b64_json":"` + encoded + `"}]}`))}, nil
		})}}
		got, err := client.Generate(t.Context(), "Товар", [][]byte{ref})
		if calls != 1 || got.Cost != "0.04" {
			t.Fatal("retry or missing cost")
		}
		if bad && !errors.Is(err, imagegen.ErrNoImage) {
			t.Fatal("accepted non-raster")
		}
		if !bad && (err != nil || got.MIME != "image/png") {
			t.Fatal("missing image", err)
		}
	}
}

func TestSeedreamNoReference(t *testing.T) {
	c := imagegen.Client{URL: "https://ai-gateway.vercel.sh/v1", Model: "bytedance/seedream-4.5", Key: "fixture", HTTP: &http.Client{Transport: imageGatewayTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/images/generations" {
			t.Fatal("wrong endpoint")
		}
		var data map[string]any
		if json.NewDecoder(r.Body).Decode(&data) != nil || data["images"] != nil || data["prompt"] != "x" {
			t.Fatal("wrong input")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"` + pngB64 + `"}]}`))}, nil
	})}}
	result, err := c.Generate(t.Context(), "x", nil)
	if err != nil || result.MIME != "image/png" || result.Cost != "" {
		t.Fatalf("bad result %v", err)
	}
}

func TestSeedreamEstimate(t *testing.T) {
	verified := time.Date(2026, time.December, 21, 0, 0, 0, 0, time.UTC)
	client := imagegen.Client{URL: "https://ai-gateway.vercel.sh/v1/", Model: "bytedance/seedream-4.5"}
	if got, until := client.EstimateUSD(verified); got != "0.04" || !until.Equal(verified.AddDate(0, 0, 30)) {
		t.Fatalf("expected one image at published rate, got %q", got)
	}
	for _, date := range []time.Time{verified.Add(-time.Second), verified.AddDate(0, 0, 30)} {
		if price, until := client.EstimateUSD(date); price != "" || !until.IsZero() {
			t.Fatal("published rate outside verification window")
		}
	}
	other := client
	other.URL = "https://example.test/v1"
	if price, _ := other.EstimateUSD(verified); price != "" {
		t.Fatal("estimate leaked to a different gateway")
	}
	client.Model = "google/gemini-3-pro-image"
	if price, _ := client.EstimateUSD(verified); price != "" {
		t.Fatal("estimate leaked to a different model")
	}
}

func TestImageResolution(t *testing.T) {
	const seed = "bytedance/seedream-4.5"
	const vercel = "https://ai-gateway.vercel.sh/v1"
	const router = "https://openrouter.ai/api/v1"
	for _, tc := range []struct {
		url, model, size, resolution, pixels string
		valid                                bool
	}{
		{vercel, seed, "1728x2304", "2K", "1728x2304", true},
		{vercel, seed, "1728x2304", "4K", "3520x4704", true},
		{vercel, seed, "2048x2048", "4K", "4096x4096", true},
		{vercel, seed, "2048x2048", "1K", "", false},
		{router, "google/gemini-3-pro-image", "3:4", "2K", "", true},
		{router, "google/gemini-3.1-flash-image", "1:1", "4K", "", true},
		{router, "google/gemini-3.1-flash-image", "", "", "", true},
		{router, "google/gemini-3-pro-image", "3:4", "8K", "", false},
		{vercel, "google/gemini-3-pro-image", "", "4K", "", false},
		{"https://other.test/v1", seed, "1728x2304", "4K", "", false},
	} {
		for _, refs := range [][][]byte{nil, {{137, 80, 78, 71, 13, 10, 26, 10}}} {
			calls := 0
			cl := imagegen.Client{URL: tc.url, Model: tc.model, Size: tc.size, Resolution: tc.resolution, Key: "fixture", HTTP: &http.Client{Transport: imageGatewayTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				var body map[string]any
				if json.NewDecoder(req.Body).Decode(&body) != nil {
					t.Fatal("decode")
				}
				if tc.pixels != "" {
					if body["size"] != tc.pixels || body["image_config"] != nil {
						t.Fatalf("wrong size for %v", tc)
					}
				} else if tc.resolution != "" {
					cfg, ok := body["image_config"].(map[string]any)
					if !ok || cfg["image_size"] != tc.resolution || cfg["aspect_ratio"] != tc.size || body["size"] != nil {
						t.Fatalf("bad gateway config %v", tc)
					}
				} else if body["image_config"] != nil {
					t.Fatal("implicit format override")
				}
				return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}}
			_, err := cl.Generate(t.Context(), "prompt", refs)
			if err == nil || tc.valid != (calls == 1) || calls > 1 {
				t.Fatalf("case %+v: %d calls", tc, calls)
			}
		}
	}
}
