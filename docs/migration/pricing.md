# PR-11b：價格目錄同步

本文件是 PR-11b 前段（pricing）的決策紀錄與實測結果。契約來源是
`vidora/pricing_catalog.py`（505 行）：上游模型價格目錄的抓取、正規化、同步狀態與查詢。
Go 只重寫實作，不改語意。

## 結論

- **價格字串是契約，不是數字**：目錄以 TEXT 儲存 `input_usd_per_million` 等欄位，Python 以
  `Decimal` 量化到小數 6 位（half-even），Go 以 `math/big.Int` 自製 `decimal` 重現同一步驟
  （`internal/pricing/decimal.go` 的 `parseDecimal`／`roundToMicro`／`formatMicro`）。字串指數
  小於 -6 一律視為不合法，避免把 `1e-9` 靜默四捨五入成 0。`TestPrices` 逐筆比對 fixture 的
  32 個輸入與 `TestLabels` 的長度／控制字元規則。
- **模型鍵需要 NFKC + casefold**：`model_key` 會折疊全形字、`ß`、`Ⅻ` 之類的碼位，Go 標準函式庫
  兩者都沒有。`scripts/gen_fold_table.py` 從參考解譯器產生
  `internal/pricing/fold_table.go`（1,427 個碼位），`--check` 在測試中守門；ASCII 直接在程式內
  轉小寫，其餘碼位查表。
- **`MIN_ROWS` 是防護，不是提示**：payload 少於 20 筆可用模型時同步整批取消，並回報
  `價格來源只有 N 筆可用模型，為避免覆蓋既有價格已取消更新。`。這條規則同時擋掉上游改版與
  中間人截斷，`TestSyncRejectsInvalidPayload` 以「先安裝完整目錄、再送 2 筆」驗證舊目錄原封不動。
- **同步狀態機完整保留**：`interval`（未到 `VIDORA_PRICING_SYNC_HOURS` 不抓）、`not_modified`
  （304 只更新 `checked_at`）、`ok`、`error`。`VIDORA_PRICING_SYNC_HOURS=0` 代表停用自動同步，
  `Due` 直接回 false，因此手動同步必須帶 `force=true`；`Tick` 吞掉錯誤只留下狀態列。
  `RecordFailure` 保留先前的 `fetched_at`／`etag`／`row_count`，讓畫面能同時顯示「最後成功」與
  「這次失敗」。
- **來源 URL 驗證與 Python 相同**：只接受 `http`／`https`、長度上限 2,048、不得含空白或控制
  字元；`ftp://` 與空字串都會退回預設 URL 並在 `status()` 標成 `error`（`TestSourceURL`）。
- **查詢語意逐條對齊**：`Lookup` 先比對正規化鍵，未命中才用 `LIKE '%-'||key`（刻意不加
  ESCAPE，因為 Python 也沒加）比對舊目錄的廠商前綴鍵，最後去掉 reasoning effort 後綴重試；
  `ListCatalog` 的 `q` 上限 160 個 rune、控制字元拒絕、`%`／`_`／`\` 以 `ESCAPE '\'` 轉義，
  排序固定為 `deployment, model`。`TestLookup`、`TestListCatalog` 與跨語言測試共同守住。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/pricing/modelkey.go` | `model_key`、`_THRESHOLD`／`_EFFORT`／`_EFFORT_SUFFIX` | `ModelKey`、`foldString`、`mapSeparators`、`mapUnknownRunes`、`collapseDashes` |
| `internal/pricing/fold_table.go` | `unicodedata.normalize("NFKC").casefold()` | 產生檔（`scripts/gen_fold_table.py`），1,427 個非 ASCII 碼位 |
| `internal/pricing/decimal.go` | `_price` 的 `Decimal` 路徑 | `parseDecimal`、`normalizeDecimal`、`compareDecimals`、`roundToMicro`、`formatMicro` |
| `internal/pricing/json.go` | `json.loads` 的物件走訪 | `object`（保留鍵順序）、`decodeJSON`、`decodeValue` |
| `internal/pricing/catalog.go` | `_invalid`、`_label`、`_price`、`_rank`、`_providers`、`parse` | `Parse`、`labelValue`、`priceValue`、`candidateRank`、`providerPriority` |
| `internal/pricing/source.go` | `source_url`、`sync_hours`、`_parse_time`、`_due`、`_CONTROL` | `SourceURL`、`SyncHours`、`parseTime`、`formatTime`、`Due`、`sanitizeError` |
| `internal/pricing/fetch.go` | `fetch` | `Service.Fetch`、`FetchResult`、BOM 去除、大小上限、`userAgent` |
| `internal/pricing/service.go` | `install_schema`、`_replace`、`_save_state`、`sync`、`tick`、`status`、`list_catalog`、`lookup` | `Service`（`InstallSchema`／`Replace`／`Sync`／`Tick`／`Status`／`ListCatalog`／`RecordFailure`）、`Lookup`、`Price`、`pyInt` |
| `internal/pricing/cross_test.go` | 無（跨語言用） | `TestCrossLanguageDump`：讀 `VIDORA_PRICING_DB`／`_CASES`／`_OUT`，輸出 status／lookup／list |
| `scripts/export_pricing.py` | 無（fixture 產生器） | 產生 `internal/pricing/testdata/pricing.json`，支援 `--check` |
| `scripts/gen_fold_table.py` | 無（產生器） | 產生 `fold_table.go`，支援 `--check` |

fixture：`internal/pricing/testdata/pricing.json`（`constants`、`model_keys`、`non_string_keys`、
`prices`、`labels`、`parse`、`source`、`due`、`lookup`、`list`、`status` 共 11 個區段）。

## 測試

`internal/pricing` 共 21 個測試（`TestCrossLanguageDump` 未設環境變數時 skip）：

| 檔案 | 數量 | 重點 |
| --- | --- | --- |
| `golden_test.go` | 10 | 常數、模型鍵、價格／標籤、payload 解析、來源 URL、`Due`、`Lookup`、`ListCatalog`、`Status`（含 stale） |
| `sync_test.go` | 10 | 首次安裝、interval 跳過、304、`MIN_ROWS` 拒絕、HTTP 404／500、逾時、超量 body、`BOM` 與錯誤清理、壞 URL、`Tick` 吞錯、`RecordFailure` 保留快取 |
| `cross_test.go` | 1 | Python 寫入的資料庫上輸出 Go 的 status／lookup／list，供 `tests/test_go_pricing.py` 比對 |

`tests/test_go_pricing.py` 另加 6 個 Python 案例：三個產生器 `--check`、兩個 Go 套件實跑、
同一資料庫的逐欄比對（9 個 lookup、14 組 filter）、以及 `stale` 與壞來源 URL 兩條狀態路徑。

## 刻意差異

- **時間格式**：Go 的 `formatTime` 固定輸出 `2006-01-02T15:04:05.000000+00:00`；Python 的
  `datetime.isoformat()` 在微秒為 0 時會省略小數。`parseTime` 兩邊都能解析對方，因此
  `Status` 的輸出在這種情況下只有字面不同；跨語言測試以 Python 寫入的狀態列比對，不受影響。
- **JSON 數字型別**：Python 的 `average`／`success_rate` 是 float，`json.dumps` 會寫成 `50.0`；
  Go 寫成 `50`。兩者是同一個值，`golden_test.go` 讀 fixture 時把 `json.Number` 轉成 `float64`
  再比對（quality 的 fixture 同此處理）。
- **`pyInt` 只收整數與整數字串**：HTTP 層的 query string 一律是字串，admin UI 也只送整數；
  Python 的 `int()` 另外接受 `2.5`（截斷）、`True`、`1_0` 等寫法，Go 選擇直接拒絕而不是截斷
  分頁上限。這一條在 PR-11d 接線時仍成立，因為路由只會把字串交給 `ListCatalog`。
- **fold table 是逐碼位折疊**：NFKC 對組合序列（例如 `e` + U+0301）會合成單一碼位，Go 版不做
  這一步，因為沒有已知的模型 ID 用到組合序列，而完整的 NFKC 需要另一張大表。`fold_table.go`
  因此只收錄「折疊後含 ASCII 字母／數字／`.`／`-`」的碼位。
- **同步沒有 fixture**：`fetch` 在 Python 直接呼叫 `urllib`，要凍結成樣本得連 HTTP 一起 mock；
  這一層改以 `httptest`（`sync_test.go`）覆蓋十條路徑，狀態機的輸出欄位仍由 `Status` 的
  fixture 案例釘住。

## 尚未接線

`Service.Store` 目前只需要 `Timestamp()`，`Backfill` 是 cost 服務注入的回呼。實際把價格目錄接上
成本估算與 `/api/admin/pricing/*` 路由屬於 PR-11b 後段（costs／usage）與 PR-11d，本段只交付
可測試的服務層與 schema。
