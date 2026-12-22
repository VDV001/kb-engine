package main

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/filelock"
	"github.com/daniil/kb-engine/internal/adapter/imagegen"
)

const marketsRoute = "markets"
const marketsLabel = "Маркеты"

type chatImageRoute struct {
	id, name, account string
	image             desktopconfig.Images
}
type imageProfileView struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	Models   []string `json:"models"`
	Disabled bool     `json:"disabled"`
}
type imageProfilesView struct {
	Items    []imageProfileView `json:"items"`
	Selected string             `json:"selected"`
	Model    string             `json:"model"`
}

// Only the built-in gateways accept a new chat credential. Never use a URL
// from the renderer with a credential already stored for a different host.
func imageGateway(gateway string) (string, []string) {
	gemini := []string{"google/gemini-3-pro-image", "google/gemini-3.1-flash-image"}
	switch gateway {
	case "vercel":
		return "https://ai-gateway.vercel.sh/v1", append([]string{"bytedance/seedream-4.5"}, gemini...)
	case "openrouter":
		return "https://openrouter.ai/api/v1", gemini
	default:
		return "", nil
	}
}

func chatImageAccount(p desktopconfig.ImageProfile) string {
	return "chat-image-" + p.Gateway + "-" + p.ID + "-" + p.KeyID
}

func profileIndex(profiles []desktopconfig.ImageProfile, id string) int {
	return slices.IndexFunc(profiles, func(p desktopconfig.ImageProfile) bool { return p.ID == id })
}

func selectedImageRoute(cfg desktopconfig.Config) (chatImageRoute, error) {
	choice := cfg.ChatImages
	if choice.Selected == "" || choice.Selected == marketsRoute {
		im := cfg.Images
		if !im.On() || im.Check() != nil {
			return chatImageRoute{}, errImageRoute
		}
		return chatImageRoute{marketsRoute, marketsLabel, imageAccount(im), im}, nil
	}
	i := profileIndex(choice.Profiles, choice.Selected)
	if i < 0 {
		return chatImageRoute{}, errImageRoute
	}
	p := choice.Profiles[i]
	url, models := imageGateway(p.Gateway)
	if p.Disabled || !slices.Contains(models, choice.Model) {
		return chatImageRoute{}, errImageRoute
	}
	if _, err := uuid.Parse(p.KeyID); err != nil {
		return chatImageRoute{}, errImageRoute
	}
	return chatImageRoute{p.ID, p.Name, chatImageAccount(p), desktopconfig.Images{URL: url, Model: choice.Model, KeyID: p.KeyID}}, nil
}

func (f *folderSettings) chatImageClient(expected chatImageRoute) (imagegen.Client, desktopconfig.ImageFormat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	persisted, err := desktopconfig.Read(f.path)
	if err != nil {
		return imagegen.Client{}, desktopconfig.ImageFormat{}, errImageRoute
	}
	current, err := selectedImageRoute(persisted)
	if err != nil || current != expected {
		return imagegen.Client{}, desktopconfig.ImageFormat{}, errImageRoute
	}
	client, err := f.imageClientLocked(current.image, current.account)
	formats, _ := desktopconfig.ReadImageFormats(f.path)
	return client, formats[current.formatKey()], err
}

// ChatImageProfiles never reads or returns a secret.
func (a *App) ChatImageProfiles() imageProfilesView {
	cfg := a.settings.snapshot().cfg
	list := imageProfilesView{Items: []imageProfileView{}, Selected: cfg.ChatImages.Selected, Model: cfg.ChatImages.Model}
	if im := cfg.Images; im.On() {
		list.Items = append(list.Items, imageProfileView{ID: marketsRoute, Name: marketsLabel, Provider: hostOf(im.URL), Models: []string{im.Model}})
		list.Selected = cmp.Or(list.Selected, marketsRoute)
		if list.Selected == marketsRoute {
			list.Model = im.Model
		}
	}
	for _, p := range cfg.ChatImages.Profiles {
		url, models := imageGateway(p.Gateway)
		list.Items = append(list.Items, imageProfileView{ID: p.ID, Name: p.Name, Provider: hostOf(url), Models: models, Disabled: p.Disabled || url == ""})
	}
	return list
}

// Image requests and changes of their keys share a lock between processes.
// Never hold the general configuration lock while waiting for the provider.
func (f *folderSettings) withImageDispatch(action func() error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	acquired := false
	err := filelock.WithContext(ctx, f.path+".image-dispatch", func() error {
		acquired = true
		return action()
	})
	if !acquired {
		if errors.Is(err, filelock.ErrBusy) {
			return errImageBusy
		}
		return errors.New("не удалось проверить занятость модели изображений")
	}
	return err
}

// Serialise route changes with paid dispatch. Never mutate a published slice.
func (a *App) changeImageProfiles(change func(*desktopconfig.Config) error) error {
	g := &a.chatImages
	if !g.mu.TryLock() {
		return errImageBusy
	}
	defer g.mu.Unlock()
	err := a.settings.withImageDispatch(func() error { return a.settings.updateImageProfiles(change) })
	if err == nil {
		g.ticket = ""
	}
	return err
}

func (f *folderSettings) updateImageProfiles(change func(*desktopconfig.Config) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return filelock.With(f.path, func() error {
		next, err := desktopconfig.Read(f.path)
		if err != nil {
			return errors.New("не удалось прочитать настройки изображений")
		}
		if !sameImageSettings(next, f.cfg) {
			return errors.New("настройки изменились в другом окне. Откройте DVK заново")
		}
		if err := change(&next); err != nil {
			return err
		}
		if err := desktopconfig.Write(f.path, next); err != nil {
			return errors.New("не удалось сохранить выбор модели")
		}
		f.cfg.ChatImages = next.ChatImages
		f.publishLocked(false)
		return nil
	})
}

func sameImageSettings(a, b desktopconfig.Config) bool {
	x, y := a.ChatImages, b.ChatImages
	return a.Images == b.Images && x.Selected == y.Selected && x.Model == y.Model && slices.Equal(x.Profiles, y.Profiles)
}

func (a *App) SelectChatImage(id, model string) error {
	return a.changeImageProfiles(func(cfg *desktopconfig.Config) error {
		cfg.ChatImages.Selected = id
		cfg.ChatImages.Model = model
		route, err := selectedImageRoute(*cfg)
		if err != nil || route.id != id || route.image.Model != model {
			return errImageRoute
		}
		if id == marketsRoute {
			cfg.ChatImages.Model = ""
		}
		if _, err = a.settings.imageClientLocked(route.image, route.account); err != nil {
			return errImageRoute
		}
		return nil
	})
}

func (a *App) SetChatImageProfileEnabled(id string, enabled bool) error {
	return a.changeImageProfiles(func(cfg *desktopconfig.Config) error {
		i := profileIndex(cfg.ChatImages.Profiles, id)
		if i < 0 {
			return errImageRoute
		}
		cfg.ChatImages.Profiles[i].Disabled = !enabled
		return nil
	})
}

func (a *App) AddChatImageProfile(name, gateway, key string) error {
	name = strings.TrimSpace(name)
	_, models := imageGateway(gateway)
	if name == "" || utf8.RuneCountInString(name) > 48 || strings.IndexFunc(name, unicode.IsControl) >= 0 || strings.EqualFold(name, marketsLabel) || len(models) == 0 {
		return errors.New("проверьте имя подключения и шлюз")
	}
	return a.writeChatImageKey(key, func(c *desktopconfig.ChatImages, keyID string) (string, error) {
		for _, p := range c.Profiles {
			if strings.EqualFold(p.Name, name) {
				return "", errors.New("выберите другое имя подключения")
			}
		}
		id := uuid.NewV4().String()
		c.Profiles = append(c.Profiles, desktopconfig.ImageProfile{ID: id, Name: name, Gateway: gateway, KeyID: keyID})
		c.Selected, c.Model = id, models[0]
		return "", nil
	})
}

func (a *App) ReplaceChatImageKey(id, key string) error {
	return a.writeChatImageKey(key, func(c *desktopconfig.ChatImages, keyID string) (string, error) {
		i := profileIndex(c.Profiles, id)
		if i < 0 {
			return "", errImageRoute
		}
		old := chatImageAccount(c.Profiles[i])
		c.Profiles[i].KeyID = keyID
		return old, nil
	})
}

// Stage a new credential, publish the new config, then retire the old one.
func (a *App) writeChatImageKey(key string, update func(*desktopconfig.ChatImages, string) (string, error)) error {
	key = strings.TrimSpace(key)
	if key == "" || strings.IndexFunc(key, unicode.IsSpace) >= 0 {
		return errors.New("проверьте ключ подключения")
	}
	keyID := uuid.NewV4().String()
	var old, staged string
	err := a.changeImageProfiles(func(cfg *desktopconfig.Config) error {
		previous, err := update(&cfg.ChatImages, keyID)
		if err != nil {
			return err
		}
		old = previous
		idx := slices.IndexFunc(cfg.ChatImages.Profiles, func(p desktopconfig.ImageProfile) bool { return p.KeyID == keyID })
		if idx < 0 {
			return errImageRoute
		}
		account := chatImageAccount(cfg.ChatImages.Profiles[idx])
		if err = a.settings.tokens.Set(account, key); err != nil {
			return errors.New("не удалось сохранить ключ в системном хранилище")
		}
		staged = account
		return nil
	})
	if err != nil && staged != "" {
		_ = a.settings.tokens.Delete(staged)
	}
	if err == nil && old != "" {
		_ = a.settings.tokens.Delete(old)
	}
	return err
}

func (r chatImageRoute) formatKey() string {
	return r.id + "|" + hostOf(r.image.URL) + "|" + r.image.Model
}

// SaveChatImageFormat uses the already displayed route. It neither sends the
// prompt nor consumes the single-use authorization for a generation.
func (a *App) SaveChatImageFormat(ticket, size, resolution string, updated int64) error {
	g := &a.chatImages
	if !g.mu.TryLock() {
		return errImageBusy
	}
	defer g.mu.Unlock()
	if ticket == "" || ticket != g.ticket {
		return errImageRoute
	}
	return filelock.With(a.settings.path, func() error {
		cfg, err := desktopconfig.Read(a.settings.path)
		if err != nil {
			return errImageRoute
		}
		route, err := selectedImageRoute(cfg)
		if err != nil || route != g.route {
			return errImageRoute
		}
		cl := imagegen.Client{URL: route.image.URL, Model: route.image.Model}
		if updated <= 0 || size == "" || resolution == "" || !cl.SupportsFormat(size, resolution) {
			return errImageRoute
		}
		return desktopconfig.SaveImageFormat(a.settings.path, route.formatKey(), desktopconfig.ImageFormat{Size: size, Resolution: resolution, Updated: updated})
	})
}
