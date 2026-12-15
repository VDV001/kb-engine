package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/desktop/internal/setupready"
)

func TestReadyIdentity(t *testing.T) {
	token := strings.Repeat("a", 32)
	name := setupready.Name(token, 123)
	if name == "" || name == setupready.Name(token, 124) || name == setupready.Name(strings.Repeat("b", 32), 123) {
		t.Fatal("signal must identify this launch and PID")
	}
	for _, bad := range []string{"", "C:\\temp\\secret", strings.Repeat("/", 32), token + "a"} {
		if setupready.Name(bad, 123) != "" {
			t.Fatal("invalid token accepted")
		}
	}
}

func TestAwaitWindow(t *testing.T) {
	for _, tt := range []struct {
		name          string
		ready, exited bool
		want          string
	}{
		{"started only", false, false, "таймаут"}, {"early exit", false, true, "код 17"}, {"handoff exit", true, true, "код 17"}, {"DOM", true, false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := awaitWindow(time.Millisecond, func() (windowState, error) { return windowState{ready: tt.ready, exited: tt.exited, code: 17}, nil })
			if tt.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "OnDomReady") {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func put(t *testing.T, dir, name, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range bundle() {
		put(t, dir, name, "old "+name)
	}
	put(t, dir, "notes", "mine")
	return dir
}

func candidate(name string) ([]byte, error) { return []byte("new " + name), nil }

func checkSet(t *testing.T, dir, prefix string) {
	t.Helper()
	for _, name := range append(bundle(), "notes") {
		want := prefix + name
		if name == "notes" {
			want = "mine"
		}
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v", name, got, err)
		}
	}
}

func TestUpdateTransaction(t *testing.T) {
	for _, mode := range []string{"missing uninstaller", "exit", "ready", "interrupted", "partial", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			dir := fixture(t)
			read := candidate
			if mode == "missing uninstaller" {
				read = func(name string) ([]byte, error) {
					if name == "DVK-Uninstall.exe" {
						return nil, errors.New("secret")
					}
					return candidate(name)
				}
			}
			tx, err := prepare(dir, read)
			checkSet(t, dir, "old ")
			if mode == "missing uninstaller" {
				if err == nil {
					t.Fatal("incomplete bundle accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "partial":
				if err := tx.save("kb.exe"); err != nil {
					t.Fatal(err)
				}
			case "interrupted", "foreign":
				if err := tx.replace(); err != nil {
					t.Fatal(err)
				}
				checkSet(t, dir, "new ")
				if mode == "foreign" {
					put(t, dir, "kb.exe", "mine")
					if recoverUpdate(dir) == nil {
						t.Fatal("overwrote foreign file")
					}
					if b, _ := os.ReadFile(filepath.Join(dir, "kb.exe")); string(b) != "mine" {
						t.Fatal("foreign file lost")
					}
					return
				}
			default:
				called := false
				err = tx.apply(func() error {
					called = true
					checkSet(t, dir, "new ")
					if mode == "exit" {
						return errors.New("early exit")
					}
					return nil
				})
				if !called || (err != nil) != (mode == "exit") {
					t.Fatalf("launch=%v err=%v", called, err)
				}
				if mode == "exit" {
					checkSet(t, dir, "old ")
				}
			}
			for range 2 {
				if err := recoverUpdate(dir); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "ready" {
				checkSet(t, dir, "new ")
			} else {
				checkSet(t, dir, "old ")
			}
		})
	}
}

func TestNoImageWideKill(t *testing.T) {
	b, err := os.ReadFile("sys_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(b)), "taskkill") {
		t.Fatal("must not kill by image name")
	}
}

func TestPreflightConflict(t *testing.T) {
	dir := fixture(t)
	tx, err := prepare(dir, candidate)
	if err != nil {
		t.Fatal(err)
	}
	put(t, dir, "kbengine.exe", "foreign")
	if tx.apply(func() error { t.Fatal("launched with conflict"); return nil }) == nil {
		t.Fatal("accepted change")
	}
	for name, want := range map[string]string{"kb.exe": "old kb.exe", "kbengine.exe": "foreign"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
}
func TestPrepareFailureDiscardsOnlyStage(t *testing.T) {
	dir := fixture(t)
	put(t, dir, ".dvk-stage-mine", "mine")
	if _, err := prepare(dir, func(name string) ([]byte, error) {
		if name == "DVK-Uninstall.exe" {
			return nil, os.ErrInvalid
		}
		return candidate(name)
	}); err == nil {
		t.Fatal("missing payload accepted")
	}
	stages, err := filepath.Glob(filepath.Join(dir, ".dvk-stage-*"))
	if err != nil || len(stages) != 1 || filepath.Base(stages[0]) != ".dvk-stage-mine" {
		t.Fatalf("unexpected stages: %v %v", stages, err)
	}
}

func TestRecoveryChecksWholeBackupBeforeWithdrawingLauncher(t *testing.T) {
	for _, mode := range []string{"damaged backup", "changed live helper", "blocked stage"} {
		t.Run(mode, func(t *testing.T) {
			dir := fixture(t)
			tx, err := prepare(dir, candidate)
			if err != nil {
				t.Fatal(err)
			}
			if err := tx.replace(); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "damaged backup":
				put(t, filepath.Join(tx.root, "old"), "dvk.ico", "damaged")
			case "changed live helper":
				put(t, dir, "kbengine.exe", "foreign")
			case "blocked stage":
				put(t, filepath.Join(tx.root, "new"), "dvk.ico", "foreign")
			}
			if recoverUpdate(dir) == nil {
				t.Fatal("accepted broken recovery set")
			}
			for _, name := range bundle() {
				want := "new " + name
				if mode == "changed live helper" && name == "kbengine.exe" {
					want = "foreign"
				}
				if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
					t.Errorf("%s changed during failed preflight", name)
				}
			}
		})
	}
}
