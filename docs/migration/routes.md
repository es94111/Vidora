# 路由與分派契約（Python 版凍結基準）

本文件凍結 Vidora HTTP 介面在遷移前的**實際**分派行為，作為 Go 重寫（PR-05～PR-08）
與前後端契約測試（PR-09）的唯一依據。自 PR-13 起它只是**凍結的 Python 基準紀錄**，
不再隨 Go 程式更新。

| 項目 | 值 |
| --- | --- |
| 基準版本 | v1.42.1（commit `53d61b5`） |
| 分派來源 | `vidora/server.py`、`vidora/admin_routes.py`、`vidora/share_routes.py` |
| 原產生器 | `scripts/export_routes.py`（PR-13 已隨 Python 程式移除） |
| 現行守門 | `internal/web/public_route_freeze_test.go`＋`tests/fixtures/public_routes.json` |
| 重新產生 | 不可；生成器已移除，本文件內容自此凍結 |

> 兩個生成區塊（路由索引、分派鏈）是 `scripts/export_routes.py` 當初從 AST 取出的
> **凍結輸出**，請勿手改，以保存遷移基準；生成器與 `--check` 已在 PR-13 移除。段落外的
> 說明文字由人工維護。路由變動的實際守門見 §6。

> 現行契約差異（v1.123.0）：內建 Docker 更新與 Cloudflare Tunnel 已移除。
> `/api/admin` 和 `/api/v1/admin` 下的 `updates`、`updates/check`、`updates/install`、
> `tunnel`、`backups`、`restic`、`gdrive` 及各自的子路徑已退役。MEGA S4 保留儲存操作，
> 退役的 `megas4/backup` 只用於上傳網站備份。下方生成內容保留為 Python 遷移時點的紀錄。

## 1. 為什麼需要這份文件

Vidora 沒有路由表。每個 `do_*` 方法都是一條**依序求值**的 `if` 條件鏈，所以：

- 同一條路徑的授權要求，取決於它排在 `_require_api_access()`（server.py:2160）
  之前還是之後——不是取決於路徑長相。
- 參數化路由靠 `match = re.fullmatch(...)` + `if match:` 的慣用寫法前綴比對，
  沒有集中登錄，難以用肉眼窮舉。
- 兩條路徑若條件重疊，**先命中者勝**；Go 版若改用 `http.ServeMux` 或路由庫，
  必須顯式保留這個優先順序，否則行為會改變。

因此把條件鏈機械化匯出，讓「Go 版是否等價」可以用 diff 驗證，而不是靠人工比對字串。

## 2. 全域請求管線

請求進入分派鏈之前，會依序經過以下幾層。Go 版必須逐層等價實作，這是 PR-06 的驗收重點。

### 2.1 裝飾器層（server.py:1637、1649）

| 裝飾器 | 套用對象 | 行為 |
| --- | --- | --- |
| `@_ai_request_context` | `do_POST`、`do_PUT` | 路徑以 `/s/` 開頭時直接放行；否則以 `re.match(r"/api/videos/([^/]+)/([^/]+)")` 取 `video_id` / `operation`，無命中時 `operation = path[:200]`，再以 `usage.context(owner, operation, video_id)` 包住整個請求 |
| `@_mutation_request` | `do_POST`、`do_PUT`、`do_DELETE` | 取 `backups.mutation_guard()` 全域寫入鎖；**兩個例外不取鎖**：`/api/admin/backups` 與 `/api/admin/backups/*`（避免 operations→snapshot 反向鎖序），以及 `re.fullmatch(r"/api/videos/[^/]+/uploads(?:/[^/]+)?")`（避免慢速分片上傳卡住所有寫入） |

`do_GET` 與 `do_HEAD` 沒有裝飾器，因此讀取路徑不取寫入鎖。

### 2.2 授權檢查點

`_require_api_access()`（server.py:2160）是**唯一**的 API 授權閘門，語意為：

1. `auth.enabled()` 為假（未設定 Google 登入的部署）→ 直接放行，不檢查 session。
   **這是刻意行為**：單機／自架部署沒有登入設定時仍須可用。
2. 沒有有效 session cookie → `401`，訊息「請先使用已授權的 Google 帳號登入。」
3. `membership.api_allowed(email, method, path)` 為假 → `403`，訊息「登入訪客目前只能使用個人分享觀看紀錄與帳號安全功能。」

檢查點在分派鏈中的位置決定了誰是公開路徑。目前公開（排在檢查點之前）的是：
`/auth/google`、`/auth/callback`、`/api/app-version`、`/api/auth/config`、`/api/session`、
`/api/user/sessions`、`/api/user/login-activity`、`/s/*` 與靜態頁面。
其餘 `/api/*` 全部在檢查點之後。

訪客（`membership.role(email) == "guest"`）的完整白名單（membership.py:48-56）：

| 方法 | 路徑 |
| --- | --- |
| GET | `/api/user/history` |
| GET | `/api/user/sessions` |
| GET | `/api/user/login-activity` |
| POST | `/auth/logout` |
| POST | `/api/user/sessions/revoke-others` |
| DELETE | `/api/user/sessions/<32 位小寫十六進位>`（`re.fullmatch`） |

不在白名單的請求一律 `403`。管理員能力另外由 `access.endpoint_capability(method, suffix)`
決定（見 2.5）。

### 2.3 同源（CSRF）檢查

`transport.same_origin(headers, request_origin)`（transport.py:134）的判定順序：

1. `Sec-Fetch-Site` 存在且不是 `same-origin` / `none` → 拒絕。
2. `Origin` 標頭出現多次 → 拒絕。
3. 沒有 `Origin` → **放行**（非瀏覽器客戶端，例如 CLI 與測試）。
4. `Origin` 與推導出的請求來源不符 → 拒絕。

失敗時回應 `403`，訊息「跨來源修改要求已拒絕。」

套用位置：`do_POST` / `do_PUT` / `do_DELETE` 的所有狀態變更分支，加上 `share_routes._public_share`
的 POST 與 DELETE。**`POST /auth/google` 是更嚴格的例外**：它要求 `Origin` 標頭必須存在
（server.py:2520），缺少時直接 `403`，訊息「登入要求必須來自同一來源。」

### 2.4 速率限制

`_rate_limit(category, key=None, path=None)`（server.py:2059）呼叫 `rate_limits.admit(...)`，
金鑰預設為 `self._owner()`，並附上 peer IP 與 `"<METHOD> <path>"`。超限時回應：

- 狀態 `429`
- 標頭 `Retry-After: <秒>`、`Cache-Control: no-store`、`Connection: close`
- 主體 `{"error": "請求過於頻繁，請稍後再試。", "retry_after": <秒>}`

登入流程另用 `login_limits.admit(ip, phase)`（`_login_admission`，server.py:2038）；超限時
`phase == "callback"` 回 HTML 頁面、其餘回 JSON，同樣帶 `Retry-After` 並設 `Cache-Control: no-store`。

管理員路由使用 `category = "admin"`，在 `_admin_api` 內先於能力檢查執行。

### 2.5 管理員能力

`admin_routes._admin_api`（admin_routes.py:35）自行完成授權，不依賴 2.2 的檢查點：

1. 沒有 session → `401`
2. `_rate_limit("admin", ...)` → 超限 `429`
3. `access.endpoint_capability(method, suffix)` 不允許 → `403`
4. 交給 `_admin_get`（GET）或 `_admin_write` / `_admin_upload_backup` / `_admin_test_transcription`
   （POST/PUT/DELETE）

因此 `/api/admin/*` 的授權結果只取決於 `access.endpoint_capability`，路由索引的「授權」欄
即記錄此函式的結果；帶正規表示式群組的路徑無法靜態解析，標為「管理員 capability（多值）」。

### 2.6 回應格式

- JSON：`self._json(status, payload)`，`Content-Type: application/json; charset=utf-8`。
- 錯誤：`self._error(status, message)`，主體固定為 `{"error": "<訊息>"}`；部分端點額外附
  `retry_after` 或 `error_id`。
- HTML 錯誤頁（登入流程）：`self._send_html(status, html)`，需保留 `<title>` 與返回登入頁的連結。

## 3. 路由索引

每列是一個**可獨立呼叫的端點**；同一路徑的多方法分開列出。`授權` 欄說明通過 2.2 檢查點之後
還需要什麼。

<!-- BEGIN ROUTE INDEX (凍結的 Python 基準輸出，請勿手改) -->
#### `vidora/server.py`

| 方法 | 路徑樣式 | 授權 | 行 |
| --- | --- | --- | --- |
| GET | `/api/app-version` | 公開 | 2183 |
| GET | `/s/` | 分享 token + Cookie | 2186 |
| GET | `/` | 公開 | 2188 |
| GET | `/workspace`、`/workspace/` | 公開 | 2190 |
| GET | `/history`、`/history/` | 公開 | 2197 |
| GET | `/login`、`/login/` | 公開 | 2201 |
| GET | `/admin`、`/admin/` | 公開 | 2205 |
| GET | `/api/admin/`、`/api/admin` | 管理員 capability | 2207 |
| GET | `/static/index.html` | 公開 | 2209 |
| GET | `/static/login.html` | 公開 | 2216 |
| GET | `/static/` | 公開 | 2218 |
| GET | `/auth/google` | 公開 | 2220 |
| GET | `/auth/callback` | 公開 | 2222 |
| GET | `/api/auth/config` | 公開 | 2224 |
| GET | `/api/session` | 公開 | 2230 |
| GET | `/api/user/sessions` | 公開 | 2232 |
| GET | `/api/user/login-activity` | 公開 | 2234 |
| GET | `/api/user/history` | 登入 Session | 2238 |
| GET | `/api/config` | 登入 Session | 2240 |
| GET | `/api/videos/([^/]+)/shares` | 登入 Session | 2260 |
| GET | `/api/folders/([^/]+)/shares` | 登入 Session | 2263 |
| GET | `/api/folders` | 登入 Session | 2265 |
| GET | `/api/videos/move-undos` | 登入 Session | 2269 |
| GET | `/api/folders/([^/]+)/order` | 登入 Session | 2272 |
| GET | `/api/videos` | 登入 Session | 2277 |
| GET | `/api/languages` | 登入 Session | 2279 |
| GET | `/api/lexicon` | 登入 Session | 2285 |
| GET | `/api/correction-lexicon` | 登入 Session | 2287 |
| GET | `/api/jobs` | 登入 Session | 2289 |
| GET | `/api/jobs/([^/]+)/logs` | 登入 Session | 2293 |
| GET | `/api/jobs/([^/]+)` | 登入 Session | 2296 |
| GET | `/api/videos/([^/]+)/chapters(?:/(revisions))?` | 登入 Session | 2300 |
| GET | `/api/videos/([^/]+)/subtitle-layouts(?:/(active))?` | 登入 Session | 2308 |
| GET | `/api/videos/([^/]+)/translation-previews/([^/]+)` | 登入 Session | 2332 |
| GET | `/api/videos/([^/]+)/job` | 登入 Session | 2340 |
| GET | `/api/videos/([^/]+)/uploads/([^/]+)` | 登入 Session | 2345 |
| GET | `/api/videos/([^/]+)/playback` | 登入 Session | 2348 |
| GET | `/api/videos/([^/]+)/storyboards` | 登入 Session | 2354 |
| GET | `/api/videos/([^/]+)` | 登入 Session | 2360 |
| GET | `/api/chat/generations/([^/]+)` | 登入 Session | 2370 |
| GET | `/api/videos/([^/]+)/chat` | 登入 Session | 2375 |
| GET | `/api/videos/([^/]+)/reading-versions` | 登入 Session | 2383 |
| GET | `/api/videos/([^/]+)/subtitle-revisions` | 登入 Session | 2396 |
| GET | `/api/videos/([^/]+)/subtitle-revisions/([^/]+)` | 登入 Session | 2406 |
| GET | `/api/videos/([^/]+)/subtitle-layout/(active|history)` | 登入 Session | 2413 |
| GET | `/api/videos/([^/]+)/reading` | 登入 Session | 2422 |
| GET | `/api/videos/([^/]+)/exports/([^/]+)` | 登入 Session | 2436 |
| GET | `/api/videos/([^/]+)/bundle` | 登入 Session | 2439 |
| GET | `/api/videos/([^/]+)/download` | 登入 Session | 2444 |
| GET | `/api/videos/([^/]+)/captions` | 登入 Session | 2447 |
| GET | `/media/([^/]+)/playback/([0-9a-f]{64})\\.webm` | 登入 Session | 2499 |
| GET | `/media/([^/]+)/storyboards/([0-9a-f]{64})\\.jpg` | 登入 Session | 2505 |
| GET | `/media/([^/]+)` | 登入 Session | 2511 |
| POST | `/auth/google` | 公開 | 2519 |
| POST | `/s/` | 分享 token + Cookie | 2533 |
| POST | `/api/admin/`、`/api/admin` | 管理員 capability | 2535 |
| POST | `/auth/logout` | 登入 Session | 2537 |
| POST | `/api/videos/([^/]+)/watch` | 登入 Session | 2563 |
| POST | `/api/videos/([^/]+)/chapters/generate` | 登入 Session | 2566 |
| POST | `/api/user/sessions/revoke-others` | 登入 Session | 2568 |
| POST | `/api/videos/([^/]+)/shares` | 登入 Session | 2571 |
| POST | `/api/folders/([^/]+)/shares` | 登入 Session | 2574 |
| POST | `/api/videos/move-undos/([^/]+)/undo` | 登入 Session | 2577 |
| POST | `/api/videos/move` | 登入 Session | 2584 |
| POST | `/api/folders` | 登入 Session | 2590 |
| POST | `/api/videos` | 登入 Session | 2594 |
| POST | `/api/videos/import-url` | 登入 Session | 2602 |
| POST | `/api/videos/import-url/confirm` | 登入 Session | 2604 |
| POST | `/api/videos/import-url/cancel` | 登入 Session | 2606 |
| POST | `/api/videos/([^/]+)/uploads` | 登入 Session | 2609 |
| POST | `/api/videos/([^/]+)/uploads/([^/]+)/complete` | 登入 Session | 2612 |
| POST | `/api/videos/([^/]+)/subtitle-layouts/(preview|apply|restore)` | 登入 Session | 2615 |
| POST | `/api/videos/([^/]+)/translation-previews/([^/]+)/apply` | 登入 Session | 2623 |
| POST | `/api/videos/([^/]+)/process` | 登入 Session | 2653 |
| POST | `/api/videos/([^/]+)/subtitles/preview` | 登入 Session | 2678 |
| POST | `/api/videos/([^/]+)/subtitle-layout/(preview|apply|restore)` | 登入 Session | 2681 |
| POST | `/api/videos/([^/]+)/reading` | 登入 Session | 2689 |
| POST | `/api/videos/([^/]+)/refetch` | 登入 Session | 2703 |
| POST | `/api/videos/([^/]+)/embed-captions` | 登入 Session | 2706 |
| POST | `/api/videos/([^/]+)/translation-cues/merge` | 登入 Session | 2709 |
| POST | `/api/videos/([^/]+)/translation-cues/([0-9]+)/split` | 登入 Session | 2725 |
| POST | `/api/videos/([^/]+)/transcript` | 登入 Session | 2739 |
| POST | `/api/videos/([^/]+)/transcribe` | 登入 Session | 2770 |
| POST | `/api/videos/([^/]+)/translate` | 登入 Session | 2773 |
| POST | `/api/videos/([^/]+)/ask` | 登入 Session | 2776 |
| POST | `/api/videos/([^/]+)/jobs` | 登入 Session | 2779 |
| POST | `/api/chat/generations/([^/]+)/cancel` | 登入 Session | 2782 |
| POST | `/api/jobs/([^/]+)/(retry|cancel)` | 登入 Session | 2788 |
| PUT | `/api/admin/`、`/api/admin` | 管理員 capability | 2800 |
| PUT | `/api/videos/([^/]+)/shares/([^/]+)` | 登入 Session | 2805 |
| PUT | `/api/folders/([^/]+)/shares/([^/]+)` | 登入 Session | 2808 |
| PUT | `/api/videos/([^/]+)/chapters` | 登入 Session | 2811 |
| PUT | `/api/folders/([^/]+)/order` | 登入 Session | 2814 |
| PUT | `/api/lexicon` | 登入 Session | 2826 |
| PUT | `/api/correction-lexicon` | 登入 Session | 2843 |
| PUT | `/api/folders/([^/]+)` | 登入 Session | 2861 |
| PUT | `/api/videos/([^/]+)/subtitles` | 登入 Session | 2870 |
| PUT | `/api/videos/([^/]+)/language` | 登入 Session | 2873 |
| PUT | `/api/videos/([^/]+)/translation-cues/([0-9]+)` | 登入 Session | 2885 |
| PUT | `/api/videos/([^/]+)/transcript/([0-9]+)` | 登入 Session | 2901 |
| PUT | `/api/videos/([^/]+)/media` | 登入 Session | 2919 |
| PUT | `/api/videos/([^/]+)/uploads/([^/]+)` | 登入 Session | 2922 |
| PUT | `/api/videos/([^/]+)` | 登入 Session | 2925 |
| DELETE | `/s/` | 分享 token + Cookie | 2962 |
| DELETE | `/api/admin/`、`/api/admin` | 管理員 capability | 2964 |
| DELETE | `/api/user/sessions/([0-9a-fA-F]{32})` | 登入 Session | 2969 |
| DELETE | `/api/videos/([^/]+)/shares/([^/]+)` | 登入 Session | 2972 |
| DELETE | `/api/folders/([^/]+)/shares/([^/]+)` | 登入 Session | 2975 |
| DELETE | `/api/videos/([^/]+)/chat` | 登入 Session | 2978 |
| DELETE | `/api/videos/([^/]+)/uploads/([^/]+)` | 登入 Session | 2987 |
| DELETE | `/api/folders/([^/]+)` | 登入 Session | 2990 |
| DELETE | `/api/videos/([^/]+)` | 登入 Session | 2993 |

#### `vidora/admin_routes.py`

| 方法 | 路徑樣式 | 授權 | 行 |
| --- | --- | --- | --- |
| POST | `/api/admin/backups/upload` | `backups.write` | 82 |
| POST | `/api/admin/services/([^/]+)/test-transcription` | 管理員 capability（依路徑） | 85 |
| GET | `/api/admin/activity` | exports.read（另需 full admin） | 100 |
| GET | `/api/admin/activity/watch/([^/]+)/events` | 管理員 capability（依路徑） | 103 |
| GET | `/api/admin/membership/settings` | `users.read` | 105 |
| GET | `/api/admin/users/([^/]+)/shares` | 管理員 capability（依路徑） | 110 |
| GET | `/api/admin/alerts/settings` | `settings.read` | 120 |
| GET | `/api/admin/api-rate-limits` | `settings.read` | 120 |
| GET | `/api/admin/backups/settings` | `settings.read` | 120 |
| GET | `/api/admin/budgets` | `budgets.read` | 120 |
| GET | `/api/admin/health` | `health.read` | 120 |
| GET | `/api/admin/login-rate-limit` | `settings.read` | 120 |
| GET | `/api/admin/overview` | `overview.read` | 120 |
| GET | `/api/admin/retention` | `settings.read` | 120 |
| GET | `/api/admin/transcription-retries` | `settings.read` | 120 |
| GET | `/api/admin/updates` | `updates.read` | 120 |
| GET | `/api/admin/web-search` | `settings.read` | 120 |
| GET | `/api/admin/alerts` | `alerts.read` | 125 |
| GET | `/api/admin/backups` | `backups.read` | 125 |
| GET | `/api/admin/keys` | `keys.read` | 125 |
| GET | `/api/admin/pricing` | `pricing.read` | 125 |
| GET | `/api/admin/services` | `services.read` | 125 |
| GET | `/api/admin/users` | `users.read` | 125 |
| GET | `/api/admin/pricing/catalog` | `pricing.read` | 130 |
| GET | `/api/admin/usage` | `usage.read` | 132 |
| GET | `/api/admin/errors` | `errors.read` | 132 |
| GET | `/api/admin/audit` | `audit.read` | 132 |
| GET | `/api/admin/jobs` | `jobs.read` | 132 |
| GET | `/api/admin/costs` | `costs.read` | 134 |
| GET | `/api/admin/quality` | `quality.read` | 142 |
| GET | `/api/admin/backups/([^/]+)/download` | 管理員 capability（依路徑） | 145 |
| GET | `/api/admin/jobs/([^/]+)/logs` | 管理員 capability（依路徑） | 148 |
| GET | `/api/admin/export/(usage|errors|audit|activity)` | 管理員 capability（依路徑） | 151 |
| POST | `/api/admin/membership/settings` | `users.write` | 247 |
| POST | `/api/admin/users/([^/]+)/shares/([^/]+)/revoke` | 管理員 capability（依路徑） | 250 |
| POST | `/api/admin/updates/check`、`/api/admin/updates/install` | `updates.write` | 254 |
| PUT | `/api/admin/login-rate-limit` | `settings.write` | 256 |
| PUT | `/api/admin/api-rate-limits` | `settings.write` | 258 |
| PUT | `/api/admin/web-search` | `settings.write` | 260 |
| PUT | `/api/admin/transcription-retries` | `settings.write` | 262 |
| PUT | `/api/admin/alerts/settings` | `settings.write` | 264 |
| PUT | `/api/admin/backups/settings` | `settings.write` | 264 |
| PUT | `/api/admin/budgets` | `budgets.write` | 264 |
| POST | `/api/admin/backups` | `backups.write` | 268 |
| POST | `/api/admin/backups/([^/]+)/restore` | 管理員 capability（依路徑） | 271 |
| POST | `/api/admin/pricing` | `pricing.write` | 273 |
| POST | `/api/admin/pricing/sync` | `pricing.write` | 275 |
| 未標示 | `/api/admin/(alerts|pricing|backups)/([^/]+)(/validate)?` | 管理員 capability（依路徑） | 281 |
| POST | `/api/admin/users` | `users.write` | 292 |
| POST | `/api/admin/services` | `services.write` | 292 |
| POST | `/api/admin/keys` | `keys.write` | 292 |
| PUT | `/api/admin/retention` | `settings.write` | 295 |
| POST | `/api/admin/retention/cleanup` | `settings.write` | 299 |
| PUT | `/api/admin/(users|services|keys|errors)/([^/]+)` | 管理員 capability（依路徑） | 302 |
| DELETE | `/api/admin/(users|services|keys|errors)/([^/]+)` | 管理員 capability（依路徑） | 309 |
| POST | `/api/admin/users/([^/]+)/revoke-sessions` | 管理員 capability（依路徑） | 313 |
| POST | `/api/admin/services/([^/]+)/test` | 管理員 capability（依路徑） | 316 |
| POST | `/api/admin/services/models` | `services.write` | 318 |
| POST | `/api/admin/jobs/([^/]+)/(retry|cancel)` | 管理員 capability（依路徑） | 321 |

#### `vidora/share_routes.py`

| 方法 | 路徑樣式 | 授權 | 行 |
| --- | --- | --- | --- |
| GET | `/s/{token}/login`、`/s/{token}/login/` | 分享 token + Cookie | 457 |
| GET | `/s/{token}/info` | 分享 token + Cookie | 464 |
| GET | `/s/{token}/viewer` | 分享 token + Cookie | 466 |
| POST | `/s/{token}/google` | 分享 token + Cookie | 468 |
| POST | `/s/{token}/code` | 分享 token + Cookie | 470 |
| POST | `/s/{token}/open` | 分享 token + Cookie | 473 |
| POST | `/s/{token}/watch` | 分享 token + Cookie | 475 |
| POST | `/s/{token}/videos/([A-Za-z0-9-]+)/watch` | 分享 token + Cookie | 478 |
| GET/POST | `/s/{token}/progress` | 分享 token + Cookie | 480 |
| GET | `/s/{token}/status` | 分享 token + Cookie | 482 |
| GET | `/s/{token}/view` | 分享 token + Cookie | 485 |
| GET | `/s/{token}/videos` | 分享 token + Cookie | 490 |
| GET/DELETE | `/s/{token}/ai` | 分享 token + Cookie | 492 |
| POST | `/s/{token}/ai` | 分享 token + Cookie | 494 |
| POST | `/s/{token}/ai/stop` | 分享 token + Cookie | 496 |
| GET | `/s/{token}/videos/([A-Za-z0-9-]+)(?:/(media|playback(?:/[0-9a-f]{64}\.webm)?|status|progress|ai|ai/stop|storyboards(?:/[0-9a-f]{64}\.jpg)?|captions/(?:original|translated|bilingual)\.vtt))?` | 分享 token + Cookie | 499 |
| GET/POST | `/s/{token}/videos/([A-Za-z0-9-]+)(?:/(media|playback(?:/[0-9a-f]{64}\.webm)?|status|progress|ai|ai/stop|storyboards(?:/[0-9a-f]{64}\.jpg)?|captions/(?:original|translated|bilingual)\.vtt))?` | 分享 token + Cookie | 503 |
| GET/DELETE | `/s/{token}/videos/([A-Za-z0-9-]+)(?:/(media|playback(?:/[0-9a-f]{64}\.webm)?|status|progress|ai|ai/stop|storyboards(?:/[0-9a-f]{64}\.jpg)?|captions/(?:original|translated|bilingual)\.vtt))?` | 分享 token + Cookie | 505 |
| POST | `/s/{token}/videos/([A-Za-z0-9-]+)(?:/(media|playback(?:/[0-9a-f]{64}\.webm)?|status|progress|ai|ai/stop|storyboards(?:/[0-9a-f]{64}\.jpg)?|captions/(?:original|translated|bilingual)\.vtt))?` | 分享 token + Cookie | 507 |
| GET | `/s/{token}/playback` | 分享 token + Cookie | 525 |
| GET | `/s/{token}/playback/([0-9a-f]{64})\.webm` | 分享 token + Cookie | 528 |
| GET | `/s/{token}/storyboards(?:/([0-9a-f]{64})\.jpg)?` | 分享 token + Cookie | 531 |
| GET | `/s/{token}/media` | 分享 token + Cookie | 533 |
| GET | `/s/{token}/captions/original.vtt`、`/s/{token}/captions/translated.vtt`、`/s/{token}/captions/bilingual.vtt` | 分享 token + Cookie | 535 |
<!-- END ROUTE INDEX -->

## 4. 分派鏈

以下依檔案與原始碼順序列出**每一條**分派條件，包含公開路徑與守衛語句。`#` 為該檔案內的
第幾條條件，`行` 為原始碼行號，`處理器` 為命中的分支入口。Go 版的分派器必須保持相同的
求值順序。

<!-- BEGIN DISPATCH CHAIN (凍結的 Python 基準輸出，請勿手改) -->
#### `vidora/server.py`（119 條分派條件）

| 序 | 行 | 方法 | 分派條件 | 進入的處理 |
| --- | --- | --- | --- | --- |
| 1 | 2183 | GET | `path == '/api/app-version'` | `from .updates import client_build` |
| 2 | 2186 | GET | `path.startswith('/s/')` | `self._public_share` |
| 3 | 2188 | GET | `path == '/'` | `self._static` |
| 4 | 2190 | GET | `path in {'/workspace', '/workspace/'}` | `user = auth.read_session` |
| 5 | 2197 | GET | `path in {'/history', '/history/'}` | `if auth.enabled` |
| 6 | 2201 | GET | `path in {'/login', '/login/'}` | `if not auth.enabled` |
| 7 | 2205 | GET | `path in {'/admin', '/admin/'}` | `self._static` |
| 8 | 2207 | GET | `path.startswith('/api/admin/') or path == '/api/admin'` | `self._admin_api` |
| 9 | 2209 | GET | `path == '/static/index.html'` | `user = auth.read_session` |
| 10 | 2216 | GET | `path == '/static/login.html'` | `self._redirect` |
| 11 | 2218 | GET | `path.startswith('/static/')` | `self._static` |
| 12 | 2220 | GET | `path == '/auth/google'` | `self._start_google_login` |
| 13 | 2222 | GET | `path == '/auth/callback'` | `self._google_callback` |
| 14 | 2224 | GET | `path == '/api/auth/config'` | `try: config = auth.turnstile_config` |
| 15 | 2230 | GET | `path == '/api/session'` | `self._json` |
| 16 | 2232 | GET | `path == '/api/user/sessions'` | `self._user_sessions_list` |
| 17 | 2234 | GET | `path == '/api/user/login-activity'` | `self._user_login_activity` |
| 18 | 2236 | GET | `(path.startswith('/api/') or path.startswith('/media/')) and (not self._require_api_access())` | `return` |
| 19 | 2238 | GET | `path == '/api/user/history'` | `self._user_history` |
| 20 | 2240 | GET | `path == '/api/config'` | `search_status = search.status` |
| 21 | 2260 | GET | `re.fullmatch('/api/videos/([^/]+)/shares', path)` | `self._share_management` |
| 22 | 2263 | GET | `re.fullmatch('/api/folders/([^/]+)/shares', path)` | `self._folder_share_management` |
| 23 | 2265 | GET | `path == '/api/folders'` | `archived = query.get` |
| 24 | 2269 | GET | `path == '/api/videos/move-undos'` | `self._json` |
| 25 | 2272 | GET | `re.fullmatch('/api/folders/([^/]+)/order', path)` | `try: return self._json` |
| 26 | 2277 | GET | `path == '/api/videos'` | `self._library_videos` |
| 27 | 2279 | GET | `path == '/api/languages'` | `self._json` |
| 28 | 2285 | GET | `path == '/api/lexicon'` | `self._json` |
| 29 | 2287 | GET | `path == '/api/correction-lexicon'` | `self._json` |
| 30 | 2289 | GET | `path == '/api/jobs'` | `active_only = query.get` |
| 31 | 2293 | GET | `re.fullmatch('/api/jobs/([^/]+)/logs', path)` | `self._job_logs` |
| 32 | 2296 | GET | `re.fullmatch('/api/jobs/([^/]+)', path)` | `job = store.get_processing_job` |
| 33 | 2300 | GET | `re.fullmatch('/api/videos/([^/]+)/chapters(?:/(revisions))?', path)` | `video_id, history = match.groups` |
| 34 | 2308 | GET | `re.fullmatch('/api/videos/([^/]+)/subtitle-layouts(?:/(active))?', path)` | `video_id, active_suffix = match.groups` |
| 35 | 2332 | GET | `re.fullmatch('/api/videos/([^/]+)/translation-previews/([^/]+)', path)` | `video_id, preview_id = match.groups` |
| 36 | 2340 | GET | `re.fullmatch('/api/videos/([^/]+)/job', path)` | `if not self._video` |
| 37 | 2345 | GET | `re.fullmatch('/api/videos/([^/]+)/uploads/([^/]+)', path)` | `self._upload_status` |
| 38 | 2348 | GET | `re.fullmatch('/api/videos/([^/]+)/playback', path)` | `video = self._video` |
| 39 | 2354 | GET | `re.fullmatch('/api/videos/([^/]+)/storyboards', path)` | `video = self._video` |
| 40 | 2360 | GET | `re.fullmatch('/api/videos/([^/]+)', path)` | `video = self._video` |
| 41 | 2370 | GET | `re.fullmatch('/api/chat/generations/([^/]+)', path)` | `generation = store.get_chat_generation` |
| 42 | 2375 | GET | `re.fullmatch('/api/videos/([^/]+)/chat', path)` | `video_id = match.group` |
| 43 | 2383 | GET | `re.fullmatch('/api/videos/([^/]+)/reading-versions', path)` | `video_id = match.group` |
| 44 | 2396 | GET | `re.fullmatch('/api/videos/([^/]+)/subtitle-revisions', path)` | `video_id = match.group` |
| 45 | 2406 | GET | `re.fullmatch('/api/videos/([^/]+)/subtitle-revisions/([^/]+)', path)` | `video_id, version_id = match.groups` |
| 46 | 2413 | GET | `re.fullmatch('/api/videos/([^/]+)/subtitle-layout/(active\|history)', path)` | `video_id, action = match.groups` |
| 47 | 2422 | GET | `re.fullmatch('/api/videos/([^/]+)/reading', path)` | `video = self._video` |
| 48 | 2436 | GET | `re.fullmatch('/api/videos/([^/]+)/exports/([^/]+)', path)` | `self._serve_export` |
| 49 | 2439 | GET | `re.fullmatch('/api/videos/([^/]+)/bundle', path)` | `kind =` |
| 50 | 2444 | GET | `re.fullmatch('/api/videos/([^/]+)/download', path)` | `self._serve_media` |
| 51 | 2447 | GET | `re.fullmatch('/api/videos/([^/]+)/captions', path)` | `video = self._video` |
| 52 | 2499 | GET | `re.fullmatch('/media/([^/]+)/playback/([0-9a-f]{64})\\.webm', path)` | `video = self._video` |
| 53 | 2505 | GET | `re.fullmatch('/media/([^/]+)/storyboards/([0-9a-f]{64})\\.jpg', path)` | `video = self._video` |
| 54 | 2511 | GET | `re.fullmatch('/media/([^/]+)', path)` | `self._serve_media` |
| 55 | 2519 | POST | `path == '/auth/google'` | `if not self.headers.get` |
| 56 | 2520 | POST | `not self.headers.get('Origin') or not self._require_same_origin()` | **守衛** 同源檢查：未通過即回 403 並結束請求 |
| 57 | 2533 | POST | `path.startswith('/s/')` | `self._public_share` |
| 58 | 2535 | POST | `path.startswith('/api/admin/') or path == '/api/admin'` | `self._admin_api` |
| 59 | 2537 | POST | `path == '/auth/logout'` | `if not self._require_api_access` |
| 60 | 2538 | POST | `not self._require_api_access() or not self._require_same_origin()` | **守衛** 授權檢查點：未通過即回 401/403 並結束請求 |
| 61 | 2559 | POST | `not self._require_api_access() or not self._require_same_origin()` | **守衛** 授權檢查點：未通過即回 401/403 並結束請求 |
| 62 | 2563 | POST | `re.fullmatch('/api/videos/([^/]+)/watch', path)` | `self._watch_activity` |
| 63 | 2566 | POST | `re.fullmatch('/api/videos/([^/]+)/chapters/generate', path)` | `self._generate_chapters` |
| 64 | 2568 | POST | `path == '/api/user/sessions/revoke-others'` | `self._user_revoke_other_sessions` |
| 65 | 2571 | POST | `re.fullmatch('/api/videos/([^/]+)/shares', path)` | `self._share_management` |
| 66 | 2574 | POST | `re.fullmatch('/api/folders/([^/]+)/shares', path)` | `self._folder_share_management` |
| 67 | 2577 | POST | `re.fullmatch('/api/videos/move-undos/([^/]+)/undo', path)` | `try: return self._json` |
| 68 | 2584 | POST | `path == '/api/videos/move'` | `body = self._body` |
| 69 | 2590 | POST | `path == '/api/folders'` | `body = self._body` |
| 70 | 2594 | POST | `path == '/api/videos'` | `body = self._body` |
| 71 | 2602 | POST | `path == '/api/videos/import-url'` | `self._import_video_url` |
| 72 | 2604 | POST | `path == '/api/videos/import-url/confirm'` | `self._confirm_playlist_import` |
| 73 | 2606 | POST | `path == '/api/videos/import-url/cancel'` | `self._cancel_playlist_import` |
| 74 | 2609 | POST | `re.fullmatch('/api/videos/([^/]+)/uploads', path)` | `self._create_upload` |
| 75 | 2612 | POST | `re.fullmatch('/api/videos/([^/]+)/uploads/([^/]+)/complete', path)` | `self._complete_upload` |
| 76 | 2615 | POST | `re.fullmatch('/api/videos/([^/]+)/subtitle-layouts/(preview\|apply\|restore)', path)` | `video_id, action = match.groups` |
| 77 | 2623 | POST | `re.fullmatch('/api/videos/([^/]+)/translation-previews/([^/]+)/apply', path)` | `video_id, preview_id = match.groups` |
| 78 | 2653 | POST | `re.fullmatch('/api/videos/([^/]+)/process', path)` | `video = self._video` |
| 79 | 2678 | POST | `re.fullmatch('/api/videos/([^/]+)/subtitles/preview', path)` | `self._subtitle_batch` |
| 80 | 2681 | POST | `re.fullmatch('/api/videos/([^/]+)/subtitle-layout/(preview\|apply\|restore)', path)` | `video_id, action =` |
| 81 | 2689 | POST | `re.fullmatch('/api/videos/([^/]+)/reading', path)` | `video = self._video` |
| 82 | 2703 | POST | `re.fullmatch('/api/videos/([^/]+)/refetch', path)` | `self._refetch_video` |
| 83 | 2706 | POST | `re.fullmatch('/api/videos/([^/]+)/embed-captions', path)` | `self._embed_captions` |
| 84 | 2709 | POST | `re.fullmatch('/api/videos/([^/]+)/translation-cues/merge', path)` | `video_id = match.group` |
| 85 | 2725 | POST | `re.fullmatch('/api/videos/([^/]+)/translation-cues/([0-9]+)/split', path)` | `video_id, cue_id = match.groups` |
| 86 | 2739 | POST | `re.fullmatch('/api/videos/([^/]+)/transcript', path)` | `video = self._video` |
| 87 | 2770 | POST | `re.fullmatch('/api/videos/([^/]+)/transcribe', path)` | `self._transcribe` |
| 88 | 2773 | POST | `re.fullmatch('/api/videos/([^/]+)/translate', path)` | `self._translate` |
| 89 | 2776 | POST | `re.fullmatch('/api/videos/([^/]+)/ask', path)` | `self._ask` |
| 90 | 2779 | POST | `re.fullmatch('/api/videos/([^/]+)/jobs', path)` | `self._create_video_job` |
| 91 | 2782 | POST | `re.fullmatch('/api/chat/generations/([^/]+)/cancel', path)` | `cancelled = store.cancel_chat_generation` |
| 92 | 2788 | POST | `re.fullmatch('/api/jobs/([^/]+)/(retry\|cancel)', path)` | `self._job_action` |
| 93 | 2800 | PUT | `path.startswith('/api/admin/') or path == '/api/admin'` | `self._admin_api` |
| 94 | 2802 | PUT | `not self._require_api_access() or not self._require_same_origin()` | **守衛** 授權檢查點：未通過即回 401/403 並結束請求 |
| 95 | 2805 | PUT | `re.fullmatch('/api/videos/([^/]+)/shares/([^/]+)', path)` | `self._share_management` |
| 96 | 2808 | PUT | `re.fullmatch('/api/folders/([^/]+)/shares/([^/]+)', path)` | `self._folder_share_management` |
| 97 | 2811 | PUT | `re.fullmatch('/api/videos/([^/]+)/chapters', path)` | `self._save_chapters` |
| 98 | 2814 | PUT | `re.fullmatch('/api/folders/([^/]+)/order', path)` | `try: body = self._body` |
| 99 | 2826 | PUT | `path == '/api/lexicon'` | `try: body = self._body` |
| 100 | 2843 | PUT | `path == '/api/correction-lexicon'` | `try: body = self._body` |
| 101 | 2861 | PUT | `re.fullmatch('/api/folders/([^/]+)', path)` | `if not FOLDER_ID.fullmatch` |
| 102 | 2862 | PUT | `not FOLDER_ID.fullmatch(match.group(1))` | `self._error` |
| 103 | 2870 | PUT | `re.fullmatch('/api/videos/([^/]+)/subtitles', path)` | `self._subtitle_batch` |
| 104 | 2873 | PUT | `re.fullmatch('/api/videos/([^/]+)/language', path)` | `video_id = match.group` |
| 105 | 2885 | PUT | `re.fullmatch('/api/videos/([^/]+)/translation-cues/([0-9]+)', path)` | `video_id, cue_id = match.groups` |
| 106 | 2901 | PUT | `re.fullmatch('/api/videos/([^/]+)/transcript/([0-9]+)', path)` | `video_id, segment_id = match.groups` |
| 107 | 2919 | PUT | `re.fullmatch('/api/videos/([^/]+)/media', path)` | `self._upload_media` |
| 108 | 2922 | PUT | `re.fullmatch('/api/videos/([^/]+)/uploads/([^/]+)', path)` | `self._append_upload` |
| 109 | 2925 | PUT | `re.fullmatch('/api/videos/([^/]+)', path)` | `video_id = match.group` |
| 110 | 2962 | DELETE | `path.startswith('/s/')` | `self._public_share` |
| 111 | 2964 | DELETE | `path.startswith('/api/admin/') or path == '/api/admin'` | `self._admin_api` |
| 112 | 2966 | DELETE | `not self._require_api_access() or not self._require_same_origin()` | **守衛** 授權檢查點：未通過即回 401/403 並結束請求 |
| 113 | 2969 | DELETE | `re.fullmatch('/api/user/sessions/([0-9a-fA-F]{32})', path)` | `self._user_revoke_session` |
| 114 | 2972 | DELETE | `re.fullmatch('/api/videos/([^/]+)/shares/([^/]+)', path)` | `self._share_management` |
| 115 | 2975 | DELETE | `re.fullmatch('/api/folders/([^/]+)/shares/([^/]+)', path)` | `self._folder_share_management` |
| 116 | 2978 | DELETE | `re.fullmatch('/api/videos/([^/]+)/chat', path)` | `video_id = match.group` |
| 117 | 2987 | DELETE | `re.fullmatch('/api/videos/([^/]+)/uploads/([^/]+)', path)` | `self._cancel_upload` |
| 118 | 2990 | DELETE | `re.fullmatch('/api/folders/([^/]+)', path)` | `self._delete_folder` |
| 119 | 2993 | DELETE | `not (re.fullmatch('/api/videos/([^/]+)', path) is not None)` | `self._error` |

#### `vidora/admin_routes.py`（40 條分派條件）

| 序 | 行 | 方法 | 分派條件 | 進入的處理 |
| --- | --- | --- | --- | --- |
| 1 | 82 | POST | `method == 'POST' and suffix == 'backups/upload'` | `self._admin_upload_backup` |
| 2 | 85 | POST | `method == 'POST' and (re.fullmatch('services/([^/]+)/test-transcription', suffix) is not None)` | `self._admin_test_transcription` |
| 3 | 100 | GET | `suffix == 'activity'` | `self._json` |
| 4 | 103 | GET | `re.fullmatch('activity/watch/([^/]+)/events', suffix)` | `self._json` |
| 5 | 105 | GET | `suffix == 'membership/settings'` | `if not membership.is_full_admin` |
| 6 | 110 | GET | `re.fullmatch('users/([^/]+)/shares', suffix)` | `self._json` |
| 7 | 120 | GET | `suffix in {alerts/settings, api-rate-limits, backups/settings, budgets, health, login-rate-limit, overview, retention, transcription-retries, updates, web-search}` | `result = single[suffix]` |
| 8 | 122 | GET | `suffix == 'overview'` | `result['services'] = access.public_services` |
| 9 | 125 | GET | `suffix in {alerts, backups, keys, pricing, services, users}` | `result = lists[suffix]` |
| 10 | 127 | GET | `suffix == 'services'` | `result = access.public_services` |
| 11 | 130 | GET | `suffix == 'pricing/catalog'` | `self._json` |
| 12 | 132 | GET | `suffix in {'usage', 'errors', 'audit', 'jobs'}` | `self._json` |
| 13 | 134 | GET | `suffix == 'costs'` | `result = costs.report` |
| 14 | 142 | GET | `suffix == 'quality'` | `self._json` |
| 15 | 145 | GET | `re.fullmatch('backups/([^/]+)/download', suffix)` | `self._admin_download_backup` |
| 16 | 148 | GET | `re.fullmatch('jobs/([^/]+)/logs', suffix)` | `self._json` |
| 17 | 151 | GET | `re.fullmatch('export/(usage\|errors\|audit\|activity)', suffix)` | `body, total = activity.export_csv` |
| 18 | 247 | POST | `method == 'POST' and suffix == 'membership/settings'` | `self._json` |
| 19 | 250 | POST | `method == 'POST' and (re.fullmatch('users/([^/]+)/shares/([^/]+)/revoke', suffix) is not None)` | `self._json` |
| 20 | 254 | POST | `method == 'POST' and suffix in {'updates/check', 'updates/install'}` | `self._json` |
| 21 | 256 | PUT | `method == 'PUT' and suffix == 'login-rate-limit'` | `self._json` |
| 22 | 258 | PUT | `method == 'PUT' and suffix == 'api-rate-limits'` | `self._json` |
| 23 | 260 | PUT | `method == 'PUT' and suffix == 'web-search'` | `self._json` |
| 24 | 262 | PUT | `method == 'PUT' and suffix == 'transcription-retries'` | `self._json` |
| 25 | 264 | PUT | `method == 'PUT' and suffix in {'alerts/settings', 'backups/settings', 'budgets'}` | `function = {'alerts/settings': alerts.save_settings, 'backups/settings': backups.save_settings, 'budgets': costs.save_budgets}[suffix]` |
| 26 | 268 | POST | `method == 'POST' and suffix == 'backups'` | `self._json` |
| 27 | 271 | POST | `method == 'POST' and (re.fullmatch('backups/([^/]+)/restore', suffix) is not None)` | `self._json` |
| 28 | 273 | POST | `method == 'POST' and suffix == 'pricing'` | `self._json` |
| 29 | 275 | POST | `method == 'POST' and suffix == 'pricing/sync'` | `result = pricing_catalog.sync` |
| 30 | 281 | 未標示 | `re.fullmatch('(alerts\|pricing\|backups)/([^/]+)(/validate)?', suffix)` | `resource, identifier, action = match.groups` |
| 31 | 292 | POST | `method == 'POST' and suffix in {'users', 'services', 'keys'}` | `singular, function = {'users':` |
| 32 | 295 | PUT | `method == 'PUT' and suffix == 'retention'` | `self._json` |
| 33 | 297 | PUT | `method == 'PUT' and suffix == 'transcription-retries'` | `self._json` |
| 34 | 299 | POST | `method == 'POST' and suffix == 'retention/cleanup'` | `self._json` |
| 35 | 302 | PUT | `method == 'PUT' and (re.fullmatch('(users\|services\|keys\|errors)/([^/]+)', suffix) is not None)` | `resource, identifier = match.groups` |
| 36 | 309 | DELETE | `method == 'DELETE' and (re.fullmatch('(users\|services\|keys\|errors)/([^/]+)', suffix) is not None) and (match[1] in {'services', 'keys'})` | `function = admin.delete_service if match[1] == 'services' else admin.delete_key` |
| 37 | 313 | POST | `method == 'POST' and (re.fullmatch('users/([^/]+)/revoke-sessions', suffix) is not None)` | `self._json` |
| 38 | 316 | POST | `method == 'POST' and (re.fullmatch('services/([^/]+)/test', suffix) is not None)` | `self._json` |
| 39 | 318 | POST | `method == 'POST' and suffix == 'services/models'` | `self._json` |
| 40 | 321 | POST | `method == 'POST' and (re.fullmatch('jobs/([^/]+)/(retry\|cancel)', suffix) is not None)` | `job_id, action = match.groups` |

#### `vidora/share_routes.py`（32 條分派條件）

| 序 | 行 | 方法 | 分派條件 | 進入的處理 |
| --- | --- | --- | --- | --- |
| 1 | 447 | 未標示 | `not (re.fullmatch(f'/s/({sharing.TOKEN_PATTERN})(?:/(.*))?', path) is not None)` | `self._json` |
| 2 | 450 | GET | `method == 'GET' and action is None` | `self._redirect` |
| 3 | 452 | GET | `method == 'GET' and action == ''` | `self._static` |
| 4 | 454 | 未標示 | `method in {'POST', 'DELETE'} and (not self._require_same_origin())` | **守衛** 同源檢查：未通過即回 403 並結束請求 |
| 5 | 457 | GET | `method == 'GET' and action in {'login', 'login/'}` | `info = sharing.share_info` |
| 6 | 461 | 未標示 | `action == 'login/'` | `self._redirect` |
| 7 | 464 | GET | `method == 'GET' and action == 'info'` | `self._json` |
| 8 | 466 | GET | `method == 'GET' and action == 'viewer'` | `self._share_session_viewer` |
| 9 | 468 | POST | `method == 'POST' and action == 'google'` | `self._share_google_start` |
| 10 | 470 | POST | `method == 'POST' and action == 'code'` | `result = sharing.request_code` |
| 11 | 473 | POST | `method == 'POST' and action == 'open'` | `self._share_open` |
| 12 | 475 | POST | `method == 'POST' and action == 'watch'` | `self._share_watch` |
| 13 | 478 | POST | `method == 'POST' and (re.fullmatch('videos/([A-Za-z0-9-]+)/watch', action or '') is not None)` | `self._share_watch` |
| 14 | 480 | GET/POST | `method in {'GET', 'POST'} and action == 'progress'` | `self._share_progress` |
| 15 | 482 | GET | `method == 'GET' and action == 'status'` | `access = self._shared_access` |
| 16 | 485 | GET | `method == 'GET' and action == 'view'` | `access = self._shared_access` |
| 17 | 490 | GET | `method == 'GET' and action == 'videos'` | `self._json` |
| 18 | 492 | GET/DELETE | `method in {'GET', 'DELETE'} and action == 'ai'` | `self._share_history` |
| 19 | 494 | POST | `method == 'POST' and action == 'ai'` | `self._share_ask` |
| 20 | 496 | POST | `method == 'POST' and action == 'ai/stop'` | `self._share_ask_stop` |
| 21 | 499 | GET | `method == 'GET' and (re.fullmatch('videos/([A-Za-z0-9-]+)(?:/(media\|playback(?:/[0-9a-f]{64}\.webm)?\|status\|progress\|ai\|ai/stop\|storyboards(?:/[0-9a-f]{64}\.jpg)?\|captions/(?:original\|translated\|bilingual)\.vtt))?', action or '') is not None) and (nested[2] == 'storyboards')` | `self._share_storyboards` |
| 22 | 501 | GET | `method == 'GET' and (re.fullmatch('videos/([A-Za-z0-9-]+)(?:/(media\|playback(?:/[0-9a-f]{64}\.webm)?\|status\|progress\|ai\|ai/stop\|storyboards(?:/[0-9a-f]{64}\.jpg)?\|captions/(?:original\|translated\|bilingual)\.vtt))?', action or '') is not None) and nested[2] and nested[2].startswith('storyboards/')` | `self._share_storyboards` |
| 23 | 503 | GET/POST | `method in {'GET', 'POST'} and (re.fullmatch('videos/([A-Za-z0-9-]+)(?:/(media\|playback(?:/[0-9a-f]{64}\.webm)?\|status\|progress\|ai\|ai/stop\|storyboards(?:/[0-9a-f]{64}\.jpg)?\|captions/(?:original\|translated\|bilingual)\.vtt))?', action or '') is not None) and (nested[2] == 'progress')` | `self._share_progress` |
| 24 | 505 | GET/DELETE | `method in {'GET', 'DELETE'} and (re.fullmatch('videos/([A-Za-z0-9-]+)(?:/(media\|playback(?:/[0-9a-f]{64}\.webm)?\|status\|progress\|ai\|ai/stop\|storyboards(?:/[0-9a-f]{64}\.jpg)?\|captions/(?:original\|translated\|bilingual)\.vtt))?', action or '') is not None) and (nested[2] == 'ai')` | `self._share_history` |
| 25 | 507 | POST | `method == 'POST' and (re.fullmatch('videos/([A-Za-z0-9-]+)(?:/(media\|playback(?:/[0-9a-f]{64}\.webm)?\|status\|progress\|ai\|ai/stop\|storyboards(?:/[0-9a-f]{64}\.jpg)?\|captions/(?:original\|translated\|bilingual)\.vtt))?', action or '') is not None) and (nested[2] == 'ai')` | `self._share_ask` |
| 26 | 509 | POST | `method == 'POST' and (re.fullmatch('videos/([A-Za-z0-9-]+)(?:/(media\|playback(?:/[0-9a-f]{64}\.webm)?\|status\|progress\|ai\|ai/stop\|storyboards(?:/[0-9a-f]{64}\.jpg)?\|captions/(?:original\|translated\|bilingual)\.vtt))?', action or '') is not None) and (nested[2] == 'ai/stop')` | `self._share_ask_stop` |
| 27 | 511 | GET | `method == 'GET' and (re.fullmatch('videos/([A-Za-z0-9-]+)(?:/(media\|playback(?:/[0-9a-f]{64}\.webm)?\|status\|progress\|ai\|ai/stop\|storyboards(?:/[0-9a-f]{64}\.jpg)?\|captions/(?:original\|translated\|bilingual)\.vtt))?', action or '') is not None)` | `video_id, resource = nested.groups` |
| 28 | 525 | GET | `method == 'GET' and action == 'playback'` | `self._share_playback` |
| 29 | 528 | GET | `method == 'GET' and (re.fullmatch('playback/([0-9a-f]{64})\.webm', action or '') is not None)` | `self._share_media` |
| 30 | 531 | GET | `method == 'GET' and (re.fullmatch('storyboards(?:/([0-9a-f]{64})\.jpg)?', action or '') is not None)` | `self._share_storyboards` |
| 31 | 533 | GET | `method == 'GET' and action == 'media'` | `self._share_media` |
| 32 | 535 | GET | `method == 'GET' and action in {'captions/original.vtt', 'captions/translated.vtt', 'captions/bilingual.vtt'}` | `self._share_captions` |
<!-- END DISPATCH CHAIN -->

## 5. 與計畫書 §6.1 數字的核對

計畫書 §6.1 引用「80 個 `/api` 端點、8 個 `/s/` 路由、3 個 `/auth/` 路徑」。以本文件
機械化量測後修正如下（**以此處為準**）：

| 類別 | 計畫書 | 實測 | 說明 |
| --- | --- | --- | --- |
| `/api` 分派條件中的路徑樣式 | 80 | 77 | 分派鏈中不重複的 `/api` 樣式（含正規表示式樣式） |
| `vidora/*.py` 中的 `/api` 字串常值 | — | 84 | 其中 2 個是程式內部組出的 URL、5 個只出現在裝飾器或訪客白名單，不是分派條件 |
| `/s/` 路徑樣式 | 8 | 2 | 實際只有 2 條比對（`/s/` 與 token 正規表示式）；8 應是「分享頁動作」的數量 |
| 分享頁動作 | — | 15 | `share_routes` 內 `action ==` 的不重複值 |
| `/auth/` 路徑 | 3 | 3 | `/auth/google`、`/auth/callback`、`/auth/logout` |
| 分派條件總數 | — | 191 | server.py 119（含 5 條守衛）、admin_routes.py 40、share_routes.py 32（含 1 條守衛） |
| 路由索引列數 | — | 195 | server.py 112、admin_routes.py 59、share_routes.py 24；同一路徑的多方法分開計 |

差異原因是計畫書用字串 grep 估計，本文件改用 AST 取出**真正會被求值**的條件。以上數字是
Python 基準的量測結果，供遷移驗收比對；Go 版的實際清單以 `tests/fixtures/public_routes.json`
與 Go 測試為準。

## 6. 維護規則

1. 本文件自 PR-13 起凍結為 Python 基準紀錄，不再隨路由變動更新；新增或修改路由時改由
   Go 測試守門：`internal/web/public_route_freeze_test.go`（搭配
   `tests/fixtures/public_routes.json` 與 `TestUnknownAPIPathsAreNotFound`）及各路由的
   handler 測試。
2. CI 執行 `go test -tags 'sqlite_fts5 sqlite_json1' ./...`。公開路由凍結清單若有變動，
   必須在同一個 commit 更新 `tests/fixtures/public_routes.json` 並在 PR 說明理由。
3. `contract.md` 的端點清單必須是本文件的子集；本文件有任何端點沒有對應契約時，PR-00 視為未完成。
4. 分派順序是契約的一部分。若 Go 版改變求值順序（例如改用路由庫的最長前綴比對），
   必須在 PR 說明中列出受影響的路徑並補測試。
