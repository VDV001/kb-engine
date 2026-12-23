package main

import (
	"encoding/json/v2"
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
	tx, err := prepare(dir, func(name string) ([]byte, error) {
		return []byte("old " + name), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.apply(func() error { return nil }); err != nil {
		t.Fatal(err)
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
				if err := tx.save("DVK Desktop.exe"); err != nil {
					t.Fatal(err)
				}
			case "interrupted", "foreign":
				if err := tx.replace(); err != nil {
					t.Fatal(err)
				}
				checkSet(t, dir, "new ")
				if mode == "foreign" {
					put(t, dir, "DVK Desktop.exe", "mine")
					if recoverUpdate(dir) == nil {
						t.Fatal("overwrote foreign file")
					}
					if b, _ := os.ReadFile(filepath.Join(dir, "DVK Desktop.exe")); string(b) != "mine" {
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
	for name, want := range map[string]string{"DVK Desktop.exe": "old DVK Desktop.exe", "kbengine.exe": "foreign"} {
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

func TestRenameLegacyLauncher(t *testing.T) {
	for _, mode := range []string{"commit", "integration pending", "launch failure", "interrupted", "partial backup", "foreign destination", "foreign legacy", "foreign alias after commit"} {
		t.Run(mode, func(t *testing.T) {
			dir := fixture(t)
			const legacy = "kb.exe"
			const current = "DVK Desktop.exe"
			if err := os.Remove(filepath.Join(dir, bundle()[0])); err != nil {
				t.Fatal(err)
			}
			put(t, dir, legacy, "previous window")
			if mode == "foreign destination" {
				put(t, dir, current, "foreign window")
			}
			tx, err := prepare(dir, func(name string) ([]byte, error) {
				if name == legacy {
					return nil, errors.New("legacy launcher is not in the payload")
				}
				return candidate(name)
			})
			if mode == "foreign destination" {
				if err == nil {
					t.Fatal("accepted an occupied migration destination")
				}
				checkContent(t, dir, legacy, "previous window")
				checkContent(t, dir, current, "foreign window")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "foreign legacy" {
				put(t, dir, legacy, "foreign window")
				if err := tx.replace(); err == nil {
					t.Fatal("accepted a changed legacy launcher")
				}
				checkContent(t, dir, legacy, "foreign window")
				checkContent(t, dir, "kbengine.exe", "old kbengine.exe")
				return
			}
			checkLaunch := func() {
				t.Helper()
				checkContent(t, dir, current, "new "+current)
				checkContent(t, dir, legacy, "new "+current)
				checkContent(t, filepath.Join(tx.root, "old"), legacy, "previous window")
			}
			switch mode {
			case "partial backup":
				if err := tx.save(legacy); err != nil {
					t.Fatal(err)
				}
				checkContent(t, filepath.Join(tx.root, "old"), legacy, "previous window")
			case "interrupted":
				if err := tx.replace(); err != nil {
					t.Fatal(err)
				}
				checkLaunch()
			default:
				err := tx.apply(func() error {
					checkLaunch()
					if mode == "launch failure" {
						return errors.New("OnDomReady failed")
					}
					return nil
				})
				if (err != nil) != (mode == "launch failure") {
					t.Fatalf("apply: %v", err)
				}
			}
			for range 2 {
				if err := recoverUpdate(dir); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "commit" || mode == "integration pending" || mode == "foreign alias after commit" {
				checkContent(t, dir, current, "new "+current)
				archives, err := filepath.Glob(filepath.Join(filepath.Dir(dir), ".dvk-backup-*", "old", legacy))
				if err != nil || len(archives) != 1 {
					t.Fatalf("legacy backup: %v, %v", archives, err)
				}
				checkContent(t, filepath.Dir(archives[0]), legacy, "previous window")
				if mode == "foreign alias after commit" {
					put(t, dir, legacy, "foreign window")
					if err := tx.finishLauncherMigration(); err == nil {
						t.Fatal("accepted a changed compatibility copy")
					}
					checkContent(t, dir, legacy, "foreign window")
					return
				}
				if mode == "integration pending" {
					// Crash before writing the new Windows paths. The old paths
					// must still work, and a repeated installer can finish.
					checkContent(t, dir, legacy, "new "+current)
					tx, err = prepare(dir, candidate)
					if err != nil {
						t.Fatal(err)
					}
					if err := tx.apply(func() error { return nil }); err != nil {
						t.Fatal(err)
					}
				}
				if err := tx.finishLauncherMigration(); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(filepath.Join(dir, legacy)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("temporary legacy launcher still exists: %v", err)
				}
			} else {
				checkContent(t, dir, legacy, "previous window")
				checkContent(t, dir, "kbengine.exe", "old kbengine.exe")
				if _, err := os.Lstat(filepath.Join(dir, current)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("new launcher still live: %v", err)
				}
			}
		})
	}
}

func checkContent(t *testing.T, dir, name, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v, want %q", name, got, err, want)
	}
}

func TestPrepareRefusesAnUnownedPackage(t *testing.T) {
	for _, name := range []string{"DVK Desktop.exe", "kbengine.exe", "kb.exe"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, dir, name, "foreign")
			if _, err := prepare(dir, candidate); err == nil {
				t.Fatal("accepted a foreign package")
			}
			checkContent(t, dir, name, "foreign")
			if _, err := os.Lstat(filepath.Join(dir, pending)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("published a journal for a foreign package: %v", err)
			}
		})
	}
	t.Run("helper replaced before update", func(t *testing.T) {
		dir := fixture(t)
		put(t, dir, "kbengine.exe", "foreign")
		if _, err := prepare(dir, candidate); err == nil {
			t.Fatal("accepted a helper differing from the installed receipt")
		}
		checkContent(t, dir, "kbengine.exe", "foreign")
		checkContent(t, dir, "DVK Desktop.exe", "old DVK Desktop.exe")
	})
}

func TestRecoverOldPendingJournal(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, ".dvk-update-pending")
	for _, sub := range []string{"old", "new"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// The shipped setup wrote an unversioned map and included kb.exe as a replacement.
	entries := make(map[string]revision)
	for _, name := range []string{"kb.exe", "kbengine.exe", "kb-listen.exe", "kb-extract.exe", "dvk.ico", "DVK-Uninstall.exe"} {
		oldDir := filepath.Join(root, "old")
		put(t, oldDir, name, "before "+name)
		put(t, dir, name, "after "+name)
		old, err := digest(filepath.Join(oldDir, name))
		if err != nil {
			t.Fatal(err)
		}
		next, err := digest(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		entries[name] = revision{Old: old, New: next}
	}
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, "manifest.json", string(data))
	put(t, dir, "DVK Desktop.exe", "foreign executable")
	if err := recoverUpdate(dir); err != nil {
		t.Fatal(err)
	}
	for name := range entries {
		checkContent(t, dir, name, "before "+name)
	}
	checkContent(t, dir, "DVK Desktop.exe", "foreign executable")
	if err := recoverUpdate(dir); err != nil {
		t.Fatal(err)
	}
}

// Restart from the journal alone, including a second stop midway through rollback.
func TestRecoveryInterruptedTwice(t *testing.T) {
	for _, phase := range []string{"save", "withdraw", "restore"} {
		t.Run(phase, func(t *testing.T) {
			dir := fixture(t)
			tx, err := prepare(dir, candidate)
			if err != nil {
				t.Fatal(err)
			}
			names := updateNames()
			if phase == "save" {
				for _, name := range names[:len(names)/2] {
					if err := tx.save(name); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				if err := tx.replace(); err != nil {
					t.Fatal(err)
				}
				for i, name := range names {
					if phase == "withdraw" && i == len(names)/2 {
						break
					}
					if err := tx.withdraw(name); err != nil {
						t.Fatal(err)
					}
				}
				if phase == "restore" {
					for i := len(names) - 1; i >= len(names)/2; i-- {
						if err := tx.restore(names[i]); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			for range 2 {
				if err := recoverUpdate(dir); err != nil {
					t.Fatal(err)
				}
				checkSet(t, dir, "old ")
			}
			if _, err := os.Lstat(filepath.Join(dir, pending)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("pending journal: %v", err)
			}
			next, err := prepare(dir, candidate)
			if err != nil {
				t.Fatal(err)
			}
			if err := next.apply(func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			checkSet(t, dir, "new ")
		})
	}
}
