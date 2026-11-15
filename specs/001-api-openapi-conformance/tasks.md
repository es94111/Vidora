---
description: "Task list for API 符合 OpenAPI Specification v3.2.1"
---

# Tasks: API 符合 OpenAPI Specification v3.2.1

**Input**: Design documents from `specs/001-api-openapi-conformance/`

**Prerequisites**: plan.md、spec.md、research.md、data-model.md、contracts/oad-contract.md、quickstart.md

**Tests**: 本功能的驗證關卡（OAS 驗證、覆蓋、一致性）即產品本體，列於各故事實作任務；獨立的測試工作階段未另列（使用者未要求 TDD 流程），零回歸驗證列於 US3 與 Final Phase。

**Organization**: Tasks are grouped by user story to enable independent implementation and testing of each story.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: Which user story this task belongs to (US1, US2, US3)
- Include exact file paths in descriptions

## Path Conventions

- Go 後端：`internal/`、`cmd/`（module `github.com/es94111/vidora`）
- 前端：`frontend/`（本功能不變更）
- 設計文件：`specs/001-api-openapi-conformance/`

## Phase 1: Setup (Shared Infrastructure)

- [X] T001 [P] 建立 OAD 骨架（`openapi: "3.2.1"`＋info＋servers）於 `internal/openapi/openapi.yaml`，並以 go:embed 內嵌於 `internal/openapi/doc.go`
- [X] T002 [P] Vendor 官方 schema 三份（schema-base/2026-11-12、dialect/2026-02-26、meta/2026-02-26）至 `internal/openapi/schema/`
- [X] T003 加入測試依賴 `github.com/santhosh-tekuri/jsonschema/v6`（更新 `go.mod`、`go.sum`）

## Phase 2: Foundational (Blocking Prerequisites)

- [X] T004 盤點六處分派鏈（`internal/web/server.go routes()`、`app.go api()`、`admin.go adminAPI()`、`login.go authRoutes()`、`media.go mediaRoutes()`、`public_share.go publicShare()`）建立端點清單於 `internal/web/openapi_inventory_test.go`
- [X] T005 補齊 OAD components：ErrorEnvelope schema、securitySchemes（sessionCookie＋googleLogin）、13 組 tags（對照 contracts/oad-contract.md）於 `internal/openapi/openapi.yaml`
- [X] T006 新增 `GET /openapi.yaml` 公開端點（embed 提供、no-store）於 `internal/web/openapi_doc.go` 並註冊於 `internal/web/server.go routes()`
- [X] T007 凍結清單加法更新＋守門測試期望於 `tests/fixtures/public_routes.json`、`internal/web/public_route_freeze_test.go`

## Phase 3: User Story 1 - 整合者可查得完整、合規的 API 描述 (Priority: P1) 🎯 MVP

**Goal**: 一份涵蓋全部端點、通過 OAS v3.2.1 官方驗證的描述文件可供隨時取得。

**Independent Test**: 取得描述文件→官方驗證通過→任一端點（含串流與上傳）可查並試串接成功。

### Implementation for User Story 1

- [X] T008 [US1] 撰寫 JSON 類端點 operations（auth、library、uploads、captions、chapters、exports、ai、jobs 功能域）於 `internal/openapi/openapi.yaml`
- [X] T009 [US1] 撰寫管理與分享端點 operations（admin、share-admin、share-public 含 `{token}` 參數）於 `internal/openapi/openapi.yaml`
- [X] T010 [US1] 撰寫媒體串流 operations（200/206＋Range／Content-Range／416、binary-stream 類別）於 `internal/openapi/openapi.yaml`
- [X] T011 [US1] 撰寫檔案上傳 operations（binary-upload：`video/*`、`application/octet-stream` 原始二進位請求體）於 `internal/openapi/openapi.yaml`
- [X] T012 [US1] 撰寫 HTML 頁面最小 operations（pages tag）與全域端點（healthz、readyz、app-version、`/openapi.yaml` 自描述，meta tag）於 `internal/openapi/openapi.yaml`
- [X] T013 [US1] 每 operation 標註 tags、`x-vidora-auth-level`、成功與錯誤狀態碼、ErrorEnvelope 引用於 `internal/openapi/openapi.yaml`
- [X] T014 [US1] FR-010 範例：11 功能域各 ≥1 成功範例＋錯誤封套通用範例兩型（速率限制、伺服器錯誤）於 `internal/openapi/openapi.yaml`
- [X] T015 [US1] zh-TW 說明文字填寫（FR-008 閉鎖欄位清單）於 `internal/openapi/openapi.yaml`
- [X] T016 [US1] 實作官方 schema 結構驗證測試（關卡 a2：vendored schema＋遠端引用預註冊）於 `internal/openapi/validate_test.go` 並修正至全綠

## Phase 4: User Story 2 - 維護者有自動關卡守住合規與一致性 (Priority: P2)

**Goal**: 任何使描述不合規或與行為不一致的變更在合併前被自動擋下並指出位置。

**Independent Test**: 植入結構錯誤與行為不一致各一→關卡失敗並指出端點／欄位／文件位置→修正後全綠。

### Implementation for User Story 2

- [X] T017 [US2] 實作覆蓋雙向比對關卡（b）：端點清單 ↔ OAD paths 零缺口＋公開路由凍結清單交叉驗證於 `internal/web/openapi_conformance_test.go`（清單資料於 `internal/web/openapi_inventory_test.go`）
- [X] T018 [US2] 實作描述—行為一致性關卡（c）：每端點至少一筆驗證實例（既有契約實例優先，缺口以端點清單產生合成實例）以 OAD schema 驗證＋授權級別（public／session／admin／share-token）四級各至少一實測於 `internal/web/openapi_conformance_test.go`、`tests/fixtures/frontend_api_contract.json`
- [X] T019 [US2] `x-vidora-exclusions` 排除規則列管（`/static/` 前綴＋交叉驗證差異說明）於 `internal/openapi/openapi.yaml`、`internal/web/openapi_conformance_test.go`
- [X] T020 [US2] CI 掛入關卡（a1）Redocly lint 步驟（pin 版本唯一來源 quickstart.md）於 `.github/workflows/ci.yml`
- [X] T021 [US2] 負向驗證：植入結構錯誤與行為不一致各一，確認關卡失敗輸出含位置後復原於 `internal/openapi/openapi.yaml`、`internal/web/openapi_conformance_test.go`
- [X] T022 [US2] 失敗訊息做到端點＋欄位級（US2 驗收情境 2）於 `internal/web/openapi_conformance_test.go`

## Phase 5: User Story 3 - 貢獻者有明確的同步義務且使用者零回歸 (Priority: P3)

**Goal**: API 變更必同更新描述成為可遵循的慣例；一切調整零行為回歸。

**Independent Test**: 走一次新增端點流程（文件指引可循）＋既有契約測試全數通過。

### Implementation for User Story 3

- [X] T023 [US3] 於 `README.md` 補 OAD 維護指引（連結 quickstart.md；含破壊性變更提報清單格式，FR-006/FR-007）
- [X] T024 [US3] 執行全量回歸（go vet、go test ./...、race 內部套件、前端 typecheck/build、tests/frontend）確認 0 回歸於既有測試（SC-003）
- [X] T025 [US3] 驗證 `GET /openapi.yaml` 內容與 embed 檔逐位元一致＋公開路由凍結通過於 `internal/web/openapi_doc_test.go`

## Phase N: Polish & Cross-Cutting Concerns

- [X] T026 [P] 文件終檢：術語統一（功能域／tag）、內部連結、zh-TW 抽查於 `specs/001-api-openapi-conformance/`、`README.md`
- [X] T027 執行 SC-004 試串接演練（JSON API、媒體串流、分享公開路徑各一，依衡量協定計時）並於 `README.md` 記錄整合者指引
- [X] T028 最終三關卡＋全量回歸全綠（依 `specs/001-api-openapi-conformance/quickstart.md`）

## Dependencies & Execution Order

### Phase Dependencies

- Phase 1（Setup）→ Phase 2（Foundational）→ Phase 3（US1）→ Phase 4（US2）→ Phase 5（US3）→ Final
- T004（端點清單）為 T017/T018 前置；T001/T005（OAD 骨架）為 T008–T015 前置；T016 為 T021 前置

### User Story Dependencies

- US1 → 依賴 Foundational；US2 → 依賴 US1（關卡驗證的就是 US1 的產物）；US3 → 依賴 US1＋US2（流程文件引用關卡）
- 各故事完成即為可驗收增量；MVP＝US1

### Within Each User Story

- US1：T008–T012 內容撰寫可分批（不同功能域），T013–T015 為全檔收斂，T016 驗證收尾
- US2：T017→T018→T022 串行（同一測試檔），T019/T020 [P] 可平行
- US3：T023 [P] 與 T024 [P] 平行，T025 收尾

### Parallel Opportunities

- Phase 1：T001、T002 完全平行
- US2：T019、T020 與 T017/T018 平行
- US3：T023、T024 平行
- Final：T026 可與 T027 平行

## Implementation Strategy

### MVP First (User Story 1 Only)

T001–T016 完成即交付核心價值：一份合規、完整、可取得的 OAS v3.2.1 描述文件
（含 (a2) 官方驗證全綠）。此增量即可開始供整合者使用。

### Incremental Delivery

1. US1（MVP）：描述文件全覆蓋＋官方驗證 → 整合者可用
2. US2：三關卡＋CI 阻擋 → 合規可長期維持
3. US3：流程文件＋零回歸驗證 → 慣例固化

### Parallel Team Strategy

- 開發者 A：US1 內容（T008–T012 可依功能域分工）
- 開發者 B：US2 關卡（T017–T022）
- T004 端點清單先行產出，供 A/B 共用

## Notes

- 全部描述文字以繁體中文（zh-TW）撰寫（憲法原則 I）；結構欄位名稱依 OAS 標準英文。
- 行為調整僅限非破壊性；發現非破壞無法合規之處，列清單提報核准後才動凍結契約（FR-006）。
- 凍結文件（`docs/migration/*`）全程唯讀。
