package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"unsafe"

	"github.com/daniil/kb-engine/desktop/internal/ozonhandoff"
	"golang.org/x/sys/windows/registry"
)

const (
	mbOK           = 0x0
	mbOKCancel     = 0x1
	mbIconInfo     = 0x40
	mbIconError    = 0x10
	mbIconQuestion = 0x20
	idOK           = 1
	mbInfo         = mbOK | mbIconInfo
	mbError        = mbOK | mbIconError
)

var messageBox = syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW")

func message(title, text string, flags uintptr) uintptr {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(text)
	r, _, _ := messageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags)
	return r
}

func confirm(title, text string) bool { return message(title, text, mbOKCancel|mbIconQuestion) == idOK }

func powershell() string {
	return filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
}

func hidden(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return cmd
}

// An empty icon means retarget an owned shortcut, preserving its other properties.
// Recheck ownership on the same COM object that will be saved.
func saveShortcut(link, target, icon string) error {
	cmd := hidden(exec.Command(powershell(), "-NoProfile", "-NonInteractive", "-Command", `
$ErrorActionPreference = "Stop"
$exists = Test-Path -LiteralPath $env:KB_LINK
$s = (New-Object -ComObject WScript.Shell).CreateShortcut($env:KB_LINK)
if ($env:KB_ICON) {
    if ($exists) { throw "Shortcut already exists" }
    $s.TargetPath = $env:KB_TARGET
    $s.IconLocation = $env:KB_ICON
    $s.WorkingDirectory = Split-Path -LiteralPath $env:KB_TARGET
} else {
    if (!$exists -or ($s.TargetPath -ne $env:KB_TARGET -and $s.TargetPath -ne $env:KB_LEGACY_TARGET) -or $s.Arguments) { throw "Shortcut changed" }
    if ($s.TargetPath -ceq $env:KB_TARGET -and $s.Description -ceq $env:KB_DESCRIPTION) { exit 0 }
    $s.TargetPath = $env:KB_TARGET
}
$s.Description = $env:KB_DESCRIPTION
$s.Save()`))
	cmd.Env = append(os.Environ(), "KB_LINK="+link, "KB_TARGET="+target, "KB_ICON="+icon,
		"KB_LEGACY_TARGET="+filepath.Join(filepath.Dir(target), legacyLauncher), "KB_DESCRIPTION="+displayName)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

func readRegistration(key registry.Key, name string, commands ...string) (linkState, error) {
	value, valueType, err := key.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return absent, nil
	}
	if err == nil && valueType == registry.SZ {
		for _, command := range commands {
			if strings.EqualFold(value, command) {
				return owned, nil
			}
		}
	}
	if err != nil && !errors.Is(err, registry.ErrUnexpectedType) {
		return foreign, err
	}
	return foreign, nil
}

func checkRegistrationValue(key registry.Key, name string, commands ...string) error {
	state, err := readRegistration(key, name, commands...)
	if err != nil {
		return err
	}
	if state == foreign {
		return errors.New("регистрация DVK в Windows занята другой командой")
	}
	return nil
}

func uninstallCommand(dir string) string {
	return runCommand(filepath.Join(dir, "DVK-Uninstall.exe")) + " /uninstall"
}

func checkRegistration(dir string) error {
	exe, legacy := filepath.Join(dir, launcher), filepath.Join(dir, legacyLauncher)
	for _, entry := range []struct {
		path, name string
		commands   []string
	}{
		{uninstKey, "UninstallString", []string{uninstallCommand(dir)}},
		{runKey, appName, []string{runCommand(exe), runCommand(legacy)}},
		{ozonCommandKey, "", []string{ozonPreviewCommand(exe), ozonPreviewCommand(legacy)}},
	} {
		k, err := registry.OpenKey(registry.CURRENT_USER, entry.path, registry.QUERY_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		err = checkRegistrationValue(k, entry.name, entry.commands...)
		_ = k.Close()
		if err != nil {
			return fmt.Errorf("проверка %s: %w", entry.path, err)
		}
	}
	return nil
}

func register(dir, exe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close() //nolint:errcheck
	if err := checkRegistrationValue(k, "UninstallString", uninstallCommand(dir)); err != nil {
		return err
	}
	for name, v := range map[string]string{
		"DisplayName": displayName, "DisplayVersion": version, "Publisher": publisher,
		"DisplayIcon": filepath.Join(dir, "dvk.ico"), "InstallLocation": dir,
		"UninstallString": uninstallCommand(dir),
	} {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	for _, name := range []string{"NoModify", "NoRepair"} {
		if err := k.SetDWordValue(name, 1); err != nil {
			return err
		}
	}
	run, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer run.Close() //nolint:errcheck
	if err := checkRegistrationValue(run, appName, runCommand(exe), runCommand(filepath.Join(dir, legacyLauncher))); err != nil {
		return err
	}
	if err := run.SetStringValue(appName, runCommand(exe)); err != nil {
		return err
	}
	if err := registerOzonPreview(exe); err != nil {
		return fmt.Errorf("не удалось зарегистрировать ссылку предпросмотра Ozon: %w", err)
	}
	return nil
}

const (
	ozonProtocolKey = `Software\Classes\` + ozonhandoff.Scheme
	ozonCommandKey  = ozonProtocolKey + `\shell\open\command`
)

func ozonPreviewCommand(exe string) string {
	return `"` + exe + `" ` + ozonhandoff.LaunchFlag + ` "%1"`
}

func registerOzonPreview(exe string) error {
	command, _, err := registry.CreateKey(registry.CURRENT_USER, ozonCommandKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer command.Close() //nolint:errcheck
	if err := checkRegistrationValue(command, "", ozonPreviewCommand(exe),
		ozonPreviewCommand(filepath.Join(filepath.Dir(exe), legacyLauncher))); err != nil {
		return err
	}
	if err := command.SetStringValue("", ozonPreviewCommand(exe)); err != nil {
		return err
	}
	protocol, err := registry.OpenKey(registry.CURRENT_USER, ozonProtocolKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer protocol.Close() //nolint:errcheck
	if err := protocol.SetStringValue("", "URL:DVK Ozon Preview"); err != nil {
		return err
	}
	return protocol.SetStringValue("URL Protocol", "")
}

func unregisterOzonPreview(dir string) {
	command, err := registry.OpenKey(registry.CURRENT_USER, ozonCommandKey, registry.QUERY_VALUE)
	if err != nil {
		return
	}
	state, err := readRegistration(command, "", ozonPreviewCommand(filepath.Join(dir, launcher)),
		ozonPreviewCommand(filepath.Join(dir, legacyLauncher)))
	_ = command.Close()
	if err != nil || state != owned {
		return
	}
	for _, key := range []string{ozonCommandKey, ozonProtocolKey + `\shell\open`, ozonProtocolKey + `\shell`, ozonProtocolKey} {
		_ = registry.DeleteKey(registry.CURRENT_USER, key)
	}
}

func unregister(dir string) {
	unregisterOzonPreview(dir)
	if k, err := registry.OpenKey(registry.CURRENT_USER, uninstKey, registry.QUERY_VALUE); err == nil {
		state, err := readRegistration(k, "UninstallString", uninstallCommand(dir))
		_ = k.Close()
		if err == nil && state == owned {
			_ = registry.DeleteKey(registry.CURRENT_USER, uninstKey)
		}
	}
	if run, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE|registry.QUERY_VALUE); err == nil {
		state, err := readRegistration(run, appName, runCommand(filepath.Join(dir, launcher)),
			runCommand(filepath.Join(dir, legacyLauncher)))
		if err == nil && state == owned {
			_ = run.DeleteValue(appName)
		}
		_ = run.Close()
	}
}

func runCommand(exe string) string { return `"` + exe + `"` }

// webView2Installed: Evergreen Runtime пишет версию в ключ EdgeUpdate —
// машинный (обе ветки реестра) или пользовательский.
func webView2Installed() bool {
	const id = `{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	for _, p := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\` + id},
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\EdgeUpdate\Clients\` + id},
		{registry.CURRENT_USER, `Software\Microsoft\EdgeUpdate\Clients\` + id},
	} {
		k, err := registry.OpenKey(p.root, p.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetStringValue("pv")
		_ = k.Close()
		if err == nil && v != "" && v != "0.0.0.0" {
			return true
		}
	}
	return false
}

func startArgs(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	return cmd.Start()
}
