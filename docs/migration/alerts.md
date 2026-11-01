# PR-11b B3：營運告警與登入紀錄

本文件是 PR-11b 後段（alerts／login activity）的決策紀錄與實測結果。契約來源是
`vidora/alerts.py`（425 行）與 `vidora/login_activity.py`（296 行）：告警設定、五個來源的
收集、去重與冷卻、簽章投遞與退避，以及帳號登入紀錄的風險旗標。Go 只重寫實作，不改語意。

## 結論

- **設定是嚴格型別的白名單**：`save_settings` 只接受 19 個已知鍵，整數鍵要求
  `type(value) is int`（bool、float、字串都不算），布林鍵要求真正的 bool，範圍由 8 組
  `BOUNDS` 夾住；未知鍵（含 `[]`／`null`）一律 `Unknown alert setting.`，`webhook_enabled` 沒有
  URL 時是 `Configure a webhook URL before enabling delivery.`。`internal/alerts/alerts.go` 的
  `bounded`／`flagKeys`／`Save` 逐一照抄，訊息文字由 fixture 釘住。
- **收集失敗只會產生 diagnostic，不會清掉既有告警**：`_collect` 的每個來源都在 try 中執行，
  成功時把 `kind` 與 `diagnostic:<kind>` 都放進 `evaluated`；失敗時只放 `diagnostic:<kind>`，
  因此該來源的舊列不會被誤判為「條件解除」。`Evaluate` 只在 `source ∈ evaluated` 時才 resolve。
- **設定在收集期間被改動就整輪放棄**：`evaluate` 在寫入交易內重新讀一次設定，不同就回
  `{"evaluated": 0}` 且不寫任何列。Go 版本用同一個比較，避免以過期設定投遞。
- **預算告警的 dedup key 是 email 之外的穩定雜湊**：`"budget:" + sha256(str(key))`，
  title／message 先 `store.Redact` 再截 160／1000 字元；severity 只允許
  `info`／`warning`／`critical`，其餘降為 `warning`；一輪最多 20 筆。
- **去重、冷卻與 ack 重置在同一次 upsert**：`dedup_key` 唯一，通知間隔小於
  `cooldown_minutes` 時只更新 `active`／`updated_at`／`metadata`／`severity`；真的通知時
  `occurrences+1`、`acknowledged_at`／`acknowledged_by` 清空、`webhook_state` 重設為
  `pending` 或 `disabled`、`attempts` 歸零、`claim_*` 與 `delivered_at` 清除。
- **投遞是「先 claim、再送出、後回寫」**：`DeliverDue` 每輪最多 10 次，claim 60 秒，交易內
  先跑 sweeper（`sending` 且 `attempts>=5` 且 `claim_until<=now` → `failed`、
  `delivery_error='Webhook delivery attempts exhausted.'`、清 claim），再以
  `WHERE id=? AND claim_token=?` 的條件式更新回寫結果，避免兩個節點同時送出。
- **payload 與簽章固定**：body 只有 5 個鍵且依 Python `sort_keys` 排序
  （`id`／`kind`／`occurred_at`／`occurrence`／`severity`），`occurred_at` 取
  `last_notified_at`；`Idempotency-Key` 是 `id + ":" + occurrences`；簽章是
  `sha256=HMAC-SHA256(secret, timestamp + "." + body)`。退避是
  `min(3600, 60*2^(attempts-1))`，第 5 次失敗後標 `failed`。
- **目標位址兩層守門**：URL 必須是 `https`、port 443、無 userinfo／query／fragment，且
  hostname 的**所有**解析結果都必須是 `_global` 位址（Python 的 composite 表，含
  `fec0::1` 為 True、`224.0.0.1` 與 `ff00::1` 只有 `is_global` 為 True 的邊界）；連線時直接撥
  已驗證的數字位址，保留原 hostname 做 TLS/SNI，遇到 3xx 直接失敗（`ErrUseLastResponse`），
  且不讀取回應內容。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/alerts/alerts.go` | `DEFAULTS`／`BOUNDS`、`install_schema`、`_settings`、`_public`、`save_settings`、`list_alerts`、`acknowledge`、`_item` | `Settings`、`Decode`、`Load`、`Public`、`Save`、`List`、`Page`、`Item`、`Acknowledge`、`pythonISO`、`parseTimestamp` |
| `internal/alerts/url.go` | `_url`、`_global` | `IsGlobal(netip.Addr)`、`ValidateURL`、`parseWebhook`、`blockedV4`／`blockedV6` |
| `internal/alerts/collect.go` | `_collect`（五個來源）、`evaluate`、`_budget` 合併 | `Service.collect`、`failureCandidates`、`stuckCandidates`、`quotaCandidates`、`rateLimitCandidates`、`loginRiskCandidates`、`budgetCandidates`、`Evaluate`、`upsert`、`round`、`truncateRunes` |
| `internal/alerts/deliver.go` | `_PinnedHTTPS`、`_send`、`deliver_due`、`tick` | `Sender`、`HTTPSender`、`payload`、`DeliverDue`、`backoffSeconds`、`Tick`、`ErrUnsafeDestination`、`ErrWebhookRejected` |
| `internal/alerts/cross_test.go` | 無（跨語言用） | `TestCrossLanguageEvaluate`：讀 `VIDORA_ALERTS_DB`／`_NOW`／`_OUT`，依時間序列連續評估後輸出所有列 |
| `internal/account/activity.go`（修正） | `list_for`、`summary`、`prune` 的邊界 | `ListFor`／`Summary`／`Prune` 改為 Python 的 clamp 語意（`days=0` 是 1 天，不是 30 天；`Prune` 不重設） |
| `scripts/export_alerts.py` | 無（fixture 產生器） | 產生 `internal/alerts/testdata/alerts.json`，支援 `--check`；`acknowledge` 的時間以 `mock.patch` 凍結，讓 fixture 可重現 |

fixture：`internal/alerts/testdata/alerts.json`（`defaults` 19、`bounds` 8、`settings` 20、
`paging` 15、`acknowledge` 6、`urls` 29、`addresses` 34、`collect` 21、`delivery` 1、
`backoff` 7，共 10 個區段）。

## 測試

`internal/alerts` 共 24 個測試（`TestCrossLanguageEvaluate` 未設環境變數時 skip），
`internal/account` 共 12 個：

| 檔案 | 數量 | 重點 |
| --- | --- | --- |
| `internal/alerts/golden_test.go` | 9 | 19 個預設值與 8 組邊界、20 個設定驗證（含型別與 unknown key）、15 組分頁、6 個 acknowledge（含 404 與 payload 限制）、29 個 URL、34 個位址（`_global` 的 composite 語意）、payload 與簽章、7 組退避 |
| `internal/alerts/scenario_test.go` | 14 | 21 個收集案例與 Python 逐欄比對、冷卻內去重（`occurrences` 不變）、ack 在新一輪後重置、條件解除後 resolve、來源失敗不清舊列、停用後全部 resolve、設定在收集期間被改就不寫入、簽章 payload 與標頭、退避到 5 次後 `failed`、live claim 不被搶、sweeper 清掉逾時 claim、停用時不投遞、`Tick` 兩階段串接、非公網目標被拒 |
| `internal/alerts/cross_test.go` | 1 | 在 Python 種好、Go 連續評估兩輪的同一顆加密資料庫上輸出 `evaluated` 與所有欄位，供 `tests/test_go_alerts.py` 逐欄比對 |
| `internal/account/activity_scenario_test.go` | 9 | 裝置／原因／地點寫入與列表順序、首見裝置與版本差異、既有 session 讓裝置已知、換網路只在成功時標記、3 個位址 `many_ips`、第 5 次失敗 `repeated_failures`、1 小時內跨洲 `impossible_travel`、lookback／limit／summary／prune、`ListFor` 的 clamp 邊界（0 與負數為 1 天、上限 90 天、limit 0 為 1） |
| `internal/account/activity_test.go` | 3 | 常數與 `scripts/export_auth.py` 的 fixture 一致、haversine 距離、地點標籤 |

`tests/test_go_alerts.py` 另加 4 個 Python 案例：`export_alerts.py --check`、`internal/alerts`
實跑、同一顆資料庫的首次評估逐欄比對（5 個來源各一列）、以及第二輪（冷卻過後
`occurrences` 遞增、條件解除的 `stuck` 被 resolve）比對。

## 刻意差異

- **`Sender` 介面而非 monkeypatch**：Python 測試以 `mock.patch.object(alerts, "_send")` 攔截
  網路；Go 把投遞抽成 `Sender` 介面，`DeliverDue` 只依賴它，因此 scenario 測試完全不出網。
  正式路徑的 `HTTPSender` 仍保留 `_PinnedHTTPS` 的兩層守門。
- **`round()` 用 `math.RoundToEven`**：Python 的 `round` 是 banker's rounding，
  `percent` 這類 `float` 直接比較時 `RoundToEven` 才等價；整數除法與截斷仍以整數運算完成。
- **sweeper 的交易必須 commit**：Python 的 `with store.connect()` 在正常返回時提交，
  但 Go 若在「找不到可投遞列」時直接 `return` 會 rollback，sweeper 的更新就消失。
  `DeliverDue` 因此把「停下來」也走 `finish(true)`（commit 後中止），
  `TestDeliverDueSweepsExhaustedClaims` 守住這個差異。
- **`json.dumps` 的空白**：`evaluate` 寫入 `metadata` 時 Python 保留插入順序、Go 依鍵排序；
  兩邊都只解碼後比較，跨語言測試比對的是解析後的物件，不是原始字串。
- **時間格式**：`pythonISO` 在 microsecond 為 0 時省略小數，與 Python `isoformat()` 一致；
  `store.FormatTimestamp` 仍固定六位小數，兩者依欄位用途分開使用。
- **登入紀錄的 clamp**：Python 是 `min(max(int(days),1),90)`，不是「非正數就回預設」；
  Go 原本把 0 當成 30 天，PR-11b B3 修正並用 `TestListForClampsLikePython` 釘住。

## 尚未接線

本段交付的是服務層：`Service.Evaluate`／`DeliverDue`／`Tick` 需要由排程器呼叫，
`/api/admin/alerts/*` 與 `/api/user/login-activity` 的路由接線、`admin.Error` 轉 HTTP 狀態，
屬於 PR-11c／PR-11d。`Tick` 目前由 `cmd/vidora` 的維護迴圈接上之前，僅有測試覆蓋。
