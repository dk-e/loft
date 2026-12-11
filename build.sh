#!/bin/zsh
# Builds build/Loft.app.
#   ./build.sh            build, install to ~/Applications and launch
#   ./build.sh --release  universal (arm64 + x86_64) build only, used by CI
# VERSION=1.2.3 sets the app version; it defaults to the latest git tag so local builds
# aren't offered (or auto-installed) the release they were built from.
set -euo pipefail
cd "$(dirname "$0")"
: "${VERSION:=$(git describe --tags --abbrev=0 --match 'v*' 2>/dev/null | sed 's/^v//' || true)}"

APP=build/Loft.app
FLAGS=(-c release)
[[ "${1:-}" == "--release" ]] && FLAGS+=(--arch arm64 --arch x86_64)
swift build "${FLAGS[@]}"
BIN="$(swift build "${FLAGS[@]}" --show-bin-path)/Loft"

rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$BIN" "$APP/Contents/MacOS/Loft"
cp Info.plist "$APP/Contents/Info.plist"
cp Resources/AppIcon.icns "$APP/Contents/Resources/AppIcon.icns"
if [[ -n "${VERSION:-}" ]]; then
  /usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $VERSION" "$APP/Contents/Info.plist"
  /usr/libexec/PlistBuddy -c "Set :CFBundleVersion $VERSION" "$APP/Contents/Info.plist"
fi

IDENTITY=$(security find-identity -v -p codesigning 2>/dev/null | grep -m1 -oE '"Apple Development[^"]*"' | tr -d '"' || true)
codesign --force --sign "${IDENTITY:--}" "$APP"
echo "Built $APP (signed: ${IDENTITY:-ad-hoc})"

[[ "${1:-}" == "--release" ]] && exit 0

pkill -x Loft 2>/dev/null || true
mkdir -p ~/Applications
rm -rf ~/Applications/Loft.app
cp -R "$APP" ~/Applications/Loft.app
open ~/Applications/Loft.app
echo "Installed ~/Applications/Loft.app"
