#!/usr/bin/env bash
# Запускаемая проверка scripts/desktop-install.sh без последствий для машины:
# каталог установки и HOME во временной папке, launchctl и pkill — заглушки.
#   just desktop-install-test
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
export calls="$tmp/calls"
mkdir -p "$tmp/stub" "$tmp/src"
cat > "$tmp/stub/launchctl" <<'STUB'
#!/bin/bash
echo "launchctl $*" >> "$calls"
case $1 in
  bootout) rm -f "$calls.active" ;;
  print) [[ -f "$calls.active" ]] ;;
  bootstrap)
    path=$(plutil -extract ProgramArguments.0 raw "$3") || exit 1
    [[ -x "$path" ]] || exit 1
    echo "program $path" >> "$calls"
    if [[ -n ${FAIL_BOOTSTRAP:-} && "$path" == *'/DVK Desktop.app/'* ]]; then
      exit 1
    fi
    touch "$calls.active"
    ;;
esac
STUB
cat > "$tmp/stub/pkill" <<'STUB'
#!/bin/bash
echo "pkill $*" >> "$calls"
STUB
cat > "$tmp/stub/mv" <<'STUB'
#!/bin/bash
if [[ -n ${FAIL_LEGACY_MOVE:-} && ${*: -2:1} == */kb.app ]]; then
  exit 1
fi
exec /bin/mv "$@"
STUB
chmod +x "$tmp/stub/"*

bundle() {
  local app=$1 contents=$2
  mkdir -p "$app/Contents/MacOS"
  cp "$here/../desktop/build/Info.plist" "$app/Contents/Info.plist"
  printf '%s\n' "$contents" > "$app/Contents/MacOS/kb"
  chmod +x "$app/Contents/MacOS/kb"
}

name='DVK Desktop.app'
bundle "$tmp/src/bin/$name" new
fail=0
check() {
  if eval "$2"; then
    echo "ok   $1"
  else
    echo "FAIL $1"
    if [[ -f "$tmp/output" ]]; then cat "$tmp/output"; fi
    fail=1
  fi
}
run() {
  (cd "$tmp/src" && HOME="$tmp/home" PATH="$tmp/stub:$PATH" KB_APPS_DIR="$1" "$here/desktop-install.sh" "${@:2}") > "$tmp/output" 2>&1
}
backup_contains() {
  local apps=$1 name=$2 contents=$3 backup
  for backup in "$apps"/.dvk-install.*/"$name.backup"; do
    [[ -f "$backup/Contents/MacOS/kb" ]] && [[ "$(cat "$backup/Contents/MacOS/kb")" == "$contents" ]] && return 0
  done
  return 1
}

plist="$tmp/home/Library/LaunchAgents/com.daniilvdovin.kb.plist"
program() { plutil -extract ProgramArguments.0 raw "$plist" 2>/dev/null; }
apps="$tmp/apps"
check "первая установка с брендированным именем" 'run "$apps" && [ -x "$apps/$name/Contents/MacOS/kb" ]'
bundle "$tmp/src/bin/$name" newer
check "повторная установка сохраняет предыдущий пакет" 'run "$apps" && [ "$(cat "$apps/$name/Contents/MacOS/kb")" = newer ] && backup_contains "$apps" "$name" new'
check "plist валиден" 'plutil -lint "$plist" >/dev/null 2>&1'
check "агент снят и поставлен заново" 'grep -q "launchctl bootout" "$calls" && grep -q "launchctl bootstrap" "$calls"'

legacy="$tmp/Apps & Tools <x>"
bundle "$legacy/kb.app" legacy
mkdir -p "$(dirname "$plist")"
cat > "$plist" <<'PLIST'
<?xml version="1.0"?><plist version="1.0"><dict>
<key>Label</key><string>com.daniilvdovin.kb</string>
<key>RunAtLoad</key><true/>
<key>ProgramArguments</key><array><string>OLD</string></array>
</dict></plist>
PLIST
plutil -replace ProgramArguments.0 -string "$legacy/kb.app/Contents/MacOS/kb" "$plist"
cp "$plist" "$tmp/legacy.plist"
: > "$calls.active"
mkdir "$legacy/kb.app.old"
printf 'existing\n' > "$legacy/kb.app.old/marker"
check "ошибка перемещения оставляет legacy-пакет и plist на месте" '! FAIL_LEGACY_MOVE=1 run "$legacy" && grep -q "не удалось сохранить" "$tmp/output" && [ -x "$legacy/kb.app/Contents/MacOS/kb" ] && [ ! -e "$legacy/$name" ] && cmp -s "$plist" "$tmp/legacy.plist"'
check "ошибка запуска возвращает исходный пакет и plist" '! FAIL_BOOTSTRAP=1 run "$legacy" && grep -q "launchd не запустил" "$tmp/output" && [ -f "$calls.active" ] && [ "$(tail -n 1 "$calls")" = "program $legacy/kb.app/Contents/MacOS/kb" ] && [ -x "$legacy/kb.app/Contents/MacOS/kb" ] && [ ! -e "$legacy/$name" ] && cmp -s "$plist" "$tmp/legacy.plist"'
check "legacy перемещается без перезаписи прежней копии" 'run "$legacy" && [ ! -e "$legacy/kb.app" ] && backup_contains "$legacy" kb.app legacy && [ "$(cat "$legacy/kb.app.old/marker")" = existing ]'
check "агент указывает на новый пакет, включая путь с & и <" 'plutil -lint "$plist" >/dev/null 2>&1 && [ "$(program)" = "$legacy/$name/Contents/MacOS/kb" ] && [ "$(plutil -extract RunAtLoad raw "$plist")" = true ]'

other="$tmp/other"
bundle "$other/kb.app" foreign
plutil -replace CFBundleIdentifier -string com.other.kb "$other/kb.app/Contents/Info.plist"
: > "$calls"
check "чужой legacy-пакет остаётся на месте и его процесс не останавливается" 'run "$other" && [ "$(cat "$other/kb.app/Contents/MacOS/kb")" = foreign ] && ! grep "^pkill .*kb.*\.app" "$calls"'
blocked="$tmp/blocked"
bundle "$blocked/$name" foreign
plutil -replace CFBundleIdentifier -string com.other.kb "$blocked/$name/Contents/Info.plist"
check "чужой пакет с новым именем блокирует установку" '! run "$blocked" && [ "$(cat "$blocked/$name/Contents/MacOS/kb")" = foreign ]'
linked="$tmp/linked"
mkdir "$linked"
ln -s "$apps/$name" "$linked/$name"
check "символическая ссылка в месте назначения блокирует установку" '! run "$linked" && [ -L "$linked/$name" ]'

copy="$tmp/copy"
bundle "$copy/kb.app" legacy
cp "$plist" "$tmp/before-copy.plist"
: > "$calls"
check "копирование без launchd оставляет legacy и plist на месте" 'KB_NO_LAUNCHD=1 run "$copy" && [ -x "$copy/$name/Contents/MacOS/kb" ] && [ -x "$copy/kb.app/Contents/MacOS/kb" ] && cmp -s "$plist" "$tmp/before-copy.plist" && [ ! -s "$calls" ]'

check "установка не меняет пакет под блокировкой другого установщика" '
  (
    exec 9< "$apps"
    /usr/bin/lockf -t 0 9
    ! run "$apps" && grep -q "другая установка" "$tmp/output"
  )'
check "--uninstall снимает агент и оставляет пакет" 'run "$apps" --uninstall && [ ! -e "$plist" ] && [ -x "$apps/$name/Contents/MacOS/kb" ]'
exit "$fail"
