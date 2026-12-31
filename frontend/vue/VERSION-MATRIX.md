# Vue 3 遷移工具鏈版本矩陣（P1）

本文件記錄 P1「前端工具鏈、雙建置」的鎖定版本、相容性驗證結論（特別是 TypeScript
7.1.2 相容性）、以及攔截驗證證據。變更工具鏈版本時必須同步更新本文件。

## 1. 鎖定版本

| 項目 | 版本 | 位置 | 說明 |
| --- | --- | --- | --- |
| Node（本地 / CI） | v24.20.0 / 26 | engines `>=24` | 全部工具 engines 相容 Node 24 與 26（見 §4） |
| TypeScript（專案編譯器） | **7.1.2（固定）** | devDependencies `typescript-7`（npm alias） | Go 原生編譯器；legacy 建置、legacy／Node／工具型別檢查使用 |
| TypeScript（經典 API 執行期） | 6.0.3 | devDependencies `typescript` | 供 typescript-eslint 與 vue-tsc，見 §2 |
| Vue | 3.5.48 | dependencies | stable；與 @vue/compiler-sfc 同版 |
| Pinia | 4.1.1 | dependencies | peer `vue ^3.5.11`、`typescript >=5.6.0` 皆滿足 |
| Vite | 8.4.6 | devDependencies | rolldown-based；`build.rolldownOptions`（`rollupOptions` 已 deprecated） |
| @vitejs/plugin-vue | 6.1.2 | devDependencies | peer vite ^5–^8、vue ^3.2.25/^3.6-rc |
| vue-tsc | 3.4.5 | devDependencies | 直接以 TS 6.0.3 執行 SFC 型別檢查（§7） |
| Vitest | 5.1.2 | devDependencies | engines `^22.12 \|\| ^24 \|\| >=26` |
| @vitest/coverage-v8 | 5.1.2 | devDependencies | v8 provider |
| @vue/test-utils | 2.6.0 | devDependencies | peer vue 3.x |
| jsdom | 31.3.0 | devDependencies | engines `^22.22.2 \|\| ^24.15.0 \|\| >=26` |
| ESLint | 10.17.0 | devDependencies | 直接相依 @eslint/js 10.0.1（recommended 規則） |
| eslint-plugin-vue | 10.14.0 | devDependencies | flat/essential + vue-eslint-parser 10.5.1 |
| typescript-eslint | 8.79.0 | devDependencies | 支援 ESLint 10，TS peer 為 `>=4.8.4 <6.1.0` |
| Playwright | 1.66.1 | devDependencies | 瀏覽器自動化工具 |
| @types/node | 26.6.12 | devDependencies | Node 腳本與工具設定型別 |

## 2. TypeScript 版本分工

專案編譯器透過 `typescript-7: npm:typescript@7.1.2` 安裝。legacy 建置與監看、
legacy／Node／工具的型別檢查腳本都直接指向 `typescript-7/bin/tsc`。請執行
package.json 的 npm scripts 來選定專案編譯器。兩個 TypeScript 套件都提供同名
`tsc` bin，直接執行未限定來源的 `tsc` 會交由 npm 決定其路徑。

`typescript@6.0.3` 提供經典編譯器 API。它同時滿足 typescript-eslint 8.79.0
的 TS peer `>=4.8.4 <6.1.0` 與 vue-tsc 3.4.5 所用的 Volar 2.4.35 peer `<7`，所以
兩者可用一般 Node 模組解析載入。lint 使用語法規則，SFC 檢查語意見 §7。

TypeScript 7 的套件入口未提供經典編譯器 API，vue-tsc 仍需 `typescript/lib/*` 與
經典 language-service API。以 TS 7 語意執行 SFC 檢查仍須等穩定工具支援。
Vite 與 Vitest 由建置器轉譯 TypeScript，工具設定則由 TS 7 型別檢查。
Dependabot 暫停直接相依 `typescript` 的主要版本升級；經典 API 的相容性依 §7.3 重新驗證。

## 3. 其他驗證結論

### 3.1 Vite 8 輸出驗證（計畫 4.1、4.2、4.4）

- 輸出 HTML 路徑為 `pages/<name>.html`（已驗證實際輸出；input 物件鍵名只作標籤，
  `check:assets` 強制驗證七頁輸出檔名，workspace = `index.html`）。
- HTML 內資源 URL 一律 `/static/vue/assets/*-<content-hash>.*`（絕對前綴 ✅）。
- manifest 為標準 Vite manifest：key（`pages/<name>.html` 與 chunk 名）→
  `{ file, imports, dynamicImports, css, assets }`（空陣列欄位可省略；`imports`/
  `dynamicImports` 是 manifest key，不是路徑）。
- **已知偏差（已驗證為建置器固定行為）**：Vite 8/rolldown 輸出的 chunk 間參照
  （靜態與 `import()` 動態載入）一律是相對於載入 chunk 的 specifier
  （`import("./LazyProbe-<hash>.js")`），**無法配置成絕對路徑**：
  - `experimental.renderBuiltUrl` 僅影響 asset URL，不影響 chunk specifier（實測）；
  - rolldown 無 `renderDynamicImport` hook（grep node_modules/rolldown 全無此符號）。
  此類 specifier 在瀏覽器一律解析到 `/static/vue/assets/...`（皆在絕對前綴下），
  `check:assets` 以「解析等價」驗收：絕對 specifier 必須帶 `/static/vue/` 前綴；
  相對 specifier 必須解析回 staging 內實際檔案、不得逃出根目錄、不得指向 `.ts`。
- `emptyOutDir` 只作用於 `frontend/.build/vue` staging；**嚴禁**把 outDir 指向
  `../static` 並清空（vite.config.mts 內已註明此危險點）。
- 正式輸出無 `@vite/client`、`/@fs/`、localhost/dev 主機、原始 `.ts` 引用
  （`check:assets` 全部強制檢查）。

### 3.2 lint「故意錯誤必被擋下」驗證（任務項目 7）

在 `frontend/vue/src/pages/HomePage.vue` 暫時加入 `<script setup lang="ts">`：
`const x: any = 1;`，template：`<li v-for="unusedItem in [1, 2]" :key="'probe'">`：

| 注入錯誤 | 攔截者 | 輸出 |
| --- | --- | --- |
| `const x: any`（.vue script） | `npm run lint` | `2:10 error Unexpected any. Specify a different type  @typescript-eslint/no-explicit-any` |
| `const x: any`（.vue script） | `npm run check:no-any` | `frontend/vue/src/pages/HomePage.vue:2: const x: any = 1;`（exit 1） |
| `v-for` 未使用變數（template） | `npm run lint` | `9:18 error 'unusedItem' is defined but never used  vue/no-unused-vars` |
| key 未使用 v-for 變數（template） | `npm run lint` | `9:40 error ... vue/valid-v-for` |

移除注入後 `npm run lint`、`npm run check:no-any` 恢復全綠（`NO_ANY_OK 51 files`）。
template 型別錯誤另由 TS 6 語意的 `npm run typecheck:vue` 攔截（見 §7.2）。

### 3.3 tsconfig 分離

| 檔案 | 範圍 | 說明 |
| --- | --- | --- |
| `tsconfig.json` | `src/**/*.ts` | 既有 legacy classic script 編譯，未擴大 include |
| `tsconfig.node.json` | `../tests/frontend/**/*.ts`、`../scripts/ci/**/*.ts` | 既有 Node 型別檢查；allowlist 型 include，**tests/vue 天然不在其中** |
| `tsconfig.vue.json` | `vue/src/**`（.ts/.vue）、`../tests/vue/**` | moduleResolution `bundler`、strict、noImplicitAny 等價設定 |
| `tsconfig.vite.json` | `vite.config.mts`、`vitest.config.mts` | Vite/Vitest 配置的 Node 型別 |

`tests/vue` 的型別檢查刻意放在 `tsconfig.vue.json`（SFC/瀏覽器語意），不進
`tsconfig.node.json`；由 vue-tsc 執行靜態型別檢查，並由 Vitest 執行行為測試。

### 3.4 Vitest / ESLint 邊界備註

- Vitest root 設在 repo root（`tests/vue` 必須在 module root 內，`/@fs/` 橋接載入
  root 外測試檔會失敗——實測）。`tests/vue` 的 bare import 以精確名稱 alias 導入
  `frontend/node_modules`（repo root 無 node_modules）；新增測試側 runtime 依賴時
  需同步加 alias。
- ESLint flat config 的 base path 是 cwd：`lint` 腳本以 `cd .. && eslint --config
  frontend/eslint.config.mjs frontend/vue tests/vue` 從 repo root 執行，兩棵樹才都
  在 base path 內（config 自動搜尋模式下 base path 是 config 所在目錄，會排除
  `tests/vue`）。lint 範圍刻意不含 legacy `frontend/src`（tsc strict + check:no-any
  既有守門不變），隨遷移階段放寬。

## 4. Node 引擎相容（Node 24 本地 / Node 26 CI）

| 工具 | engines | 24.20.0 | 26 |
| --- | --- | --- | --- |
| vite 8.4.6 | `^20.19.0 \|\| >=22.12.0` | ✅ | ✅ |
| vitest 5.1.2 | `^22.12.0 \|\| ^24.0.0 \|\| >=26.0.0` | ✅ | ✅ |
| jsdom 31.3.0 | `^22.22.2 \|\| ^24.15.0 \|\| >=26.0.0` | ✅ | ✅ |
| eslint 10.17.0 | `^20.19.0 \|\| ^22.13.0 \|\| >=24` | ✅ | ✅ |
| eslint-plugin-vue 10.14.0 | `^18.18.0 \|\| ^20.9.0 \|\| >=21.1.0` | ✅ | ✅ |
| typescript-eslint 8.79.0 | `^18.18.0 \|\| ^20.9.0 \|\| >=21.1.0` | ✅ | ✅ |
| playwright 1.66.1 | `>=20` | ✅ | ✅ |
| typescript 7.1.2 | `>=16.20.0` | ✅ | ✅ |

## 5. 標準驗證命令

```bash
cd frontend
npm run typecheck:legacy   # legacy tsc --noEmit
npm run typecheck:node     # Node 型別（tests/frontend、scripts/ci）
npm run typecheck:tools    # Vite／Vitest 設定型別
npm run check:no-any       # .ts + .vue <script> 禁 any
npm run lint               # ESLint：.ts + .vue script/template
npm run build              # build:legacy → build:vue → check:assets → publish:assets
npm run test:unit -- --run  # Vitest
npm run test:coverage      # v8 涵蓋率報告（骨架）
npm run typecheck:vue      # vue-tsc 使用 TS 6 型別語意（§7）
```

## 6. P2「共用基礎與測試骨架」的歷史決策（W04）

P2 未新增任何依賴（package.json 不變）；以下是新模組的重要設計決定與取捨：

| 決定 | 說明 |
| --- | --- |
| `FetchLike`／`ResponseLike` 結構型別（api/transport.ts） | transport 依賴注入以結構型別描述 fetch（原生 fetch 代入相容），單元測試可注入可控替身，不需要任何測試框架或 DOM 全域。 |
| 錯誤模型為純資料 union（api/errors.ts） | http／network／timeout／cancelled／invalid-response 以 `kind` 判別；取消（AbortError）正規化後永不告警、永不重試（G22）。 |
| 一般重試器只服務安全讀取（api/retry.ts） | 退避 1s/2s/4s/8s 封頂（對齊 app.ts retryDelay）；429 夾在 1–60s 並尊重 payload `retry_after`／Retry-After；`RetryGate` 讓同入口併發共用冷卻並錯開再試。上傳、Ask AI、管理操作一律走 `runOnce`（X11/X13/X29）。 |
| timezone 維持固定偏移（core/time.ts） | 與 legacy timezone.ts 完全一致：Asia/Taipei 顯示固定 UTC+8（Intl 呈現、無 DST）、輸入轉換用固定偏移各轉一次（X18）。此為相容性契約，不是缺陷；若日後改用 IANA 時區須另案評估 X35 回滾相容。 |
| 續播 envelope 維持 legacy 單位（core/updateResume.ts） | `vidora:update-resume:v1` 的 `time` 仍是播放器秒數（currentTime 單位）、`source`／`page` 仍是 SHA-256 64-hex 指紋，保證與 legacy 雙讀相容（X35）；TTL 約 10 分鐘、page／source 驗證不放寬（X27）。 |
| 引擎載入器以 load 事件＋API readiness 雙條件（adapters/engineLoader.ts） | 不依賴 defer／module 偶然時序（X30）；per-document 去重、失敗分 script-error／timeout／api-missing 三類可診斷，失敗後可重試、成功永不重複初始化。 |
| 主題／時區／toast 為頁級 singleton service（composables/*） | 偏好狀態必須活得比單一元件久；factory（`create*Service`）支援注入依賴供測試，`use*()` 回頁級共用實例。theme-boot 最早啟動職責不變（X17）。 |
| 涵蓋率門檻未設 | vitest.config.mts（P1 所有）未加 `coverage.thresholds`；計畫 8.4 的建議值（純邏輯 line ≥ 90%、branch ≥ 85%）待 P0 確認後對新增範圍啟用。`test:coverage` 目前產報告不擋門。 |
| `typecheck:vue` blocker 不變 | P2 當時由 lint、check:no-any 與元件單測補足；現行 vue-tsc 檢查見 §7。 |

標準驗證命令與 §5 相同；P2 起 `npm run test:unit -- --run` 覆蓋 tests/vue/**（core/api/composables/components/adapters/stores 共 19 檔）。

## 7. typecheck:vue（TS 6 檢查器）

`npm run typecheck:vue` 直接執行 `vue-tsc --noEmit -p tsconfig.vue.json`，沿用已核准的
TS 6.0.3 SFC 型別檢查語意。舊 TS 6 啟動器與 lint 的 CJS cache 重導向已移除。

### 7.1 型別解析設定

SFC 與測試的模組解析設定：

- `tsconfig.vue.json` 的 `paths` 加 `"*": ["./node_modules/*", "../node_modules/*"]`
  後備映射——tests/vue 在 repo root 的 `tests/` 下，Node 解析走不到
  `frontend/node_modules`；不搬檔案、不在 repo root 裝依賴。`baseUrl` 因 TS 6
  deprecated（TS5101）不使用，paths 依 tsconfig 相對路徑解析即足夠。
- 三個以 Node API 寫檔案/環境變數的測試（components/viewer-copy、
  sharing-viewer/viewer-copy、sharing/share-form）以檔案層
  `/// <reference types="node" />` + `paths` 的 `"node"` 映射載入 `@types/node`，
  只在該測試明示需求，不放寬全域 `types` 設定。副作用：timer 句柄型別在
  DOM/Node 兩套宣告下必須可攜，`src/captions.ts`、`src/chapters.ts`、
  `src/player-controls.ts` 的 timer 欄位改以 `ReturnType<typeof setTimeout>` 表示。

### 7.2 TS6 檢查語意的限制

- 檢查器是 TS 6.0.3 語意，**不是**專案編譯器 7.1.2 的 Go-native 型別引擎；兩者
  對極端型別案例（條件型別展開、overload 排序）可能有差異。typecheck:vue 綠燈
  是「TS 6 語意下 SFC/測試無型別錯」的證明，不是 7.1.2 的。
- Volar/vue-tsc 對 `<script setup>`＋`defineExpose` 的 exposed 成員可經
  `InstanceType<typeof X>` 取得；`defineComponent`＋`setup` 內 `expose()` 呼叫
  無法被靜態看到（ControlsHost.vue 因此改寫為 `<script setup>`＋`defineExpose`，
  與 CaptionsHost/ChaptersHost 同形）。@vue/test-utils 的 `mount` generics 會丟失
  exposed 成員，測試側以 `InstanceType<typeof X>` 型別斷言讀取（如 keys-panel、
  player-shell 測試的 `panelVm`／`shellVm`）。
- 模板內 `String(x)` 綁 ARIA 屬性（Booleanish）在 vue-tsc 型別下不合格；已改為
  `'true'/'false'` 三元表達式，DOM 輸出（`"true"`／`"false"` 字串）完全不變。
- 驗收證據（B03 負向驗證）：故意在 ShareCaptionBar.vue 模板綁定不存在的
  `missingToggleRef` → `npm run typecheck:vue` 失敗（exit 2，
  `TS2339: Property 'missingToggleRef' does not exist on type '{ prefs: CaptionPreferenceStore; ... }'`）；
  移除後恢復 exit 0 全綠。

### 7.3 切換 TS 7 檢查器的條件

vue-tsc 發布穩定的 TS 7 支援後，依該版本的 peer 需求調整安裝方式，並以 TS 7
重驗 SFC／測試型別和 §7.2 的攔截案例。typescript-eslint 的經典 API 依賴需另行核對。

## 8. 前次依賴盤點紀錄（2026-11-25）

「專案套件全面升級」盤點 registry 並以隔離探針實測後的結論。前端變更僅
`@types/node` 26.6.6 → 26.6.9（devDependencies；package-lock.json 同步重產、
`npm ci` 重現驗證通過；registry 於驗證期間發布 26.6.9，取樣已更新至該版）；
其餘 npm／Go 依賴經查證全部已是最新版本，維持釘版不變。

### 8.1 被 TS 7.0.2 鎖鏈擋住的升級（維持釘版；實測證據）

| 升級 | 重新驗證結論 |
| --- | --- |
| `typescript` 7.0.2 | 仍為最新 stable（`beta` dist-tag 為 7.1.0-beta、`next` 為 7.1.0-dev）；釘版未落後 |
| `vue-tsc` 直跑 TS7 | 未解：vue-tsc 3.3.14 仍最新；`@volar/typescript` 2.4.31（最新）仍宣告 peer `typescript <7` |
| `typescript-eslint` 8.17.0 → 8.74.0 | 未解：硬性 peer `typescript >=4.8.4 <6.1.0` 對上 7.0.2，隔離環境 `npm install` 實測 **ERESOLVE 失敗**（npm 明示需 `--force`／`--legacy-peer-deps`，違反當時的乾淨安裝政策）。其新增的 `@typescript/native` peerOptional 通道只接受 TS 7.1.0-beta／7.1.0-dev（`>=7.1.0-dev.20261009.1 ‖ >=7.1.0-beta <7.1.0-dev`），不含 7.0.2 |
| `eslint` 9.39.5 → 10.15.0 | 未解：typescript-eslint 8.17.0 的 eslint peer（`^8.57.0 ‖ ^9.0.0`）不含 ^10，連鎖依賴上一行。eslint-plugin-vue 10.12.1、vue-eslint-parser 10.4.2 均已宣告支援 `^10`，唯一鎖鏈是 typescript peer。9.39.5 已是 9.x 線最新 |
| `typescript-6` alias | 6.0.3 已是 6.x 線最新（npm-check-updates 建議的 7.0.2 為假陽性：別名必須留在 6.x 供經典 API） |

這次歷史驗證的 lint 鏈會在 `ts-api-utils` 讀取 `ts.TypeFlags` 時失敗，當時以
CJS cache 導向提供經典 TypeScript API。現行工具鏈以 TypeScript 6 提供該 API，
並透過別名執行 TypeScript 7 的編譯命令，細節見 §2。

## 9. npm 安全升級（2026-11-30）

- GitHub Dependabot #2（GHSA-3g3m-2fjr-6pw4）來自
  `@vue/test-utils → js-beautify → glob@13.0.7`。#3（GHSA-g3hv-75wg-m249）
  涵蓋 glob 與 editorconfig 分別帶入的 minimatch 10.2.6，以及
  typescript-estree 帶入的 minimatch 9.0.9。
- typescript-eslint 8.74.0 原生依賴已修復的 minimatch 11.x。js-beautify 2.0.3
  為最新穩定版，原依賴範圍仍停在 glob 13 與 editorconfig 3。只在此父套件下
  覆寫為 glob 15.0.0 和 editorconfig 4.0.2，三條路徑皆解析至 minimatch 11.0.9。
  js-beautify 命令列實測涵蓋路徑萬用字元和 `--editorconfig` 縮排，另以其 HTML
  格式化 API 驗證 Vue 測試工具使用的輸出形式。
- `npm audit --package-lock-only` 從 11 筆中度項目降為 0。升級後的 TypeScript
  工具分工見 §2。前端建置配置改用 `.mts`，以 ESM 形式載入 Vite 設定。

## 10. 套件升級（2026-12-31）

- katex 0.19.6、vite 8.4.6、vue-tsc 3.4.5、typescript-eslint 8.79.0，並更新鎖定檔內的間接套件。
- js-beautify 2.1.0 已原生依賴 glob 15 與 editorconfig 4，移除 §9 的 `overrides`。
- `typescript` 留在 6.0.3，因為 typescript-eslint 8.79.0 的 peer 仍是 `<6.1.0`。編譯由 `typescript-7` 別名執行，已是最新的 7.1.2。
