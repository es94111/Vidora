# PR-13：正式切換與移除舊程式

本文件是 v1.46.0 切換的執行手冊與決策紀錄。PR-00 到 PR-12 把 `vidora/` 的 184 條路由、
SQLCipher 存取、備份封存、Docker Updater 與前端全部移植到 Go／TypeScript；PR-13 只做
**流程切換**與**移除已無用途的 Python 程式**，不改任何行為。

> 本頁是 v1.46.0 的歷史手冊。升級目前的 Vidora 版本請依 [PostgreSQL 部署與遷移](postgresql.md)。

## 結論

- **映像檔只剩一個**：`Dockerfile` 直接建置 Go 伺服器與 TypeScript 前端，`go.Dockerfile`
  已刪除，`latest` 自 v1.46.0 起就是 Go 映像。Python 只保留在映像內的 `/opt/yt-dlp`
  虛擬環境（見〈唯一保留的 Python〉）。
- **舊資料不必先轉檔**：`vidora` 讀的就是既有的 SQLCipher 資料庫，`sqlite_schema` 由
  `internal/store` 以凍結的遷移清單套用（`internal/store/migrations.json`）。切換不需要
  匯出／匯入資料庫。前提是資料庫已是最終版（v43）或是全新建立：**版本較舊的既有資料庫
  必須先以 `es94111/vidora:v1.45.0` 啟動一次**讓它升級到 v43，v1.46.0 起遇到較舊的資料庫
  會拒絕啟動而不是就地升級。
- **明文資料庫與 v1 舊備份要另外轉**：`vidora/encrypt_storage.py` 的離線轉換移植為
  `vidora-archive encrypt-storage`（`internal/legacy` + `internal/db.ConvertPlaintext`），
  語意逐條保留：來源永不修改、目的地必須不存在、頁面等價匯出、明文來源警告不變。
- **回退是換映像標籤，不是換資料庫**：v1.45.0 的 Python 映像與 Go 映像共用同一個
  SQLCipher 資料庫與同一組遷移版本，回退只需要把 `image:` 指回 `es94111/vidora:v1.45.0`
  並保留 `/data`。
- **驗收證據留在版本內**：`VERSION`、`/api/app-version`、`docs/releases/v1.46.0.md` 與
  `scripts/cutover-check.sh` 構成切換前後可重跑的檢查。

## 切換程序

計畫書 §PR-13 的九個步驟，逐條對應到可執行的指令。`scripts/cutover-check.sh` 會依序提醒
並在每個關卡停下來要求確認，避免手動跳步。

### 1. 宣告維護窗口，停止新的使用者寫入

在公告時間內把反向代理切成維護頁或直接停掉應用容器：

```sh
docker compose stop vidora
```

Go 伺服器沒有「唯讀模式」，因此**停止行程**就是停止寫入的唯一可靠方式。不要只關閉
路由或撤銷 session，背景 Job 仍會寫入資料庫。

### 2. 停止新的 Job 領取，等待或安全終止執行中的工作

先讓 Job 迴圈收斂再停機：

```sh
docker compose exec vidora vidora-archive recover   # 沒有殘留工作時輸出 {"recovered": false}
```

`recover` 會把 `queued`／`running` 的殘留工作標記為中斷並回報，這是 Python 版
`python -m vidora.restore --recover` 的等價指令。若有工作正在下載，讓它跑完或確認可重跑，
再進行下一步。

### 3. 停止 Python 應用與所有相關寫入者

```sh
docker compose down          # 只停容器，不動 /data
docker ps --filter name=vidora   # 必須為空
```

若同時跑著 updater 容器（`compose.updates.yaml`），它也會一起停止；它不寫入 `/data`，
但會在切換期間嘗試更新容器，因此必須先停。

### 4. 建立可驗證的加密備份與版本記錄

備份必須在**容器停止後**建立，否則 SQLite 的 WAL 可能還在寫入：

```sh
VIDORA_DATABASE_KEY="$(cat /run/secrets/vidora_db_key)" \
  docker run --rm -v vidora_data:/data -v "$PWD":/backup \
  -e VIDORA_DATA_DIR=/data -e VIDORA_DATABASE_KEY \
  es94111/vidora:v1.46.0 \
  vidora-archive verify /backup/vidora-<timestamp>.vdb
```

備份本身由管理端「備份」頁或 `POST /api/admin/backups` 產生；切換前先確認最新一份
存在，再用 `vidora-archive verify` 驗證（會解出成員、比對 manifest、以金鑰 `_check_db`、
檢查 media 參照）。同時記錄目前版本：

```sh
curl -fsS http://127.0.0.1:8000/api/app-version
docker inspect --format '{{.Config.Image}} {{index .Config.Labels "org.opencontainers.image.version"}}' vidora
```

### 5. 確認資料庫完整性與版本

下列指令使用當時的 `v1.46.0` 映像內附的工具。新版可從原始碼執行 `go run -tags 'sqlite_fts5 sqlite_json1' ./cmd/vidora-ciphercheck verify /data/vidora.sqlite3`，以當前版本的 schema 為準。

```sh
VIDORA_DATABASE_KEY=... vidora-ciphercheck verify /data/vidora.sqlite3
```

`verify` 會用同一組 SQLCipher 參數開啟資料庫並回報 schema 版本。預期版本必須等於
`internal/store/migrations.json` 的最後一筆（`store.LatestVersion()`，v43）。若版本**低於**
v43，請先以 `es94111/vidora:v1.45.0`（最後一個內建升級器的版本）啟動一次讓它自行套用缺少
的遷移、升到 v43，再改用新映像；若版本**高於**執行檔支援的版本，伺服器同樣會拒絕啟動，
而不是降級寫入。Go 映像不提供既有資料庫的就地升級，只會建立全新資料庫。

### 6. 使用新 Go 映像檔啟動

```sh
docker compose pull vidora
docker compose up -d vidora
docker compose logs --tail=50 vidora
```

這個歷史步驟的 `compose.yaml` 需指定 `es94111/vidora:v1.46.0`。啟動時
`config.FromEnvironment` 需要 `VIDORA_DATA_DIR` 與 `VIDORA_DATABASE_KEY` 同時存在；只給其中
一個會直接失敗，這是刻意的（見 `internal/config`）。

### 7. 執行 Smoke / Security / Business Test

```sh
scripts/cutover-check.sh http://127.0.0.1:8000
```

腳本檢查：`/healthz`、`/api/app-version`（版本需為 `1.46.0`）、`/api/config`、
`/api/session`、`/`、`/admin`、`/static/app.js`、`/login` 與未登入時 `/api/videos` 的
`401`／`200` 契約，並確認回應帶有安全標頭。Business Test 仍需人工走一次：登入、上傳或匯入
一部影片、產生字幕、建立分享連結、對分享頁提問一次。

### 8. 確認通過後開放服務

移除維護頁、恢復反向代理，並把切換前的備份與版本記錄留在 `docs/releases/v1.46.0.md`
的「切換紀錄」段。

### 9. 監控期間保留可回退的舊映像檔

**不要**在監控期結束前刪除 `es94111/vidora:v1.45.0`，也不要刪除切換前的備份。回退步驟：

```sh
docker compose stop vidora
# 把 compose.yaml 的 image 改回 es94111/vidora:v1.45.0
docker compose up -d vidora
```

回退不需要還原資料庫：v1.45.0 與 v1.46.0 的遷移清單相同。只有在監控期間**新增**了
遷移時才需要還原備份，而 PR-13 沒有新增任何遷移。若曾用 `encrypt-storage` 轉換明文資料庫，
回退前必須把 `VIDORA_DATABASE_KEY` 指回轉換後的金鑰，來源明文檔不可再被當成資料庫使用。

## 唯一保留的 Python

計畫書要求「若 `yt-dlp` 或其他必要外部工具仍使用 Python，必須明確保留並說明」。
v1.46.0 之後映像內只剩這一項：

- **`yt-dlp` 在 `/opt/yt-dlp` 的 venv 內**，由 `internal/downloader` 以
  `/opt/yt-dlp/bin/yt-dlp` 呼叫（`PATH` 亦已前置）。它是外部下載工具，沒有等價的 Go 二進位，
  因此在映像內保留 `python3` 與 `python3-venv`。
- venv 內的 `pip` 與 `setuptools` 在建置階段就移除，執行階段沒有可安裝套件的 Python。
- **應用程式本身沒有任何 Python 程式碼**：`vidora/`、`run.py`、`tests/*.py`、`scripts/*.py`
  與 `requirements*.txt` 已在 PR-13 刪除。

## 測試與 fixture 來源

Python 測試不是被丟掉，而是逐項搬成 Go 或 Node：

| 原本 | 現在 |
| --- | --- |
| `tests/test_go_*.py`（Go 行為斷言） | `internal/**` 的 `*_test.go` |
| `tests/test_sharing_frontend.py`、`tests/test_frontend_contract.py` | `tests/frontend/markup-contract.ts` |
| 其餘 `tests/*_frontend.py` | `tests/frontend/*_harness.ts`（由 `run-all.ts` 執行） |
| `scripts/export_*.py`（Python↔Go 契約匯出） | 已凍結在 `internal/**/testdata/*.json` 與 `internal/store/testdata/schema_fingerprint.txt` |
| `scripts/ci/docker_credential_store.py` | `scripts/ci/docker-credential-store.ts` |
| `tests/fixtures/dataset.py` | `tests/fixtures/dataset.json` 與 Go 端產生的 `tests/frontend/fixtures/*.json` |

**Golden fixture 的出處**：`testdata/*.json` 是移植期間由 Python 實作產生的輸出，之後就成為
凍結的契約。為了避免「測試跟著實作漂移」，這些檔案只能由 `internal/version` 記錄的移植版本
重新產生，不接受手改；`TestSchemaMatchesFrozenBaseline` 以
`internal/store/testdata/schema_fingerprint.txt` 對 `sqlite_schema` 取指紋，任何未經遷移的
結構變動都會失敗。

## 移除清單

| 路徑 | 理由 |
| --- | --- |
| `vidora/`（57 檔） | 全部由 `internal/` 與 `cmd/` 取代 |
| `run.py` | 由 `go run ./cmd/vidora` 取代 |
| `requirements*.txt` | 應用程式不再有 Python 相依 |
| `tests/*.py`、`tests/helpers.py` | 改寫為 Go／Node |
| `scripts/export_*.py`、`scripts/gen_*.py` | 契約已凍結，產生的 Go 表已提交 |
| `scripts/ci/docker_credential_store.py` | 改寫為 `scripts/ci/docker-credential-store.ts` |
| `go.Dockerfile` | 只剩一個 `Dockerfile` |

`go.mod`／`go.sum`、`frontend/package.json` 與 `static/` 不受影響。
