# PR-11b：成本估算與用量歸屬

本文件是 PR-11b 後段（costs／usage）的決策紀錄與實測結果。契約來源是
`vidora/costs.py`（331 行）與 `vidora/usage.py`（267 行）：每一筆 AI 請求的歸屬
（誰付費、算哪個月、擋不擋）、價格快照、可跨用量保留期限的月結，以及管理員看到的估算報表。
Go 只重寫實作，不改語意。

## 結論

- **金額從頭到尾是十進位字串**：`input_usd_per_million` 之類的費率乘以 token 數，結果本身就是
  微美元，唯一的四捨五入是「每筆請求一次」的 half-up。`internal/costs/decimal.go` 以
  `math/big.Int` 自製 `decimal`：保留 `Decimal(str)` 的尾零（`1.000*80/100` 得 `0.800`）、
  除法使用 ideal exponent（`1*80/100` 得 `0.8`）、`_micro` 是 `ROUND_HALF_UP`（不是 pricing
  目錄用的 half-even，兩者刻意各自實作，避免一方改動波及另一方）、`_usd` 是 floor 配非負餘數
  （`-1` 得 `-1.999999`）。
- **快照不可變，重算只發生在「還沒有價格」時**：`reserve` 在用量交易的同一條
  `BEGIN IMMEDIATE` 內寫下當下的費率；`finalize` 只處理 `pending` 的列，重複呼叫是 no-op；
  之後改價或刪價都不影響已 finalize 的列。安裝 schema 時，早於成本層的歷史用量一律進
  `unknown`（不是「今天的價格」），`TestScenarioInstalledHistoryWaitsForAMatchingPrice`
  驗證補上價格後才估得出來。
- **歸屬先於推論**：`usage.Service.Reserve` 是單一交易，依序做 share 開啟檢查 → 帳號額度 →
  本月用量 → 角色 → 訪客上限 → 拒絕理由 → 寫 `ai_usage` → 合併／刪除 `ai_activity` →
  `costs.Reserve` → commit。**被擋下的請求也會 commit**（先寫下 `blocked` 列再回錯誤），
  否則管理員看不到被擋的嘗試；`TestScenarioQuotaBlocksBeforeSending` 斷言 callback 一次都沒被
  呼叫。
- **拒絕理由有固定順序**：匿名放行 → 帳號停用（403）→ 訪客無分享（403）→ 訪客配額（429）→
  帳號月配額（429）→ 無金鑰（503）。順序本身就是契約：先停用再談配額，才不會對停用帳號洩漏
  「他的額度還剩多少」。
- **失敗只留下安全描述**：`SafeError` 沿包裝鏈找 `HTTPStatus()`，得到
  `AI 供應商回應 HTTP {code}；未保存供應商回應內容。`；`admin.Error` 原樣保留；其餘只寫型別名。
  供應商回應（含使用者內容）不進 `service_errors`，`TestScenarioFailureIsRecordedSafely` 守住。
- **token 捕獲保留「未回報」與「回報 0」的差別**：`Tracker.Capture` 只記錄供應商真的送來的
  計數；缺一個就留 nil，最後進 `unknown` 而不是 0。同一份用量區塊優先序
  （`usage` → `usage_metadata` → `usageMetadata`）與 `usage or usage_metadata or usageMetadata`
  的 falsy 語意都保留：空物件換下一個拼法，truthy 但非物件則整筆放棄。
- **重複提問不會雙重計費**：`share.Claim` 以 `request_hash` 認同一個邏輯問題，重送時回 409
  且不留半筆帳；`TestScenarioDuplicateQuestionIsRefusedOnce` 同時斷言 `ai_usage`、
  `ai_cost_ledger`、`ai_cost_monthly` 都沒有殘列。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/costs/decimal.go` | `_decimal`、`_micro`、`_usd`、`Decimal` | `exact`（保留 scale 的整數＋十進位指數）、`parseExact`、`multiply`、`divideExact`、`roundHalfUp`、`usd` |
| `internal/costs/validate.go` | `_month`、`_paging`、`_decimal` 的輸入整形 | `decimalValue`、`decimalText`、`floatText`、`monthValue`、`paging`、`pyIntValue` |
| `internal/costs/ledger.go` | `install_schema`、`reserve`、`finalize`、`_adjust`、`_snapshot`、`reconcile`、`resolve_stale_pending`、`reprice_missing` | `Service`（`InstallSchema`／`Reserve`／`Finalize`／`Reconcile`／`RepriceMissing`／`ResolveStalePending`／`Backfill`）、`adjust`、`snapshot`、`microEstimate`、`Price`、`Catalog` |
| `internal/costs/service.go` | `get_budgets`／`save_budgets`、`report`、`_coverage`、`_warning`、`budget_alerts`、`list_pricing`、`save_pricing`、`delete_pricing` | `Service`（`GetBudgets`／`SaveBudgets`／`Report`／`BudgetAlerts`／`ListPricing`／`SavePricing`／`DeletePricing`）、`Budgets`、`Alert` |
| `internal/admin/text.go` | `admin._text`、`admin._audit`、`record_error` | `Text`、`OptionalText`、`ServiceError`、`RecordError`（redact 先於截斷） |
| `internal/pricing/service.go`（追加） | `pricing_catalog` 的查詢入口 | `Querier`、`LookupIn`（讓成本層在交易內查目錄） |
| `internal/usage/usage.go` | `_request_hash`、`context`、`RequestHash`、`Provider`、`service_id`／`display_name` | `Context`、`NewContext`、`RequestHash`、`Provider`、`ServiceIDFor`、`DisplayName`、`LastUsage` |
| `internal/usage/service.go` | `_account`、`_month_usage`、`_refusal`、`_charge`、`reserve`、`call`、`_settle` | `Service`（`Reserve`／`Call`）、`shareOwner`、`monthUsage`、`refusal`、`charge`、`settle` |
| `internal/usage/safe.go` | `safe_error` | `HTTPFailure`、`SafeError`、`errorName` |
| `internal/usage/tracker.go` | `_USAGE_FIELDS`、`capture_tokens`、`_tokens` | `Tracker`、`Capture`、`usageBlock`、`truthy`、`tokenValue` |
| `internal/costs/cross_test.go` | 無（跨語言用） | `TestCrossLanguageReport`：讀 `VIDORA_COSTS_DB`／`_MONTHS`／`_OUT`，輸出月報、budget、alert 與壞月份錯誤 |
| `scripts/export_costs.py` | 無（fixture 產生器） | 產生 `internal/costs/testdata/costs.json`，支援 `--check` |

fixture：`internal/costs/testdata/costs.json`（`constants`、`decimals` 25、`micro` 11、`usd` 8、
`months` 12、`paging` 15、`warnings` 10、`coverage` 5，共 8 個區段）。

## 測試

`internal/costs` 共 25 個測試、`internal/usage` 共 33 個（`TestCrossLanguageReport` 未設環境變數時 skip）：

| 檔案 | 數量 | 重點 |
| --- | --- | --- |
| `internal/costs/golden_test.go` | 7 | `decimal` 25 個輸入（bool／float／指數／超界／底線）、`_micro` 11 組、`_usd` 8 組、`_month` 12 組、`_paging` 15 組、`_warning` 10 組、`_coverage` 5 組 |
| `internal/costs/scenario_test.go` | 17 | 每筆一次的四捨五入、缺 token 與缺價格、快照不可變、改價後只補舊帳、保留期與重複 finalize、大量值仍精確、報表不含供應商文字、啟動時結清中斷請求、驗證失敗整筆回滾且 audit 不帶 payload、預算只警告、併發 finalize 只計一次、目錄價後補 |
| `internal/costs/cross_test.go` | 1 | 在 Python 寫入的帳本上輸出三個月的報表、budget、alert 與壞月份錯誤，供 `tests/test_go_costs.py` 比對 |
| `internal/usage/usage_test.go` | 19 | `RequestHash` 九種非法輸入、`NewContext` 匿名／截斷／無 share 忽略 request id、`LastUsage` 補 `total_tokens` 且回副本、`Capture` 四種供應商拼法與 falsy 區塊、`SafeError` 四條路徑、`Provider` 名稱回退 |
| `internal/usage/scenario_test.go` | 14 | 成功記帳與成本、無 usage 區塊留 unknown、配額擋下不送出、停用帳號、訪客無 share、訪客配額、share 記在分享者、匿名消耗連結額度、額度用盡、重複問題 409 無殘列、缺金鑰、失敗安全描述、`ai_activity` 合併、nil Context |

`tests/test_go_costs.py` 另加 5 個 Python 案例：`export_costs.py --check`、`internal/costs` 實跑、
同一資料庫的報表／budget／alert／錯誤逐欄比對（三個月）、帳本狀態齊備（known+unknown／pending／
空月份）、以及「只警告不阻擋」的預算語意。

## 刻意差異

- **`contextvars` → 顯式 `*usage.Context`**：Python 用 `contextvars` 讓 `ai` 模組不必知道歸屬，
  Go 選擇把 `*Context` 傳進 `usage.Service.Call`，呼叫端看得見「這通電話算誰的」。
  `nil` Context 直接執行 callback、完全不記帳，對應 Python 沒有 `context()` 時的行為。
- **型別名靠 `reflect`**：`safe_error` 的 `type(error).__name__` 在 Go 沒有等價物，
  `errorName` 取 `reflect.TypeOf(err).Name()`；`errors.New` 產生的錯誤因此顯示 `errorString`
  而不是 `error`。這是刻意的：與其猜一個名字，不如顯示真實型別。
- **`HTTPFailure` 介面而非 `__cause__`**：Python 沿 `raise ... from error` 的 `__cause__` 鏈找
  `HTTPError`；Go 的 `errors.Unwrap` 鏈上沒有狀態碼，因此 `internal/ai.PlainError` 補上
  `Status` 與 `HTTPStatus()`，`internal/usage` 只依賴這個介面。方向是單向的
  （`ai` → `usage`），未來 `ai` 要記帳也不會造成循環匯入。
- **`json.dumps` 的空白**：`save_budgets` 寫入 `ai_cost_settings.payload` 時，Python 的
  `json.dumps` 預設加 `, ` 與 `: `，Go 寫緊湊格式。兩邊都只 `json.loads`／`json.Unmarshal`，
  因此 `get_budgets()` 的輸出相同；跨語言測試比對的是解碼後的物件。
- **panic 不記 token**：Python 的 `finally` 一定會 finalize；Go 的 `settle` 走 `defer`，但
  panic 展開時 `Tracker` 仍是空的，因此該筆記為 `unknown` 並由 `RecordError` 留下型別名。
  正常錯誤路徑（含 `context` 取消）與 Python 一致。
- **`operation` 截斷以 rune 計**：`operation[:200]` 在 Python 是字元，Go 用 `truncateRunes`，
  避免把多位元組字元切成半個。

## 尚未接線

本段交付的是服務層：`usage.Service` 需要注入 `share`／`account`／`costs`，`ai` 端要呼叫
`Tracker.Capture` 後把 `details` 交給 `settle`。把 `/api/admin/costs/*`、`/api/usage/*` 的路由
接上、以及在 `internal/ai` 的請求路徑呼叫 `usage.Call`，屬於 PR-11d（HTTP 接線）。
`share.Error`／`admin.Error` 轉成 HTTP 狀態的對照也在 PR-11d 一併處理。
