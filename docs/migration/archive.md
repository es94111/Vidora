# PR-11a：加密備份、封存格式與還原

本文件是 PR-11a 的決策紀錄與實測結果。契約來源是 `vidora/backups.py`（915 行）、
`vidora/restore.py`（201 行）、`vidora/archive_crypto.py`（201 行）與
`vidora/admin.py` 的 audit 呼叫面。Go 只重寫實作，不改語意。

## 結論

- **封存格式逐位元可互通**：`archive_crypto` 的 v3 格式（`MAGIC="VIDORA\0\3"`、36 位元組標頭、
  1 MiB 一幀、`nonce = header[24:32] || seq`、AAD 綁 sequence 與長度、HKDF-SHA256 由
  `salt = header[8:24]` 導出金鑰）以 `internal/archive/crypto.go` 重寫。`TestPythonCiphertextUnchanged`
  以 Python 產生的密文驗證 Go 能解，`TestReadsPythonArchives` 讀 v2（舊版單幀、tag 在檔尾）與 v3
  兩種樣本；反向由 `tests/test_go_archive.py::test_python_reads_a_go_archive` 讓 Python 的
  `backups.verify_archive` 驗證 Go 產生的封存。
- **tar 必須是 GNU 格式**：Python 的 `backups.verify_archive` 只認 USTAR／GNU，遇到 PAX 會直接
  判為 `Invalid`. 因此 `packInto` 明確設定 `tar.FormatGNU`，並將 `ModTime` 固定為零值、
  gzip level 1，讓同一份資料在兩邊產生相同的成員順序與可重現的輸出。
- **manifest 契約完整保留**：`format == 2`、`database_encryption == "sqlcipher4"`、
  `schema_version` 必須是整數、`storage_mode ∈ {local, s3}`、`files` 必須與實際解出的成員
  完全相等、`database.sqlite3` 必須存在、`local` 模式下所有 media 參照都必須落在 `media/` 之下。
  `VerifyArchive` 逐條檢查並在失敗時回傳 `ErrInvalid`，訊息與 Python 相同。
- **安全名稱規則一致**：`SafeName` 拒絕空字串、`\`、`:`、`\x00`、絕對路徑、任何
  `""`／`"."`／`".."` 或以 `.`／空白結尾的路徑分段，以及 Windows 裝置名
  （`CON`／`PRN`／`AUX`／`NUL`／`COM1-9`／`LPT1-9`，以 `part.split(".")[0].upper()` 比對）。
  fixture 的 `safe_names` 同時記錄「可接受的值」與 `Unsafe archive member` 錯誤兩種結果。
- **還原的中斷語意沒有放寬**：線上還原前先寫 journal，程序若中途死亡，下次啟動的
  `RecoverPending` 會把 journal 指名的最後狀態搬回；沒有 journal 時回傳零值結果而非錯誤。
  離線還原（`--offline`）要求呼叫端沒有開啟任何 DB handle，並在失敗時回滾目錄與
  `-wal`／`-shm`／`-journal` 三件套，避免舊 WAL 與回滾後的資料庫配對。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/archive/crypto.go` | `archive_crypto.py` | `Writer`／`Reader`／`FileWriter`、`Open`、`CreateFile`、`derive`、`newAEAD`、`frameNonce`、`frameAdditional`、v2 相容路徑、`Describe` |
| `internal/archive/pack.go` | `backups.py` 的 `_safe_name`／`_human`／`_limit_message`／封裝與驗證 | `SafeName`、`human`、`LimitMessage`、`WriteArchive`、`packInto`、`VerifyArchive`、`VerifyOptions`／`VerifyResult`、`DigestFile`、`ErrLimit`／`ErrInvalid` |
| `internal/archive/backup.go` | `create_backup`／`_build`／`validate`／`upload`／`delete`／`retain`／`recover` | `Service.Build`、`Produce`、`produceFile`、`produceFailed`、`Recover`、`Retain`、`Begin`、`CreateBackup`、`StartBackup`、`WaitForWorker`、`Validate`、`OpenDownload`、`Delete`、`Upload`、`Tick`、`claimDay` |
| `internal/archive/service.go` | `backups.py` 的設定與 registry | `Service`、`Backup`、`MediaFile`、`Connect`、`Settings`／`SaveSettings`、`ListBackups`、`Estimate`、`Root`、`ArchivePath`、`CheckDB`、`references`、`MediaFiles`、`RestoreIntent` 系列 |
| `internal/archive/restore.go` | `restore.py` | `Restore`、`RecoverPending`、`restoreGuards`、`noActiveJobs`、`journalFile`、`PendingJournal`、`safeJournalName`、`reload`、`auditFresh` |
| `internal/archive/lock.go`、`flock_unix.go`、`flock_windows.go` | `backups._lock`、`restore.SERVER_LOCK` | `Locks`（`Acquire`／`AcquireBlocking`／`Probe`／`ServerGuard`／`OperationsOrBusy`）、`Activity`（`Shared`／`Exclusive`）、`Busy`／`ErrUpgrade`／`BarrierMessage` |
| `internal/archive/defaults.go` | `backups.DEFAULTS` | `Defaults`、`MinArchiveBytes`、`HardBytes` |
| `internal/archive/disk_unix.go`、`disk_windows.go` | `shutil.disk_usage` | `diskFree` |
| `cmd/vidora-archive/main.go` | `python -m vidora.restore` | `verify`／`restore`／`recover` 三個子命令，JSON 輸出 |
| `internal/admin/admin.go` | `admin.audit` | `Audit`（接受 `*sql.DB` 與 `Execer`） |

fixture：`internal/archive/testdata/archive.json`（`scripts/export_archive.py` 產生，4 個區段：
`crypto`、`limits`、`messages`、`safe_names`）。

## 測試

`internal/archive` 共 45 個測試（`go test -tags 'sqlite_fts5 sqlite_json1' ./internal/archive/`）：

| 檔案 | 數量 | 重點 |
| --- | --- | --- |
| `crypto_test.go` | 9 | 常數、Python 密文不變、v2／v3 可讀、錯金鑰、多幀往返、超量拒絕、`Abort` 清檔、`SafeName`／`human` 對齊 fixture |
| `backup_test.go` | 15 | 設定預設值與範圍、建立／驗證／刪除、registry 上限、超量封存、上傳往返與短流／超量／壞檔、每日排程、`Retain`、`Recover`、`ListBackups` 字串分頁參數（HTTP 查詢值） |
| `restore_test.go` | 13 | 確認旗標、離線還原（回滾目錄＋journal 清除）、儲存模式不符、symlink／壞檔拒絕、線上還原 reload、線上失敗回滾（含 WAL 清理）、journal 阻擋、`RecoverPending` 成功與 no-op、`safeJournalName` |
| `lock_test.go` | 11 | 同進程獨佔、`ServerGuard`、`Probe`、`OperationsOrBusy`、`AcquireBlocking` 等待、拒絕升級、巢狀計數、外部持有者造成的 timeout／ctx 取消、併發 shared 獨立性、symlink 拒絕 |
| `interop_test.go` | 2 | `TestWriteArchiveForPython`（需 `VIDORA_ARCHIVE_OUT_DIR`）與 `TestReadsAPythonArchive`（需 `VIDORA_ARCHIVE_IN`） |

`tests/test_go_archive.py` 共 10 個測試：6 個 fixture 同步檢查（`--check`、區段覆蓋、上限常數、
操作訊息、安全名稱、Windows 保留名）、1 個執行 Go 套件、3 個跨語言互通
（Go 讀 Python 封存、Python 讀 Go 封存、Go 拒絕被竄改的封存）。
互通測試共用同一把金鑰：`VIDORA_ARCHIVE_KEY` 以 hex 傳遞，預設 `testKey = "2f" * 32`。

## 刻意差異

1. **flock 用 `syscall.Flock`，Windows 上是 no-op**：Python 以 `fcntl.flock` 實作跨進程互斥。
   Go 在 Unix 直接呼叫 `syscall.Flock`；Windows 沒有等價語意，`flock_windows.go` 回傳成功，
   該平台的互斥只靠同進程的 `sync.Mutex`。這是接受範圍內的限制（部署目標是 Linux／macOS），
   但意味著 Windows 上跑兩個 Go 服務不會互相阻擋。
2. **`Locks.Acquire` 必須是非阻塞 flock**：第一版沿用阻塞模式，導致 `Acquire` 在鎖被持有時
   永久卡住而不是回 `Busy`（HTTP 409）。現在 `lockFile` 明確傳 `nonBlocking`，`enter` 的探測
   也走非阻塞，timeout／`ctx` 才會真正生效。這是行為修正，不是放寬。
3. **`Activity` 以進程內狀態近似 thread-local**：Python 用 `threading.local` 記錄「這個執行緒
   已經持有 shared 鎖」，Go 改用 `Service` 上的 `exclusive`／`shared` 計數。副作用是巢狀
   shared 在 Go 是計數（同一持有者可重入），而併發的 shared 持有者**各自持有真正的 flock**；
   這是 macOS／BSD 上正確的語意（鎖綁定 open file description，同進程另一個 fd 也會互斥）。
   只有 `a.exclusive` 為真時才視為巢狀；`exclusive && shared > 0` 回 `ErrUpgrade`。
4. **audit 以注入連線執行**：`admin.Audit` 接受 `*sql.DB`（或 `Execer`）。離線還原後原本的
   pool 可能指向已被移走的 inode，因此 `auditFresh` 另開一條短命連線寫入 audit，寫完即關閉。
   這與 Python 每次 `store.connect()` 的行為等價。
5. **CLI 多一個 `verify` 子命令**：Python 只有 `python -m vidora.restore`；Go 的
   `cmd/vidora-archive` 提供 `verify|restore|recover`，`--recover` 在沒有待復原 journal 時輸出
   `{"recovered": false}`，其餘輸出與 Python 的 JSON 鍵名相同。多出 `verify` 是為了讓
   `tests/test_go_archive.py` 能在不還原的前提下驗證跨語言封存。
6. **manifest 解析錯誤統一為 `ErrInvalid`**：Python 在不同分支拋 `ValueError`／`tarfile.TarError`；
   Go 收斂成單一 sentinel，讓呼叫端以 `errors.Is` 分級，訊息仍逐字相同。
7. **上傳的 operations 鎖拆成兩段**：Python 的註解即說明「只有上傳序列化在 `upload` 鎖，
   全域 `operations` 鎖只持有兩個短階段，避免慢速用戶端擋住排程備份」。Go 的 `Upload` 以
   `phase()` 保留同樣的兩段結構。
8. **`reload()` 取代 `store.initialize()`**：線上還原後 Go 關閉並重開 `Service.Handle`，再跑
   `store.Apply` 與 `InstallSchema`；Python 是重建整個 store 物件。對外可見的結果相同
   （`Service.Handle` 指向新檔、schema 已套用）。
9. **`RecoverPending` 無 journal 時回傳零值結果**：Python 回 `None`；Go 回傳
   `&RecoveryResult{Restored: []string{}}`，讓呼叫端不必區分 nil 與空集合，JSON 輸出也穩定。

## HTTP 與排程接線

PR-11d 把 `/api/admin/backups*` 全部接上 `internal/web`：`GET backups` 與
`GET backups/{id}/download` 走 `backups.read`、`POST backups`（202）與
`POST backups/upload`（201）走 `backups.write`、`POST backups/{id}/validate`、
`POST backups/{id}/restore`、`DELETE backups/{id}` 走 `backups.write`，
`GET`／`PUT backups/settings` 走 `settings.read`／`settings.write`。非 UUID 的 id 先被
`checkID` 擋成 400 `Invalid backup ID`，找不到才是 404 `Backup not found`，與 Python 相同。
`cmd/vidora` 建立 `archive.Service` 後注入 `Handle`／`Store`／`ErrorID`／`SyncUsers`／`Redact`，
並把 `Service.Tick` 排進 `maintenance_tick` 的 backups 步驟，線上還原後由 Go 關閉再重開
`Service.Handle`（見上方第 8 點）。管理員 UI（`static/admin-operations.js`）原本就送這些請求，
接線後才真的有人回應。

`cmd/vidora` 在開啟資料庫**之前**先跑一次 `RecoverPending(ctx, "server-startup")`，對齊 Python
`_serve` 的 `restore.recover_pending`：中斷的線上還原會搬回 rollback 目錄裡的檔案，才不會用
半套資料目錄開機。`auditFresh` 在資料庫檔不存在時直接跳過稽核——`db.Open` 會建立新檔，
而新檔會被下一次啟動的 `db.Open` 以 empty database 拒絕；Python 是把同一段稽核包在
`try/except` 裡忽略。
