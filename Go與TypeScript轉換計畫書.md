# Vidora Python → Go、JavaScript → TypeScript 漸進式轉換計畫書

**文件類型：** 技術遷移計畫／開發規格／安全驗收標準  
**目標儲存庫：** https://github.com/es94111/Vidora  
**盤點基準：** `main` commit `53d61b50886ac9fefc191ee7bade169bef24651d`（v1.42.1）  
**文件日期：** 2026-11-01  
**實施狀態：** PR-00～PR-12 已由 PR #127 合併並發佈為 `v1.45.0`（多架構映像與 GitHub Release）。PR-13 由 PR #128 合併並發佈為 `v1.46.0`：`Dockerfile` 收斂為單一 Go 映像（`go.Dockerfile` 刪除）、`VERSION`／`internal/version` 單一版本來源、`cmd/vidora-mcp` 改寫為 Go、前端測試改由 Node harness 驅動、CI 全面改為 Go 與 Node，`vidora/`、`run.py`、`requirements*.txt`、`tests/*.py` 與 `scripts/*.py` 已移除；`encrypt_storage.py` 移植為 `internal/db/convert.go` 與 `vidora-archive encrypt-storage`，`restore` 由 `vidora-archive restore` 接手，Gemini Live API 串流轉錄補上 `internal/ai/live.go`（`github.com/coder/websocket`），切換程序見 `docs/migration/cutover.md` 與 `scripts/cutover-check.sh`。全部變更已通過 CI 並合併（PR #127、PR #128）；回退方式與舊資料庫升級路徑（Schema 低於 v43 者先以 `es94111/vidora:v1.45.0` 啟動一次升到 v43）見 `docs/migration/cutover.md`。

**文件版本：** v1.6（同步 PR #127／#128 合併與 `v1.45.0`／`v1.46.0` 發佈狀態，附錄 D 全列改為「已合併」，清理過期敘述與已移除工具的引用）

### 文件版本紀錄

| 版本 | 日期 | 變更內容 |
| --- | --- | --- |
| v1.0 | 2026-11-01 | 初稿：目標、策略、PR-00～PR-13、測試與安全標準 |
| v1.1 | 2026-11-01 | 新增 §3.5、附錄 A（實測盤點）、附錄 B（風險登錄）、附錄 C（里程碑）、附錄 D（PR 追蹤）、附錄 E（決策紀錄）、附錄 F（未決問題）、附錄 G（文件驗證方式），並回填 PR-00、PR-01、PR-12 與 §8.1 |
| v1.2 | 2026-11-01 | 同步目前實施狀態：PR-00～PR-11c 完成、PR-11d 主要管理路由接線、PR-12～PR-13 未開始；補上驗證結果與 PR-11d 待辦 |
| v1.3 | 2026-11-01 | 補記應用程式 API 與 `/s/` 公開分享介面移植（`19fe53d`），以及 PR-12 的 `go.Dockerfile`、CI 的 Go／前端工作、Go 映像發佈標籤與雙映像 Trivy 掃描 |
| v1.4 | 2026-11-02 | 補記 PR-10 背景工作管線、上傳與網址／播放清單匯入移植（`f212581`、`d684f35`）；記錄 184 條 API 路由全數由 Go 分派與各層新增的 Go 單元測試 |
| v1.5 | 2026-11-02 | 同步 PR #127／`v1.45.0` 的合併狀態；補記 PR-13 完成內容（單一 Go 映像、`VERSION`、Go MCP 伺服器、Node 前端 harness、Python 移除、`encrypt-storage` 與 Live API 串流轉錄）與實際相依選用 |
| v1.6 | 2026-11-02 | 同步 PR #128／`v1.46.0` 的合併與發佈狀態，附錄 D 全列改為「已合併」；補記舊資料庫升級路徑（先以 `v1.45.0` 啟動一次，Go 映像拒絕就地升級舊資料庫）與 `routes.md` 凍結基準說明；修正 Docker 映像內容（建置含 `vidora-archive`、`vidora-mcp` 共五個執行檔）與 healthcheck 敘述（仍為 Deno 對 `/healthz` 的探針） |
| v1.7 | 2026-11-03 | JavaScript→TypeScript 強型別化收官：`frontend/src`、`tests/frontend`、`scripts/ci` 約 2,300 處明示 `any` 全數以真實型別（介面、泛型、精確 DOM 型別）取代，§2.1 第 9 點達成；tsc 無 `noExplicitAny` 選項，新增 `scripts/ci/check-no-any.ts` 並以 `npm run check:no-any` 接入 CI 防止回歸。行為不變（`static/*.js` 編譯差異僅 catch 綁定與等價括號），18 項前端 harness 與 `go test -tags 'sqlite_fts5 sqlite_json1' ./...` 全綠 |
| v1.8 | 2026-11-03 | 手寫 JavaScript 清零：`.github/workflows/docker-publish.yml`、`container-security.yml` 內嵌的 `node -e` JavaScript 改寫為 `scripts/ci/docker-config-init.ts`（Node 24 型別剝離執行，輸出與原片段逐位元組等價），移除 `tests/frontend/harness.ts` 兩處死碼（`seekBefore`、`byIdElement`）。至此倉庫無手寫 JavaScript，唯一的 JavaScript 為 `static/*.js` 編譯產物；`docs/migration/typescript.md` 同步產出物政策與守門描述（過期的 Python 測試引用移除）。驗證：雙 typecheck、`check:no-any`、`static/` 編譯同步、18 項前端 harness 全綠 |
| v1.9 | 2026-11-03 | 編譯產物移出版控：`static/*.js` 不再提交（`.gitignore` 的 `/static/*.js`），改由 `npm run build`／Docker 建置階段產生。`ci.yml` 移除「Verify committed build output is current」步驟（比對提交產物已無意義），`release.yml` 補上 `npm ci`＋`npm run build`（原本直接執行版控內產物），`tests/frontend/run-all.ts` 加入缺產物的快速失敗提示，README 與 `docs/migration/typescript.md` 同步政策。從此 git 倉庫零 `.js` 檔，JavaScript 只在建置產物與瀏覽器執行期存在。驗證：雙 typecheck、`check:no-any`、harness 以剛建置產物 18 項全綠、Go 測試不受影響（route 凍結測試只斷言 HTML 外殼） |

### 導讀

本文件有兩種讀者，閱讀路徑不同：

| 讀者 | 建議順序 |
| --- | --- |
| 決策者／審查者 | §1 目標 → §1.2 成功條件 → 附錄 B 風險 → 附錄 C 里程碑 → §14 DoD |
| 執行者（Coding Agent） | §2 最小實作原則 → §13 執行規則 → 附錄 D 找出被指派的 PR → 該 PR 章節 → §11 完成標準 |

三個不可跳過的關卡：**附錄 A.10 的盤點結論**、**PR-01 的 SQLCipher 相容性**、**附錄 B 中標示「嚴重」的風險**。

### 目錄

1. 專案目標
2. 最小實作原則
3. 現有系統盤點與風險分類（含 §3.5 盤點數據）
4. 遷移策略
5. 分批開發計畫（PR-00 ～ PR-13）
6. 自動化測試策略
7. 安全性驗收標準
8. CI/CD 設計
9. 版本與資料庫 Migration 策略
10. 正式部署與回滾驗證
11. 各階段完成標準
12. 最終移除舊程式碼的標準
13. 給 Coding Agent 的執行規則
14. 最終驗收定義（Definition of Done）

附錄

- 附錄 A：現況實測盤點（基準 `53d61b5`）
- 附錄 B：風險登錄表
- 附錄 C：里程碑與相對時程
- 附錄 D：PR 追蹤表
- 附錄 E：決策紀錄
- 附錄 F：未決問題
- 附錄 G：本文件的驗證方式

---

## 1. 專案目標

### 1.1 最終技術架構

將 Vidora 轉換為：

| 組件 | 目標技術 | 目標 |
| --- | --- | --- |
| HTTP Server / API | Go | 完全取代 Python 核心應用 |
| 商業邏輯 | Go | 保留完整既有行為 |
| 身分驗證與權限 | Go | 不降低安全性 |
| 背景工作 | Go | 保留佇列、Lease、Checkpoint、重試及取消 |
| 網頁原始碼 | TypeScript | 逐步取代原有 JavaScript |
| 瀏覽器執行碼 | JavaScript | 由 TypeScript 編譯產生 |
| 資料庫 | SQLite / SQLCipher 4 | 保留資料與加密能力 |
| 多媒體工具 | FFmpeg / ffprobe | 保留 |
| 影片儲存 | Local / S3 相容 | 保留 |
| 部署 | Docker Compose | 保留 |
| CI/CD | GitHub Actions | 更新並沿用 |

這次是語言遷移，不是產品功能重新開發。不得在沒有獨立需求與測試的情況下，更動 API 的業務語意、權限政策或使用者操作流程。

### 1.2 強制成功條件

- 現有功能在新架構下全部可用。
- 既有 SQLCipher 4 資料庫可直接開啟，不需清除或重新匯入資料。
- 不產生任何明文資料庫、中繼檔案或解密備份。
- 不破壞既有使用者 Session、分享連結或觀看授權。
- 不遺失影片、字幕、逐字稿、使用進度、設定、背景工作與歷史紀錄。
- 正式環境任何時刻只有受控的資料庫寫入者，禁止不安全的雙寫。
- 每批修改均可獨立測試、Code Review 與回退。
- 最終核心應用不再依賴 Python 執行。
- 不新增使用者可見的到期提示、紀錄揭露等已禁止的介面文案。

### 1.3 不在本次範圍的工作

不得順便重做 UI、引入 React/Vue、改用 PostgreSQL、重設資料表、修改 AI Provider 預設策略、改變觀看次數定義，或將程式拆成大型微服務架構。

重大新功能應另外建立 Issue，不與語言轉換混在同一個 PR。

---

## 2. 最小實作原則

本計畫採用 **Minimum Correct Implementation**：使用能完整符合需求與安全標準的最少程式碼。

### 2.1 必須遵守

1. 優先使用 Go 標準函式庫，例如 `net/http`、`database/sql`、`encoding/json`、`context`、`crypto`、`os/exec`、`testing`。
2. TypeScript 先使用 `tsc`，不預設引入大型前端框架或打包生態。
3. 僅在標準函式庫不足時引入第三方依賴。
4. 相同的驗證、錯誤處理、資料轉換與權限邏輯只能有一個權威實作。
5. 每個模組只負責一組明確功能，不建立沒有實際需求的抽象層。
6. 避免 Repository → Service → Manager → Handler 等純轉發式多層包裝。
7. 不為了追求行數更少而省略輸入檢查、交易、錯誤處理、資源關閉及測試。
8. 不使用忽略錯誤的方式使 CI 通過。
9. 不使用 TypeScript `any` 或 Go `interface{}`／`any` 作為常態性逃避型別設計的方法。
10. 不引入不必要的 Redis、ORM、Message Broker 或背景服務。
11. 有使用到的套件必須使用最新版本

### 2.2 程式碼品質標準

評估順序：

**正確性與安全性 → 業務相容性 → 可讀性 → 維護成本 → 程式碼長度。**

刪除重複邏輯是優化；將必要的安全驗證壓縮成難以理解的一行程式碼，不算優化。

---

## 3. 現有系統盤點與風險分類

### 3.1 高風險模組

| 現有 Python 模組 | 原因 | 優先測試項目 |
| --- | --- | --- |
| `database.py`、`store.py`、`migrations.py` | 加密、交易、資料完整性 | SQLCipher 相容、Schema、回滾 |
| `auth.py`、`transport.py` | OAuth、Cookie、反向代理 | 登入、CSRF、Session、代理信任 |
| `sharing.py`、`share_routes.py` | 對外訪客與權限 | max_views、密碼、Google 名單、撤銷 |
| `downloader.py` | 不可信外部網址 | SSRF、DNS、Redirect、大小限制 |
| `backups.py`、`restore.py` | 永久資料保護 | 加密備份、離線還原、失敗復原 |
| `jobs.py` | 非同步工作與競態 | Lease、取消、重試、Checkpoint |
| `server.py` | 整體路由與 HTTP 行為 | API 合約、權限、回應格式 |
| `docker_updater.py` | 高權限 Docker 操作 | 更新授權、容器權限、復原 |

### 3.2 中風險模組

影片、資料夾管理、字幕與版本、AI Provider、轉錄、章節、搜尋、進度、觀看活動、S3、FFmpeg 轉檔、縮圖與快取。

### 3.3 前端高風險檔案

`app.js`、`admin.js`、`share.js`、`share-manager.js`、`captions.js`。

這些檔案較大且互相依賴，最後才轉換，不得作為 TypeScript 第一批試驗對象。

### 3.4 額外依賴例外

現有 `yt-dlp` 本身是 Python 工具，且 Vidora 的下載器會整合其內部網路請求保護；目前 Docker 也包含 Deno。

因此「Vidora 自有程式碼不再使用 Python」與「最終映像檔完全沒有 Python Runtime」必須分開驗收。

本計畫預設：

- Vidora 自有後端改成 Go。
- `yt-dlp` 等外部工具在相容性驗證前不得刪除。
- 將最後移除 Python Runtime 設為獨立驗收關卡。
- 若無法安全取代 `yt-dlp`，不得假稱已完全去除 Python 依賴，也不得犧牲網址匯入安全性來達成語言純度。

### 3.5 盤點數據與證據

上述分類是質性判斷；規模與現況的實測數字、量測方法與可重現指令列於**附錄 A**，作為 PR-00 的輸入與後續進度比對基準。摘要：

| 面向 | 實測值 |
| --- | --- |
| 後端 | 54 個 Python 模組，30,577 行 |
| 前端 | 15 個 JavaScript 檔，14,237 行；另有 7 個 HTML、10 個 CSS |
| 測試 | 87 個 Python 測試檔，31,172 行，2,045 個 `def test_*`；14 個 Node harness |
| 資料庫 | Schema v43，67 張表，59 個索引，589 個欄位 |
| HTTP | 80 個 `/api` 路徑、8 個分享路徑、3 個認證路徑，全部由手寫 `if` 分派 |
| 建置 | `python:3.12-slim` + Deno + FFmpeg；CI 全在 self-hosted macOS ARM64 |

盤點同時改變了四項計畫細節，已在 **附錄 A.10** 列出並回填到 PR-01、PR-12 與 CI 章節。

---

## 4. 遷移策略

### 4.1 採用分批實作、分階段切換

**正式環境在 Go 完整接手前，持續使用 Python 後端。**

允許開發測試環境同時存在兩種實作，但不得讓未經驗證的 Go 和 Python 同時修改正式 SQLCipher 資料庫。

分批方式：

- 每批只轉換一組功能。
- 已完成的新模組透過測試及隔離環境驗證。
- 使用既有 Python 實作產生相容性測試基準。
- 所有高風險功能通過後，進行受控的後端切換。
- 前端 TypeScript 可以先於 Go 後端獨立上線，因為瀏覽器仍執行編譯後的 JavaScript。

### 4.2 三種環境

| 環境 | Python | Go | 資料庫 |
| --- | --- | --- | --- |
| 正式環境（切換前） | 正式服務 | 不處理正式流量 | 正式加密 DB |
| 整合測試 | 參考實作 | 新實作 | 各自獨立的相同測試資料 |
| 正式環境（切換後） | 停用 | 正式服務 | 經驗證的正式加密 DB |

差異比對只在測試資料上執行。不得將正式 OAuth Token、AI 金鑰、使用者個資或原始影片上傳到測試報告。

### 4.3 禁止事項

禁止同時執行 Python 與 Go 的 Migration Runner；禁止新舊工作佇列共同領取同一正式 Job；禁止測試程序直接寫入正式資料庫。

備份和還原的互斥鎖也不能因為語言不同就失去作用。

---

## 5. 分批開發計畫

### PR-00：建立遷移基準與功能契約

**工作內容**

- 記錄現有 commit、資料庫版本、API 路由、HTTP 方法與回應格式。
- 建立完整功能清單及業務規則清單。
- 將既有 Python 單元測試與 Node 測試設為基準。
- 建立隔離的測試資料庫與固定資料集。
- 補足缺少的安全及行為測試。
- 記錄原版效能數據，作為遷移後比較基準。

**輸出**

- `docs/migration/contract.md`：API 合約（每個路徑的輸入、輸出、錯誤、授權）
- `docs/migration/test-matrix.md`：功能 × 測試類型 × 驗收條件對照
- `docs/migration/routes.md`：現有 80 個 `/api`、8 個分享、3 個認證路徑（原始估計；AST 實測數字見附錄 A.6）的完整清單與分派順序（`server.py` 為手寫 `if` 分派，沒有現成路由表可依賴；自 PR-13 起凍結為 Python 基準）
- `docs/migration/baseline.md`：測試基準結果與效能基準
- 測試 Fixtures 與固定資料集

附錄 A 的實測數字是本 PR 的起點：逐項核對後以 `docs/migration/` 內的版本取代。

**驗收**

既有測試在基準版本全部通過；每個關鍵 API 有明確的輸入、輸出、錯誤及授權規格。

不得依靠只有程式碼字串比對的測試判定真正的業務正確性。

### PR-01：SQLCipher 4 的 Go 相容性驗證

**第一個強制安全關卡。**

研究與選擇支援 SQLCipher 4 的 Go SQLite Driver。第三方 Driver 不預先指定，必須通過實際相容性測試後才能選定。

檢查：

- 支援 Go `database/sql`。
- 具備 SQLCipher 4 加解密能力。
- 能開啟既有 `sqlcipher3` 建立的資料庫。
- 支援 FTS5、JSON、Foreign Keys、WAL。
- 支援 Linux amd64 與 arm64。
- 能驗證錯誤金鑰、明文檔案與損壞資料庫。
- 能防止金鑰出現在 Logs、錯誤訊息與程序參數。
- 具有可接受的維護狀態、依賴安全性與授權條款。
- 能重現 `vidora/cipher_check.py` 既有的六項斷言（加密往返、FTS5、JSON、WAL、一般 SQLite 拒絕、錯誤金鑰拒絕）。
- 開啟既有資料庫後不得改變 `journal_mode` 或既有交易行為（現行應用程式未固定 `journal_mode`，見附錄 A.5）。

**關鍵要求**

SQLCipher 無金鑰時可具備普通 SQLite 行為，因此 Go 層必須主動要求金鑰，並執行 Fail-Closed 驗證。

測試內容：

1. 使用 Python 建立加密資料庫。
2. Go 使用相同金鑰讀取資料。
3. Go 寫入後 Python 可重新讀取。
4. Python 寫入後 Go 可重新讀取。
5. 錯誤金鑰必須失敗。
6. 明文 SQLite 必須遭拒絕。
7. FTS5／JSON／WAL 運作正常。
8. 兩個平台的 Docker 建置與啟動測試成功。
9. 以 Go 開啟既有資料庫後，`journal_mode`、`PRAGMA foreign_keys` 與交易行為維持不變。
10. Go 版 smoke test 的斷言集合與 `python -m vidora.cipher_check` 一致，兩者可在同一測試資料上互相比對。

這些測試在隔離資料庫中順序進行，不讓兩種程式同時寫入同一測試 DB。

**停止條件**

只要任何加密相容性測試失敗，就不得進入後端實際遷移。

### PR-02：建立最小 Go Server 骨架

新增 Go 模組及必要目錄，保留 Python Server。

建議結構：

```text
cmd/vidora/main.go
internal/http/
internal/db/
internal/auth/
internal/library/
internal/share/
internal/media/
internal/jobs/
internal/ai/
internal/admin/
```

只建立目前真正需要的檔案，無需事先建立空的 interface 或 service。

實作：

- HTTP Router。
- JSON Request / Response。
- 統一錯誤格式。
- 日誌。
- Context / Timeout / Shutdown。
- SQLCipher 連線。
- `/healthz`。
- 靜態檔案服務。

優先使用 `http.ServeMux`，不預設引入 Gin、Echo、Fiber。

**驗收**

Go Server 可以啟動、接受 HTTP 請求、正常關閉，且無權存取正式資料。

### PR-03：建立 TypeScript 編譯流程

新增：

```text
frontend/
package.json
package-lock.json
tsconfig.json
```

暫時不引入 React、Vue、Webpack 或 Vite。

優先使用 `tsc` 將每個 TypeScript 檔案編譯成與現有 HTML Script 標籤相容的 JavaScript。

起始策略：

- 保留現有 Script 載入順序。
- 不立即改成 ES Modules。
- 不重新設計 DOM。
- 保留既有 CSS。
- 將產出檔案放在 `static/` 供既有 Server 使用。
- 新舊 JavaScript 與 TypeScript 可以在過渡期間共存。
- 編譯失敗時禁止產生可部署的前端檔案。

編譯後的 JavaScript 是產物，不得手動編輯；未轉換的 JavaScript 仍維持原有管理方式。

### PR-04：低風險 JavaScript → TypeScript

建議依序：

`timezone.js` → `home.js` → `history.js` → `login.js` → `update-notice.js`。

每次只轉一至兩個檔案。

轉換流程：

1. 對應 `.js` 轉為 `.ts`。
2. 加入必要的型別。
3. 不重構業務邏輯。
4. 編譯為同名 JavaScript。
5. 執行既有 Node 測試。
6. 比較 DOM、事件與請求行為。
7. 確認後移除原有 JavaScript 原始碼。

**驗收**

頁面顯示、事件、路由、Cookie、API 與錯誤行為維持一致。

### PR-05：主要前端 TypeScript 遷移

建議依序：

`player-controls` → `watch-activity` → `chapters` → `captions` → `share-manager` → `share` → `admin-operations` → `admin-updates` → `admin` → `app`。

實際順序依跨檔案全域函式依賴圖調整；如果一個共享函式的修改影響多個頁面，先建立型別宣告並保留既有執行順序。

強制測試：

- 字幕與雙語顯示。
- 播放／暫停／拖曳。
- Range 與播放狀態。
- 背景輪詢及取消。
- Ask AI。
- 管理員操作。
- 分享頁與資料夾分享。
- HTML 轉義及 XSS 防護。
- 觀眾不可見的紀錄及到期提示文案限制。

**驗收**

全部前端原始程式轉成 TypeScript；現有 HTML、CSS 與主要操作流程保持相容。

### PR-06：資料庫存取、資料模型與讀取 API

將 Go SQLCipher 存取整合到必要的資料功能。

順序：

1. Read-only 資料查詢。
2. Owner Scoped 查詢。
3. 基本資料新增／更新。
4. 資料夾與影片排序。
5. 字幕與逐字稿讀取。
6. 字幕修訂與版本管理。
7. Migration Runner。

避免將 4,000 多行的 `store.py` 逐行翻譯，應依資料領域拆分成少量必要函式。

**不可更改**

- SQL 查詢的 Owner 範圍。
- 外鍵、Unique Constraint 與交易條件。
- 字幕版本及 Revision 衝突判定。
- 原有資料遷移順序。
- 已部署資料庫的 Schema 意義。

**驗收**

相同測試資料下，Go 的資料結果與 Python 基準相容；所有寫入都在必要交易內完成。

### PR-07：認證、Cookie 與權限管理

遷移：

- Google OAuth。
- 登入 Session。
- Session 撤銷與裝置管理。
- 使用者角色與 Owner 隔離。
- CSRF / Same-Origin 驗證。
- Trusted Proxy / HTTPS Policy。
- 登入與 API 限流。

**重點**

現有登入 Session 使用 HMAC-SHA256 簽章，必須在測試中確認 Go 可驗證現有合法 Cookie，並正確拒絕竄改或已撤銷的 Cookie。

不得因轉換語言而強迫所有使用者登出，除非相容性驗證失敗且另有經核准的遷移安排。

**驗收**

一般使用者、Viewer、Operator、Administrator 的所有允許及拒絕行為均與既有契約一致。

### PR-08：對外分享與觀看授權

遷移：

- 分享建立、編輯與撤銷。
- 密碼驗證。
- Google 白名單。
- `max_views`。
- `expires_at`。
- `share_views`。
- 單片與資料夾分享。
- 分享 Ask AI 與觀看紀錄。
- 觀看授權續期（若已納入基準版本）。

**必要業務規則**

- 只有新建觀看授權才增加 `view_count`。
- 已有授權不得因續期消耗額度。
- `max_views` 用完後，原有授權仍依其規則使用。
- 連結到期及撤銷立即生效。
- 密碼、白名單等安全設定變更後，舊授權依既有政策失效。
- 不超過分享連結本身的到期時間。
- Cookie 與資料庫使用一致的到期依據。
- 沒有新增觀看者可見的到期或續期提示。

**驗收**

雙請求同時開啟 `max_views = 1` 的分享，最多只能核發一次新觀看授權；各種設定變更與續期競態不得繞過權限。

### PR-09：媒體串流與儲存

遷移：

- Local Media Storage。
- S3 Media Storage。
- Range Request。
- 影片播放授權。
- WebM 快取。
- Storyboard 縮圖。
- 字幕與媒體檔案輸出。
- FFmpeg / ffprobe 執行管理。

**必須保留**

- `206 Partial Content`。
- `Content-Range`、`Accept-Ranges` 等必要 Header。
- 合法及非法 Range 的回應行為。
- 來源版本更新後的快取失效。
- 授權失敗時不洩漏檔案內容。
- FFmpeg 執行數量與資源限制。
- 取消、Timeout 與暫存清理。

FFmpeg 仍是外部程序，不重新編寫編碼器。

**驗收**

在真實瀏覽器中測試播放、快轉、重新整理、暫停、切換影片與長時間觀看。

### PR-10：背景工作、AI 與影片匯入

拆為三個 PR（依 D.2 規則）：

- **PR-10a**：Job Queue / Lease / Checkpoint、失敗重試。
- **PR-10b**：轉錄、AI Provider、摘要、字幕修正、翻譯、章節與 Ask AI。
- **PR-10c**：影片匯入預覽與下載、網址匯入的 SSRF 防護。

遷移：

- Job Queue / Lease / Checkpoint。
- 失敗重試。
- 影片轉錄。
- AI Provider HTTP 與 WebSocket。
- 摘要、字幕修正、翻譯、章節及 Ask AI。
- 影片匯入預覽與下載。
- 網址匯入的 SSRF 防護。

特別要求：

**不得把現有 `yt-dlp` 的防 SSRF 保護簡化成只檢查輸入網址。**

必須測試 DNS 解析、重新解析、Redirect、Manifests、Fragments、內網 IP、Metadata Endpoint 及不可信下載來源。

AI Provider 測試使用 Mock，不應將真實 API 金鑰或實際計費請求放入一般 CI。

**驗收**

工作重啟後不會永久卡住；Lease 過期的 Worker 不能覆寫新 Worker 結果；取消操作能停止資源消耗，且不會發布部分完成結果。

**目前進度（2026-11-02）**：PR-10a～PR-10c 已全部移植並提交（`f212581`、`d684f35`）。Go 端新增 `internal/jobs` 的種類註冊與 `runVideoJob` 的十個步驟（下載、轉錄、AI 修正、翻譯、翻譯預覽、素材、剪輯、嵌入字幕、自動章節與完成回報），並補上 `internal/ai/transcribe.go`（openai／gemini／meta 與 404 轉 gateway 的退路）、`internal/speech/ffmpeg.go`（ffprobe 片長、靜音偵測、片段抽取）。工作建立、重試／取消、同步的翻譯／轉錄／重取／嵌入字幕／朗讀／字幕／打包／匯出下載，以及可續傳與一次性上傳、網址與播放清單匯入（含預覽、確認、取消）都已接線。播放清單預覽保存於 `playlist_import_previews`，`ConsumePlaylistImportPreview` 在同一個交易內檢查資料夾並匯入影片。

測試：`internal/store/playlist_test.go`（8 個）、`internal/web/import_url_test.go`（8 個）、`internal/web/uploads_test.go`（8 個）新增並全數通過；其中上傳測試以 ffmpeg 產生 1 秒影片，走完「建立、分段續傳、完成、媒體資產寫入」的完整流程。測試過程中修正三個與 Python 契約不符的實際缺陷：續傳衝突原本回 `received` 而非 `offset`，前端無法據以續傳；缺少或負數的區塊位移原本回 409，Python 是 400；取消上傳原本沿用續傳的錯誤文案。

**驗收狀態**：`go build ./...`、`go vet -tags 'sqlite_fts5 sqlite_json1' ./...`、`gofmt -l internal cmd` 全綠，`go test -tags 'sqlite_fts5 sqlite_json1' ./...` 全數通過。工作重啟後不卡住、Lease 過期不覆寫、取消不發布部分結果已由既有的 `internal/jobs` 與 `internal/store` 測試涵蓋；PR-10 已隨 PR #127 合併並發佈為 `v1.45.0`。

### PR-11：管理後台、備份、還原與更新器

拆為四個 PR（依 D.2 規則）：

- **PR-11a**：加密備份封存、驗證、還原與中斷復原（`backups`／`restore`／`archive_crypto`）。
- **PR-11b**：使用量、成本、定價、品質、告警、活動與登入紀錄。
- **PR-11c**：管理後台、MCP 錯誤查詢工具與 Docker Updater。
- **PR-11d**：管理 API 的 HTTP 路由接線與管理員 UI。

**目前狀態（2026-11-02 更新）**

PR-11a～PR-11c 已完成並提交。PR-11d 已接線使用者、服務、金鑰、紀錄與 CSV 匯出、
登入限流與 API 限流、會員政策、成本、預算、價格目錄、品質、告警、更新器，以及
`/api/app-version`；管理 API 沿用 `vidora/admin_routes.py` 的狀態碼、錯誤訊息、
`application/json` 要求（含 DELETE）與 `access.EndpointCapability` 權限映射。
驗證結果：`go test -tags 'sqlite_fts5 sqlite_json1' ./...`、`go vet ./...`、`gofmt -l internal cmd` 全綠，Python 全套
2,273 tests OK。尚未接線的是 `web-search` 設定、備份全系列、觀看活動與匯出、工作
重試／取消、使用者分享撤銷、`test-transcription` 上傳，以及 `start_maintenance`、
`uploads.cleanup()`、`pricing_catalog.tick()` 的背景排程；這些完成前 PR-11 仍為
「進行中」，不得標示為已驗收。

上表的缺口已於後續提交補上（`f212581`、`d684f35`）：工作重試／取消與備份系列路由都在
`docs/migration/routes.md` 的 184 條清單內並由 Go 分派，`cmd/vidora/main.go` 也已啟動
`adminService.StartMaintenance`、`pricingService.Tick` 與 `uploads.Cleanup()` 的排程。
PR-11 已通過 CI 驗收並合併（PR-11d 由 PR #125 先行合併，其餘由 PR #127），發佈為 `v1.45.0`。

遷移：

- Administrator API。
- 使用量、成本、帳號權限與稽核。
- 加密備份及還原。
- Docker Updater。
- 版本檢查、更新與復原。
- 本地 MCP 錯誤查詢工具（如仍需保留）。

**最重要的驗收**

現有 `.vdb` 備份可以由 Go 還原，Go 產生的新備份也必須在契約要求下維持相容性。

不可因為換語言就改變加密封裝格式而未提供安全的相容處理。

Docker Updater 必須繼續隔離高權限容器操作，不允許一般 Web Request 直接存取 Docker Socket。

**驗收**

在隔離環境完整執行備份、驗證、還原、更新失敗復原。

### PR-12：Go Docker 建置與 CI/CD

使用 Multi-stage Docker Build：

- Build 階段編譯 Go。
- Build 階段編譯 TypeScript。
- Runtime 保留 Go 執行檔、必要 Native Libraries、前端產物與 FFmpeg。
- 非 Root 執行。
- 保留 `/data` 掛載與現有埠號。
- 支援 linux/amd64、linux/arm64。

若 SQLCipher Driver 使用 CGO，必須正確包含相容的 C 函式庫與 Crypto Provider，不得直接假設所有 Go 執行檔都能完全靜態編譯。

**驗收**

兩個架構均完成 Docker 建置、SQLCipher Smoke Test、Health Check、整合測試與安全掃描。

現有 CI 全部執行於 self-hosted macOS ARM64（附錄 A.8），因此 `linux/amd64` 只能在容器或 QEMU 內驗證，不得以 macOS 原生執行結果代替。若要改為原生雙平台 Runner，必須另案處理。

**目前進度（2026-11-02 更新）**：三階段建置——Node 24 執行 `npm ci`、`npm run typecheck` 與 `npm run build`；`golang` 階段以 `CGO_ENABLED=1`、`-tags 'sqlite_fts5 sqlite_json1'` 編譯 `vidora`、`vidora-archive`、`vidora-ciphercheck`、`vidora-updater` 與 `vidora-mcp` 五個執行檔；執行階段為 `debian:bookworm-slim`，保留 Go 執行檔、前端產物、FFmpeg、Deno 與 yt-dlp 的 Python 虛擬環境，以非 root 使用者 `vidora` 執行、資料目錄 `/data`、連接埠 8000，並在建置時以隨機測試金鑰執行 `vidora-ciphercheck selfcheck`、以容器內 Deno 對回送 `/healthz` 的探針作為 healthcheck。SQLCipher 由 CGO 靜態連結，執行階段不需要額外的 libsqlcipher。PR-12 當時以 `go.Dockerfile` 驗證建置；PR-13 已刪除 `go.Dockerfile`，收斂為單一 `Dockerfile`，本段以收斂後的內容為準。

在地驗證結果：`linux/arm64` 與 `linux/amd64`（buildx + QEMU）皆建置成功，`selfcheck` 在兩個架構都通過；啟動容器後 `/healthz`、`/api/app-version`、`/api/config`、`/api/session`、`/api/videos`、`/`、`/admin`、`/static/app.js` 全部回應 200，Docker healthcheck 為 `healthy`，程序中使用者為 `vidora`。

CI/CD：`ci.yml` 的 Go 工作（`gofmt`、`go vet`、建置、`go test -tags 'sqlite_fts5 sqlite_json1'`，以及 `internal/web`、`internal/store`、`internal/share` 的 `-race`）與前端工作（`npm ci`、`npm run typecheck`、`npm run build` 產生 `static/*.js` 產物後執行 `tests/frontend/run-all.ts`；產物不入版控，見 v1.9）；`docker-publish.yml` 只發佈單一 Go 映像，`latest` 自 `v1.46.0` 起就是 Go 映像；`container-security.yml` 只掃一個映像，觸發路徑盯 `Dockerfile`、`go.mod`／`go.sum` 與前端相依檔案；Dependabot 有 `gomod`、`npm`、`github-actions` 與 `docker`（`pip` 已隨 PR-13 移除）。

PR-12 原先未驗收的原因是路由缺口：Go 伺服器當時尚未接線 Ask AI、翻譯、摘要、章節、工作建立／重試、備份與匯出等 API。這批路由已於 `f212581`、`d684f35` 補齊，`docs/migration/routes.md` 的 184 條路由全部由 Go 分派（當時由 `tests/test_go_server.py::test_every_documented_api_route_is_dispatched` 逐條確認沒有落回通用 404；該測試已隨 PR-13 移除，公開路由現由 `internal/web/public_route_freeze_test.go` 與各 handler 測試守住）。

PR-12 已通過 CI 驗收並隨 PR #127 合併（`v1.45.0`）；正式切換由 PR-13（PR #128、`v1.46.0`）完成，`latest` 自該版起就是 Go 映像。

### PR-13：正式切換與移除舊程式

只有所有前述關卡通過後才執行。

程序：

1. 宣告維護窗口，停止新的使用者寫入。
2. 停止新的 Job 領取，等待或安全終止執行中的工作。
3. 停止 Python 應用與所有相關寫入者。
4. 建立可驗證的加密備份與版本記錄。
5. 確認資料庫完整性與版本。
6. 使用新 Go 映像檔啟動。
7. 執行 Smoke / Security / Business Test。
8. 確認通過後開放服務。
9. 在監控期間保留可回退的舊映像檔。

資料庫 Schema 若低於 v43，步驟 5～6 之間先以 `es94111/vidora:v1.45.0`（最後一個內建升級器的版本）
啟動一次完成升級到 v43，再改用 Go 映像。Go 映像不提供既有資料庫的就地升級，遇到較舊的資料庫會
拒絕啟動而不是繼續服務（詳見 `docs/migration/cutover.md` 步驟 5）。

最後才移除已無用途的 Python 應用原始碼、Python CI 步驟及依賴。

若 `yt-dlp` 或其他必要外部工具仍使用 Python，必須在技術文件中明確保留並說明，不能直接移除造成原有功能失效。

---

## 6. 自動化測試策略

### 6.1 測試類型

| 測試類型 | 方法 | 適用場景 |
| --- | --- | --- |
| Unit Test | Go `testing` | 計算、轉換、驗證、業務條件 |
| Integration Test | `httptest` + 測試 SQLCipher | 路由、資料庫、授權 |
| Contract Test | Golden JSON / HTTP Fixtures | Python 與 Go 行為比較 |
| Frontend Test | Node 既有 Harness | DOM、事件、狀態 |
| Type Check | `tsc --noEmit` | TypeScript 型別 |
| Race Test | `go test -race` | Goroutine 與共用狀態 |
| Fuzz Test | Go Native Fuzzing | Parser、URL、Range、Cookie |
| Security Test | Gitleaks、Semgrep、govulncheck、Trivy | 安全掃描 |
| E2E Test | 真實瀏覽器 | 登入、影片、分享、AI 互動 |
| Migration Test | 真實結構的加密測試 DB | 舊資料相容與升級 |
| Recovery Test | 備份與復原演練 | 更新失敗、資料損壞 |

### 6.2 API 契約比對

建立相同 Fixtures，對 Python 與 Go 分別發送相同的 HTTP 請求。

比對：

- HTTP Status。
- JSON 的欄位和值。
- `null`、`[]`、缺少欄位之間的差異。
- Cookie 屬性。
- Cache-Control 與安全 Header。
- 錯誤碼、錯誤內容。
- 時間戳格式與時區。
- Decimal、整數、浮點數的語意。
- 資料庫寫入的實際結果。

動態 ID、時間及隨機 Token 只能透過明確規範化或驗證其性質來比較，不能一概忽略。

### 6.3 必要業務邏輯矩陣

| 功能 | 正向測試 | 反向／邊界測試 |
| --- | --- | --- |
| 登入 | 合法 Google 身分可登入 | 偽造 State、錯誤簽章、撤銷 Session |
| 權限 | 合法 Owner 可存取 | 跨帳號 IDOR、角色越權 |
| 影片 | 正常上傳與播放 | 非法路徑、過大請求、錯誤 Range |
| 字幕 | 版本正確儲存 | 舊 Revision 覆寫、衝突 |
| 分享 | 正確計數與存取 | 額滿、過期、撤銷、競態 |
| AI | 正確生成及保存 | 429、超時、錯誤回應、取消 |
| Jobs | 正確領取、執行、完成 | 重複領取、失去 Lease、崩潰 |
| S3 | 正確儲存與讀取 | 失敗、逾時、權限不足 |
| FFmpeg | 正確轉檔與清理 | 中斷、Timeout、錯誤輸入 |
| Backup | 可加密備份與還原 | 錯密碼、篡改、截斷、缺檔 |
| Docker 更新 | 成功更新與恢復 | 異常中斷、權限不足、回滾 |

安全關鍵案例必須額外包含兩個以上同時執行的請求，驗證資料庫交易不會因競態而違反不變條件。

---

## 7. 安全性驗收標準

### 7.1 認證與授權

必須測試：

- OAuth State、Nonce、Callback 與身分資訊驗證。
- HMAC Cookie 簽章與恆定時間比較。
- Session 過期、撤銷及帳號停用。
- Cookie 的 HttpOnly、Secure、SameSite、Path。
- CSRF / Origin / Fetch Metadata。
- Trusted Proxy 與 X-Forwarded-For 偽造。
- 不同角色與 Owner 的存取隔離。
- 訪客分享授權與正式登入授權的隔離。

禁止使用「因為有登入就可存取所有影片」的簡化式權限邏輯。

### 7.2 外部輸入

必須測試：

- SQL Injection。
- XSS。
- Path Traversal。
- SSRF。
- HTTP Request Size Limit。
- JSON 深度、型別與非法輸入。
- 不合法字幕及媒體 Metadata。
- 壓縮檔路徑及解壓限制。
- 非法 URL Scheme、Redirect 與 DNS 變更。

對可由外部控制的檔案名稱與 URL，必須採取明確允許條件，而非僅封鎖幾個已知危險字串。

### 7.3 資料安全

強制要求：

- SQLCipher 金鑰不存在時拒絕啟動。
- 不允許自動降級成明文 SQLite。
- 金鑰不輸出到 Logs 或診斷。
- 錯誤資料庫金鑰不能建立空的新正式 DB。
- 備份前後執行必要完整性驗證。
- 還原失敗不得破壞既有正式資料。
- 正式與測試資料完全隔離。
- 暫存檔案及中繼檔案不洩漏明文敏感資料。

### 7.4 安全工具

延續原本的 Gitleaks、Semgrep、Trivy、zizmor、Dependabot，並增加 Go 漏洞掃描。

`govulncheck`、Go Race Detector 及 Fuzzing 作為 Go 專屬測試。

前端增加 npm 依賴稽核；掃描應納入發佈阻擋規則，但允許有紀錄、範圍明確且經核准的誤報處理。

不得為了讓掃描通過而整體關閉規則。

---

## 8. CI/CD 設計

### 8.1 遷移期間 CI

每個 PR 執行：

1. Python 基準測試（直到相關功能完成遷移）。
2. Go Format / Vet / Unit Test。
3. Go Integration Test。
4. Go Race Test（在適用環境）。
5. TypeScript Type Check。
6. TypeScript Build。
7. 前端 Node Harness。
8. Security Scan。
9. 受影響的 API Contract Test。

SQLCipher、Migrations、Authentication、Sharing、Backup 修改時強制執行對應的高風險整合測試。

現有前端測試有 7 處在找不到 `node` 時直接 `skipTest`（附錄 A.4）。遷移期間必須：

- 前端相關 PR 將 skip 視為失敗。
- 每個 CI job 明確安裝 Node 並確認 harness 實際執行，而非只看到綠燈。
- 新增的 Go CI job 不得因為未安裝 Node 就讓前端驗證消失。

### 8.2 建議基礎命令

```bash
go fmt ./...
go vet ./...
go test ./...
go test -race ./...

npm ci
npm run typecheck
npm run build
npm test

govulncheck ./...
```

這些是目標 CI 命令，必須在建立 `go.mod` 與 `package.json` 後配置，不能視為目前儲存庫已經可執行。

### 8.3 CI 安全要求

- 保留現有 Self-hosted macOS ARM64 Runner 相容性。
- 測試使用臨時目錄與臨時 SQLCipher 金鑰。
- 不使用正式環境 `.env`。
- 不把正式 Docker Socket 提供給未信任 PR 的測試程式。
- 依需求使用獨立、低權限 Runner。
- Docker 發布只接受受保護分支／Tag 與已通過測試的 Commit。
- Go、TypeScript、Docker 相依性鎖定版本並定期更新。
- GitHub Actions 使用可信版本與適當的最小權限。
- 發布 Artifact 必須可追溯到 Commit、工具鏈與依賴版本。

---

## 9. 版本與資料庫 Migration 策略

### 9.1 Schema 相容

遷移初期原則上維持現有 Schema Version 43，不為語言轉換本身增加資料表。

Go 的 Migration Runner 需能辨識現有 `schema_migrations`，不能重跑已執行版本。

不得在初始化時自動建立新的空白資料庫來掩蓋舊資料讀取失敗。

### 9.2 新增 Schema 的規則

若真的需要 Schema 變更，必須：

- 另開 PR。
- 明確標記相容版本。
- 在寫入新資料前測試舊版可否讀取。
- 優先採用向後相容的新增欄位／資料表。
- 不在語言切換期間執行不可逆的破壞性資料變更。
- 提供完整備份與還原測試。

### 9.3 回滾政策

**程式回滾與資料庫回滾是兩件不同的事情。**

如果新 Go 版本只使用原有 Schema 和資料語意，發生問題時可停止 Go 並啟動舊 Python 版本。

如果新版本已使用舊版不相容的 Schema 或資料格式，就不能直接啟動舊版，必須先經過確認過的反向遷移或完整還原。

因此，首次 Go 正式切換不應與破壞性 Schema Migration 同時進行。

---

## 10. 正式部署與回滾驗證

### 10.1 發布前

- 所有必要測試通過。
- 無未解決的重大安全缺陷。
- 既有功能清單全部驗收。
- 已完成加密備份。
- 已完成實際還原演練。
- 新映像檔可以讀取原有資料庫。
- 確認 FFmpeg、SQLCipher、S3 與 AI Provider 運作正常。
- 確認 Docker 更新器與回滾路徑。

### 10.2 首次切換

保留原有 Docker Volume、資料路徑與環境金鑰。

正式切換需先停止舊版寫入與工作執行，確認資料庫沒有未完成交易及不一致的任務狀態，再啟動 Go。

此階段允許短暫受控維護窗口。不得宣稱在同一個資料庫上進行兩套未完全協調的 Active-Active 部署就是零停機。

### 10.3 上線後監測

監測：

- HTTP 5xx 與錯誤率。
- p95 API 延遲。
- CPU、記憶體與 Goroutine。
- SQLite Busy / Lock。
- 影片播放及 Range 錯誤。
- AI Job 失敗、重試及卡住。
- OAuth 登入失敗。
- 分享驗證失敗。
- FFmpeg 失敗與暫存用量。
- 備份狀態及還原可用性。

如發生資料錯誤、安全退化、未授權存取、備份損壞或大範圍主要功能故障，立即停止新版本寫入並啟動經驗證的回滾程序。

---

## 11. 各階段完成標準

| 階段 | 完成判定 |
| --- | --- |
| 基準測試 | 舊版完整測試可重現 |
| SQLCipher | 雙向相容、錯密碼與明文拒絕 |
| Go 基礎 | HTTP、DB、Shutdown 正常 |
| TypeScript | 型別檢查及前端測試通過 |
| Auth | Session、OAuth、RBAC 等價 |
| Sharing | 權限、撤銷、次數、競態等價 |
| Media | Range、播放、FFmpeg、S3 等價 |
| AI / Jobs | 重試、取消、Lease、Provider 等價 |
| Admin / Backup | 稽核、備份、還原、更新等價 |
| Docker | amd64、arm64 安全建置成功 |
| 正式切換 | 服務、資料與回滾驗證成功 |

每個 PR 都要附上：

- 變更範圍。
- 原始與新實作的對應關係。
- 增加或修改的測試。
- 實際執行結果。
- 安全性檢查結果。
- 已知差異與風險。
- 回滾方式。

不得用「編譯成功」取代功能驗收。

---

## 12. 最終移除舊程式碼的標準

只有確認新實作已正式取代原本功能，且相關測試轉移完成後，才能刪除舊的 Python 程式碼。

不得提前刪除：

- 舊版 Security Test。
- 舊版業務規則的測試 Fixture。
- SQLCipher 相容測試。
- 備份解密與復原能力。
- 既有使用者 Session 驗證相容性。
- 必要的下載器與多媒體外部工具。

所有舊版 Python Tests 應移植成 Go 或跨語言相容性測試；不能直接大量刪除測試來提高 CI 通過率。

最終正式 Docker Runtime 應以 Go 為核心。若有不可替代的 Python 第三方工具，需明確列出例外和後續移除方案。

---

## 13. 給 Coding Agent 的執行規則

開始任何 PR 前，必須先閱讀本計畫、`AGENTS.md` 與相應測試。

每次任務只能處理目前被指定的 PR，不得擅自擴大重構範圍。

不得：

- 順便新增產品功能。
- 重設資料庫。
- 變更 API 契約而未經測試。
- 因語言不同就降低權限驗證。
- 使用明文 SQLite 替代 SQLCipher。
- 移除失敗測試或修改預期值來掩蓋問題。
- 以大量新框架代替小型標準函式庫實作。
- 將秘密資訊寫入程式碼、測試 Fixture 或日誌。
- 同時修改無關模組以追求一次完成。
- 在功能尚未驗收前刪除原有 Python 實作。

每次任務完成前，必須確認：

**程式可編譯、測試通過、行為一致、安全性未降低、沒有非必要依賴、沒有不必要的新增程式碼。**

若測試失敗，必須修正原因並重新執行；不能跳過或偽造通過結果。

---

## 14. 最終驗收定義（Definition of Done）

只有同時符合以下條件，才能宣布完成：

1. 核心後端由 Go 負責。
2. 前端原始碼全部改為 TypeScript，瀏覽器使用編譯產物。
3. SQLite / SQLCipher 4 完整保留。
4. FFmpeg 功能及安全限制保留。
5. 正式資料可直接使用且無資料遺失。
6. 使用者登入、分享授權及 API 行為相容。
7. 全部既有功能測試與新測試通過。
8. 安全掃描與高風險攻擊測試通過。
9. Docker 平台建置、啟動與關閉正常。
10. 備份、還原及更新回滾已完成演練。
11. 已移除不再使用的 Python 應用程式碼。
12. 剩餘的 Python 外部工具依賴已明確標註與驗收。
13. 沒有與語言轉換無關的產品行為改變。
14. 每個重要模組均符合最小正確實作原則。

**最終目標不是把 Python 程式逐行翻譯成 Go，而是在保留所有使用者功能、資料安全和業務規則的前提下，以 Go 與 TypeScript 建立更簡潔、可測試、可維護的 Vidora。**

**建議執行順序：** 先完成 PR-00 與 PR-01 的契約和 SQLCipher 相容驗證；前端 TypeScript 可獨立分批進行；Go 後端在所有關鍵模組通過測試後，才正式接手原有服務。
---

## 附錄 A：現況實測盤點（基準 `53d61b5`）

### A.1 量測方法與證據界線

- 量測日期 2026-11-01，基準 commit `53d61b50886ac9fefc191ee7bade169bef24651d`（v1.42.1）。
- 數字取自本機 checkout，未連線正式環境，未讀取任何正式資料庫、金鑰、Log 或使用者資料。
- 資料庫數字由 `vidora.migrations.upgrade()` 在**臨時目錄 + 隨機金鑰**建立的空白加密 DB 上 introspect 取得，不涉及正式資料。
- 行數為 `wc -l`，含空行與註解，僅作規模估計，不作品質判準。
- 本附錄是 PR-00 的輸入，不是 PR-00 的產出；正式契約以 `docs/migration/` 內的版本為準。

可重現指令：

```bash
git rev-parse HEAD
find vidora -name '*.py' | xargs wc -l | sort -rn
grep -rho "def test_[a-zA-Z0-9_]*" tests --include=*.py | wc -l
python -m unittest discover -s tests -t .     # 既有測試入口
python -m vidora.cipher_check                 # 既有加密 smoke test
```

（以上指令只能在基準 commit `53d61b5` 的 checkout 重現；Python 程式已隨 PR-13 移除，遷移後的驗證指令見附錄 G。）

### A.2 後端模組與遷移對應（54 檔，30,577 行）

| 模組 | 行數 | 對應 PR |
| --- | --- | --- |
| `server.py` | 5,008 | PR-02、PR-07、PR-08（路由整合） |
| `store.py` | 4,429 | PR-06 |
| `ai.py` | 2,506 | PR-10 |
| `subtitle_layout.py` | 1,599 | PR-09 |
| `admin.py` | 1,373 | PR-11 |
| `migrations.py` | 1,220 | PR-01、PR-06 |
| `docker_updater.py` | 1,089 | PR-11 |
| `captions.py` | 971 | PR-06、PR-09 |
| `backups.py` | 915 | PR-11 |
| `sharing.py` | 864 | PR-08 |
| `share_routes.py` | 543 | PR-08 |
| `segmentation.py` | 525 | PR-10 |
| `pricing_catalog.py` | 505 | PR-10、PR-11 |
| `downloader.py` | 487 | PR-10 |
| `activity.py` | 482 | PR-08 |
| `search.py` | 433 | PR-06 |
| `auth.py` | 429 | PR-07 |
| `alerts.py` | 425 | PR-11 |
| `jobs.py` | 388 | PR-10 |
| `admin_routes.py` | 344 | PR-11 |
| `speech.py` | 340 | PR-10 |
| `costs.py` | 331 | PR-11 |
| `subtitles.py` | 319 | PR-09 |
| `uploads.py` | 315 | PR-09 |
| `login_activity.py` | 296 | PR-07、PR-11 |
| `streaming.py` | 269 | PR-09 |
| `usage.py` | 267 | PR-11 |
| `rate_limits.py` | 265 | PR-07 |
| `storyboards.py` | 243 | PR-09 |
| `chapters.py` | 235 | PR-06、PR-10 |
| `user_sessions.py` | 214 | PR-07 |
| `geoip.py` | 204 | PR-11 |
| `restore.py` | 201 | PR-11 |
| `archive_crypto.py` | 201 | PR-11 |
| `encrypt_storage.py` | 200 | PR-01 |
| `membership.py` | 197 | PR-07 |
| `languages.py` | 182 | PR-10 |
| `corrections.py` | 176 | PR-10 |
| `mcp_errors.py` | 168 | PR-11 |
| `share_ai.py` | 164 | PR-08、PR-10 |
| `transport.py` | 143 | PR-07 |
| `budget.py` | 142 | PR-10、PR-11 |
| `access.py` | 132 | PR-07 |
| `updates.py` | 121 | PR-11 |
| `rag.py` | 105 | PR-10 |
| `storage.py` | 96 | PR-09 |
| `database.py` | 92 | PR-01 |
| `quality.py` | 88 | PR-10 |
| `ask_suggestions.py` | 80 | PR-10 |
| `mcp_server.py` | 70 | PR-11 |
| `login_limits.py` | 62 | PR-07 |
| `cipher_check.py` | 49 | PR-01、PR-12 |
| `media.py` | 39 | PR-09 |
| `__init__.py` | 36 | PR-02 |

前五個模組（`server.py`、`store.py`、`ai.py`、`subtitle_layout.py`、`admin.py`）合計 14,915 行，約占後端 49%。其中 `server.py`、`store.py` 屬 §3.1 高風險，`ai.py`、`subtitle_layout.py` 屬 §3.2 中風險，`admin.py` 則是 §3 未單獨分類、但由 PR-11 承接的管理後台。這也是 PR-05 與 PR-06 規模遠大於其他 PR 的原因。

### A.3 前端資產（15 檔 JavaScript，14,237 行）

| 檔案 | 行數 | 對應 PR |
| --- | --- | --- |
| `app.js` | 6,081 | PR-05 |
| `admin.js` | 2,111 | PR-05 |
| `share.js` | 1,980 | PR-05 |
| `captions.js` | 950 | PR-05 |
| `share-manager.js` | 817 | PR-05 |
| `admin-operations.js` | 792 | PR-05 |
| `player-controls.js` | 315 | PR-05 |
| `chapters.js` | 312 | PR-05 |
| `update-notice.js` | 307 | PR-04 |
| `watch-activity.js` | 158 | PR-05 |
| `login.js` | 134 | PR-04 |
| `admin-updates.js` | 102 | PR-05 |
| `timezone.js` | 87 | PR-04 |
| `history.js` | 84 | PR-04 |
| `home.js` | 7 | PR-04 |

`app.js` 一檔即占前端 43%，且與 `captions.js`、`player-controls.js`、`chapters.js`、`watch-activity.js` 存在全域函式互相呼叫；PR-05 的順序必須依實際依賴圖調整，不能只照檔名排序。

其他靜態資產：

| 類型 | 檔案數 | 行數 |
| --- | --- | --- |
| HTML | 7（`index`、`share`、`admin`、`home`、`history`、`share-login`、`login`） | 1,271 |
| CSS | 10（`app`、`admin`、`share`、`share-manager`、`home`、`share`、`captions`、`player-controls`、`update-notice`、`timezone`） | 2,006 |

CSS 不在 TypeScript 轉換範圍；PR-03 起不得為了型別而改寫既有 CSS。

### A.4 測試資產

| 項目 | 實測值 |
| --- | --- |
| Python 測試檔 | 87 |
| Python 測試行數 | 31,172 |
| 測試方法數（`def test_*`） | 2,045 |
| Node harness | 14 個 `.mjs`（13 支 harness + 共用 `harness.mjs`） |
| 執行入口 | `python -m unittest discover -s tests -t .` |
| 前端執行方式 | Python 測試以 `subprocess` 呼叫 `node tests/frontend/*.mjs` |

**證據性風險：** 有 7 處 `skipTest("node is not installed")`。缺 Node 時前端驗證會靜默跳過，CI 仍為綠燈。CI 目前安裝 Node 24，但新增的 Go job 必須明確複製這個條件（已回填至 §8.1）。

### A.5 資料庫實測

| 項目 | 實測值 |
| --- | --- |
| Schema 版本 | 43（`LATEST_VERSION`，migration 1–43 全部可套用） |
| 使用者資料表 | 67 |
| 索引 | 59 |
| 欄位總數 | 589 |
| FTS5 虛擬表 | 0 |
| 套用 43 個 migration 後的空 DB 大小 | 823,296 bytes（約 804 KB） |
| `cipher_version` | 4.x，由 `database.configure()` 強制檢查 |
| 明文 SQLite | 拒絕（`database.connect()` 讀取前 16 bytes header） |
| 錯誤金鑰 | 拒絕，且不建立空的新 DB |
| `journal_mode` | 應用程式未固定；WAL 只在 `cipher_check.py` 的臨時 DB 驗證 |
| 備份格式 | `.vdb`（`backups.py` 915 行 + `archive_crypto.py` 201 行） |

`cipher_check.py` 已定義一組最小加密驗收斷言，可直接作為 Go 版的藍本：

1. 加密寫入後檔案內容不含明文 sentinel。
2. FTS5 虛擬表可建立、寫入與 `MATCH` 查詢。
3. `json_extract` 可用。
4. WAL 模式可設定。
5. `database.check()`（`quick_check` + `cipher_integrity_check`）通過。
6. 一般 SQLite 無法讀取，且錯誤金鑰連線失敗。

### A.6 HTTP 介面分佈

| 類別 | 唯一路徑數 | 說明 |
| --- | --- | --- |
| `/api/*` | 80 | 主要 API，集中在 `/api/videos`（53） |
| `/s/*` | 8 | 公開分享與觀看授權 |
| `/auth/*` | 3 | `google`、`callback`、`logout` |
| 頁面與靜態 | 約 10 | `/`、`/workspace`、`/history`、`/login`、`/admin`、`/static/*`、`/healthz` |

分派方式是 `server.py` 內的 `if path == ...` / `path.startswith(...)`（58 個分派條件），沒有集中式路由表。Go 改用 `http.ServeMux` 時沒有現成清單可對照，漏搬一個條件不會有編譯錯誤，只會在執行期變成 404 或錯誤授權。因此 PR-00 必須產出 `docs/migration/routes.md`。

**PR-00 實測取代值**（AST 掃描，非人工估計）：分派條件 191 條（`server.py` 119、`admin_routes.py` 40、`share_routes.py` 32）；去重後路由 195 列（112／59／24）；`/api` 相異樣式 77、`/s/` 2、`/auth/` 3，另有 15 個分享管理動作。以上由 `scripts/export_routes.py` 產生（生成器與 `--check` 已隨 PR-13 移除，`routes.md` 自此凍結為 Python 基準）；本節原始估計值保留作歷史紀錄，實際以 `routes.md` 的凍結基準為準。

### A.7 建置與執行環境（現行 Dockerfile）

| 項目 | 現況 |
| --- | --- |
| 基底映像 | `python:3.12-slim` |
| 額外 Runtime | Deno 2.9.8（供 `yt-dlp` 使用）、FFmpeg（apt） |
| 執行身分 | 非 root，`vidora` 系統使用者 |
| 資料路徑 | `/data`（volume） |
| 埠號 | 8000 |
| 建置期驗證 | 每個目標平台原生執行 `python -m vidora.cipher_check` |
| 健康檢查 | 打 `/healthz` |
| 啟動指令 | `python run.py` |

### A.8 CI/CD 現況

5 個 workflow，全部 `runs-on: [self-hosted, macOS, ARM64]`：

| Workflow | 主要工作 |
| --- | --- |
| `ci.yml` | uv 0.13.6 建 Python 3.12 venv、Node 24、安裝 `requirements.txt` + `requirements-mcp.txt`、`python -m vidora.cipher_check`、`python -m unittest discover -s tests -t .`（timeout 20 分） |
| `security.yml` | `dependency-audit`、`secret-scan`、`sast`、`workflow-audit` |
| `container-security.yml` | 容器掃描（含排程） |
| `docker-publish.yml` | `platforms: linux/amd64,linux/arm64` |
| `release.yml` | 測試 + 發佈 |

### A.9 第三方依賴

| 檔案 | 內容 |
| --- | --- |
| `requirements.txt` | `boto3>=1.43.121,<2`、`websockets>=15,<18`、`yt-dlp[default]>=2026.10.26`、`cryptography>=50.0.2,<51`、`sqlcipher3==0.6.4` |
| `requirements-dev.txt` | `pip-audit==2.10.1`、`semgrep==1.182.1` |
| `requirements-mcp.txt` | `mcp>=2.3.0,<3` |

Go 側的對應：`botocore`/`boto3` 需 S3 相容客戶端、`websockets` 需 WebSocket、`cryptography` 需 AES/HMAC 等、`sqlcipher3` 需 SQLCipher driver。這些都不能用「之後再說」處理，PR-09、PR-10、PR-11 必須明確列出替代方案與授權條款。
實際選用：`websockets` → `github.com/coder/websocket`（Apache-2.0，`internal/ai/live.go` 的 Live API 工作階段）、`sqlcipher3` → `github.com/mutecomm/go-sqlcipher/v4`、S3 與加密沿用標準函式庫與既有的簽章實作；`requirements*.txt` 已隨 PR-13 移除，`go.mod` 只剩這兩個第三方模組。

### A.10 盤點對計畫的具體調整

| # | 發現 | 對計畫的調整 |
| --- | --- | --- |
| 1 | `server.py` 5,008 行、手寫 `if` 分派、80 個 `/api` 路徑 | PR-00 新增產出 `docs/migration/routes.md`；PR-02 的驗收改為「路由表逐條存在且回應等價」 |
| 2 | 現有 Schema 沒有 FTS5 虛擬表，只有建置能力檢查 | PR-01 的 FTS5 驗收改為比照 `cipher_check.py` 的臨時表測試，不得假設既有資料表有 FTS |
| 3 | 應用程式未固定 `journal_mode`，WAL 只在 `cipher_check` 驗證 | PR-01 新增「Go 開啟既有 DB 後 journal_mode 與交易行為不得改變」的斷言 |
| 4 | `cipher_check.py` 已有六項加密斷言 | 直接作為 Go 版 smoke test 藍本（PR-01、PR-12），不重新發明驗收內容 |
| 5 | 7 處前端測試在缺 Node 時靜默跳過 | §8.1 新增「前端相關 PR 將 skip 視為失敗」 |
| 6 | 所有 CI 都在 macOS ARM64 | PR-12 明訂 `linux/amd64` 只能於容器/QEMU 驗證，不得以原生執行結果代替 |
| 7 | `home.js` 7 行、`timezone.js` 87 行 | PR-04 前兩批可合併為同一個小 PR，但仍不得與其他批次混做 |
| 8 | `store.py` 4,429 行、67 張表、589 個欄位 | 確認 PR-06 的「不得逐行翻譯」是必要條件，不是風格偏好 |

---

## 附錄 B：風險登錄表

### B.1 等級定義

| 等級 | 判定 |
| --- | --- |
| 嚴重 | 可能造成資料損毀、未授權存取、無法回滾或加密失效；必須在進入下一里程碑前消除或降級 |
| 高 | 可能造成功能大幅失效或安全退化；必須有已演練的緩解措施 |
| 中 | 可回復的功能或流程問題；需排入對應 PR 處理 |
| 低 | 影響有限且可事後修正；記錄即可 |

### B.2 風險清單

| ID | 風險 | 影響 | 機率 | 等級 | 緩解措施與觸發訊號 | 關卡 |
| --- | --- | --- | --- | --- | --- | --- |
| R-01 | 找不到能開啟既有 `sqlcipher3==0.6.4` 資料庫的 Go driver，或需變更加密參數 | 極高 | 中 | 嚴重 | **已解除（PR-01）**：雙向讀寫與明文／錯誤金鑰拒絕皆通過；殘留風險改登錄於 `sqlcipher.md`〈風險與再評估觸發〉 | PR-01 |
| R-02 | Go driver 在無金鑰時退化為一般 SQLite，導致誤判相容或寫出明文 | 極高 | 高 | 嚴重 | 比照 `database.connect()` 的 header 檢查與 `configure()` 的 `cipher_version` 檢查；測試涵蓋明文檔與空檔 | PR-01、PR-02 |
| R-03 | 金鑰洩漏至 Log、錯誤訊息、程序參數或測試 fixture | 高 | 中 | 高 | 沿用 `StorageEncryptionError` 的無資訊錯誤原則；Gitleaks；測試只用隨機臨時金鑰 | 全程 |
| R-04 | Python 與 Go 同時寫入同一正式 DB | 極高 | 中 | 嚴重 | 禁止雙寫；切換程序要求停止所有寫入者與 Job 領取 | PR-13 |
| R-05 | 權限語意漂移：Owner 範圍、guest/operator/administrator 角色 | 高 | 中 | 高 | 契約測試矩陣；IDOR 與角色越權反向測試 | PR-06、PR-07 |
| R-06 | 分享 `max_views` 併發競態，核發超過上限的授權 | 高 | 中 | 高 | 併發雙請求測試；交易與唯一條件不可簡化 | PR-08 |
| R-07 | Session/Cookie 不相容，導致全體使用者被登出 | 中 | 中 | 中 | HMAC-SHA256 相容測試，驗證現有合法 Cookie | PR-07 |
| R-08 | 網址匯入的 SSRF 保護被簡化為只檢查輸入 URL | 極高 | 中 | 嚴重 | 測試 DNS 重新解析、Redirect、Manifests、Fragments、內網與 metadata 端點 | PR-10 |
| R-09 | `yt-dlp` 本質為 Python，使「無 Python runtime」無法達成 | 高 | 高 | 高 | 列為明確例外並獨立驗收；不得為達標犧牲安全性 | §12、PR-13 |
| R-10 | 前端測試在缺 Node 時靜默跳過，CI 綠燈但未驗證 | 中 | 高 | 高 | 前端相關 PR 將 skip 視為失敗；Go CI job 明確安裝 Node | CI、PR-03～PR-05 |
| R-11 | 手寫分派漏搬路由（80 個 `/api` 路徑），只在執行期出現 404 或錯誤授權 | 高 | 中 | 高 | PR-00 產出路由表；契約測試逐條覆蓋 | PR-00、PR-02 |
| R-12 | CGO/OpenSSL 相依造成 amd64 與 arm64 建置結果不一致 | 中 | 中 | 中 | 兩平台 Docker 建置 + smoke test；CGO 相依明確記錄 | PR-12 |
| R-13 | `.vdb` 備份格式不相容，導致無法還原 | 極高 | 低 | 高 | 雙向還原演練：舊備份→Go、Go 備份→契約驗證 | PR-11、PR-13 |
| R-14 | 遷移期 CI 時間膨脹，導致有人弱化或跳過測試 | 中 | 高 | 高 | 測試分層與路徑篩選；禁止刪測試或改預期值 | §12、§13 |
| R-15 | tsc 產物與現有 script 載入順序、全域函式衝突 | 中 | 高 | 高 | 保留載入順序與全域命名；每批比對 DOM、事件與請求 | PR-03～PR-05 |
| R-16 | Go 實作改變 `journal_mode` 或交易行為，使回滾變困難 | 中 | 中 | 中 | PR-01 增加 journal_mode 不變斷言；回滾以 Schema 相容為前提 | PR-01、PR-13 |
| R-17 | AI Provider 契約漂移（429、逾時、取消、WebSocket 中斷） | 中 | 中 | 中 | Mock provider 契約測試；比對錯誤碼與重試行為 | PR-10 |
| R-18 | 範圍蔓延：趁機改 UI、換框架、換資料庫、重設資料表 | 高 | 高 | 高 | §1.3 與 §13 的 PR 審查清單；PR 描述須標明「僅語言轉換」 | 全程 |
| R-19 | TypeScript 遷移期間新舊檔案並存，導致載入到舊版或重複定義 | 中 | 中 | 中 | 每批轉換後移除舊 `.js` 並確認 HTML 只引用編譯產物 | PR-03～PR-05 |
| R-20 | 切換後才發現正式資料有測試資料未涵蓋的邊界（NULL、舊格式、極端值） | 高 | 中 | 高 | PR-00 的 fixtures 取自真實結構；PR-06 的比對需含 NULL 與缺欄位 | PR-00、PR-06 |

### B.3 風險審查節奏

- 每個 PR 的「已知差異與風險」欄位必須連結本表 ID，新增風險需給新 ID。
- 標示「嚴重」的風險未關閉前，不得進入下一個里程碑。
- R-01、R-02、R-04、R-08 任一項觸發即啟動停止條件，不以「其他部分已完成」為由繼續。

---

## 附錄 C：里程碑與相對時程

本計畫不給日曆日期，只給**相對規模與序列關係**。實際排程需依人力與維護窗口決定；任何把規模換算成日數的估算都必須重新以 PR-00 的基準測試時間校準。

### C.1 規模定義

| 規模 | 含義 |
| --- | --- |
| S | 單一模組、少量測試、可單人一次完成 |
| M | 單一領域，含正反向測試 |
| L | 跨模組，需契約測試與相容性驗證 |
| XL | 需拆分為多個可獨立驗收的子步，或需多輪 review |

### C.2 里程碑

| 里程碑 | 包含 PR | 進入條件 | 離開條件（可驗證） | 可平行 |
| --- | --- | --- | --- | --- |
| M0 基準與契約 | PR-00 | 既有測試可重現 | `contract.md`、`test-matrix.md`、`routes.md`、`baseline.md`、fixtures 完成 | 與 M1 的前置研究並行 |
| M1 加密相容 | PR-01 | M0 完成 | 10 項 SQLCipher 測試全綠；Go driver 選定並記錄 | 與 M3 並行 |
| M2 骨架與前端管線 | PR-02、PR-03 | PR-03 只需 M0；PR-02 需 M1（DB 部分） | Go `/healthz` 可啟動與關閉；`tsc` 產出可被既有 HTML 載入 | PR-02 與 PR-03 彼此平行 |
| M3 前端完成 | PR-04、PR-05 | M2 的 PR-03 | 15 個 JS 全數轉為 TS；型別檢查與 harness 全綠；舊 `.js` 已移除 | 與 M4～M6 完全平行 |
| M4 後端核心 | PR-06、PR-07、PR-08 | M1 + M2 | 資料讀寫、認證、分享契約等價；競態測試通過 | PR-06 為 PR-07 前置（OAuth transport 可提前動工）；PR-08 依賴兩者 |
| M5 媒體與背景工作 | PR-09、PR-10 | PR-06 | Range/播放/FFmpeg/S3 與 Job/Lease/AI 等價 | PR-09 與 PR-10 平行 |
| M6 管理、備份、建置 | PR-11、PR-12 | PR-07、PR-05、M5（PR-09） | 備份還原演練通過；雙平台映像可建置與啟動 | PR-11 與 PR-12 平行 |
| M7 切換與清理 | PR-13 | M3～M6 全部 | 服務、資料、回滾驗證完成；舊 Python 應用程式碼移除 | 否（嚴格序列） |

### C.3 依賴圖

```mermaid
flowchart LR
  P00["PR-00 基準與契約"] --> P01["PR-01 SQLCipher"]
  P00 --> P03["PR-03 tsc 管線"]
  P01 --> P02["PR-02 Go 骨架"]
  P03 --> P04["PR-04 低風險 TS"]
  P04 --> P05["PR-05 主要 TS"]
  P02 --> P06["PR-06 資料層"]
  P06 --> P07["PR-07 認證"]
  P07 --> P08["PR-08 分享"]
  P06 --> P09["PR-09 媒體"]
  P06 --> P10["PR-10 Jobs / AI"]
  P07 --> P11["PR-11 Admin / 備份"]
  P05 --> P12["PR-12 Docker / CI"]
  P09 --> P12
  P08 --> P13["PR-13 切換"]
  P10 --> P13
  P11 --> P13
  P12 --> P13
```

### C.4 不可壓縮的序列

即使人力充足，以下序列也不能縮短：

1. `PR-00 → PR-01 → PR-06`：沒有契約與加密相容，後面的資料層工作全部無效。
2. `PR-06 → PR-07 → PR-08`：分享授權建立在資料層、交易語意與登入身分之上。
3. `PR-07 → PR-11`：管理後台依賴角色與 Session 語意。
4. `PR-09 → PR-12`：映像必須包含實際可運作的媒體路徑。
5. `全部 → PR-13`：切換是最後一步，不是並行步驟。

### C.5 相對規模

| PR | 規模 | 說明 |
| --- | --- | --- |
| PR-00 | M | 產出多但皆為文件與 fixtures |
| PR-01 | M | 研究 + 相容性測試；成敗決定整個後端計畫 |
| PR-02 | S | 骨架，刻意最小 |
| PR-03 | S | `tsc` 管線，無框架 |
| PR-04 | S→M | 低風險檔案，可合併前兩批 |
| PR-05 | XL | `app.js` 6,081 行且跨檔依賴 |
| PR-06 | XL | 4,429 行 store + 67 張表 + Migration Runner |
| PR-07 | L | OAuth、Cookie、RBAC、限流 |
| PR-08 | L | 分享授權與競態 |
| PR-09 | L | Range、S3、WebM、Storyboard、FFmpeg |
| PR-10 | XL | Job/Lease/Checkpoint + AI + 下載器 SSRF |
| PR-11 | L | 管理後台、備份、還原、更新器 |
| PR-12 | M | Multi-stage build 與雙平台 |
| PR-13 | M | 程序性工作，但零錯誤容忍 |

---

## 附錄 D：PR 追蹤表

### D.1 追蹤表

狀態只允許：`未開始`、`進行中`、`已驗收`、`已合併`、`已回退`。不得使用「大致完成」。

| PR | 標題 | 依賴 | 分支建議 | 規模 | 狀態 |
| --- | --- | --- | --- | --- | --- |
| PR-00 | 建立遷移基準與功能契約 | 無 | `migration/pr-00-contract` | M | 已合併（PR #127 → `v1.45.0`） |
| PR-01 | SQLCipher 4 的 Go 相容性驗證 | PR-00 | `migration/pr-01-sqlcipher` | M | 已合併（PR #127 → `v1.45.0`） |
| PR-02 | 建立最小 Go Server 骨架 | PR-01（DB 部分） | `migration/pr-02-go-skeleton` | S | 已合併（PR #127 → `v1.45.0`） |
| PR-03 | 建立 TypeScript 編譯流程 | PR-00 | `migration/pr-03-tsc` | S | 已合併（PR #127 → `v1.45.0`） |
| PR-04 | 低風險 JavaScript → TypeScript | PR-03 | `migration/pr-04-ts-lowrisk` | S→M | 已合併（PR #127 → `v1.45.0`） |
| PR-05 | 主要前端 TypeScript 遷移 | PR-04 | `migration/pr-05-ts-main` | XL | 已合併（PR #127 → `v1.45.0`） |
| PR-06 | 資料庫存取、資料模型與讀取 API | PR-01、PR-02 | `migration/pr-06-data` | XL | 已合併（PR #127 → `v1.45.0`） |
| PR-07 | 認證、Cookie 與權限管理 | PR-06 | `migration/pr-07-auth` | L | 已合併（PR #127 → `v1.45.0`） |
| PR-08 | 對外分享與觀看授權 | PR-06、PR-07 | `migration/pr-08-sharing` | L | 已合併（PR #127 → `v1.45.0`） |
| PR-09 | 媒體串流與儲存 | PR-06 | `migration/pr-09-media` | L | 已合併（PR #127 → `v1.45.0`） |
| PR-10 | 背景工作、AI 與影片匯入 | PR-06 | `migration/pr-10-jobs-ai` | XL | 已合併（PR-10a Job/Lease／Checkpoint；PR-10b B1 文字層、B2 排版與分段、B3 Provider／轉錄／摘要／翻譯／章節；PR-10c 影片匯入與 SSRF 防護；`f212581`、`d684f35` 補齊管線十步驟、上傳與網址／播放清單匯入，184 條路由全數由 Go 分派；PR #127 → `v1.45.0`） |
| PR-11 | 管理後台、備份、還原與更新器 | PR-07 | `migration/pr-11-admin` | L | 已合併（PR-11a 加密備份、封存驗證與還原；PR-11b B1 價格目錄、品質報表；B2 用量歸屬與成本估算；B3 告警與登入紀錄；PR-11c C1–C6 管理主控台、儀表板、MCP 錯誤查詢、Docker Updater 與管理端更新橋接；PR-11d 主要管理路由、`/api/app-version`，以及備份、工作重試／取消與背景排程皆已接線；PR-11d 由 PR #125 先行合併，其餘 PR #127 → `v1.45.0`） |
| PR-12 | Go Docker 建置與 CI/CD | PR-05、PR-09 | `migration/pr-12-docker` | M | 已合併（三階段建置、兩平台映像與容器 smoke、CI 的 Go／前端工作與單一映像 Trivy 掃描；PR #127 → `v1.45.0`，映像收斂見 PR-13） |
| PR-13 | 正式切換與移除舊程式 | 全部 | `migration/pr-13-cutover` | M | 已合併（PR #128 → `v1.46.0`；舊 Python 應用、測試與相依套件已移除，Live API 串流轉錄補齊；切換程序見 `docs/migration/cutover.md`） |

追蹤表以 `main` 的最新提交為準。PR-11d 由 PR #125 合併；PR-00～PR-12 的其餘工作由 PR #127 合併並
發佈為 `v1.45.0`；PR-13 由 PR #128 合併並發佈為 `v1.46.0`。回退方式為把映像標籤指回 `v1.45.0`
（兩版遷移清單相同，資料庫不需轉換），已記錄於 `docs/migration/cutover.md` 步驟 9。既有資料庫若
Schema 低於 v43，須先以 `es94111/vidora:v1.45.0` 啟動一次升級到 v43 再切換：Go 映像不提供既有
資料庫的就地升級，遇到較舊的資料庫會拒絕啟動而不是繼續服務。

**PR-00 產出**（分支 `es94111-expert-system`）：`docs/migration/routes.md`（生成式路由與分派鏈，自 PR-13 起凍結為 Python 基準）、
`docs/migration/contract.md`（逐 API 契約）、`docs/migration/test-matrix.md`（§6.3 對照與缺口）、
`docs/migration/baseline.md`（實測基準）、`scripts/export_routes.py`（`--check` 漂移守門，已隨 PR-13 移除）、
`tests/fixtures/`（黃金樣本與公開路由凍結）、`tests/test_migration_contract.py`（5 個守門測試，已隨 PR-13 移除；
公開路由現由 `internal/web/public_route_freeze_test.go` 繼續守住同一份 `tests/fixtures/public_routes.json`）。

**PR-05 產出**（拆為 PR-05a～PR-05d）：`static/` 底下 15 支腳本全部改由
`frontend/src/*.ts` 編譯產生，`docs/migration/typescript.md` 補上進度表與過渡期型別
政策。轉換順序依實際全域依賴圖排定：`watch-activity`→`player-controls`→`chapters`→
`captions`→`share-manager`→`share`→`admin-operations`→`admin-updates`→`admin`→`app`。
等價性以 token 比對驗證（去註解、去空白後與原始 `.js` 相同），差異僅剩 `tsc` 的尾逗號
與數字分隔線等格式調整。`app.ts` 與 `admin.ts` 各自的 `bootstrap` 以 `@ts-expect-error`
標示刻意的同名宣告，因為兩個頁面不會同時載入這兩支腳本。

**PR-06 產出**（拆為 PR-06a～PR-06c）：`internal/store/` 底下的 `migrate.go`（migration
runner）、`store.go`（連線與交易輔助）、`video.go`／`folder.go`／`segment.go`／`language.go`／
`caption.go`（讀取層）、`write.go`／`order.go`／`revision.go`（寫入層）。`migrations.json` 由
`scripts/export_migrations.py` 從 `vidora/migrations.py` 產生（43 個步驟、290 條 statement），
`--check` 作為漂移守門。等價性不靠逐行翻譯，而是 `scripts/export_store_reads.py` 與
`scripts/export_store_writes.py` 各自在同一份 fixture 上跑出 Python 快照，再由 Go 重跑比對：
讀取層用 `TestReadLayerMatchesPython`，寫入層用 `TestWriteLayerMatchesPython`（17 個操作，
含排序衝突與兩次復原）。`subtitles.apply_operations` 的編輯引擎留給 PR-10，PR-06 只做
修訂號與版本封存。細節見 `docs/migration/store.md`。

**PR-07 產出**：`internal/auth/`（`token.go` session、`state.go` OAuth state、`google.go` OAuth 與
成員登入、`turnstile.go`、`limits.go` 登入冷卻與 API 限流）、`internal/access/`（角色與 61 組
endpoint 的 capability 對照）、`internal/account/activity.go`（登入活動與風險旗標）、
`internal/transport/`（canonical origin、信任代理、`FromEnv` 啟動驗證）、
`internal/store/session.go`／`device.go`／`redact.go`、`internal/geoip/`，以及
`internal/web/transport.go`（origin/CSRF 與安全性標頭 middleware、登入與 API 限流的 429）。
等價性由 `scripts/export_auth.py` 產生 `internal/auth/testdata/auth.json`（七個區段、
16 個 session 案例、61 組 endpoint、完整角色矩陣），`--check` 作為漂移守門，並由
`internal/auth/golden_test.go`、`internal/access/golden_test.go`、`internal/account/activity_test.go`、
`internal/transport/golden_test.go`、`internal/web/transport_test.go` 逐項比對。
既有 Python 簽發的 Cookie 不需重新登入即可通過 Go 驗證；`issued <= revoked_before`
的撤銷規則（同秒亦算）也在樣本內。`tests/test_go_auth.py` 守住 fixture 同步與 Go 測試執行。
登入／登出與裝置管理的 HTTP 路由隨 PR-11 一起接上，細節見 `docs/migration/auth.md`。

**PR-08 產出**：`internal/share/`（`token.go` 連結 token 與 PBKDF2 密碼、`settings.go` 設定正規化與
修訂號、`share.go` 狀態機與觀看授權、`service.go` 建立／編輯／撤銷與 `AdminRevoke`、`db.go`
查詢層、`view.go` 開啟授權與續期、`folder.go` 資料夾選片與變更通知、`ai.go` 匿名 Ask AI 政策、
`mail.go` 變更通知寄送、`errors.go` 錯誤對照）。等價性由 `scripts/export_share.py` 產生
`internal/share/testdata/share.json`（七個區段：`constants`、`settings`、`password`、`tokens`、
`emails`、`masks`、`status`），`--check` 作為漂移守門；`internal/share/golden_test.go` 逐欄比對，
`internal/share/scenario_test.go` 的 26 個情境測試覆蓋額度、續期、撤銷、密碼與白名單變更、來源變更、
資料夾選片、匿名 AI 與管理員撤銷；`tests/test_go_sharing.py` 守住樣本同步與 Go 測試執行。
移植過程修掉一個 Python 沒有的死鎖：Go 連線層把 `SetMaxOpenConns` 設為 1，交易內若再向池子要連線
就會永久阻塞，因此 `account.AllowedWithin` 與交易的 `assertActive` 改為接受 `account.Queryer`。
`admin_revoke_share` 併入 `share.AdminRevoke`（`internal/admin` 於 PR-11 才建立）。
細節見 `docs/migration/sharing.md`。

**PR-09 產出**：`internal/media/`（`storage.go` 本機儲存與 41 項 MIME 固定表、`s3.go` 手寫 SigV4
S3 客戶端、`range.go` 的 `ParseRange`／`ServeObject`、`uploads.go` 可續傳上傳註冊表、
`cache.go` 衍生快取與回收、`playback.go` WebM 轉檔、`storyboard.go` 10×10 拼版、
`switch.go` 換檔、`diskfree_*`／`lock_*` 的 build tag 分檔）。等價性由
`scripts/export_media.py` 產生 `internal/media/testdata/media.json`（六個區段：`constants`、
`content_types`、`derived`、`ranges`、`upload_ids`、`uploads`），`--check` 作為漂移守門；
`internal/media/golden_test.go` 逐欄比對 17 種 Range 標頭的 status／header／body，
`tests/test_go_media.py` 守住樣本同步與 Go 測試執行。69 個 Go 測試另有 `s3_test.go` 的假 S3、
`switch_test.go` 的真實 SQLCipher 情境、`playback_test.go`／`storyboard_test.go` 的逾時與失敗狀態機。
移植過程修掉四個 Python 沒有的 bug：`url.PathEscape` 保留 `+` 導致簽章與路徑不一致、
`OpenRange` 在無 `Content-Range` 時先關閉再回傳 body、首次換檔（`previousKey == nil`）
被誤判成影片不存在、`Describe` 在持鎖時呼叫會再上鎖的 `ffmpegMissing`。
HTTP 路由隨 PR-11 接上，細節見 `docs/migration/media.md`。

**PR-10a 產出**：`internal/store/job.go`（job lifecycle：建立／更新／領取／心跳／檢查點／
完成／釋放／回收／重排／重試，含 2,000 bytes 事件與 16,000 bytes 細節截斷上限）、
`internal/store/lexicon.go`（glossary 合併與 NOCASE 排序）、`internal/jobs/service.go`
（worker pool、lease 續約、取消檢查點、錯誤去識別化與 seam：`Guard`／`RestoreIntent`／
`Redactor`／`RecordError`／`AttributeUsage`）、`internal/jobs/lease_owner.go` 與
`process_unix.go`／`process_windows.go`（跨平台判斷 lease 擁有者是否仍活著）。等價性由
`scripts/export_jobs.py` 產生 `internal/store/testdata/jobs.json`（14 個區段），`--check`
作為漂移守門；`internal/store/job_golden_test.go` 逐欄比對、`internal/jobs/scenario_test.go`
的 8 個情境測試覆蓋回收、過期 worker 不得覆寫新結果、取消不發布部分結果、restore 意圖、
未知 kind、去重、lease 存活判斷與心跳續約；`tests/test_go_jobs.py` 守住樣本同步與 Go 測試執行。
與 Python 的刻意差異共 5 項（`LeaseExpiry` 對 `<=0` 回預設值、JSON 文字緊湊排序、時間戳六位
小數、`lease_expiry` 的 0 秒、stack trace 取代 traceback），詳見 `docs/migration/jobs.md`。
重試流程與管理端路由於 PR-10b／PR-11 接上。

**PR-10b 產出（切片 B1：文字層）**（分支 `es94111-expert-system`）：`internal/ai/budget.go`
（單次請求的 token 預算、`allocate` 的截斷與略過順序、`report` 文案）、`internal/ai/rag.go`
（停用詞、ASCII／CJK 分詞、`retrieve`／`nearby`／`merge_context`／`answer_from_context`）、
`internal/ai/suggestions.go`（`ResponseInstructions`、`QuestionKey`、`NormalizeSuggestions`、
`ParseJSONReply`）、`internal/corrections/corrections.go`（8 條上限與詞界替換規則）、
`internal/store/language.go`（`resolve`／`summary`／`describe` 與 `LanguageSelectionError`）。
等價性由 `scripts/export_ai.py` 產生 `internal/ai/testdata/ai.json`（`corrections`、`budget`、
`rag`、`suggestions` 四個區段）與 `internal/store/testdata/language.json`（`constants`、
`catalogue`、`summaries`、`resolved`、`described`、`labels` 六個區段），`--check` 作為漂移守門；
`internal/ai/golden_test.go`、`internal/corrections/golden_test.go`、`internal/store/language_golden_test.go`
逐欄比對，`tests/test_go_ai.py` 守住樣本同步與 Go 測試執行。
移植過程修掉一個產生器缺陷：`export_ai.py` 原本只記錄錯誤訊息，成功案例的期望值全部變成
`null`，等於沒有驗到；改為 `{"value"}`／`{"error"}` 之後 `language.json` 才真正有內容。
B1 的刻意差異（全形數字環境變數、非陣列語言清單的拒絕方式）與完整對照見
`docs/migration/ai.md`。

**PR-10b 產出（切片 B2：文字排版與分段）**（分支 `es94111-expert-system`）：
`internal/textlayout/grapheme.go`（grapheme 叢集、東亞寬度、可見字元、`pySum` 補償求和）、
`unicode_tables.go`（由 `scripts/gen_unicode_tables.py` 從 CPython 的 `unicodedata` 產生，
東亞寬度 121 段、組合類別 192 段）、`policy.go`（`LayoutPolicy`、`DefaultPolicy`、八個別名、
`PolicyFromMapping`）、`protect.go`（格式標籤／專有名詞／縮寫／手動斷行的 locked range 與斷行
評分）、`util.go`、`layout.go`（`LayoutText`／`LayoutSubtitle`／`LayoutSegment`／`WrapLines`／
`WrapText` 與讀速、時長、語言模式警告）、`internal/segmentation/segmentation.go`（`DisplayWidth`、
`SplitText`、`SplitCue`、`SplitSegments`）。等價性由 `scripts/export_text.py` 產生
`internal/textlayout/testdata/layout.json`（165,552 bytes，九個區段）與
`internal/segmentation/testdata/segmentation.json`（15,131 bytes，六個區段），`--check` 作為漂移
守門；`internal/textlayout/golden_test.go`（九個區段）與 `internal/segmentation/golden_test.go`
（六個區段）逐欄比對，`tests/test_go_text.py` 的 19 個案例守住樣本同步、`unicode_tables.go` 與
`unicodedata` 一致，並確認兩支 Go 套件真的被執行。移植過程修掉四個缺陷：`PolicyFromMapping`
對缺席 key 覆蓋成零值、`limitForLanguage` 只認 `map[string]any` 導致讀速警告永不產生、
`intsToAny(nil)` 把 `null` 變成 `[]`、`trimmedText` 以 rune 位移切 UTF-8 byte。
B2 的 Unicode 版本綁定與三種 `_is_extend` 的差異見 `docs/migration/text.md`。

**PR-10b 產出（切片 B3：Provider、轉錄、摘要、翻譯、章節）**（分支 `es94111-expert-system`）：
`internal/ai/urlsplit.go`（`LoopbackHost`、`ReachableURL`）、`protocol.go`（協定正規化與解析、Gemini／Meta 判定、`MetaTranscriptionURL`、逾時與重試上限）、`provider.go`（`Provider`、環境變數來源、`HasAPIKey`、`TranscriptionProtocol`、`CorrectionPasses`）、`errors.go`、`shaping.go`（顯示寬度、詞邊界合併、Gemini／Meta／Live 逐字稿整形）、`httpx.go`（可注入 `Doer` 的 `Open`、`RetryAfter`、`HTTPErrorText`）、`pyjson.go`／`pysemantics.go`（逐字對齊 `json.dumps` 與 Python 的真值、字串、整數語意）、`complete.go`、`translate.go`（批次、標題、逐句翻譯與術語表）、`correct.go`、`summary.go`（關鍵詞、分段摘要、結構化摘要、閱讀素材）、`internal/chapters/chapters.go`（驗證、切段、解析、邊界合併、正規化、`Generate`）、`internal/speech/speech.go`（靜音偵測、語音切段、`NormalizeClip`、`TranscribeVideo` 的 worker pool）、`internal/testsupport/fixture.go`。等價性由 `scripts/export_ai3.py` 產生
`internal/ai/testdata/provider.json`（380,654 bytes，24 個區段）、
`internal/chapters/testdata/chapters.json`（767,877 bytes，8 個區段）與
`internal/speech/testdata/speech.json`（23,969 bytes，6 個區段），`--check` 作為漂移守門；
`internal/ai` 的六支測試（provider 20、shaping 13、replies 4、translate 7、correct 5、summary 10）、
`internal/chapters/chapters_test.go`（8 個群組、63 個樣本案例）與 `internal/speech/speech_test.go`
（5 個區段共 50 個樣本案例 + 5 個 `TranscribeVideo` 情境）逐欄比對，`tests/test_go_ai3.py` 的 29 個案例守住樣本同步
並確認三個套件真的被執行。移植過程修掉三個缺陷：`ParseJSONReply` 原本接受尾隨第二個 JSON 值
（Python 的 `json.loads` 不接受）、`TranscribeVideo` 的 tasks channel 無緩衝，worker 全數退出時會死鎖、
`TestGoogleIdentityCookieRoundTrip` 以尾字元模擬竄改，約 6% 機率竄改後內容不變而失敗。
`vidora/speech.py` 為了錄樣本把 `_normalize_clip` 抽成獨立純函式，行為不變。
`go mod tidy` 後 `go.mod`／`go.sum` 與 PR-09 基準相同（**沒有新增第三方依賴**）：
即時轉錄的 WebSocket 連線屬於 PR-11，B3 只移植 URL 與訊息整形。
B3 的層次對照與刻意差異見 `docs/migration/ai.md` 第 9–12 節。
**PR-10c 產出（影片匯入與 SSRF 防護）**（分支 `es94111-expert-system`）：
`internal/downloader/address.go`（`IsPublicAddress`，逐位元對齊 CPython 3.12 的
private／reserved／shared 表與例外）、`pyurl.go`（`urllib.parse` 等價的拆分與組合）、
`guard.go`（`Guard.Validate`／`Follow`／`NewClient`／`guardedDial`／`IsBlocked`）、
`proxy.go`（本機正向代理：`CONNECT` 隧道與絕對 URI 轉發）、`ytdlp.go`（`Fetcher`、
淨化環境變數、`sanitizeJSON`）、`playlist.go`（`BuildPlaylist` 與拒絕理由）、
`youtube.go`（YouTube 網址判定與 `LimitFilter`）、`download.go`（先取 metadata 再下載的
兩階段流程）。計畫書 §7 的 R-08 風險以**代理而非白名單**處理：`yt-dlp` 只能連本機代理，
代理對每個請求、每一跳重新導向、每個 manifest 與 fragment 重跑同一道檢查，並在 socket
連上後複驗 peer 位址，因此 DNS rebinding 無效。等價性由 `scripts/export_downloader.py`
產生的 `internal/downloader/testdata/downloader.json`（8 個區段）與
`internal/downloader` 的 5 支測試（golden 7、guard 11、proxy 10、download 12、playlist 15+4）
釘住，`tests/test_go_downloader.py` 的 32 個案例守住樣本同步並確認套件真的被執行。
移植過程修掉：`Guard` 少了可注入的位址判定而讓 loopback 測試無法進行、`BuildPlaylist`
的 `title` 為數字時被誤判為空、`durationMilliseconds` 需用 `RoundToEven` 才對得上 Python
的 `round()`。`go.mod` 與 PR-10b 基準相同（**沒有新增第三方依賴**）。
層次對照與刻意差異見 `docs/migration/downloader.md`。

**PR-11a 產出（加密備份封存與還原）**（分支 `es94111-expert-system`）：
`internal/archive/crypto.go`（`archive_crypto` v3 分幀 AEAD，含 v2 舊備份相容）、
`pack.go`（`SafeName`／`WriteArchive`／`VerifyArchive`／`DigestFile`，manifest 契約逐條檢查）、
`backup.go`（建立、驗證、下載、刪除、保留策略、每日排程、上傳與中斷復原）、
`service.go`（設定、registry、`CheckDB` 與媒體參照掃描）、`restore.go`（線上／離線還原、
journal 與回滾）、`lock.go`＋`flock_unix.go`／`flock_windows.go`（跨進程 flock 與
`Activity` 快照屏障）、`cmd/vidora-archive`（`verify|restore|recover`）。計畫書 §5 的 R-13
風險以**雙向演練**處理：`tests/test_go_archive.py` 讓 Go 讀 Python 產生的 `.vdb`、
也讓 Python 的 `backups.verify_archive` 讀 Go 產生的 `.vdb`，並確認被竄改的封存會被拒絕。
等價性由 `scripts/export_archive.py` 產生的 `internal/archive/testdata/archive.json`
（4 個區段）與 `internal/archive` 的 5 支測試（crypto 9、backup 15、restore 13、lock 11、
interop 2）釘住；`go test -race ./internal/archive/` 為必要步驟。移植過程修掉三個真實缺陷：
`Acquire` 原本用阻塞 flock 導致 HTTP 409 永遠不出現、`Activity` 把併發 shared 誤判為巢狀
而共用同一把鎖、還原回滾後舊 WAL 會與回滾後的資料庫配對。`go.mod` 與 PR-10c 基準相同
（**沒有新增第三方依賴**）。層次對照與刻意差異見 `docs/migration/archive.md`。

**PR-11b B1 產出（價格目錄與品質報表）**（分支 `es94111-expert-system`）：
`internal/pricing/`（`modelkey.go` 的 NFKC＋casefold、`decimal.go` 的 `Decimal` half-even 量化、
`json.go` 的寬鬆數字解析、`catalog.go` 的目錄契約、`source.go` 的抓取來源驗證、`fetch.go`
的條件式 GET、`service.go` 的 status／lookup／list／sync）與 `internal/quality/quality.go`
（嚴格日期、抽樣、p95、群組上限）。三個產生器 `scripts/gen_fold_table.py`（1,427 個折疊碼位）、
`scripts/export_pricing.py`（11 個區段）、`scripts/export_quality.py`（10 個日期、18 個報表）
都以 `--check` 守門。**跨語言驗證**：`tests/test_go_pricing.py` 用 Python 寫入同一顆加密資料庫，
由 `internal/pricing/cross_test.go` 輸出 status／lookup／list，再與 Python 的結果逐欄比對（6 個案例）；
`sync_test.go` 以 `httptest` 覆蓋首次安裝、interval、304、`MIN_ROWS` 取消、404／500／逾時、
超量 body 與 BOM。品質報表的 `average_ms`／`success_rate` 在 Python 是 float，Go 端以
`json.Number` → `float64` 正規化後比對，避免 `50` 與 `50.0` 的偽差異。`go.mod` 與 PR-11a
基準相同（**沒有新增第三方依賴**）。層次對照與刻意差異見 `docs/migration/pricing.md` 與
`docs/migration/quality.md`。

**PR-11b B2 產出（成本估算與用量歸屬）**（分支 `es94111-expert-system`）：
`internal/costs/`（`decimal.go` 的 `exact` 十進位、`validate.go` 的輸入整形、`ledger.go` 的
安裝／`Reserve`／`Finalize`／`Reconcile`、`service.go` 的報表／預算／價目表）與
`internal/usage/`（`usage.go` 的歸屬與 provider、`service.go` 的單一交易 `Reserve` 與
`Call`／`settle`、`safe.go` 的失敗描述、`tracker.go` 的 token 捕獲），加上
`internal/admin/text.go`、`internal/pricing` 的 `Querier`／`LookupIn`。金額全程是十進位字串：
每筆請求一次 half-up 微美元四捨五入（與價格目錄的 half-even 分開實作）、`_usd` 為 floor 配
非負餘數、`Decimal(str)` 的尾零保留。歸屬在單一 `BEGIN IMMEDIATE` 內完成「分享檢查 → 帳號額度
→ 本月用量 → 角色 → 訪客上限 → 拒絕理由 → 寫用量 → `costs.reserve`」，被擋下的請求同樣 commit，
讓管理員看得見；重複提問以 `request_hash` 回 409 且不留半筆帳。**跨語言驗證**：
`tests/test_go_costs.py` 讓 Python 寫帳本、Go 的 `cross_test.go` 在同一顆加密資料庫上輸出三個月的
報表／budget／alert／壞月份錯誤，再與 Python 的 `costs.report()`／`budget_alerts()` 逐欄比對。
等價性由 `scripts/export_costs.py` 產生的 `internal/costs/testdata/costs.json`（8 個區段）與
`internal/costs` 的 25 個測試、`internal/usage` 的 33 個測試釘住。`go.mod` 與 PR-11b B1 基準相同
（**沒有新增第三方依賴**）。層次對照與刻意差異見 `docs/migration/costs.md`。

**PR-11b B3 產出（營運告警與登入紀錄）**（分支 `es94111-expert-system`）：
`internal/alerts/`（`alerts.go` 的 19 個設定、嚴格整數型別、分頁與 ack；`url.go` 的
`_global` 位址表與 webhook URL 驗證；`collect.go` 的五個來源、冷卻去重與 resolve；
`deliver.go` 的 `Sender` 介面、簽章 payload、claim／退避／sweeper 與 `Tick`），以及
`internal/account/activity.go` 的邊界修正（`ListFor`／`Summary`／`Prune` 改為 Python 的 clamp）。
**跨語言驗證**：`tests/test_go_alerts.py` 先讓 Python 在加密資料庫上種出 5 類告警，再讓 Go 的
`cross_test.go` 在同一份快照上連續評估兩輪，逐欄比對 `evaluated`、`occurrences`、ack 重置與
resolve。等價性由 `scripts/export_alerts.py` 產生的 `internal/alerts/testdata/alerts.json`
（10 個區段）與 `internal/alerts` 的 24 個測試、`internal/account` 的 12 個測試釘住；
`TestDeliverDueSweepsExhaustedClaims` 另外守住「sweeper 的更新必須 commit」這個 Go 專屬的
交易陷阱。`go.mod` 與 PR-11b B2 基準相同（**沒有新增第三方依賴**）。層次對照與刻意差異見
`docs/migration/alerts.md`。

**PR-11c 產出（管理主控台服務層）**（分支 `es94111-expert-system`）：
`internal/admin/` 的 `service.go`（帳號列表／寫入／撤銷、部署角色與會員身分的投影、分頁與
嚴格型別驗證）、`keys.go`（AES-256-GCM、AAD 綁 key id、環境金鑰唯讀）、`records.go`
（五張紀錄表的篩選、redact、CSV 匯出與 `logs.export` audit）、`settings.go`（保留政策與
轉錄重試設定、清理）、`endpoint.go`（`_base_url` 的 SSRF 邊界與 `_safe_endpoint` 的
`urlunsplit` 等價重寫）、`services.go`（DB／環境服務列合流、預設切換、刪除保護）、
`models.go`（供應商模型目錄、`_parse_models`、chat 與轉錄連線測試、注入式
`Completer`／`Transcriber`）。**跨語言驗證**：`tests/test_go_admin.py` 以 helper fixture 逐欄
比對 `_base_url`／`_safe_endpoint`／`_model_role`／`_parse_models`，並在同一顆加密資料庫
快照上比對 `list_users`／`list_services`／`list_records`，涵蓋四種會員角色、當月用量、
壞掉的金鑰、DB／環境服務列與 audit。等價性由 `internal/admin` 的 44 個測試
（`scenario_test.go` 15、`services_test.go` 12、`dashboard_test.go` 7、`updates_test.go` 7、
`cross_test.go` 3）釘住。

**PR-11c C6 產出（儀表板、MCP 錯誤查詢、Docker Updater）**：
`internal/admin/overview.go`（30 天統計與趨勢）、`health.go`（9 項檢查與狀態升級）、
`maintenance.go`（七項清理的順序與失敗隔離）、`updates.go`（管理端到 updater 的唯讀
allowlist 與操作橋接）；`internal/mcperrors/`（唯讀搜尋、redaction、`has_more`、不輸出 owner）；
`internal/updater/`（Settings、容器規格 allowlist、指紋、掛載保留、Unix socket Engine client、
journal 狀態機、HTTP 契約）與 `cmd/vidora-updater`。**跨語言驗證**：`tests/test_go_mcp_errors.py`
在同一顆資料庫上逐欄比對搜尋與取得；Updater 以 `internal/updater/testdata/cross.json`
鎖住純函式輸出，`spec_test.go` 8、`updater_test.go` 7、`server_test.go` 5 組、
`engine_test.go` 8 個情境。`go.mod` 仍**沒有新增第三方依賴**。層次對照與刻意差異見
`docs/migration/admin.md` 與 `docs/migration/updater.md`；當時尚未接線的 HTTP 路由已由
PR-11d 接上主要管理 API，`client_build` 的 revision 也已由 Go server 提供。

**PR-11d 產出（管理 API 路由接線）**（分支 `es94111-expert-system`，commit `c1332ff`）：
`internal/web/admin.go`（管理 API adapter、路由分派、CSV 匯出、限流／會員／告警設定）、
`internal/admin/membership.go`（會員政策讀寫與 audit）、`internal/auth/limits.go` 的
`SaveLoginSettings`／`SavePolicies`，以及 `cmd/vidora/main.go` 的 admin／auth／limits／
costs／quality／alerts／pricing 接線。已接線路由涵蓋使用者、服務、金鑰、紀錄、匯出、
限流、會員政策、成本、預算、價格目錄、品質、告警與更新器；`internal/web/admin_test.go`
12 個案例守住往返、遮罩與拒絕路徑，`tests/test_go_server.py` 16 個案例包含
`/api/app-version` 與管理 API 401 契約。完整 Go 測試、`go vet`、`gofmt` 與 Python 全套
2,273 tests 皆通過。尚未接線清單見 §5 PR-11 的「目前狀態」。

**PR-01 產出**（分支 `es94111-expert-system`）：`internal/db/sqlcipher.go`（Go 連線層，金鑰只走 DSN、
錯誤一律去識別化）、`cmd/vidora-ciphercheck/main.go`（`selfcheck|create|read|write|verify|replay`）、
`internal/db/sqlcipher_test.go`（9 個 Go 單元測試）、`tests/test_go_sqlcipher.py`（12 個跨語言測試）、
`docs/migration/sqlcipher.md`（driver 決策與 10 項驗收對照）。第 8 項 Docker 兩平台已於 PR-12
執行並通過（`linux/arm64` 原生、`linux/amd64` 經 QEMU，兩者 `selfcheck` 皆通過）。
全套 2,062 tests OK（Python 測試已隨 PR-13 移除）。PR-01 已由 PR #127 合併並發佈為 `v1.45.0`。

**PR-02 產出**（分支 `es94111-expert-system`）：`cmd/vidora/main.go`（旗標、資料庫開關、SIGTERM
優雅關閉）、`internal/config/config.go`（`VIDORA_*` 解析與驗證）、`internal/web/server.go`
（`http.ServeMux`、JSON 錯誤封包、請求日誌、panic 復原、靜態檔案與版號注入）、
`internal/config/config_test.go` 與 `internal/web/server_test.go`（23 個 Go 測試項目）、
`tests/test_go_server.py`（14 個跨語言整合測試，已隨 PR-13 移除）、`docs/migration/go-server.md`（行為對照與落差）。
資料目錄預設為空，未顯式設定 `VIDORA_DATA_DIR` 時完全不開啟資料庫；此設計直接滿足「無權存取正式資料」。
當時 `/workspace`、`/history`、`/login` 尚未接上登入轉址（PR-07 已補齊）。

**PR-03 產出**（分支 `es94111-expert-system`）：`frontend/package.json`（TypeScript `7.0.2` 固定版本、
`build`／`typecheck`／`watch` 三個指令）、`frontend/package-lock.json`、`frontend/tsconfig.json`
（`strict`、`noEmitOnError`、`rootDir: src`、`outDir: ../static`、`target: ES2020`）、
`frontend/src/home.ts`（第一個遷移檔案）、`tests/test_frontend_build.py`（5 個守門測試，已隨 PR-13 移除，守門由 CI 前端工作接手）、
`docs/migration/typescript.md`（管線、產出物政策、重現指令）。`static/home.js` 自此為編譯產物，
檔頭帶「請勿手動編輯」標記。TS 7 已移除 `module: none`，改用 `preserve`，並由測試斷言產出物
不得出現 `import`／`export`／`require`，以維持傳統 script 載入順序（D-07）。

**PR-04 產出**（分支 `es94111-expert-system`）：`frontend/src/timezone.ts`、`history.ts`、`login.ts`、
`update-notice.ts`，對應的 `static/*.js` 改為編譯產物；行為、載入順序與全域物件
（`window.VidoraTime`、`window.VidoraUpdates`）皆未改變。轉換只加型別：DOM 查詢以
`!` 斷言、API 回應用 `as` 轉型、計時器改以 `undefined` 表示未排程（TS 7 的
`clearTimeout` 不接受 `null`）。驗證：`timezone_harness.mjs`、`login_harness.mjs`、
`update_notice_harness.mjs`、`home-harness.mjs`、`streaming_harness.mjs` 全數通過，
相關 Python 測試 102 項 OK。

### D.2 追蹤規則

1. 一個 PR 只處理一個編號；跨編號的工作必須拆開。
2. XL 規模的 PR（PR-05、PR-06、PR-10）允許拆成多個 PR，但編號需加註後綴（例如 `PR-10a`、`PR-10b`），並各自通過驗收。
3. 狀態改為「已驗收」前，必須附上 §11 要求的七項內容。
4. 狀態改為「已合併」前，必須確認回退方式可執行（不是「理論上可以」）。
5. 任一 PR 若修改了契約（`contract.md`），需同步更新 `test-matrix.md` 與受影響的測試。

---

## 附錄 E：決策紀錄

| ID | 決策 | 狀態 | 依據 | 何時可變更 |
| --- | --- | --- | --- | --- |
| D-01 | Go 使用標準庫 `net/http`/`http.ServeMux`，不引入 Web 框架 | 已決 | §2.1 | 出現標準庫無法滿足的具體需求 |
| D-02 | 前端只用 `tsc`，不引入框架或打包器 | 已決 | §2.1、PR-03 | 另立需求與獨立 PR |
| D-03 | SQLCipher Go driver 由實測選定，不預先指定 | 已決：`mutecomm/go-sqlcipher/v4` v4.4.2 | PR-01、`docs/migration/sqlcipher.md` | bundled SQLite 3.33 不足或出現未修補 CVE 時重評 |
| D-04 | 保留 `yt-dlp` 作為明確例外 | 已決 | §3.4、§12 | 出現安全等價替代且完成驗證 |
| D-05 | 禁止雙寫，任何時刻只有一個受控寫入者 | 已決 | §1.2、§4.3 | 不開放 |
| D-06 | 遷移期間維持 Schema v43，不為語言轉換加表 | 已決 | §9.1 | 另開 PR 並通過相容測試 |
| D-07 | 遷移期間不改成 ES Modules，保留 script 載入順序 | 已決 | PR-03 | 前端另案 |
| D-08 | 切換採維護窗口，不宣稱零停機 | 已決 | §10.2 | 不開放 |
| D-09 | 「無 Python runtime」為獨立驗收關卡，不與「自有程式碼去 Python 化」混用 | 已決 | §3.4、§14 | 替代工具驗證完成後 |
| D-10 | MCP 錯誤查詢工具是否保留 | 已決：保留並移植為 Go `cmd/vidora-mcp`（PR-13） | PR-11、PR-13 | 無使用者需求時另案移除 |
| D-11 | 前端 harness 的 skip 在遷移期視為失敗 | 建議採納 | 附錄 A.4 | CI 政策調整 |
| D-12 | 是否新增全文搜尋（FTS）功能 | 不在本次範圍 | 附錄 A.5 | 另立 Issue |
| D-13 | Go 的 HTTP 套件命名為 `internal/web`，不採用計畫書初稿的 `internal/http` | 已決 | PR-02 | 出現必須與標準庫同名的具體理由時 |
| D-14 | TypeScript 產出物維持傳統 script；TS 7 無 `module: none`，改用 `preserve` 並以測試禁止模組語法 | 已決 | PR-03、`docs/migration/typescript.md` | 決定導入 ES Modules 時一併調整載入方式 |

---

## 附錄 F：未決問題

| ID | 問題 | 決策點 | 影響 | 建議 |
| --- | --- | --- | --- | --- |
| Q-01 | SQLCipher Go driver 選哪一個 | **已決（PR-01）** | 決定整個後端可行性 | 選定 `mutecomm/go-sqlcipher/v4` v4.4.2；9/10 項測試通過，第 8 項 Docker 兩平台已於 PR-12 補齊（arm64、amd64/QEMU 建置與 `selfcheck` 皆通過），證據見 `docs/migration/sqlcipher.md` |
| Q-02 | `yt-dlp` 是否、何時替換 | **已決（PR-13）** | 影響「無 Python runtime」關卡 | 保留 `yt-dlp` 例外（D-04）：安裝於映像 `/opt/yt-dlp` 專用虛擬環境，不在遷移中改寫下載器；見 `docs/migration/cutover.md`〈唯一保留的 Python〉 |
| Q-03 | 最終映像是否完全移除 Python | **已決（PR-13）** | 影響 DoD 第 12 項 | 不以完全去 Python 為目標：保留 Q-02 的 `yt-dlp` 例外（D-09），執行階段不帶 `pip`／`setuptools` |
| Q-04 | MCP 錯誤查詢工具是否保留 | **已決（PR-13）** | `mcp_server.py`、`mcp_errors.py` 是否需遷移 | 保留並移植為 Go `cmd/vidora-mcp`（stdio JSON-RPC），Python 版已隨 PR-13 移除 |
| Q-05 | 前端是否改為 ES Modules | PR-05 後 | 影響載入方式與測試 harness | 本次不做，另案評估 |
| Q-06 | 是否新增 FTS 搜尋 | 非本次範圍 | 影響 Schema 與 `search.py` | 另立 Issue，不併入語言轉換 |
| Q-07 | 切換維護窗口長度與公告方式 | PR-13 前 | 影響使用者體驗與回滾空間 | 依 §10.2 程序排定，並事先演練一次 |
| Q-08 | 誰有權批准切換與回滾 | PR-13 前 | 事故時的決策速度 | 事前指定單一決策者與備援 |

---

## 附錄 G：本文件的驗證方式

本文件的事實性敘述分兩類：附錄 A 的盤點數字是基準 commit `53d61b5`（v1.42.1）的實測結果，當時的
Python 程式已隨 PR-13 移除，無法重跑對應的量測指令；遷移後的現況以下列 Go／Node 指令確認：

```bash
git rev-parse HEAD                                  # 基準 commit 應為 53d61b5...
gofmt -l cmd internal                               # 應無輸出
go vet -tags 'sqlite_fts5 sqlite_json1' ./...
go test -count=1 -tags 'sqlite_fts5 sqlite_json1' ./...
node tests/frontend/run-all.ts                       # FRONTEND_HARNESS_SUITE_OK 18
```

文件本身不取代 `docs/migration/contract.md`。PR-00 完成後，以 `docs/migration/` 的內容為準，並回頭更新本文件附錄 A 的數字。
