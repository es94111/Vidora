# PR-01：SQLCipher 4 的 Go 相容性驗證

本文件是 PR-01 的決策紀錄與實測結果。結論先行，證據在後；未執行完的項目明確標示，不計入通過。

## 結論

- **選定 driver：`github.com/mutecomm/go-sqlcipher/v4 v4.4.2`**（module `github.com/es94111/vidora`，`go 1.27`，需要 CGO）。
- 與現行 Python 服務（`sqlcipher3==0.6.4` wheel，SQLCipher 4.19.0、SQLite 3.53.4）**雙向互通**：Python 建立的資料庫 Go 可讀寫，Go 建立的資料庫 Python 可讀寫，錯誤金鑰與明文檔均被拒絕。
- 既有 v43 Schema 的 137 條 DDL 可在 Go driver 內完整重建，代表 bundled SQLite 3.33.0 足以執行目前 Schema。
- 建置必須帶 `-tags 'sqlite_fts5 sqlite_json1'`（見〈建置需求〉）。
- 對應決策：附錄 E **D-03 已決**、附錄 F **Q-01 已決**。

## 候選比較

| 候選 | `database/sql` | SQLCipher 4 | 可開既有 DB | 內嵌 SQLite | 維護狀態 | 授權 | 結論 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `github.com/mutecomm/go-sqlcipher/v4` v4.4.2 | 是 | 4.4.2 community | **實測通過** | 3.33.0 | 最後 push 2023-06-30 | MIT（mattn 基礎）+ SQLCipher BSD | **採用** |
| `github.com/mattn/go-sqlite3` v1.14.52 | 是 | 無 `sqlite_cipher` build tag（僅 `sqlite_userauth`） | 不適用 | 最新 | 活躍 | MIT | 不採用：無法連系統 libsqlcipher，等於要自行 fork |
| `github.com/CanonicalLtd/go-sqlite3` | 是 | 有 | 未測 | 2018 年版 | 已封存 | MIT | 不採用：封存 |
| `github.com/hanzoai/sqlcipher` v0.1.1 | 否（純 Go 加解密 codec） | 非 driver | 實測可將 Python 建立的 DB 解密為合法明文 SQLite（stdlib 可讀、`journal_mode` 保留） | 不適用 | 2026-07 建立、1 star | BSD-3 | 列為備案，本 PR 不採用 |

`hanzoai/sqlcipher` 的實測意義：若日後必須脫離老舊的 bundled SQLite，可以用它在 Go 內解密後交給純 Go 引擎，不必更動磁碟格式。目前版本與採用度不足，不作為生產依賴。

## 關鍵發現：金鑰只能透過 DSN 傳入

實測 `github.com/mutecomm/go-sqlcipher/v4`：

- `db.Exec("PRAGMA key = \"x'...'\"")` 對**已有內容**的加密檔會失敗（`file is not a database`）。原因是 driver 在 `sqlite3_open_v2` 之後、第一次 prepare 之前就可能已經讀取 schema。
- 唯一可靠路徑是 DSN 參數 `_pragma_key=x'<hex>'`：driver 在開啟連線時以 `sqlite3_exec` 套用。
- 因此 **DSN 字串內含金鑰**，處置方式：
  - 金鑰只從 `VIDORA_DATABASE_KEY` 讀取，不接受命令列參數（`cmd/vidora-ciphercheck` 亦然）。
  - DSN 不寫入 log、不包進 error；所有失敗一律回傳 `db.ErrUnavailable`／`db.ErrPlaintext`／`db.ErrEmpty`。
  - `SetMaxOpenConns(1)`，連線池不會讓別條連線繼承錯的金鑰。

## Python 與 Go 的行為對照

| 行為 | `vidora/database.py` | `internal/db/sqlcipher.go` |
| --- | --- | --- |
| 金鑰格式 | 64 個十六進位字元 | 相同（`KeyBytes`） |
| 明文 SQLite | 讀 header 後拒絕 | `ErrPlaintext`（相同 header 判斷） |
| 空檔案 | 拒絕 | `ErrEmpty` |
| symlink | 拒絕 | 拒絕 |
| `cipher_version` | 必須以 `4.` 開頭 | 必須以 `4.` 開頭 |
| `quick_check` / `cipher_integrity_check` | 每次開啟都做 | `Verify`，每次開啟都做 |
| `cipher_memory_security` / `temp_store=MEMORY` / `foreign_keys=ON` | 開啟時設定 | `ConnectHook` 逐連線設定 |
| 唯讀 | `mode=ro` + `query_only` | `query_only=ON` |
| `journal_mode` | 不變更 | 不變更（實測 `delete` 前後一致） |
| 新建但未寫入的 DB | 下次開啟拒絕（空檔案） | 相同（`TestUnusedNewDatabaseIsRefusedLikePython`） |

最後一項是刻意保留的行為：連線後未寫入任何資料就結束，檔案仍是 0 bytes；下次啟動必須由管理者明確處理，而不是靜默接手。這是 Python 現行語意，Go 不擅自放寬。

## 建置需求

```bash
CGO_ENABLED=1 go build -tags 'sqlite_fts5 sqlite_json1' ./...
CGO_ENABLED=1 go test  -tags 'sqlite_fts5 sqlite_json1' ./...
```

- 未加 tag 時 FTS5 與 JSON1 不可用（實測：`no such module: fts5`、`no such function: json_extract`）。
- 需要 C 編譯器（macOS：Xcode CLT；Debian/Ubuntu：`build-essential`；Alpine：`build-base`，於 PR-12 映像工作處理）。
- Linux amd64/arm64 由同一份 C 原始碼編譯，無平台專屬程式碼；實際映像驗證移交 PR-12。

## 測試結果

計畫要求的 10 項：

| # | 要求 | 結果 | 證據 |
| --- | --- | --- | --- |
| 1 | Python 建立加密資料庫 | 通過 | `tests/test_go_sqlcipher.py`（`test_go_reads_database_written_by_python`） |
| 2 | Go 以相同金鑰讀取 | 通過 | 同上，含 FTS5 `MATCH` |
| 3 | Go 寫入後 Python 可讀 | 通過 | `test_python_reads_database_written_by_go` |
| 4 | Python 寫入後 Go 可讀 | 通過 | `test_go_reads_database_written_by_python` |
| 5 | 錯誤金鑰必須失敗 | 通過 | `test_wrong_key_is_rejected_without_leaking_it`、`TestOpenRejectsWrongKeyWithoutLeakingIt` |
| 6 | 明文 SQLite 必須遭拒絕 | 通過 | `test_plaintext_database_is_rejected`、`test_empty_database_file_is_rejected` |
| 7 | FTS5／JSON／WAL 運作正常 | 通過 | `selfcheck`（六項斷言一次跑完） |
| 8 | 兩個平台的 Docker 建置與啟動測試 | **未執行** | 本機無 Docker／Linux；移交 PR-12，不得視為通過 |
| 9 | `journal_mode`、`foreign_keys`、交易行為不變 | 通過 | `test_go_open_preserves_journal_mode_and_foreign_keys`、`test_transaction_rollback_keeps_python_state_intact` |
| 10 | Go smoke test 斷言集合與 `python -m vidora.cipher_check` 一致 | 通過 | `test_selfcheck_reports_the_same_acceptance_set`（加密往返、FTS5、JSON、WAL、明文拒絕、錯誤金鑰拒絕） |

額外驗證（不在 10 項之內，但屬於同一關卡）：

- `internal/db/sqlcipher_test.go`：9 個 Go 單元測試，`go test` 可獨立執行，不依賴 Python。
- `test_go_rebuilds_the_current_schema_from_python_ddl`：把 v43 的 137 條 DDL 交給 Go driver 重建（68 tables、118 indexes，含 `schema_migrations`），再由 Python 唯讀開啟確認可讀。這是「bundled SQLite 3.33.0 是否夠用」的直接證據。
- 缺金鑰時不建立任何檔案（`test_missing_key_fails_closed_without_touching_the_filesystem`）。

## 風險與再評估觸發

| 風險 | 現況 | 觸發條件與處置 |
| --- | --- | --- |
| bundled SQLite 3.33.0（2020）落後 Python 端 3.53.4 | 現有 Schema 可重建；未使用 `RETURNING`、`STRICT`、`DROP COLUMN` | PR-06 首次以 Go 執行完整 migration 前重跑；若需要 >3.33 語法，改採 `hanzoai/sqlcipher` + 純 Go 引擎，或自行 rebase driver |
| 上游自 2023-06-30 無新 commit | 無安全修補管道 | SQLite／SQLCipher 出現影響此版本的 CVE 時，評估 rebase 或更換 driver |
| 授權 | MIT + SQLCipher BSD，可接受 | PR-12 映像需附授權清單 |
| CGO 與 build tag 忘記帶 | 已在文件與測試建置指令中固定 | CI 加入 Go job 時（PR-12）以此指令為準 |
| 金鑰經 DSN 傳遞 | 已用 sanitized error 與環境變數約束 | 新增任何 Go DB 入口都必須走 `internal/db.Open`，不得自行拼 DSN 或記錄 |

風險 R-01（找不到可開既有資料庫的 driver）**已解除**；R-02（無金鑰退化為一般 SQLite）由 header 檢查、`cipher_version` 檢查與缺金鑰即失敗的測試覆蓋。

## 重現方式

```bash
# Go 端（需要 Go 1.27+ 與 C 編譯器）
go vet -tags 'sqlite_fts5 sqlite_json1' ./...
go test -tags 'sqlite_fts5 sqlite_json1' ./...
go run -tags 'sqlite_fts5 sqlite_json1' ./cmd/vidora-ciphercheck selfcheck

# 跨語言（Python 端會自動建置 Go 探針，缺 Go 時 skip）
.venv/bin/python -m unittest tests.test_go_sqlcipher -v
```

`cmd/vidora-ciphercheck` 只用 `VIDORA_DATABASE_KEY` 取得金鑰；子命令 `selfcheck|create|read|write|verify|replay` 皆為隔離的臨時資料庫操作。
