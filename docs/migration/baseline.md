# 基準線（PR-00）

本文件記錄「Go 重寫前」的實測數字與重現指令。之後每個 PR 驗收都要用同一組指令、
同一台機器規格重跑，並把新數字補進 PR 說明，才可以把「效能未退化」寫進結果。

- 基準提交：`53d61b5`（v1.42.1）
- 量測日期：2026-02（本機，macOS arm64）
- 計畫書：`Go與TypeScript轉換計畫書.md`

## 1. 工具鏈

| 組件 | 版本 | 備註 |
| --- | --- | --- |
| macOS | Darwin arm64 | 與 CI runner 同架構 |
| Python | 3.12.14（`.venv`，由 uv 建立） | CI 亦為 3.12 |
| uv | 0.13.6（當時 CI 固定版；2026-11-24 起 CI 更新為 0.13.9，見 `.github/workflows/security.yml`） | 本機版本可能不同，以 CI 為準 |
| Node.js | 24.20.0 | 前端 harness 與 tsc 流程 |
| npm | 11.19.0 | 隨 Node 24 提供；`frontend/` 以 `npm ci` 安裝 |
| TypeScript | 7.0.2（`frontend/package.json` 固定版） | PR-03 起的唯一前端建置工具，無 bundler |
| `mcp` | 2.3.0 | `requirements-mcp.txt` |
| `sqlcipher3` | 0.6.4 | 必須為原生 SQLCipher 版本，見 `vidora/cipher_check.py` |
| Go | 1.27.3（`/opt/homebrew/bin/go`） | PR-01 起需要；建置需 `-tags 'sqlite_fts5 sqlite_json1'` 與 CGO |
| SQLCipher（Go driver 內嵌） | 4.4.2 / SQLite 3.33.0 | 由 `github.com/mutecomm/go-sqlcipher/v4` 提供，見 `docs/migration/sqlcipher.md` |

## 2. 重現指令

```bash
# 1. 建立乾淨環境
uv venv --clear --seed --python 3.12 .venv
.venv/bin/python -m pip install --only-binary=sqlcipher3 -r requirements.txt -r requirements-mcp.txt

# 2. 確認 SQLCipher 原生功能（加密、PRAGMA、備份）
.venv/bin/python -m vidora.cipher_check

# 3. 全套測試
time .venv/bin/python -m unittest discover -s tests -t .

# 4. 路由文件與程式碼是否一致（PR-00 新增的守門檢查）
.venv/bin/python scripts/export_routes.py --check

# 5. 重新產生黃金樣本（僅在契約刻意變更時）
.venv/bin/python -m tests.fixtures.dataset
```

## 3. 實測結果

| 項目 | 結果 |
| --- | --- |
| `python -m unittest discover -s tests -t .`（PR-00 之前） | **2,057 tests，327.044 秒，OK** |
| `time` 回報 | real 5m27.518s / user 2m37.662s / sys 1m57.319s |
| `python -m vidora.cipher_check` | 通過（加密、錯誤金鑰、備份） |
| `scripts/export_routes.py --check` | 通過（`routes.md 的生成區段與程式碼一致`） |
| PR-00 新增契約測試 | 5 個案例，全數通過 |
| `python -m unittest discover -s tests -t .`（PR-00 之後） | **2,062 tests，317.761 秒，OK** |
| `tests/test_go_server.py`（PR-02） | 14 tests，OK；啟動到可連線中位數 6.4 ms，二進位 13 MB |
| `python -m unittest discover -s tests -t .`（PR-02 之後） | **2,088 tests，340.071 秒，OK** |
| `tests/test_frontend_build.py`（PR-03） | 5 tests，OK；型別檢查通過、重新編譯與 `static/home.js` 逐位元組相同 |
| `python -m unittest discover -s tests -t .`（PR-03 之後） | **2,093 tests，336.749 秒，OK** |
| `python -m unittest discover -s tests -t .`（PR-04 之後） | **2,093 tests，328.690 秒，OK** |
| `go test -tags 'sqlite_fts5 sqlite_json1' ./...`（PR-02） | OK；`config`/`web` 共 23 個測試項目 |
| `python -m unittest discover -s tests -t .`（PR-05 之後） | **2,093 tests，338.490 秒，OK**；前端全部改由 `tsc` 產出，測試數未變 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/store/`（PR-06） | OK；3 支測試檔、8 個案例，含兩支 Python 黃金樣本比對 |
| `python -m unittest discover -s tests -t .`（PR-06 之後） | **2,098 tests，332.558 秒，OK**；新增 `tests/test_go_store.py` 的 5 個案例 |
| `scripts/export_store_writes.py`（PR-06c） | 17 個寫入操作，逐步快照比對通過；Python 基準 136,831 bytes |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./...`（PR-07） | OK；access／account／auth／config／db／geoip／store／transport／web 九個套件 |
| `scripts/export_auth.py --check`（PR-07） | current；七個區段、16 個 session 案例、61 組 endpoint，樣本 40,674 bytes |
| `python -m unittest discover -s tests -t .`（PR-07 之後） | **2,108 tests，339.542 秒，OK**；新增 `tests/test_go_auth.py` 的 10 個案例 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./...`（PR-08） | OK；`share` 套件 4.664 秒（8 個黃金樣本案例 + 26 個情境測試），十個套件全部通過 |
| `scripts/export_share.py --check`（PR-08） | current；七個區段，樣本 26,937 bytes |
| `python -m unittest discover -s tests -t .`（PR-08 之後） | **2,120 tests，368.997 秒，OK**；新增 `tests/test_go_sharing.py` 的 12 個案例 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/jobs/ ./internal/store/`（PR-10a） | OK；`internal/jobs` 8 個情境測試、`internal/store` 的 `TestJobsGolden` 14 個黃金樣本 |
| `scripts/export_jobs.py --check`（PR-10a） | current；14 個區段，樣本 17,333 bytes |
| `python -m unittest discover -s tests -t .`（PR-10a 之後） | **2,145 tests，344.175 秒，OK**；新增 `tests/test_go_jobs.py` 的 15 個案例 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/ai/ ./internal/corrections/ ./internal/store/`（PR-10b B1） | OK；`TestAIGolden` 14 個、`TestCorrectionsGolden` 7 個、`TestLanguageGolden` 6 個黃金樣本子測試 |
| `scripts/export_ai.py --check`（PR-10b B1） | current；`internal/ai/testdata/ai.json` 93,959 bytes（四個區段）、`internal/store/testdata/language.json` 13,309 bytes（六個區段） |
| `python -m unittest discover -s tests -t .`（PR-10b B1 之後） | **2,157 tests，346.972 秒，OK**；新增 `tests/test_go_ai.py` 的 12 個案例 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/textlayout/ ./internal/segmentation/`（PR-10b B2） | OK；`TestTextLayoutGolden` 9 個區段、`TestSegmentationGolden` 6 個區段，兩者各在 0.1 秒內完成 |
| `scripts/export_text.py --check`（PR-10b B2） | current；`internal/textlayout/testdata/layout.json` 165,552 bytes（九個區段）、`internal/segmentation/testdata/segmentation.json` 15,131 bytes（六個區段） |
| `scripts/gen_unicode_tables.py --check`（PR-10b B2） | up to date；東亞寬度 121 段、組合類別 192 段，與 Python 3.12.14 的 Unicode 15.0.0 一致 |
| `python -m unittest discover -s tests -t .`（PR-10b B2 之後） | **2,176 tests，350.070 秒，OK**；新增 `tests/test_go_text.py` 的 19 個案例 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/ai/ ./internal/chapters/ ./internal/speech/`（PR-10b B3） | OK；`internal/ai` 六支測試共 59 個黃金樣本子測試（provider 20、shaping 13、replies 4、translate 7、correct 5、summary 10）、`TestChaptersGolden` 8 個群組、63 個樣本案例、`TestSpeechGolden` 5 個區段，整批 0.3 秒內完成 |
| `go test -race -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/speech/`（PR-10b B3） | OK；`TranscribeVideo` 的 5 個情境測試在 race detector 下通過 |
| `scripts/export_ai3.py --check`（PR-10b B3） | current；`internal/ai/testdata/provider.json` 380,654 bytes（24 個區段）、`internal/chapters/testdata/chapters.json` 767,877 bytes（8 個）、`internal/speech/testdata/speech.json` 23,969 bytes（6 個） |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=20 -run TestGoogleIdentityCookieRoundTrip ./internal/share/`（PR-10b B3） | OK；修正機率性失敗後連跑 20 次全綠 |
| `python -m unittest discover -s tests -t .`（PR-10b B3 之後） | **2,205 tests，396.535 秒，OK**；新增 `tests/test_go_ai3.py` 的 29 個案例 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/downloader/`（PR-10c） | OK；5 支測試檔、55 個案例（golden 7 個區段、guard 11、proxy 10、download 12、playlist 15+4） |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/archive/`（PR-11a） | OK；5 支測試檔，43 個案例執行、2 個跨語言案例在無環境變數時 skip |
| `go test -race -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/archive/`（PR-11a） | OK；flock 與 `Activity` 的併發案例在 race detector 下通過 |
| `scripts/export_archive.py --check`（PR-11a） | current；`internal/archive/testdata/archive.json` 4 個區段 |
| `python -m unittest discover -s tests -t .`（PR-11a 之後） | **2,247 tests，374.426 秒，OK**；PR-10c 的 32 個案例與 PR-11a 的 10 個案例皆已納入 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/pricing/`（PR-11b B1） | OK；`golden_test.go` 10 個、`sync_test.go` 10 個案例，另 1 個跨語言案例在無環境變數時 skip |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/quality/`（PR-11b B1） | OK；3 支測試共 18 個報表案例，10 萬列樣本以單一交易寫入後 9.3 秒完成 |
| `scripts/export_pricing.py --check`（PR-11b B1） | current；`internal/pricing/testdata/pricing.json` 11 個區段 |
| `scripts/export_quality.py --check`（PR-11b B1） | current；`internal/quality/testdata/quality.json` 10 個日期、18 個報表 |
| `scripts/gen_fold_table.py --check`（PR-11b B1） | up to date；1,427 個折疊碼位與 Python 3.12.14 的 NFKC＋casefold 一致 |
| `tests/test_go_pricing.py`（PR-11b B1） | 6 tests，OK；三個產生器漂移守門、兩個 Go 套件實跑、同一資料庫的 status／lookup／list 逐欄比對、`stale` 與壞來源 URL |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/costs/`（PR-11b B2） | OK；`golden_test.go` 7 個、`scenario_test.go` 17 個案例，另 1 個跨語言案例在無環境變數時 skip |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/usage/`（PR-11b B2） | OK；`usage_test.go` 19 個、`scenario_test.go` 14 個案例 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/pricing/`（PR-11b B2） | OK；`Querier`／`LookupIn` 不改變原有 20 個案例的結果 |
| `scripts/export_costs.py --check`（PR-11b B2） | current；`internal/costs/testdata/costs.json` 8 個區段 |
| `tests/test_go_costs.py`（PR-11b B2） | 5 tests，OK；產生器漂移守門、`internal/costs` 實跑、同一資料庫的月報／預算／告警逐欄比對、帳本狀態齊備、預算只警告 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/alerts/`（PR-11b B3） | OK；`golden_test.go` 9 個、`scenario_test.go` 14 個案例，另 1 個跨語言案例在無環境變數時 skip（3.3 秒） |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/account/`（PR-11b B3） | OK；`activity_test.go` 3 個＋`activity_scenario_test.go` 9 個案例 |
| `scripts/export_alerts.py --check`（PR-11b B3） | current；`internal/alerts/testdata/alerts.json` 10 個區段，`acknowledge` 的時間以 `mock.patch` 凍結 |
| `tests/test_go_alerts.py`（PR-11b B3） | 4 tests，OK；產生器漂移守門、`internal/alerts` 實跑、同一資料庫的首次評估與第二輪（冷卻遞增／resolve）快照比對 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/admin/`（PR-11c C1–C5） | OK；`scenario_test.go` 15 個、`services_test.go` 12 個、`cross_test.go` 3 個案例，其中 2 個跨語言案例在無環境變數時 skip |
| `tests/test_go_admin.py`（PR-11c C1–C5） | 6 tests，OK；helper fixture 逐欄比對、`_base_url` 拒絕訊息、同一資料庫快照的 users／services／errors／audit 比對、四種會員角色、`internal/admin` 實跑 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/admin/`（PR-11c C6） | OK；新增 `dashboard_test.go` 7 個、`updates_test.go` 7 個，共 44 個案例（2 個跨語言案例在無環境變數時 skip） |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/mcperrors/`（PR-11c C6） | OK；`mcperrors_test.go` 6 個、`cross_test.go` 1 個，共 7 個案例（跨語言在無環境變數時 skip） |
| `tests/test_go_mcp_errors.py`（PR-11c C6） | 3 tests，OK；未初始化、redaction／截斷／`has_more`、同一資料庫的搜尋與取得逐欄比對 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/updater/`（PR-11c C6） | OK；`spec_test.go` 8 個、`updater_test.go` 7 個、`server_test.go` 5 組、`engine_test.go` 8 個案例 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./...`（PR-11c C6） | OK；`go vet` 無輸出、`gofmt -l internal cmd` 無輸出 |
| `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./...`（PR-11d 管理路由） | OK；`go vet` 無輸出、`gofmt -l internal cmd` 無輸出 |
| `tests/test_go_server.py`（PR-11d 管理路由） | 16 tests，OK；`/api/app-version` 與管理 API 401 契約 |
| `python -m unittest discover -s tests -t .`（PR-11c C6 之後） | **2,271 tests，410.682 秒，OK**；新增 `tests/test_go_mcp_errors.py` 的 3 個案例 |
| `python -m unittest discover -s tests -t .`（PR-11d 管理路由之後） | **2,273 tests，419.865 秒，OK**；新增 `tests/test_go_server.py` 的 `/api/app-version` 與管理 API 401 案例 |
| `python -m unittest discover -s tests -t .`（PR-11c C1–C5 之後） | **2,268 tests，413.887 秒，OK**；新增 `tests/test_go_admin.py` 的 6 個案例 |
| `python -m unittest discover -s tests -t .`（PR-11b B3 之後） | **2,262 tests，398.701 秒，OK**；新增 `tests/test_go_alerts.py` 的 4 個案例 |
| `python -m unittest discover -s tests -t .`（PR-11b B2 之後） | **2,258 tests，396.563 秒，OK**；新增 `tests/test_go_costs.py` 的 5 個案例 |

2,057 是 PR-00 之前的基線；PR-00 新增 `tests/test_migration_contract.py` 的 5 個案例後為
**2,062**。兩次皆為 OK，且舊案例沒有被刪除或跳過。
PR-03 只新增 5 個建置守門測試，沒有改動其他案例；PR-04 未新增測試，改由既有 harness 驗證行為不變。
PR-05 把剩下的 10 支前端腳本換成 TypeScript，測試數與 PR-04 相同（2,093）；
行為等價由既有的 Node harness 與 `tests/test_frontend_build.py` 的逐位元組重編譯比對把關。
PR-06 不改動 Python 行為，只新增 `tests/test_go_store.py` 的 5 個案例；Go 端另以兩支黃金樣本
證明讀寫結果與 `vidora/store.py` 一致，取代「逐行翻譯」的閱讀式檢查。詳見 `docs/migration/store.md`。
PR-07 同樣不改動 Python 行為，新增 `tests/test_go_auth.py` 的 10 個案例（4 個樣本同步守門 +
6 個 Go 套件執行）。`scripts/export_auth.py` 的 `--check` 需要固定 `jti`，因此 exporter 以
`uuid.UUID(hex=JTI)` 餵給 `auth.uuid.uuid4`；沒有這個補丁，每次產生的樣本都不同、漂移守門
會永遠紅燈。詳見 `docs/migration/auth.md`。
PR-08 同樣不改動 Python 行為，新增 `tests/test_go_sharing.py` 的 12 個案例（7 個樣本與契約守門 +
5 個 Go 套件執行）。Go 端在此階段第一次跑滿 `internal/share` 的資料庫情境測試，因此量到一個
Python 沒有的死鎖：連線層只有一條連線，交易內若再向池子要連線就會永久阻塞；修法與影響面見
`docs/migration/sharing.md`。全 Go 測試由 4.3 秒（`auth`）到 5.1 秒（`store`）不等，總計遠低於
Python 全套，PR-12 併入 CI 的預算仍充足。全套 Python 由 339.5 秒增至 369.0 秒（+8.7%），
增量幾乎都來自 `tests/test_go_sharing.py` 內啟動 Go 測試的編譯與執行。
PR-10a 不改動 Python 行為，新增 `tests/test_go_jobs.py` 的 15 個案例（14 個樣本語意斷言 +
1 個 Go 套件執行）。全套 2,145 tests、344.2 秒，回到 PR-08 之前的量級：`tests/test_go_jobs.py`
只跑兩個 Go 套件，編譯快取命中後幾乎不佔時間。`internal/jobs` 的 8 個情境測試以真實 SQLCipher
資料庫驗證 lease 回收、過期 worker 不得覆寫新結果與取消不發布部分結果，全部在 1 秒內完成。

PR-10b B2 同樣不改動 Python 行為，新增 `tests/test_go_text.py` 的 19 個案例（16 個樣本語意
斷言 + 2 個產生器漂移守門 + 1 個 Go 套件執行）。這一批的除錯成本幾乎都在「輸出正確但少了一項」：
`reading_speed_exceeded` 完全不產生、`manual_breaks.translated` 從 `null` 變成 `[]`、每段 cue 只切
出一片、中文字被切成半個字。這四種都不會讓程式崩潰，只會讓畫面悄悄變差，因此樣本以逐葉路徑
diff（`collectDiffs`）回報差異，而不是只說「不相等」。兩支 Go 套件合計不到 0.2 秒，全套 Python
由 346.972 秒增至 350.070 秒（+0.9%），增量只有編譯 `internal/textlayout` 的時間。

PR-10b B3 是 PR-10b 裡唯一有併發的一批，也是第一批需要注入 `http.Client` 與 completion 腳本的測試。新增 29 個 Python 案例（26 個樣本語意斷言 + 2 個樣本同步守門 + 1 個 Go 套件執行），三個 Go 套件合計 0.3 秒；全套 Python 由 350.070 秒增至 396.535 秒（+13.3%），增量幾乎都是 `tests/test_go_ai3.py` 啟動 `go test` 時編譯 `internal/ai`（含 380 KB 的樣本）與 `internal/chapters`（768 KB）的時間。這一批也讓一個潛伏的機率性失敗現形：`TestGoogleIdentityCookieRoundTrip` 原本把憑證最後一個字元換成 `0` 來模擬竄改，但尾字元只帶部分有效位元、也可能本來就是 `0`，約有 6% 的機率「竄改」後內容不變；改成翻轉中段字元並以 `-count=20` 驗證。`go mod tidy` 之後 `go.mod`／`go.sum` 與 PR-09 基準完全相同：即時轉錄的 WebSocket 連線屬於 PR-11，B3 只移植 URL 與訊息整形，因此不需要 `github.com/coder/websocket`。


PR-11b B1 同樣不改動 Python 行為，新增 `tests/test_go_pricing.py` 的 6 個案例（3 個產生器漂移
守門 + 2 個 Go 套件執行 + 1 個跨語言逐欄比對）。這一節第一次出現「Go 讀 Python 寫的資料庫、
再由 Python 判定結果」的雙向驗證：`internal/pricing/cross_test.go` 由環境變數取得資料庫與案例，
輸出 status／lookup／list，Python 端用同一份資料算出期望值後逐欄比對，比對的是**字串契約**
（價格、`model_key`、時間格式），不是結構。品質報表則暴露了 JSON 數字型別的落差：Python 的
`average_ms`／`success_rate` 是 float，序列化為 `50.0`，Go 若以 `json.Number` 保留原文就是
`50`；樣本比對因此把 `json.Number` 遞迴轉成 `float64`，而不是放寬斷言。`internal/quality` 的
18 個報表案例要在 10 萬列上跑，逐列隱式交易原本要 80 秒，改成單一交易加預備語句後降到 9.3 秒，
仍在全套預算內。全套 Python 由 374.426 秒增至 390.286 秒（+4.2%）。

成本層把跨語言驗證推到「同一顆加密資料庫、兩邊各寫一半」：Python 建立 `ai_pricing`、`ai_cost_settings` 與五筆 `ai_usage`（含 `pending`、`unknown` 與完全沒有 token 的三態），Go 的 `cross_test.go` 再跑 `costs.reserve`／`finalize`，輸出三個月的報表、budget、alert 與壞月份錯誤，Python 端用 `costs.report()`／`budget_alerts()` 逐欄比對。金額比對的是字串，不是浮點數；`Decimal` 的尾零、half-up 微美元與 floor 美元三種語意都必須逐字相同。`internal/usage` 不參與跨語言比對，改以 14 個真實交易的情境測試釘住拒絕順序與帳本殘留。全套 Python 由 390.286 秒增至 396.563 秒（+1.6%）。

> 為什麼重要：Go 版每個 PR 都必須證明「不是靠刪測試變綠」。
> 判準是通過數只增不減，且 `test-matrix.md` 的每一列都仍指向存在的檔案。

## 4. CI 對照

`.github/workflows/ci.yml` 的 `tests` job（self-hosted macOS ARM64，20 分鐘上限）：

1. `actions/checkout`（`persist-credentials: false`）
2. `astral-sh/setup-uv`（當時固定 0.13.6；現為 0.13.9，見 `.github/workflows/security.yml`）→ `uv venv --clear --seed --python 3.12`
3. `actions/setup-node`（Node 24）
4. `python -m pip install --only-binary=sqlcipher3 -r requirements.txt -r requirements-mcp.txt`
5. `python -m vidora.cipher_check`
6. `python -m unittest discover -s tests -t .`

本機 327 秒，CI 有 20 分鐘上限，餘裕約 3.6 倍。**Go 版測試必須維持在同一上限內**；
PR-12 把 Go 測試併入同一個 job 之前，先確認總時數不超過 15 分鐘。
所有 action 都以 commit SHA 釘住（與倉庫既有政策一致），新增 action 同樣要比照。

## 5. 已知限制

1. **Go 工具鏈已安裝但不預設在 PATH**：`go` 位於 `/opt/homebrew/bin/go`；PR-01／PR-02
   已用 Go 1.27.3 完成相容性與骨架驗證，`tests/test_go_sqlcipher.py`、`tests/test_go_server.py`
   缺 Go 時會 skip。CI 尚未加入 Go job，該工作屬 PR-12。
   另注意：Go 測試必須帶 `-tags 'sqlite_fts5 sqlite_json1'`，否則 FTS5 測試會以
   `no such module: fts5` 失敗（是建置標籤問題，不是程式缺陷）。
2. **SQLCipher 二進位相依**：Go 版（PR-01）的相容性驗收只能靠 `cipher_check` 等價測試，
   不能只看「能開啟」。基準輸出即 `vidora/cipher_check.py` 的三項檢查。
3. **時間量測雜訊**：327 秒是單次量測，±10% 屬正常波動。比較時以「測試數與是否 OK」為準，
   耗時僅作為回歸的輔助訊號。
4. **S3 與 FFmpeg 缺口**：見 `test-matrix.md` §2 的「缺口」列；本基準不涵蓋真實 S3／FFmpeg
   中斷情境。PR-09 已補上 `internal/media/s3_test.go`（假 S3 的請求形狀、逾時以外的錯誤路徑）
   與 `playback_test.go`／`storyboard_test.go`（逾時公式、缺編碼器、壞輸出），但**仍不對真實
   S3 端點或真實 ffmpeg 二進位發送**，真實環境屬部署後冒煙測試。
5. **背景工作的外部相依仍有缺口**：PR-10a 只覆蓋 job lifecycle 與 worker pool；真實的
   `yt-dlp` 下載、FFmpeg 轉錄與 AI Provider 皆不在本基準內，改以 Mock 驗證（PR-10b／PR-10c）。
   PR-11a 的 `internal/archive` 以真實 SQLCipher 檔案測試備份與還原，但**不對真實 S3 端點或
   真實 Docker 執行**；跨語言互通由 `tests/test_go_archive.py` 以同一把 `VIDORA_ARCHIVE_KEY`
   雙向驗證，真實環境的備份／還原演練仍屬 PR-13 的切換檢查。
   lease 存活判斷在跨主機時一律視為活著（無法區分 crash 與網路分區），此為刻意的保守取捨。
   PR-10c 的 `download_test.go` 用一支假 `yt-dlp` shell 腳本取代真實二進位，因此驗證的是
   「參數、環境變數、透過代理、輸出解析」的契約，不是 `yt-dlp` 自己的行為；真實
   `yt-dlp`／`googlevideo` CDN 的端到端下載屬部署後冒煙測試。

## 6. 更新規則

- 任何 PR 改動測試數或耗時 → 更新 §3 表格，並保留舊值（附註日期）。
- 新增 CI 步驟 → 同步更新 §4。
- 基準提交變更（例如切到 Go 主線）→ 在 §1 記錄新提交，不要覆寫歷史段落。
