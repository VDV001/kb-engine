#!/usr/bin/env bash
# Compare two clean builds. Only DocViews.tsx differs in the baseline.
set -euo pipefail
base="${1:-$(git merge-base origin/main HEAD)}"
git rev-parse --verify "$base^{commit}" >/dev/null
if git diff --quiet "$base" HEAD -- frontend/src/DocViews.tsx frontend/src/NowMarkdown.tsx; then
  echo "Document renderer unchanged"
  exit 0
fi
(cd frontend/e2e && node -e '
  const { chromium } = require("playwright")
  require("node:fs").accessSync(chromium.executablePath())
') || { echo "Install Playwright and Chromium as in frontend/e2e/README.md" >&2; exit 1; }
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
mkdir "$tmp/base" "$tmp/head"
git archive HEAD | tar -xf - -C "$tmp/head"
git archive HEAD frontend | tar -xf - -C "$tmp/base"
git show "$base:frontend/src/DocViews.tsx" > "$tmp/base/frontend/src/DocViews.tsx"
for variant in base head; do
  ln -s "$PWD/frontend/node_modules" "$tmp/$variant/frontend/node_modules"
  (cd "$tmp/$variant/frontend" && node_modules/.bin/vite build)
done
cp -R "$tmp/head/frontend/dist/." "$tmp/head/desktop/app-ui/"
(cd "$tmp/head/desktop" && KB_TEST_BUNDLE=1 go test -count=1 -run '^TestBundledNowAssets$' .)
node frontend/e2e/bundle-load.cjs "$tmp/base/frontend/dist" "$tmp/head/frontend/dist"
