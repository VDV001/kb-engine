#!/usr/bin/env bash
# macOS only. Run with bash scripts/window-arch-test.sh from the repository root.
set -euo pipefail
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
echo 'int main(void) { return 0; }' > "$tmp/main.c"
for arch in arm64 x86_64; do
  /usr/bin/clang -arch "$arch" "$tmp/main.c" -o "$tmp/$arch"
done
/usr/bin/lipo -create "$tmp/arm64" "$tmp/x86_64" -output "$tmp/universal"
for binary in arm64 x86_64 universal; do
  echo "$binary: $(/usr/bin/lipo -archs "$tmp/$binary")"
done
echo broken > "$tmp/corrupt"
chmod +x "$tmp/corrupt"

# Round-trip the bundle through the release archive without signing or uploading.
check() {
  local variant=$1 target=$2 expected=$3 name source output
  local app="$tmp/$variant $target/kb.app"
  mkdir -p "$app/Contents/MacOS"
  for name in kb kbengine kb-extract kb-listen kb-auth; do
    source=arm64
    if [[ "$name" == "$target" ]]; then source=$variant; fi
    if [[ "$source" != missing ]]; then
      cp "$tmp/$source" "$app/Contents/MacOS/$name"
    fi
  done
  local archive="$tmp/$variant $target.zip" unpack="$tmp/unpacked $variant $target"
  /usr/bin/ditto -c -k --keepParent --norsrc --noextattr --noqtn --noacl "$app" "$archive"
  /usr/bin/ditto -x -k "$archive" "$unpack"
  if output=$(bash scripts/window-arch.sh "$unpack/kb.app" 2>&1); then
    echo "PASS $variant $target"
    [[ "$expected" == pass ]]
  else
    echo "REJECT $variant $target: $output"
    [[ "$expected" == reject && "$output" == *"/MacOS/$target:"* ]]
  fi
}

check arm64 kb pass
check universal kb-auth pass
for name in kb kbengine kb-extract kb-listen kb-auth; do
  check x86_64 "$name" reject
done
check missing kb-listen reject
check corrupt kb-extract reject

# Exercise the exact local packaging recipe used by window-release.
workspace="$tmp/release"
app="$workspace/bin/DVK Desktop.app"
mkdir -p "$app/Contents/MacOS"
cp justfile "$workspace/"
ln -s "$PWD/scripts" "$workspace/scripts"
cp desktop/build/Info.plist "$app/Contents/Info.plist"
for name in kb kbengine kb-extract kb-listen kb-auth; do
  cp "$tmp/arm64" "$app/Contents/MacOS/$name"
  /usr/bin/codesign --force --sign - "$app/Contents/MacOS/$name"
done
/usr/bin/codesign --force --sign - "$app"
(cd "$workspace" && just window-mac-archive)
/usr/bin/ditto -x -k "$workspace/dist/window/DVK-mac-arm64.zip" "$workspace/unpacked"
# Unmatched globs disappear, so extra roots (including metadata) fail this check.
(
  shopt -s nullglob
  entries=("$workspace"/unpacked/* "$workspace"/unpacked/.[!.]* "$workspace"/unpacked/..?*)
  [[ ${#entries[@]} -eq 1 && ${entries[0]} == "$workspace/unpacked/DVK Desktop.app" ]]
)
echo "PASS release archive contains only DVK Desktop.app"
