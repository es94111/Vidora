# PR-11c：管理主控台

本文件是 `vidora/admin.py`（1,373 行）移植到 Go 的決策紀錄與實測結果。契約來源是
管理主控台的服務層：帳號與部署角色的合流、AI 服務設定與金鑰、營運紀錄查詢、保留政策、
供應商模型目錄與連線測試。Go 只重寫實作，不改語意。

## 結論

- **部署角色與產品會員身分是兩套資料**：`VIDORA_ADMIN_EMAILS` 決定 `admin`／`operator`／
  `viewer`，`admin_users.membership_role` 決定 `user`／`guest`。列表時以 CASE 把部署角色
  投影成產品身分（admin→admin、operator/viewer→user），但寫入時仍分開檢查：
  `_check_user_target` 讓營運角色只能管理一般使用者，`save_user` 也不接受 `role`／`is_admin`
  之類的欄位。`TestSaveUser*` 與 `TestCrossLanguageLists` 兩邊都驗證這個投影。
- **「啟用」是兩個條件的聯集**：`enabled` 欄位只是本地開關，真正的 `account_allowed` 還要看
  `VIDORA_AUTH_ALLOWED_EMAILS`。列表輸出把 `enabled` 換成 `account_allowed`，篩選時
  部署角色永遠視為啟用，因此 `enabled=0` 不會把管理員篩出來。`TestListUsers*` 守住。
- **金鑰是 AES-256-GCM，AAD 綁 key id**：`VIDORA_KEY_ENCRYPTION_KEY` 只接受 URL-safe base64
  的 32 bytes；`ciphertext` 是 nonce（12 bytes）＋密文＋tag 的 URL-safe base64。
  `environment:<kind>` 是唯讀的環境供應商，不能編輯或刪除（409）。解密失敗的金鑰在
  `list_services` 顯示為 `key_available=false`，不會讓整個列表失敗。
  `TestKeyRoundTrip`／`TestDeleteKey`／`TestListServicesMergesEnvironment` 驗證。
- **服務設定有「環境列」與「資料庫列」兩種**：列表把資料庫列標成
  `source=database`、`read_only=false`，再為每個供應商 kind 補一列
  `env-<kind>`、`key_id=environment:<kind>`、`read_only=true`。kind 沒有資料庫預設時，
  環境列才是 `is_default=true`；只有 `is_default && enabled && key_available` 才算
  `effective`。新增／修改不能改既有列的 kind（400），`env-*` 一律 409。
- **`_base_url` 是安全邊界，不只是格式檢查**：只收 https；http 只放行 localhost、
  loopback、私有 IPv4（10/8、172.16/12、192.168/16、100.64/10）與 IPv6 loopback。
  帳密、query、fragment 一律拒絕，避免把金鑰塞進網址。`TestBaseURLPolicy` 21 個案例
  逐條比對 Python 的訊息。
- **`_safe_endpoint` 完全照抄 `urllib.parse.urlunsplit`**：主控台顯示用，會去帳密／query／
  fragment、host 轉小寫、IPv6 補括號。CPython 的 `urlunsplit` 有「netloc 為空且 path
  不以 `/` 開頭」與「path 以 `//` 開頭」兩個分支，直接拿 `ai.URLParts.String()` 會把
  `not a url` 誤變成 `https://not a url`；`urlUnsplit` 因此獨立實作，跨語言 fixture 也把
  `not a url`、`https:foo`、`//host/x` 放進去鎖住。
- **模型目錄不跟隨 redirect**：`list_models` 用 `_NoRedirect` 把 3xx 當失敗，避免供應商把
  帶金鑰的請求轉去別的地方；回應上限 1,048,576 bytes、逾時 15 秒。
  `_parse_models` 同時吃 OpenAI 的 `data`、Gemini 的 `models` 與純字串清單，`filtered` 定義
  是 `len(models)-len(recommended)-len(other)`（不是「不在推薦清單的數量」），
  `TestListModelsUsesProviderCatalogue` 用 httptest 驗證路徑、Bearer 與計數。
- **連線測試一定會留下 audit**：`test_service` 先抓模型目錄、非 chat 直接成功、chat 送
  `SAY HI` 並把回覆截到 500 rune；`test_transcription` 只接受 kind 為 transcription 的
  供應商。成功與失敗都寫 `service.test`／`service.transcription_test`（失敗再加
  `_failed`），detail 只有 `reply_chars=N` 或 `stage=inference`，不含供應商原文。
- **儀表板是 30 天滾動視窗**：`overview` 先同步帳號，再從「今天 00:00 UTC」往前 29 天
  取整段 30 天；`requests`／`failures` 以 `substr(created_at,1,10)` 分組，`trend` 由
  第 29 天往回逐日補 0。`success_rate` 的分母是 `successes+errors`，沒有完成任何工作時
  是 `null` 而不是 0。`TestOverview*` 以固定 `Now` 驗證邊界與服務列表。
- **健康檢查固定 9 項、三種狀態**：SQLite、儲存空間（>1 GiB）、FFmpeg、FFprobe、
  Google 登入／管理員、AI 金鑰加密、對話服務、轉錄服務、媒體儲存。任何 `error` 讓整體
  變 `error`，否則任何 `warning` 變 `warning`。`database.check` 只有
  `StorageEncryptionError` 算失敗；其他 SQLite 錯誤仍是 warning，避免把暫時性鎖定誤報成
  硬碟或金鑰損壞。
- **維護 tick 的順序就是契約**：保留政策、觀看活動、告警、速率限制、登入活動、GeoIP、
  備份；單項失敗只印固定訊息並繼續，下一輪會重試。背景執行緒每 60 秒再跑
  `uploads.cleanup()` 與 `pricing_catalog.tick()`，兩者都由 `cmd/vidora` 接上
  （`MaintenanceSteps.Uploads` 與 `Pricing`）。
- **紀錄查詢的預設值就是契約**：`_page` 預設 25、上限 100；日期只收嚴格 `YYYY-MM-DD`，
  `to` 會加一天，`from > to` 回 400；`usage` 的空 `video_id` 以 `__none__` 表示；
  `q` 用 `LIKE ... ESCAPE '\'`；匯出 CSV 上限 10,000 列、開頭加 BOM、公式字元前置單引號，
  並寫 `logs.export` audit。`ListRecords` 先查再 redact，訊息不會把金鑰帶出去。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/admin/admin.go` | `AdminError`、`_audit` | `Error`、`New`、`Errorf`、`StatusOf`、`Execer`、`Audit` |
| `internal/admin/text.go` | `_text`、`record_error` | `Text`、`OptionalText`、`hasControl`、`RecordError`、`truncateRunes` |
| `internal/admin/query.go` | 共用 SQL／JSON 輔助 | `Queryer`、`queryMaps`、`emailPattern`、`nullableInt`、`jsonDetail`、`pythonValue` |
| `internal/admin/service.go` | `_environment`、`is_admin`、`account_allowed`、`sync_users`、`_list`、`list_users`、`save_user`、`revoke_user`、`_page`、`_integer`、`_boolean` | `Service`（`ListUsers`／`SaveUser`／`RevokeUser`／`SyncUsers`／`RecordLogin`／`DisplayName`）、`Page`、`Integer`、`Boolean`、`Like`、`list`、`cancelNotStartedJobs` |
| `internal/admin/keys.go` | `list_keys`、`save_key`、`delete_key`、`_key_value`、`_fingerprint`、`_encrypt`／`_decrypt` | AES-256-GCM、`KeyValue`、`CredentialRedactor`、`ListKeys`、`SaveKey`、`DeleteKey`、`providers` |
| `internal/admin/records.go` | `LogTables`、`_filters`、`list_records`、`resolve_error`、`job_logs`、`export_csv`、`_csv_line` | `filters`、`pythonISO`、`UsageGroups`、`ListRecords`、`ResolveError`、`JobLogs`、`ExportCSV` |
| `internal/admin/settings.go` | `get_retention`／`save_retention`、`_transcription_retry`、`cleanup` | `Retention`、`SaveRetention`、`TranscriptionRetrySettings`、`Cleanup` |
| `internal/admin/endpoint.go` | `_base_url`、`_safe_endpoint` | `BaseURL`、`SafeEndpoint`、`splitEndpointAuthority`、`urlUnsplit` |
| `internal/admin/services.go` | `list_services`、`save_service`、`delete_service`、`_providers` | `ListServices`、`SaveService`、`DeleteService`、`ManagedProvider` |
| `internal/admin/models.go` | `_model_role`、`_parse_models`、`_public_model`、`list_models`、`test_service`、`test_transcription` | `ModelRole`、`ParseModels`、`ListModels`、`TestService`、`TestTranscription`、注入式 `Completer`／`Transcriber` |
| `internal/admin/overview.go` | `overview` | `Overview`：30 天統計、趨勢、服務列表 |
| `internal/admin/health.go` | `health` | `Health`：9 項檢查、整體狀態、儲存空間與資料庫大小 |
| `internal/admin/maintenance.go` | `maintenance_tick` | `MaintenanceTick`：七項清理依序執行、單項失敗隔離 |
| `internal/admin/updates.go` | `updates.py` | `UpdatesStatus`、`RequestUpdateOperation`、`publicUpdateStatus`、不跟隨 redirect 的 HTTP client |
| `internal/access/access.go`（追加） | `access.emails` | `Emails(role)` |
| `internal/ai/provider.go`（追加） | 無 | `Provider` 新增 `ServiceID`／`ServiceName`／`KeyID` 供用量歸屬 |
| `internal/admin/cross_test.go` | 無（跨語言用） | `TestCrossLanguageHelpers`、`TestCrossLanguageLists`、`TestCrossInputFixtureIsCurrent` |
| `internal/admin/testdata/cross_input.json` | 無（跨語言 fixture） | `base_urls` 15、`safe_endpoints` 4、`models` 11、`payloads` 4 |

## 測試

`internal/admin` 共 44 個測試（`TestCrossLanguage*` 未設環境變數時 skip）：

| 檔案 | 數量 | 重點 |
| --- | --- | --- |
| `internal/admin/scenario_test.go` | 15 | 帳號列表的身分投影與停用篩選、寫入順序、部署角色保護、金鑰加解密與環境列、紀錄篩選（日期／owner／resolved）、CSV 匯出與 audit、保留政策下限、清理 |
| `internal/admin/services_test.go` | 12 | `_base_url` 21 個案例與訊息、`_safe_endpoint` 位址重寫、`_model_role` 18 個案例、`_parse_models` 四種 payload、服務列表合併環境、`save_service` 驗證與預設切換、模型目錄（Bearer／302／1 MiB／壞 JSON）、chat 與 transcription 測試（含 audit 與 attribution） |
| `internal/admin/dashboard_test.go` | 7 | `overview` 的 30 天視窗與趨勢、`health` 的 9 項與狀態升級、`maintenance_tick` 的順序與失敗隔離 |
| `internal/admin/updates_test.go` | 7 | 更新狀態 allowlist／截斷／`can_update`、設定錯誤訊息、URL 驗證、check／install 驗證與 audit、409／503／redirect／過大回應 |
| `internal/admin/cross_test.go` | 3 | 跨語言 helper 輸出、跨語言資料庫列表輸出、fixture 新鮮度 |

`tests/test_go_mcp_errors.py` 另有 3 個 Python 案例驗證 `internal/mcperrors` 與
`mcp_errors.py` 的搜尋／取得結果逐欄相等（含 redaction、截斷、`has_more`、不輸出 owner）。
`tests/test_go_admin.py` 另加 6 個 Python 案例：fixture 存在、helper 逐欄比對、`_base_url`
拒絕訊息、同一資料庫快照的 `list_users`／`list_services`／`list_records` 比對、四種會員角色、
以及 `internal/admin` 實跑。列表比對涵蓋 admin／user／guest／停用帳號、當月用量、影片數、
壞掉的金鑰、DB 與環境服務列、已解與未解錯誤、audit。

## 刻意差異

- **時間注入**：Python 的 `list_users` 直接呼叫 `datetime.now(timezone.utc)`，Go 用
  `Service.Now`（預設 `time.Now`）。測試因此能把「當月」凍結在固定月份；
  跨語言測試仍用真實時鐘，兩邊同一個月。
- **`Service.Now` 與 `admin.Audit` 分開**：`Audit` 走 `store.Now()`，不隨 `Service.Now`
  改變；Python 的 `_audit` 也是真的寫入當下時間。刻意保留這個差異，audit 不該被測試時鐘
  偽造。
- **`Completer`／`Transcriber` 是介面**：`ai` 的 HTTP 層還在 PR-11d，`test_service` 需要真的
  呼叫供應商。Go 以兩個小介面注入，正式接線時換成 `ai` 的實作即可；測試則注入假的
  Completer／Transcriber，不需要網路。
- **HTTP 用 `net/http`**：Python 用 `httpx` 的 `follow_redirects=False`；Go 以
  `http.Client` 自訂 `CheckRedirect` 回 `http.ErrUseLastResponse`，語意相同，沒有新增依賴。
- **`json.dumps` 的空白**：audit detail 由 `jsonDetail` 產生，鍵序固定、`SetEscapeHTML(false)`、
  不加空白；Python 預設加 `, ` 與 `: `。兩邊都只 `json.loads`，跨語言測試比對解碼後物件。
- **`_safe_endpoint` 的 `urllib.parse` 依賴**：Go 沒有 `urllib.parse`，`urlUnsplit` 是本專案
  最小的重寫，只覆蓋 `urlsplit` 會產生的欄位；`uses_netloc` 清單與 `ai` 套件相同
  （http／https／ws／wss／ftp／file）。

## HTTP 接線

PR-11d 讓 `internal/web` 直接使用 `internal/admin` 的服務層，不再只有 Python 能服務管理 API。
已接線的路由包括：使用者、服務、錯誤與 audit 列表；帳號與服務的建立／更新／刪除；模型目錄；
服務測試；登入限流與 API 限流（讀寫）；會員政策（讀寫）；成本、預算、品質、告警（讀取、
設定與確認）與價格目錄（建立／更新／刪除／同步）。回應形狀、狀態碼、`Content-Type` 必須是
`application/json`（含 DELETE）與錯誤訊息都照 `vidora/admin_routes.py`；`access.EndpointCapability`
仍是最後一道權限檢查，viewer 看到的 owner 會遮罩、非 admin 不會拿到預算。

PR-11d 補上其餘路由：`web-search` 設定（GET／PUT）、備份全系列（列表、設定、上傳、下載、
驗證、還原、刪除）、觀看活動與 CSV 匯出、工作重試／取消、使用者分享撤銷，以及
`services/<id>/test-transcription` 上傳。`cmd/vidora` 用 `admin.Service.StartMaintenance`
每 60 秒跑一次 `maintenance_tick`（retention、activity、alerts、rate_limits、user_sessions、
login_activity、geoip、backups），接著 `uploads.cleanup()` 與 `pricing_catalog.tick`，順序與
Python `start_maintenance` 相同；單一步驟失敗只記錄並在下個 tick 重試，不會中斷其他步驟。
`maintenance_tick` 前後另外兩件事也照 `server.py`：啟動時 `restore.recover_pending`、
`media.CleanupOrphans(store.DATA_DIR)`，以及**未包錯誤處理的** `admin.sync_users()`
（失敗就拒絕啟動，Go 回 `無法同步管理員帳號：...`）。
`Completer`／`Transcriber` 目前仍由呼叫端注入，正式切換時換成 `internal/ai` 實作，並把
`Provider.ServiceID`／`ServiceName`／`KeyID` 接到 `usage.Tracker`。
