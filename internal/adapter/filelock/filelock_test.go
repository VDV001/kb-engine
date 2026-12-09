//go:build unix || windows

package filelock

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Занятый замок до срока ctx — ErrBusy, и fn не зовется: читатель вроде
// MCP-сервера не должен висеть, пока окно ждет Связку ключей.
func TestWithContext_BusyUntilDeadline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	err := With(path, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		called := false
		err := WithContext(ctx, path, func() error { called = true; return nil })
		if called {
			t.Error("fn вызвана при занятом замке")
		}
		return err
	})
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
}

// Замок, отпущенный до срока, берется: ожидание, а не отказ с первой попытки.
func TestWithContext_WaitsForRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	held := make(chan struct{})
	release := make(chan struct{})
	go func() {
		_ = With(path, func() error { close(held); <-release; return nil })
	}()
	<-held
	time.AfterFunc(30*time.Millisecond, func() { close(release) })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	called := false
	if err := WithContext(ctx, path, func() error { called = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("fn не вызвана")
	}
}

// Ошибка fn возвращается как есть, а замок после нее снят.
func TestWithContext_ReturnsFnErrorAndUnlocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	boom := errors.New("boom")
	if err := WithContext(context.Background(), path, func() error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := WithContext(ctx, path, func() error { return nil }); err != nil {
		t.Fatalf("замок не снят: %v", err)
	}
}

// Отмена вызывающим — не «занято»: агент, отменивший запрос, не должен
// слышать «повторите поиск».
func TestWithContext_CancelIsNotBusy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	err := With(path, func() error {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(30*time.Millisecond, cancel)
		return WithContext(ctx, path, func() error { return nil })
	})
	if errors.Is(err, ErrBusy) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled без ErrBusy", err)
	}
}

func TestWithProcessHelper(t *testing.T) {
	if os.Getenv("KB_FILELOCK_PROCESS_HELPER") != "1" {
		return
	}
	if err := With(os.Getenv("KB_FILELOCK_TARGET"), func() error {
		if err := os.WriteFile(os.Getenv("KB_FILELOCK_READY"), nil, 0o600); err != nil {
			return err
		}
		time.Sleep(time.Hour)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestWithReleasedAfterProcessExit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.json")
	ready := filepath.Join(dir, "ready")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, bin, "-test.run=^TestWithProcessHelper$")
	child.Env = append(os.Environ(), "KB_FILELOCK_PROCESS_HELPER=1",
		"KB_FILELOCK_TARGET="+path, "KB_FILELOCK_READY="+ready)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	})
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("child never acquired the lock")
		case <-time.After(5 * time.Millisecond):
		}
	}
	wait, release := context.WithTimeout(ctx, 50*time.Millisecond)
	err = WithContext(wait, path, func() error {
		t.Error("parent acquired the live child's lock")
		return nil
	})
	release()
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("while child is live: %v, want ErrBusy", err)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err == nil {
		t.Fatal("child exited normally")
	}
	stopped = true
	if err := WithContext(ctx, path, func() error { return nil }); err != nil {
		t.Fatalf("dead child did not release the lock: %v", err)
	}
}
