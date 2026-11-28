# 網站更新部署整合任務

- [x] 整合官方 Compose、首次安裝腳本與發行版本。
- [x] 實作權杖檔建立與讀取，保留既有權杖相容和更新權限。
- [x] 更新兩套管理頁狀態、OpenAPI 說明及部署文件。
- [x] 驗證 Compose、權杖、管理 API 與前端更新流程。
- [x] 在隔離 Docker 環境驗證新版交接、失敗回復與既有資料。

## 驗證方式與結果

- 執行 `./scripts/check-compose.sh`，應出現 `COMPOSE_CONFIG_OK`。檢查官方預設、明確指定的啟動映像，以及採用舊權杖的自訂 Compose。
- 執行 `go test -tags 'sqlite_fts5 sqlite_json1' ./...` 與 `cd frontend && npm run test:unit -- run`。建置前端後，從 repo 根目錄執行 `node tests/frontend/run-all.ts`，以 Chromium 驗證後台更新。
- Docker 實測使用隔離專案與測試映像儲存庫。先用 `Dockerfile` 建出支援網頁更新的映像並推到測試用固定標籤。用同一映像重建一個 `VIDORA_VERSION` 較高的版本，另外推到測試更新標籤。隔離專案的 `VIDORA_DOCKER_IMAGE` 與 `VIDORA_UPDATE_IMAGE` 分別指向這兩個標籤，使用獨立容器名稱、資料路徑及回送埠。
- Docker 29.5.2 實測以 API 建立測試資料，透過管理 API 檢查新版、確認安裝並重連。重啟主站後，實測較舊版本被拒絕，無法啟動的較新映像會切回原容器。由原本未啟用 updater 的 Compose 專案套用新設定後，登入、資料夾與原資料掛載皆保留。
