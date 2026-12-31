# Vidora

Vidora 是可以自己架設的影片學習工作區。匯入一堂課和它的字幕，搜尋一句話，點選逐字稿就能跳回老師說這句話的時間。你也可以在時間軸上記筆記，把選定的影片或資料夾分享給其他人。

已有逐字稿時，匯入、搜尋與播放都不需要 AI 金鑰。需要從錄音產生字幕時，可選擇[在 Mac 本機轉錄](scripts/cohere/README.md)或設定語音服務。翻譯、摘要與 Ask AI 依設定使用模型，可能產生費用。

| 想做的事 | 從這裡開始 |
| --- | --- |
| 試用或開發 | [在本機執行](#在本機執行) → [確認資料有存下來](#確認資料有存下來) |
| 讓團隊從網路登入 | [登入驗證與 HTTPS 部署](#登入驗證與-https-部署) → [以 Docker 執行](#以-docker-執行) |
| 更新既有站台 | [手動更新 Docker Compose](#手動更新-docker-compose) · [舊版 SQLCipher 搬遷](docs/migration/postgresql.md#搬遷現有-sqlite) |
| 修改程式或讓 AI 協作 | [AGENTS.md](AGENTS.md) · [測試與發版](docs/development.md) · [HTTP API](internal/openapi/openapi.yaml) |
| 回報問題 | [一般問題](https://github.com/es94111/Vidora/issues) · [私密安全通報](.github/SECURITY.md) |

## 在本機執行

以下適用於 macOS 或 Linux 的 Bash、Zsh。先在本機建立**專用的空白 PostgreSQL 19 資料庫**，讓開發帳號擁有資料庫及 `public` schema。啟動時會自動建立或升級資料表，請避開正式資料。另備 Go 1.27、C 編譯器和 Node 26（含 npm）。處理影音需要 FFmpeg 和 ffprobe。

### 1. 取得程式並建置網頁

```sh
git clone https://github.com/es94111/Vidora.git
cd Vidora
(cd frontend && npm ci --no-audit --no-fund && npm run build)
```

已有工作副本時，從專案根目錄執行最後一行。看到 `ASSET_PUBLISH_OK` 就表示前端已建置到 `static/`。修改前端後要重新執行 `(cd frontend && npm run build)`。

### 2. 連接開發資料庫

在同一個終端機用本機機密管理工具載入 `VIDORA_DATABASE_URL`。若已在本機以同名作業系統帳號建好 `vidora_dev` 資料庫，且允許透過 Unix socket 登入，可用 `export VIDORA_DATABASE_URL='postgresql:///vidora_dev?host=/tmp'`，其中 `/tmp` 要與 PostgreSQL 的 socket 目錄相符。

Go 伺服器直接讀取環境變數，請勿只填 `.env`。首次試用請保持 Google 登入、公開網址與外部 AI 服務未設定。下列命令只監聽本機，`data` 是媒體資料目錄。

```sh
(
  set -e
  : "${VIDORA_DATABASE_URL:?請先載入開發資料庫連線網址}"
  export VIDORA_DATABASE_URL
  export VIDORA_DATA_DIR="$PWD/data"
  mkdir -p "$VIDORA_DATA_DIR"
  go run -tags 'sqlite_fts5 sqlite_json1' ./cmd/vidora -listen 127.0.0.1:8000
)
```

建置標籤保留給舊資料工具和測試。Vidora 伺服器使用 PostgreSQL。看到「已開啟資料庫」後，保留這個終端機，另開一個視窗做下一步。

### 確認資料有存下來

```sh
curl -fsS http://127.0.0.1:8000/healthz
curl -fsS http://127.0.0.1:8000/readyz
curl -fsS http://127.0.0.1:8000/api/videos
```

前兩項應回傳 `{"status":"ok"}`。第三項只適用於此處的本機免登入模式，全新媒體庫會回傳 `{"total":0,"videos":[]}`。開啟 [本機工作區](http://127.0.0.1:8000/workspace)，新增一個資料夾，重新整理後應仍看得到它。完成後在伺服器視窗按 Ctrl+C 停止。

| 卡在哪裡 | 先檢查什麼 |
| --- | --- |
| 頁面有文字，按鈕沒反應 | 回到根目錄重建前端，確認 `static/app.js` 和 `static/vue/` 已產生 |
| 啟動要求資料目錄或連線網址 | 在啟動程序中同時設定 `VIDORA_DATA_DIR`、`VIDORA_DATABASE_URL`，不要在回報貼出值 |
| 健康檢查成功，媒體庫卻無法使用 | `/healthz` 只確認服務有回應。兩個資料庫設定都留空時，伺服器會以骨架模式啟動，`/readyz` 也可能成功。核對啟動紀錄與媒體庫讀寫 |
| `/readyz` 回傳 503 | 查看伺服器端的就緒檢查紀錄，核對資料庫連線、結構版本、掛載目錄與前端版本 |

## 登入驗證與 HTTPS 部署

讓其他人連線時，請先準備下列服務。官方 [Compose 範本](compose.yaml) 提供 Vidora 與資料目錄初始化，資料庫和 HTTPS 代理需另行提供。

```text
瀏覽器 ── HTTPS ──> 反向代理 ──> 127.0.0.1:8000 ──> Vidora 容器
                                                   ├─ PostgreSQL
                                                   └─ /data 或 S3 媒體
```

1. 從 [.env.example](.env.example) 建立部署目錄的 `.env`，保留既有設定並將機密分開備份。填入容器可連到的 `VIDORA_DATABASE_URL`。可參考 [PostgreSQL 部署](docs/migration/postgresql.md) 或 [Supabase 設定](docs/supabase.md)。
2. 設定 `VIDORA_PUBLIC_ORIGIN` 為對外的 HTTPS 網址。`VIDORA_TRUSTED_PROXIES` 只填 Vidora 實際收到的可信代理來源 IP 或網段。代理須保留公開 Host、覆寫 `X-Forwarded-Proto` 為 `https`，並傳遞經驗證的訪客位址。詳見[代理設定與驗收](docs/deployment.md#支援的對外路徑同機可信-tls-反向代理)。
3. 設定 `VIDORA_GOOGLE_CLIENT_ID`、`VIDORA_GOOGLE_CLIENT_SECRET`、`VIDORA_GOOGLE_REDIRECT_URI` 和至少 32 字元的 `VIDORA_SESSION_SECRET`。回呼網址必須是公開網址加 `/auth/callback`。用 `VIDORA_ADMIN_EMAILS` 指定首位管理員，再依需要設定 `VIDORA_AUTH_ALLOWED_EMAILS`。

## 以 Docker 執行

從含 `compose.yaml` 和 `.env` 的部署目錄執行。官方範本使用固定版本映像，支援 Linux AMD64 和 ARM64。

```sh
docker compose config --quiet && docker compose pull && docker compose up -d
docker compose ps
curl -fsS http://127.0.0.1:8000/readyz
```

待服務啟動後，確認 `vidora` 正在執行、就緒檢查回傳 `{"status":"ok"}`。再從正式設定的 HTTPS 網址用獲准帳號登入，確認媒體庫可以讀寫。若只完成組態檢查，仍需驗證容器、登入與資料。更多設定見[部署手冊](docs/deployment.md)。

## 手動更新 Docker Compose

先備份 PostgreSQL、媒體及必要設定，記下前版映像與還原方式。若仍使用 SQLite／SQLCipher，先[離線搬遷並驗證](docs/migration/postgresql.md#搬遷現有-sqlite)。若舊站依賴內建 Tunnel 或網頁更新器，先完成[舊服務切換](docs/deployment.md#手動更新-docker-compose)。

保留原 Compose 專案、掛載與覆寫設定。核對[目標版本](https://github.com/es94111/Vidora/releases)和 `VIDORA_DOCKER_IMAGE` 後，依[啟動步驟](#以-docker-執行)更新並查驗原有影片。新映像的 `active` 角色會自動升級資料庫。若結構已升級，回復時需搭配前版映像和升級前的資料備份。

## 影片、字幕與 AI

- **從原稿回到原音**　轉錄會先保留模型逐字原稿。背景工作才依設定校正與翻譯。中文影片只顯示繁中字幕和摘要，外語影片可對照原文。詳見[字幕與詞庫](docs/workspace.md#中文語音與逐字稿)、[Mac 模型選擇與投票](scripts/cohere/README.md#在管理後台選擇模型)。
- **匯入或帶走資料**　可匯入 ASS、SRT、WebVTT、[逐字稿 JSON](docs/workspace.md#逐字稿-json-格式) 或純文字。參考[匯出字幕](docs/workspace.md#下載全部字幕)、[播放副本](docs/workspace.md#mp4-播放副本)及 [iPhone App](ios/README.md)。
- **分享前先確認**　[分享權限](docs/workspace.md#影片對外分享)與[管理紀錄](docs/administration.md#使用者活動紀錄與隱私)分開管理。觀看事件和 Ask AI 提問等管理紀錄保存 90 天，清除個人聊天不會一併刪除管理紀錄。
- **選擇模型與資料去向**　使用本機轉錄時，後續文字處理仍會依設定呼叫其他服務。Ask AI 可能送出逐字稿、提問和當前畫面。處理私人內容前，請確認[服務與金鑰](docs/administration.md#設定-ai-服務)、[提問附圖](docs/workspace.md#提問與畫面)及[費用設定](docs/administration.md#ai-成本估算預算與品質)。

### 跨電腦下載 YouTube 影片

使用有權下載的素材。可選[專用下載節點](docs/workspace.md#跨電腦下載-youtube-影片)或[播放清單匯入](docs/workspace.md#選擇匯入-youtube-播放清單)。

### 用這台電腦下載 YouTube 影片

請按[本機下載工具說明](docs/workspace.md#用這台電腦下載-youtube-影片)啟動工具，再從同一台電腦的工作區操作。

## 開發與整合

[程式開發與測試](docs/development.md) · [OpenAPI 驗證](specs/001-api-openapi-conformance/quickstart.md) · [AI 工具 API](docs/ai-api.md) · [ChatGPT 與 MCP](docs/chatgpt-mcp.md) · [安全政策](.github/SECURITY.md)
