#!/bin/zsh
# Packages build/Loft.app into build/Loft.dmg with a drag-to-Applications window.
# Requires: pip install dmgbuild
set -euo pipefail
cd "$(dirname "$0")/.."

[[ -d build/Loft.app ]] || { echo "Run ./build.sh first" >&2; exit 1; }
WORK=build/dmg
rm -rf "$WORK" build/Loft.dmg
mkdir -p "$WORK"

swift scripts/make-dmg-background.swift "$WORK"
dmgbuild -s scripts/dmg-settings.py \
  -D app=build/Loft.app \
  -D background="$WORK/background.png" \
  -D volume_icon=Resources/AppIcon.icns \
  Loft build/Loft.dmg
echo "Built build/Loft.dmg"
