# Vidora Docker 重新部署腳本 (Windows PowerShell)
# 使用方式：.\deploy.ps1

$ErrorActionPreference = 'Stop'

$ScriptDir = $PSScriptRoot
Set-Location $ScriptDir

if (-not (Get-Command docker -ErrorAction SilentlyContinue)) {
    Write-Host '❌ 找不到 docker，請先安裝並啟動 Docker Desktop' -ForegroundColor Red
    exit 1
}

$envFile = Join-Path $ScriptDir '.env'
if (-not (Test-Path $envFile -PathType Leaf)) {
    Write-Host '❌ 請先建立 .env，設定原始 VIDORA_DATABASE_KEY、VIDORA_PUBLIC_ORIGIN 與 VIDORA_TRUSTED_PROXIES。'
    exit 1
}

Write-Host '🛑 停止並移除舊容器...'
if (docker ps -aq --filter 'name=^vidora$') {
    docker rm -f vidora | Out-Null
    Write-Host '✅ 舊容器已移除'
} else {
    Write-Host 'ℹ️  無舊容器，略過'
}

Write-Host ''
Write-Host '📥 更新映像檔...'
docker pull es94111/vidora:latest

# .env 必須含外部資料庫金鑰、PUBLIC_ORIGIN 與精確的 TRUSTED_PROXIES。
# 既有明碼資料先停機離線轉換；不要重新產生已有資料的金鑰。
# 固定容器資料目錄，僅發佈至回送位址；必須透過 HTTPS 代理存取。
$dockerArgs = @(
    'run', '-d',
    '--name', 'vidora',
    '--platform', 'linux/amd64',
    '--add-host=host.docker.internal:host-gateway',
    '--restart', 'unless-stopped',
    '-p', '127.0.0.1:8000:8000',
    '-v', "$ScriptDir\data:/data"
)
$dockerArgs += @('--env-file', $envFile)
$dockerArgs += @('-e', 'VIDORA_HOST=0.0.0.0', '-e', 'VIDORA_DATA_DIR=/data', 'es94111/vidora:latest')

Write-Host ''
Write-Host '🚀 啟動新容器...'
docker @dockerArgs | Out-Null
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host ''
Write-Host '⏳ 等待啟動...'
Start-Sleep -Seconds 3

Write-Host ''
Write-Host '📋 容器狀態：'
docker ps --filter name=vidora

Write-Host ''
Write-Host '📜 最新 Logs：'
docker logs vidora --tail 5

Write-Host ''
Write-Host '請確認容器健康狀態，並透過 VIDORA_PUBLIC_ORIGIN 設定的 HTTPS 網址存取。'
