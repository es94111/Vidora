# PR-10a：工作佇列、租約與檢查點

本文件是 PR-10a 的決策紀錄與實測結果。契約來源是 `vidora/store.py` 的工作段
（`JOB_STATUSES` 起至 `retry_processing_job`，L3000–3030 與 L3670–4340）與
`vidora/jobs.py`（388 行）；Go 只重寫實作，不改語意。

## 結論

- **租約（lease）是唯一的互斥機制**：`ClaimJob` 只在 `status = 'queued'` 且
  `membership_cancel_on_requeue = 0` 時成功，並把 `attempt` 加一；第二個 worker 拿到
  `nil` 而不是錯誤。`HeartbeatJob`、`UpdateLeasedJob`、`SaveJobCheckpoint`、`FinishJob`、
  `ReleaseJob` 全部帶 `lease_owner = ?` 條件，**慢的 worker 不能覆寫新結果**。
- **過期即回收，但檢查點留著**：`ReclaimExpiredJobs` 把
  `lease_expires_at IS NULL OR < now` 的 running 工作交回 `RequeueJobs`，狀態回到
  `queued`、`step = '等待接續處理'`、清空租約並寫一則 warn 事件；`checkpoint_json`
  不動，所以下一次 `ClaimJob` 能從上次完成的階段續跑。
- **佇列接手不依賴單次記憶體交接**：`Service.Reclaim` 每輪同時 `Submit` 所有
  `status='queued'` 的 id（`Submit` 去重），reclaimer 週期性執行；建立或重試當下的
  交接若因重啟視窗、draining 同儕代收或認領瞬時失敗而遺失，工作會在下一輪被接手，
  而不是永遠停在 `queued`。
- **取消分成兩種語意**：對 `queued` 工作是立即關閉（寫 `cancelled`、`step = '已取消'`、
  蓋 `finished_at`、清空租約，**不寫 `error`**），因此緊接著的 `ClaimJob` 與 `FinishJob`
  都回 `nil`；對 `running` 工作只寫 `cancel_requested = 1` 與 `step = '正在取消'`，
  真正停止由 worker 在下一個檢查點呼叫 `Context.Check` 決定。
- **重試沿用輸入**：`RetryJob` 只接受 `failed`／`cancelled`，且該影片沒有其他 active 工作時
  才建立新 job；新 job 帶原 `params`／`glossary`／`checkpoint`／`input_revision`／`kind`，
  `attempt` 歸零，並寫一則「由工作 <舊 id> 重試」事件。工作或影片不存在時回 `nil`（不拋錯）。
- **事件有大小上限**：`MaxJobEventBytes = 2000`、`MaxJobDetailBytes = 16000`，超過就被
  `truncateBytes` 切在 UTF-8 邊界；`sk-…` 與 `/s/…` 會被 `store.Redact` 換成
  `[已隱藏金鑰]`／`[已隱藏分享連結]`。`ListJobEvents` 的 `limit` 夾在 1–1000。
- **詞彙表是「影片覆寫帳號」**：`effectiveGlossary` 先取帳號 `lexicon`（`source`
  `COLLATE NOCASE` 排序），再用影片 `glossary` 逐條覆寫，最後按 casefold 排序。
  同一帳號最多 500 條、`source` 最多 120 字，重複 `source` 以首見為準。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/store/job.go` | `store.py` 工作段 | `MaxJobEventBytes`／`MaxJobDetailBytes`／`LeaseSeconds`、`JobStatuses`、`ActiveJobStatuses`、`JobRuleError`、`JobOptions`、`LeaseExpiry`、`JobPayload`、`CreateJob`、`UpdateJob`、`GetJob`、`LatestJob`、`ListJobs`、`AddJobEvent`、`ListJobEvents`、`ClaimJob`、`HeartbeatJob`、`UpdateLeasedJob`、`SaveJobCheckpoint`、`FinishJob`、`ReleaseJob`、`ReclaimExpiredJobs`、`RunningJobLeases`、`RequeueJobs`、`QueuedJobIDs`、`JobCancelRequested`、`RequestJobCancel`、`RetryJob` |
| `internal/store/lexicon.go` | `store.py` 的 `clean_lexicon`／`effective_glossary` | `MaxLexiconEntries`、`MaxLexiconSource`、`cleanLexicon`、`collapseSpaces`、`casefold`、`GetLexicon`、`effectiveGlossary`、`effectiveGlossaryTx`、`mergeGlossary` |
| `internal/jobs/service.go` | `jobs.py` | `Service`、`Handler`、`Context`、`ErrorDetail`、`Submit`、`Start`、`Stop`、`Reclaim`、`RunJob`、heartbeat／reclaimer／worker 迴圈、`ErrCancelled`／`ErrLeaseLost` |
| `internal/jobs/lease_owner.go` | `jobs.py` 的 `default_lease_owner`／`LeaseOwnerAlive` | `defaultLeaseOwner`（`host:pid:token12`）、`LeaseOwnerAlive`、`parsePID` |
| `internal/jobs/process_unix.go`／`process_windows.go` | `os.kill(pid, 0)` | `syscall.Kill(pid, 0)`（EPERM 視為活著）／`OpenProcess` ＋ `STILL_ACTIVE` |

`internal/jobs/service.go` 的五個 seam（`Guard`、`RestoreIntent`、`Redactor`、
`RecordError`、`AttributeUsage`）先留空，PR-10b／PR-11 才接上真實的備份、錯誤回報與計費；
`store.ChapterJobParams` 同樣是 seam，尚未接線時 chapters 工作會被拒絕而不是用未驗證的輸入建立。

## 與 Python 的差異（刻意）

- **JSON 文字的空白**：Go 的 `json.Marshal` 產生緊湊 JSON（`{"a":1}`）並對 map key 排序，
  Python 的 `json.dumps(ensure_ascii=False)` 用 `", "`／`": "` 且保留插入順序。欄位內容
  語意相同，因此黃金樣本比對 `params`／`glossary`／`checkpoint` 的**解碼值**，並跳過
  `params_json`／`glossary_json`／`checkpoint_json` 原文。若日後有外部工具直接讀這三欄的
  字串，需要先決定 canonical 形式。
- **解碼保留數字的整數形態**：`decodeJSONObject`／`decodeJSONArray` 以 `UseNumber` 解碼，
  數字一律是 `json.Number`，與 Python `json.loads` 的 int／float 區分及 web 層
  `readJSONBody` 一致；黃金樣本比對時才正規化成 `float64`。若解碼成 Go `float64`，
  整數欄位（如 chapters 的 `expected_revision`）會把自己的凍結輸入拒成
  「expected_revision 必須是非負整數。」。
- **`LeaseExpiry(0)` 代表預設值**：Python 是 `LEASE_SECONDS if seconds is None else float(seconds)`，
  傳 `0` 會得到「已過期」的租約；Go 的 `float64` 沒有 `None`，所以 `<= 0` 一律回
  `LeaseSeconds`。檢查過全部呼叫端（`vidora/jobs.py` 傳設定值、測試傳 60／600），
  沒有人傳 0，因此不影響行為；`lease_expiry` 的黃金樣本以 `None` 對應 Go 的 `0`。
- **`casefold` 用 `strings.ToLower`**：Unicode 的 `ß`→`ss`、`ﬁ`→`fi` 展開 Python 有、Go 沒有。
  詞彙表的 `source` 只用於比對與排序，實務上是產品名詞，已在 `lexicon.go` 註記；
  若真的出現 `ß`，兩邊排序可能不同。
- **`ErrorDetail` 沒有 traceback**：Python 用 `traceback.format_exc()`；Go 以 `debug.Stack()`
  取呼叫堆疊尾端，並同樣套用 `ErrorDetailStage/Level/MessageLimit/ExtraLimit/TraceLimit`
  的長度上限。`Detail()` 產出的字串結構與 `error.detail` 相同，內容不同。
- **`LeaseOwnerAlive` 跨主機一律視為活著**：Python 也用 `socket.gethostname()` 比對，
  但只有同主機才檢查 PID；Go 沿用同一規則，避免多機部署時把別台機器的工作搶走。

## 黃金樣本

`internal/store/testdata/jobs.json`（17,333 bytes）由 `scripts/export_jobs.py` 產生，
分成 14 個區段：

| 區段 | 內容 | 對應子測試 |
| --- | --- | --- |
| `constants` | 狀態清單、事件／詳細資料上限、租約秒數、詞彙表上限 | `TestJobsGolden/constants` |
| `create` | 建立後的欄位、`LatestJob`、active 清單、首則事件 | `TestJobsGolden/create` |
| `language_limits` | `language`／`kind` 截斷與 `attempt` 下限 | `TestJobsGolden/language_limits` |
| `glossary` | 帳號詞彙表被影片覆寫後的合併結果 | `TestJobsGolden/glossary` |
| `conflict` | 同一影片重複建立時的訊息 | `TestJobsGolden/conflict` |
| `lease` | 重複領取、心跳、慢 worker 被拒、檢查點、標記結果、回收 | `TestJobsGolden/lease` |
| `finish` | 完成與慢 worker 的 finish、事件清單 | `TestJobsGolden/finish` |
| `cancel` | queued 工作取消後 `claim`／`finish` 都回 `nil` | `TestJobsGolden/cancel` |
| `requeue` | 去重、`等待接續處理`、會員降級改為取消 | `TestJobsGolden/requeue` |
| `retry` | 重試沿用輸入與來源事件 | `TestJobsGolden/retry` |
| `retry_rules` | 四條規則錯誤訊息與 `nil` 回傳 | `TestJobsGolden/retry_rules` |
| `events` | 截斷長度（666／5333 字）、去識別化（redaction）、`limit` 夾取、缺 job | `TestJobsGolden/events` |
| `lease_expiry` | `None`／1／120／0.5 秒相對當前時刻的偏移 | `TestJobsGolden/lease_expiry` |
| `release` | release 成功與慢 worker 被拒後的列 | `TestJobsGolden/release` |

`scripts/export_jobs.py` 凍結三件事，否則 `--check` 永遠不會通過：`store._now()` 與
`store.datetime`（`FrozenClock` 同時 patch 兩者，因為 `lease_expiry` 直接讀
`datetime.now`）、UUID（`SCRUB` 表在寫入 JSON 前才正規化）與時間戳（換成 `<ts>`）。
`lease_expiry` 另外換算成**相對當前凍結時刻的秒數**，因為前面的情境會 `advance` 時鐘。

## 測試佈局

| 檔案 | 覆蓋 |
| --- | --- |
| `internal/store/job_golden_test.go` | 14 個黃金樣本區段（真實 SQLCipher 資料庫、固定時鐘） |
| `internal/jobs/scenario_test.go` | 8 個跨元件的驗收情境（見下表） |
| `tests/test_go_jobs.py` | fixture 與 Python 同步、常數凍結、各區段的語意斷言、Go 套件真的跑起來 |

`internal/jobs/scenario_test.go` 的 8 個情境：

| 測試 | 守住的不變條件 |
| --- | --- |
| `TestReclaimAdoptsJobsFromDeadWorker` | 程序已死 → 租約過期即回收，`attempt` 加一，檢查點還在 |
| `TestExpiredWorkerCannotOverwriteNewResult` | 舊 worker 的 `FinishJob`／心跳回 `false`，不覆寫新結果 |
| `TestCancelStopsHandlerWithoutPublishing` | `Context.Check` 在下一個檢查點停止 handler，`step` 停在取消前的進度、錯誤寫「使用者取消工作。」、檢查點保留 |
| `TestRestoreIntentLeavesJobQueued` | `RestoreIntent` 回 true 時工作留在 `queued`，不交給 worker |
| `TestUnknownKindFailsJob` | 未註冊的 `kind` 讓工作變 `failed` 並寫錯誤事件 |
| `TestSubmitDeduplicates` | 同一影片重複 `Submit` 只跑一次 |
| `TestLeaseOwnerAlive` | 同主機比對 PID、跨主機視為活著、壞 PID 字串 |
| `TestHeartbeatRenewsLeaseAndStops` | 心跳延長租約，`Stop` 後停止續約 |

## 驗收對照

| 計畫要求 | 實作 | 證明 |
| --- | --- | --- |
| 持久化工作佇列與狀態機 | `CreateJob`、`ClaimJob`、`FinishJob`、`JobStatuses` | `TestJobsGolden/create`、`TestJobsGolden/finish` |
| Lease／心跳／過期回收 | `HeartbeatJob`、`ReclaimExpiredJobs`、`LeaseOwnerAlive` | `TestJobsGolden/lease`、`TestReclaimAdoptsJobsFromDeadWorker`、`TestHeartbeatRenewsLeaseAndStops` |
| 慢 worker 不得覆寫 | 全部寫入帶 `lease_owner` 條件 | `TestExpiredWorkerCannotOverwriteNewResult`、`TestJobsGolden/lease` |
| 檢查點續跑 | `SaveJobCheckpoint`、`JobOptions.Checkpoint` | `TestJobsGolden/lease`（`after_reclaim.checkpoint`）、`TestReclaimAdoptsJobsFromDeadWorker` |
| 取消 | `RequestJobCancel`、`JobCancelRequested`、`Context.Check` | `TestJobsGolden/cancel`、`TestCancelStopsHandlerWithoutPublishing` |
| 重試 | `RetryJob` | `TestJobsGolden/retry`、`TestJobsGolden/retry_rules` |
| 詞彙表 | `effectiveGlossary`、`cleanLexicon` | `TestJobsGolden/glossary` |
| 事件紀錄與去識別化（redaction） | `AddJobEvent`、`store.Redact` | `TestJobsGolden/events` |

## 執行方式

```bash
PATH=/opt/homebrew/bin:$PATH go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/jobs/ ./internal/store/
.venv/bin/python scripts/export_jobs.py            # 重新產生黃金樣本
.venv/bin/python scripts/export_jobs.py --check    # 只檢查是否過期
.venv/bin/python -m unittest tests.test_go_jobs
```

`tests/test_go_jobs.py` 同時守住「fixture 與 Python 同步」與「Go 測試真的跑起來」兩件事：
沒有 Go 工具鏈時它回報 skip，而不是假裝通過。

## 尚未涵蓋

- **HTTP 路由**：`/api/jobs`、`/api/videos/<id>/job` 與取消端點隨 PR-11 接上；
  PR-10a 只提供 store 與 service 層。
- **AI／轉錄／分段／章節 handler**：`ai.py`、`speech.py`、`segmentation.py`、`chapters`
  等留給 PR-10b；`store.ChapterJobParams` 目前是 nil seam。
- **下載器與字幕操作**：`downloader.py`（SSRF）、`subtitles.apply_operations` 留給 PR-10c。
- **真實多程序競爭**：`scenario_test.go` 用同一個 store 的並行 goroutine 驗證租約，
  不涵蓋兩台機器同時開同一個 SQLCipher 檔案（SQLite 本身不支援網路檔案系統，
  與 Python 版限制相同）。
