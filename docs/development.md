# 開發、測試與發版

[回到 Vidora](../README.md) · [工程指引](../AGENTS.md) · [前端驗證](#前端驗證) · [PostgreSQL 整合](#postgresql-整合測試) · [自動發版](#自動發版)

以下命令從專案根目錄執行。準備 Go 1.27、C 編譯器、Node 26 和 npm。媒體測試需要 FFmpeg 與 ffprobe，瀏覽器測試需要 Chrome 或 Chromium 及本機連線權限。啟動開發伺服器請看[本機執行](../README.md#在本機執行)。

## Go 驗證

單一套件先用精確路徑，例如 `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/store`。下列完整命令對應 [CI](../.github/workflows/ci.yml)，在乾淨的工作樹中執行。Go 會把 `data/` 下未追蹤的實驗套件也納入 `./...`，即使 Git 已忽略它們。若遇到這個情況，改在只含版本庫內容的目錄驗證，保留原資料。若本機有舊的 `vendor/`，先比對 `go.mod` 及 `vendor/modules.txt`，在乾淨的工作樹重建相依套件。

```sh
gofmt -l cmd internal
go vet -tags 'sqlite_fts5 sqlite_json1' ./...
go test -tags 'sqlite_fts5 sqlite_json1' -count=1 -timeout 600s ./...
go test -tags 'sqlite_fts5 sqlite_json1' -race -count=1 -timeout 900s ./internal/web/ ./internal/store/ ./internal/share/
```

`gofmt -l` 應無輸出。Go 測試使用模擬服務與暫時資料庫。保留 SQLCipher 建置標籤，因為離線工具與測試仍會讀取 SQLite。伺服器執行期只支援 PostgreSQL。

## PostgreSQL 整合測試

在全新的測試工作樹和專用 PostgreSQL 19 執行個體上，將 `VIDORA_TEST_POSTGRES_URL` 指向可建立臨時資料庫的測試角色。[測試工具](../internal/testpg)會建庫並在結束時清理。不要設定成正式站或共用開發資料庫。未設定此變數時，真實 PostgreSQL 案例會略過。

以下比照 [CI 的 postgres 工作](../.github/workflows/ci.yml)，使用 Bash。`go mod vendor` 會重新產生 `vendor/`，大型 SQLite 測試需要額外磁碟空間。

```bash
(
  set -e
  : "${VIDORA_TEST_POSTGRES_URL:?請先設定專用測試資料庫}"
  export VIDORA_TEST_POSTGRES_URL VIDORA_TEST_LARGE_SQLITE=1
  go mod vendor
  scripts/patch-sqlcipher.sh
  go test -tags 'sqlite_fts5 sqlite_json1' -count=1 -timeout 600s -p 4 \
    ./cmd/vidora ./internal/{db,dbmigrate,store,share,account,usage,alerts,costs,admin,pricing,auth,activity,web}
)
```

需要單獨確認自動升級時，沿用測試連線執行下列指令。確認 `TestPostgresInPlaceUpgradeFromV59` 與 `TestPostgresStartupMigrationsUseActiveRole` 都有 `PASS`。[前者](../internal/store/migrate_postgres_test.go)比對新舊庫、驗證原資料保留，再次執行遷移時應套用零步。後者驗證部署角色。增加欄位時另以有舊資料的案例斷言新欄位的預設值或 `NULL`。

```sh
go test -tags 'sqlite_fts5 sqlite_json1' -count=1 -v ./internal/store ./cmd/vidora -run 'Test(PostgresInPlaceUpgradeFromV59|PostgresStartupMigrationsUseActiveRole|PostgresManifestInPlaceParity|PostgresManifestMatchesFrozenBaseline|SchemaMatchesFrozenBaseline)$'
```

## 前端驗證

先檢查原始碼，再用編譯後的檔案跑瀏覽器測試。`npm ci` 依鎖檔重建相依套件，已依同一鎖檔安裝時可略過這一步。

```sh
(
  set -e
  cd frontend
  npm ci --no-audit --no-fund
  npm run typecheck
  npm run typecheck:node
  npm run typecheck:vue
  npm run typecheck:tools
  npm run lint
  npm run test:unit -- --run --maxWorkers=4
  npm run check:no-any
  npm run build
) && node tests/frontend/run-all.ts
```

確認 Vitest 顯示通過的檔案與案例數、建置顯示 `ASSET_PUBLISH_OK`，最後一行包含 `FRONTEND_HARNESS_SUITE_OK`。只檢查舊版頁面文案時，可在建置後單跑 `node tests/frontend/markup-contract.ts`。看到 `listen EPERM` 時，先確認測試可在本機監聽。若某項標示略過，補齊對應工具再驗收。

## 測試索引

| 套件 | 涵蓋範圍 |
| --- | --- |
| `internal/transport` | Turnstile 驗證／重放、OAuth state、可信 HTTPS 代理、來源／cookie／安全標頭 |
| `internal/store` | 遷移（全新與從 v0 升級）、凍結 schema 指紋、擁有者隔離、工作租約／心跳／回收／重試、每月配額、字幕修訂版本、閱讀素材 |
| `internal/media` | 取代來源時保留或捨棄已儲存的物件、MP4 播放副本（換容器／重新編碼、補轉、孤兒清理）、Range／授權與原始格式回退 |
| `internal/downloader` | 匯入位址政策、重新導向驗證、大小限制與播放清單解析 |
| `internal/jobs` | 工作 HTTP 端點、逐階段接續、取消與工作日誌 |
| `internal/search`、`internal/account` | 標籤、搜尋、分頁、資料夾摘要與刪除；90 天活動紀錄與匯出 |
| `internal/corrections` | 轉錄校正規則引擎（大小寫、字詞邊界、最長規則、不連鎖）與術語表版本衝突 |
| `internal/proofread` | 逐字稿多輪校正：通讀、遮住來源比較、讀音與重聽核對、校正報告 |
| `internal/tidy` | 字幕整理：語助詞、口吃、數字、台灣用字與中英文空格，判斷語言後才套用 |
| `internal/ai` | Ask AI 結構化回答、關鍵字生成與供應商抽象 |
| `internal/chapters` | 完整字幕分章、不可變修訂歷史、時間驗證、來源過期與版本衝突 |
| `internal/captions`、`internal/subtitles` | ASS 樣式、VTT／SRT 輸出、內嵌字幕、語言選擇；Unicode 安全換行與版面配置預覽／套用／還原 |
| `internal/speech`、`internal/store/language.go` | 語音片段探索與轉錄進度回呼；語言目錄、選擇規則與偵測回報 |
| `internal/share` | 分享授權、觀看上限並行交易、密碼／Google 驗證、設定版本衝突、匿名累積池、429／403／410 |
| `internal/archive` | 分幀加密與舊格式相容、manifest 契約、hostile ZIP、下載串流、離線還原與 legacy 轉換 |
| `internal/admin` | 權限與能力閘門、加密金鑰、受管服務、告警、成本與品質統計 |
| `internal/legacy` | 明碼資料庫與 v1 ZIP 備份的離線轉換（來源不變、目的地不可覆寫、頁面等價匯出） |
| `internal/web` | 路由分派、公開路由凍結、頁面占位符替換、靜態檔與 CSP |
| `cmd/vidora-mcp` | MCP stdio JSON-RPC 協定（工具清單、錯誤查詢、初始化） |
| `tests/frontend/run-all.ts` | 18 個案例：播放器續播封套、字幕引擎、字幕版面數學、首頁、登入與 Turnstile、管理台、章節、時區、更新提示、斷線續播、觀看活動回報、分享頁（owner／guest × 時區） |
| `tests/frontend/captions-layout-harness.ts` | 真實 Chrome 的 21 項字幕大小檢查：跨解析度、長字串／雙語、窄畫面、黑邊、ASS 變形、原生字幕與全螢幕可見範圍 |
| `tests/frontend/markup-contract.ts` | 靜態頁面與指令碼契約，包含「觀看者可見頁面不得出現觀看事件保存說明」（見 `AGENTS.md`） |

## API 描述文件（OpenAPI v3.2.1）

全部 HTTP API 共用一份 [OpenAPI 描述文件](../internal/openapi/openapi.yaml)（OAD）。程式透過 `go:embed` 內嵌此檔案，`GET /openapi.yaml` 公開提供相同內容。整合者可直接以此文件試串接任一端點。

新增或變更 API 時的維護流程、三道驗證關卡指令、破壞性變更提報清單格式，
見 [`specs/001-api-openapi-conformance/quickstart.md`](../specs/001-api-openapi-conformance/quickstart.md)。重點：

- 同一個提交 MUST 同步更新 `internal/openapi/openapi.yaml` 與端點清單
  （`internal/web/openapi_inventory_test.go`），關卡會自動攔漏。
- 行為調整僅限非破壞性；非破壞無法合規之處先列清單提報核准後，
  才修訂 `docs/migration/contract.md` 與守門測試。
- 描述說明文字以繁體中文撰寫；結構欄位名稱依 OAS 標準英文。

### 整合者試串接指引（SC-004 演練素材）

依描述文件即可試串接，建議順序（示範指令，`$BASE` 為部署根網址）：

```sh
BASE=http://127.0.0.1:8000
curl -fsS "$BASE/openapi.yaml" | cmp - internal/openapi/openapi.yaml
curl -fsS "$BASE/api/session"
```

第一條比較命令成功時沒有輸出。再用已授權的測試帳號與媒體，在本機核對錯誤封套、Range 部分內容的 HTTP 206 與 `Content-Range`。正式 SC-004 請依[驗收規格](../specs/001-api-openapi-conformance/spec.md)進行。

## AI 工具 API（/api/v1 與 MCP）

啟用 Google 登入後，使用者可以在工作區「帳號安全」建立個人 API 金鑰，或讓支援 MCP 授權的 AI 用戶端以 OAuth 2.1 取得權限，再透過 `/api/v1/*` 或 `/mcp` 存取 Vidora。預設唯讀。修改與付費 AI 需另行授權，付費操作每次都要提供同意、數量與原因。後台管理員可以另外取得 `vidora.admin`，權限與該帳號在後台一致。金鑰只存雜湊、每分鐘 60 次、可隨時撤銷。

詳見[用法與權限](ai-api.md)及[操作範圍、安全檢查與上線注意事項](api-coverage.md)。

## iPhone App 與推播通知

`ios/` 是 SwiftUI 原生 iPhone App（iOS 18 以上），預設連線 `https://t.shao.one`，可在 App 內改成其他 Vidora 伺服器（需 1.87.0 以上；直接播放 MP4 需 1.88.0）。提供 Google 登入、資料夾分類（新增、改名、移動、排序、封存與還原）、貼上連結或從其他 App「分享」匯入、播放（WebView）、AI 問答與小節、重新轉錄、候選翻譯比較後套用、字幕文字與時間微調、工作清單，以及轉錄完成或失敗時的推播通知。建置與上傳 TestFlight 的步驟見 [`ios/README.md`](../ios/README.md)。

### App 登入

App 以系統瀏覽器（`ASWebAuthenticationSession`）走既有的 Google 登入，搭配 PKCE：

1. `GET /auth/mobile/start?code_challenge=<S256>&code_challenge_method=S256&redirect_uri=vidora://auth/callback`：參數不符一律 `400`，`redirect_uri` 只接受這個固定值，伺服器不會導向其他網址。未啟用 Turnstile 時經登入限流後直接導向 Google（`prompt=select_account`）；啟用時設定 10 分鐘的 `vidora_mobile_login` cookie 並導向 `/login`，沿用既有登入頁與驗證。
2. `/auth/callback` 完成 Google 身分與允許名單驗證後**不設定網頁 cookie**，而是把新工作階段暫存在 `auth_ephemeral`（只存登入碼指紋、單次使用、2 分鐘有效），導回 `vidora://auth/callback?code=…`；取消或失敗時改帶 `error=cancelled|missing_code|not_allowed|failed`。
3. `POST /auth/mobile/token` `{code, code_verifier}`：經獨立的 `exchange` 登入限流，先消耗登入碼再驗證 PKCE，回傳 `{session_token, expires_at, email}`（`Cache-Control: no-store`）。任何失敗都回同一則 `400`。

App 之後以 `Cookie: vidora_session=<token>` 呼叫既有 API。App 的工作階段自 Google 登入成功起固定有效 30 天，會出現在「已登入裝置」並可撤銷。伺服器升級後，已安裝的 App 在下一次 Google 登入時會取得新的到期時間。已簽發的工作階段依原到期時間判定，網頁工作階段有效期為 8 小時。

### 推播通知（APNs）

轉錄工作（重新轉錄 `transcribe`，以及連結／分享匯入的完整處理 `pipeline`）**完成或失敗**時推播到擁有者的 iPhone，例如「轉錄完成：《影片標題》的字幕已可查看」；取消、其他工作類型不推播。標題最多 80 字並會經過 Apple 推播服務；點通知直接開啟該影片。發送在背景進行，每台裝置最多等待 10 秒，不重試，也不影響工作結果。APNs 回報 `410`、`BadDeviceToken`、`Unregistered` 或 `DeviceTokenNotForTopic` 的裝置會自動移除。

伺服器設定（四項都填或都不填；只填一部分或金鑰無法解析時拒絕啟動）：

```dotenv
VIDORA_APNS_KEY_ID=ABC123DEFG        # Apple Developer → Keys 建立的 APNs 金鑰 ID
VIDORA_APNS_TEAM_ID=3J24GFN36S       # 開發者 Team ID
VIDORA_APNS_TOPIC=one.shao.vidora    # App 的 Bundle ID
VIDORA_APNS_KEY_BASE64=<base64 -i AuthKey_ABC123DEFG.p8 | tr -d '\n'>
```

`.p8` 金鑰只能下載一次，請與其他機密一起保存，不要提交到 Git。`/api/config` 的 `push_available` 告訴 App 伺服器是否已設定推播；未設定時 App 照常使用，只是沒有通知。

- `PUT /api/push-device` `{token, environment}`：會員註冊或更新裝置（`token` 為 64–200 字元十六進位，`environment` 為 `production` 或 `development`），同一代碼重新註冊時改綁到目前帳號與工作階段；未設定 APNs 時回 `503`，訪客回 `403`。
- `DELETE /api/push-device` `{token}`：只會移除呼叫者自己的註冊；App 登出前先呼叫。
- 撤銷單一工作階段會移除該工作階段的註冊；登出所有裝置或管理員撤銷帳號工作階段會移除該帳號全部註冊；30 天未更新的註冊由定期維護清除；發送前會重新確認帳號仍在允許名單且不是訪客。

推播註冊存於 `push_devices`（schema v56）。安裝 1.87.0 映像並啟動時由既有自動遷移建立資料表，不需任何手動步驟；`candidate`／`draining` 角色仍不執行遷移。**回滾提醒**：資料庫升到 v56 後，1.86 以前的程式會因資料庫較新而拒絕啟動，回滾時需同時還原前版映像與升級前的資料備份。

## 發版與持續整合

[CI](../.github/workflows/ci.yml) 涵蓋 Go、PostgreSQL、前端與 API。[安全檢查](../.github/workflows/security.yml)和[容器建置檢查](../.github/workflows/container-security.yml)分別管理相依套件與映像的驗證。版本與執行條件以工作流程為準。涉及安全的回報依[安全政策](../.github/SECURITY.md)私下處理。

### 自動發版

1. 確認本次已授權公開發版。對照 `VERSION`、`internal/version/version.go`、`compose.yaml` 和 `docker/youtube-worker.yaml` 更新版號，在 `docs/releases/vX.Y.Z.md` 撰寫繁體中文說明。發版頁使用指向該 Tag 的完整連結。
2. 執行 `go test -count=1 ./internal/version` 和 `./scripts/check-compose.sh`。另核對下載服務使用同一版映像。檢查待提交檔案、PR 差異和目標分支，等該提交的檢查通過。
3. 合併到 `main` 會觸發 [Release](../.github/workflows/release.yml)。測試通過後由工作流程建立或驗證附註 Tag，透過 [Docker 發佈流程](../.github/workflows/docker-publish.yml) 建置、驗證並發佈 AMD64 和 ARM64 映像，最後建立 GitHub Release。另有 `main` 映像工作，單看它成功無法確認版本已發佈。
4. 用 `gh release view "v$(cat VERSION)"` 讀回正式版本。比對 Tag 指向的提交與合併提交，確認 Release 和版本映像完成。若中途失敗，先核對失敗步驟與 Tag 目標，保留既有 Tag。正式站是否採用該版本另行確認。

維護自己的分支版本時，先在 Docker Hub 準備 `vidora` 儲存庫，再由維護者將 `DOCKERHUB_USERNAME` 及可寫入的 `DOCKERHUB_TOKEN` 放進 GitHub Actions 的機密設定。僅本機建置可用 `docker build -t vidora:local .`，不需要推送映像。
