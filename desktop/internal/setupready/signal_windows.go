package setupready

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Signal notifies an existing kernel event. Never interpret the environment as a path.
func Signal() {
	name := Name(os.Getenv(Env), os.Getpid())
	if name == "" {
		return
	}
	_ = os.Unsetenv(Env)
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return
	}
	// The installer learns our PID only after Start returns.
	go func() {
		for deadline := time.Now().Add(Timeout); time.Now().Before(deadline); {
			h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, ptr)
			if err == nil {
				_ = windows.SetEvent(h)
				_ = windows.CloseHandle(h)
				return
			}
			if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
}
