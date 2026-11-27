---
description: "Task list for 全量資料匯出與匯入"
---

# Tasks: 全量資料匯出與匯入

**Input**: Design documents from `specs/003-data-export-import/`

**Prerequisites**: plan.md、spec.md

**Tests**: 行為先寫測試再實作；Go 以既有表驅動風格，前端以 admin_harness 實機流程驗證。

**Organization**: Tasks are grouped by user story to enable independent implementation and testing of each story.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: Which user story this task belongs to (US1, US2, US3)

## Phase 1: 密鑰清單核心（US1 基礎）✅ 完成

- [x] T001 `internal/admin/secrets_manifest.go`：`SecretsManifest()` 組裝（環境擷取、required 條件、kek_check）
- [x] T002 同檔：`MarshalSecretsManifest()` 與繁中還原步驟
- [x] T003 同檔：`CheckSecretsManifest()`（set／missing／not_in_manifest、kek_check 驗證、不回顯值）
- [x] T004 `internal/admin/secrets_manifest_test.go`：組裝、round-trip、缺鍵、kek 不符、拒絕外來格式、稽核不含內容

## Phase 2: API 與契約（US2 基礎、US3）✅ 完成

- [x] T005 [P] `internal/web/admin_secrets.go`：匯出（EXPORT 閘、附件串流、稽核事件）與比對端點
- [x] T006 [P] `internal/web/admin.go`：路由派發、payload 上限、附件回應
- [x] T007 [P] `internal/access/access.go`：`backups.secrets-manifest*` → `backups.write`
- [x] T008 [P] `internal/openapi/openapi.yaml`：OAS v3.2.1 兩端點定義
- [x] T009 `internal/web/admin_routes_test.go`：權限、確認閘、標頭、不回顯、不儲存上傳內容

## Phase 3: 前端精靈（US1、US2）✅ 完成

- [x] T010 [P] `static/admin.css`：精靈步驟樣式
- [x] T011 `frontend/src/admin-operations.ts`：共用 `requireArchiveFile`／`confirmAndRestore`
- [x] T012 同檔：「完整匯出」四步精靈（建/選備份、下載 .vdb、EXPORT 下載清單、完成清單含 S3 警告）
- [x] T013 同檔：「完整匯入」四步精靈（上傳、比對、驗證、RESTORE 完整覆蓋還原）
- [x] T014 `tests/frontend/admin_harness.ts`：mock 端點＋兩條精靈流程、確認詞拒絕、缺鍵警告、密鑰值不渲染

## Phase 4: 文件與驗證（US3）✅ 完成

- [x] T015 `README.md`：備份與還原章節補完整匯出／匯入、保存責任、S3 限制、換機器順序
- [x] T016 全量驗證：`go test -tags 'sqlite_fts5 sqlite_json1' ./...`、`go vet`、`npm run check:no-any`、`node tests/frontend/run-all.ts`

## Final Phase ✅ 完成

- [x] T017 兩軸 Code Review（Standards／Spec）修復至乾淨
