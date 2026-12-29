#!/bin/bash
# Package only the compiled, offline payload and its pinned Electron runtime.
set -euo pipefail
cd "$(dirname "$0")/.."
runtime=node_modules/electron/dist
test -d "$runtime/Electron.app"
work=$(mktemp -d build/electron-mac.XXXXXX)
trap 'rm -rf "$work"' EXIT
app="$work/FewPeers.app"
bin="$app/Contents/MacOS"
assets="$app/Contents/Resources"
plist="$app/Contents/Info.plist"
version=$(node -p 'require("./package.json").version')
ditto "$runtime/Electron.app" "$app"
mv "$bin/Electron" "$bin/FewPeers"
rm -f "$assets/default_app.asar"
plutil -remove ElectronAsarIntegrity "$plist"
for key in CFBundleName CFBundleExecutable CFBundleDisplayName; do plutil -replace "$key" -string FewPeers "$plist"; done
plutil -replace CFBundleIdentifier -string app.fewpeers.desktop "$plist"
plutil -replace LSApplicationCategoryType -string public.app-category.productivity "$plist"
plutil -replace CFBundleShortVersionString -string "$version" "$plist"
plutil -replace CFBundleVersion -string "$version" "$plist"
plutil -replace CFBundleIconFile -string FewPeers.icns "$plist"
plutil -replace LSMinimumSystemVersion -string 13.3 "$plist"
plutil -lint "$plist"
# Renaming the parent executable also changes Chromium's helper lookup names.
for helper in "$app/Contents/Frameworks"/Electron\ Helper*.app; do
  old=$(basename "$helper" .app)
  new="FewPeers${old#Electron}"
  hp="$helper/Contents/Info.plist"
  label=$(plutil -extract CFBundleIdentifier raw "$hp")
  plutil -replace CFBundleIdentifier -string "app.fewpeers.desktop${label#com.github.Electron}" "$hp"
  plutil -replace CFBundleName -string "$new" "$hp"
  plutil -replace CFBundleExecutable -string "$new" "$hp"
  mv "$helper/Contents/MacOS/$old" "$helper/Contents/MacOS/$new"
  mv "$helper" "$app/Contents/Frameworks/$new.app"
done
mkdir -p "$assets/app/ui" "$work/FewPeers.iconset"
cp build/electron/{main.cjs,preload.cjs,package.json} "$assets/app/"
cp build/ui/{index.html,app.js,app.css,NOTICES.txt} "$assets/app/ui/"
cp "$runtime/LICENSE" "$assets/LICENSE.electron.txt"
cp "$runtime/LICENSES.chromium.html" "$assets/"
go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$bin/FewPeersCore" ./cmd/fewpeers
xcrun swiftc -O -swift-version 5 -parse-as-library -target "$(uname -m)-apple-macos13.3" \
  desktop/Files.swift desktop/Credentials.swift desktop/system/Bridge.swift -o "$bin/FewPeersSystem"
xcrun swift scripts/Icon.swift "$work/FewPeers.iconset"
iconutil --convert icns "$work/FewPeers.iconset" -o "$assets/FewPeers.icns"
frameworks="$app/Contents/Frameworks"
# Runtime zips may only carry linker signatures on their framework binaries.
# Sign leaves, then versioned frameworks, helpers and finally the application.
for component in "$frameworks/Electron Framework.framework"/Versions/A/{Libraries/*.dylib,Helpers/*} \
  "$frameworks/Squirrel.framework/Versions/A/Resources/ShipIt" "$frameworks"/*.framework \
  "$bin/FewPeersCore" "$bin/FewPeersSystem" "$app/Contents/Frameworks"/FewPeers\ Helper*.app; do
  codesign --force --sign - --timestamp=none "$component"
done
codesign --force --sign - --timestamp=none "$app"
codesign --verify --deep --strict "$app"
if [[ -e build/FewPeers.app ]]; then mv build/FewPeers.app "$work/previous.app"; fi
mv "$app" build/FewPeers.app
printf 'Assembled FewPeers %s for %s\n' "$version" "$(uname -m)"
