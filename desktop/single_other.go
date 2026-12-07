//go:build !windows

package main

import (
	"github.com/daniil/kb-engine/desktop/internal/ozonhandoff"
	"github.com/wailsapp/wails/v2/pkg/options"
)

// singleInstance: на Маке второй запуск гасит LaunchServices (menubar_windows.go — Windows).
func singleInstance(*ozonhandoff.Inbox) *options.SingleInstanceLock { return nil }
