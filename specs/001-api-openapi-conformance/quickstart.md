# Quickstart：OAD 維護與驗證

**Feature**: [spec.md](../spec.md) | **Date**: 2026-11-15

## 前置

- Go 1.27（`go test` 驗證關卡）
- Node ≥24（僅語意 lint 需要；`npx` 會取用 pin 版本的 Redocly CLI）

## 三道驗證關卡（實作完成後）

```bash
# 關卡 (a1) 語意 lint——pin 版本以本檔為唯一來源（升版只改此行）
npx @redocly/cli@2.85.0 lint internal/openapi/openapi.yaml

# 關卡 (a2) 官方 OAS v3.2.1 schema 結構驗證（vendored schema，離線可重現）
go test ./internal/openapi/

# 關卡 (b)(c) 覆蓋驗證＋一致性驗證（含公開路由凍結回歸）
go test -tags 'sqlite_fts5 sqlite_json1' ./internal/web/ -run 'OpenAPI|PublicRoute'

# 全量回歸（合併前必跑；CI 現行指令）
go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./...
```

任一關卡失敗即不得合併（FR-005）。CI（`.github/workflows/ci.yml`）：
(b)(c) 由現行 `go test` 步驟自動涵蓋；(a1) 掛獨立步驟；(a2) 同樣自動涵蓋。

## 新增／變更 API 時的更新流程（FR-007）

1. 改動分派鏈（`internal/web`）後，同步更新
   `internal/openapi/openapi.yaml` 的對應 operation。
2. 端點清單（`internal/web` 關卡測試內建清單）同步新增／修改一列：
   method、path、授權級別、描述類別、operationId。
3. 範例：新功能域或新行為補成功範例；錯誤封套變更更新通用範例（FR-010）。
4. 公開路由異動（罕見）：加法更新 `tests/fixtures/public_routes.json` 與
   `internal/web/public_route_freeze_test.go` 期望（同提交內）。
5. 跑上方三關卡；全綠才算完成。
6. 行為調整僅限非破壊性；非破壞無法合規之處先列清單提報核准（FR-006、
   Q1-界線-B），核准後才修訂 `docs/migration/contract.md` 與守門測試。
   破壊性變更提報清單格式（每列）：端點（method＋path）、現行行為、
   擬變更行為、受影響的凍結條目（契約章節／守門測試）、
   無法以非破壊方式達成的理由。

## 描述深度速查（詳見 contracts/oad-contract.md §4）

- `json` 端點：完整 schema＋錯誤狀態碼＋錯誤封套。
- `html-page`：最小（200 `text/html`＋已知重導／錯誤）。
- `binary-stream`（`/media/…`）：200/206＋`Range`／`Content-Range`＋
  416；多範圍 `multipart/byteranges`。
- `binary-upload`（上傳）：原始二進位請求體（`video/*`、
  `application/octet-stream`）。
- 靜態資產 `/static/`：排除於 OAD，列管於 `x-vidora-exclusions`。

## 讀取來源

- 單一事實來源：`internal/openapi/openapi.yaml`（`go:embed`）。
- 部署後可自 `GET /openapi.yaml` 取得（內容與版本庫檔案逐位元一致）。
