package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestAgentReloadCommand(t *testing.T) {
	cmd := agentReloadCommand("/Users/example", "/Users/example/Apps & Tools/kb.app", 501, 1234, "1:42", "/Users/example/agent file.plist")
	want := []string{"gui/501", launchdLabel, "1234", "/Users/example/Apps & Tools/kb.app", "1:42",
		"/Users/example/agent file.plist", launchdLabel + ".update.1234"}
	if got := cmd.Args[len(cmd.Args)-len(want):]; !slices.Equal(got, want) {
		t.Fatalf("arguments passed to helper: %q", got)
	}
	if cmd.Path != "/bin/launchctl" || cmd.Args[1] != "submit" {
		t.Fatalf("helper must be a separate launchd job: %q", cmd.Args)
	}
}

func TestAgentReloadAfterReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("проверка сценария оболочки macOS")
	}
	for _, tc := range []struct {
		name     string
		replaced bool
		running  bool
	}{
		{name: "unchanged"},
		{name: "agent runs", replaced: true, running: true},
		{name: "agent fails to run", replaced: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			actions := filepath.Join(dir, "actions")
			retry := filepath.Join(dir, "retry")
			t.Setenv("DVK_TEST_AGENT_ACTIONS", actions)
			t.Setenv("DVK_TEST_AGENT_RETRY", retry)
			inode := "1:42"
			if tc.replaced {
				inode = "1:43"
			}
			t.Setenv("DVK_TEST_AGENT_INODE", inode)
			t.Setenv("DVK_TEST_AGENT_RUNNING", strconv.FormatBool(tc.running))
			tools := map[string]string{
				"stat": "#!/bin/sh\nprintf '%s\\n' \"$DVK_TEST_AGENT_INODE\"\n",
				"launchctl": `#!/bin/sh
printf '%s\n' "$*" >> "$DVK_TEST_AGENT_ACTIONS"
if [ "$1" = bootstrap ] && [ ! -f "$DVK_TEST_AGENT_RETRY" ]; then
  touch "$DVK_TEST_AGENT_RETRY"
  exit 1
fi
if [ "$1" = print ] && [ "$DVK_TEST_AGENT_RUNNING" = true ]; then
  printf '\tstate = running\n'
fi
`,
				"open": `#!/bin/sh
printf 'open %s
' "$1" >> "$DVK_TEST_AGENT_ACTIONS"
`,
			}
			script := strings.ReplaceAll(agentReloadScript, "sleep 0.2", ":")
			for name, contents := range tools {
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte(contents), 0o755); err != nil {
					t.Fatal(err)
				}
				tokens := map[string]string{"stat": "/usr/bin/stat", "launchctl": "/bin/launchctl", "open": "/usr/bin/open"}
				script = strings.ReplaceAll(script, tokens[name], strconv.Quote(path))
			}
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script, "dvk-reload",
				"gui/501", launchdLabel, "2147483647", "/tmp/App Folder/kb.app", "1:42",
				"/tmp/Agent Folder/agent.plist", launchdLabel+".update.1234")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("reload: %v, %s", err, out)
			}
			log, err := os.ReadFile(actions)
			if err != nil {
				t.Fatal(err)
			}
			want := "remove " + launchdLabel + ".update.1234\n"
			if tc.replaced {
				prefix := "bootout gui/501/" + launchdLabel + "\n" +
					strings.Repeat("bootstrap gui/501 /tmp/Agent Folder/agent.plist\n", 2)
				status := "print gui/501/" + launchdLabel + "\n"
				if tc.running {
					prefix += status
				} else {
					prefix += strings.Repeat(status, 25) + "open /tmp/App Folder/kb.app\n"
				}
				want = prefix + want
			}
			if string(log) != want {
				t.Fatalf("recorded operations:\n%s\nwanted:\n%s", log, want)
			}
		})
	}
}
