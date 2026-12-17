//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
)

// Установщик работает только на Windows; на другой ОС собирается ради тестов.

const (
	mbInfo  = 0
	mbError = 1
)

var errNotWindows = errors.New("установщик " + displayName + " работает только на Windows")

func message(title, text string, _ uintptr) uintptr { fmt.Println(title+":", text); return 0 }
func confirm(string, string) bool                   { return false }
func checkShortcut(string) error                    { return errNotWindows }
func installShortcut(string, string) error          { return errNotWindows }
func uninstallShortcuts(string) error               { return errNotWindows }
func register(string, string) error                 { return errNotWindows }
func checkRegistration(string) error                { return errNotWindows }
func unregister(string)                             {}
func webView2Installed() bool                       { return false }
func launchWindow(string) error                     { return errNotWindows }
func startArgs(string, ...string) error             { return errNotWindows }
func waitClosed(string) error                       { return nil }
func lockSetup() (func(), error)                    { return nil, errNotWindows }
func move(from, to string) error {
	if _, err := os.Lstat(to); !errors.Is(err, os.ErrNotExist) {
		return os.ErrExist
	}
	return os.Rename(from, to)
}
