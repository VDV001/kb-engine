package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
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
	if ok && belongsToApp(target, args, exe) {
		return owned, nil
	}
	return foreign, nil
}

// Refresh an existing shortcut before stopping the app. Only a fresh
// install needs a new shortcut once the executable is in place.
func prepareShortcut(exe string) (needsCreation bool, err error) {
	path := startMenuLink()
	state, err := inspectLink(path, exe)
	if err != nil {
		return false, err
	}
	switch state {
	case absent:
		return true, nil
	case owned:
		return false, saveShortcut(path, exe, "")
	default:
		return false, fmt.Errorf("имя %s занято другим ярлыком", path)
	}
}

func uninstallShortcuts(exe string) error {
	path := startMenuLink()
	state, err := inspectLink(path, exe)
	if err != nil || state != owned {
		return err
	}
	return os.Remove(path)
}
