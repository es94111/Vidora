# Implementation Plan: 首頁改版——一頁式風景首頁

**Branch**: `002-homepage-redesign`（git: `es94111-homepage-redesign-814`） | **Date**: 2026-11-26 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/002-homepage-redesign/spec.md`

> **語言關卡**：本計畫與所有後續產出 MUST 以繁體中文（zh-TW）撰寫
> （`.specify/memory/constitution.md` 原則 I）。

## Summary

把首頁從一長頁的產品介紹改成一個畫面：一幅風景（一堂課暫停的那一格）、
一句主張、一個進入工作區的按鈕，底部是雙語字幕與章節進度的示意。滑鼠左右
移動像在拖動這堂課的進度，往任何方向移動則讓遠近景位移、柔光跟隨。

做法（依據見 [research.md](./research.md)）：

- 兩個首頁殼（Vue 版與舊版）用同一份結構與文案，樣式只有一份
  `static/home.css`，Vue 版以 `@import` 引用（R1）。
- 整個畫面建立在一個只屬於首頁的縮放單位 `--home-u` 上，分四階版面；
  放不下時改為上下捲動，不裁切（R2）。
- 風景是內嵌 SVG，依舞台高度縮放、往兩側延伸（R3）；文字後面的晨霧／暮色
  是對齊內容欄的獨立元素（R4）。
- 特效由一個會自己停下的 `requestAnimationFrame` 迴圈驅動，只寫 CSS 變數、
  一個屬性與時間文字；樣式只動 `transform`／`opacity`（R5）。
- 靜止的中間狀態寫在 CSS 與標記裡，觸控、減少動態效果、沒有指令碼都看到
  同一個畫面（R8）。

## Technical Context

**Language/Version**: TypeScript 7.0.2（前端，`vue-tsc` 以 TypeScript 6.0.3 檢查 SFC）；Go 1.27（後端，本次不修改，只跑回歸）

**Primary Dependencies**: Vue 3.5.46、Pinia 4.1.0、Vite 8.3.8（CSS 經 Lightning CSS 轉譯與壓縮）；不新增任何相依套件

**Storage**: N/A（不讀寫任何資料；主題偏好沿用既有的 `localStorage`）

**Testing**: Vitest 5.1.1 + @vue/test-utils 2.6.0 + jsdom（`tests/vue/`）；Node 原生執行的 harness（`tests/frontend/`）；Go `go test`（`internal/web` 的頁面殼與公開路由回歸）；版面與對比以無頭 Chrome 對實際頁面量測（[quickstart.md](./quickstart.md)）

**Target Platform**: 瀏覽器。建置目標 es2020／Edge 88／Firefox 78／Chrome 87／Safari 14；舊版殼的 CSS 與指令碼不經建置工具，必須原樣可執行

**Project Type**: Web application（Go 伺服器送出兩種前端頁面殼）

**Performance Goals**: 特效在下一個畫格開始回應，游標停止後 1 秒內完全靜止（SC-005）；每格只寫入固定數量的 CSS 變數，不觸發版面重排

**Constraints**: CSP 為 `default-src 'self'`，插圖只能內嵌 SVG，不載入外部資源；不新增 HTTP 請求（SC-006）；公開路由與舊版頁面契約不變

**Scale/Scope**: 一個頁面、兩個殼、一份樣式；檔案清單見下方 Project Structure

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

固定關卡（`.specify/memory/constitution.md`）：

- [x] 規格、計畫、任務與使用者文件皆以繁體中文（zh-TW）撰寫（原則 I）
- [x] 涉及 API 的變更包含 OAS v3.2.1 描述文件更新並通過官方 Schema 驗證（原則 II）
  ——本次不新增、不修改任何 HTTP API；`GET /` 仍回傳首頁 HTML，
  `internal/openapi/openapi.yaml` 不需變更
- [x] 既有行為與凍結契約（`docs/migration/contract.md`、`tests/fixtures/`）無回歸（原則 III）
  ——路由、回應標頭、`#video=<uuid>` 轉址、主題切換與更新提示都不變；由
  `internal/web` 的公開路由與頁面殼測試、`tests/frontend/markup-contract.ts`
  與既有 Vitest 案例守住

Phase 1 設計後重新檢查：三項皆維持通過，沒有需要說明的例外。

## Project Structure

### Documentation (this feature)

```text
specs/002-homepage-redesign/
├── spec.md              # 規格
├── plan.md              # 本檔
├── research.md          # Phase 0：設計決策與依據
├── quickstart.md        # Phase 1：驗證方式
├── checklists/
│   └── requirements.md  # 規格品質檢查
└── tasks.md             # Phase 2：任務清單
```

本功能沒有資料實體，也沒有對外介面，所以不產生 `data-model.md` 與
`contracts/`；標記、樣式與指令碼之間的約定記在下方「介面約定」。

### Source Code (repository root)

```text
static/
├── home.html                      # 舊版殼：改寫為一頁式結構
├── home.css                       # 首頁唯一的樣式（重寫）
└── home.js                        # 由 frontend/src/home.ts 編譯（不入版控）

frontend/
├── src/
│   └── home.ts                    # 舊版指令碼：轉址 + 滑鼠場景
└── vue/src/
    ├── pages/HomePage.vue         # Vue 版頁面：改寫為一頁式結構
    ├── components/ThemeToggle.vue # 只修正圖示左下光芒的方向（與舊版殼一致）
    └── features/home/
        ├── HomeScene.vue          # 新增：風景插圖（純標記）
        ├── sceneMath.ts           # 新增：章節、時間、緩動的純函式
        ├── usePointerScene.ts     # 新增：把游標位置寫到舞台元素
        ├── homeRedirect.ts        # 不變
        └── home-page.css          # 改為匯入 static/home.css

tests/
├── vue/
│   ├── pages/home-page.test.ts            # 改寫結構案例；新增兩殼比對
│   └── features/
│       ├── home-scene-math.test.ts        # 新增
│       └── home-pointer-scene.test.ts     # 新增
└── frontend/
    ├── home-harness.ts                    # 擴充：舊版指令碼的滑鼠場景
    └── fixtures/home-scene.json           # 新增：兩殼共用的時間、章節與柔光靜止點案例

README.md、docs/migration/typescript.md    # 首頁說明更新
VERSION、internal/version/version.go、docs/releases/v1.103.0.md  # 發版
```

**Structure Decision**: 沿用既有的前端配置——舊版殼在 `static/`、其指令碼
原始碼在 `frontend/src/`、Vue 版在 `frontend/vue/src/`，頁面專屬程式放在
`features/home/`。不新增目錄層級，也不動 Go 程式。

## 介面約定

標記、樣式與指令碼靠下列掛點合作；兩個殼必須一致。

| 掛點 | 所在 | 由誰寫 | 用途 |
|---|---|---|---|
| `.home-page` | 舊版 `<body>`、Vue 版最外層 `<div>` | 標記 | 首頁代幣與縮放單位 `--home-u` 的作用範圍 |
| `[data-home-stage]` | 舞台元素 | 標記 | 指令碼寫入狀態的唯一元素 |
| `data-chapter="0…3"` | 舞台元素 | 標記預設 `2`，指令碼更新 | 顯示哪一則字幕、哪個章節為目前章節 |
| `data-scene="on"` | 舞台元素 | 指令碼 | 特效已啟用；滑鼠提示只在此時顯示 |
| `--home-px`、`--home-py` | 舞台元素 | 指令碼 | 游標位置，−1…1（中心為 0） |
| `--home-cx`、`--home-cy` | 舞台元素 | 指令碼 | 柔光相對於靜止位置的位移（px） |
| `--home-t` | 舞台元素 | 指令碼 | 進度 0…1（預設 `.5`） |
| `[data-home-clock]` | 時間文字 | 標記預設 `09:20`，指令碼更新 | 目前時間 |
| `[data-home-halo]` | 柔光元素（風景之中） | 標記 | 指令碼讀取它由樣式決定的靜止位置，算出 `--home-cx`、`--home-cy` |

靜止狀態（沒有指令碼、觸控、減少動態效果）就是標記與 CSS 的預設值：
第 3 章、09:20、進度一半。

特效的行為：

- 只回應滑鼠與觸控筆（忽略 `pointerType === "touch"`）。
- 目標值在 `pointermove` 時更新；每個畫格向目標靠近，全部到位後停止迴圈。
- `pointerleave`（離開文件）、視窗 `blur` 時目標回到中間。
- `prefers-reduced-motion` 開啟時不啟用；使用中切換時立即啟用或停用並回到
  靜止狀態。
- 卸載（Vue）時移除所有監聽並取消排定的畫格。

章節與時間的算法（兩個殼各實作一份，共用同一組測試案例）：

- 進度 = 游標在舞台上的水平位置：第一個像素為 0、最後一個像素為 1
  （`(x − 左緣) ÷ (寬 − 1)`，超出範圍時夾限），所以游標在最右邊就是 18:40。
  垂直方向同樣以第一與最後一個像素為兩端，轉成 −1…1。
- 秒數 = `round(進度 × 1120)`（總長 18:40）；時間顯示為 `mm:ss`。
- 章節 = 起點（0、280、560、840 秒）不超過該秒數的最後一章。時間與章節用
  同一個秒數，在章節交界不會互相矛盾。
- 緩動 = 以經過時間計算的指數趨近（時間常數 100 毫秒）；差距在 0.002 個
  單位或 0.5 像素以內就直接到位。

## 版面分階

| 階 | 條件 | 版面 |
|---|---|---|
| 手機直式 | 預設 | 上文下景；章節只顯示時間；寬度 359 像素以下不顯示總長；滑鼠提示為膠囊 |
| 直式平板／較窄的視窗 | 寬 ≥ 700 | 同上，字級放大，章節顯示標題 |
| 寬螢幕 | 寬 ≥ 1000 且寬高比 ≥ 5:4 | 左文、右上 Ask AI 小卡、進度橫跨底部；滑鼠提示為純文字 |
| 矮畫面 | 寬 ≥ 600 且（高 ≤ 580 且寬高比 ≥ 5:4，或高 ≤ 500） | 左文右景兩欄；隱藏滑鼠提示、小卡與章節標題；更新提示不超過右欄寬度（R10） |

一個畫面的保證範圍：寬 ≥ 600 且高 ≥ 360，或寬 ≥ 320 且高 ≥ 568（FR-006）。

## 驗證策略

1. **先寫測試**：算法、指標場景、頁面結構與兩殼比對（Vitest）；舊版指令碼
   （Node harness）。
2. **既有關卡**：型別檢查、`check:no-any`、ESLint、建置、Vitest 全部、
   前端 harness 全部、`go test ./...`。
3. **實際頁面**：啟動伺服器，分別以 Vue 版與舊版殼量測版面（101 種視窗 ×
   亮暗 × 觸控／滑鼠）與實際呈現的對比（靜止狀態與游標六個位置）；另外
   逐項檢查減少動態效果、沒有指令碼、強制色彩、鍵盤順序、更新提示不遮住
   按鈕、舊影片連結轉址。

## Complexity Tracking

Constitution Check 沒有違反項目，本節不適用。
