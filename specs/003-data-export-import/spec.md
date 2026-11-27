# Feature Specification: 全量資料匯出與匯入

**Feature Branch**: `003-data-export-import`（git: `es94111-data-export-import`）

**Created**: 2026-11-28

**Status**: Implemented（本 trio 於實作完成後回溯補齊，對應 Code Review 關卡的 SpecKit 流程要求）

**Input**: User description: "我要在網頁上新增，我要把所有資料匯出的功能，包含資料庫、影片、所有的使用者資料設定等等。然後我要新增一個匯入功能，就是把我剛剛匯出的資料再匯入進去"

> **語言關卡**：本規格書 MUST 以繁體中文（zh-TW）撰寫（`.specify/memory/constitution.md`
> 原則 I）。涉及 HTTP API 的需求 MUST 對應 OpenAPI Specification v3.2.1 描述文件
> （原則 II），既有行為 MUST NOT 回歸（原則 III）。

## Clarifications

### Session 2026-11-27

> 現況勘察發現管理後台已有「備份復原」基礎建設（加密 `.vdb`＝資料庫＋本機媒體，
> 附下載、上傳、驗證、還原），但環境密鑰刻意不含於 `.vdb`。使用者回答下列問題。

- Q: 功能放在哪裡？ → A: 強化管理後台既有「備份復原」區，加一鍵「完整匯出／完整匯入」引導流程
- Q: 匯出檔案要包含什麼？ → A: 匯出時額外產生一份「環境設定與密鑰」清單（含 VIDORA_DATABASE_KEY 等），讓新機器能完整還原
- Q: 匯入時要怎麼處理現有資料？ → A: 完整覆蓋還原（與現有還原相同：先建復原點，再整份取代）

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 完整匯出：把所有資料帶走（Priority: P1）

管理員要把整套部署（資料庫、影片、所有使用者資料設定）帶到另一台機器。
他打開管理後台「備份復原」，用「完整匯出」精靈依序完成：建立或選擇備份、
下載加密 `.vdb`、輸入 `EXPORT` 確認後下載「環境設定與密鑰」清單、對照完成清單。

**Why this priority**: 沒有匯出就沒有遷移；這是使用者需求的第一半。

**Acceptance Scenarios**:

1. **Given** 管理員在「備份復原」區， **When** 點擊「完整匯出」， **Then** 開啟四步引導：建立或選擇備份、下載 .vdb、下載環境設定與密鑰清單、完成清單。
2. **Given** 匯出精靈， **When** 建立新備份， **Then** 背景建立完成後自動帶入選擇，可下載 `.vdb`（內容含資料庫與本機媒體）。
3. **Given** 匯出精靈步驟 3， **When** 確認欄未輸入大寫 `EXPORT`， **Then** 拒絕下載且不發出任何請求；輸入 `EXPORT` 才下載 `vidora-secrets.json`。
4. **Given** 下載密鑰清單， **Then** 清單含 VIDORA_DATABASE_KEY、VIDORA_KEY_ENCRYPTION_KEY 等還原所需環境變數明文、kek_check 驗證標記與還原步驟；伺服器不保存清單、不寫入日誌，稽核只記錄事件不含內容。
5. **Given** S3 儲存模式， **Then** 精靈明確警告物件不在 `.vdb` 內需另行備份（完成清單亦載明）。

### User Story 2 - 完整匯入：把資料完整帶回（Priority: P1）

管理員在新機器把匯出的資料完整匯入。他用「完整匯入」精靈依序完成：上傳 `.vdb`、
（選用）上傳清單比對環境、驗證備份、輸入 `RESTORE` 執行完整覆蓋還原。

**Why this priority**: 匯出的對應半；兩者合起來才完成「匯出後再匯入」的需求。

**Acceptance Scenarios**:

1. **Given** 管理員在「備份復原」區， **When** 點擊「完整匯入」， **Then** 開啟四步引導：上傳 .vdb、（選用）比對環境設定與密鑰清單、驗證備份完整性、完整覆蓋還原。
2. **Given** 匯入精靈步驟 1， **When** 選擇非 `.vdb` 檔， **Then** 瀏覽器端拒絕且不送出請求；上傳 `.vdb` 則串流上傳並自動驗證登錄。
3. **Given** 匯入精靈步驟 2， **When** 上傳清單並比對， **Then** 逐鍵回報「已設定／未設定」（不比對、不回顯任何密鑰值），kek_check 驗證 VIDORA_KEY_ENCRYPTION_KEY 是否相符，並列出清單未含的環境鍵名；處理只在記憶體進行、不保存上傳內容。
4. **Given** 匯入精靈步驟 4， **When** 確認欄未輸入大寫 `RESTORE` 或未勾選密鑰分開管理確認， **Then** 拒絕還原；兩者齊備再經二次確認後，以目標備份完整覆蓋還原（先建 `restore-rollback-*` 復原點）。
5. **Given** 還原中途服務停止， **Then** 下次啟動自動回滾未完成的還原（沿用既有安全還原契約）。

### User Story 3 - 權限、安全與文件（Priority: P2）

只有部署管理員能使用；密鑰清單的產生與比對不得在伺服器留下任何痕跡；
README 以繁體中文說明流程與保存責任。

**Acceptance Scenarios**:

1. **Given** 非管理員角色， **Then** 兩個新端點皆拒絕（403）。
2. **Given** 密鑰清單下載與比對， **Then** 回應標頭 `no-store`，日誌與稽核不含密鑰值。
3. **Given** README， **Then** 說明完整匯出／匯入步驟、密鑰清單敏感性、S3 限制與換機器還原順序。

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: 管理後台「備份復原」區 MUST 提供「完整匯出」與「完整匯入」引導流程，含既有逐列操作。
- **FR-002**: 匯出 MUST 以既有加密 `.vdb` 涵蓋資料庫與本機媒體，並另以即時組裝的 `vidora-secrets.json` 提供環境設定與密鑰清單（含 `VIDORA_DATABASE_KEY`、`VIDORA_KEY_ENCRYPTION_KEY`、`VIDORA_SESSION_SECRET` 等）與 kek_check 驗證標記。
- **FR-003**: 密鑰清單下載 MUST 要求輸入 `EXPORT` 明確確認、`backups.write` 權限；伺服器 MUST NOT 落盤或記錄清單內容；稽核 MUST 只記錄事件。
- **FR-004**: 匯入 MUST 為完整覆蓋還原：上傳驗證、（選用）環境比對、驗證、輸入 `RESTORE` 確認後整份取代，並沿用既有復原點與中斷回滾機制。
- **FR-005**: 環境比對 MUST 只回報名稱與「已設定／未設定」，不得比對或回顯密鑰值；金鑰相符性 MUST 只以 kek_check 驗證；上傳內容 MUST NOT 被保存。
- **FR-006**: 新增 API MUST 記載於 OpenAPI v3.2.1 描述文件並通過既有凍結關卡。
- **FR-007**: 文件與介面文字 MUST 以繁體中文；觀看者可見介面 MUST NOT 引入任何新的揭露文字（AGENTS.md 使用者活動紀錄介面決策）。

### Key Entities

- **備份封存（.vdb）**：加密封裝的 SQLCipher 資料庫一致性副本＋本機媒體＋manifest。
- **環境設定與密鑰清單（vidora-secrets.json）**：還原所需環境變數明文＋kek_check＋還原步驟；只在下載當下存在。
- **比對結果**：逐鍵狀態（已設定／未設定／清單未含）、kek_check 狀態、清單未含的環境鍵名。

## Success Criteria *(mandatory)*

- **SC-001**: 管理員能在單一流程內取得還原新機器所需的全部檔案（`.vdb`＋密鑰清單）。
- **SC-002**: 依清單設定環境後，新機器能以「完整匯入」還原至與原部署一致的狀態。
- **SC-003**: 任何請求、日誌、稽核與磁碟上都找不到密鑰清單內容（僅下載回應瞬間存在）。

## Assumptions

- 部署維持既有外部密鑰邊界：`.vdb` 不含密鑰（既有安全設計，不可回歸）；「完整」以 `.vdb`＋清單兩件式達成。
- 合併匯入不在範圍（依 Clarifications 只做完整覆蓋還原）。
- S3 物件的搬移由部署端負責，介面只負責明確警告。
