#!/usr/bin/env bash
# Ставит DVK Desktop.app в ~/Applications и запускает через launchd.
#   desktop-install.sh             поставить или обновить и запустить
#   desktop-install.sh --uninstall снять автозапуск, оставив приложение
# KB_APPS_DIR задаёт каталог установки. KB_NO_LAUNCHD=1 только копирует пакет,
# оставляя legacy-пакет по прежнему пути для уже настроенного автозапуска.
set -euo pipefail

label=com.daniilvdovin.kb
name='DVK Desktop.app'
src="bin/$name"
apps=${KB_APPS_DIR:-$HOME/Applications}
dest="$apps/$name"
legacy="$apps/kb.app"
binary=Contents/MacOS/kb
plist="$HOME/Library/LaunchAgents/$label.plist"
agents=$(dirname "$plist")
domain="gui/$(id -u)"

die() { echo "kb: $*" >&2; exit 1; }
exists() { [[ -e "$1" || -L "$1" ]]; }
owned_bundle() {
  local app=$1 info="$1/Contents/Info.plist"
  [[ -d "$app" && ! -L "$app" && ! -L "$app/Contents" && ! -L "$app/Contents/MacOS" &&
     -f "$info" && ! -L "$info" && -f "$app/$binary" && -x "$app/$binary" && ! -L "$app/$binary" ]] &&
    [[ "$(plutil -extract CFBundleIdentifier raw "$info" 2>/dev/null)" == "$label" &&
       "$(plutil -extract CFBundleExecutable raw "$info" 2>/dev/null)" == kb ]]
}

# xml escapes a value for the plist: путь с & или < иначе ломал XML, и
# bootstrap падал уже после копирования (ревью #381).
# sed, а не ${s//…}: в bash 5.2 «&» в замене означает найденный текст, и
# «<» превращался в «<lt;».
xml() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

stop_agent() {
  launchctl bootout "$domain/$label" 2>/dev/null || true
  # bootout может вернуться до снятия сервиса (#381).
  for _ in $(seq 50); do
    launchctl print "$domain/$label" >/dev/null 2>&1 || return 0
    sleep 0.1
  done
  return 1
}

stop_bundle() {
  owned_bundle "$1" || return 0
  local path pattern
  path="$(cd "$(dirname "$1")" && pwd -P)/$(basename "$1")/$binary"
  pattern=$(printf '%s' "$path" | sed 's/[][\.^$*+?(){}|]/\\&/g')
  pkill -f -x "$pattern" 2>/dev/null || true
}

bootstrap_agent() {
  launchctl bootstrap "$domain" "$plist" || { sleep 1; launchctl bootstrap "$domain" "$plist"; }
}

# Перемещения выполняются в пределах одного каталога установки. Сверяем
# inode, чтобы заметить пропущенный mv -n или перемещение внутрь другого каталога.
move_bundle() {
  local from=$1 to=$2 inode
  inode=$(stat -f '%d:%i' "$from") &&
    [[ "${inode%%:*}" == "$(stat -f '%d' "$(dirname "$to")")" ]] &&
    ! exists "$to" &&
    mv -nh "$from" "$to" &&
    ! exists "$from" &&
    [[ "$(stat -f '%d:%i' "$to")" == "$inode" ]]
}

if [[ "${1:-}" != "--uninstall" ]]; then
  owned_bundle "$src" || die "нет корректной сборки $src — сначала just desktop"
  mkdir -p "$apps"
  if [[ -z "${KB_NO_LAUNCHD:-}" ]]; then mkdir -p "$agents"; fi
fi

# Держим блокировки каталогов до выхода, включая возможный откат.
if [[ -d "$apps" ]]; then
  exec 9< "$apps"
  /usr/bin/lockf -st 0 9 || die "другая установка использует $apps"
fi
if [[ -z "${KB_NO_LAUNCHD:-}" && -d "$agents" && ! "$agents" -ef "$apps" ]]; then
  exec 8< "$agents"
  /usr/bin/lockf -st 0 8 || die "другая установка использует $agents"
fi

if [[ "${1:-}" == "--uninstall" ]]; then
  [[ -n "${KB_NO_LAUNCHD:-}" ]] && exit 0
  stop_agent || die 'launchd не снял агент'
  stop_bundle "$dest"
  stop_bundle "$legacy"
  rm -f "$plist"
  echo "kb: автозапуск снят, окно остановлено"
  exit 0
fi

if exists "$dest" && ! owned_bundle "$dest"; then
  die "$dest — чужое приложение или ссылка"
fi

stage=
agent_stage=
agent_stopped=
had_agent=
plist_installed=
app_installed=
cleanup() {
  local status=$? restored=1
  if [[ "$status" != 0 ]]; then
    if [[ -n "$plist_installed" ]]; then
      if [[ -f "$agent_stage/previous" ]]; then
        mv -fh "$agent_stage/previous" "$plist" || restored=0
      else
        mv -nh "$plist" "$agent_stage/failed" || restored=0
      fi
    fi
    if [[ -n "$app_installed" ]]; then
      move_bundle "$dest" "$stage/$name" || restored=0
    fi
    if [[ -n "$stage" ]]; then
      if exists "$stage/$name.backup"; then
        move_bundle "$stage/$name.backup" "$dest" || restored=0
      fi
      if exists "$stage/kb.app.backup"; then
        move_bundle "$stage/kb.app.backup" "$legacy" || restored=0
      fi
    fi
    if [[ "$restored" == 1 && -n "$agent_stopped" && -n "$had_agent" ]]; then
      bootstrap_agent || restored=0
    fi
    if [[ "$restored" == 0 ]]; then
      echo "kb: откат завершился с ошибкой, проверьте копии в $stage и $agent_stage" >&2
      return
    fi
  fi
  if [[ -n "$agent_stage" ]]; then rm -rf -- "$agent_stage"; fi
  if [[ -n "$stage" ]]; then
    rm -rf -- "$stage/$name"
    # Удаляем только пустой каталог. Сохранённые пакеты остаются внутри.
    rmdir "$stage" 2>/dev/null || true
  fi
}

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
stage=$(mktemp -d "$apps/.dvk-install.XXXXXX")
ditto "$src" "$stage/$name"
owned_bundle "$stage/$name" || die 'не удалось подготовить копию пакета'

if [[ -z "${KB_NO_LAUNCHD:-}" ]]; then
  mkdir -p "$HOME/Library/Logs"
  agent_stage=$(mktemp -d "$agents/.dvk-install.XXXXXX")
  if exists "$plist"; then
    [[ -f "$plist" && ! -L "$plist" ]] || die "$plist — неожиданный тип файла"
    [[ "$(plutil -extract Label raw "$plist")" == "$label" ]] || die "$plist — чужой агент"
    agent_program=$(plutil -extract ProgramArguments.0 raw "$plist")
    if [[ "$agent_program" == "$legacy/$binary" ]] && exists "$legacy" && ! owned_bundle "$legacy"; then
      die "$plist указывает на чужой пакет $legacy"
    fi
    cp -p "$plist" "$agent_stage/previous"
    cp -p "$agent_stage/previous" "$agent_stage/next"
    plutil -replace ProgramArguments.0 -string "$dest/$binary" "$agent_stage/next"
  else
    cat > "$agent_stage/next" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$label</string>
  <key>ProgramArguments</key><array><string>$(xml "$dest/Contents/MacOS/kb")</string></array>
  <key>RunAtLoad</key><true/>
  <!-- Перезапуск только после падения: «Выйти из kb» завершает с кодом 0 и не перезапускается. -->
  <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
  <key>ProcessType</key><string>Interactive</string>
  <key>StandardErrorPath</key><string>$(xml "$HOME/Library/Logs/kb.log")</string>
  <key>StandardOutPath</key><string>$(xml "$HOME/Library/Logs/kb.log")</string>
</dict>
</plist>
PLIST
  fi
  plutil -lint "$agent_stage/next" >/dev/null
  if launchctl print "$domain/$label" >/dev/null 2>&1; then
    [[ -f "$agent_stage/previous" ]] || die 'активный агент не имеет plist для восстановления'
    had_agent=1
  fi
  stop_agent || die 'launchd не снял агент'
  agent_stopped=1
  stop_bundle "$dest"
  stop_bundle "$legacy"
  if owned_bundle "$legacy"; then
    move_bundle "$legacy" "$stage/kb.app.backup" || die "не удалось сохранить $legacy"
  fi
fi

if exists "$dest"; then
  owned_bundle "$dest" || die "$dest — чужое приложение или ссылка"
  move_bundle "$dest" "$stage/$name.backup" || die "не удалось сохранить $dest"
fi
move_bundle "$stage/$name" "$dest" || die "не удалось установить $dest"
app_installed=1

if [[ -n "$agent_stage" ]]; then
  mv -fh "$agent_stage/next" "$plist"
  plist_installed=1
  bootstrap_agent || die 'launchd не запустил приложение'
  echo "kb: запускается при входе ($plist), лог — ~/Library/Logs/kb.log"
fi
echo "kb: установлен $dest"
for backup in "$stage/kb.app.backup" "$stage/$name.backup"; do
  if exists "$backup"; then echo "kb: резервная копия $backup"; fi
done
