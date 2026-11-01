# PR-10c：影片匯入與 SSRF 防護

本文件是 PR-10c 的決策紀錄與實測結果。契約來源是 `vidora/downloader.py`（487 行）與
`tests/test_downloader.py`（638 行）；Go 只重寫實作，不改語意。`yt-dlp` 仍是外部程序，
`internal/downloader` 只負責網址政策、組裝參數與解析結果。

## 結論

- **SSRF 防護沒有被簡化**：Python 版把 `yt-dlp` 的 request handler 換成自己的
  `_ValidatingRedirectHandler`／`_GuardedUrllibRH`／`_GuardedRequestsHTTPAdapter`，
  讓重新導向、manifest、fragment 全部經過同一道檢查。Go 無法子類化別人的程式，
  因此改以**本機正向代理**包住子行程：`yt-dlp` 只被允許連到 `--proxy http://127.0.0.1:<port>`，
  代理對每個請求（含 `CONNECT`、重新導向後的新請求、HLS／DASH 的每一段）重跑
  `Guard.Validate`，並在 socket 連上後再檢查一次 peer 位址。兩者等價，且都不需要改寫
  `yt-dlp` 的解碼與格式選擇邏輯。
- **位址政策逐位元對齊 CPython 3.12 的 `ipaddress`**：`addresses` fixture 由 CPython 的
  `_private_networks`／`_reserved_networks`／`_private_networks_exceptions` 等表掃出邊界與
  鄰居，共 292 個位址；`TestIsPublicAddressGolden` 逐筆比對。
- **重新解析與重新導向都會被擋**：`Guard.NewClient` 的 `DialContext` 在連線建立後讀
  `RemoteAddr`，所以「驗證時解析到公網、請求時解析到內網」的 DNS rebinding 無效；
  `CheckRedirect` 對每一跳重跑 `Validate`。`TestProxyHandsRedirectsBack` 與
  `TestProxyBlocksLoopbackTarget` 證明被封鎖的目標連一次連線都沒收到。
- **訊息與 Python 完全一致**：`blocked_message`、`size_limit_message`、
  `duration_limit_message` 以及 5 條播放清單拒絕理由都由 `constants` fixture 釘住。
- **上限在兩個時間點都套用**：先以 `--dump-single-json --skip-download` 取 metadata 套
  `LimitFilter`（下載前就拒絕），再以 `--max-filesize` 下載，最後再檢查磁碟上的實際大小與
  片長，因此「manifest 低報大小」也不會寫爆磁碟。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/downloader/address.go` | `_is_public_address` | `IsPublicAddress`、`publicV4`／`publicV6`、CPython 3.12 的 private／reserved／shared 表與例外 |
| `internal/downloader/pyurl.go` | `urllib.parse` 的等價物 | `urlsplit`、`urlunsplit`、`urlparse`、`urlunparse`、`urljoin`、`hostname`／`port`／`credentials`／`queryValues`、`partition`／`rpartition`、netloc 檢查 |
| `internal/downloader/guard.go` | `_validate_public_url`、`_follow_public_url`、`_Guarded*` | `Guard`（`Resolve`／`Public` 注入點）、`Validate`、`LocationTarget`、`Follow`／`FollowWith`、`NewClient`、`guardedDial`、`IsBlocked`、訊息常數與錯誤型別 |
| `internal/downloader/proxy.go` | `_guarded_youtube_dl` | `Proxy`、`NewProxy`、`ServeHTTP`（分派絕對 URI 與 `CONNECT`）、`forward`、`tunnel` |
| `internal/downloader/ytdlp.go` | `extract_youtube_playlist` 的呼叫面 | `Fetcher`、`ErrMissingYtDlp`、`minimalEnv`、`metadata`、`sanitizeJSON` |
| `internal/downloader/playlist.go` | `extract_youtube_playlist` | `Playlist`／`PlaylistEntry`／`SkippedEntry`、`BuildPlaylist`、拒絕理由、標題清洗、`textOf`／`intValue` |
| `internal/downloader/youtube.go` | `is_youtube_playlist_url` 等 | `youtubeVideoID`、`IsYouTubePlaylistURL`、`YouTubeSingleVideoURL`、`YouTubeThumbnailURL`、`LimitFilter` |
| `internal/downloader/download.go` | `download_video` | `Result`、`Download`、`inspect`、`fetch`、`largestVideo`、`describe` |

fixture：`internal/downloader/testdata/downloader.json`（`scripts/export_downloader.py` 產生，
7 個區段）。測試：`golden_test.go`（7 個子測試）、`guard_test.go`（11 個情境）、
`proxy_test.go`（10 個情境）、`download_test.go`（12 個情境）、
`playlist_internal_test.go`（15 個 fixture 案例 + 4 個單元測試）。

## 為什麼是正向代理，而不是「只允許 YouTube」

把 `yt-dlp` 限制成 YouTube 網域看起來更簡單，但會改變行為：`yt-dlp` 需要連
`googlevideo.com` 的 manifest／fragment、`ytimg.com` 的縮圖，以及重新導向到 CDN 的
中間跳。允許清單會把正常下載一起擋掉，於是為了讓它可用又不斷放寬，最後就是原本的漏洞。
代理則保留「任何公網位址都可以、任何內網位址都不行」這條與 Python 相同的規則。

代理刻意**不自己跟隨重新導向**（`CheckRedirect` 回 `http.ErrUseLastResponse`），
把 3xx 原樣交回 `yt-dlp`；`yt-dlp` 再發出的請求會再次經過代理，於是每一跳都被驗證。
`CONNECT`（HTTPS）只做位元組轉發，TLS 仍是端到端，因此不需要、也沒有做任何憑證攔截
（測試斷言 `proxy.go` 不含 `InsecureSkipVerify`）。

## 刻意差異

| 項目 | Python | Go | 理由 |
| --- | --- | --- | --- |
| 攔截點 | 換掉 `yt-dlp` 的 request handler | 本機正向代理 + `--proxy` | 無法子類化外部套件；代理涵蓋的請求集合相同 |
| 非 ASCII netloc | `urlsplit` 接受，之後才由 `idna` 失敗 | `urlsplit` 直接拒絕 | 只有主機名稱走 IDNA 的極端輸入才有差；`validate` fixture 已記錄 Python 的答案，Go 對這些案例一律回「影片網址格式不正確。」 |
| 網路錯誤文字 | `[Errno 111] Connection refused` | Go 的 `connect: connection refused` | 作業系統訊息不同；訊息只用於 502 的 body，使用者看到的是固定文案 |
| 例外型別 | `ValueError`／`DownloadSizeLimitError`／`DownloadDurationLimitError` | `*ValidationError`／`*BlockedError`／`*SizeLimitError`／`*DurationLimitError` | Go 沒有例外，改用 `errors.As`；`IsBlocked` 方便呼叫端分辨政策拒絕與網路失敗 |
| 上限時機 | `progress_hooks` + `match_filter` + `max_filesize` | metadata 階段 + `--max-filesize` + 下載後實際大小 | 程序外呼叫拿不到 progress hook，改用三次檢查，涵蓋面不減 |
| 非有限浮點 | `json` 直接接受 `NaN`／`Infinity` | `sanitizeJSON` 先改寫成 `null` | `encoding/json` 不接受這兩個 token；`playlist_internal_test.go` 覆蓋字串內不得誤改 |
| 播放清單 `entries` 非陣列 | `enumerate` 會逐字元處理 | 回「不是可讀取的 YouTube 播放清單。」 | 真實 `--dump-single-json` 不會出現這種形狀；逐字元跳過沒有意義 |

## 實測

- `go test -tags 'sqlite_fts5 sqlite_json1' -race ./internal/downloader/` 全綠
  （golden 7 子測試、guard 11、proxy 10、download 12、playlist 15+4）。
- `go vet ./...` 無輸出；`gofmt -l internal cmd` 無輸出。
- `scripts/export_downloader.py --check` 通過。
- `tests/test_go_downloader.py` 32 tests 全綠（含 fixture 可重現、區段齊全、代理契約）。

## 尚未接上的部分

`internal/downloader` 目前沒有 HTTP handler：`POST /api/import/url` 與播放清單預覽的
路由屬 PR-11 的接線工作。`Fetcher.Guard` 在正式路徑留空即使用 `NewGuard()`；
`Guard.Public` 欄位只是測試注入點，正式呼叫端不應設定它。
