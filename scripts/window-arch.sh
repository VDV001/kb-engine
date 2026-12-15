#!/usr/bin/env bash
# The darwin-arm64 manifest describes the unpacked app, including every helper.
set -euo pipefail
app=${1:?usage: window-arch.sh path/to/kb.app}
for name in kb kbengine kb-extract kb-listen kb-auth; do
  file="$app/Contents/MacOS/$name"
  if [[ ! -f "$file" || ! -x "$file" ]]; then
    echo "$file: отсутствует исполняемый файл" >&2
    exit 1
  fi
  if ! /usr/bin/lipo "$file" -verify_arch arm64; then
    echo "$file: не удалось подтвердить архитектуру arm64" >&2
    exit 1
  fi
done
