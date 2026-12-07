# Vidora PostgreSQL 19 部署與遷移

Vidora 伺服器只支援 PostgreSQL（自架或託管如 Supabase），在啟動新容器時自動套用 schema 升級。從 SQLite 改用 PostgreSQL 時，使用映像內的 `vidora-db-migrate` 搬移資料。

> **升級順序警告（重要）**：新版 Vidora 已移除 SQLite 執行期後端，`VIDORA_DATABASE_DRIVER=sqlite` 會直接拒絕啟動。既有 SQLCipher 部署**必須先**（在仍使用舊版或本映像的離線工具時）用下方流程以 `vidora-db-migrate` 把資料搬入 PostgreSQL、驗證完成，**再**升級映像並以 PostgreSQL 模式啟動；順序顛倒會讓新版伺服器無資料庫可用。離線工具（`vidora-db-migrate`、`vidora-archive`、`.vdb` 還原）仍可讀取 SQLCipher 檔案，不受影響。

## 設定 Coolify

1. 在 Vidora 專案內建立專用 PostgreSQL 19 資源。使用已驗證的 `postgres:19.0-trixie` 版本和 digest，持久化 `/var/lib/postgresql`，使用私有網路和專用資料庫。資料庫角色須擁有 Vidora 的資料庫及 `public` schema，供啟動時執行 DDL。使用獨立管理角色建立資料庫及權限。
2. 啟用 Coolify PostgreSQL TLS，將 Coolify CA 憑證唯讀掛載到 App 容器。應用程式以簽發憑證時使用的資料庫資源 DNS 名稱連線，使用下列部署機密。

   ```dotenv
   VIDORA_DATABASE_DRIVER=postgres
   VIDORA_DATABASE_URL=postgresql://vidora:<URL-encoded-password>@<database-uuid>:5432/vidora?sslmode=verify-full&sslrootcert=/etc/ssl/certs/coolify-ca.crt
   VIDORA_DATA_DIR=/data
   ```
3. 沿用原本的媒體卷、HTTPS、Google 登入、應用憑證加密與階段密鑰。將原始 `VIDORA_DATABASE_KEY` 存入安全的維運機密，供 SQLite 快照、舊版還原與 `.vdb` 使用。PostgreSQL 連線用的是專用資料庫密碼。

[Coolify PostgreSQL](https://coolify.io/docs/databases/postgresql) · [Coolify 資料庫 TLS](https://coolify.io/docs/databases/ssl)

## 搬遷現有 SQLite

在隔離網路及空的 PostgreSQL 資料庫演練一次。使用目前正式站的 SQLite 作為唯一來源。快照暫存目錄需可寫且位於加密儲存，執行工具的帳號要能讀取 SQLite 和其既有 WAL/SHM。使用原始環境變數 `VIDORA_DATABASE_KEY` 和目標 `VIDORA_DATABASE_URL` 提供機密。

```sh
vidora-db-migrate snapshot --source /source/vidora.sqlite3 --target /staging/vidora.sqlite3
vidora-db-migrate import --source /staging/vidora.sqlite3
vidora-db-migrate verify --source /staging/vidora.sqlite3
```

快照使用 SQLite 線上備份 API，包含已提交但仍在 WAL 的交易。工具需要使用本映像支援的最新 schema。較舊的來源先以對應 Vidora 容器在隔離的 SQLite 副本自動升級。匯入以交易建立 schema 和資料，檢查外鍵及逐表雜湊後才提交。若連線在提交時中斷，先執行 `verify` 確認結果。保留逐表筆數及雜湊報告，並核對影片檔案與資料庫中的路徑。還原搬遷時建立的備份後，可再用原 SQLite 快照執行 `verify`，核對資料列、主鍵、外鍵及下一個可用流水號。

正式切換時停用進站流量並停止 Vidora 及背景寫入。保存原映像、設定與加密的 SQLite 檔案。重做最終快照再匯入空的正式 PostgreSQL。驗證資料、檔案與備份後，使用 PostgreSQL 模式啟動正式容器，檢查 `/readyz` 並用原 HTTPS 網址登入，確認影片與紀錄。放行流量前遇到問題可用原映像、設定及切換前 SQLite 回滾。PostgreSQL 開始接收寫入後，先保存最新 PostgreSQL，再修復或還原 PostgreSQL。

## 備份及還原

使用 Supabase 與 MEGA S4 私有媒體貯體的部署，可依 [Restic 與 MEGA S4 備份手冊](restic.md) 建立獨立備份工作，在 Vidora 提供播放的同時備份資料庫和媒體。

在 Coolify 的 PostgreSQL 資源 **Backups** 選取 Vidora 資料庫，設定每日 `pg_dump` 和保留份數。需要完整備份時，先停止 Vidora 及背景工作寫入。到 Coolify 的 PostgreSQL 資源 **Backups** 選擇 **Back up now**，同時到 Vidora 應用資源 **Backups → Storage backups** 選取 `/data` 並執行備份。在兩筆執行都回報成功後再恢復寫入，並記錄執行 ID、檔案 SHA-256、Vidora 映像和必要機密的儲存位置。配對還原時，使用相符版本的 `pg_restore --exit-on-error --single-transaction` 還原至隔離的空資料庫，並將資料卷壓縮檔解到獨立目錄。以同組備份的檔案 SHA-256、影片清單及資料庫路徑核對還原結果，再裝載資料卷。舊 `.vdb` 以原金鑰還原至隔離的 SQLite，再用匯入工具搬遷。

資料庫、備份檔及還原暫存都需要加密儲存。自管 Linux 可使用 LUKS2，雲端 VM 可使用 KMS 加密區塊磁碟。Coolify 備份檔使用專用加密磁碟，在掛載缺失時設定備份失敗。資料庫定期備份與暫存壓縮檔的容量均需納入磁碟規劃。Mac 可透過 Colima 將專用加密磁碟提供給 Coolify。大型資料卷備份前，確認 Docker 對新建容器使用有限的日誌大小，避免壓縮輸出占滿 Docker 磁碟。

[Coolify 資料庫備份](https://coolify.io/docs/databases/backups) · [Coolify 資料卷備份](https://coolify.io/docs/core/persistent-storage/storage-mounts/backups)

### 朗讀音檔備份

保存朗讀音檔的版本使用 schema v68。既有資料庫會在 active 容器啟動時自動升級。回復較舊映像時請同時還原升級前的資料庫與對應的媒體備份。

以本機媒體卷儲存時，備份及還原要配對 PostgreSQL 備份與媒體卷內的 `media/reading-speech/`。採用 S3 或 MEGA S4 時，另以私有物件儲存的備份保留 `reading-speech/` 及同名收據。計畫性備份或換 bucket 前先停止寫入及朗讀工作，將原鍵和值一併複製，並以一份已存朗讀驗證播放後再恢復流量。多節點本機儲存需共用同一媒體卷。

使用者可從閱讀面板清除單份文件的朗讀。管理員在帳號離場時可使用 `DELETE /api/admin/users/{email}/reading-speech` 清除該帳號的全部朗讀音檔，要求標頭使用 `Content-Type: application/json`。帳號權限及影片資料由各自的管理流程處理。
