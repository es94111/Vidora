# PostgreSQL 與 MEGA S4 的 Restic 備份

Vidora 的播放器由正式媒體貯體讀取原片。獨立備份工作以唯讀憑證匯出 PostgreSQL 並取得參照物件，再讓 Restic 加密副本並寫進另一個私有貯體。兩路連線的用量仍可能影響播放，第一輪備份須量測首播與跳播。

```text
觀看者 → Vidora → 正式媒體貯體
PostgreSQL + 正式媒體貯體 → 備份容器 → Restic → 私有備份貯體
```

## 建置與部署

以 `compose.restic.yaml` 部署成 Oracle 節點上單獨的 Coolify Docker Compose 應用程式。映像以 UID/GID `65532:65532` 執行。先掛載加密磁碟，建立該 UID/GID 擁有、權限 `0700` 的專用目錄。首次要有空間放全部參照媒體、資料庫匯出及 Restic 暫存。日常更新會核對本機副本再重用，還原另外預留一份完整容量。

在 Mac 上用 Docker Desktop 演練時，選 Docker 的 Linux 宗卷作為測試工作目錄。這次本機驗收在 macOS 檔案共享的掛載上遇到 Restic `EIO`，改用 Linux 宗卷後完成備份。Oracle 以原生 Linux 加密磁碟掛載。

在原始碼根目錄用目標架構建置。發布映像前以同一個映像掃描 `HIGH` 與 `CRITICAL` 漏洞，掃描失敗時先更新相依基底，再重建並重測。更新基底時核對官方索引 digest 及目標架構。維運時定期重建並重新掃描相同平台。

```sh
docker buildx build --platform linux/arm64 --load \
  -f docker/vidora-restic.Dockerfile -t vidora-restic:local .
trivy image --image-src docker --scanners vuln --exit-code 1 \
  --severity HIGH,CRITICAL vidora-restic:local
```

| Coolify 環境變數 | 用途 |
| --- | --- |
| `VIDORA_BACKUP_HOST_DIR` | 已掛載的加密磁碟目錄 |
| `VIDORA_BACKUP_DATABASE_URL` | PostgreSQL 專用唯讀帳號 URL。Supabase 使用 session pooler 或直連，TLS 使用 `sslmode=verify-full`，必要時加 `sslrootcert` |
| `VIDORA_BACKUP_SOURCE_ENDPOINT`、`VIDORA_BACKUP_SOURCE_REGION`、`VIDORA_BACKUP_SOURCE_BUCKET` | 正式媒體的 HTTPS S3 端點、簽名區域與貯體 |
| `VIDORA_BACKUP_SOURCE_ACCESS_KEY_ID`、`VIDORA_BACKUP_SOURCE_SECRET_ACCESS_KEY` | 正式貯體的唯讀鍵。可讀物件、查資訊及列出該貯體 |
| `RESTIC_REPOSITORY` | `s3:https://<S4 端點>/<私有備份貯體>/vidora` |
| `AWS_ACCESS_KEY_ID`、`AWS_SECRET_ACCESS_KEY`、`AWS_DEFAULT_REGION` | 備份貯體專用鍵與簽名區域，容許 Restic 讀寫、列檔和維護它自己的鎖及快照索引 |
| `RESTIC_PASSWORD` 或 `RESTIC_PASSWORD_FILE` | 備份密碼，以 Coolify 執行期機密注入，並在密碼管理器保存。使用檔案時填容器內可讀的路徑，例如 `/work/restic-password`，檔案權限 `0600` |
| `VIDORA_BACKUP_VIDORA_IMAGE` | 建議記錄來源 Vidora 映像標籤或 digest，供還原使用 |
| `VIDORA_BACKUP_AT`、`VIDORA_BACKUP_LIMIT_KIB` | 預設臺北時間 `23:40` 及上下傳各 `5120` KiB/s |

先在獨立測試貯體使用合成資料完整執行 `init`、`backup`、`check` 和 `restore`。在正式備份貯體初始化一次。容器內排程每天自動執行，也可用以下命令手動執行。Coolify 的應用程式日誌會記錄開始階段、錯誤及完整快照 ID。工作目錄鎖會拒絕重疊執行。

```sh
docker compose -f compose.restic.yaml up -d
docker compose -f compose.restic.yaml run --rm backup init
docker compose -f compose.restic.yaml run --rm backup backup
docker compose -f compose.restic.yaml run --rm backup snapshots
```

PostgreSQL 匯出和媒體鍵以同一個唯讀資料快照擷取。下載核對 ETag、大小和 SHA-256。若下載期間媒體被更換或刪除，依失敗原因重跑，上一份完整快照仍可選。Restic 透過 `vidora-complete` 標籤列出可還原快照。既有資料庫備份的 30 天可作為新貯體的容量估算基準。日後規劃清理時先從 `restic forget --dry-run` 核對範圍，並保留還原驗證紀錄。

## 隔離還原

1. 選擇 `snapshots` 中的完整 ID。用 `check` 下載並驗證 Restic 資料。`restore` 檢查下載、資料庫及各媒體雜湊，完成後在主機加密目錄的 `restores/<快照 ID>/` 產生 `.dump`、`restore.list`、`manifest.json` 及 `media/`。

   ```sh
   docker compose -f compose.restic.yaml run --rm backup check
   docker compose -f compose.restic.yaml run --rm backup restore "$VIDORA_RESTORE_SNAPSHOT_ID"
   ```

2. 進入還原目錄，以相符版本的 PostgreSQL 用戶端匯入全新的隔離資料庫。`restore.list` 會保留預設的 `public` schema。用隔離貯體專用憑證，依 `manifest.json` 的鍵及 `content_type` 複製 `media/`，核對 SHA-256。容器內建背景和可重建的播放副本由同版本 Vidora 提供。

   ```sh
   pg_restore --exit-on-error --single-transaction --no-owner --no-privileges \
     --use-list=restore.list --dbname="$VIDORA_RESTORE_DATABASE_URL" vidora-postgresql.dump
   ```
3. 在隔離庫先關閉還原資料帶入的 `tunnel_settings` 與 `megas4_settings` 連線設定，再以隔離的 Vidora 實例和新的憑證指定測試貯體。使用測試網路與網址，並限制測試服務對外連線。原部署的憑證加密金鑰另由機密管理器取用。用有效分享、擁有者及未授權訪客驗證播放與存取規則，確認影片字幕、音檔與背景圖。

## 播放驗收

同一台裝置、同一網路及同一影片，分別在平時、媒體下載階段和 Restic 上傳階段測試擁有者及有效分享。依備份日誌確認測試確實和各階段重疊。每組記錄首張畫面與跳播完成時間、持續播放及播放器錯誤。與平時比較，兩項中位延遲各增加最多 0.5 秒，且沒有新增卡頓或播放錯誤。若超出，降低 `VIDORA_BACKUP_LIMIT_KIB`，再次量測再啟用排程。

[MEGA S4 API](https://github.com/meganz/s4-specs) · [Restic S3 儲存庫設定](https://restic.readthedocs.io/en/stable/030_preparing_a_new_repo.html) · [PostgreSQL 一致快照](https://www.postgresql.org/docs/17/app-pgdump.html)
