#!/usr/bin/env bash
# NODE_PATH points to the isolated Playwright installation used by the desktop scenarios.
set -euo pipefail
export DVK_HOME_E2E=1
run_worker() {
  DVK_HOME_MUTATE="$1" go test ./internal/adapter/phonepage -run '^TestHomeChromium$' -count=1 -v -timeout=3m
}

# Check the test itself. A missing browser, a port error or a timeout must never
# be mistaken for the intended rejection of a deliberately weakened worker.
if output="$(DVK_HOME_ARTIFACTS='' run_worker 1 2>&1)"; then
  printf '%s\n' "$output"
  echo "ERROR: the broken worker passed"
  exit 1
fi
if ! grep -Fq 'mixed shell accepted as an update' <<< "$output"; then
  printf '%s\n' "$output"
  exit 1
fi
echo "Negative control caught: mixed shell accepted as an update"
run_worker 0
