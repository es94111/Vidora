# Vidora Docker 首次安裝。既有部署請沿用原專案設定，見 README。
$ErrorActionPreference = 'Stop'

$ScriptDir = $PSScriptRoot
Set-Location $ScriptDir

if (-not (Get-Command docker -ErrorAction SilentlyContinue)) {
    Write-Host '❌ 找不到 docker，請先安裝並啟動 Docker Desktop。' -ForegroundColor Red
    exit 1
}
$envFile = Join-Path $ScriptDir '.env'
if (-not (Test-Path $envFile -PathType Leaf)) {
    Write-Host '❌ 請先建立 .env，設定原始 VIDORA_DATABASE_KEY、VIDORA_PUBLIC_ORIGIN 與 VIDORA_TRUSTED_PROXIES。'
    exit 1
}
if (-not (Test-Path (Join-Path $ScriptDir 'compose.yaml') -PathType Leaf)) {
    Write-Host '❌ 找不到官方 compose.yaml。請從部署目錄執行此腳本。'
    exit 1
}
docker info *> $null
if ($LASTEXITCODE -ne 0) {
    Write-Host '❌ 無法連線至 Docker，原有服務未變更。'
    exit 1
}
docker compose version *> $null
if ($LASTEXITCODE -ne 0) {
    Write-Host '❌ 找不到 Docker Compose，請先安裝含 Compose 的 Docker Desktop。'
    exit 1
}

$composeOptions = @('--env-file', $envFile)
$composeConfig = docker compose @composeOptions config --format json vidora
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
$target = ($composeConfig -join [Environment]::NewLine | ConvertFrom-Json).services.vidora.container_name
if ($target -cnotmatch '^[A-Za-z0-9][A-Za-z0-9_.-]*$') {
    Write-Host '❌ Vidora 服務需要有效的容器名稱。請檢查 Compose 設定。'
    exit 1
}
$existing = docker compose @composeOptions ps --all --quiet
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
$standalone = docker container ls --all --quiet --filter ('name=^/{0}$' -f $target.Replace('.', '\.'))
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
if ($existing -or $standalone) {
    Write-Host '❌ 已有 Vidora 部署。請沿用原專案、資料掛載與金鑰，依 README 套用新版 Compose。'
    exit 1
}

Write-Host '📥 下載 Vidora 映像檔...'
docker compose @composeOptions pull
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Write-Host '🚀 啟動 Vidora 與更新器...'
docker compose @composeOptions up -d
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
docker compose @composeOptions ps
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host '請透過 VIDORA_PUBLIC_ORIGIN 設定的 HTTPS 網址存取。完整管理員可到「系統更新」檢查新版。'
