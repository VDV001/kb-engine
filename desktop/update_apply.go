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
	return func(ctx context.Context, path string, offer selfupdate.Offer) error {
		version := offer.Version().String()
		exe, _ := os.Executable()
		exe, _ = filepath.EvalSymlinks(exe)
		switch goruntime.GOOS {
		case "darwin":
			if bundle, ok := bundleOf(exe); ok {
				pid := os.Getpid()
				managed := os.Getenv("XPC_SERVICE_NAME") == launchdLabel
				if err := installMac(path, bundle, func(candidate string) error {
					if err := verifyMacBundle(ctx, candidate); err != nil {
						return err
					}
					if managed {
						return scheduleAgentReload(ctx, home, bundle, os.Getuid(), pid)
					}
					return nil
				}); err != nil {
					return err
				}
				app.update.noteRestart(version)
				var restart *exec.Cmd
				if !managed {
					restart = restartCommand(bundle, pid)
				}
				restartLater(app, restart)
				return nil
			}
		case "windows":
			saved, err := saveForManual(home, path, version) // установщику нужен файл, а временный Install стирает
			if err != nil {
				return err
			}
			if err := startVerifiedWindowsInstaller(saved, offer, func(path string) error {
				return exec.Command(path).Start()
			}); err != nil {
				return err
			}
			app.update.noteSaved(saved)
			app.update.noteRestart(version)
			restartLater(app, nil)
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

// restartLater lets the user see the restart message before the window quits.
func restartLater(app *App, cmd *exec.Cmd) {
	go func() {
		time.Sleep(1500 * time.Millisecond)
		if cmd != nil {
			_ = cmd.Start()
		}
		time.Sleep(500 * time.Millisecond)
		wr.Quit(app.ctx)
	}()
}
