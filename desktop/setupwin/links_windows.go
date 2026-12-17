package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func inspectLink(path, exe string) (linkState, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return absent, nil
	}
	if err != nil {
		return foreign, err
	}
	if !info.Mode().IsRegular() {
		return foreign, nil
	}
	// WScript opens an existing shortcut without saving it. Use UTF-8 even on
	// systems whose console code page cannot represent the profile name.
	cmd := hidden(exec.Command(powershell(), "-NoProfile", "-NonInteractive", "-Command", `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$s = (New-Object -ComObject WScript.Shell).CreateShortcut($env:KB_LINK)
[Console]::Write($s.TargetPath + [char]10 + $s.Arguments)`))
	cmd.Env = append(os.Environ(), "KB_LINK="+path)
	out, err := cmd.Output()
	if err != nil {
		return foreign, fmt.Errorf("проверка %s: %w", path, err)
	}
	target, args, ok := strings.Cut(string(out), "\n")
	if ok && belongsToApp(target, args, exe, filepath.Join(filepath.Dir(exe), legacyLauncher)) {
		return owned, nil
	}
	return foreign, nil
}

func checkShortcut(exe string) error {
	dest, err := inspectLink(startMenuLink(), exe)
	if err != nil {
		return err
	}
	_, _, err = shortcutPlan(absent, dest)
	return err
}

// Recheck both paths after a successful launch. A failed update must leave
// the original shortcut for the previous version's uninstaller.
func installShortcut(exe, icon string) error {
	old, current := shortcutPath(appName), startMenuLink()
	prev, err := inspectLink(old, exe)
	if err != nil {
		return err
	}
	dest, err := inspectLink(current, exe)
	if err != nil {
		return err
	}
	create, rename, err := shortcutPlan(prev, dest)
	if err != nil {
		return err
	}
	if create {
		stage, err := os.MkdirTemp(filepath.Dir(current), ".dvk-shortcut-")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(stage) }()
		link := filepath.Join(stage, filepath.Base(current))
		if err := saveShortcut(link, exe, icon); err != nil {
			return err
		}
		return move(link, current)
	}
	if rename {
		if err := saveShortcut(old, exe, ""); err != nil {
			return err
		}
		return move(old, current)
	}
	if err := saveShortcut(current, exe, ""); err != nil {
		return err
	}
	if prev == owned {
		return removeOwnedShortcut(old, exe)
	}
	return nil
}

func removeOwnedShortcut(path, exe string) error {
	state, err := inspectLink(path, exe)
	if err != nil || state != owned {
		return err
	}
	return os.Remove(path)
}

func uninstallShortcuts(exe string) error {
	return errors.Join(removeOwnedShortcut(startMenuLink(), exe), removeOwnedShortcut(shortcutPath(appName), exe))
}
