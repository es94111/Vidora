# Vidora Docker 重新部署腳本 (Windows PowerShell)
# 使用方式：.\deploy.ps1

$ErrorActionPreference = 'Stop'

$ScriptDir = $PSScriptRoot
Set-Location $ScriptDir

if (-not (Get-Command docker -ErrorAction SilentlyContinue)) {
    Write-Host '❌ 找不到 docker，請先安裝並啟動 Docker Desktop' -ForegroundColor Red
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

# .env 為選用；有的話才載入。VIDORA_DATA_DIR / VIDORA_HOST 在容器內固定，
# 避免 .env.example 的 ./data、127.0.0.1 蓋掉映像檔設定。
# 連接埠只發佈到回送位址；未啟用 Google 登入時，區網上的任何人都能使用完整 API。
# 已設定 VIDORA_GOOGLE_* 且要從其他裝置連線時，才把 127.0.0.1:8000:8000 改成 8000:8000。
$dockerArgs = @(
    'run', '-d',
    '--name', 'vidora',
    '--platform', 'linux/amd64',
    '--add-host=host.docker.internal:host-gateway',
    '--restart', 'unless-stopped',
    '-p', '127.0.0.1:8000:8000',
    '-v', "$ScriptDir\data:/data"
)
$envFile = Join-Path $ScriptDir '.env'
if (Test-Path $envFile) {
    $dockerArgs += @('--env-file', $envFile)
} else {
    Write-Host 'ℹ️  找不到 .env，將以預設設定啟動（AI 功能未啟用）'
}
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
Write-Host '🎉 完成！請前往 http://localhost:8000'
