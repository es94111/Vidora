# Implementation Plan: 全量資料匯出與匯入

**Branch**: `003-data-export-import`（git: `es94111-data-export-import`） | **Date**: 2026-11-28 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/003-data-export-import/spec.md`

> **語言關卡**：本計畫與所有後續產出 MUST 以繁體中文（zh-TW）撰寫
> （`.specify/memory/constitution.md` 原則 I）。

## Summary

在管理後台「備份復原」區把既有備份基礎建設（`internal/archive` 的加密 `.vdb`
＋安全還原）包成兩條一鍵引導：「完整匯出」＝.vdb＋一份即時產生的
「環境設定與密鑰」清單；「完整匯入」＝上傳→比對→驗證→完整覆蓋還原。
密鑰清單只在下載當下存在，比對只回報「已設定／未設定」，金鑰相符性只以
kek_check 驗證標記證明。

## Constraints

- 不改資料庫 schema（無遷移）、不改 `.vdb` 格式與既有還原契約（棕地凍結契約不可回歸）。
- 密鑰清單不進磁碟、不進資料庫、不進日誌；稽核只記事件。
- 新 API 一律符合 OAS v3.2.1，並通過 openapi conformance／inventory／linkage 凍結關卡。
- 觀看者可見介面不動（AGENTS.md 使用者活動紀錄介面決策）。

## Architecture

- `internal/admin/secrets_manifest.go`（新）：`SecretsManifest()` 組裝（擷取
  `VIDORA_*`／`AWS_*`／`OPENAI_*` 環境鍵、kek_check 以 `VIDORA_KEY_ENCRYPTION_KEY`
  封裝固定驗證值、required／recommended 清單、繁中還原步驟）；
  `CheckSecretsManifest()` 記憶體比對（逐鍵 set／missing，不比對值）。
- `internal/web/admin_secrets.go`（新）＋`admin.go`：`POST /api/admin/backups/secrets-manifest`
  （`EXPORT` 確認、附件串流、`no-store`）與 `.../secrets-manifest/check`（1 MiB 上限、不回顯值）。
- `internal/access/access.go`：兩個路由映射 `backups.write`（預設拒絕模式）。
- `internal/openapi/openapi.yaml`：兩個端點的 OAS v3.2.1 定義。
- `frontend/src/admin-operations.ts`＋`static/admin.css`：兩顆工具列按鈕與
  步驟式精靈對話框；共用 `requireArchiveFile`／`confirmAndRestore` 收斂既有
  上傳驗證與還原確認。
- `README.md`：備份與還原章節補「完整匯出／完整匯入」。

## Testing Strategy

- 單元（`internal/admin/secrets_manifest_test.go`）：組裝、kek_check 產生與
  不符偵測、set／missing／not_in_manifest、缺鍵拒絕、稽核不含內容。
- 路由（`internal/web/admin_routes_test.go`）：權限、`EXPORT` 閘、標頭、
  不回顯密鑰、不儲存上傳內容（資料目錄無新檔、稽核 detail 為空）。
- 前端（`tests/frontend/admin_harness.ts`）：兩條精靈全流程、確認詞拒絕、
  缺鍵警告、密鑰值不渲染。
- 契約：openapi conformance／inventory／linkage 既有測試全數通過。

## Progress Tracking

- [x] Phase 1: 密鑰清單組裝與比對
- [x] Phase 2: 匯出／比對端點與 OpenAPI
- [x] Phase 3: 兩條前端精靈
- [x] Phase 4: 文件與全量驗證
