# 介面契約：OAD 與驗證關卡

**Feature**: [spec.md](../spec.md) | **Date**: 2026-11-15

本契約定義本功能對外的介面與品質關卡行為。實作與驗收以此為準；
與凍結契約（`docs/migration/contract.md`）衝突時以後者為行為依據（FR-006）。

## 1. 新增端點：`GET /openapi.yaml`

| 項目 | 契約 |
| --- | --- |
| 方法／路徑 | `GET /openapi.yaml`（其他方法 405＋`Allow: GET, HEAD`，沿既有 `s.get` 慣例） |
| 授權 | 無需授權（public；Q2-A、FR-009） |
| 成功 | `200`，`Content-Type: application/yaml; charset=utf-8`，內容＝版本庫 `internal/openapi/openapi.yaml` 逐位元一致（單一事實來源，禁止第二份複本） |
| 標頭 | `Cache-Control: no-store`（沿全域回應標頭慣例） |
| 錯誤 | 僅方法不允許（405）；檔案內嵌於執行檔，無 5xx 讀檔失敗情境 |

連動變更（皆為非破壊性加法，符合 Q1-界線-B）：

- `tests/fixtures/public_routes.json` 新增 `["GET", "/openapi.yaml"]`。
- `internal/web/public_route_freeze_test.go` 的 `publicRouteExpectations()`
  新增對應期望（200＋yaml 特徵字串）。
- OAD 自我描述：`/openapi.yaml` 本身亦納入 paths（自描述、operationId
  `getOpenAPIDocument`）。

## 2. OAD 必備結構（產出驗收清單）

1. `openapi: "3.2.1"`；`info`（title／version／zh-TW description）齊備
   （FR-001、FR-008）。
2. `paths` 覆蓋全部動態端點：管理 API（`/api/admin/…`）、應用 API
   （`/api/…`）、認證（`/auth/…`）、媒體串流（`/media/…`）、分享公開
   路徑（`/s/{token}/…`）、健康檢查、HTML 頁面路由（最小 operation）。
3. 靜態資產排除：`/static/` 前綴不出現於 `paths`；於
   `x-vidora-exclusions` 明列排除規則與理由（Q7-A）。
4. 每 operation：`tags`（功能域）、授權級別（`security` 或明示公開）、
   方法、路徑、參數、request／responses schema、成功與錯誤狀態碼
   （FR-003）。
5. 媒體串流（200/206＋Range）與檔案上傳（原始二進位請求體）依 OAS 3.2
   媒體類型模型描述（FR-004）。
6. 錯誤封套 ErrorEnvelope schema（`error` 必備、`error_id` 條件性、
   `retry_after` 僅速率限制）＋至少一組通用範例（含速率限制與伺服器
   錯誤兩型）；每功能域 ≥1 端點附成功範例（FR-010、Q8-A）。
7. `components.securitySchemes`：session cookie（`apiKey` in `cookie`）＋
   Google OAuth 2.0（`oauth2`；登入流程於 `/auth/google`、`/auth/callback`
   operation 描述）。

## 3. 驗證關卡契約（三關卡，皆失敗即紅）

| 關卡 | 執行方式 | 失敗輸出義務 |
| --- | --- | --- |
| (a) OAS Schema 驗證 | 依 research.md 決策之驗證器（目標：零維運負擔、可離線） | 文件位置＋錯誤原因 |
| (b) 覆蓋驗證 | Go 測試：端點清單（分派鏈盤點）↔ OAD paths 雙向比對 | 缺口端點列表（未描述／多餘） |
| (c) 一致性驗證 | Go 測試：每端點至少一筆驗證實例（既有契約實例優先、缺口用合成實例）以 OAD schema 驗證＋授權級別四級各至少一實測 | 端點＋欄位級不一致 |

涵蓋界線（明示）：成功回應的行為一致性驗證涵蓋——文件範例全數獨立驗證、
公開端點實測成功回應逐欄位對 schema、其餘端點以合成實例＋schema dialect
編譯保證結構正確。Session／admin／share-token 的**成功回應**實測需認證
fixtures，屬既知界線；錯誤回應（錯誤封套）則四級全實測。

- 掛入現有 CI（`.github/workflows/ci.yml`）既有 go test 步驟（`internal/web`
  套件內測試自動納入）；(a) 另掛獨立步驟。
- 三關卡對應 spec FR-005；任何一關失敗，變更不得進入主線。

## 4. 端點分類與授權級別（Inventory 列格式）

| 說明類別 | 深度 |
| --- | --- |
| `json` | 完整 schema＋錯誤語意 |
| `html-page` | 最小（200 text/html＋已知重導／錯誤） |
| `binary-stream` | 200/206＋Range／Content-Range＋媒體類型 |
| `binary-upload` | request 為原始二進位（`video/*`、`application/octet-stream`） |

| 授權級別 | 描述方式 |
| --- | --- |
| `public` | `security: []` 明示 |
| `session` | securitySchemes `sessionCookie` |
| `admin` | `sessionCookie`＋管理員要求（`x-vidora-auth-level: admin`＋description 標註） |
| `share-token` | 路徑權杖參數（`/s/{token}/…`）為授權依據（`x-vidora-auth-level: share-token`＋參數描述） |

授權級別 MUST 以 operation 的 `x-vidora-auth-level` 擴充欄位標註（值域如
上表，機器可查核；關卡 (c) 對照 middleware 實際行為抽驗）。

### 功能域（tag）↔凍結契約章節對照表（FR-010 點算基準）

術語統一：**功能域**（canonical 用語）＝ OAD `tag` ＝ 凍結契約章節組。

| tag | 契約章節 | 計入 FR-010 |
| --- | --- | --- |
| `auth` | §3 認證與工作階段 | 是 |
| `library` | §4 媒體庫：資料夾、影片、移動 | 是 |
| `uploads` | §5 上傳與媒體 | 是 |
| `captions` | §6 字幕、修訂與版面 | 是 |
| `chapters` | §7 章節 | 是 |
| `exports` | §8 匯出與媒體檔 | 是 |
| `ai` | §9 AI：轉錄、翻譯、提問 | 是 |
| `jobs` | §10 工作（jobs）與詞庫 | 是 |
| `share-public` | §11 分享：公開路徑 | 是 |
| `share-admin` | §12 分享：管理 API | 是 |
| `admin` | §13 管理員 API | 是 |
| `pages` | （HTML 頁面路由；契約未設章節） | 否 |
| `meta` | （健康檢查、版本、`/openapi.yaml` 等全域端點） | 否 |

（契約 §1 全域規則、§2 授權層、§14 變更流程為規範章節，非功能域。）

## 5. 變更規則

- 新增／變更 API 的同一個提交 MUST 同步更新 OAD 與端點清單（FR-007）；
  關卡 (b) 攔漏。
- 行為調整以非破壊性為限；非破壞無法合規之處列清單提報、核准後才修訂
  凍結契約與守門測試（Q1-界線-B、FR-006）。
- `public_routes.json` 等凍結清單的變更僅允許加法（如本契約 §1），
  並同步守門測試期望。
