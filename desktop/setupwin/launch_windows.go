package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/daniil/kb-engine/desktop/internal/setupready"
	"golang.org/x/sys/windows"
)

func lockSetup() (func(), error) {
	name, err := windows.UTF16PtrFromString(`Local\DVK-Desktop-Setup`)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, err
	}
	return func() { _ = windows.CloseHandle(h) }, nil
}

// MoveFileEx without REPLACE_EXISTING refuses even a racing destination.
func move(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_WRITE_THROUGH)
}

// The update button requests a graceful exit after two seconds. Probe write
// access without truncating anything; never terminate an existing instance.
func waitClosed(dir string) error {
	deadline := time.Now().Add(10 * time.Second)
	for _, name := range updateNames() {
		path, err := windows.UTF16PtrFromString(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		for {
			h, err := windows.CreateFile(path, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
			if err == nil {
				_ = windows.CloseHandle(h)
				break
			}
			if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
				break
			}
			if time.Now().After(deadline) {
				return errors.New("файлы заняты или недоступны. Закройте DVK Desktop через трей и повторите попытку")
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return nil
}

func launchWindow(exe string) error {
	var nonce [16]byte
	rand.Read(nonce[:])
	token := hex.EncodeToString(nonce[:])
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = append(os.Environ(), setupready.Env+"="+token)
	if err := cmd.Start(); err != nil {
		return errors.New("не удалось запустить " + launcher)
	}
	p := cmd.Process
	var result error
	err := p.WithHandle(func(handle uintptr) {
		result = waitDOM(windows.Handle(handle), setupready.Name(token, p.Pid))
	})
	if err == nil && result == nil {
		_ = p.Release()
		return nil
	}
	if err != nil {
		result = errors.New("OnDomReady: процесс недоступен")
	}
	// Only this exact child, via its retained process handle, even on PID reuse.
	if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		_ = p.Release()
		return result
	}
	_, _ = p.Wait()
	return result
}

func waitDOM(process windows.Handle, name string) error {
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return errors.New("OnDomReady: неверный идентификатор")
	}
	event, err := windows.CreateEvent(nil, 1, 0, ptr)
	if event != 0 {
		defer func() { _ = windows.CloseHandle(event) }()
	}
	if err != nil {
		return errors.New("OnDomReady: не удалось создать событие")
	}
	return awaitWindow(setupready.Timeout, func() (windowState, error) {
		var state windowState
		signal, err := windows.WaitForSingleObject(event, 0)
		if err != nil {
			return state, err
		}
		state.ready = signal == windows.WAIT_OBJECT_0
		status, err := windows.WaitForSingleObject(process, 0)
		if err != nil {
			return state, err
		}
		if status == windows.WAIT_OBJECT_0 {
			state.exited = true
			err = windows.GetExitCodeProcess(process, &state.code)
		}
		return state, err
	})
}
