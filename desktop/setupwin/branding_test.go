package main

import (
	"os"
	"path/filepath"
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
	if filepath.Base(startMenuLink()) != "DVK Desktop.lnk" {
		t.Error(startMenuLink())
	}
	for path, want := range map[string][]string{
		"../build/Info.plist":    {"<key>CFBundleName</key><string>DVK Desktop</string>", "<key>CFBundleDisplayName</key><string>DVK Desktop</string>", "<key>CFBundleIdentifier</key><string>com.daniilvdovin.kb</string>", "<key>CFBundleExecutable</key><string>kb</string>"},
		"../frontend/index.html": {"<title>DVK Desktop</title>", `aria-label="DVK"`},
		"../menubar_darwin.m":    {"Выйти из DVK Desktop", "DVK Desktop — поиск"},
		"../menubar_windows.go":  {"Открыть DVK Desktop", "DVK Desktop · Ctrl"},
		"sys_windows.go":         {`"DisplayName": displayName`, "run.SetStringValue(appName,"},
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

func TestStartMenuTransition(t *testing.T) {
	for _, tc := range []struct {
		name         string
		old, current linkState
		want         linkAction
	}{
		{"fresh", absent, absent, createLink},
		{"upgrade", owned, absent, moveLink},
		{"repeat", absent, owned, keepLink},
		{"duplicate", owned, owned, retireOldLink},
		{"foreign legacy", foreign, absent, createLink},
		{"foreign legacy after install", foreign, owned, keepLink},
		{"occupied", absent, foreign, conflictLink},
		{"occupied upgrade", owned, foreign, conflictLink},
		{"both foreign", foreign, foreign, conflictLink},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := planLink(tc.old, tc.current); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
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
	const exe = `C:\Users\Иван\Programs\DVK\kb.exe`
	for _, tc := range []struct {
		target, args string
		want         bool
	}{
		{`c:\users\иван\Programs\DVK\KB.EXE`, "", true},
		{exe, "--custom", false},
		{`C:\Other\kb.exe`, "", false},
		{"", "", false},
	} {
		if belongsToApp(tc.target, tc.args, exe) != tc.want {
			t.Errorf("target %q args %q", tc.target, tc.args)
		}
	}
}
