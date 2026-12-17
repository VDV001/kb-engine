// DVK-Setup.exe — установщик окна DVK на Windows (#622, этап 5; решение
// владельца 15.11: установщик .exe). Без NSIS и прав администратора: ставит в
// %LOCALAPPDATA%\Programs\DVK, ярлык в «Пуск», автозапуск при входе (окно
// живет в трее и отвечает телефону), запись в «Параметры → Приложения» для
// удаления. Файлы окна вшиты в установщик (payload/, кладет рецепт
// just desktop-windows). Данные окна (%APPDATA%\kb-desktop) и ключи в
// Диспетчере учетных данных удаление не трогает — это данные человека.
package main

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

//go:embed all:payload
var payload embed.FS

// files — что ставится; без любого из них сборка установщика неполная.
var files = []string{launcher, "kbengine.exe", "kb-listen.exe", "kb-extract.exe", "dvk.ico"}

const (
	appName        = "DVK"
	displayName    = "DVK Desktop"
	launcher       = displayName + ".exe"
	legacyLauncher = "kb.exe"
	publisher      = "Daniil Vdovin"
	uninstKey      = `Software\Microsoft\Windows\CurrentVersion\Uninstall\DVK`
	runKey         = `Software\Microsoft\Windows\CurrentVersion\Run`
)

// version — подставляет рецепт: -ldflags "-X main.version=…".
var version = "dev"

func main() {
	args := os.Args[1:]
	if !slices.Contains(args, "/uninstall") || slices.Contains(args, "/fromtemp") {
		unlock, lockErr := lockSetup()
		if lockErr != nil {
			message(displayName, "Не удалось получить блокировку установки. Проверьте, не запущен ли другой установщик.", mbError)
			os.Exit(1)
		}
		defer unlock()
	}
	var err error
	switch {
	case slices.Contains(args, "/uninstall"):
		err = uninstall(args)
	default:
		err = install()
	}
	if err != nil && !errors.Is(err, errCancelled) {
		message(displayName, err.Error(), mbError)
		os.Exit(1)
	}
}

var errCancelled = errors.New("отменено")

func installDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", appName)
}

func checkPayload() error {
	for _, f := range files {
		if _, err := fs.Stat(payload, "payload/"+f); err != nil {
			return fmt.Errorf("установщик собран без %s — соберите его заново: just desktop-windows", f)
		}
	}
	return nil
}

func install() error {
	if err := checkPayload(); err != nil {
		return err
	}
	dir := installDir()
	note := ""
	if !webView2Installed() {
		note = "\n\nВ Windows нет WebView2 Runtime — без него окно не откроется. Поставьте его с https://go.microsoft.com/fwlink/p/?LinkId=2124703 (бесплатно, от Microsoft)."
	}
	if !confirm("Установка "+displayName+" "+version, "Установить "+displayName+" в "+dir+"?\n\n"+displayName+" будет запускаться при входе в Windows и жить в трее у часов: так окно отвечает телефону. Отключить — Параметры → Приложения → Автозагрузка."+note) {
		return errCancelled
	}
	return installPackage(dir)
}

func installPackage(dir string) error {
	exe := filepath.Join(dir, launcher)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return errors.New("не удалось создать папку установки")
	}
	if err := waitClosed(dir); err != nil {
		return err
	}
	if err := recoverUpdate(dir); err != nil {
		return errors.New("не удалось восстановить прерванное обновление. Резерв сохранён в " + pending)
	}
	if err := checkShortcut(exe); err != nil {
		return fmt.Errorf("не удалось проверить ярлык в «Пуск»: %w", err)
	}
	if err := checkRegistration(dir); err != nil {
		return err
	}
	tx, err := prepare(dir, func(name string) ([]byte, error) {
		if name == "DVK-Uninstall.exe" {
			self, err := os.Executable()
			if err != nil {
				return nil, err
			}
			return os.ReadFile(self)
		}
		return payload.ReadFile("payload/" + name)
	})
	if err != nil {
		return fmt.Errorf("не удалось подготовить комплект: %w", err)
	}
	if err := tx.apply(func() error { return launchWindow(exe) }); err != nil {
		return err
	}
	// Keep both paths runnable until every Windows entry points at the new one.
	registrationErr := register(dir, exe)
	shortcutErr := installShortcut(exe, filepath.Join(dir, "dvk.ico"))
	if err := errors.Join(registrationErr, shortcutErr); err != nil {
		return fmt.Errorf("окно готово, но настройка Windows не завершена. Закройте DVK Desktop и повторите установку: %w", err)
	}
	if err := tx.finishLauncherMigration(); err != nil {
		return fmt.Errorf("окно готово, прежний путь запуска не удалось убрать: %w", err)
	}
	message(displayName+" установлен", "Готово. "+displayName+" открыт; дальше — ярлык в «Пуск», значок в трее или Ctrl+Alt+Space.", mbInfo)
	return nil
}

func uninstall(args []string) error {
	dir := installDir()
	// Удалитель не может стереть сам себя: копия во временной папке
	// перезапускается и уже оттуда убирает папку установки.
	self, _ := os.Executable()
	if !slices.Contains(args, "/fromtemp") {
		if !confirm("Удаление "+displayName, "Удалить "+displayName+" из "+dir+"?\n\nНастройки, доступы и память окна (%APPDATA%\\kb-desktop) и ключи в Диспетчере учетных данных останутся.") {
			return errCancelled
		}
		tmpDir, err := os.MkdirTemp("", "DVK-Uninstall-")
		if err != nil {
			return err
		}
		tmp := filepath.Join(tmpDir, "DVK-Uninstall.exe")
		if err := copyFile(self, tmp); err != nil {
			return err
		}
		return startArgs(tmp, "/uninstall", "/fromtemp")
	}
	return uninstallPackage(dir)
}

func uninstallPackage(dir string) error {
	if err := waitClosed(dir); err != nil {
		return err
	}
	if err := recoverUpdate(dir); err != nil {
		return errors.New("сначала завершите восстановление обновления")
	}
	tx := transaction{dir: dir, entries: make(map[string]revision)}
	if err := tx.snapshot(); err != nil {
		return err
	}
	note := ""
	if err := uninstallShortcuts(filepath.Join(dir, launcher)); err != nil {
		note = "\n\nНе удалось убрать ярлык в «Пуск» — " + err.Error()
	}
	for _, name := range updateNames() {
		want := tx.entries[name].Old
		path := filepath.Join(dir, name)
		got, err := digest(path)
		if err != nil || got != want {
			return fmt.Errorf("изменён %s", name)
		}
		if want == "" {
			continue
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	unregister(dir)
	_ = os.Remove(dir) // only if empty
	message(displayName+" удален", displayName+" удален."+note, mbInfo)
	return nil
}

func startMenuLink() string {
	return shortcutPath(displayName)
}

func shortcutPath(name string) string {
	return filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", name+".lnk")
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return writeNew(to, b)
}
