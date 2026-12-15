#!/usr/bin/env bash
# Решает один вопрос: обязана ли эта ветка оставить запись в CHANGELOG.md.
#
# Признак — СОСТАВ ДИФФА, а не префикс заголовка. Прежнее правило считало
# коммиты по `^(feat|fix)`, и множество признака расходилось с охраняемым в обе
# стороны, оба раза замерено:
#
#   молчал: PR #223 нес новую обязательную джобу CI и новый гейт, а коммиты
#           назывались docs(map)/ci(gates) — ноль совпадений, запись не доехала
#           до журнала, нашлось руками при сборке 0.22.0 (issue #228);
#   краснел: коммит, восстанавливающий снесенные тесты, трогает только
#           *_test.go и поведения движка не меняет — писать в журнал нечего,
#           а гейт требовал и приучал жать CHANGELOG_SKIP.
#
# Правило: запись нужна, если ветка тронула хоть один файл ВНЕ молчаливого
# множества — тестов, документации и файлов зависимостей.
#
# ⚠️ Чего этот признак не умеет: отличить код, у которого еще нет ни одного
# вызывающего (новый тип, который никто не создает), от работающего. Такая
# ветка требование получит, и обойти ее честно — через CHANGELOG_SKIP=1.
# Диффом это неразличимо, и притворяться иначе гейт не должен.
#
# Использование:
#   changelog-scope.sh <base>..<head>   → 0 «запись нужна», 1 «не нужна»
#   changelog-scope.sh --release <vX.Y.Z> <sha> → проверка заметок тега
#   changelog-scope.sh --self-test      → прогон на настоящих коммитах истории
set -euo pipefail

# silent — пути, изменение которых само по себе поведения проекта не меняет.
#
# Зависимости здесь намеренно: их поднимает бот пачками, и требование записи с
# каждого bump'а — это шум, от которого гейт начинают обходить рефлексом.
# Обновление, которое ДЕЙСТВИТЕЛЬНО стоит записать (закрытая уязвимость),
# приходит вместе с правкой кода или конфигурации сборки и попадет под правило.
silent_path() {
  case "$1" in
    *_test.go|*.test.ts|*.test.tsx) return 0 ;;
    docs/*|*.md) return 0 ;;
    go.mod|go.sum) return 0 ;;
    *package.json|*package-lock.json|*.lock) return 0 ;;
    *) return 1 ;;
  esac
}

# needs_entry печатает имя первого файла, требующего записи, и возвращает 0.
needs_entry() {
  local range="$1" f
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    if ! silent_path "$f"; then
      echo "$f"
      return 0
    fi
  done < <(git diff --name-only "$range")
  return 1
}

# Линейная история выпусков проекта. Имя назначения задаёт версию, а
# содержимое берём по SHA из stdin, даже если локальный тег смотрит иначе.
check_release() {
  local tag="$1" commit tags candidate previous="" journal old
  commit="$(git rev-parse --verify "$2^{commit}")"
  if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
    echo "✘ $tag: shallow clone — нужна полная история с тегами" >&2
    return 1
  fi
  if ! journal="$(git show "$commit:CHANGELOG.md" 2>/dev/null)"; then
    echo "✘ $tag: в $commit отсутствует CHANGELOG.md" >&2
    return 1
  fi

  tags="$(git tag --merged "$commit" --sort=-version:refname --list 'v[0-9]*')"
  while IFS= read -r candidate; do
    [[ "$candidate" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || continue
    if [ "$candidate" = "$tag" ] && [ "$(git rev-parse "refs/tags/$tag^{commit}")" = "$commit" ]; then
      continue
    fi
    previous="$candidate"
    break
  done <<< "$tags"

  if [ -n "$previous" ]; then
    if ! old="$(git show "refs/tags/$previous:CHANGELOG.md" 2>/dev/null)"; then
      echo "✘ $tag: недоступен CHANGELOG.md предыдущего выпуска $previous" >&2
      return 1
    fi
    if awk -v heading="[${tag#v}]" '$1 == "##" && $2 == heading { seen=1 } END { exit !seen }' <<< "$old"; then
      echo "✘ $tag: раздел уже был в CHANGELOG.md на $previous" >&2
      return 1
    fi
  fi

  # Заголовки категорий сами по себе не являются заметками. Не засчитываем
  # текст Unreleased и соседних версий. У первого выпуска нет предшественника.
  awk -v version="${tag#v}" -v prev="${previous#v}" '
    {
      # Ignore Markdown comments, including multiline placeholders.
      if (comment) {
        if (!sub(/^.*-->/, "")) next
        comment=0
      }
      while (match($0, /<!--/)) {
        prefix=substr($0, 1, RSTART-1)
        rest=substr($0, RSTART+RLENGTH)
        if (!match(rest, /-->/)) { comment=1; $0=prefix; break }
        $0=prefix substr(rest, RSTART+RLENGTH)
      }
    }
    /^##[[:space:]]/ {
      active=0
      if ($2 ~ /^\[[0-9]+\.[0-9]+\.[0-9]+\]$/) {
        count++
        if (count == 1) active=($2 == "[" version "]")
        if (count == 2) prior=$2
      }
      next
    }
    active && /^[-*+][[:space:]]+/ && /[^[:space:]*+-]/ { note=1 }
    END {
      if (!note) {
        print "✘ CHANGELOG.md: нужен непустой верхний раздел [" version "]"
        exit 1
      }
      if (prior && prior != "[" prev "]") {
        print "✘ CHANGELOG.md: проверьте историю и тег предыдущего выпуска " prior
        exit 1
      }
    }
  ' <<< "$journal" >&2
}

self_test() {
  local fail=0

  # Настоящие случаи из истории, оба направления. Гейт, у которого видели
  # только одну сторону, неотличим от всегда-требующего.
  local -a must_require=(
    "1370ea8 PR #223: новая джоба CI и новый гейт под именами docs/ci"
    "56d242a журнал прогонов: код движка"
  )
  local -a must_stay_silent=(
    "172b6da chore(deps): только package.json и лок"
    "bc18e85 синхронизация тестового сервера: только *_test.go"
  )

  # Ошибка git diff в подстановке процесса выглядит как пустой дифф.
  # Проверяем наличие истории до оценки молчаливых путей.
  local entry sha why c
  for c in "${must_require[@]}" "${must_stay_silent[@]}"; do
    sha="${c%% *}"
    if ! git rev-parse --verify --quiet "$sha^" >/dev/null; then
      echo "✘ self-test: нет истории для $sha" >&2
      exit 1
    fi
  done
  for c in "${must_require[@]}"; do
    sha="${c%% *}"; why="${c#* }"
    if entry="$(needs_entry "$sha^..$sha")"; then
      echo "  ✓ требует записи: $why (первым назван $entry)"
    else
      echo "  ✘ self-test: гейт промолчал там, где обязан требовать — $why"
      fail=1
    fi
  done
  for c in "${must_stay_silent[@]}"; do
    sha="${c%% *}"; why="${c#* }"
    if entry="$(needs_entry "$sha^..$sha")"; then
      echo "  ✘ self-test: гейт потребовал запись там, где менять нечего — $why (назван $entry)"
      fail=1
    else
      echo "  ✓ молчит: $why"
    fi
  done

  if [ "$fail" -ne 0 ]; then
    echo "✘ changelog-scope --self-test провален"
    exit 1
  fi
  echo "✓ changelog-scope --self-test: обе стороны на настоящих коммитах"
}

if [ "${1:-}" = "--self-test" ]; then
  self_test
  exit 0
fi

if [ "$#" -eq 3 ] && [ "$1" = --release ]; then
  check_release "$2" "$3"
  exit 0
fi

if [ $# -ne 1 ]; then
  echo "usage: changelog-scope.sh <base>..<head> | --release <vX.Y.Z> <sha> | --self-test" >&2
  exit 2
fi

needs_entry "$1"
