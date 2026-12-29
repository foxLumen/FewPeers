#!/bin/bash
# Assemble the WKWebView renderer test fixture from existing test artifacts.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ "$#" != 0 ]]; then
  printf 'Usage: bash scripts/package.sh\n' >&2
  exit 2
fi
name=FewPeersChecks
work=$(mktemp -d build/webkit-checks.XXXXXX)
trap 'rm -rf "$work"' EXIT
app="$work/$name.app"
bin="$app/Contents/MacOS"
ui="$app/Contents/Resources/ui"
mkdir -p "$bin" "$ui"
cp tests/webkit/Info.plist "$app/Contents/Info.plist"
plutil -lint "$app/Contents/Info.plist"
for asset in index.html app.js app.css NOTICES.txt; do
  cp "build/ui/$asset" "$ui/"
done
cp build/pipe-tests "$bin/PipeTests"
xcrun swiftc -O -swift-version 5 -target "$(uname -m)-apple-macos13.3" \
  tests/webkit/*.swift -o "$bin/$name"
/usr/bin/codesign --force --sign - --timestamp=none "$bin/PipeTests"
/usr/bin/codesign --force --sign - --timestamp=none "$app"
/usr/bin/codesign --verify --deep --strict "$app"
if [[ -e "build/$name.app" ]]; then mv "build/$name.app" "$work/previous.app"; fi
mv "$app" "build/$name.app"
printf 'Assembled build/%s.app\n' "$name"
