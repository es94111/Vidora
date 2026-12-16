<!--
Sync Impact Report
- Version change: (unset template) → 1.0.0 (initial ratification)
- Modified principles: n/a (first adoption; all three principles newly defined)
  - I. 規格、計畫與使用者文件一律使用繁體中文（zh-TW）（不可妥協）
  - II. 所有 API 一律須符合 OpenAPI Specification v3.2.1（不可妥協）
  - III. 棕地守則：既有行為與凍結契約不可回歸（不可妥協）
- Added sections: 技術與架構限制、開發流程與品質關卡、治理（Governance）
- Removed sections: 模板第 4、5 項原則槽位（本次立憲採 3 項原則，
  依 /speckit-constitution 規則依使用者輸入調整原則數量）
- Templates requiring updates:
  - .specify/templates/constitution-template.md ✅ 已複製至本專案（未更動）
  - .specify/templates/plan-template.md ✅ 已更新（zh-TW 語言關卡；
    Constitution Check 加入本專案固定關卡）
  - .specify/templates/spec-template.md ✅ 已更新（zh-TW 語言要求；
    API 需求對應 OAS v3.2.1 說明）
  - .specify/templates/tasks-template.md ✅ 已更新（zh-TW 語言要求；
    API 變更任務必含 OAD 更新／驗證子任務）
  - .specify/templates/checklist-template.md ✅ 已更新（zh-TW 語言要求）
  - .specify/templates/commands/*.md — N/A（此安裝無此目錄，
    指令由 SpecKit Companion 外掛提供）
- Follow-up TODOs:
  - 既有 API 尚無 OpenAPI v3.2.1 描述文件（2026-11-15 全庫查證：
    openapi／swagger 零命中）；補建並涵蓋全部端點列為原則 II 的
    持續性義務，非本文件佔位符 TODO。
-->

<!--
Sync Impact Report
- Version change: 1.0.0 → 1.0.1
- 技術與架構限制：更新 Docker 交付的範例檔清單，以反映已移除的網頁更新器。
- 三項核心原則不變，無須修改模板。
-->

# Vidora 專案憲法（Constitution）

## 核心原則（Core Principles）

### I. 規格、計畫與使用者文件一律使用繁體中文（zh-TW）（不可妥協）

所有功能規格（`spec.md`）、實作計畫（`plan.md`）、任務清單（`tasks.md`）中的使用者故事
描述，以及任何面向使用者的文件（README 使用者說明、UI 文案、發版說明、分享頁文案等）
MUST 以繁體中文（zh-TW）撰寫。程式碼、程式碼註解、commit 訊息、API 欄位名稱與內部
工程指引不受本原則限制。

理由：專案的使用者與利害關係人以繁體中文溝通；規格與計畫是團隊對齊需求的主要媒介，
MUST 確保所有關係人都能無障礙閱讀與審核。

### II. 所有 API 一律須符合 OpenAPI Specification v3.2.1（不可妥協）

所有對外 HTTP API（含管理 API、分享公開路徑 `/s/{token}/…`、媒體串流與 SSE 端點）
MUST 以 OpenAPI Description（OAD）描述，且：

- OAD 的 `openapi` 欄位 MUST 為 `"3.2.1"`，並符合
  [OAS v3.2.1](https://spec.openapis.org/oas/v3.2.1.html) 的結構要求
  （`info` 必備；`paths`／`webhooks`／`components` 至少其一）。
- OAD MUST 通過官方 Schema 驗證，驗證 MUST 納入 CI（`.github/workflows/ci.yml`）。
- 新增或變更 API 的同一個提交 MUST 同步更新 OAD；請求路徑、方法、參數、
  請求／回應結構、狀態碼與錯誤封套（`{"error": ..., "error_id": ...}`）
  MUST 與 OAD 一致。
- 串流媒體（200/206）、Server-Sent Events、multipart 上傳 MUST 依 OAS v3.2 的
  sequential media types、binary streams、Server-Sent Events（§4.14）描述。
- OAD 內容 MUST NOT 與凍結契約（`docs/migration/contract.md`、
  `docs/migration/routes.md`）矛盾；衝突時以凍結契約為行為依據，並立即修正 OAD。

理由：機器可讀的單一 API 描述來源是前後端契約、測試與文件一致的基礎；鎖定 v3.2.1
是因為其媒體類型模型能正確描述本專案的串流與 SSE 行為，避免工具各自解讀。

### III. 棕地守則：既有行為與凍結契約不可回歸（不可妥協）

本專案是棕地（brownfield）專案，一切變更 MUST 為增量式：

- MUST NOT 改變既有 API 欄位名稱、狀態碼與錯誤語意（`docs/migration/contract.md`
  為凍結規格；回應欄位僅可作既有超集擴充）。
- 路由分派行為以 `docs/migration/routes.md` 與 `tests/fixtures/public_routes.json`
  凍結基準為準；變更路由 MUST 同步更新守門測試
  （`internal/web/public_route_freeze_test.go`）。
- 前後端契約測試（`tests/fixtures/frontend_api_contract.json`、
  `tests/frontend/markup-contract.ts`、`tests/frontend/sharing_harness.ts`）
  MUST 通過。
- 資料庫 schema 升級 MUST 經啟動時自動遷移（`cmd/vidora/main.go` 的 `store.Apply`
  與 `internal/store/migrations.json`）；MUST NOT 要求使用者手動遷移、
  MUST NOT 新增「跳過遷移」開關，`candidate`／`draining` 角色不執行遷移的
  安全閘門 MUST 保留。
- `AGENTS.md` 既有的產品決策（觀看事件與 AskAI 提問的 90 天管理紀錄不在觀看者
  可見介面揭露；資料庫升級隨容器啟動自動完成）視為本憲法附錄，同等效力。

理由：既有使用者的資料與整合仰賴當前行為；凍結契約與自動遷移是刻意設計的防線，
棕地專案的首要風險是「順手修好」造成的隱性破壞。

## 技術與架構限制

- 後端 MUST 使用 Go（`cmd/vidora`、`internal/`）；前端 MUST 使用 Vue（`frontend/`）。
- 資料庫 MUST 經 `internal/store` 存取，schema 以可重放遷移步驟升級
  （`schema_migrations` 逐版記錄；凍結基準
  `internal/store/testdata/schema_fingerprint.txt`）。
- 部署 MUST 以 Docker 映像交付（`Dockerfile`、`compose.yaml`）；升級 = 換新映像啟動並自動完成 schema 升級。
- JSON 請求／回應 MUST 為 UTF-8；請求主體上限 8 MiB；錯誤回應採統一封套
  （細節見 `docs/migration/contract.md` §1）。

## 開發流程與品質關卡

- 功能開發 MUST 走 SpecKit 流程：specify → plan → tasks → implement，
  每階段產出皆以本憲法執行 Constitution Check。
- 語言關卡：規格、計畫、任務與使用者文件出稿前 MUST 檢查為繁體中文（zh-TW）。
- API 關卡：涉及 API 的計畫 MUST 排程 OAD（OAS v3.2.1）更新任務；
  CI MUST 執行 OAS Schema 驗證與契約測試，未通過不得合併。
- 完成定義：變更標記完成前 MUST 附驗證證據（測試、建置或可重現的驗證步驟），
  「看起來對」不算完成。

## 治理（Governance）

- 本憲法高於其他專案慣例；任何文件與本憲法衝突時以本憲法為準。
  `AGENTS.md` 新增決策 MUST NOT 與本憲法衝突。
- 修憲 MUST 透過 `/speckit-constitution` 更新本文件，並依語意化版本升版：
  MAJOR＝原則刪除或不相容重定義；MINOR＝新增原則或實質擴充；
  PATCH＝措辭澄清。每次修憲 MUST 以 Sync Impact Report 記錄連動更新。
- 合規審查：每次 PR／程式碼審查 MUST 逐項對照核心原則；文件語言與
  OAS v3.2.1 合規為必要關卡，違反即退回。

**Version**: 1.0.1 | **Ratified**: 2026-11-15 | **Last Amended**: 2026-12-16
