# 測試對照表（PR-00）

把計畫書 §6.3 的十一項業務矩陣、§7 安全驗收，對應到**現有測試檔案**與**目標 PR**。
Go 版每個 PR 驗收時，必須在「Go 對應測試」欄填入實際測試名稱並貼上通過輸出，
不得以「有測過」概括（§11、附錄 D.2）。

- 契約規格：`docs/migration/contract.md`
- 路由清單（凍結基準）：`docs/migration/routes.md`
- 基準數據：`docs/migration/baseline.md`

## 1. 現況基準

| 項目 | 數值 |
| --- | --- |
| Python 測試檔 | 86 個 `tests/test_*.py`（含本 PR 新增的 1 個） |
| 測試案例 | 2,062（`unittest discover`） |
| 前端 harness | 14 個 `tests/frontend/*.mjs` |
| 全套耗時 | 約 318～327 秒（見 `baseline.md`） |

### 1.1 PR-00 新增的契約守門測試

`tests/test_migration_contract.py`（5 個案例）：

| 測試 | 守住的東西 |
| --- | --- |
| `test_generated_regions_are_fresh` | `docs/migration/routes.md` 的兩張生成表與程式碼一致（生成器已於 PR-13 移除，此列僅存歷史紀錄） |
| `test_public_routes_match_frozen_list` | 公開路由凍結在 `tests/fixtures/public_routes.json`（現由 Go 測試 `internal/web/public_route_freeze_test.go` 繼續守住） |
| `test_every_admin_suffix_has_a_capability` | 每個可達的管理員後綴都有 `access.endpoint_capability`（例外須有理由） |
| `test_dataset_matches_golden_file` | `tests/fixtures/dataset.json` 可重現 |
| `test_documents_only_reference_existing_test_files` | 本目錄文件不得引用已刪除的測試檔 |

`tests/fixtures/dataset.json` 是跨語言共用的黃金樣本：資料夾 + 影片 + 字幕修訂 + 分享。
它只包含呼叫端看得見的值（無 UUID／時間／token），Go 測試可以重建同一份資料並逐欄比對。

## 2. §6.3 業務邏輯矩陣

| 功能 | 正向（現有測試） | 反向／邊界（現有測試） | 目標 PR | Go 對應測試 |
| --- | --- | --- | --- | --- |
| 登入 | `test_login.py`、`test_login_transport.py`（合法身分、cookie 屬性） | `test_login_transport.py`（偽造 state、錯誤簽章）、`test_sessions.py`、`test_login_limits.py`（撤銷、限流） | PR-07 | `internal/auth/golden_test.go`、`internal/web/transport_test.go` |
| 權限 | `test_owner_isolation.py`、`test_membership.py`（本人可存取、訪客白名單） | `test_owner_isolation.py`（跨帳號 IDOR）、`test_admin_roles.py`（角色越權） | PR-06／PR-07 | `internal/access/golden_test.go`（角色矩陣與 61 組 endpoint） |
| 影片 | `test_library.py`、`test_uploads.py`、`test_streaming.py`（上傳與播放） | `test_uploads.py`（過大／型別）、`test_streaming.py`（Range 錯誤）、`test_owner_isolation.py`（非法路徑） | PR-09 | `internal/media/golden_test.go`、`range_test.go`、`uploads_test.go`、`tests/test_go_media.py` |
| 字幕 | `test_subtitle_editing.py`、`test_subtitle_versions.py` | `test_subtitle_consistency.py`（舊 revision 不得覆寫）、`test_subtitle_layout.py` | PR-06／PR-10b | `internal/store` 讀寫層（PR-06）；排版與分段見 `internal/textlayout/golden_test.go`、`internal/segmentation/golden_test.go`、`tests/test_go_text.py` |
| 分享 | `test_sharing.py`、`test_folder_sharing.py`、`test_share_google.py` | `test_sharing.py`（額滿／過期／撤銷）、`test_share_changes.py`、`test_share_ai_routes.py`（併發） | PR-08 | `internal/share/golden_test.go`、`internal/share/scenario_test.go`、`tests/test_go_sharing.py` |
| AI | `test_chat.py`、`test_ai_providers.py`、`test_ask_suggestions.py` | `test_ai_providers.py`（429／超時／錯誤回應）、`test_chat.py`（取消） | PR-10b | `internal/ai/golden_test.go`（預算／檢索／追問）、`internal/corrections/golden_test.go`、`internal/store/language_golden_test.go`、`tests/test_go_ai.py`、`internal/textlayout/golden_test.go`、`internal/segmentation/golden_test.go`、`tests/test_go_text.py`；Provider／協定／整形／摘要／翻譯／校正見 `internal/ai/*_test.go`，章節見 `internal/chapters/chapters_test.go`，轉錄見 `internal/speech/speech_test.go`，Python 守門為 `tests/test_go_ai3.py` |
| 影片匯入 | `test_import_url.py`、`test_downloader.py`（YouTube 網址正規化、播放清單列舉、上限過濾） | `test_downloader.py`（內網／metadata 端點、重新導向、`file://` 等 scheme、大小與片長上限）、`test_import_url.py`（非播放清單網址） | PR-10c | `internal/downloader/golden_test.go`（位址政策 292 筆、訊息與限制）、`guard_test.go`（11 情境）、`proxy_test.go`（10 情境：重新導向、`CONNECT`、hop-by-hop）、`download_test.go`（12 情境）、`playlist_internal_test.go`（15 個 fixture 案例）、`tests/test_go_downloader.py` |
| Jobs | `test_jobs.py`、`test_job_routes.py` | `test_jobs.py::LeaseTests`（重複領取、lease 過期、release） | PR-10a | `internal/store/job_golden_test.go`、`internal/jobs/scenario_test.go`、`tests/test_go_jobs.py` |
| S3 | `test_streaming.py`、`test_storage_encryption.py`（以 `FakeStorage` 驗流程） | `internal/media/s3_test.go`（假 S3：500 時來源保留、404 刪除冪等、缺憑據拒建） | PR-09 | `internal/media/s3_test.go` |
| FFmpeg | `test_exports.py`、`test_embed_captions.py`、`test_storyboards.py`、`test_speech.py` | **缺口**：無「中斷／Timeout／錯誤輸入」的明確案例 | PR-09／PR-10 | `internal/media/playback_test.go`、`storyboard_test.go`（Timeout 公式、缺編碼器、壞輸出、失敗記憶） |
| Backup | `test_admin_backups.py`、`test_archive_crypto.py` | `test_admin_backups.py`（錯密碼、篡改、截斷）、`test_archive_crypto.py` | PR-11a | `internal/archive/crypto_test.go`、`pack.go` 的 `VerifyArchive`（錯金鑰、篡改、截斷、PAX 拒絕）、`internal/archive/backup_test.go`、`restore_test.go`、`lock_test.go`、`interop_test.go`、`tests/test_go_archive.py` |
| 價格目錄與品質統計 | `test_pricing_catalog.py`（目錄解析、`MIN_ROWS`、同步狀態）、`test_admin_quality.py`（分組、抽樣、p95） | `test_pricing_catalog.py`（304、超量 payload、壞 URL、`MIN_ROWS` 取消更新、`q` 過長／控制字元）、`test_admin_quality.py`（嚴格日期、1–93 天、群組與抽樣上限、錯誤 `duration_ms`） | PR-11b | `internal/pricing/golden_test.go`、`sync_test.go`、`cross_test.go`（跨語言）、`internal/quality/golden_test.go`、`tests/test_go_pricing.py` |
| 用量歸屬與成本 | `test_admin_costs.py`（四捨五入、快照、月報、`estimate_complete`）、`test_admin_usage.py`（記帳、配額、匿名額度） | `test_admin_costs.py`（缺價格／缺 token 一律 unknown、保留期、重複 finalize、併發 finalize）、`test_admin_usage.py`（停用帳號、訪客無分享、重複提問 409、缺金鑰、失敗不含供應商文字）、`test_share_ai_routes.py`（匿名額度用盡） | PR-11b | `internal/costs/golden_test.go`（`exact`／`_micro`／`_usd`／`_month`／`_paging`／`_warning`／`_coverage`）、`internal/costs/scenario_test.go`（17 情境）、`internal/costs/cross_test.go`（跨語言）、`internal/usage/usage_test.go`（19）、`internal/usage/scenario_test.go`（14）、`tests/test_go_costs.py` |
| 營運告警與登入活動 | `test_admin_alerts.py`（22 案例：設定型別、分頁、ack、`evaluate` 的去重與 resolve）、`test_login_activity.py`（裝置、網路、風險旗標、prune） | `test_admin_alerts.py`（webhook 目標的 `_global` 邊界、5 次退避後 `failed`、逾時 claim 回收）、`test_login_activity.py`（多地址 `many_ips`、跨洲 `impossible_travel`、`days`／`limit` clamp） | PR-11b | `internal/alerts/golden_test.go`（10 個 fixture 區段：設定、分頁、ack、29 個 URL、34 個位址、payload 簽章、退避）、`internal/alerts/scenario_test.go`（14 情境）、`internal/alerts/cross_test.go`（跨語言）、`internal/account/activity_test.go`、`internal/account/activity_scenario_test.go`（9 情境）、`tests/test_go_alerts.py` |
| Docker 更新 | `test_docker_updater.py`、`test_docker_ci.py` | `test_docker_updater.py`（中斷、權限不足、回滾）、`test_docker_credential_store.py` | PR-11c／PR-12 | `internal/updater/spec_test.go`（跨語言 fixture）、`updater_test.go`（7 情境）、`server_test.go`（5 組 HTTP 契約）、`engine_test.go`（8 個 Unix socket 情境）、`internal/admin/updates_test.go`（7 組橋接） |
| MCP 錯誤查詢 | `test_mcp_errors.py` | `test_mcp_errors.py`（未初始化、壞金鑰、redaction、`has_more`） | PR-11c | `internal/mcperrors/mcperrors_test.go`（6 情境）、`cross_test.go`（1）、`tests/test_go_mcp_errors.py`（3 案例） |
| Google Drive 備份與重新授權 | 無 Python 基準（Go 時代功能）：`internal/gdrive/gdrive_test.go`（連線封存、備份上傳、略過未變、重新授權後續傳）、`internal/web/gdrive_test.go`（路由端到端）、`tests/vue/admin/gdrive-panel.test.ts`、`tests/frontend/admin_harness.ts`（google-drive 區塊） | `internal/gdrive/gdrive_test.go`（invalid_grant 標記、invalid_client 不銷毀授權、授權失效／中斷連線／憑證錯誤／token 端點連不上各整批一次停、連線與備份互斥、收尾摘要不失真）、`internal/web/gdrive_test.go`（授權失效 409） | —（非遷移列；v1.103.1 錯誤修正） | `internal/gdrive/gdrive_test.go`、`internal/web/gdrive_test.go` |

**缺口處理規則**：上表標「缺口」的兩列，不要求在 PR-00 補齊（會變成範圍蔓延）；
但對應 PR 開工前必須先補一個會失敗的測試，再實作。缺口以本文件為準，不得只在 PR 說明裡口頭提及。

## 3. 併發與競態（§6.3 尾段）

安全關鍵案例必須有 **≥2 個同時執行的請求**，驗證交易不違反不變條件。
現有以 `ThreadPoolExecutor` 實際併發的測試：

| 檔案 | 併發驗證的不變條件 |
| --- | --- |
| `tests/test_sharing.py` | 分享觀看次數上限（不得超額） |
| `tests/test_share_changes.py` | 內容修訂與通知的競態 |
| `tests/test_share_google.py` | 允許信箱的併發授權 |
| `tests/test_library_conflicts.py` | 移動／刪除衝突（`BEGIN IMMEDIATE`） |
| `tests/test_folder_library.py` | 資料夾排序與移動 |
| `tests/test_streaming.py` | Range 串流與刪除 |
| `tests/test_login_limits.py` | 登入限流計數 |
| `tests/test_admin_usage.py`、`test_admin_alerts.py`、`test_admin_backups.py`、`test_admin_costs.py`、`test_admin_operations.py` | 管理員操作的計數與狀態 |
| `tests/test_chapters.py` | 章節修訂競態 |

Go 版必須以 `go test -race` 重跑同一批案例；PR-09／PR-10 另需真正的多連線併發測試。

## 4. 安全驗收（§7）

| 項目 | 現有測試 | 目標 PR |
| --- | --- | --- |
| OAuth state／callback／身分 | `test_login_transport.py`、`test_login.py` | PR-07 |
| Cookie 簽章、恆定時間比較 | `test_sessions.py`、`test_user_sessions.py` | PR-07 |
| Session 過期／撤銷／停用 | `test_sessions.py`、`test_user_sessions.py`、`test_membership.py` | PR-07 |
| Cookie 屬性（HttpOnly／Secure／SameSite／Path） | `test_login_transport.py`、`test_sessions.py` | PR-07 |
| CSRF／Origin／Fetch Metadata | `test_login_transport.py`、`test_review_fixes.py` | PR-07 |
| Owner 隔離、角色越權 | `test_owner_isolation.py`、`test_admin_roles.py` | PR-06／PR-11 |
| 訪客與正式登入隔離 | `test_membership.py`、`test_sharing.py` | PR-08 |
| SQL Injection | 參數化查詢 + `test_library.py` 的查詢字串案例 | PR-06 |
| XSS | `test_frontend_contract.py`、`test_sharing_frontend.py` | PR-04／PR-05 |
| Path Traversal | `test_exports.py`、`test_admin_backups.py` | PR-09／PR-11 |
| SSRF／URL Scheme | `test_downloader.py`、`test_import_url` 相關案例 | PR-10c（`guard_test.go`、`proxy_test.go`） |
| 請求大小限制 | `test_uploads.py`、`test_login_transport.py` | PR-09 |
| JSON 型別／非法輸入 | 各 API 測試的 400 案例（見 `contract.md`） | 各 PR |
| SQLCipher 金鑰缺失 | `test_storage_encryption.py`、`test_migrations.py` | PR-01 |
| 錯誤金鑰不得建立空 DB | `test_storage_encryption.py` | PR-01 |
| 備份完整性與還原失敗保護 | `test_admin_backups.py`、`test_archive_crypto.py` | PR-11 |
| 正式／測試資料隔離 | `tests/helpers.py`（每案獨立 temp DB） | PR-06 |
| 金鑰不落 Logs | `test_admin_operations.py`、`test_review_fixes.py` | PR-11 |
| 工具鏈（Gitleaks／Semgrep／Trivy／zizmor／Dependabot） | `.github/workflows/ci.yml` | PR-12（另加 `govulncheck`） |

PR-07 把前六列（OAuth state、Cookie 簽章、Session 撤銷、Cookie 屬性、CSRF／Origin、登入限流）
的 Go 對應測試補齊：`internal/auth/golden_test.go` 以 `scripts/export_auth.py` 產生的
`internal/auth/testdata/auth.json` 逐欄比對 Python 行為（含 16 個撤銷／過期案例與兩種限流序列），
`internal/transport/golden_test.go` 比對 canonical origin 與信任代理判定，
`internal/web/transport_test.go` 驗 middleware 的 403／429 與安全性標頭。
`tests/test_go_auth.py` 守住樣本同步並確認這些 Go 測試真的被執行。

PR-08 補上分享授權的 Go 對應測試：`internal/share/golden_test.go` 以 `scripts/export_share.py`
產生的 `internal/share/testdata/share.json` 逐欄比對 Python 行為（`TestConstantsMatchPython`、
`TestSettingsMatchPython`、`TestPasswordFixtures`、`TestTokenDerivationMatchesPython`、
`TestEmailMatchesPython`、`TestMaskedEmailMatchesPython`、`TestStatusMatchesPython`、`TestStatusMessages`），
`internal/share/scenario_test.go` 的 26 個情境測試覆蓋額度、續期、撤銷、密碼與白名單變更、來源變更、
資料夾選片、匿名 AI 與管理員撤銷；`TestConcurrentOpenOfOneViewLinkIssuesExactlyOneGrant`
以八個 goroutine 同時開啟 `max_views = 1` 的連結，斷言只有一個成功（計畫書 §6.3 的併發驗收）。
`tests/test_go_sharing.py` 守住樣本同步並確認這些 Go 測試真的被執行。
注意：Go 連線層只有一條連線（`SetMaxOpenConns(1)`），交易的序列化由資料庫連線保證，
因此本階段的併發測試證明「不變條件不被違反」，真正的多連線壓測留給 PR-09／PR-10。

PR-10b B2 補上文字排版的 Go 對應測試：`scripts/export_text.py` 產生
`internal/textlayout/testdata/layout.json`（9 個區段）與 `internal/segmentation/testdata/segmentation.json`
（6 個區段），`internal/textlayout/golden_test.go`、`internal/segmentation/golden_test.go` 逐欄比對；
`tests/test_go_text.py` 守住樣本同步、`unicode_tables.go` 與 `unicodedata` 一致，並確認兩支 Go
套件真的被執行。B2 全程是純函式，沒有併發面，因此本節的併發清單不變。

PR-10b B3 補上 AI 服務層：`scripts/export_ai3.py` 產生 `internal/ai/testdata/provider.json`（24 個
區段）、`internal/chapters/testdata/chapters.json`（8 個）、`internal/speech/testdata/speech.json`
（6 個）。`internal/ai` 的六支測試（provider 20、shaping 13、replies 4、translate 7、correct 5、
summary 10）、`internal/chapters`（8 群組、63 個樣本案例）與 `internal/speech`（5 區段 + 5 個
`TranscribeVideo` 情境）逐欄比對；`tests/test_go_ai3.py` 守住樣本同步並確認三個套件真的被執行。
B3 首次引入併發：`TranscribeVideo` 以 worker pool 平行轉錄，`go test -race ./internal/speech/`
是必要步驟，情境測試覆蓋順序與進度、續傳、重試與 clip 錯誤、取消、零 clip。
`TestGoogleIdentityCookieRoundTrip` 在 B3 期間修正了一個機率性失敗：原本把憑證最後一個字元換成
`0`，但 base64 尾字元只有部分位元有效（且可能本來就是 `0`），改為翻轉中段字元後以 `-count=20`
壓測通過。

PR-10c 補上影片匯入與 SSRF 防護：`scripts/export_downloader.py` 產生
`internal/downloader/testdata/downloader.json`（8 個區段）。`golden_test.go` 逐筆比對 292 個位址的
公網判定與五條使用者訊息；`guard_test.go` 覆蓋 scheme、憑證、連接埠、重新解析與重新導向；
`proxy_test.go` 是這一節的重點——它證明 `yt-dlp` 走的本機代理會擋下內網目標、metadata 端點、
`CONNECT` 到 loopback 與鏈式重新導向，且被封鎖的目標連一次連線都沒收到，回應 403／502 分級正確；
`download_test.go` 以假 `yt-dlp` 腳本驗證 metadata 階段就先拒絕超量、下載後再檢查磁碟實際大小、
播放清單失敗原因與缺 `yt-dlp` 的訊息。`tests/test_go_downloader.py` 守住樣本同步並確認套件真的被執行。
刻意差異（代理取代 monkey-patch、`sanitizeJSON` 處理 `NaN`）見 `docs/migration/downloader.md`。

PR-11a 補上加密備份、封存驗證與還原：`scripts/export_archive.py` 產生
`internal/archive/testdata/archive.json`（`crypto`／`limits`／`messages`／`safe_names` 四區段）。
`crypto_test.go` 以 Python 產生的密文驗證 Go 解得的明文不變（v2 與 v3 各一），並逐筆比對
`SafeName` 與 `human`；`backup_test.go`、`restore_test.go`、`lock_test.go` 覆蓋 registry 上限、
上傳短流／超量、每日排程、保留策略、離線與線上還原、還原失敗回滾（含 `-wal`／`-shm` 清理）、
journal 阻擋與 `RecoverPending`、跨進程 flock 的 timeout 與 `ctx` 取消、`Activity` 的
快照屏障與拒絕升級。**跨語言是這一節的重點**：`tests/test_go_archive.py` 讓 Go 讀 Python 的
`.vdb`、也讓 Python 的 `backups.verify_archive` 讀 Go 的 `.vdb`，並斷言被竄改的封存兩邊都拒絕，
直接對應計畫書 §5 的 R-13。`go test -race ./internal/archive/` 為必要步驟（flock 與
`Activity` 的計數都在併發路徑上）。刻意差異（flock 的 `syscall.Flock`、Windows no-op、
`Activity` 以進程內狀態近似 thread-local、audit 以獨立連線執行、tar 用 GNU 格式）見
`docs/migration/archive.md`。

PR-11b 補上價格目錄與品質報表：`scripts/export_pricing.py` 產生
`internal/pricing/testdata/pricing.json`（11 個區段）、`scripts/export_quality.py` 產生
`internal/quality/testdata/quality.json`（10 個日期、18 個報表案例）。價格層的重點是**字串契約**：
`_price` 的 `Decimal` half-even 量化以 `math/big.Int` 重寫，`model_key` 的 NFKC + casefold 由
`scripts/gen_fold_table.py` 從參考解譯器產生 1,427 個碼位的表，三個產生器都以 `--check` 守門。
`sync_test.go` 以 `httptest` 覆蓋首次安裝、interval 跳過、304、`MIN_ROWS` 取消、404／500／逾時、
超量 body、BOM 與錯誤清理。**跨語言是這一節的重點**：`internal/pricing/cross_test.go` 在
Python 寫入的同一顆加密資料庫上輸出 status／lookup／list，`tests/test_go_pricing.py` 與
Python 的結果逐欄比對，並另外驗證 `stale` 與壞來源 URL 兩條狀態路徑。刻意差異（時間格式、
JSON 數字型別、`pyInt` 只收整數）見 `docs/migration/pricing.md` 與 `docs/migration/quality.md`。

PR-11b 後段補上用量歸屬與成本估算：`scripts/export_costs.py` 產生
`internal/costs/testdata/costs.json`（8 個區段），把 `Decimal` 驗證、`_micro` 的 half-up、
`_usd` 的 floor、`_month`／`_paging` 與 `_warning` 的門檻釘在 Python 的輸出上。
`internal/costs/scenario_test.go` 的 17 個情境覆蓋「每筆請求只四捨五入一次」、缺 token／缺價格一律
`unknown`、快照不可變與保留期後的補價、`reconcile` 結清中斷請求、驗證失敗整筆回滾且 audit 不帶
payload。**跨語言是這一節的重點**：`internal/costs/cross_test.go` 在 Python 寫下的帳本上輸出三個月的
報表、budget、alert 與壞月份錯誤，`tests/test_go_costs.py` 與 `costs.report()`／`budget_alerts()`
逐欄比對，並另外確認帳本狀態齊備（known+unknown／pending／空月份）與「預算只警告不阻擋」。
`internal/usage` 的 33 個測試守住歸屬本身：`usage_test.go` 檢查 `request_hash` 的九種非法輸入、
`operation` 以 rune 截斷、`last_usage` 補 `total_tokens`、四種供應商拼法與 falsy 區塊的讀法、
`safe_error` 的四條路徑；`scenario_test.go` 的 14 個情境以真實交易驗證拒絕順序（停用 403 →
訪客無分享 403 → 訪客配額 429 → 帳號配額 429 → 缺金鑰 503）、被擋下的請求仍留 `blocked` 列、
匿名額度記在連結上、重複提問 409 不留殘列。刻意差異（`contextvars` → 顯式 `*Context`、
`reflect` 取型別名、`HTTPFailure` 介面取代 `__cause__`、panic 不記 token）見
`docs/migration/costs.md`。

PR-11b 也把營運告警與登入活動搬過來：`scripts/export_alerts.py` 產生
`internal/alerts/testdata/alerts.json`（`defaults` 19、`bounds` 8、`settings` 20、`paging` 15、
`acknowledge` 6、`urls` 29、`addresses` 34、`collect` 21、`delivery` 1、`backoff` 7），
把「嚴格整數型別」、19 個設定鍵、`_global` 的 composite 判定（`fec0::1` 為真、
`224.0.0.1` 與 `ff00::1` 只有 `is_global` 為真）與簽章 payload 釘在 Python 的輸出上。
`scenario_test.go` 的 14 個情境覆蓋五個來源的收集、冷卻內去重、ack 在新一輪重置、
來源失敗不清舊列、設定在收集期間被改就整輪放棄、5 次退避後 `failed`、live claim 不被搶與
逾時 claim 回收；`Sender` 介面讓這些案例完全不出網。**跨語言是這一節的重點**：
`internal/alerts/cross_test.go` 在 Python 種好的同一顆加密資料庫上連續評估兩輪，
`tests/test_go_alerts.py` 以快照比對首次評估的 5 列與第二輪的 `occurrences`／resolve。
登入活動同時修正 `ListFor`／`Summary`／`Prune` 的邊界語意（Python 是 clamp，不是「非正數回預設」），
由 `internal/account/activity_scenario_test.go` 的 9 個情境守住。刻意差異（`Sender` 介面、
`math.RoundToEven`、sweeper 必須 commit）見 `docs/migration/alerts.md`。

PR-11c 把 `admin.py` 的服務層搬過來，跨語言驗證分兩條線。第一條是**純函式 fixture**：
`internal/admin/testdata/cross_input.json` 有 15 個 API 網址、4 個顯示端點、11 個模型與
4 種模型目錄 payload；`internal/admin/cross_test.go` 輸出 `_base_url`／`_safe_endpoint`／
`_model_role`／`_parse_models` 的結果，`tests/test_go_admin.py` 用 Python 的同一組函式逐欄
比對（含 400 的訊息與 `filtered` 的定義）。第二條是**同一顆加密資料庫**：
`tests/test_go_admin.py` 以原生 SQL 種出四種會員角色（admin／user／guest／停用）、當月用量、
影片數、壞掉的金鑰、DB 與環境服務列、已解與未解錯誤及 audit，快照後讓 Go 的
`TestCrossLanguageLists` 跑 `ListUsers`／`ListServices`／`ListRecords("errors")`／
`ListRecords("audit")`，四份 JSON 與 Python 的 `admin.list_users`／`list_services`／
`list_records` 完全相等。`TestSafeEndpoint` 另外把 CPython `urlunsplit` 的
「netloc 為空且 path 不以 `/` 開頭」與「path 以 `//` 開頭」兩個分支釘住，
`not a url` 必須原樣回來，不能被補成 `https://not a url`。刻意差異（時間注入、
`Completer`／`Transcriber` 介面、audit 用真實時鐘）見 `docs/migration/admin.md`。

C6 補上儀表板、MCP 錯誤查詢與 Docker Updater。`internal/admin/dashboard_test.go` 用固定
`Now` 驗證 30 天視窗、趨勢補 0、`success_rate` 的 `null`、9 項健康檢查的狀態升級，以及
維護 tick 的順序與失敗隔離。`internal/mcperrors` 在 Python 種好的同一顆資料庫上搜尋與取得，
`tests/test_go_mcp_errors.py` 逐欄比對 redaction、截斷、`has_more` 與「不輸出 owner」。
Updater 沒有跨語言資料庫，改用 `internal/updater/testdata/cross.json` 鎖住 split image、
canonical repository、network endpoints、fingerprint、image 版本／平台與掛載保留；
狀態機以假的 Engine 跑 7 個情境，HTTP 契約與 Unix socket Engine client 各自用
`httptest`／假 daemon 驗證。管理端橋接的 `can_update` 重算、409／503、redirect 拒絕與
audit 由 `internal/admin/updates_test.go` 守住。細節見 `docs/migration/updater.md`。

PR-11d 把管理 API 接上 `internal/web`。`internal/web/admin_test.go` 的 12 個案例涵蓋
登入限流與 API 限流的讀寫往返、會員政策、成本（viewer 遮罩 owner、非 admin 移除預算）、
預算與價格目錄的建立／更新／刪除／同步，以及未登入與非管理員的拒絕路徑。
`tests/test_go_server.py` 的 16 個案例包含 `/api/app-version` 與 `internal/web` 實跑的
管理 API 401 契約。細節見 `docs/migration/admin.md`。

### 中文轉錄及字幕修復

| 範圍 | 對應測試 |
| --- | --- |
| Vue 字幕編輯器時間標示與跳轉、合併後來源定位及編輯失效 | `tests/vue/captions/subtitle-editor-mutations.test.ts` 的「依播放時間跳轉，編輯仍使用原始時間」 |
| 舊版字幕編輯器的原文與譯文跳轉、合併後與同來源獨立譯文定位、編輯失效及重載 | `tests/frontend/captions-harness.ts` 的 classic playback uses repaired tracks until an edit or reload、`tests/frontend/markup-contract.ts` |
| 播放副本轉檔後，暫存目錄清理前須完成鏡像寫入 | `internal/media/playback_mirror_lru_test.go` 的 TestDescribeInconclusiveProbeGraceThenEncodeFallback |
| 舊 ASS 時間量化後重匯、相同起點的播放定位 | `internal/captions/timeline_test.go` 的 TestReimportedASSClock |
| 舊稿播放、原始時間與 JSON 下載 | `internal/web/captions_download_test.go` 的 TestCaptionTimelineContract、`internal/captions/timeline_test.go` 的 TestReadableTimeline |
| 影片詳情的選填播放資料 | `internal/web/openapi_inventory_test.go` 的 TestOpenAPICaptionTimeline |
| 跨語言分句及稀疏字詞時間 | `internal/web/translation_groups_test.go` 的 TestChineseWholePhraseTranslation、`internal/segmentation/findword_test.go` 的 TestSparseChineseWordTimes |
| 台灣繁體用詞及自訂詞庫 | `internal/ai/taiwan_terms_test.go` 的 TestTaiwanTermCoverage、TestTaiwanCorrectionAndReview |

舊版播放器由 `tests/frontend/markup-contract.ts` 核對資料來源。短尾段、英文匯出與逗號後的半句分別由 TestShortChineseTail、TestBundleOriginalTimestamps、TestChineseWholePhraseTranslation 驗證。

v1.124.0 驗收輸出節錄（執行方式見 [驗收清單](../../specs/010-chinese-captions/tasks.md)）

```text
--- PASS: TestCaptionTimelineContract (0.20s)
--- PASS: TestBundleOriginalTimestamps (0.20s)
--- PASS: TestOpenAPICaptionTimeline (0.02s)
--- PASS: TestChineseWholePhraseTranslation (0.00s)
--- PASS: TestTaiwanTermCoverage (0.00s)
--- PASS: TestTaiwanCorrectionAndReview (0.00s)
--- PASS: TestSparseChineseWordTimes (0.00s)
--- PASS: TestShortAlignedBoundary (0.00s)
--- PASS: TestReadableTimeline (0.00s)
--- PASS: TestLegacyChineseGroupKeepsBothSourceIDs (0.00s)
--- PASS: TestShortChineseTail (0.00s)
--- PASS: TestMixedCollapsedTimes (0.00s)
--- PASS: TestReimportedASSClock (0.00s)
--- PASS: TestDescribeInconclusiveProbeGraceThenEncodeFallback (0.28s)
✓ tests/vue/captions/subtitle-editor-mutations.test.ts > 依播放時間跳轉，編輯仍使用原始時間 6ms
CAPTIONS_OK classic playback uses repaired tracks until an edit or reload
CAPTIONS_HARNESS_OK 24
```

## 5. 維護規則

1. 新增功能 → 先在此表新增一列（含預期測試檔名），再寫測試。
2. 刪除或改名測試 → 同一 PR 內更新本表；不得留下指向不存在檔案的列。
3. 契約變更（`contract.md`）→ 同步更新本表與受影響測試（附錄 D.2 第 5 條）。
4. 「缺口」列只能由對應 PR 關閉，關閉時把實際測試名稱寫進「Go 對應測試」欄。

## 雙語字幕與一次下載

[驗收步驟](../../specs/011-caption-zip/tasks.md)涵蓋下列測試。

| 範圍 | 對應測試 |
| --- | --- |
| 逐字時間與中英文轉錄、校正、覆核及翻譯提示 | TestTaiwanSpeechPrompt、TestSpeechTimingAndEnglishReview、TestTaiwanTranslationRequests |
| 分頁運算總量及耗盡後保留字幕 | internal/captions/phrases_test.go 的 TestPaginationWorkLimit、TestPaginationFallback |
| 省略號與舊稿分頁回退 | internal/captions/phrases_test.go 的 TestCaptionEllipsis、TestPhrasePagesRetryAtLaterTimestamp、TestPhrasePagesAbandonUnusableCuts |
| 英文長句與中文子句時間、ASS 換行 | TestLongEnglishClauseKeepsQuantity、TestGroupedChinesePhrases、TestChineseLineCut、TestPhrasePlaybackAndDownload |
| 分頁不影響整句跳轉與自動切句 | TestOpenAPICaptionTimeline、TestSplitPreservesPagedTranslation、TestPhrasePlaybackAndDownload、tests/vue/captions/captions-store.test.ts、tests/frontend/captions-harness.ts、tests/frontend/harness.ts |
| ZIP 與單檔內容、播放器換行、工作區下載 | TestCaptionTimelineContract、tests/frontend/captions-harness.ts、tests/vue/jobs/export-language.test.ts |
| 背景檢查完成後的快取清理 | TestEvictionRetriesExpiredInconclusiveProbe、TestEvictionProbesUnknownMirrorBeforeEvicting |

v1.125.0 驗收輸出節錄

```text
--- PASS: TestTaiwanTranslationRequests (0.00s)
--- PASS: TestTaiwanSpeechPrompt (0.00s)
--- PASS: TestSpeechTimingAndEnglishReview (0.00s)
--- PASS: TestCaptionTimelineContract (0.24s)
--- PASS: TestPhrasePlaybackAndDownload (0.21s)
--- PASS: TestSplitPreservesPagedTranslation (0.25s)
--- PASS: TestOpenAPICaptionTimeline (0.01s)
--- PASS: TestLongEnglishClauseKeepsQuantity (0.00s)
--- PASS: TestGroupedChinesePhrases (0.00s)
--- PASS: TestCaptionEllipsis (0.00s)
--- PASS: TestPhrasePagesRetryAtLaterTimestamp (0.00s)
--- PASS: TestPhrasePagesAbandonUnusableCuts (0.00s)
--- PASS: TestPaginationWorkLimit (0.00s)
--- PASS: TestPaginationFallback (0.12s)
--- PASS: TestChineseLineCut (0.00s)
--- PASS: TestEvictionProbesUnknownMirrorBeforeEvicting (0.02s)
--- PASS: TestEvictionRetriesExpiredInconclusiveProbe (0.02s)
--- PASS: TestMatchesVersionFile (0.00s)
```

## v1.126.0 翻譯與閱讀複審

Go 測試 `TestShortResponseRejectsNextSentence`、`TestTranslationReviewPreservesIDsAndTimes`、`TestReviewedAssetsKeepValidatedDraft`、`TestTranslationPreviewExtraReviews` 檢查重試、複審、時間及回退。字幕測試 `TestBridgeEnglishNounPhrase`、`TestShortLineUsesOnlyFreeTime` 檢查詞組與短句。Vue 的 review-rounds、upload-service 與共用字幕測試檢查輪數及排版。

發版前在本機以合成資料執行複審、長片、請求參數及字幕回歸測試，通過輸出如下。

```text
--- PASS: TestReviewedAssetsKeepValidatedDraft (0.00s)
--- PASS: TestShortResponseRejectsNextSentence (0.00s)
--- PASS: TestTranslationReviewPreservesIDsAndTimes (0.00s)
--- PASS: TestLongReviewRechecksEachSourceChunk (0.00s)
--- PASS: TestShortReviewCanRemoveMisplacedClause (0.00s)
--- PASS: TestBridgeEnglishNounPhrase (0.00s)
--- PASS: TestShortLineUsesOnlyFreeTime (0.00s)
--- PASS: TestBridgeBeforeExtendingShortLine (0.00s)
--- PASS: TestReviewRoundJSONIntegers (0.00s)
--- PASS: TestCreateTranslateJobValidatesScope (4.73s)
--- PASS: TestTranslationPreviewExtraReviews (4.26s)
--- PASS: TestShortSourceUsesPlaybackGapWithoutEditing (0.00s)
--- PASS: TestResumableUploadRoundTrip (2.07s)
```

## v1.127.0 雙語字幕與閱讀品質

[規格與驗收步驟](../../specs/013-subtitle-quality/tasks.md)包含下列契約與回歸測試。所有影片與模型回覆均以合成資料模擬。

| 需求 | 對應測試 |
| --- | --- |
| 新工作預設兩輪、明選 0 或 1、舊工作及失敗重試 | internal/web 的 TestNewJobReviewDefault、TestLegacyJobAndUploadReviewSettings、TestReviewRoundJSONIntegers，internal/store 的 TestCorrectionRepairPinnedIndependentlyOfTranslationReview |
| 單一網址、播放清單預覽及確認的輪數，重送沿用與衝突 | internal/web 的 TestImportSourceResolutionsAndStoreChosenVideo、TestImportReviewRoundsValidation、TestConfirmPlaylistImportCreatesVideos |
| 上傳至轉錄、同步閱讀及無效輪數 400 不啟動 AI | internal/web 的 TestAudioUploadRunsSharedPipeline |
| 候選翻譯、額外語言及局部失敗後繼續複審 | internal/web 的 TestTranslationPreviewExtraReviews、TestPartialRepairDoesNotSkipSecondRound、TestRejectInvalidDraftAfterExhaustedRepair |
| 閱讀六欄、保留合格前稿、無效時間、數量與歸屬 | internal/ai 的 TestReviewedAssetsKeepValidatedDraft、TestReviewedAssetsRepairOnlyMissingFields、TestRejectUnsupportedUnitsAndEmptyChapterMarkers、TestFigureAttribution、TestLegacyReadingStillWarnsWithoutAddingCalls、TestReadingFailureRecordsSafeReason |
| 雙語時間、跨格式文字及分頁 | internal/captions 的 TestDisplayPagesPreserveExportedCue、TestDenseCaptionPagesRespectTimeBudget，tests/frontend/captions-harness.ts |

另以 internal/version 的 TestComposeUsesReleaseVersion 核對預設映像版本。internal/ai 的 TestTimedReviewKeepsWordRanges、TestReadingRepairFailureRetainsVerifiedFields 及 internal/web 的 TestUnreadableFirstReviewStillRunsSecondRound 核對逐字對時、欄位回退及錯誤復原。

internal/ai 的 TestPartialReadingRepairKeepsEveryVerifiedField 和 TestReadingSecondRoundAfterFirstReviewFails 覆蓋補修部分成功和第一輪失敗後的第二輪複審。

internal/ai 的 TestReadingNumbersAndChapterBoundaries、TestOneRepairPerChunkReview 和 internal/web 的 TestReviewLogsFinalIssue 涵蓋數量、章節、補修上限與紀錄。

internal/ai 的 TestReadingSourceQuote、TestReadingSpanningCue、TestReadingNumeralForms、TestReadingRepairOutcome 和 TestOneRepairPerChunkReview 驗證無引號的直接引述、跨章語音、個位數換寫、補修紀錄與長片單段失敗後的續審。

internal/ai 的 TestReadingRetainsCompatibleFullSummary 驗證雙語數量不一致時，保留搭配舊稿仍能通過核對的欄位。補充短引述、計量換寫與累計失敗段數的案例。

internal/ai 的 TestReadingStrictHelperChecksSource 與 TestReadingCountsOnlyAppliedPairRepair 驗證新稿仍會核對原文，及部分補修僅計入最後採用的欄位。TestSummaryGolden 的 Python 樣本含無法回查的引述，使用舊工作相容入口核對原有六欄和呼叫次數。

internal/ai 的 TestFirstChunkFailureRecordsReason 核對長片初稿失敗時記錄段數與安全原因。TestReadingNumeralForms 涵蓋英文空白、不同連字號的十位及個位數與慣用語，確認分句破折號和換行不會誤合併兩個數字，含空白的連字號及跨行的百位數也不會只取尾數。缺少標點時，百位數後另起一行的大寫詞可能是新句。測試涵蓋 Three minutes later 接逗號、Three minutes passed、前文已有數量終點的 Three people left（含逗號接 and、then、leaving 或後接原因），以及不能切開的 There were ... people left、left on the island、left in the queue、later than planned、and 和 point。另測試 reached 與 left 加地點片語或座位剩餘原因同時出現時，避免把剩餘人數或座位數的尾數獨立採用。逗號接 of whom twenty 或 twenty of whom 的片語也須保留原數量。這些線索用於輔助判斷，語意有歧義時仍須回查原音。

全套競態測試發現 MEGA S4 搬移剛完成時可能誤報中斷。internal/megas4 的 TestStatusReadAllowsMigrationAndCancellation、TestPollSpanningMigrationCompletion、TestGetReportsInterruptedMigration 與 TestStartMigrateRefusesUntilBackendActive 核對取消查詢、跨越工作結束時的快照、真正中斷和啟用前拒絕執行。四項測試加上 -race 各執行十次。

本機合成案例與前端驗收輸出節錄

```text
--- PASS: TestTranslationQuantitiesAndTerms (0.00s)
--- PASS: TestReadingEvidenceRepair (0.00s)
--- PASS: TestRejectUnsupportedUnitsAndEmptyChapterMarkers (0.00s)
--- PASS: TestFigureAttribution (0.00s)
--- PASS: TestReadingFailureRecordsSafeReason (0.00s)
--- PASS: TestLegacyReadingStillWarnsWithoutAddingCalls (0.00s)
--- PASS: TestReviewedAssetsKeepValidatedDraft (0.00s)
--- PASS: TestReviewedAssetsRepairOnlyMissingFields (0.00s)
--- PASS: TestAudioUploadRunsSharedPipeline (2.57s)
--- PASS: TestImportReviewRoundsValidation (0.20s)
--- PASS: TestImportSourceResolutionsAndStoreChosenVideo (0.42s)
--- PASS: TestConfirmPlaylistImportCreatesVideos (0.23s)
--- PASS: TestNewJobReviewDefault (0.00s)
--- PASS: TestLegacyJobAndUploadReviewSettings (0.00s)
--- PASS: TestPartialRepairDoesNotSkipSecondRound (0.18s)
--- PASS: TestRejectInvalidDraftAfterExhaustedRepair (0.20s)
--- PASS: TestReviewRoundJSONIntegers (0.00s)
--- PASS: TestTranslationPreviewExtraReviews (0.19s)
--- PASS: TestCorrectionRepairPinnedIndependentlyOfTranslationReview (1.04s)
--- PASS: TestDisplayPagesPreserveExportedCue (0.00s)
--- PASS: TestDenseCaptionPagesRespectTimeBudget (0.00s)
      Tests  1138 passed (1138)
FRONTEND_HARNESS_SUITE_OK 18
--- PASS: TestComposeUsesReleaseVersion (0.00s)
--- PASS: TestReadingRepairFailureRetainsVerifiedFields (0.00s)
--- PASS: TestTimedReviewKeepsWordRanges (0.00s)
--- PASS: TestUnreadableFirstReviewStillRunsSecondRound (0.20s)
--- PASS: TestPartialReadingRepairKeepsEveryVerifiedField (0.00s)
--- PASS: TestReadingSecondRoundAfterFirstReviewFails (0.00s)
--- PASS: TestReadingNumbersAndChapterBoundaries (0.00s)
--- PASS: TestOneRepairPerChunkReview (0.01s)
--- PASS: TestReviewLogsFinalIssue (0.18s)
--- PASS: TestReadingSourceQuote (0.00s)
--- PASS: TestReadingSpanningCue (0.00s)
--- PASS: TestReadingNumeralForms (0.00s)
--- PASS: TestReadingRepairOutcome (0.00s)
--- PASS: TestReadingRetainsCompatibleFullSummary (0.00s)
--- PASS: TestReadingStrictHelperChecksSource (0.00s)
--- PASS: TestReadingCountsOnlyAppliedPairRepair (0.00s)
--- PASS: TestFirstChunkFailureRecordsReason (0.00s)
--- PASS: TestStartMigrateRefusesUntilBackendActive (0.21s)
--- PASS: TestStatusReadAllowsMigrationAndCancellation (0.21s)
--- PASS: TestPollSpanningMigrationCompletion (0.00s)
--- PASS: TestGetReportsInterruptedMigration (0.17s)
```
