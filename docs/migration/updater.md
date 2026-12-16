# PR-11c：Docker Updater 與管理端更新橋接

> 歷史遷移紀錄。Vidora 已移除內建網頁更新器，現行 Docker 升級方式請見 [手動更新 Docker Compose](../../README.md#手動更新-docker-compose)。

本文件記錄 `vidora/docker_updater.py`（1,089 行）與 `vidora/updates.py`（管理端橋接）
移植到 Go 的決策與驗證。Updater 是唯一掛載 Docker socket 的行程；Web 行程永遠不接觸
Docker，只透過私有網路與共用權杖呼叫它。

## 結論

- **權限邊界沒有改變**：`cmd/vidora-updater` 是獨立執行檔，只讀取
  `VIDORA_UPDATER_TOKEN`／`VIDORA_UPDATE_*`／`VIDORA_DOCKER_SOCKET`，只連 Unix socket。
  Web 端（`internal/admin/updates.go`）只會發出 HTTP，且不跟隨 redirect，避免把
  `Authorization: Bearer` 帶到別的主機。
- **狀態機完全以 journal 為準**：`status.json` 用 schema 1 envelope 原子寫入（暫存檔 0600、
  `fsync`、`rename`、目錄 `fsync`）。啟動時遇到 `recovery_required`、殘留的
  `checking`／`updating`／`restarting` 或完整 transaction，會先阻擋新操作並在背景復原。
  壞掉的 journal 一律 `failed` + blocked，不會冒險接受更新。
- **更新失敗一定先還原**：pull、inspect、create、start、健康檢查任一失敗都會走
  `restorePrevious`。備份容器改名為 `target-vidora-backup-<uuid>`；rollback 只有在舊容器
  Id／Image／Name 都符合 journal 時才會操作，避免誤刪營運者新建的同名容器。
- **容器規格是 allowlist**：`CONFIG_FIELDS`／`HOST_CONFIG_FIELDS`／`MOUNT_FIELDS` 逐一複製，
  不把 Docker inspect 的任意欄位傳回 `create`。`Config.Image` 固定用剛拉下的 image id；
  只有 `VIDORA_VERSION`／`VIDORA_BUILD_COMMIT` 會從舊容器更新，其餘部署密鑰保留。
- **資料掛載必須可持久化**：`PreserveMounts` 要求 `/data`（或 `VIDORA_DATA_DIR`）被一個
  RW 的 bind／volume 覆蓋；named volume、anonymous volume 實際名稱、`BindOptions`／
  `VolumeOptions`／`TmpfsOptions` 都會保留。只有兩個前導斜線的 POSIX 路徑
  （`//data`）依 `posixpath.normpath` 保留，`///data` 會收成 `/data` 而拒絕。
- **平台與版本不猜測**：pull 時帶 `linux/<arch>[/variant]`，pull 後再比對
  `inspect image` 的平台；版本優先用容器環境變數 `VIDORA_VERSION`，其次
  `org.opencontainers.image.version`。沒有標籤時視為未知，不會把舊值繼承下來。
- **指紋是「部署有沒有被改動」的依據**：`TargetFingerprint` 對
  `{Config, HostConfig, Mounts, Networks}` 取排序、緊湊 JSON 的 SHA-256；Python 用
  `ensure_ascii=True`，Go 以 `marshalASCII` 產生相同的 `\uXXXX` 轉義。check 前後、
  update 前都會重算，營運者若在中間改動容器就會失效。
- **健康等待與回復一致**：`WaitHealthy` 每 2 秒檢查、上限 300 秒；Running、非
  Dead／Paused／Restarting、Status 不在 exited／dead／removing、health 不是 unhealthy
  才算健康。commit 後的備份清理失敗只改變訊息，不會把已健康的新容器 rollback。
- **HTTP 契約逐條對齊**：只允許 `/status`（GET）、`/check`（POST）、`/update`（POST）；
  單一 `Authorization`、單一 `Host`、任何 `Origin` 拒絕、`Transfer-Encoding`／
  `Content-Encoding` 拒絕；body 上限 8 KiB、必須是唯一 Content-Length 的 JSON 物件，
  重複 key／NaN／Infinity 一律 400。回應固定 `Connection: close`、
  `Cache-Control: no-store`、`X-Content-Type-Options: nosniff`，HEAD 不送 body。
- **管理端橋接只回傳 allowlist**：`internal/admin/updates.go` 的 `publicUpdateStatus`
  只輸出 phase、message、版本、時間、image id 等欄位，`can_update` 會依
  phase（available／rolled_back）、兩個 image id 與差異重新計算，不信任 updater。
  409／503／無效 JSON／過大回應都映射成安全的 `admin.Error` 訊息。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/updater/settings.go` | `Settings`、`split_image`、`canonical_repository` | `Settings`、`SplitImage`、`CanonicalRepository`、`Validate`、`FromEnvironment`（區分未設定與空字串） |
| `internal/updater/spec.go` | `CONFIG_FIELDS`、`selected`、`network_endpoints`、`target_fingerprint`、`image_version`、`image_platform`、`preserve_mounts`、`replacement_specification`、`posixpath.normpath` | 容器規格 allowlist、指紋、掛載保留、`posixNormpath`、`marshalASCII`／`marshalUnicode` |
| `internal/updater/engine.go` | `UnixHTTPConnection`、`DockerEngine` | Unix socket HTTP、API 1.41–1.45 協商、inspect／pull／stop／rename／create／start／remove／network |
| `internal/updater/updater.go` | `Updater` 狀態機 | journal 原子寫入與驗證、check／update／rollback／recover、健康等待 |
| `internal/updater/server.go` | `UpdaterHTTPServer`、`_authorize`、`_body`、`_dispatch` | HTTP handler、權杖常數時間比較、Host／Origin／編碼檢查、嚴格 JSON |
| `cmd/vidora-updater/main.go` | `main` | 啟動失敗只印固定訊息並回 1；`ReadTimeout`／`WriteTimeout`／`IdleTimeout` 10 秒、標頭上限 64 KiB |
| `internal/admin/updates.go` | `updates.py` | `UpdatesStatus`、`RequestUpdateOperation`、`publicUpdateStatus`、`UpdateHTTPClient`（不跟隨 redirect） |
| `internal/updater/testdata/cross.json` | 無（跨語言 fixture） | split image、canonical repository、network endpoints、fingerprint、image version／platform、mount 保留 |

## 測試

| 檔案 | 數量 | 重點 |
| --- | --- | --- |
| `internal/updater/spec_test.go` | 8 | 跨語言純函式 fixture、`SplitImage` 拒絕案例、`PreserveMounts`、`ReplacementSpecification`、image metadata、`Settings.Validate`、`posixNormpath`、`FromLookup` 空字串語意 |
| `internal/updater/updater_test.go` | 7 | check 可用／已是最新、成功更新並移除備份、start 失敗 rollback、busy／blocked 409／503、壞 journal 與 blocked journal 重啟 |
| `internal/updater/server_test.go` | 5 組 | Bearer、瀏覽器與壞 Host、路徑／方法、body 長度／Content-Type／重複 key、check 202 與 update 需先 check |
| `internal/updater/engine_test.go` | 8 | API 協商與快取、identifier escape、pull 錯誤事件／空串流、所有容器操作的 method／URI／body、create Id 驗證、逾時與過大回應、狀態碼 |
| `internal/admin/updates_test.go` | 7 | `status` allowlist／截斷／`can_update` 重算、未設定與無效設定的訊息、URL／權杖驗證、check／install 的驗證與 audit、409／503／壞 JSON／redirect／過大回應 |
| `tests/test_go_mcp_errors.py` | 3 | MCP 錯誤查詢與 Python 逐欄相等 |

## 刻意差異

- **排序**：Go `encoding/json` 對 map 一律排序 key；Python `json.dumps` 保留插入序。
  journal 與 HTTP JSON 的物件語意相同，只有位元組順序不同。需要跨語言相等的
  `TargetFingerprint` 另外使用排序後的緊湊 JSON，且有 fixture 鎖住。
  掛載以容器內目的地排序，Docker inspect 改變回報順序時仍視為同一份設定。
- **HTTP 連線重用**：Python 每個操作開一條 `HTTPConnection`；Go 也每次建立
  `http.Client` 並停用 keep-alive，避免把狀態帶到下一次 Docker 呼叫。
- **Pull 的讀取逾時**：Python 的 socket timeout 是 300 秒、整體 deadline 1800 秒；
  Go 用 30 分鐘 context，整體上限相同，但沒有逐次讀取的 300 秒 idle timeout。
  所有資料量仍有 64 KiB／64 MiB 上限。
- **JSON 數字**：Go 以 `json.Number` 解碼 Docker 回應，避免大整數被轉成 float；
  Python 是 `int`／`float`。兩邊都只把值原樣放回容器規格。
- **HTTP 標頭上限**：Python `BaseHTTPRequestHandler` 預設 64 KiB；Go 明確設定
  `MaxHeaderBytes = 64 << 10`。Go 另外加上 10 秒讀寫與 idle timeout。
- **管理端的 `client_build`**：`updates.py` 的靜態資產 revision 需要 Web Server 的
  `StaticDir`，留到 PR-11d 與 `/api/version`、HTML placeholder 一起接線。

## 尚未接線

`/api/admin/updates` 與 `/api/admin/updates/{check,install}` 的 HTTP 路由、管理員 UI 的
按鈕狀態、以及 `client_build` 的 revision 注入屬於 PR-11d。`internal/admin/updates.go`
已提供路由層所需的 `UpdatesStatus`／`RequestUpdateOperation`。
