package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDesktopName(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "local")
	t.Setenv("APPDATA", "roaming")
	if installDir() != filepath.Join("local", "Programs", "DVK") || appName != "DVK" ||
		uninstKey != `Software\Microsoft\Windows\CurrentVersion\Uninstall\DVK` {
		t.Fatal("installation identity changed")
	}
	if startMenuLink() != filepath.Join("roaming", "Microsoft", "Windows", "Start Menu", "Programs", "DVK Desktop.lnk") || displayName != "DVK Desktop" {
		t.Error(startMenuLink())
	}
	for path, want := range map[string][]string{
		"../build/Info.plist":    {"<key>CFBundleName</key><string>DVK Desktop</string>", "<key>CFBundleDisplayName</key><string>DVK Desktop</string>", "<key>CFBundleIdentifier</key><string>com.daniilvdovin.kb</string>", "<key>CFBundleExecutable</key><string>kb</string>"},
		"../frontend/index.html": {"<title>DVK Desktop</title>", "Обновление DVK Desktop", `aria-label="DVK Desktop"`},
		"../menubar_darwin.m":    {"Выйти из DVK Desktop", "DVK Desktop — поиск"},
		"../menubar_windows.go":  {"Открыть DVK Desktop", "DVK Desktop · Ctrl"},
		"sys_windows.go":         {`"DisplayName": displayName`, "run.SetStringValue(appName,", `$s.Description = $env:KB_DESCRIPTION`, `"KB_DESCRIPTION="+displayName`},
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, fragment := range want {
			if !strings.Contains(string(data), fragment) {
				t.Errorf("%s: missing %s", path, fragment)
			}
		}
	}
}

func TestDeviceNames(t *testing.T) {
	for path, want := range map[string][]string{
		"../../internal/adapter/phonepage/static/index.html":           {"<title>DVK</title>", "Обновления DVK</h3>", "На компьютере откройте DVK Desktop", `name="apple-mobile-web-app-title" content="DVK"`},
		"../../internal/adapter/phonepage/static/manifest.webmanifest": {`"name": "DVK"`, `"short_name": "DVK"`},
		"../../mobile/android/app/src/main/AndroidManifest.xml":        {`android:label="DVK"`},
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range want {
			if !strings.Contains(string(b), v) {
				t.Errorf("%s: missing %q", path, v)
			}
		}
		if strings.Contains(string(b), "DVK HOME") {
			t.Errorf("old mobile name in %s", path)
		}
	}
}

func TestShortcutMigration(t *testing.T) {
	for _, tc := range []struct {
		old, current             linkState
		create, rename, conflict bool
	}{
		{absent, absent, true, false, false}, {owned, absent, false, true, false}, {foreign, absent, true, false, false},
		{owned, owned, false, false, false}, {absent, owned, false, false, false}, {foreign, owned, false, false, false},
		{owned, foreign, false, false, true}, {absent, foreign, false, false, true}, {foreign, foreign, false, false, true},
	} {
		create, rename, err := shortcutPlan(tc.old, tc.current)
		if create != tc.create || rename != tc.rename || (err != nil) != tc.conflict {
			t.Errorf("plan %+v produced %v %v %v", tc, create, rename, err)
		}
	}
}

func TestUnreadableShortcutDoesNotBlockUninstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses non-Windows stubs to simulate a shortcut read failure")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	if err := uninstall([]string{"/fromtemp"}); err != nil {
		t.Fatal(err)
	}
}

func TestWindowAndAbout(t *testing.T) {
	data, err := os.ReadFile("../main.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(strings.Join(strings.Fields(string(data)), " "), `Title: "DVK Desktop",`) != 2 {
		t.Error("window and About must both show DVK Desktop")
	}
}

func TestShortcutOwnership(t *testing.T) {
	const exe = `C:\Users\Иван\Programs\DVK\DVK Desktop.exe`
	const legacy = `C:\Users\Иван\Programs\DVK\kb.exe`
	for _, tc := range []struct {
		target, args string
		want         bool
	}{
		{exe, "", true},
		{`c:\users\иван\Programs\DVK\KB.EXE`, "", true},
		{exe, "--custom", false},
		{legacy, "--custom", false},
		{`C:\Other\kb.exe`, "", false},
		{`C:\Other\DVK Desktop.exe`, "", false},
		{"", "", false},
	} {
		if belongsToApp(tc.target, tc.args, exe, legacy) != tc.want {
			t.Errorf("target %q args %q", tc.target, tc.args)
		}
	}
}

func TestShortcutChangesFollowSuccessfulLaunch(t *testing.T) {
	main, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(main)
	apply := strings.Index(body, "tx.apply(")
	install := strings.Index(body, "installShortcut(exe")
	if apply < 0 || install <= apply || strings.Contains(body[:apply], "prepareShortcut(exe") {
		t.Fatal("do not migrate before launch is confirmed")
	}
	source, err := os.ReadFile("links_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(source), ".bak") {
		t.Error("do not archive duplicate shortcuts across volumes")
	}
}
