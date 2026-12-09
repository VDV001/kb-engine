//go:build unix

package main

import (
	"bufio"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/filelock"
)

type driftTestTransport struct{}

func (driftTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: http.NoBody, Header: make(http.Header), Request: r}, nil
}

func TestDriftLockProcessHelper(t *testing.T) {
	path := os.Getenv("KB_DRIFT_LOCK_TEST_PATH")
	if path == "" {
		return
	}
	http.DefaultTransport = driftTestTransport{}
	os.Exit(run([]string{"drift", "--catalog", path, "--apply"}, os.Stdout, os.Stderr))
}

func TestDriftLockWaitCanBeInterrupted(t *testing.T) {
	path := writeCatalog(t, `{"entries":[{"id":1,"title":"Entry","category":"golang","status":"keep","url":"https://example.org/"}]}`)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), bin, "-test.run=^TestDriftLockProcessHelper$")
	cmd.Env = append(os.Environ(), "KB_DRIFT_LOCK_TEST_PATH="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 20)
	done := make(chan error, 1)
	if err := filelock.With(path, func() error {
		if err := cmd.Start(); err != nil {
			return err
		}
		defer func() { _ = cmd.Process.Kill() }()
		go func() {
			scan := bufio.NewScanner(out)
			for scan.Scan() {
				lines <- scan.Text()
			}
			close(lines)
			done <- cmd.Wait()
		}()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatal("drift exited before producing scan results")
				}
				if !strings.Contains(l, "проверено с вердиктом: 1") {
					continue
				}
			case <-deadline:
				t.Fatal("no completed scan")
			}
			break
		}
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			return err
		}
		select {
		case err := <-done:
			if err == nil {
				t.Error("SIGINT did not stop drift")
			}
		case <-time.After(3 * time.Second):
			t.Error("drift still waits on the catalog lock after SIGINT")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
