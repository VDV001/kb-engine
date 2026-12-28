package main

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"strings"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
)

// CheckModelConnection checks a draft without saving it or generating content.
func (a *App) CheckModelConnection(kind, base, model, key string) connCheck {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	return a.settings.checkModelDraft(ctx, kind, base, model, key, nil)
}

func (f *folderSettings) draftModelKey(kind, base string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var key string
	var err error
	switch {
	case kind == "img" && strings.TrimRight(f.cfg.Images.URL, "/") == base:
		key, err = f.tokens.Get(imageAccount(f.cfg.Images))
	case kind == "chat" && strings.TrimRight(f.cfg.Chat.WithDefaults().URL, "/") == base:
		key, err = f.chatKeyLocked()
	}
	if err != nil {
		return ""
	}
	return key
}

func (f *folderSettings) checkModelDraft(ctx context.Context, kind, base, model, key string, hc *http.Client) connCheck {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	model, key = strings.TrimSpace(model), strings.TrimSpace(key)
	u, err := url.Parse(base)
	if err != nil || u.User != nil || desktopconfig.CheckServerURL(base) != nil {
		return failed("Проверьте адрес сервера. Для облака нужен адрес https без параметров.")
	}
	if model == "" || (kind != "img" && kind != "chat") {
		return failed("Укажите имя модели из каталога сервиса.")
	}
	if key == "" {
		key = f.draftModelKey(kind, base)
	}
	if key == "" && !(desktopconfig.Chat{URL: base}).Local() {
		return failed("Введите API-ключ для этого адреса. Сохраненный ключ другого сервера не используется.")
	}
	return probeModel(ctx, base, model, key, hc)
}

func probeModel(ctx context.Context, base, model, key string, hc *http.Client) connCheck {
	auth := map[string]string{"https://ai-gateway.vercel.sh/v1": "/credits", "https://openrouter.ai/api/v1": "/key"}[base]
	if auth != "" {
		status, data, err := getWithKey(ctx, base+auth, key, hc)
		if msg := probeFailure(status, err); msg != "" {
			return failed(msg)
		}
		if !validKeyResponse(auth, data) {
			return failed("Сервис не подтвердил ключ. Проверьте адрес и повторите попытку.")
		}
	}
	status, data, err := getWithKey(ctx, base+"/models", key, hc)
	if msg := probeFailure(status, err); msg != "" {
		return failed(msg)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &list) != nil || list.Data == nil {
		return failed("Не удалось прочитать список моделей. Проверьте адрес сервера.")
	}
	prefix := "Сервер отвечает. "
	if auth != "" {
		prefix = "Ключ принят. "
	}
	for _, m := range list.Data {
		if m.ID == model {
			return checked(prefix + "Модель есть в каталоге.")
		}
	}
	return failed(prefix + "Модель не найдена. Сверьте имя с каталогом сервиса.")
}

func validKeyResponse(path string, data []byte) bool {
	var v struct {
		Balance any            `json:"balance"`
		Data    map[string]any `json:"data"`
	}
	if json.Unmarshal(data, &v) != nil {
		return false
	}
	if path == "/key" {
		return len(v.Data) > 0
	}
	switch b := v.Balance.(type) {
	case string:
		return b != ""
	case float64:
		return true
	}
	return false
}

const modelForbidden = "Сервис запретил доступ (403) — проверьте права доступа к модели и сетевые ограничения."

func probeFailure(status int, err error) string {
	switch {
	case err != nil:
		return cmp.Or(networkNote(err), "Нет ответа от сервера. Проверьте адрес и подключение к сети.")
	case status == http.StatusForbidden:
		return modelForbidden
	case status == http.StatusUnauthorized:
		return "Сервис не принял ключ. Проверьте ключ и его права."
	case status == 429:
		return "Слишком много запросов. Повторите проверку через минуту."
	case status != 200:
		return "Сервис не выполнил проверку. Проверьте адрес и повторите попытку."
	}
	return ""
}
