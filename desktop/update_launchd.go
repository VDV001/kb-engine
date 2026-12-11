package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const launchdLabel = "com.daniilvdovin.kb"

// launchd keeps a spawn constraint for the already registered executable.
// Submit a separate job so reload outlives the old window. The inode check
// keeps the existing agent if the app exits after an unsuccessful install.
const agentReloadScript = `
domain=$1
service=$2
pid=$3
bundle=$4
original=$5
plist=$6
job=$7
trap '/bin/launchctl remove "$job" >/dev/null 2>&1 || true' EXIT

n=0
while kill -0 "$pid" 2>/dev/null; do
  n=$((n+1))
  [ "$n" -lt 300 ] || exit 0
  sleep 0.2
done
actual=$(/usr/bin/stat -f '%d:%i' "$bundle/Contents/MacOS/kb") || exit 0
[ "$actual" != "$original" ] || exit 0

/bin/launchctl bootout "$domain/$service" 2>/dev/null || true
n=0
until /bin/launchctl bootstrap "$domain" "$plist"; do
  n=$((n+1))
  if [ "$n" -ge 25 ]; then
    printf '%s\n' 'Не удалось перезарегистрировать агент DVK; открываем окно через Launch Services.' >&2
    /usr/bin/open "$bundle"
    exit 0
  fi
  sleep 0.2
done
`

func scheduleAgentReload(ctx context.Context, home, bundle string, uid, pid int) error {
	plist := filepath.Join(home, "Library", "LaunchAgents", launchdLabel+".plist")
	if _, err := os.Stat(plist); err != nil {
		return fmt.Errorf("не найден файл автозапуска DVK: %w", err)
	}
	exe := filepath.Join(bundle, macBinary)
	devino, err := exec.CommandContext(ctx, "/usr/bin/stat", "-f", "%d:%i", exe).Output()
	if err != nil {
		return fmt.Errorf("не удалось определить текущий исполняемый файл DVK: %w", err)
	}
	cmd := agentReloadCommand(home, bundle, uid, pid, strings.TrimSpace(string(devino)), plist)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("не удалось запланировать перезапуск DVK: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func agentReloadCommand(home, bundle string, uid, pid int, devino, plist string) *exec.Cmd {
	job := launchdLabel + ".update." + strconv.Itoa(pid)
	log := filepath.Join(home, "Library", "Logs", "kb.log")
	domain := "gui/" + strconv.Itoa(uid)
	return exec.Command("/bin/launchctl", "submit", "-l", job, "-o", log, "-e", log, "--",
		"/bin/sh", "-c", agentReloadScript, "dvk-reload",
		domain, launchdLabel, strconv.Itoa(pid), bundle, devino, plist, job)
}
