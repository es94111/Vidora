# Research：API 符合 OpenAPI Specification v3.2.1

**Feature**: [spec.md](../spec.md) | **Date**: 2026-11-15

Phase 0 研究結論。外部研究由研究代理執行（已驗證來源 URL 附於各決策）；
repo 實查由計畫階段同步完成。全部 NEEDS CLARIFICATION 已消除。

## R1 — OAD 實體位置與載入方式

- **Decision**：OAD 放 `internal/openapi/openapi.yaml`，以 `go:embed` 內嵌進
  執行檔（新增最小套件 `internal/openapi`：embed＋驗證輔助）；HTTP 提供於
  `GET /openapi.yaml`。
- **Rationale**：embed 免路徑組態、免部署遺漏（Docker 內必然存在），
  保證 FR-009「執行期內容＝版本庫檔案」逐位元一致；單一事實來源。
- **Alternatives considered**：repo 根 `openapi.yaml`＋啟動讀檔（新增路徑
  組態與失效模式）；放 `static/`（與前端建置發佈流程衝突）；`/openapi.json`
  JSON 轉換端點（第二表示法，轉換失真風險，違反單一來源）。

## R2 — 端點盤點方法（覆蓋率基準）

- **Decision**：人工盤點六處分派鏈（`server.go routes()`、`app.go api()`、
  `admin.go adminAPI()`、`login.go authRoutes()`、`media.go mediaRoutes()`、
  `public_share.go publicShare()`）建端點清單，落為 Go 測試內建清單
  （沿用 `public_route_freeze_test.go` 慣例）；與
  `tests/fixtures/public_routes.json` 交叉驗證，差異留說明；`/static/`
  前綴排除並以 `x-vidora-exclusions` 列管（Q7-A）。
- **Rationale**：Go mux 僅六條前綴規則，真實端點在分派鏈內；「實際行為」
  以逐端點請求實測驗證最可靠（既有凍結測試同款作法）。
- **Alternatives considered**：靜態分析分派鏈自動匯出（脆弱、成本高）；
  以 routes.md 凍結清單為準（該文件已聲明凍結不再更新，會誤判缺口——Q4）。

## R3 — 驗證工具鏈（CI 雙層；外部研究 D1–D3，已驗證）

- **Decision**：
  1. 語意 lint：`npx @redocly/cli lint`（驗證時版本 2.78.0；升版以
     quickstart.md 為唯一來源）——已驗證 3.2
     支援涵蓋 `itemSchema`／`prefixEncoding`／`itemEncoding`／`querystring`
     （https://github.com/Redocly/redocly-cli/releases）。
  2. 官方 schema 結構驗證：vendor 三份 schema 進
     `internal/openapi/schema/`——`schema-base/2026-11-12`（嚴格版）、
     `dialect/2026-02-26`、`meta/2026-02-26`（URLs：https://spec.openapis.org/oas/
     索引「Schema Iterations」節），以 Go `santhosh-tekuri/jsonschema/v6`
     （已驗證 Draft 2020-12＋vocabulary 支援）於 `go test` 內驗證。
- **Rationale**：官方 schema「供參考、散文為準」（v3.2.1 §4 原文
  「A JSON Schema is hosted ... for informational purposes ... this section
  MUST be considered authoritative」），雙實作互補才抓得全；Go 同棧整合
  現有 `go test` 流程；schema 以日期版次 pin＋vendor＝離線可重現
  （官方明示舊版次 obsolete、最新日期最正確）。
- **Alternatives considered**：Spectral 6.17.x（同級替代，可行）；
  swagger-cli（repo 已 archived）；Speakeasy／openapi-generator／
  swagger-parser（皆未支援 3.2，文件與 issue 已驗證）；kin-openapi（3.2
  僅部分支援）；libopenapi（3.2 全支援，留作執行期驗證備選）；
  Ajv 8（可行但有 strict mode／format 断言陷阱）；Python jsonschema 4.26
  （備援）；每次 CI 抓最新 schema（不可重現，否決）。

## R4 — 一致性關卡（FR-005b）實作方式

- **Decision**：三關卡全落於 `go test`：(a2) 結構驗證在
  `internal/openapi`；(b) 覆蓋驗證、(c) 一致性驗證在 `internal/web`
  新測試——(c) 將既有契約測試（`tests/fixtures/frontend_api_contract.json`
  精神）之實例化回應以 OAD schema 驗證＋各授權級別抽樣實測（public/
  session/admin/share-token）；(a1) Redocly lint 掛 CI 獨立步驟。
- **Rationale**：與現行 CI（`go test ./...`）零縫隙整合；失敗訊息可做到
  端點＋欄位級（US2 驗收）。
- **Alternatives considered**：獨立 contract-testing 工具（如
  schemathesis/Dredd 風格；多一套執行期依賴，且現有凍結測試已涵蓋行為）；
  僅人工比對（不可驗收，否決）。

## R5 — 非 JSON 端點描述模式（外部研究 D6–D7＋repo 實查，已驗證）

- **Decision**：
  - 媒體串流（`/media/…`，自管 Range 邏輯見 `internal/media/range.go`）：
    請求 `Range` 以 `in: header` Parameter（description＋pattern 說明自訂
    語法）；回應 `'200'`（完整＋`Accept-Ranges`）、`'206'`（`Content-Range`
    標頭 `required: true`＋`video/mp4: {}` 等 raw binary）、多範圍
    `multipart/byteranges` 用 `itemSchema`＋`itemEncoding.headers.Content-Range`
    （規格原範例 §4.14.3.2）、`'416'`。
  - 檔案上傳（`internal/web/uploads.go`：原始二進位請求體，
    `video/*`／`application/octet-stream`）：`application/octet-stream: {}`
    或具體 `video/mp4: {}`（空 schema＝octet-stream，規格 §4.14.7）。
  - 不寫 SSE 描述；本專案**無**使用者可見的 WebSocket／SSE 端點（實查：
    全庫無 101 Switching Protocols；`internal/ai` 的 WebSocket 為上游
    AI 供應商連線）。若未來新增 WS 端點：僅描述 HTTP 握手（`'101'`＋
    協商標頭），訊息協定以 `x-` 擴充或 AsyncAPI 文件化（外部研究 D4）。
- **Rationale**：OAS 3.2.1 無 Range/206 專用關鍵字（全文零命中），以
  通用 Response/Header Object＋規格 byte-range 範例可精確表達；描述忠於
  行為（FR-006）。
- **Alternatives considered**：只寫 200（丟部分內容語意）；3.0 風格
  `format: binary`（3.1 起無編碼語意）；預留 SSE 描述（YAGNI＋錯誤語意）。

## R6 — 安全建模（外部研究 D8，已驗證）

- **Decision**：`components.securitySchemes`：
  - `sessionCookie`：`type: apiKey`＋`in: cookie`＋實際 cookie 名——
    呼叫層級安全，掛根 `security` 或各 operation。
  - `googleLogin`：`type: oauth2`＋`flows.authorizationCode`
    （authorizationUrl 指 Google、tokenUrl
    `https://oauth2.googleapis.com/token`、scopes `openid email profile`）
    ——掛於登入流程，description 明寫「產物是 session cookie，
    API 呼叫以 cookie 授權」。
  - `/auth/google`、`/auth/callback`：匿名 operation（`security: [{}]`），
    回應以 **Set-Cookie Header Object** 描述 session 建立（3.2 新增指引
    §「Representing the Set-Cookie Header」）。
  - 公開端點：`security: [{}]` 或 `[{}, {sessionCookie: []}]`。
- **Rationale**：apiKey/cookie 是 OAS 表達 cookie session 的標準機制；
  oauth2 authorizationCode＋PKCE 為規格推薦；`openIdConnect` 會誤導
  （本 API 呼叫憑證是自製 opaque cookie，非 Google ID token）。
- **Alternatives considered**：`openIdConnect`（僅當直接驗 Google JWT 才
  適合）；`http`＋`bearer`＋`bearerFormat: JWT`（本 API 非 bearer）；
  只寫 oauth2（呼叫層級真實憑證未被描述，否決）。

## R7 — spec 措辭對齊實查（已完成，套用於 spec.md）

- **Decision**：FR-002/004、US1、Edge Cases 之「即時串流（伺服器推送
  事件）」「表單檔上傳」等措辭，依實查修正為「媒體串流（Range/206）」
  「檔案上傳（原始二進位請求體）」。
- **Rationale**：FR-006「描述忠於行為」；實查證實無 SSE、無使用者可見
  WebSocket、無 multipart。
- **Alternatives considered**：保留泛稱（會誤導實作者建 SSE 描述，否決）。

## R8 — 功能域分組（Q8-A 已定案，執行細節）

- **Decision**：OAD `tags` 逐一對齊 `docs/migration/contract.md` 的功能域
  章節（認證、媒體庫、上傳與媒體、字幕、章節、匯出、AI、工作與詞庫、
  分享公開路徑、分享管理、管理員＋全域/頁面）；每 tag ≥1 成功範例。
- **Rationale**：契約文件是既有的權威分組，驗收可直接對照。
- **Alternatives considered**：自訂 tags 分組（需另立分類法）；
  比例門檻（不可對照功能域覆蓋）。

## 已驗證 vs 不確定

- **已驗證**：schema URL/版次/dialect 細節；Redocly、Spectral、libopenapi、
  openapi-spec-validator 的 3.2 支援；swagger-parser/speakeasy/
  openapi-generator 未支援 3.2；3.2 新增欄位（`itemSchema`／
  `prefixEncoding`／`itemEncoding`／Set-Cookie 指引）；repo 實查（無 SSE、
  無使用者可見 WebSocket、上傳為原始二進位、自管 Range/206）。
- **不確定（低風險）**：kin-openapi「部分支援」的確切範圍（本計畫不依賴
  它）；OAS 3.2.0→3.2.1 逐項 diff（patch release，不影響結構性決策）。
