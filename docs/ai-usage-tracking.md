# AI 用量與錯誤追蹤覆蓋表（issue #248）

所有從網頁發起的 AI 動作都寫入既有的 `ai_usage`／`service_errors` 兩張表，
管理後台「AI 使用紀錄」與「服務錯誤紀錄」即可查詢，不另設第二套後台。

## 事件編號

- 每筆紀錄（usage 列與其對應的 service_errors 列共用同一個 row id）有一個
  短「事件編號」：`EVT-` + row UUID 去除 dash 後前 8 碼大寫
  （`internal/admin.EventCode`）。
- 使用者端錯誤提示會顯示此編號；後台以「事件編號」篩選欄位輸入
  `EVT-XXXXXXXX`、裸 hex 或完整 UUID 都可查（`admin.ParseEventPrefix`）。
- 同一個使用者請求的重試共用 `request_id` 分組：後台以 `request_id`
  欄位可看到同請求的每一次 attempt（每筆 attempt 一列）。

## 追蹤方式

| 方式 | 說明 |
| --- | --- |
| `usage.Service.Call`（既有） | 計費路徑：預留月配額、結算 token 用量。Ask AI 等問答類沿用，不重複記錄。結算改用短時限獨立 context，瀏覽器斷線不再讓列卡在 `running`。 |
| `usage.Service.Track`（新增） | 非計費路徑：單筆短交易寫一列，不呼叫 `Costs.Reserve`、不寫 `ai_monthly_usage`、不做 share claim。失敗且帶 `ErrorSource` 時，同一交易以**同一 id** 寫一列 `service_errors`。落庫失敗只記遮蔽日誌（`TrackQuiet`），永不讓呼叫端重送上游。 |

狀態：`success`（上游成功）、`error`（上游回錯誤／傳輸失敗）、
`local_error`（未成功呼叫上游的本機失敗：驗證、轉檔、存檔）、
`cancelled`（使用者／瀏覽器取消）。

## 覆蓋表

| 網頁入口 | operation | kind | 追蹤方式 | 備註 |
| --- | --- | --- | --- | --- |
| Ask AI 提問 | `ask`（含 `askComplete` 輔助呼叫） | chat | 既有 `Call` | 保留既有紀錄，不另開第二筆；`usage.Context.RequestID` 以 generation id 分組 |
| Ask AI 提示詞評估 | `ask_prompt_eval` | chat | 既有 `Call` | 同上 |
| 分享頁 Ask | `share_ask` | chat | 既有 `Call` | request id 由前端帶入並驗證格式 |
| Ask 網頁搜尋補充 | `ask_web_search` | search | 新增 `Track` | 搜尋查詢文字不記錄；失敗代碼 `search_failed`，來源 `ai` |
| 閱讀資產／章節／摘要生成 | `assets`、`chapters` 等（job 內） | chat | 既有 `Call`（經 `jobComplete`／`completeFunc`） | 摘要沒有獨立 operation，散在 assets／chapters／Ask summary context，如實沿用既有 operation 名稱 |
| 翻譯 | `translate`、`translate_preview`、`unify_terms`、`title` | chat | 既有 `Call` | — |
| 轉錄（背景 job） | `transcribe` | transcription | 新增 `Track`，每個 failover candidate 一筆 attempt | 段落以 `clip:<n>` 記入 `segment_ref`；job 路徑保留 job ID 與 request 分組 |
| 轉錄（同步路徑） | `transcribe` | transcription | 新增 `Track` | 無 job，`request_id` 留空，列以自身 id 分組 |
| 朗讀 TTS 生成／試聽 | `reading_tts`／`reading_tts_preview` | tts | `Track` | 試聽以固定短句呼叫，獨立記錄且無影片 ID。 不計入問答配額；字元用量分「供應商回報」（`reported_chars`）與「估計」（`estimated_chars`，該段 rune 數），未知留空 |
| 朗讀前端事件 | `client_event` | —（僅 service_errors） | 新增端點 `POST /api/videos/:videoID/reading/client-events` | 只寫 service_errors（來源 `reading-client`），不寫 usage 列 |

轉錄在 speech 層（`TranscribeVideo` 內部逐 clip 重試）不可見，attempt
粒度為 failover candidate 層級。重播已存音檔不經伺服器，不產生任何列。

## TTS 錯誤正規化（`internal/readingvoice`）

`Synthesize` 回傳 `(*Result, error)`：`Result` 帶供應商 request ID、
供應商回報字元成本（ElevenLabs `character-cost` 標頭）、上游 HTTP 狀態
與耗時；錯誤為 `*Failure`，帶穩定代碼、固定繁中摘要、下一步建議與
上游狀態，`Unwrap` 回既有 sentinel（`ErrVoice`／`ErrBusy`／
`ErrUnavailable`／`ErrGeneration`）。

穩定代碼：`voice_id_invalid`、`voice_unavailable`、`model_or_parameter`、
`auth_or_permission`、`quota_exceeded`、`rate_limited`、`upstream_5xx`、
`timeout`、`network_error`、`invalid_audio`、`storage_failed`、
`service_busy`、`provider_unavailable`、`voice_required`、`unknown`。

ElevenLabs 錯誤 body 只讀上限 8192 bytes 供分類、永不儲存；allowlist
只取 `detail.code`（優先）→ `detail.status` → HTTP 狀態映射；
`detail.request_id` 須符合 `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$` 才保留。
OpenAI 成功讀 `x-request-id` 標頭；Gemini 錯誤以字串比對
`RESOURCE_EXHAUSTED`／`API_KEY_INVALID`／`PERMISSION_DENIED` 分類。

嚴禁儲存：原始錯誤 body、完整 URL、API key、Cookie、簽名網址、
提示詞、逐字稿、模型回覆、音訊。寫入前另有 `store.Redact`＋長度截斷
作為縱深防禦。

## 前端事件端點

- 路徑：`POST /api/videos/:videoID/reading/client-events`，需登入且為
  影片 owner（他人影片回 404）。
- body 上限 1024 bytes；`kind` 白名單：`network_error`、`timeout`、
  `decode_error`、`playback_error`、`load_error`，摘要文字由伺服器端
  固定產生，client 不供應訊息內容。
- `event_key` 必填（格式同 request id 驗證）；10 分鐘內同 owner＋同
  `event_key` 去重，回原事件編號。
- 限流：每帳號 5 分鐘 60 次的 in-memory 固定視窗（刻意不新增
  `auth.RatePolicies` category，該政策集合是與 Python 版對齊的凍結面）。
- 使用者暫停、換頁、正常取消、自動播放被擋（`NotAllowedError`）
  不回報；前端送出失敗會重試 1 次，仍失敗時在訊息標明「事件回報
  未送達」，不宣稱伺服器已收到。

## Schema v65（`ai_usage_tracking_fields`）

`ai_usage` 追加 7 欄：`request_id`、`provider_request_id`（TEXT，
預設 `''`）、`upstream_status`、`reported_chars`、`estimated_chars`
（INTEGER，可 NULL，未知留空）、`error_code`（TEXT，預設 `''`）、
`segment_ref`（TEXT，預設 `''`）；新增索引
`idx_ai_usage_request_time ON ai_usage(request_id, created_at)`。
SQLite 與 PostgreSQL 兩份 manifest 皆以 `in_place: true` 追加，
並有 v64→v65 升級測試。
