# Specification Analysis Report — API 符合 OpenAPI Specification v3.2.1

**分析日期**: 2026-11-15（第 2 輪，完整三產物分析） | **範圍**: spec.md、plan.md、tasks.md、constitution
**模式**: 唯讀分析（不修改任何產物）；報告依使用者指定存檔為 `analyze-01.md`（覆寫第 1 輪報告；前輪修正紀錄見文末附錄）

## Findings

| ID | Category | Severity | Location(s) | Summary | Recommendation |
|----|----------|----------|-------------|---------|----------------|
| C3 | Underspecification | MEDIUM | spec.md:L91（US2 情境 3）；tasks.md:T018；contracts/oad-contract.md:L53 | 一致性關卡 (c) 設計為「契約實例＋授權級別**抽樣**」，但 US2 驗收敘述暗示任何端點行為變更（未同步描述）皆被偵測——保證強度與驗收敘述有落差 | 把抽樣升級為「每端點至少一筆驗證實例」（擴充 `tests/fixtures/frontend_api_contract.json` 或由端點清單產生合成實例）；或於 US2 情境 3 明載抽樣強度與例外 |
| F3 | Inconsistency | LOW | plan.md:L93 | 原始碼樹僅列 `internal/web/*_openapi_test.go`，漏列 T006 的 handler 檔 `internal/web/openapi_doc.go` | 於樹中補列該檔（一行） |
| A2 | Duplication | LOW（資訊性） | spec.md（Clarifications／FR-009／Edge Cases／Assumptions） | 「同源單一事實來源」決策四處重述——前輪已裁定為刻意追溯設計並已互引 | 維持現狀 |

（前輪 B1、B2、B3、C1、C2、E1、F1、F2、A1 已修復並經本輪複核不再成立；無新 CRITICAL／HIGH。）

## Coverage Summary Table

| Requirement Key | Has Task? | Task IDs | Notes |
|-----------------|-----------|----------|-------|
| FR-001 | 是 | T001, T016 | openapi: "3.2.1"＋官方 schema 驗證 |
| FR-002 | 是 | T004, T008–T012, T017, T019 | 全端點覆蓋＋排除規則 |
| FR-003 | 是 | T013 | 含 `x-vidora-auth-level` |
| FR-004 | 是 | T010, T011 | 串流 200/206、原始二進位上傳 |
| FR-005 | 是 | T016, T017, T018, T020, T021 | 三關卡＋CI＋負向驗證 |
| FR-006 | 是 | T023, T024 | 非破壞性＋提報清單＋零回歸 |
| FR-007 | 是 | T017, T023 | 關卡攔漏＋流程文件 |
| FR-008 | 是 | T015 | 閉鎖欄位清單 |
| FR-009 | 是 | T006, T007, T025 | 公開端點＋同源驗證 |
| FR-010 | 是 | T014 | 11 功能域範例＋錯誤封套兩型 |
| SC-001 | 是 | T017 | 覆蓋雙向零缺口 |
| SC-002 | 是 | T016, T020, T021 | 官方驗證 100%＋阻擋 |
| SC-003 | 是 | T024 | 全量回歸 0 回歸 |

（SC-004 為成果指標不計入點算；其衡量協定已補（前輪 B2），演練任務 T027 對應。）

## Constitution Alignment Issues

**無**。原則 I（zh-TW）、原則 II（OAS v3.2.1＋官方驗證入 CI）、原則 III（棕地不可回歸）
於 spec／plan／tasks 三產物逐項一致：**PASS ×3**。

## Unmapped Tasks

**無孤兒任務**。支援性任務映射：T002/T003/T005→FR-001/002；T022→FR-005b；
T026→FR-008；T027→SC-004；T028→FR-005。

## Metrics

- Total Requirements: **13**（FR×10＋SC×3）
- Total Tasks: **28**（Setup 3／Foundational 4／US1 9／US2 6／US3 3／Final 3）
- Coverage %: **100%**（13/13）
- Ambiguity Count: **0**
- Duplication Count: **1**（資訊性，已裁定接受）
- Critical Issues Count: **0**（憲法違規 0）

## Next Actions

1. 無 CRITICAL／HIGH——**可進行 `/speckit.implement`**（MVP＝US1：T001–T016）。
2. 建議於實作 US2 前處理 **C3**（一致性關卡升級為「每端點至少一實例」），
   讓 US2 驗收敘述與保證強度一致。
3. **F3** 一行修補可於實作時順手完成。

---

## 附錄：前輪 Remediation Log（2026-11-15 第 1 輪，使用者核准全數修復）

E1（tasks.md 產生，28 任務）✅｜B2（SC-004 衡量協定）✅｜B1（FR-008 閉鎖欄位清單）✅｜
B3（tag↔功能域對照表）✅｜C1（`x-vidora-auth-level`）✅｜A1（FR-005a 互引）✅｜
A2（接受現狀）✅｜C2（差異說明定位）✅｜F1（pin 版本單一來源）✅｜F2（術語統一）✅

### 第 2 輪修正（使用者核准：「幫我修復全部錯誤」）

C3 ✅ 一致性關卡升級為「每端點至少一筆驗證實例＋授權級別四級各一實測」
（tasks.md T018、contracts §3(c)、data-model 三處同步）｜
F3 ✅ plan.md 原始碼樹補列 `internal/web/openapi_doc.go`｜A2 ✅ 維持現狀。
修正後指標：Coverage 100%、Ambiguity 0、Duplication 0（實質）、
CRITICAL 0、憲法違規 0。
