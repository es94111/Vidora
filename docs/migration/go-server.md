# Go Server 骨架（PR-02）

本文件記錄 PR-02 的實作範圍、與 `vidora/server.py` 的可觀察差異，以及重現方式。
路由的完整清單以 `docs/migration/routes.md` 的凍結基準為準；本文件只描述 **Go 版目前實際擁有的路由**。

## 1. 範圍

PR-02 只建立「可以啟動、可以接受 HTTP、可以正常關閉、且碰不到正式資料」的骨架。
業務 API 不在本 PR 內，未移植的路徑一律回傳與 Python 相同的 JSON 錯誤封包，不會回 200 或空回應。

| 目錄 | 用途 |
| --- | --- |
| `cmd/vidora/main.go` | 啟動、旗標、資料庫開關、優雅關閉 |
| `internal/config/` | 旗標與環境變數解析、驗證 |
| `internal/web/` | Router、JSON 回應、錯誤封包、日誌、panic 復原、靜態檔案 |
| `internal/db/` | PR-01 的 SQLCipher 連線層（本 PR 直接重用） |

計畫書建議的 `internal/http/` 改為 `internal/web/`，原因見附錄 E 的 D-13：套件名稱若叫 `http`，
每個檔案都必須 alias `net/http`，只會增加誤讀風險。

## 2. 目前路由

| 方法 | 路徑 | Go 行為 | Python 對照 |
| --- | --- | --- | --- |
| GET / HEAD | `/healthz` | `200 {"status":"ok"}` | 完全相同 |
| GET / HEAD | `/api/app-version` | `200 {"version","build_commit","revision"}` | 完全相同；`revision` 由靜態資產計算 |
| GET / HEAD | `/` | `home.html` | 完全相同 |
| GET / HEAD | `/workspace`、`/workspace/` | `index.html`（注入版號） | 相同，但尚未做登入轉址 |
| GET / HEAD | `/history`、`/history/` | `history.html` | 相同，但尚未做登入轉址 |
| GET / HEAD | `/login`、`/login/` | `login.html` | 相同，但尚未做已登入轉址 |
| GET / HEAD | `/admin`、`/admin/` | `admin.html` | 相同 |
| GET / HEAD | `/static/*` | 靜態檔案，含路徑逃逸防護 | 相同 |
| 其他 | 任意 | `404 {"error":"找不到這個路徑。"}` | 相同 |
| 非 GET | 已註冊路徑 | `405 {"error":"不支援的 HTTP 方法。"}` + `Allow: GET, HEAD` | 相同 |

靜態檔案的回應規則

- HTML 使用 `Cache-Control: no-store`。Vite manifest 內帶內容雜湊的公開 `/static/vue/assets/` 產物使用 `public, max-age=31536000, immutable`，其他靜態資產使用 `no-cache`。建置以新的內容雜湊網址更新資產，兩類靜態資產都支援 ETag 重新驗證。
- `text/*`、`application/javascript`、`application/json` 加上 `; charset=utf-8`。
- `index.html` 的 `__VIDORA_VERSION__`、所有 HTML 的 `__VIDORA_APP_REVISION__` 於回應時置換。
- `revision` = `sha256(version + NUL + commit + 每個靜態 html/js/css 的 name + NUL + bytes)`，
  檔案依名稱排序、只取靜態根目錄第一層，與 Python `updates.client_build()` 逐位元組相同。
- 路徑必須留在靜態根目錄內；`..`、編碼過的 `%2e%2e`、指向根目錄外的符號連結一律 404。

## 3. 設定

| 設定 | 旗標 | 環境變數 | 預設 | 說明 |
| --- | --- | --- | --- | --- |
| 監聽位址 | `-listen` | `VIDORA_HOST`、`VIDORA_PORT` | `127.0.0.1:8000` | 旗標優先；`port=0` 由核心挑選 |
| 靜態目錄 | `-static` | — | `static` | 必須存在且為目錄 |
| 資料目錄 | `-data-dir` | `VIDORA_DATA_DIR` | **空（不開資料庫）** | 顯式設定才會開啟資料庫 |
| 資料庫金鑰 | — | `VIDORA_DATABASE_KEY` | 無 | 64 個十六進位字元；只從環境讀取 |
| 版本 | — | `VIDORA_VERSION` | `1.45.0` | 注入 `index.html` 與 `/api/app-version` |
| 建置提交 | — | `VIDORA_BUILD_COMMIT` | 空 | 取前 40 字元，併入 `revision` |
| 修訂版覆寫 | — | `VIDORA_REVISION` | 空 | 未設定時由靜態資產計算（同 `updates.client_build()`） |
| 關閉逾時 | — | — | 10 秒 | `http.Server.Shutdown` 上限 |

### 為什麼資料目錄預設是空的

PR-02 的驗收條件是「無權存取正式資料」。Python 版的 `VIDORA_DATA_DIR` 預設為 `./data`，
在本機執行時會直接指向正式資料庫。Go 版因此在**沒有顯式設定**時完全不建立、
不開啟、也不探測任何資料庫；只有同時提供資料目錄與金鑰才會開啟，且啟動時先執行
`db.Verify`（`cipher_version`、`quick_check`、`cipher_integrity_check`）。

- 只給金鑰、沒給目錄 → 啟動失敗（避免「以為有加密」的誤會）。
- 只給目錄、沒給金鑰 → 啟動失敗。
- 金鑰錯誤或檔案損壞 → 啟動失敗，訊息固定為去識別化字串，不含金鑰。

## 4. 日誌與錯誤

- 請求日誌只記錄 method、path、status、bytes、duration。
  **不記錄 query string**，因為分享連結的權杖就放在 query string。
- 未預期錯誤回傳 `500`、固定中文訊息與 16 位十六進位 `error_id`；完整 panic 與堆疊只寫入伺服器日誌。
- 已經開始寫入回應後才發生的 panic 不會再補一個 JSON 封包，只記錄日誌，避免破壞已送出的位元組。

## 5. 本 PR 刻意不做的事

| 項目 | 原因 | 接手 PR |
| --- | --- | --- |
| 業務 API（`/api/*`、`/media/*`） | 需要資料模型與查詢層 | PR-06 起 |
| 登入轉址與 Cookie 驗證 | 需要認證模組 | PR-07 |
| 分享連結與觀看授權 | 需要分享模組 | PR-08 |
| Range 請求與媒體串流 | 需要儲存層 | PR-09 |
| Docker 與 CI job | 依賴前端建置產物 | PR-12 |

`/workspace`、`/history`、`/login` 目前直接回傳 HTML，不做登入判斷。這是骨架階段的
明確取捨：在 PR-07 補上認證前，**不得**把 Go 版接到公開網路。

## 6. 驗證

```bash
export PATH=/opt/homebrew/bin:$PATH

# Go 單元測試（需 build tags，否則 FTS5 測試會失敗）
go test -tags 'sqlite_fts5 sqlite_json1' ./...

# 跨語言整合測試：真的啟動伺服器、打 HTTP、送 SIGTERM
.venv/bin/python -m unittest tests.test_go_server -v

# 建置與手動 smoke test
go build -tags 'sqlite_fts5 sqlite_json1' -o /tmp/vidora ./cmd/vidora
/tmp/vidora -listen 127.0.0.1:0 -static static
```

| 項目 | 結果 |
| --- | --- |
| `go test ./internal/config ./internal/web` | 23 個測試項目（含子測試），OK |
| `tests/test_go_server.py` | 14 個測試，OK |
| 啟動到可連線（5 次中位數） | 6.4 ms（首次 154 ms，含頁面快取暖機） |
| 二進位大小 | 13 MB（含 SQLCipher 與 FTS5） |
| 關閉 | SIGTERM 後回傳碼 0，日誌出現「vidora backend 已關閉」 |
| 資料庫未設定時 | 日誌出現「骨架模式」，全程未建立任何檔案 |

> 為什麼重要：骨架的價值在於「後面每個 PR 都往同一個殼裡加東西」。
> 這裡先把錯誤封包、日誌、關閉流程與資料庫開關定下來，PR-06 之後就不必回頭改主幹。

## 7. 已知落差

1. **靜態路徑正規化較嚴格**：Python 會解析 `/static/sub/../app.js` 並回傳檔案；
   Go 版在進入 router 前就判定非正規路徑並回 404。安全性等價，且不影響現有頁面。
2. **尚未支援 Range**：Python 的靜態檔案同樣沒有 Range，兩邊一致；媒體串流在 PR-09 另外設計。
3. **沒有 `HEAD` 專屬處理**：直接沿用 GET handler，由 `net/http` 丟棄 body；Python 的
   `do_HEAD` 也是呼叫 `do_GET`，行為一致。
4. **`/static/index.html` 尚未轉址**：Python 在啟用認證時會導向 `/workspace` 或 `/login`，
   這個行為屬於 PR-07。
