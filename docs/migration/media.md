# PR-09：媒體串流與儲存

本文件是 PR-09 的決策紀錄與實測結果。契約來源是 `vidora/storage.py`（96 行）、
`vidora/media.py`（39 行）、`vidora/streaming.py`（269 行）、`vidora/storyboards.py`
（243 行）、`vidora/uploads.py`（315 行）與 `vidora/server.py` 的 `_stream_object`
（L4172）；Go 只重寫實作，不改語意。FFmpeg／ffprobe 仍是外部程序。

## 結論

- **Range 的行為逐位元對齊**：`ParseRange` 與 `ServeObject` 對 17 種 `Range` 標頭
  （`bytes=0-4`、`bytes=-5`、`bytes=999-`、`items=0-4`、多段、空白、顛倒、超界…）
  回傳相同的 status、`Content-Range`、`Content-Length`、`Accept-Ranges` 與 body。
  合法範圍一律 `206`，無法滿足一律 `416` 並帶 `Content-Range: bytes */<size>`。
- **授權在串流中途仍會被撤銷**：`RecheckInterval` 讓長串流每隔一段時間重問
  `Allowed`；`TestServeObjectStopsWhenAuthorizationIsRevokedMidStream` 證明撤銷後
  串流會中止而不是把整支影片送完。
- **授權失敗不洩漏檔案資訊**：`Allowed` 回 false 時只寫 403，不讀物件、不列大小；
  `TestServeObjectForbidden` 斷言 body 為空且沒有 `Content-Length`。
- **快取鍵含來源版本**：`derivedID(profile, namespace, key, revision)` 是
  `sha256` 前十進位；`revision` 一變（`media_revision`）就換鍵，舊檔由 `Prune`
  回收，因此換檔後不會播到上一個版本。
- **同時最多兩個 FFmpeg 轉檔**：`PlaybackMaxPending = 2`，其餘請求拿到
  `state=preparing` 並依 `RetrySeconds`（300 秒）重試，不堆積程序。
- **失敗會被記住五分鐘**：`recordFailureLocked` 保留錯誤碼到 `RetrySeconds`，
  避免壞檔每 300 毫秒重新啟動一次 ffmpeg。
- **上傳配額用宣告大小計算**：`Create` 以 `size`（不是已收到的位元組）累計
  owner／全域／磁碟預算，所以先宣告 4 GiB 的請求無法靠慢慢傳繞過上限。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/media/storage.go` | `storage.py` | `Storage`／`Namer` 介面、`LocalStorage`（含 `ErrInvalidKey` 路徑逃脫防護）、`ContentTypeFor` 固定表、`StorageConfig`、`BuildStorage` |
| `internal/media/s3.go` | `storage.py` 的 `S3Storage` | 手寫 SigV4：`CredentialsFromEnv`、`NewS3Storage`、`Save`、`OpenRange`、`Size`、`DownloadTo`、`Delete`、`encodePath` |
| `internal/media/range.go` | `streaming.py` 的 `_parse_range`／`_serve_object` | `ByteRange`、`ParseRange`、`ServeOptions`、`ServeObject`、`contentDisposition` |
| `internal/media/uploads.go` | `uploads.py` | `UploadRegistry`、`UploadSession`、`Create`、`Append`、`Take`、`Cancel`、`CancelForVideo`、`Reset`、`Cleanup`、`CleanupOrphans`、`EnvInt`、`NewRegistryFromEnv` |
| `internal/media/cache.go` | `streaming.py` 的快取層 | `DerivedStatus`、`derivedID`、`namespaceOf`、`retry` 失敗記憶、`prune`、`pruneWorkDirs`、`RetrySeconds` |
| `internal/media/playback.go` | `streaming.py` 的 WebM 轉檔 | `PlaybackCache`、`Describe`、`Ensure`、`PlaybackTimeout`、`Prune`、`ValidateWebM`、`PlaybackProfile`／`PlaybackMimeType` |
| `internal/media/storyboard.go` | `storyboards.py` | `StoryboardCache`、`Describe`、`Ensure`、`StoryboardTimeout`、`ValidateJPEG`、`formatFloat`、10×10 拼版參數 |
| `internal/media/switch.go` | `replace_media` | `NewKey`、`Switcher.Switch`、`ErrVideoMissing` |
| `internal/media/diskfree_unix.go`／`diskfree_windows.go` | `shutil.disk_usage` | `diskFree`（build tag 分檔） |
| `internal/media/lock_unix.go`／`lock_windows.go` | 單一轉檔器鎖 | `tryLock`／`unlock` |

## 與 Python 的差異（刻意）

- **S3 不用 AWS SDK**：`storage.py` 走 `boto3`，Go 端改成手寫 SigV4（約 200 行）。
  理由是只需要四個動作（PUT／HEAD／GET／DELETE），而 SDK 會把 `aws-sdk-go-v2`
  的整棵依賴樹（含 `credentials` 檔案解析、IMDS、region 探索）帶進來，讓靜態二進位
  多出數 MB 且多出網路副作用。代價是自己編碼路徑：`url.PathEscape` 會保留 `+`，
  但 S3 客戶端把 `+` 當空格，因此 `encodePath` 逐位元組處理（只保留 unreserved 與
  `/`），與簽章使用的 `URL.EscapedPath()` 完全一致。`TestS3EncodePathEscapesSegments`
  固定這件事。
- **`OpenRange` 沒有 `Content-Range` 時不重送 HEAD**：Python 走 `boto3` 的
  `get_object(Range=…)` 一定回 `Content-Range`；手寫版本要能處理不回的伺服器。
  200 的 `Content-Length` 就是物件大小，於是直接用 `io.CopyN(io.Discard, …)` 跳過
  `start`，避免多一次往返，也避免先 `Body.Close()` 再回傳已關閉的 reader。
- **DELETE 的 404 視為成功**：`Delete` 是冪等操作，`storage.py` 在 `NoSuchKey` 時
  吞掉錯誤；Go 版把 404 當正常回應處理，`TestS3DeleteIsIdempotent` 連刪兩次。
- **`ContentTypeFor` 用固定表**：Go 的 `mime.TypeByExtension` 讀主機 `/etc/mime.types`，
  macOS 與 Linux 結果不同（本機 `.ass → audio/aac`、`.m4a → audio/mp4a-latm`）。
  照 Python 的 `mimetypes` 結果釘成 41 項表，`TestContentTypeMatchesPython` 守門。
- **`diskFree` 有可注入的 seam**：`diskFreeFn` 讓 `TestUploadRulesMatchPython` 能餵
  固定磁碟餘量，不必真的塞滿磁碟；正式路徑仍是 `syscall.Statfs`。
- **上傳 id 長度**：Python 是 `secrets.token_urlsafe(24)`（24 bytes → 32 字元），
  Go 原本 18 bytes 雖然落在 `[A-Za-z0-9_-]{16,64}` 內，但為避免前端長度假設分歧，
  改成 24 bytes。
- **`Switcher.Switch` 只把 `ErrNotFound` 視為影片不存在**：Python 的
  `replace_media` 對「這支影片第一次上傳」回傳 `(video, None)`；把
  `previousKey == nil` 當成失敗會讓首次切換直接 404。`TestSwitchPointsRecordAtNewObject`
  固定首次切換成功、`TestSwitchMissingVideoDiscardsUpload` 固定在真的找不到影片時
  刪掉暫存檔。
- **`ServeObject` 的錯誤寫入器可注入**：`ServeOptions.ErrorWriter` 讓 web 層
  （PR-11）決定 403／404 的外觀；預設仍寫純文字。

## 黃金樣本

`internal/media/testdata/media.json`（19,204 bytes）由 `scripts/export_media.py` 產生，
分成六個區段：

| 區段 | 內容 | 對應測試 |
| --- | --- | --- |
| `constants` | 播放／分鏡／上傳的常數（profile、MIME、快取上限、TTL、chunk 大小、並行數） | `TestConstantsMatchPython` |
| `content_types` | 40 個副檔名 → MIME | `TestContentTypesMatchPython` |
| `derived` | 播放與分鏡 × local／s3 × 3 組 key／revision 的衍生 id | `TestDerivedIDsMatchPython` |
| `ranges` | 17 種 `Range` × `media`／`download` ＋ HEAD ＋ unknown video 的 status／headers／body | `TestRangeResponsesMatchPython` |
| `upload_ids` | 9 組 id 驗證（長度、字元、上下界） | `TestUploadIDsMatchPython` |
| `uploads` | 6 個上傳場景（empty、first、replace、owner_cap、global_cap、total_bytes） | `TestUploadRulesMatchPython` |

`scripts/export_media.py` 凍結三件事，否則 `--check` 永遠不會通過：`uploads.time.time`
（固定 `NOW`）、`shutil.disk_usage`（固定磁碟餘量）與 `tests.test_sharing.seed_video()`
產生的隨機 UUID。UUID 的處理是**送請求時用真實 id，寫進 JSON 前才正規化成
`video-1`**——反過來先正規化再送請求會讓伺服器查不到影片而全部變成 404。
`ranges` 的重播器直接重用 `tests.test_streaming.PlaybackRouteTests` 起真的 loopback
伺服器，因此涵蓋了路由層的 header 組裝，不只是純函式。

## 測試佈局

`internal/media` 共 69 個測試（含子測試 141 個）：

| 檔案 | 覆蓋 |
| --- | --- |
| `storage_test.go` | 本機儲存的存檔／搬移／刪除冪等／路徑逃脫、`ContentTypeFor`、`BuildStorage` 選擇 |
| `range_test.go` | `ParseRange` 邊界、`ServeObject` 的 200／206／416／403／404、撤銷中途停止、自訂錯誤寫入器 |
| `s3_test.go` | `httptest` 假 S3（path-style）：簽章標頭、來源檔處置、HEAD 大小、Range 傳遞、404 冪等、路徑編碼、session token |
| `uploads_test.go` | 建立／續傳／截斷後續傳／錯誤 chunk／配額／過期／取消／清理孤兒 |
| `playback_test.go` | 狀態機（idle／preparing／ready／failed／unsupported）、缺 ffmpeg、失敗記憶、Prune、逾時公式、WebM 驗證 |
| `storyboard_test.go` | 狀態機、缺 duration、JPEG 驗證、逾時下限、`formatFloat` |
| `switch_test.go` | 新鍵形狀、首次切換、換鍵並刪舊檔、缺影片、不同 owner、缺來源檔（真實 SQLCipher 資料庫） |
| `golden_test.go` | 上述六個黃金樣本區段 |

## 驗收對照

| 計畫要求 | 實作 | 證明 |
| --- | --- | --- |
| Local／S3 Media Storage | `LocalStorage`、`S3Storage` | `TestLocalStorage*`、十個 `TestS3*` |
| Range Request（206／416／非法值） | `ParseRange`、`ServeObject` | `TestRangeResponsesMatchPython`、`TestServeObjectUnsatisfiable` |
| 影片播放授權 | `ServeOptions.Allowed`＋`RecheckInterval` | `TestServeObjectForbidden`、`TestServeObjectStopsWhenAuthorizationIsRevokedMidStream` |
| WebM 快取 | `PlaybackCache` | `TestPlaybackEnsureProducesArtifact`、`TestPlaybackPruneDropsOldArtifacts` |
| Storyboard 縮圖 | `StoryboardCache` | `TestStoryboardDescribeStates`、`TestValidateJPEG` |
| 字幕與媒體檔案輸出 | `ServeObject` 的 `Content-Disposition`＋`ContentTypeFor` | `download` 系列的 range 樣本、`TestContentTypesMatchPython` |
| FFmpeg 執行數量與資源限制 | `PlaybackMaxPending`、`PlaybackTimeout`、`StoryboardTimeout`、`prune` | `TestPlaybackTimeoutScalesWithDuration`、`TestStoryboardTimeoutFloor`、`TestPlaybackPruneDropsOldArtifacts` |
| 取消、Timeout 與暫存清理 | context 取消、`Cleanup`、`CleanupOrphans`、`pruneWorkDirs` | `TestUploadCancelAndCancelForVideo`、`TestCleanupOrphansRemovesLeftoverTempFiles`、`TestUploadResetRemovesTempFiles` |

## 執行方式

```bash
PATH=/opt/homebrew/bin:$PATH go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/media/
.venv/bin/python scripts/export_media.py            # 重新產生黃金樣本
.venv/bin/python scripts/export_media.py --check    # 只檢查是否過期
PATH=/opt/homebrew/bin:$PATH .venv/bin/python -m unittest tests.test_go_media
```

`tests/test_go_media.py` 同時守住「fixture 與 Python 同步」與「Go 測試真的跑起來」兩件事：
沒有 Go 工具鏈時它回報 skip，而不是假裝通過。

## 尚未涵蓋

- **HTTP 路由**：`/media/<id>`、`/api/videos/<id>/download`、`/api/videos/<id>/playback`、
  `/api/videos/<id>/storyboard`、上傳端點都隨 PR-11 接上；PR-09 只提供 handler 需要的
  函式與 header 契約。
- **上傳路由**：`/api/uploads/*` 的 HTTP 端點還沒接線（上傳屬於觀看者介面，不在 PR-11d
  的管理後台範圍）。`UploadRegistry` 已由 `NewRegistryFromEnv` 建立並掛進排程，路由接上
  後直接共用同一個註冊表即可。
- **真實 S3**：`s3_test.go` 用 `httptest` 假伺服器驗證請求形狀，不對真實 bucket 發送。
  真實環境的驗證留給部署後的冒煙測試。
- **真實瀏覽器播放**：`TestRangeResponsesMatchPython` 涵蓋瀏覽器實際會送的 header 組合
  （Safari 的 `bytes=0-1` 探測、Chrome 的大範圍請求），但「快轉／重新整理／長時間觀看」
  屬於 PR-11 接上路由後的人工驗收。
- **字幕操作**：`subtitles.apply_operations`（319 行）留給 PR-10。

### 已排程的上傳清理

`uploads.cleanup()` 的兩半都已接上，不再是缺口：`CleanupOrphans` 在 `cmd/vidora` 啟動時
呼叫（等同 `server.py` 的 `uploads.cleanup_orphans(store.DATA_DIR)`）；`UploadRegistry` 由
`NewRegistryFromEnv` 依 `VIDORA_UPLOAD_CHUNK_BYTES`／`VIDORA_UPLOAD_SESSION_TTL_SECONDS`
建立（等同 `uploads.configured_chunk_size`／`configured_ttl`），並掛進 60 秒排程的
`MaintenanceSteps.Uploads`（等同 `admin.start_maintenance` 的 `uploads.cleanup()`）。
