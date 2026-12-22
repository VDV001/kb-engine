package desktopconfig

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
	"uuid"
)

// Images — модель изображений, подключенная человеком (#678): адрес, имя;
// баланс он пополняет сам. Ключ сюда не пишется никогда: он в Связке ключей.
type Images struct {
	URL   string `json:"url,omitempty"`
	Model string `json:"model,omitempty"`
	// KeyID identifies the active credential. Empty uses the legacy account.
	KeyID string `json:"keyId,omitempty"`
}

// On reports whether an image model is connected.
func (i Images) On() bool { return i.URL != "" && i.Model != "" }

// Check validates the settings: пусто целиком — не подключена; иначе адрес — то
// же правило, что у kb-сервера (https или этот Мак), имя — без управляющих символов.
func (i Images) Check() error {
	if i.URL == "" && i.Model == "" {
		return nil
	}
	if i.URL == "" || strings.TrimSpace(i.Model) == "" {
		return fmt.Errorf("%w: модель изображений — нужны и адрес, и имя модели", ErrChatSettings)
	}
	if i.KeyID != "" {
		if _, err := uuid.Parse(i.KeyID); err != nil {
			return fmt.Errorf("%w: неверный идентификатор ключа модели изображений", ErrChatSettings)
		}
	}
	if err := CheckServerURL(i.URL); err != nil {
		return fmt.Errorf("%w: модель изображений: %w", ErrChatSettings, err)
	}
	if utf8.RuneCountInString(i.Model) > 200 || strings.IndexFunc(i.Model, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: имя модели изображений %q", ErrChatSettings, i.Model)
	}
	return nil
}

// ChatImages stores the image workspace selection separately from Markets.
type ChatImages struct {
	Profiles []ImageProfile `json:"profiles,omitempty"`
	Selected string         `json:"selected,omitempty"`
	Model    string         `json:"model,omitempty"`
}

// ImageProfile has a stable ID and a different key handle after each rotation.
type ImageProfile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Gateway  string `json:"gateway"`
	KeyID    string `json:"keyId"`
	Disabled bool   `json:"disabled,omitzero"`
}

// ImageFormat stores the two choices together without any credentials.
type ImageFormat struct {
	Updated    int64  `json:"updated"`
	Size       string `json:"size"`
	Resolution string `json:"resolution"`
}

// ReadImageFormats reads preferences separately so an unrelated write from
// another window cannot roll them back with an old config snapshot.
func ReadImageFormats(configPath string) (map[string]ImageFormat, error) {
	values := map[string]ImageFormat{}
	raw, err := os.ReadFile(configPath + ".image-formats")
	if errors.Is(err, os.ErrNotExist) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, &values); err != nil || values == nil {
		return nil, errors.New("не удалось прочитать форматы")
	}
	return values, nil
}

// SaveImageFormat runs under the same file lock as route changes.
func SaveImageFormat(configPath, key string, value ImageFormat) error {
	values, err := ReadImageFormats(configPath)
	if err != nil {
		return err
	}
	if values[key].Updated > value.Updated {
		return nil
	}
	values[key] = value
	raw, err := json.Marshal(values)
	if err != nil {
		return err
	}
	return writeAtomic(configPath+".image-formats", raw)
}
