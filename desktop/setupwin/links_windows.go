package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func legacyLink() string {
	return filepath.Join(filepath.Dir(startMenuLink()), appName+".lnk")
}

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
	if ok && belongsToApp(target, args, exe) {
		return owned, nil
	}
	return foreign, nil
}

// Check before stopping the running app or replacing its files. Inspect both
// names again at install time because the Start menu may have changed.
func checkShortcutDestination(exe string) error {
	path := startMenuLink()
	state, err := inspectLink(path, exe)
	if err != nil {
		return err
	}
	if state == foreign {
		return fmt.Errorf("имя %s занято другим ярлыком", path)
	}
	return nil
}

func installShortcut(exe, icon string) error {
	old, current := legacyLink(), startMenuLink()
	before, err := inspectLink(old, exe)
	if err != nil {
		return err
	}
	now, err := inspectLink(current, exe)
	if err != nil {
		return err
	}
	switch planLink(before, now) {
	case createLink:
		return createShortcut(current, exe, icon)
	case moveLink:
		// Unlike os.Rename on Windows, MoveFile refuses to replace a destination.
		from, err := windows.UTF16PtrFromString(old)
		if err != nil {
			return err
		}
		to, err := windows.UTF16PtrFromString(current)
		if err != nil {
			return err
		}
		return windows.MoveFile(from, to)
	case retireOldLink:
		return removeOwnedLink(old, exe)
	case conflictLink:
		return fmt.Errorf("имя %s занято другим ярлыком", current)
	}
	return nil
}

func removeOwnedLink(path, exe string) error {
	state, err := inspectLink(path, exe)
	if err != nil || state != owned {
		return err
	}
	return os.Remove(path)
}

func uninstallShortcuts(exe string) error {
	return errors.Join(removeOwnedLink(startMenuLink(), exe), removeOwnedLink(legacyLink(), exe))
}
