# PR-06：資料庫存取、資料模型與讀取 API

本文件是 PR-06 的決策紀錄與實測結果，拆成 PR-06a（migration runner）、PR-06b（讀取層）、
PR-06c（寫入層）三段完成。契約來源永遠是 `vidora/store.py` 與 `vidora/migrations.py`；
Go 只是另一種實作，不是重新設計。

## 結論

- **migration manifest 由 Python 產生，不手抄**：`internal/store/migrations.json` 是
  `scripts/export_migrations.py` 的產物，43 個步驟、290 條 statement 與 `vidora/migrations.py`
  逐條對應；`--check` 是守門檢查，清單一漂移就讓 `tests/test_go_store.py` 失敗。
- **不逐行翻譯 `store.py`**：Go 依資料領域拆成 `video`／`folder`／`segment`／`order`／
  `revision`／`write` 六個檔案，只實作 Python 對外的語意，內部 helper 重新命名。
- **行為等價用黃金樣本證明，不靠閱讀**：讀取層與寫入層各有一支 Python 對照程式，
  在同一份 fixture 上跑出快照，再由 Go 重跑同一串操作比對 `encoding/json` 輸出。
  兩支測試（`TestReadLayerMatchesPython`、`TestWriteLayerMatchesPython`）目前都通過。
- **寫入一律在交易內**：每個公開寫入函式都是「一個交易」對應「一次 Python `with connection:`
  block」，中途失敗整批 rollback，不會留下半套字幕版本。
- **`library_revision` 只由 trigger 維護**：Go 的任何寫入都不碰它（migration 32 的 trigger 負責），
  但 `folders.revision` 必須由 `_touch_folder` 等價的 `touchFolder` 自己累加，
  這是樂觀鎖的來源，漏掉它會讓 UI 的「重新排序」永遠不衝突。

## 分層與檔案

| 檔案 | 對應 `store.py` | 內容 |
| --- | --- | --- |
| `internal/store/migrations.json` | `vidora/migrations.py` | 由 `scripts/export_migrations.py` 產生的 manifest，含 `{{now}}`／`{{uuid}}` placeholder |
| `internal/store/migrate.go` | `Database.migrate` | 依版本套用 manifest、`schema_version` 記錄、placeholder 展開 |
| `internal/store/store.go` | `Store.__init__`、`_scoped`、`_now` | `Store`、`New`、`SetClock`、`tx`、`ErrNotFound`、`ConflictError`、`ValidationError`、`FormatTimestamp` |
| `internal/store/language.go` | `language_catalogue`、`describe_language_selection` | 語言目錄、代碼正規化、顯示標籤 |
| `internal/store/caption.go` | `caption_style` 相關 | 字幕樣式 schema 與 `DefaultSettings` |
| `internal/store/video.go` | `_library_filters`、`count_videos`、`list_videos`、`get_video`、`_decode_video` | 影片讀取、篩選、tag 解碼 |
| `internal/store/folder.go` | `list_folders`、`get_folder` | 資料夾讀取與彙總 |
| `internal/store/segment.go` | `list_segments`、`list_translation_cues`、`subtitle_revision`、`_video_context`、`_owned_context` | 字幕與逐字稿讀取、owner scope |
| `internal/store/write.go` | `create_folder`、`update_folder`、`delete_folder`、`create_video`、`update_video`、`update_settings`、`delete_video` | 基本新增／更新／刪除 |
| `internal/store/order.go` | `folder_order_snapshot`、`reorder_folder_videos`、`move_videos`、`list_move_undos`、`undo_move` | 資料夾排序、批次搬移、復原 |
| `internal/store/revision.go` | `replace_segments`、`replace_media`、`_archive_subtitles`、`_archive_reading_assets`、`update_subtitles` | 字幕修訂、版本封存、媒體替換 |

`subtitles.apply_operations`（逐字稿編輯引擎本身）**不在 PR-06**；PR-06 只實作它的前置條件
（修訂號、樂觀鎖、版本封存），編輯指令的語意留給 PR-10。

## 黃金樣本比對

兩支匯出程式共用同一份 fixture（`scripts/export_store_reads.py` 的 `build()`），
在暫存目錄建立一個真正的 SQLCipher 資料庫，再呼叫 **Python 的 `vidora.store`** 取得基準快照。

```bash
.venv/bin/python scripts/export_store_reads.py            # 讀取層基準
.venv/bin/python scripts/export_store_writes.py           # 寫入層基準（17 個操作）
```

比對方式：Go 測試在 `t.TempDir()` 內用同一份 fixture 建庫，跑同一串操作，
每一步都把「去掉識別碼的圖書館狀態」序列化成 JSON 與 Python 快照比對。

刻意排除在快照外的欄位與原因：

| 欄位 | 原因 |
| --- | --- |
| 所有 UUID 主鍵、`undo_id` | 每次執行都不同，無法逐字比對；改用「標題／名稱」對照 |
| `created_at`、`updated_at` | 依牆鐘時間；測試用 `SetClock` 固定 Go 側，Python 側不固定 |
| `library_revision` | 由 trigger 遞增，數值取決於寫入次數，本身不是契約 |

刻意保留在快照內的欄位：**`folders.revision`**。它是樂觀鎖的實際來源，
漏掉 `touchFolder` 的累加只有把它放進快照才抓得到——這是本 PR 實際踩到並修掉的漏洞
（曾有一次刻意移除 `revision = revision + 1` 的變異測試仍然通過，補上欄位後才正確失敗）。

## 已知偏離

只有一處，且是有意的：

- Python 的 `str(item.get("source_text", ""))` 會把明確的 `null` 變成字串 `"None"`；
  Go 用 `textOf` 轉成 `""`。`"None"` 是 bug，不是契約，因此不複製。

其餘照抄 Python 的怪癖，包括 `replace_media` 在切換來源時**連續兩次**遞增
`current_subtitle_revision`（刪除 segments 後一次、`source_version` 遞增後再一次），
以及 `undo_move` 在來源資料夾已不可用時回傳的固定訊息
「無法復原：影片已變更或不存在，未移動任何影片。」。

## Owner Scope

- 所有讀取與寫入都經過 `_scoped`／`_owns` 等價的檢查；Go 端是 `ownedContext`／`owns`。
- `create_folder(name)` 在 Python 的 `owner = owner or ""` 下會建立 owner 為空字串的資料夾，
  這類資料夾**不屬於任何 owner**；fixture 需要 owner 範圍的呼叫時必須顯式傳 `owner`，
  否則會得到「找不到使用中的資料夾」。Go 端保留同樣語意。
- 反向測試：`tests/test_go_store.py` 會跑 `go vet ./...` 與 `go test ./internal/store/`，
  IDOR／角色越權的完整矩陣留給 PR-07。

## 驗收

| 項目 | 指令 | 結果 |
| --- | --- | --- |
| manifest 與 Python 一致 | `.venv/bin/python scripts/export_migrations.py --check` | 通過 |
| Go 資料層測試 | `go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/store/` | 通過（含兩支黃金比對） |
| 靜態檢查 | `go vet -tags 'sqlite_fts5 sqlite_json1' ./...` | 無輸出 |
| 外層守門 | `.venv/bin/python -m unittest tests.test_go_store` | 5 tests OK |

建置須帶 `-tags 'sqlite_fts5 sqlite_json1'`，理由見 `docs/migration/sqlcipher.md`。

## 重現

```bash
# 重新產生 migration manifest（僅在 vidora/migrations.py 變更時）
.venv/bin/python scripts/export_migrations.py

# 重新產生黃金樣本（僅在契約刻意變更時）
.venv/bin/python scripts/export_store_reads.py
.venv/bin/python scripts/export_store_writes.py

# 驗證
go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/store/
.venv/bin/python -m unittest tests.test_go_store
```
