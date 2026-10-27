# Vidora Docker 首次安裝腳本 (Windows PowerShell；既有部署請使用管理員 Docker 更新)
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

# Do not recreate an existing deployment with guessed mounts and networks.
docker info *> $null
if ($LASTEXITCODE -ne 0) {
    Write-Host '❌ 無法連線至 Docker，原有服務未變更。'
    exit 1
}
docker container inspect vidora *> $null
if ($LASTEXITCODE -eq 0) {
    Write-Host '❌ 已有 vidora 容器；此腳本僅供首次安裝，不會停止或刪除既有部署。'
    Write-Host '請使用管理員後台的 Docker 更新；首次啟用 updater 時，以原有 Compose 設定加入 compose.updates.yaml，保留原始掛載與金鑰。'
    exit 1
}

Write-Host ''
Write-Host '📥 下載映像檔（失敗時不會變更既有服務）...'
docker pull --platform linux/amd64 es94111/vidora:latest
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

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
