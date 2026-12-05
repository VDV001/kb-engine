package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// put writes size bytes to dir/rel and returns the path.
func put(t *testing.T, dir, rel string, size int) string {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func newStorage(t *testing.T) (*storageDesk, string, string) {
	t.Helper()
	cfg, profile := t.TempDir(), filepath.Join(t.TempDir(), "profile")
	return newStorageDesk(cfg, profile), cfg, profile
}

func itemByID(t *testing.T, d *storageDesk, id string) storageItem {
	t.Helper()
	for _, it := range d.Items() {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("нет пункта %q", id)
	return storageItem{}
}

// Размеры считаются по Stat, содержимое не читается: файл без прав на чтение
// все равно учтен.
func TestStorageDesk_sizes(t *testing.T) {
	d, cfg, profile := newStorage(t)
	put(t, cfg, "chats/a.json", 10)
	put(t, cfg, "chats/b.json", 5)
	put(t, cfg, "prices.json", 7)
	unread := put(t, cfg, "usage.jsonl", 3)
	if err := os.Chmod(unread, 0); err != nil {
		t.Fatal(err)
	}
	put(t, profile, "Default/Cookies", 100)
	for _, c := range []struct {
		id    string
		bytes int64
		files int
	}{{"chats", 15, 2}, {"prices", 7, 1}, {"usage", 3, 1}, {"profile", 100, 1}} {
		it := itemByID(t, d, c.id)
		if it.Bytes != c.bytes || it.Files != c.files {
			t.Errorf("%s: %d байт в %d файлах, нужно %d в %d", c.id, it.Bytes, it.Files, c.bytes, c.files)
		}
	}
}

// Нет папки или файла — это ноль, а не ошибка: свежая установка.
func TestStorageDesk_missingIsZero(t *testing.T) {
	d, _, _ := newStorage(t)
	for _, it := range d.Items() {
		if it.Bytes != 0 || it.Files != 0 {
			t.Errorf("%s: %+v", it.ID, it)
		}
	}
}

func TestStorageOpenUsesKnownLocations(t *testing.T) {
	d, cfg, profile := newStorage(t)
	chats := filepath.Join(cfg, "chats")
	put(t, cfg, "chats/chat.json", 10)
	prices := put(t, cfg, "prices.json", 0)
	usage := filepath.Join(cfg, "usage.jsonl")
	var calls [][]string
	a := &App{storage: d, run: func(name string, args ...string) error {
		calls = append(calls, append([]string{name}, args...))
		return nil
	}}
	for _, c := range []struct{ id, path, mode string }{
		{"chats", chats, storageOpenFolder},
		{"prices", prices, storageRevealFile},
		{"usage", usage, storageOpenParent},
		{"profile", profile, storageOpenParent},
	} {
		it := itemByID(t, d, c.id)
		if it.Path != c.path || it.OpenMode != c.mode {
			t.Errorf("%s = %q (%q), want %q (%q)", c.id, it.Path, it.OpenMode, c.path, c.mode)
		}
		if err := a.StorageOpen(c.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.StorageOpen(prices); err == nil {
		t.Fatal("accepted a path instead of a storage id")
	}
	want := [][]string{openCmd(chats), revealCmd(prices), openCmd(cfg), openCmd(filepath.Dir(profile))}
	if !slices.EqualFunc(calls, want, slices.Equal) {
		t.Errorf("calls = %q, want %q", calls, want)
	}
	if _, err := os.Stat(usage); !os.IsNotExist(err) {
		t.Errorf("missing journal should still be absent: %v", err)
	}
	if _, err := os.Stat(prices); err != nil {
		t.Errorf("opening should preserve the prices file: %v", err)
	}
}

func TestStorageOpenRejectsUnavailableOrUnexpectedLocations(t *testing.T) {
	cfg := t.TempDir()
	profile := filepath.Join(t.TempDir(), "missing", "profile")
	d := newStorageDesk(cfg, profile)
	put(t, cfg, "chats", 3) // chats must be a directory
	if err := os.Mkdir(filepath.Join(cfg, "prices.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	a := &App{storage: d, run: func(string, ...string) error {
		t.Error("unsupported location reached the file manager")
		return nil
	}}
	for _, id := range []string{"chats", "prices", "profile"} {
		if it := itemByID(t, d, id); it.Path == "" || it.OpenMode != "" {
			t.Errorf("unavailable location: %+v", it)
		}
		if err := a.StorageOpen(id); err == nil {
			t.Errorf("%s should not open", id)
		}
	}
}

// Каждая очистка называет, что пропадет; опасна только очистка профиля.
func TestStorageDesk_everyItemSaysWhatIsLost(t *testing.T) {
	d, _, _ := newStorage(t)
	for _, it := range d.Items() {
		if strings.TrimSpace(it.Loses) == "" || it.Name == "" {
			t.Errorf("%s: нет названия или того, что пропадет", it.ID)
		}
		if it.Danger != (it.ID == "profile") {
			t.Errorf("%s: Danger=%v", it.ID, it.Danger)
		}
	}
}

// Очистка одного пункта не задевает соседей; папка остается.
func TestStorageDesk_clearTouchesOnlyItsItem(t *testing.T) {
	d, cfg, _ := newStorage(t)
	put(t, cfg, "chats/a.json", 10)
	put(t, cfg, "prices.json", 7)
	put(t, cfg, "usage.jsonl", 3)
	if err := d.Clear("chats"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "chats")); err != nil {
		t.Errorf("папка чатов должна остаться: %v", err)
	}
	if it := itemByID(t, d, "chats"); it.Bytes != 0 {
		t.Errorf("чаты не очищены: %+v", it)
	}
	if itemByID(t, d, "prices").Bytes != 7 || itemByID(t, d, "usage").Bytes != 3 {
		t.Error("очистка чатов задела соседей")
	}
	if err := d.Clear("prices"); err != nil || itemByID(t, d, "prices").Bytes != 0 {
		t.Errorf("prices: %v", err)
	}
	if err := d.Clear("usage"); err != nil || itemByID(t, d, "usage").Bytes != 0 {
		t.Errorf("usage: %v", err)
	}
}

func TestStorageClearRejectsSymbolicLinkToDirectory(t *testing.T) {
	d, cfg, profile := newStorage(t)
	for _, target := range []struct{ id, path string }{
		{"chats", filepath.Join(cfg, "chats")},
		{"profile", profile},
	} {
		t.Run(target.id, func(t *testing.T) {
			outside := t.TempDir()
			keep := put(t, outside, "keep.txt", 5)
			if err := os.Symlink(outside, target.path); err != nil {
				t.Skipf("symbolic links unavailable: %v", err)
			}
			if err := d.Clear(target.id); err == nil {
				t.Error("cleared a symbolic link instead of refusing the directory")
			}
			if info, err := os.Stat(keep); err != nil || info.Size() != 5 {
				t.Fatalf("file outside storage changed: %v", err)
			}
		})
	}
}

func TestStorageDesk_clearUnknownRefused(t *testing.T) {
	d, cfg, _ := newStorage(t)
	put(t, cfg, "config.json", 9)
	for _, id := range []string{"", "nope", "config", "../config.json"} {
		if err := d.Clear(id); err == nil {
			t.Errorf("Clear(%q) не отказал", id)
		}
	}
	if _, err := os.Stat(filepath.Join(cfg, "config.json")); err != nil {
		t.Errorf("настройки не должны быть тронуты: %v", err)
	}
}

// Профиль занят запущенным браузером (Chrome кладет SingletonLock): отказ, ничего
// не стерто. Без замка — стирается целиком.
func TestStorageDesk_clearProfileRefusedWhileBrowserRuns(t *testing.T) {
	d, _, profile := newStorage(t)
	put(t, profile, "Default/Cookies", 100)
	if err := os.Symlink("host-1234", filepath.Join(profile, "SingletonLock")); err != nil {
		t.Fatal(err)
	}
	err := d.Clear("profile")
	if err == nil || !strings.Contains(err.Error(), "запущен") {
		t.Fatalf("нужен отказ «браузер запущен», получили %v", err)
	}
	if itemByID(t, d, "profile").Bytes != 100 {
		t.Fatal("профиль тронут при отказе")
	}
	if err := os.Remove(filepath.Join(profile, "SingletonLock")); err != nil {
		t.Fatal(err)
	}
	if err := d.Clear("profile"); err != nil {
		t.Fatal(err)
	}
	if it := itemByID(t, d, "profile"); it.Bytes != 0 {
		t.Errorf("профиль не очищен: %+v", it)
	}
}

func TestBrowserProfileDir_isTheCLIDefault(t *testing.T) {
	if got := browserProfileDir(); !strings.HasSuffix(got, filepath.Join("kb-browser", "profile")) {
		t.Errorf("путь профиля разошелся с CLI: %s", got)
	}
}

func TestApp_storageNilIsSafe(t *testing.T) {
	a := &App{}
	if a.StorageItems() != nil || a.StorageClear("chats") == nil {
		t.Error("без хранилища: пусто и отказ, не паника")
	}
}
