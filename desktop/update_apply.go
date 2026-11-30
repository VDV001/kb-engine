package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"time"

	"github.com/daniil/kb-engine/internal/usecase/selfupdate"
	wr "github.com/wailsapp/wails/v2/pkg/runtime"
)

// applyBuild is what Install does with a verified build (#651): на Mac — подмена
// бандла и перезапуск окна, на Windows — запуск установщика (он ставит поверх
// запущенного окна), иначе проверенный файл кладется в «Загрузки».
func applyBuild(app *App, home string) func(context.Context, string, selfupdate.Offer) error {
	return func(_ context.Context, path string, offer selfupdate.Offer) error {
		version := offer.Version().String()
		exe, _ := os.Executable()
		exe, _ = filepath.EvalSymlinks(exe)
		switch goruntime.GOOS {
		case "darwin":
			if bundle, ok := bundleOf(exe); ok {
				if err := installMac(path, bundle); err != nil {
					return err
				}
				app.update.noteRestart(version)
				service := os.Getenv("XPC_SERVICE_NAME")
				restartLater(app, restartCommand(service, os.Getuid(), bundle, os.Getpid()), service == launchdLabel)
				return nil
			}
		case "windows":
			saved, err := saveForManual(home, path, version) // установщику нужен файл, а временный Install стирает
			if err != nil {
				return err
			}
			// ponytail: на настоящем Windows не запускалось (#651); потолок — установщик без прав
			// на каталог окна; путь вверх — запуск от имени пользователя с UAC.
			if err := startVerifiedWindowsInstaller(saved, offer, func(path string) error {
				return exec.Command(path).Start()
			}); err != nil {
				return err
			}
			app.update.noteSaved(saved)
			app.update.noteRestart(version)
			restartLater(app, nil, false)
			return nil
		}
		saved, err := saveForManual(home, path, version)
		if err == nil {
			app.update.noteSaved(saved)
		}
		return err
	}
}

func startVerifiedWindowsInstaller(path string, offer selfupdate.Offer, start func(string) error) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	if err := offer.VerifyAsset(file); err != nil {
		return fmt.Errorf("копия установщика не прошла проверку: %w", err)
	}
	// ponytail: проверка привязана к чтению файла, запуск — к его имени.
	// Для защиты от подмены после проверки нужен handle Windows, запрещающий запись и переименование до запуска.
	return start(path)
}

// restartLater restarts the window a moment later: человек успевает увидеть
// шаг «Перезапускаюсь». Под launchd (launchd) команда сама перезапускает службу
// и убивает это окно; иначе помощник стартует, окно закрывается.
func restartLater(app *App, cmd *exec.Cmd, launchd bool) {
	go func() {
		time.Sleep(1500 * time.Millisecond)
		switch {
		case cmd != nil && launchd:
			_ = cmd.Run()
		case cmd != nil:
			_ = cmd.Start()
		}
		time.Sleep(500 * time.Millisecond)
		wr.Quit(app.ctx)
	}()
}
