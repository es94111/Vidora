#!/usr/bin/env bash
# Renders scripts/AppIcon.svg into the 1024×1024 opaque App Store icon.
# App Store Connect rejects icons with an alpha channel, so the PNG is
# flattened through a lossless-quality JPEG round trip before it is saved.
set -euo pipefail
cd "$(dirname "$0")/.."
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
rsvg-convert -w 1024 -h 1024 scripts/AppIcon.svg -o "$work/icon.png"
sips -s format jpeg -s formatOptions 100 "$work/icon.png" --out "$work/icon.jpg" >/dev/null
sips -s format png "$work/icon.jpg" --out Vidora/Assets.xcassets/AppIcon.appiconset/AppIcon-1024.png >/dev/null
sips -g hasAlpha -g pixelWidth -g pixelHeight Vidora/Assets.xcassets/AppIcon.appiconset/AppIcon-1024.png
