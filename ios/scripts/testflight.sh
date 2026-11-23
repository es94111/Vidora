#!/usr/bin/env bash
# 建置 Vidora iPhone App 並上傳到 App Store Connect（TestFlight 內部測試）。
#
#   ios/scripts/testflight.sh            測試 → 封存 → 上傳
#   ios/scripts/testflight.sh --archive  只測試與封存（第一次用來註冊 Bundle ID）
#
# 需求：Xcode 已登入付費開發者帳號（Team 3J24GFN36S）。簽署、Bundle ID、
# App Group 與推播 capability 都由 -allowProvisioningUpdates 自動處理。
# 上傳前必須已在 App Store Connect 建立 Bundle ID 為 one.shao.vidora 的 App。
set -euo pipefail

cd "$(dirname "$0")/.."
archive_only=false
if [[ "${1:-}" == "--archive" ]]; then
  archive_only=true
fi

# CFBundleVersion must be period-separated integers, so the UTC time of day
# drops its leading zero (08:12 → 812); it still grows within the day.
build_number="$(date -u +%Y%m%d).$((10#$(date -u +%H%M)))"
work="build"
archive="${work}/Vidora-${build_number}.xcarchive"
mkdir -p "${work}"

simulator="${VIDORA_TEST_SIMULATOR:-}"
if [[ -z "${simulator}" ]]; then
  simulator="$(xcrun simctl list devices available | awk -F '[()]' '/iPhone/ {print $2; exit}')"
fi
if [[ -z "${simulator}" ]]; then
  echo "找不到可用的 iPhone 模擬器；請設定 VIDORA_TEST_SIMULATOR=<UDID>。" >&2
  exit 1
fi

echo "==> 執行單元測試（模擬器 ${simulator}）"
xcodebuild -project Vidora.xcodeproj -scheme Vidora \
  -destination "platform=iOS Simulator,id=${simulator}" \
  -derivedDataPath "${work}/DerivedData" test

echo "==> 封存建置 ${build_number}"
xcodebuild -project Vidora.xcodeproj -scheme Vidora \
  -configuration Release \
  -destination 'generic/platform=iOS' \
  -archivePath "${archive}" \
  -derivedDataPath "${work}/DerivedData" \
  -allowProvisioningUpdates \
  CURRENT_PROJECT_VERSION="${build_number}" \
  archive

if ${archive_only}; then
  echo "==> 已封存：${archive}（未上傳）"
  exit 0
fi

echo "==> 上傳到 App Store Connect"
xcodebuild -exportArchive \
  -archivePath "${archive}" \
  -exportOptionsPlist ExportOptions.plist \
  -exportPath "${work}/export-${build_number}" \
  -allowProvisioningUpdates

app_version="$(/usr/libexec/PlistBuddy -c 'Print :ApplicationProperties:CFBundleShortVersionString' "${archive}/Info.plist")"
echo "==> 已上傳建置 ${app_version} (${build_number})。Apple 處理完成後會出現在 TestFlight。"
