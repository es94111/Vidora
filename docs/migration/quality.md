# PR-11b：使用量品質報表

本文件是 PR-11b 前段（quality）的決策紀錄與實測結果。契約來源是 `vidora/quality.py`
（88 行的報表本體，實際欄位由 `admin.py` 的 `_quality` 呼叫面決定）。Go 只重寫實作，不改語意。

## 結論

- **只讀保留的 `ai_usage`**：報表不碰已刪除的 telemetry，`coverage` 字串直接寫明這件事；
  `oldest_retained_at` 是**全表**的 `MIN(created_at)`，不是窗口內的最小值，讓操作者看得出
  樣本被保留策略截斷到哪裡。
- **日期是嚴格 `YYYY-MM-DD`**：`date.fromisoformat` 的 round-trip 檢查會拒絕 compact
  （`20260101`）、ISO week 與 ordinal 寫法，Go 用長度＋位置＋`time.Parse` 後再格式化比對，
  三種寫法都會得到同一個 `must be YYYY-MM-DD`。`TestDate` 有 10 個案例。
- **窗口是 1–93 天、右開區間**：`created_at >= startT00:00:00` 且 `< endT00:00:00`；預設
  `end = 今天 + 1`、`start = end - 30`，並 clamp 到 `0001-01-01`。`Report` 以 `Now` 注入時鐘，
  fixture 用凍結的 `datetime` 產生可重現的 default-now 案例。
- **抽樣只影響明細，不影響計數**：`matched_records` 是完整符合筆數，`sampled_records` 是最新
  `MaxRecords`（100,000）筆；`sampled` 為 `matched > sampled`。`excluded` 只統計**抽樣到**的列
  （`running`／`blocked`／`other_status`／`invalid_duration`），避免把沒讀到的列算進分母。
- **群組上限不會靜默丟資料**：`MaxGroups = 500`，超出的 success／error 列計入
  `omitted_completed_attempts`，讓畫面上的 `completed_attempts` 加總可以對回
  `sampled_records - excluded`。
- **p95 是 nearest-rank**：排序後取 `sorted[ceil(n × 0.95) - 1]`，`p95_method` 明確標示
  `nearest_rank`；`success_rate` 是 fraction（`success_rate_unit = "fraction"`），
  `average_ms` 只平均非負整數毫秒，字串／負數／布林以外的值都記為 `invalid_durations`。
- **`duration_ms` 只接受整數**：SQLite 的動態型別可能存進字串，Python 以 `isinstance(int)`
  判定（bool 也算），Go 以 `rows.Scan(&any)` 得到 `int64` 才計入；其餘一律
  `invalid_durations`。這一條由 `varied` 案例釘住（3 筆 invalid 分散在兩組）。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/quality/quality.go` | `quality.report`、`admin._date`／`_text` | `Service`、`Report`、`date`、`text`、`filter`、`group`／`groupKey`、`clampStart`、`coverage`、`MaxRecords`／`MaxGroups`／`maxDays` |
| `internal/quality/golden_test.go` | 無（Golden 樣本） | `TestConstants`、`TestDate`、`TestReport`（18 個報表案例） |
| `scripts/export_quality.py` | 無（fixture 產生器） | 產生 `internal/quality/testdata/quality.json`，支援 `--check`；以 `FrozenDatetime` 凍結 default window |
| `tests/test_go_pricing.py` | 無（跨語言守門） | 三個產生器 `--check`、兩個 Go 套件實跑、pricing 跨語言比對 |

fixture：`internal/quality/testdata/quality.json`（`constants`、`dates` 10 例、`reports` 18 例：
`varied`、`default-now`、`explicit-window`、`empty-range`、三種 filter、`group-limit`（501 組）、
`sample-limit`（100,001 列）與 11 個錯誤案例）。

## 測試

`internal/quality` 共 3 個測試（報表案例在 `TestReport` 內以 18 次比對執行）：

| 測試 | 重點 |
| --- | --- |
| `TestConstants` | `MaxRecords`／`MaxGroups`／`maxDays`／`coverage` 與 fixture 相同 |
| `TestDate` | 嚴格日期的接受與拒絕（含 compact／week／ordinal／空白／非字串） |
| `TestReport` | 18 個案例逐欄比對：預設窗口、明細排序、抽樣、群組上限、排除計數、p95、平均值，以及 11 個錯誤訊息 |

## 刻意差異

- **數字型別**：Python 的 `average_ms`／`success_rate` 是 float，`json.dumps` 寫成 `50.0`；
  Go 寫成 `50`。`golden_test.go` 讀 fixture 時把所有 `json.Number` 轉成 `float64` 再比對，
  避免 `json.Number("50")` 與 `json.Number("50.0")` 被 `reflect.DeepEqual` 判為不同。
- **預設窗口要凍結時鐘才可重現**：`scripts/export_quality.py` 以 `FrozenDatetime` 覆寫
  `quality.datetime`，把「今天」固定在 2026-02-01；Go 測試則以 `Service.Now` 注入同一天。
  兩個實作的正式行為都不凍結時間。
- **錯誤訊息語言**：與 Python 相同，中文全形句號、label 與「格式」之間沒有空格；日期錯誤是
  `end must be YYYY-MM-DD`、範圍錯誤是 `Date range must be 1–93 days`、`kind` 只接受
  `chat`／`transcription`。

## 尚未接線

`/api/admin/quality` 路由與 CSV 匯出屬於 PR-11d；`ai_usage` 由 migration 建立（不是這個套件
負責 `InstallSchema`），因此呼叫端必須在 schema 套用後才建立 `Service`。
