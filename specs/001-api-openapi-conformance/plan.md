# Implementation Plan: API 符合 OpenAPI Specification v3.2.1

**Branch**: `001-api-openapi-conformance`（git: `es94111-openapi-conformance-check`） | **Date**: 2026-11-15 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `specs/001-api-openapi-conformance/spec.md`

> **語言關卡**：本計畫與所有後續產出 MUST 以繁體中文（zh-TW）撰寫
> （`.specify/memory/constitution.md` 原則 I）。

## Summary

為 Vidora 的全部動態 HTTP 端點建立單一 `openapi: 3.2.1` 描述文件（OAD，
`internal/openapi/openapi.yaml`，`go:embed` 內嵌），以 `GET /openapi.yaml`
公開提供；並建三道自動關卡（官方 schema 結構驗證＋Redocly 語意 lint、
端點覆蓋雙向零缺口、描述—行為一致性）掛入 CI。行為調整僅限非破壊性；
描述忠於行為，靜態資產明確排除。設計產物：[research.md](./research.md)、
[data-model.md](./data-model.md)、[contracts/oad-contract.md](./contracts/oad-contract.md)、
[quickstart.md](./quickstart.md)。

## Technical Context

**Language/Version**: Go 1.27（module `github.com/es94111/vidora`）；
TypeScript 7／Vue 3.5（前端不變更，僅測試面參照）

**Primary Dependencies**: Go 標準庫 `net/http`＋既有 middleware 鏈（不變）；
新增**測試用途** `github.com/santhosh-tekuri/jsonschema/v6`（官方 schema
結構驗證，research.md R3）；CI 語意 lint 用 `npx @redocly/cli`
（pin 版本之唯一來源為 quickstart.md，非執行期依賴）

**Storage**: 無新增儲存、無資料庫遷移（`internal/store` 不動）；
OAD 為 `internal/openapi/openapi.yaml`（embed 進執行檔）

**Testing**: 現行 `go test -tags 'sqlite_fts5 sqlite_json1' ./...`；
新增關卡測試於 `internal/openapi`（結構驗證）與 `internal/web`（覆蓋、
一致性、公開路由凍結回歸）

**Target Platform**: Linux server（Docker 映像內嵌 OAD）；驗證於 CI
（ubuntu；go＋node 均為現行工具鏈）

**Project Type**: web-service（描述文件＋三關卡＋一個公開端點）

**Performance Goals**: N/A（內嵌靜態 YAML 回應，無額外 SLA 要求）

**Constraints**: 憲法三原則（zh-TW、OAS v3.2.1、棕地凍結契約不可回歸）；
行為僅非破壊性調整，非破壞無法合規之處列清單提報核准（Q1-界線-B）

**Scale/Scope**: 全部動態端點（六處分派鏈盤點：`routes()`／`api()`／
`adminAPI()`／`authRoutes()`／`mediaRoutes()`／`publicShare()`）＋
HTML 頁面最小 operation；`/static/` 排除列管

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

固定關卡（`.specify/memory/constitution.md`）：

- [x] 規格、計畫、任務與使用者文件皆以繁體中文（zh-TW）撰寫（原則 I）
  ——本計畫及全部設計產物皆 zh-TW：**PASS**
- [x] 涉及 API 的變更包含 OAS v3.2.1 描述文件更新並通過官方 Schema 驗證
  （原則 II）——本功能即以 `openapi: "3.2.1"` OAD＋官方 schema 驗證
  （vendor `schema-base/2026-11-12`）＋Redocly lint 為核心交付：**PASS**
- [x] 既有行為與凍結契約（`docs/migration/contract.md`、`tests/fixtures/`）
  無回歸（原則 III）——行為調整僅兩處加法（新端點 `GET /openapi.yaml`、
  `public_routes.json` 加一列），凍結契約文件不動，全量測試為驗收門檻：
  **PASS**

**Phase 1 設計後複評：PASS（維持）**——設計使單一事實來源（embed 內嵌、
逐位元一致）、變更全為加法、三關卡保證零回歸可驗。

## Project Structure

### Documentation (this feature)

```text
specs/001-api-openapi-conformance/
├── plan.md              # This file (/speckit-plan command output)
├── research.md          # Phase 0 output（R1–R8 決策）
├── data-model.md        # Phase 1 output（實體／驗證規則）
├── quickstart.md        # Phase 1 output（關卡指令與更新流程）
├── contracts/
│   └── oad-contract.md  # Phase 1 output（端點契約＋關卡契約）
└── tasks.md             # Phase 2 output (/speckit-tasks command - NOT created by /speckit-plan)
```

### Source Code (repository root)

```text
cmd/vidora/                    # 進入點（Options 組裝；不需變更）
internal/
├── openapi/                   # [新增] openapi.yaml＋go:embed＋schema 驗證測試
│   └── schema/                # [新增] vendored 官方 schema 3 份（pin 日期版次）
├── web/                       # HTTP 層：六處分派鏈（描述對象）
│   ├── openapi_doc.go         # [新增] GET /openapi.yaml handler（embed 提供）
│   └── *_openapi_test.go      # [新增] 覆蓋＋一致性關卡、端點清單、同源驗證
├── media/                     # Range/206 自管串流（僅描述、不變更）
├── store/                     # 不動（無遷移）
└── ...（既有套件不變）
frontend/                      # Vue 3＋legacy tsc（不變）
tests/
├── fixtures/public_routes.json  # [加法] 新增 ["GET", "/openapi.yaml"]
└── frontend/                  # 契約測試（關卡 (c) 實例來源，不變）
.github/workflows/ci.yml       # [修改] 掛入 (a1) `npx @redocly/cli lint` 步驟（pin 版本見 quickstart.md）
.github/copilot-instructions.md  # [新增] SpecKit 計畫指標（SPECKIT 標記區）
docs/migration/                # 凍結契約（唯讀，不動）
```

**Structure Decision**: 既有單一 Go 服務＋Vue 前端 web-service 結構不變更；
新增最小套件 `internal/openapi` 承載 OAD（`go:embed`，單一事實來源）與
vendored schema；三關卡測試掛 `internal/openapi` 與 `internal/web`
（沿用 `public_route_freeze_test.go` 的凍結測試慣例）；CI 僅加一個
lint 步驟。端點分類與描述深度規則見
[contracts/oad-contract.md](./contracts/oad-contract.md) §4。

## Complexity Tracking

> **Fill ONLY if Constitution Check has violations that must be justified**

無——Constitution Check 三關卡全數通過（含 Phase 1 設計後複評），
無需例外說明。
