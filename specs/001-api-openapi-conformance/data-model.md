# 資料模型：API 符合 OpenAPI Specification v3.2.1

**Feature**: [spec.md](../spec.md) | **Date**: 2026-11-15

本文件擴充 spec.md「Key Entities」，定義驗證與實作所需的資料形狀。
本功能不新增持久化資料（無資料庫遷移；`internal/store` 不動）。

## 實體清單

### 1. 描述文件（OAD）

| 欄位 | 說明 |
| --- | --- |
| 實體檔 | `internal/openapi/openapi.yaml`（單一事實來源，`go:embed` 進執行檔） |
| `openapi` | 固定 `"3.2.1"`（FR-001） |
| `info` | `title`／`version`（對齊 `VERSION` 檔）／`description`（zh-TW，FR-008） |
| `servers` | 相對路徑（部署位置不固定） |
| `paths` | 全部動態端點（見實體 2）；頁面路由以最小 operation 描述（Q7-A） |
| `components.schemas` | 共用資料形狀（見實體 4） |
| `components.securitySchemes` | session cookie＋Google OAuth（見實體 2 授權級別） |
| `tags` | 對齊凍結契約 `docs/migration/contract.md` 功能域章節（Q8-A、FR-010） |
| `examples`／`x-*` | 範例（FR-010）；排除清單以 `x-vidora-exclusions` 記錄（可稽核） |

驗證規則：通過 OAS v3.2.1 官方 Schema（FR-001）；說明文字 zh-TW（FR-008）；
內容不得與凍結契約矛盾（FR-006）。

### 2. 端點（Operation）

| 欄位 | 說明 |
| --- | --- |
| `method` + `path` | 唯一键（(method, path) 不可重複） |
| `tags` | 所屬功能域（實體 1 之 tags） |
| 授權級別 | `public`／`session`／`admin`／`share-token`（FR-003；對應 securitySchemes；MUST 以 `x-vidora-auth-level` 標註，關卡 (c) 查核） |
| 描述類別 | `json`／`html-page`／`binary-stream`／`binary-upload`（決定描述深度） |
| request／responses | Schema 引用（實體 4）；成功與錯誤狀態碼齊備（FR-003） |
| examples | 依 FR-010：每功能域 ≥1 端點附成功範例 |
| `operationId` | 穩定識別名，供一致性檢查對照 |

描述深度規則（Q7-A、FR-004）：

| 類別 | 描述深度 |
| --- | --- |
| `json` | 完整 request/response schema、錯誤狀態碼、錯誤封套 |
| `html-page` | 最小：200 `text/html`（＋已知重導／錯誤），無 body schema |
| `binary-stream` | 200／206＋`Range`／`Content-Range` 標頭、媒體類型（OAS 3.2 二進位串流模型） |
| `binary-upload` | request body 為原始二進位（`video/*`、`application/octet-stream`），非 multipart |

### 3. 端點清單（Inventory）

覆蓋率點算與一致性檢查的比對基準（FR-002、Q4-A）。

- 來源：實際分派鏈盤點——`internal/web/server.go` `routes()`、`app.go` `api()`、
  `admin.go` `adminAPI()`、`login.go` `authRoutes()`、`media.go` `mediaRoutes()`、
  `public_share.go` `publicShare()`；與 `tests/fixtures/public_routes.json`
  交叉驗證，差異留說明。
- 形式：實作期為 Go 測試內建清單（沿用 `public_route_freeze_test.go` 慣例），
  每列：method、path pattern、dispatcher、授權級別、描述類別、operationId。
- 雙向零缺口：清單 ↔ OAD paths（0 未描述、0 多餘，SC-001）。
- 排除規則（Q7-A）：`/static/` 前綴一律排除並列管；與凍結清單交叉驗證時，
  `GET /static/index.html`、`GET /static/login.html` 兩筆標註為排除差異說明。

### 4. 資料形狀（Schema）

- **ErrorEnvelope**（統一錯誤封套，`docs/migration/contract.md` §1.2）：
  `{ error: string（必填）, error_id?: string（僅 ≥500 或 internal）, retry_after?: number（僅速率限制） }`
  — 以 `oneOf`＋描述標註表達條件性欄位（OAS 3.2 Schema 物件）。
- 既有回應形狀：逐端點依凍結契約建模；欄位僅可超集擴充（原則 III）。
- `readOnly`／`writeOnly` 標註依 OAS 3.2 §4.24.5；`format` 僅用標準值。

### 5. 凍結行為契約（外部權威，唯讀）

`docs/migration/contract.md`、`docs/migration/routes.md`、`tests/fixtures/*`、
`tests/frontend/*`。OAD 與之衝突時以凍結契約為行為依據並修正 OAD（FR-006）。

### 6. 驗證關卡

| 關卡 | 內容 | 對應需求 |
| --- | --- | --- |
| (a) Schema 驗證 | OAD 通過 OAS v3.2.1 官方 Schema | FR-001／FR-005a |
| (b) 覆蓋驗證 | Inventory ↔ OAD 雙向零缺口（排除規則列管） | FR-002／FR-005b |
| (c) 一致性驗證 | 每端點至少一筆驗證實例以 OAD schema 驗證；授權級別四級各至少一實測 | FR-005b |

失敗語意：指出端點／欄位／文件位置；CI 阻擋合併（FR-005）。

## 狀態轉換

無長生命週期狀態。OAD 版本 = git 版本；`info.version` 對齊 `VERSION` 檔（發布時同步）。

## 驗證規則彙整（FR 對照）

| 需求 | 驗證方式 |
| --- | --- |
| FR-001 | 關卡 (a) |
| FR-002 | 關卡 (b)＋公開路由凍結清單交叉驗證 |
| FR-003 | 關卡 (a)+(c)；每 operation 必備欄位齊備性檢查 |
| FR-004 | 關卡 (a)；`binary-stream`／`binary-upload` 類別欄位檢查 |
| FR-005 | 三關卡皆接 CI，失敗即紅 |
| FR-006 | 關卡 (c)＋契約測試全數通過（零回歸） |
| FR-007 | 流程慣例＋關卡 (b) 攔未同步更新 |
| FR-008 | 關卡 (a) 附加檢查（info/summary/description 語言抽樣） |
| FR-009 | 新端點契約測試（`GET /openapi.yaml` 200、內容＝embed 檔） |
| FR-010 | 關卡 (a) 附加檢查（每 tag ≥1 成功範例＋錯誤封套範例） |
