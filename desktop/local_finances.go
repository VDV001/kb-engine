package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/userauth"
)

type localFinanceHost struct {
	home  string
	mu    sync.Mutex
	child *localFinanceProcess
}

type localFinanceProcess struct {
	cmd      *exec.Cmd
	input    io.WriteCloser
	done     chan struct{}
	upstream appUpstream
}

func (h *localFinanceHost) dataFolder() string {
	return filepath.Join(h.home, "DVK-Финансы", "data")
}

func localFinanceJournalRelativePath() string {
	dir, _ := userauth.FinanceDir(userauth.LocalFinanceCatalogKey())
	return filepath.FromSlash(dir)
}

func (h *localFinanceHost) journalFolder() string {
	return filepath.Join(h.dataFolder(), localFinanceJournalRelativePath())
}

func (h *localFinanceHost) ensureJournalFolder() error {
	data := h.dataFolder()
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(data)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return root.MkdirAll(localFinanceJournalRelativePath(), 0o700)
}

func (h *localFinanceHost) start(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if h.child.running() {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	bin, err := findKbengine(filepath.Dir(exe), h.home, exec.LookPath)
	if err != nil {
		return err
	}
	if err := h.ensureJournalFolder(); err != nil {
		return err
	}
	child, err := startLocalFinanceProcess(ctx, bin, h.dataFolder())
	if err != nil {
		return err
	}
	h.child = child
	return nil
}

func startLocalFinanceProcess(ctx context.Context, bin, folder string) (*localFinanceProcess, error) {
	token, err := userauth.NewToken()
	if err != nil {
		return nil, err
	}
	cmd := noConsole(exec.Command(bin, "serve-local-finances", "--data", folder))
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		_ = out.Close()
		return nil, err
	}
	child := &localFinanceProcess{cmd: cmd, input: input, done: make(chan struct{})}
	go func() { _ = cmd.Wait(); _ = input.Close(); close(child.done) }()
	if _, err := fmt.Fprintln(input, token); err != nil {
		child.stop()
		return nil, err
	}
	address := make(chan string, 1)
	go func() {
		scan := bufio.NewScanner(out)
		scan.Buffer(make([]byte, 128), 128)
		if scan.Scan() {
			address <- scan.Text()
		}
		close(address)
	}()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	select {
	case addr := <-address:
		host, port, err := net.SplitHostPort(addr)
		value, portErr := strconv.ParseUint(port, 10, 16)
		if err == nil && host == "127.0.0.1" && portErr == nil && value != 0 && child.running() {
			child.upstream = appUpstream{URL: "http://" + net.JoinHostPort(host, port), Token: token}
			return child, nil
		}
	case <-timer.C:
	case <-ctx.Done():
	}
	child.stop()
	return nil, errors.New("не удалось запустить локальный журнал")
}

func (p *localFinanceProcess) running() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (p *localFinanceProcess) stop() {
	if !p.running() {
		return
	}
	_ = p.input.Close() // the engine drains requests before exiting
	select {
	case <-p.done:
	case <-time.After(11 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

func (h *localFinanceHost) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.child.stop()
}

func (h *localFinanceHost) upstream() (appUpstream, bool) {
	if h != nil {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.child.running() {
			return h.child.upstream, true
		}
	}
	return appUpstream{Why: "Локальный журнал не открылся. Нажмите «Повторить» во вкладке «Финансы»."}, false
}

// UseLocalFinances starts the local journal and enables its tab in one action.
func (a *App) UseLocalFinances() error {
	if a.settings.localFinances == nil {
		return errors.New("локальный журнал недоступен")
	}
	if err := a.settings.localFinances.start(a.ctx); err != nil {
		return err
	}
	return a.settings.setModuleServer(desktopconfig.ModuleFinances, desktopconfig.ManagedFinanceServer, true)
}

// EnsureLocalFinances reopens a previously selected local journal.
func (a *App) EnsureLocalFinances() error {
	cfg := a.settings.snapshot().cfg
	if a.settings.localFinances == nil || !cfg.ModuleOn(desktopconfig.ModuleFinances) || cfg.ModuleServer(desktopconfig.ModuleFinances) != desktopconfig.ManagedFinanceServer {
		return errors.New("локальный журнал не выбран")
	}
	return a.settings.localFinances.start(a.ctx)
}

// LocalFinancesFolder returns the directory used by the managed journal.
func (a *App) LocalFinancesFolder() string {
	if a.settings == nil || a.settings.localFinances == nil {
		return ""
	}
	return a.settings.localFinances.journalFolder()
}

// OpenLocalFinancesFolder opens the managed journal directory in the system file manager.
func (a *App) OpenLocalFinancesFolder() error {
	folder := a.LocalFinancesFolder()
	info, err := os.Stat(folder)
	if err != nil || !info.IsDir() {
		return errors.New("папка локального журнала пока недоступна. Откройте локальные финансы и попробуйте снова")
	}
	return a.runArgv(openCmd(folder))
}
