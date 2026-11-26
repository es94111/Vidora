---
description: "Task list for 首頁改版——一頁式風景首頁"
---

# Tasks: 首頁改版——一頁式風景首頁

**Input**: Design documents from `specs/002-homepage-redesign/`

**Prerequisites**: plan.md、spec.md、research.md、quickstart.md

**Tests**: 行為與結構先寫測試再實作（Vitest、Node harness）；版面與對比無法在
jsdom 驗證，改在實際瀏覽器量測，列於 US3 與 Final Phase。

**Organization**: Tasks are grouped by user story to enable independent implementation and testing of each story.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: Which user story this task belongs to (US1, US2, US3)
- Include exact file paths in descriptions

## Path Conventions

- 舊版殼：`static/home.html`、`static/home.css`；指令碼原始碼 `frontend/src/home.ts`
- Vue 版：`frontend/vue/src/pages/HomePage.vue`、`frontend/vue/src/features/home/`
- 測試：`tests/vue/`（Vitest）、`tests/frontend/`（Node harness）
- 設計文件：`specs/002-homepage-redesign/`

## Phase 1: Setup (Shared Infrastructure)

- [X] T001 確認改動前所有關卡為綠燈並留存紀錄（前端型別檢查三項、`check:no-any`、ESLint、建置、Vitest、前端 harness、`go test ./internal/web/... ./internal/version/...`）

## Phase 2: Foundational (Blocking Prerequisites)

- [X] T002 把首頁樣式改為單一來源：`frontend/vue/src/features/home/home-page.css` 只匯入 `static/home.css`（research R1），並在 `tests/vue/pages/home-page.test.ts` 加上守住這一點的案例
- [X] T003 在 `tests/vue/pages/home-page.test.ts` 新增兩殼比對案例：`static/home.html` 與 `HomePage.vue` 的 `.home-page` 內容逐元素比對標籤、class、id、aria 與文字（先失敗）

## Phase 3: User Story 1 - 一個畫面看完的首頁 (Priority: P1) 🎯 MVP

**Goal**: 首頁只剩頁首、主畫面與頁尾一句話，全部在一個畫面內；風景示意標示為示意畫面。

**Independent Test**: 在桌機與手機開啟首頁：不需捲動、看得到主張與按鈕、沒有產品介紹段落，按鈕進入工作區，舊影片連結仍轉到工作區。

### Tests for User Story 1

- [X] T004 [US1] 改寫 `tests/vue/pages/home-page.test.ts` 的結構案例：只有頁首三個控制項、主標題、引言、主要按鈕、示意畫面的名稱與頁尾一句話；沒有 `h2`、沒有指向已移除段落的連結（FR-001–FR-005、SC-008，先失敗）

### Implementation for User Story 1

- [X] T005 [P] [US1] 新增風景插圖元件 `frontend/vue/src/features/home/HomeScene.vue`（內嵌 SVG：天空、星、太陽、雲、四層山丘、樹、小屋、晨霧；整體 `aria-hidden`）
- [X] T006 [US1] 改寫 `frontend/vue/src/pages/HomePage.vue` 為一頁式結構（跳至主要內容、頁首、主畫面、Ask AI 小卡、字幕與章節進度、頁尾），保留 `ThemeToggle`、`UpdateNoticeBanner` 與 `applyLegacyVideoRedirect`
- [X] T007 [US1] 改寫 `static/home.html` 為相同結構與文案（`<head>` 的載入清單不變），讓 T003 通過
- [X] T008 [US1] 重寫 `static/home.css`：首頁代幣（亮、暗）、縮放單位 `--home-u`、舞台與寬螢幕版面、風景圖層、玻璃面板、字幕與章節進度的靜止狀態（research R2–R4、R7、R9）

**Checkpoint**: 桌機視窗可見完整的一頁式首頁，T003、T004 通過。

## Phase 4: User Story 2 - 畫面跟著滑鼠動 (Priority: P2)

**Goal**: 滑鼠左右移動連動時間、章節、字幕與太陽；往任何方向移動讓遠近景位移、柔光跟隨；停下後靜止。

**Independent Test**: 在有滑鼠的裝置上移動游標，時間、章節、字幕與風景跟著變化；停下後畫面靜止；文字與按鈕位置不變。

### Tests for User Story 2

- [X] T009 [P] [US2] 新增 `tests/vue/features/home-scene-math.test.ts`：章節切換點、時間字串、邊界夾限、緩動收斂（先失敗）
- [X] T010 [P] [US2] 新增 `tests/vue/features/home-pointer-scene.test.ts`：啟用條件、寫入的變數與屬性、忽略觸控、離開與失焦回到中間、迴圈會停、減少動態效果的切換、卸載清理（先失敗）
- [X] T011 [P] [US2] 擴充 `tests/frontend/home-harness.ts`：舊版指令碼以同一組案例驗證章節與時間，並驗證啟用條件與既有的 11 個轉址案例不受影響（先失敗）

### Implementation for User Story 2

- [X] T012 [P] [US2] 新增 `frontend/vue/src/features/home/sceneMath.ts`（純函式）
- [X] T013 [US2] 新增 `frontend/vue/src/features/home/usePointerScene.ts` 並在 `HomePage.vue` 掛到舞台元素
- [X] T014 [US2] 在 `frontend/src/home.ts` 加入舊版殼的滑鼠場景（傳統 script，沒有 `document` 時略過）
- [X] T015 [US2] 在 `static/home.css` 接上狀態：圖層視差、太陽與天色、柔光、進度與播放頭、字幕與章節切換的轉場、滑鼠提示（只在 `data-scene="on"` 且有精確指標時顯示）

**Checkpoint**: 兩個殼的特效行為一致，T009–T011 通過。

## Phase 5: User Story 3 - 各種裝置與偏好都舒適 (Priority: P3)

**Goal**: 手機直橫、平板、超寬螢幕、亮暗主題、觸控、鍵盤、螢幕報讀器與減少動態效果都得到完整、清楚的首頁。

**Independent Test**: 依 quickstart.md 逐項檢視各種視窗與偏好，版面在保證範圍內為一個畫面，文字對比與可點選範圍達標。

### Implementation for User Story 3

- [X] T016 [US3] 在 `static/home.css` 完成其餘版面：手機直式、直式平板、矮畫面兩欄；極小視窗改為上下捲動而不裁切（FR-006–FR-008）
- [X] T017 [US3] 在 `static/home.css` 完成偏好與無障礙：減少動態效果、強制色彩、焦點框、可點選範圍 44 像素、首頁範圍內的共用元件調整（主題切換、標誌、按鈕）
- [X] T018 [US3] 建置後啟動伺服器，分別對 Vue 版與舊版殼執行版面量測（101 種視窗 × 亮暗 × 觸控／滑鼠），修到沒有失敗（SC-001、SC-002、SC-004）
- [X] T019 [US3] 對兩個殼量測實際呈現的文字對比（亮暗、各階版面、靜止狀態與游標六個位置），修到沒有失敗（SC-003）
- [X] T020 [US3] 逐項檢查：減少動態效果、舊版殼停用指令碼、強制色彩、鍵盤順序與焦點框、螢幕報讀器可讀的內容、更新提示不遮住按鈕、亮色偏好的首次繪製、`#video=<uuid>` 轉址、游標停止後畫面靜止（FR-011、FR-013、FR-016–FR-019）

**Checkpoint**: quickstart.md 的檢查全部通過。

## Phase N: Polish & Cross-Cutting Concerns

- [X] T021 [P] 更新 `README.md` 的首頁說明與亮色主題說明、`docs/migration/typescript.md` 的 `home.js` 列
- [X] T022 全部關卡重跑：型別檢查三項、`check:no-any`、ESLint、建置、Vitest、前端 harness、`go test ./...`（SC-007）
- [X] T023 依專案規範與本規格審查整個分支的差異，修正發現的問題
- [X] T024 發版：`VERSION` 與 `internal/version/version.go` 升為 1.103.0，新增 `docs/releases/v1.103.0.md`
- [X] T025 收尾：勾選本檔、更新 `checklists/requirements.md` 的驗證結論、停止本機伺服器並清除暫存檔

## Dependencies & Execution Order

### Phase Dependencies

- Setup（T001）→ Foundational（T002、T003）→ US1 → US2 → US3 → Polish。
- US2 的樣式接線（T015）與 US3 的版面（T016、T017）都改 `static/home.css`，
  依序進行。

### User Story Dependencies

- **US1**：只依賴 Foundational。
- **US2**：依賴 US1 的結構與掛點（`[data-home-stage]`、`[data-home-clock]`）。
- **US3**：依賴 US1、US2；量測必須在兩者完成後進行。

### Within Each User Story

- 測試任務先於實作任務，先確認失敗再實作。
- 兩個殼的結構同時修改，以 T003 的比對案例為準。

### Parallel Opportunities

- T005 與 T008 不同檔案，可並行；T009–T011 三個測試檔可並行；T012 可與
  T010、T011 並行。

## Implementation Strategy

### MVP First (User Story 1 Only)

完成 Phase 1–3 即得到可交付的一頁式首頁（靜止畫面）。

### Incremental Delivery

US1（一頁式）→ US2（滑鼠特效）→ US3（各種裝置與偏好）；每個階段結束都能
獨立驗證。

## Notes

- 版面與對比的量測腳本是開發期工具，不入版控；門檻與手動檢查方式記在
  quickstart.md。
- 不修改 Go 程式、HTTP API、路由與資料庫。
