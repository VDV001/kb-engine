// Package setupready identifies one Windows installer launch.
package setupready

import (
	"encoding/hex"
	"strconv"
	"time"
)

// Env carries the per-launch nonce to the new process.
const Env = "DVK_SETUP_NONCE"

// Name identifies an installer event for one process and nonce.
func Name(token string, pid int) string {
	if len(token) != 32 || pid <= 0 {
		return ""
	}
	if _, err := hex.DecodeString(token); err != nil {
		return ""
	}
	return `Local\DVK-Desktop-ready-` + token + "-" + strconv.Itoa(pid)
}

// Timeout is shared by both sides of the readiness handshake.
const Timeout = 60 * time.Second
