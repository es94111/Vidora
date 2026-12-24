# 關鍵 API 契約（PR-00）

本文件是 **Go 實作必須逐條對齊的輸入／輸出／錯誤／授權規格**。每一列都指出
既有的 Python 行為與對應測試，Go 版只允許在「回應欄位是既有超集」的前提下增加
欄位，不得改變既有欄位名稱、狀態碼或錯誤語意。

- 路由清單（凍結的 Python 基準、不可手改）：`docs/migration/routes.md`
- 測試對照表：`docs/migration/test-matrix.md`
- 基準數據：`docs/migration/baseline.md`
- 資料集：`tests/fixtures/dataset.json`（由 `tests/fixtures/dataset.py` 產生）

> 標記 **TBD-Go** 的項目代表 Go 版尚未存在，PR-01 之後才需要逐項打勾；
> PR-00 只負責把規格固定下來。

## 1. 全域規則

### 1.1 傳輸

| 項目 | 規格 |
| --- | --- |
| 編碼 | 請求與回應皆為 UTF-8；錯誤訊息為中文，`ensure_ascii=False` |
| JSON 請求 | 必須是物件（`dict`）；否則 400 `JSON request body must be an object.` |
| 請求大小 | `_body(limit=8 MiB)`；超過即 400 `Request body is too large.` |
| 回應標頭 | `Content-Type: application/json; charset=utf-8`、`Content-Length`、`Cache-Control: no-store` |
| 串流回應 | 媒體、`/media/`、`/s/{token}/media` 等為 200/206 串流，不受 JSON 契約約束 |
| 關閉連線 | 只有 `_json(..., close=True)`（未讀完的請求主體）會加 `Connection: close` |

### 1.2 錯誤封套

```json
{"error": "訊息", "error_id": "..."}
```

- `error` 永遠存在且為字串。
- `error_id` 只在 `status >= 500` 或 `internal=True` 時出現，由 `admin.record_error` 產生；
  非管理員且非本機安裝時，訊息會被替換為通用文案（`_may_see_internal_errors`）。
- 速率限制是唯一帶第二個欄位的錯誤：`{"error": ..., "retry_after": N}`（見 1.4）。

### 1.3 狀態碼詞彙

| 碼 | 意義 | 典型來源 |
| --- | --- | --- |
| 200 | 成功 | 一般查詢與更新 |
| 201 | 已建立 | `POST /api/videos`、`POST /api/folders`、上傳完成、管理員建立資源 |
| 202 | 已接受 | `POST /api/videos/<id>/process`、`/jobs`（retry） |
| 206 | 部分內容 | 媒體 Range 請求 |
| 400 | 請求格式錯誤 | JSON 解析、欄位型別、`base_revision` 格式 |
| 401 | 未登入 | `_require_api_access`、管理員未帶 session |
| 403 | 已登入但無權限 | 訪客白名單外、`api_allowed`、同源檢查失敗、管理員角色不足 |
| 404 | 找不到（或非本人所有） | 影片／資料夾／分享／工作 |
| 409 | 衝突（可重試） | 字幕 `base_revision` 過期、重複的移動／工作狀態 |
| 411 | 缺少長度 | 分片上傳未帶 `Content-Length` |
| 413 | 過大 | 上傳、匯入 URL 的媒體 |
| 415 | 型別不支援 | 上傳或匯入的 MIME |
| 422 | 無法處理 | URL 匯入解析失敗 |
| 429 | 太頻繁 | `_rate_limit`、分享 `_limits`、登入 `login_limits` |
| 500 | 內部錯誤 | 未預期例外（附 `error_id`） |
| 502 | 上游失敗 | AI 供應商錯誤 |
| 503 | 服務未設定／不可用 | 缺 API key、分享功能未啟用 |

### 1.4 速率限制

`_rate_limit(scope, ...)` 與 `sharing._limits` 的超限回應固定為：

```
HTTP/1.1 429
Retry-After: <秒>
Cache-Control: no-store
Connection: close
{"error": "請求過於頻繁，請稍後再試。", "retry_after": <秒>}
```

### 1.5 識別碼樣式

| 名稱 | 樣式 | 來源 |
| --- | --- | --- |
| 影片／資料夾／分享 ID | `^[0-9a-fA-F-]{36}$`（`VIDEO_ID`、`FOLDER_ID`） | `server.py` |
| 分享 token | `^[A-Za-z0-9_-]{43}$`（`sharing.TOKEN_PATTERN`） | `sharing.py` |
| 會話 ID | `^[0-9a-fA-F]{32}$`（`DELETE /api/user/sessions/<id>`） | `server.py` |
| 播放清單預覽 | 任意字串，由 `store` 驗證存在與擁有者 | `store.py` |
| 分片 ID | 由 `store` 產生，路徑段不驗證樣式 | `uploads` |

### 1.6 時間與單位

- 所有 `*_ms` 欄位為毫秒整數；`*_at` 為 ISO-8601 UTC 字串（`_now()`）。
- `expires_at` 為 ISO 字串；比較時以字串排序即時間排序。

## 2. 授權層（依序套用）

| 層 | 位置 | 規則 | 失敗回應 |
| --- | --- | --- | --- |
| 登入檢查點 | `_require_api_access()` | `auth.enabled()` 為 False（本機安裝）時全開 | 401 `請先使用已授權的 Google 帳號登入。` |
| 訪客白名單 | `membership.api_allowed` | 只允許 `GET /api/user/{history,sessions,login-activity}`、`POST /auth/logout`、`POST /api/user/sessions/revoke-others`、`DELETE /api/user/sessions/<32hex>` | 403 `登入訪客目前只能使用個人分享觀看紀錄與帳號安全功能。` |
| 同源檢查 | `transport.same_origin` | `Sec-Fetch-Site` 必須是 `same-origin`／`none`；`Origin` 可以缺，但出現多個或與 Host 不符即拒絕；非 GET 的 API 一律檢查 | 403 |
| 登入入口加嚴 | `POST /auth/google` | 必須帶 `Origin`（缺即 403 `登入要求必須來自同一來源。`）、`application/x-www-form-urlencoded`、`0 < Content-Length <= 8192`、欄位數 ≤ 5 | 403 / 400 |
| 管理員 | `_admin_api` | **先**速率限制、再 401、再角色、再 `access.endpoint_capability` | 401 / 403 |
| 分享 | `_public_share` | token 解析 → 同源（非 GET）→ 存取條件（密碼／信箱／Google） | 403 / 404 / 429 |

> 公開路由（不需登入）凍結在 `tests/fixtures/public_routes.json`；遷移前由
> `tests/test_migration_contract.py::test_public_routes_match_frozen_list` 守住，
> 該測試已隨 Python 程式移除，現由 Go 測試 `internal/web/public_route_freeze_test.go`
> 繼續守住同一份清單。

## 3. 認證與工作階段

| 方法與路徑 | 請求 | 回應 | 錯誤 | 授權 |
| --- | --- | --- | --- | --- |
| `GET /auth/google` | — | 302 到 Google（`state` cookie） | 503 未設定 | 公開 |
| `GET /auth/callback` | `code`、`state` | 302 導回原本頁面並設定 session cookie | 400 `state` 不符、403 非允許名單 | 公開 |
| `GET /api/auth/config` | — | `{enabled, ...}`（前端是否需要登入） | — | 公開 |
| `GET /api/session` | — | `{authenticated, user?, guest, capabilities?, ...}` | — | 公開 |
| `POST /auth/logout` | — | 200，清除 cookie | — | 登入（含訪客） |
| `GET /api/session`／`/api/config` | — | 見 `_config`：`version`、`build_commit`、`ai_available`、`vision_available`、`transcription_available`、`google_search_available`、`web_search_available`、`search`、`max_upload_bytes`、`upload_chunk_bytes`、`max_duration_seconds`（固定 `0`，表示不限制影片時長）、`caption_style` | — | 登入 |
| `GET /api/user/sessions` | — | `{sessions: [...]}` | — | 公開（只回自己的） |
| `POST /api/user/sessions/revoke-others` | — | `{revoked: N}` | — | 登入（含訪客） |
| `DELETE /api/user/sessions/<32hex>` | — | 200／404 | 404 找不到該會話 | 登入（含訪客） |
| `GET /api/user/login-activity` | — | `{events: [...]}`（90 天） | — | 公開（只回自己的） |

測試：`tests/test_auth*.py`、`tests/test_sessions*.py`、`tests/test_membership*.py`。

## 4. 媒體庫：資料夾、影片、移動

| 方法與路徑 | 請求 | 回應 | 錯誤 | 授權 |
| --- | --- | --- | --- | --- |
| `GET /api/folders` | — | `{folders: [...]}` | — | 登入 |
| `POST /api/folders` | `{name}` | 201 `{folder}` | 400 名稱空白／過長 | 登入 |
| `PUT /api/folders/<id>` | `{name?, archived?, ...}` | 200 `{folder}` | 400 型別錯誤、404 | 登入 |
| `DELETE /api/folders/<id>` | — | 200 | 404 | 登入 |
| `PUT /api/folders/<id>/order` | 排序清單 | 200 | 400 | 登入 |
| `GET /api/videos` | 查詢參數（搜尋／排序／資料夾） | `{videos, total}` | — | 登入 |
| `POST /api/videos` | `{title, folder_id?}` | 201 `{video}`（含 `translated_title` 嘗試） | 400 | 登入 |
| `GET /api/videos/<id>` | `?segments=` | `{video}`（含 `segments`、`translation_cues`、`exports`，需要修復時間、分頁、合併或延長短句顯示時另附唯讀 `caption_timeline`，內含播放專用的 `segments`、`translation_cues`、是否修復時間的 `repaired`，修復時間且譯文另有分頁、合併或延長顯示時另附整句跳轉用的 `seek_cues`） | 404 | 登入 |
| `PUT /api/videos/<id>` | `{settings?, title?, favorite?, tags?, folder_id?, ...}` | 200 `{video}` | 400、404 | 登入 |
| `DELETE /api/videos/<id>` | — | 200 | 404 | 登入 |
| `POST /api/videos/move` | `{video_ids, folder_id}` | 200 `{videos, undo, ...}`（`include_undo=True`） | 404、409 | 登入 |
| `GET /api/videos/move-undos` | — | `{undos: [...]}` | — | 登入 |
| `POST /api/videos/move-undos/<id>/undo` | — | 200 | 404、409 | 登入 |
| `PUT /api/videos/<id>/language` | 語言選擇（`_selection_payload`） | 200 `{video}` | 400、404 | 登入 |
| `GET /api/videos/<id>/playback` | — | `{playback}`（來源 URL／版本） | 404 | 登入 |
| `POST /api/videos/<id>/watch` | `{position_ms, ...}` | 200 `{video}` | 404 | 登入 |

測試：`tests/test_folder_library.py`、`tests/test_library_*.py`、`tests/test_videos*.py`。

## 5. 上傳與媒體

| 方法與路徑 | 請求 | 回應 | 錯誤 | 授權 |
| --- | --- | --- | --- | --- |
| `PUT /api/videos/<id>/media` | 原始位元組（`Content-Length`），查詢參數 `review_rounds` 選填 | 201 `{video, job}` | 400、404、413、415、503 | 登入 |
| `POST /api/videos/<id>/uploads` | `{filename, content_type, size}` | 201／200 `{upload, ...}` | 400、404、411、413、415 | 登入 |
| `PUT /api/videos/<id>/uploads/<upload_id>` | 分片位元組 | 200 `{upload}` | 400、404、411、413 | 登入 |
| `GET /api/videos/<id>/uploads/<upload_id>` | — | `{upload}`（進度） | 404 | 登入 |
| `POST /api/videos/<id>/uploads/<upload_id>/complete` | 查詢參數 `review_rounds` 選填 | 201 `{video, job}` | 400、404、409 | 登入 |
| `DELETE /api/videos/<id>/uploads/<upload_id>` | — | 200 | 404 | 登入 |
| `POST /api/videos/import-url` | `{url, folder_id?, import_mode?, review_rounds?}` | 200 播放清單預覽（`preview_id`、候選項目），單支影片 202 `{video, job}` | 400、413、422、503 | 登入 |
| `POST /api/videos/import-url/confirm` | `{preview_id, selected_ids, review_rounds?}` | 202 `{videos, jobs, replayed, ...}` | 400、404、409（預覽失效或重送設定衝突） | 登入 |
| `POST /api/videos/import-url/cancel` | `{preview_id}` | 200 | 404 | 登入 |
| `GET /media/<key>` | `Range` | 200／206 串流 | 404、416 | 登入 |
| `GET /api/videos/<id>/download` | — | 302 或串流 | 404 | 登入 |

`@_mutation_request` 對 `/api/videos/<id>/uploads(?:/<id>)?` 與 `/api/admin/backups*`
**不**取 `backups.mutation_guard()`，其餘變更請求都會先過 mutation guard。

測試：`tests/test_uploads*.py`、`tests/test_media*.py`、`tests/test_import_url*.py`。

## 6. 字幕、修訂與版面

| 方法與路徑 | 請求 | 回應 | 錯誤 | 授權 |
| --- | --- | --- | --- | --- |
| `PUT /api/videos/<id>/subtitles` | `{base_revision, operation?, operations?}` | 200 `{applied, revision, previous_revision?, summary, changes?, segments, translation_cues}`，套用變更後需要修復時間、分頁、合併或延長短句顯示時另附唯讀 `caption_timeline` | 400、404、409（進行中工作或修訂衝突，後者帶 `current_revision`） | 登入 |
| `POST /api/videos/<id>/subtitles/preview` | 同上 | 200 `{preview: true, segments, changes, summary, previous_revision, revision, conflict}` | 400、404、409（進行中工作） | 登入 |
| `PUT /api/videos/<id>/transcript/<ordinal>` | 片段欄位 | 200 `{segment, segments, translation_cues, revision, caption_timeline?}`。只改時間時譯文保留並跟著移動，改原文會清除這一句的譯文 | 400、404 | 登入 |
| `POST /api/videos/<id>/transcript` | `{segments}` 或 `{text, format}` | 200 `{segments, translation_cues, count}` | 400、404 | 登入 |
| `GET /api/videos/<id>/subtitle-revisions` | — | `{revisions: [...]}` | 404 | 登入 |
| `GET /api/videos/<id>/subtitle-revisions/<n>` | — | `{revision, segments, ...}` | 404 | 登入 |
| `PUT /api/videos/<id>/translation-cues/<ordinal>` | 譯文欄位 | 200 `{translation_cue, segments, translation_cues, revision, caption_timeline?}` | 400、404 | 登入 |
| `POST /api/videos/<id>/translation-cues/merge` | `{cue_ids}` | 200 `{translation_cue, segments, translation_cues, revision, caption_timeline?}` | 404 | 登入 |
| `POST /api/videos/<id>/translation-cues/<ordinal>/split` | 分割參數 | 200 `{segments, translation_cues, revision, caption_timeline?}` | 400、404 | 登入 |
| `GET /api/videos/<id>/subtitle-layouts` | `?active` | 200 `{layouts, active}` | 404 | 登入 |
| `POST /api/videos/<id>/subtitle-layouts/{preview,apply,restore}` | `{layout_id, layout_revision}` | 200 版面結果 | 400、404、409 | 登入 |
| `GET /api/videos/<id>/subtitle-layout/{active,history}` | — | 200 `{layout, history}` | 404 | 登入 |
| `GET /api/videos/<id>/reading` | — | 200 `{documents, generated_at}` | 404 | 登入 |
| `POST /api/videos/<id>/reading` | 查詢參數 `review_rounds` 選填，預設 2 | 200 `{documents, generated_at}`，額外複審部分失敗時保留通過的欄位，未通過的沿用前稿，重新核對完整六欄並在伺服器記錄 | 400（輪數無效）、404、502（無有效稿、模型不可用或服務失敗） | 登入 |
| `GET /api/videos/<id>/reading-versions` | — | `{versions: [...]}` | 404 | 登入 |
| `GET /api/videos/<id>/proofreading` | — | 200 `{report, open, revision, items}`，沒有校正過或已換成新的逐字稿時 `report` 為 `null`。名字被辨識成多種寫法時，該項目附其他寫法 `spellings`。只有 AI 依前後文這麼猜時另附 `guess: true`。狀態 `minor` 是沒有其他證據的小疑問，不計入 `open` | 404 | 登入 |
| `POST /api/videos/<id>/proofreading/<item>` | `{action, text?, everywhere?, remember?, base_revision?}`，`action` 為 `accept`、`revert`、`keep`、`edit`、`reopen` | 200 同 `GET` 形狀，另有 `changed`、`remembered`；有改字時附 `segments`、`translation_cues`、`caption_timeline` | 400、404、409 | 登入 |

字幕操作型別（`vidora/subtitles.py`）：`set_text`、`replace`、`delete`、`merge`、`retime`、
`split_long`；一次最多 200 個、最多 5000 次比對。`base_revision` 落後時**不得寫入**，
回 409 並附 `current_revision`（預覽模式回 200 但 `conflict=true`）。

測試：`tests/test_subtitles*.py`、`tests/test_subtitle_layout*.py`、
`tests/test_translation_cues*.py`、`tests/test_reading*.py`。

## 7. 章節

| 方法與路徑 | 請求 | 回應 | 錯誤 | 授權 |
| --- | --- | --- | --- | --- |
| `GET /api/videos/<id>/chapters` | — | `{video_id, revision, source_revision, source_version, needs_update, manually_edited, model, updated_at, chapters}` | 404 | 登入 |
| `GET /api/videos/<id>/chapters/revisions` | — | `{revisions: [...]}` | 404 | 登入 |
| `PUT /api/videos/<id>/chapters` | `{expected_revision, chapters}` | 200 同 `GET` 形狀（`revision` 為新版本號） | 400、404、409 | 登入 |
| `POST /api/videos/<id>/chapters/generate` | `{expected_revision, overwrite_confirmed?}` | 202 `{job}` | 400、404、409、503 | 登入 |

> `expected_revision` 必須是目前 `revision` 的非負整數。`PUT` 對缺少或 `null` 的
> `expected_revision` 回 400「請提供 expected_revision 與完整小節清單。」；對字串／
> 浮點（以及 `generate` 的 `null`、字串、浮點）回 400「expected_revision 必須是非負
> 整數。」。已有儲存小節時 generate 未帶 `overwrite_confirmed: true` 回
> 409「已有儲存的小節，請明確確認覆寫後再產生。」。

測試：`tests/test_chapters*.py`、`tests/test_chapter_routes.py`。

## 8. 匯出與媒體檔

| 方法與路徑 | 請求 | 回應 | 錯誤 | 授權 |
| --- | --- | --- | --- | --- |
| `GET /api/videos/<id>/exports/<kind>` | — | 200 檔案（`Content-Disposition`） | 404 | 登入 |
| `GET /api/videos/<id>/bundle` | 選填 kind（all、text、captions）與 layout（active） | 200 ZIP，含字幕時提供三種語言模式的 VTT、SRT、ASS 與 JSON v2 | 400、404、409 | 登入 |
| `GET /api/videos/<id>/captions` | — | 200 VTT | 404 | 登入 |
| `POST /api/videos/<id>/embed-captions` | 查詢參數 | 200／202 工作 | 400、404 | 登入 |
| `GET /api/videos/<id>/storyboards`、`/media/<id>/storyboards/<hash>.jpg` | — | 200 圖片 | 404 | 登入 |
| `GET /media/<id>/poster.jpg` | — | 200 圖片、202 產生中（`Retry-After`） | 404 | 登入 |
| `GET /media/<id>/playback/<hash>.webm` | `Range` | 200／206 | 404 | 登入 |

測試：`tests/test_exports.py`、`tests/test_captions.py`、`tests/test_embed_captions.py`、
`tests/test_storyboards*.py`。

## 9. AI：轉錄、翻譯、提問

| 方法與路徑 | 請求 | 回應 | 錯誤 | 授權 |
| --- | --- | --- | --- | --- |
| `POST /api/videos/<id>/transcribe` | 查詢參數（語言） | 200 `{count, segments, corrections}` | 404、502、503 | 登入 |
| `POST /api/videos/<id>/translate` | — | 200 `{segments, translation_cues, revision, count}` | 404、502、503 | 登入 |
| `POST /api/videos/<id>/ask` | `{messages?, history?, generation_id?, snapshot_time_ms?, current_time_ms?, frame_data_url?, google_search?, persist?}` | 200 `{answer, sources, web_sources, citations, notice, messages, cancelled, generation, model, usage}` | 400、404、409、502 | 登入；分享路徑另有匿名上限 |
| `GET /api/videos/<id>/chat` | — | `{messages, generation?}` | 404 | 登入 |
| `DELETE /api/videos/<id>/chat` | — | 200 | 404 | 登入 |
| `GET /api/chat/generations/<id>` | — | `{generation}` | 404 | 登入 |
| `POST /api/chat/generations/<id>/cancel` | — | 200 `{generation}` | 404 | 登入 |
| `POST /api/videos/<id>/refetch` | — | 200 `{video}` | 400、404 | 登入 |

`@_ai_request_context` 對非 `/s/` 的 AI 請求呼叫 `usage.context(owner, operation, video_id)`，
配額不足時 409／429（見 `tests/test_admin_usage*.py`）。

測試：`tests/test_ask*.py`、`tests/test_chat.py`、`tests/test_translate*.py`、
`tests/test_ai_*.py`。

## 10. 工作（jobs）與詞庫

| 方法與路徑 | 請求 | 回應 | 錯誤 | 授權 |
| --- | --- | --- | --- | --- |
| `GET /api/jobs` | — | `{jobs: [...]}` | — | 登入 |
| `GET /api/jobs/<id>` | — | `{job}` | 404 | 登入 |
| `GET /api/jobs/<id>/logs` | — | `{logs: [...]}` | 404 | 登入 |
| `POST /api/jobs/<id>/{retry,cancel}` | — | 202／200 `{job}`（只回安全欄位） | 404、409 | 登入 |
| `GET /api/videos/<id>/job` | — | `{job}` | 404 | 登入 |
| `POST /api/videos/<id>/jobs` | 查詢參數／`{kind?, url?, review_rounds?, ...}`（適用工作見下方） | 202 `{job}` | 400、404、409、415、503 | 登入 |
| `POST /api/videos/<id>/process` | `{language?, review_rounds?}` | 202 `{job}` | 400、404、503 | 登入 |
| `GET /api/videos/<id>/job`／`/jobs` | — | 同上 | 404 | 登入 |
| `GET /api/lexicon`、`PUT /api/lexicon` | 詞庫條目 | 200 `{entries}` | 400 | 登入 |
| `GET /api/correction-lexicon`、`PUT /api/correction-lexicon` | 修正詞條 | 200 `{entries}` | 400 | 登入 |
| `GET /api/languages` | — | `{languages: [...]}` | — | 登入 |

工作回應**不得**包含 `params`、檢查點或他人詞庫；`_job_action` 只回
`id/owner/video_id/kind/status/step/progress/attempt`。

測試：`tests/test_jobs*.py`、`tests/test_processing*.py`、`tests/test_correction_lexicon.py`。

## 11. 分享：公開路徑（`/s/{token}/…`）

存取閘門（`_public_share`）：token → 同源（非 GET）→ 密碼／允許信箱／Google 身分 →
狀態（`active`／`expired`／`exhausted`／`revoked`／`source_changed`／`unavailable`）。

| 方法與路徑 | 請求 | 回應 | 錯誤 | 授權 |
| --- | --- | --- | --- | --- |
| `GET /s/<token>/` | — | HTML 觀看頁 | 404、403 | token |
| `GET /s/<token>/info` | — | `{password_required, email_required, google_required, google_email, google_authorized}` | 404、403 | token |
| `GET /s/<token>/login` | — | HTML 登入頁 | 404 | token |
| `POST /s/<token>/code` | `{code}` | 200 設定 cookie | 403、429 | token |
| `POST /s/<token>/google` | — | 302／200 | 403 | token |
| `POST /s/<token>/open` | `{password?, email?}` | 200 設定 cookie | 403、429 | token |
| `GET /s/<token>/status` | — | `{status, ...}` | 404 | token |
| `GET /s/<token>/view`、`GET /s/<token>/videos/<id>` | — | `{view}`，`view.captions.translation_cues` 供播放分頁，可含暫時負數編號，不含來源對應 | 403、404、410 | token + cookie |
| `GET /s/<token>/videos` | — | `{videos: [...], ...}` | 404 | token + cookie |
| `GET /s/<token>/videos/<id>/media`、`/playback`、`/storyboards`、`/captions/*.vtt` | `Range` | 200／206 | 404 | token + cookie |
| `POST /s/<token>/videos/<id>/progress` | `{position_ms}` | 200 | 404 | token + cookie |
| `POST /s/<token>/watch`、`/videos/<id>/watch` | — | 200 | 404、429 | token + cookie |
| `POST /s/<token>/ai` | 同 `/ask` | 200 | 403、404、409、429、502 | token + cookie |
| `POST /s/<token>/ai/stop` | — | 200 | 404 | token + cookie |

測試：`tests/test_sharing.py`、`tests/test_sharing_frontend.py`、`tests/test_folder_sharing.py`。

> 介面文案限制（AGENTS.md）：分享頁與播放器**不得**再出現觀看事件、90 天保存或
> 「本次觀看有效至…」之類的揭露文字。契約測試不得把它們加回去。

## 12. 分享：管理 API

| 方法與路徑 | 請求 | 回應 | 錯誤 | 授權 |
| --- | --- | --- | --- | --- |
| `GET /api/videos/<id>/shares` | — | `{shares, sharing_enabled, email_available}` | 404 | 登入（擁有者） |
| `POST /api/videos/<id>/shares` | `{label?, expires_at?, max_views?, allowed_emails?, password?, watermark_enabled?, watermark_text?, subtitles_enabled?, allow_ai?, ai_anonymous_limit?, allow_chapters?}`（上限 16 KiB） | 201 `{share}`（含 `path: "/s/<token>/"`） | 400、404、503 | 登入（擁有者） |
| `PUT /api/videos/<id>/shares/<share_id>` | 同上（部分），可帶 `expected_settings_revision` | 200 `{share}` | 400、404 | 登入 |
| `DELETE /api/videos/<id>/shares/<share_id>` | 查詢參數 `permanent=1`（`1/true/yes/on`）時永久刪除連結與其紀錄 | 200 `{revoked: true}`；`permanent` 時 `{deleted: true}` | 404 | 登入 |
| `GET /api/folders/<id>/shares` | — | `{shares, sharing_enabled, email_available}` | 404 | 登入 |
| `POST /api/folders/<id>/shares` | 同上 + `{video_ids?}`（上限 128 KiB） | 201 `{share}` | 400、404、503 | 登入 |
| `PUT /api/folders/<id>/shares/<share_id>` | 四種互斥模式：設定／`{notification}`／`{allow_ai, ai_anonymous_limit}`／`{video_ids, expected_revision}` | 200 `{share}` 或 `{notified: N}` | 400、404 | 登入 |
| `DELETE /api/folders/<id>/shares/<share_id>` | 同上，`permanent=1` 永久刪除 | 200 `{revoked: true}`；`permanent` 時 `{deleted: true}` | 404 | 登入 |

資料夾分享的 PUT 必須**一次只做一種事**：同時送 `notification` 與其他欄位，或同時送
`allow_ai` 與 `video_ids`，一律 400（`share_routes.py` 的明確檢查）。

- 分享未啟用（`sharing.enabled()` 為 False，即 Google 登入未設定）時一律 503。
- token 不得以明文儲存；DB 只存 `token_hash`，`_share_token(share_id)` 以 domain-separated
  MAC 重算，因此列表可以重顯 `/s/<token>/`。
- 回應中的 `allowed_emails` 為清單、`max_views` 可為 null、`status` 見第 11 節。

測試：`tests/test_sharing.py`（`SharingStoreTests`、`SharingApiTests`）、
`tests/fixtures/dataset.json` 的 `share` 區段即為此契約的黃金樣本。

## 13. 管理員（`/api/admin/…`）

分派流程（`_admin_api`）：速率限制 → 401 → 角色 → capability → 處理器。

自 v1.123.0 起，內建 Docker 更新與 Cloudflare Tunnel 的端點已移除。管理員工作階段的
`admin_capabilities` 也移除 `updates.read`、`updates.write`、`backups.read` 與 `backups.write`。
管理 API 的 `backups`、`restic`、`gdrive` 及備份專用的 `megas4/backup` 路徑皆已退役。健康回應的
`storage.database_bytes` 仍是整數。若 PostgreSQL 大小無法取得，該欄為 0，
`storage.database_size_available` 為 `false`。

| 方法 | 路徑樣式 | Capability | 回應／錯誤 |
| --- | --- | --- | --- |
| GET | `overview`、`users`、`services`、`usage`、`errors`、`audit`、`jobs`、`health`、`alerts`、`costs`、`quality`、`keys`、`pricing`、`budgets` | `<資源>.read` | 200 資源內容 |
| GET | `membership/settings` | `users.read` | 200 |
| GET | `users/<id>/shares` | `users.read` | 200 |
| GET | `jobs/<id>/logs` | `jobs.read` | 200 |
| GET | `export/(usage\|errors\|audit)` | `exports.read` | 200 |
| GET | `activity`、`activity/watch/<id>/events`、`export/activity` | `exports.read` **+ full admin** | 200 |
| GET／PUT | `retention`、`alerts/settings`、`login-rate-limit`、`api-rate-limits`、`transcription-retries`、`web-search` | `settings.read`／`settings.write` | 200 |
| PUT | `budgets` | `budgets.write` | 200 |
| PUT | `alerts/<id>` | `alerts.ack` | 200 |
| PUT | `(users\|services\|keys\|errors)/<id>` | `<資源>.write` | 200 |
| POST | `users`、`services`、`keys`、`pricing` | `<資源>.write` | 201 |
| POST | `pricing/sync`、`retention/cleanup`、`services/models` | `<資源>.write` | 200／201 |
| POST | `users/<id>/revoke-sessions`、`services/<id>/test`、`services/<id>/test-transcription`、`jobs/<id>/(retry\|cancel)`、`users/<id>/shares/<sid>/revoke` | `<資源>.write` | 200／202 |
| DELETE | `services/<id>`、`keys/<id>`、`pricing/<id>` | `<資源>.write` | 200 |
| DELETE | `users/<id>`、`errors/<id>` | — | 404（未實作，落到結尾 404） |

- `_admin_write` 另外要求同源（非 GET 一律 `_require_same_origin`）。
- capability 為 None 時只檢查管理角色；目前**沒有**任何可達路徑落在這裡（activity 家族
  已被特別處理），由 `tests/test_migration_contract.py::test_every_admin_suffix_has_a_capability` 守住。
- 新增管理員路由時，必須同時新增 `access.endpoint_capability` 對照與本表一列。

測試：`tests/test_admin.py`、`tests/test_admin_roles.py`、`tests/test_admin_endpoint_http.py`、
`tests/test_admin_*.py`。

## 14. 變更流程

1. 改動任一關鍵 API 的欄位或狀態碼 → 先改本文件與 `tests/fixtures/dataset.json`，
   再改程式碼與測試。
2. 新增／刪除路由 → 更新 Go 路由與對應測試，確認 `go test ./internal/web/` 全綠
   （含 `public_route_freeze_test.go` 的路由凍結比對）。
3. 公開路由變動 → 更新 `tests/fixtures/public_routes.json`（需在 PR 說明理由）。
4. Go 版對齊時，逐列把「既有測試」換成 Go 測試名稱，**不得**只做字串比對。

## 翻譯與閱讀複審

影片工作與一鍵處理的 JSON 可選填整數 `review_rounds`，上傳原檔、完成上傳自動處理及同步產生閱讀文件時由查詢參數傳入。支援 0、1、2。自高品質處理版本起，新工作預設 2，單支網址匯入及播放清單確認匯入的 JSON 亦同。播放清單預覽也會驗證所附輪數，無效時回應 400。預覽不執行 AI 也不保留設定，首次確認未指定輪數時為 2。已確認的播放清單重送相同選取內容與設定時，輪數省略則沿用原確認結果，指定不同輪數回應 409。明確傳入 0 可關閉複審。既有工作與重試沿用原設定，舊工作缺少欄位時為 0，通過原六欄格式檢查的內容仍會保留，新增的證據檢查只記錄警告。新工作明選 0 時不做額外複審，仍會檢查原文依據，意思可能改變的字幕每批最多補譯兩次。傳入範圍外的值回應 400。管線、轉錄、翻譯、候選翻譯及摘要工作支援此選項，其餘工作不套用。chapters 與 audio-export 維持原有欄位限制。額外輪數只套用至該工作既有的整句翻譯與閱讀步驟。工作結果沿用原格式，不增加資料庫欄位。

## AI 轉錄校正

`review_rounds` 管翻譯與摘要，逐字稿的校正另由選填整數 `correction_passes` 決定最多幾輪，支援 0 至 7。0 不校正，1 只通讀一次、不重聽錄音。未提供時採用 `VIDORA_AI_CORRECTION_PASSES`（預設 7），目前的預設值列在 `/api/config` 的 `correction_passes`。`pipeline`、`transcribe` 工作、一鍵處理、網址匯入與播放清單確認由 JSON 傳入，上傳原檔與完成上傳由查詢參數傳入。空值、重複的查詢參數、小數或範圍外的值回應 400。`ai_correct` 工作沿用原有的 `passes`，範圍同樣是 0 至 7。輪數隨工作保存，重試沿用。

影片清單的每一列多出 `proofreading_open`，表示還有幾處等擁有者確認。校正報告只有擁有者讀得到，分享頁與公開路由不變。

## 影片庫的代表畫面與播放時間

影片清單的每一列多出 `poster_url`，指向 `/media/<id>/poster.jpg`。畫面取自影片開頭約十分之一處，480×270，第一次讀取時才產生，存在 `DATA_DIR/posters`，總量上限 256 MB。音檔、沒有影片檔或還不知道片長時是空字串。影片放在物件儲存時，伺服器用短效網址只讀需要的片段，並限定影音容器格式，播放清單型的檔案不會讓伺服器連到清單裡的網址。

影片物件多出 `last_played_at`，每次儲存播放位置時一起更新，換檔時清空。清單原有的排序不變，首頁的「繼續觀看」由前端依這個欄位排序。
