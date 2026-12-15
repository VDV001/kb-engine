#!/usr/bin/env bash
# Invoke the real hook with Git's stdin protocol. No push, even to the local bare repo.
set -euo pipefail
root="$(git rev-parse --show-toplevel)"
tmp="$(mktemp -d "${TMPDIR:-/tmp}/kb-push.XXXXXX")"
echo "Fixture: $tmp"
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE CHANGELOG_SKIP
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_ALLOW_PROTOCOL=file
export GIT_AUTHOR_NAME=Fixture GIT_AUTHOR_EMAIL=fixture@example.invalid
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME" GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export TMPDIR="$tmp" PATH="$tmp/bin:$PATH"
mkdir "$tmp/bin"
cd "$tmp"
git init -q -b main seed
cd seed
mkdir -p scripts/gates frontend/dist .githooks
cp "$root/.githooks/pre-push" .githooks/
cp "$root"/scripts/gates/{push,changelog-scope}.sh scripts/gates/
# Isolate unrelated build, data and lint checks. arch-map runs in a worktree.
for f in cross-build arch arch-map owner-data no-people-names; do
  printf '#!/bin/sh\nexit 0\n' > "scripts/gates/$f.sh"
done
for f in go golangci-lint gitleaks; do
  printf '#!/bin/sh\nif [ "$1" = tool ]; then echo "total: statements 100%%"; fi\n' > "$tmp/bin/$f"
done
chmod +x scripts/gates/*.sh "$tmp"/bin/*
touch go.mod frontend/dist/index.html
commit() { git add . && git commit -qm "$1"; }
commit initial
initial="$(git rev-parse HEAD)"
printf '## [1.0.0]\n- First\n' > CHANGELOG.md
commit first
git tag v1.0.0
echo feature > product
commit feature
product="$(git rev-parse HEAD)"
notes() {
  printf '## [Unreleased]\n\n## [%s] — today\n### Fixed\n%s\n\n## [1.0.0]\n- First\n' "$1" "$2" > CHANGELOG.md
  commit 'docs(changelog): релиз'
}
notes 1.1.0 '- Fix'
git tag v1.1.0
echo later > later.js
commit later
echo more >> later.js
commit more
git clone -q --bare . "$tmp/origin.git"
git clone -q "$tmp/origin.git" "$tmp/work"
cd "$tmp/work"
zero=0000000000000000000000000000000000000000
ref() { printf '%s %s %s %s\n' "$1" "$(git rev-parse "$1")" "$2" "$zero"; }
release="$(ref refs/tags/v1.1.0 refs/tags/v1.1.0)"
fail=0
check() {
  local label="$1" expected="$2" out rc=0
  shift 2
  out="$(printf '%s\n' "$@" | .githooks/pre-push 2>&1)" || rc=$?
  if { [ "$expected" = pass ] && [ "$rc" = 0 ]; } ||
     { [ "$expected" != pass ] && [ "$rc" = 1 ] && [[ "$out" == *"$expected"* ]]; }; then
    echo "OK $label"
  else
    echo "FAIL $label (expected $expected, exit $rc): $(echo "$out" | tail -4)"
    fail=1
  fi
}
git checkout -q --detach v1.1.0
check behind-main pass "$release"
check mixed-behind pass "$release" "$(ref HEAD refs/heads/old)"
echo notes > README.md
commit 'docs only'
check behind-docs pass "$(ref HEAD refs/heads/docs)"
echo behavior > own.js
commit feature
check behind-product own.js "$release" "$(ref HEAD refs/heads/feature)"
git checkout -q --detach origin/main
check other-head pass "$release"
check first pass "$(ref v1.0.0 refs/tags/v1.0.0)"
check no-log CHANGELOG.md "$(ref "$initial" refs/tags/v0.1.0)"
check wrong-version 1.2.0 "$(ref "$product" refs/tags/v1.2.0)"
git checkout -q --detach "$product"
notes 1.2.0 '  '
git tag -a v1.2.0 -m empty
check empty 1.2.0 "$(ref v1.2.0 refs/tags/v1.2.0)"
git checkout -q --detach "$product"
notes 1.2.1 '<!-- TODO -->'
check comment-only 1.2.1 "$(ref HEAD refs/tags/v1.2.1)"
git checkout -q --detach "$product"
notes 1.2.2 '[1.2.2]: https://example.invalid'
check link-only 1.2.2 "$(ref HEAD refs/tags/v1.2.2)"
git checkout -q --detach "$product"
notes 1.2.3 '<!--
- placeholder
-->'
check multiline-comment 1.2.3 "$(ref HEAD refs/tags/v1.2.3)"
git checkout -q --detach "$product"
notes 1.3.0 '- Fixed'
git tag -a v1.3.0 -m valid
annotated="$(ref v1.3.0 refs/tags/v1.3.0)"
git checkout -q --detach origin/main
echo change > behavior.js
commit feature
branch="$(ref HEAD refs/heads/topic)"
check annotated pass "$annotated"
check fallback behavior.js
check stale 1.1.0 "$(ref HEAD refs/tags/v1.1.0)"
echo '- Behavior' >> CHANGELOG.md
commit notes
check documented pass "$(ref HEAD refs/heads/documented)"
git checkout -q --detach origin/main
check branch behavior.js "$branch"
check mixed behavior.js "$release" "$branch"
check protected 'direct push' "$release" "$(ref HEAD refs/heads/main)"
git clone -q --depth=1 --branch v1.1.0 "file://$tmp/origin.git" "$tmp/shallow"
cd "$tmp/shallow"
check shallow shallow "$release"
exit "$fail"
