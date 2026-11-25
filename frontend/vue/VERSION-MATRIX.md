# Vue 3 遷移工具鏈版本矩陣（P1）

本文件記錄 P1「前端工具鏈、雙建置」的鎖定版本、相容性驗證結論（特別是 TypeScript
7.0.2 相容性）、以及攔截驗證證據。變更工具鏈版本時必須同步更新本文件。

## 1. 鎖定版本

| 項目 | 版本 | 位置 | 說明 |
| --- | --- | --- | --- |
| Node（本地 / CI） | v24.20.0 / 26 | engines `>=24` | 全部工具 engines 相容 Node 24 與 26（見 §5） |
| TypeScript（專案編譯器） | **7.0.2（固定）** | devDependencies `typescript` | Go 原生編譯器；tsc CLI、legacy build/typecheck 使用 |
| TypeScript（lint 編譯器執行期） | 6.0.3 | devDependencies `typescript-6`（npm alias） | 僅供 typescript-eslint 鏈解析 TS 語法，見 §3 |
| Vue | 3.5.46 | dependencies | stable；與 @vue/compiler-sfc 同版 |
| Pinia | 4.1.0 | dependencies | peer `vue ^3.5.11`、`typescript >=5.6.0` 皆滿足 |
| Vite | 8.3.8 | devDependencies | rolldown-based；`build.rolldownOptions`（`rollupOptions` 已 deprecated） |
| @vitejs/plugin-vue | 6.0.11 | devDependencies | peer vite ^5–^8、vue ^3.2.25/^3.6-rc |
| vue-tsc | 3.3.14 | devDependencies | **TS 7.0.2 相容 blocker，見 §2**（3.3.14 可安裝成功、2 則 optional-peer 警告已明載 §2.1；執行期仍需 §7 TS6 啟動器） |
| Vitest | 5.1.1 | devDependencies | engines `^22.12 \|\| ^24 \|\| >=26` |
| @vitest/coverage-v8 | 5.1.1 | devDependencies | v8 provider |
| @vue/test-utils | 2.6.0 | devDependencies | peer vue 3.x |
| jsdom | 31.0.1 | devDependencies | engines `^22.22.2 \|\| ^24.15.0 \|\| >=26` |
| ESLint | 9.39.5 | devDependencies | 9.x 線最新；10.x 需 typescript-eslint 硬性 TS `<6.1.0` peer，見 §3 |
| eslint-plugin-vue | 10.12.1 | devDependencies | flat/essential + vue-eslint-parser 10.4.2 |
| typescript-eslint | 8.17.0 | devDependencies | 未設硬性 TS peer 的最後版本，見 §3 |
| Playwright | 1.65.1 | devDependencies | 僅列版本；E2E 配置屬後續任務 |

## 2. TypeScript 7.0.2 相容結論（核心發現）

`typescript@7.0.2` 是 Go 原生編譯器的 npm 包：`"type": "module"`，`exports` 僅有
`. -> lib/version.cjs`（只輸出 `version`）與 `typescript/unstable/*` 新 API。經典
TS compiler API（`ts.createSourceFile`、`ts.TypeFlags`、language service）**不存在
於 `require("typescript")` 的輸出**。任何以經典 API 內省 TS 的工具都無法對 7.0.2
運作。最小重現：

```
$ node -e "const ts=require('typescript'); console.log(Object.keys(ts))"
[ 'version', 'versionMajorMinor' ]
```

| 驗證項目（計畫 3.3） | 結果 |
| --- | --- |
| Node 26 與工具引擎 | ✅ 所選版本 engines 同時涵蓋 Node 24/26（§5） |
| TypeScript 7.0.2 — CLI | ✅ tsc CLI、typecheck:legacy、build:legacy 通過 |
| TypeScript 7.0.2 — SFC 模板檢查 | ❌ **blocker**（vue-tsc，見 §2.1） |
| TypeScript 7.0.2 — Vite 建置 | ✅ 不依賴 TS compiler API（esbuild/rolldown 轉譯） |
| TypeScript 7.0.2 — Vitest | ✅ 通過（esbuild/oxc 轉譯） |
| Vue/compiler 一致性 | ✅ vue 3.5.46 內建同版 @vue/compiler-sfc |
| 建置器配置 API | ✅ 依 Vite 8 驗證 `build.rolldownOptions.input`（非舊 Rollup 教學寫法） |
| 瀏覽器目標 | ✅ `build.target: ['es2020','edge88','firefox78','chrome87','safari14']`（保守設定，計畫 14.2；僅語法轉譯，不含 Web API polyfill） |
| 可重現性 | ✅ package-lock.json 提交、`npm ci` 可重現安裝成功；vue-tsc 3.3.14 的 2 則 optional-peer 警告已明載 §2.1（揭露而非忽略） |

### 2.1 vue-tsc：typecheck:vue blocker（未解）

**結論：目前沒有任何穩定 vue-tsc 版本可在 typescript@7.0.2 上執行 SFC 模板檢查。
`npm run typecheck:vue` 已由 §7 的 TS6 啟動器解開（以 TS 6 語意執行）；但「以
TS 7.0.2 checker 直跑 vue-tsc」仍屬已知 blocker，等待支援 TS 7.0.2 的 vue-tsc
發布後即可恢復直呼叫（見 §7.3）。**

嘗試過的版本與最小重現：

1. `vue-tsc@3.3.14`（最新穩定）→ 依賴 `@volar/typescript@2.4.30`（peer
   `typescript: '<7'`）。初測時安裝即衝突（`peer typescript@"<7" ... Found:
   typescript@7.0.2`）；**2026-11-24 重驗已可安裝成功**：`@volar/typescript@2.4.30`
   與 `2.4.31` 的 TS peer 現為 optional（`peerDependenciesMeta`），npm 解析 exit 0
   （同時 `add vue-tsc 3.3.14` 與 `add typescript 7.0.2`），但會列印 2 則非致命
   `ERESOLVE overriding peer dependency` 警告（`@volar/typescript`、
   `@volar/language-service` 的 `peerOptional typescript '<7'` 對上 7.0.2，npm 以
   override 處理、不失敗）。執行期由 §7 啟動器把整條 Volar 鏈導向 typescript-6
   （6.0.3），實際 checker 版本落在 peer 範圍內，警告無實質影響。安裝全程
   **未使用 `--force`／`--legacy-peer-deps`、無任何降級**（符合 §2.2 政策的「乾淨
   安裝路徑」定義：不需強制旗標即 exit 0、警告全揭露）；`node_modules/vue-tsc/
   node_modules/@volar/typescript` 的巢狀是 vue-tsc 正常相依落點，並非強制覆寫；
   `@volar` 鏈的 `<7` 需求屬 `peerOptional`，執行期由 §7 啟動器導向的 typescript-6
   （6.0.3）落在範圍內、peer 獲得滿足。若採「零警告」的嚴格定義，可回退 3.3.13
   （其 `@volar/typescript@2.4.28` 無 TS peer、安裝零警告）；本專案取捨為保留
   3.3.14（最新穩定）並全揭露警告。
   套件釘版已據此更新為 3.3.14；但其 Volar 鏈仍需經典 `ts.createLanguageService`
   等 API（TS 7.0.2 未提供，同 3.3.13 失敗類別），故執行期仍須 §7 的 TS6 啟動器。

2. `vue-tsc@3.3.13` → `@volar/typescript@2.4.28`（無 TS peer，安裝乾淨）→ 執行即失敗：

   ```
   $ npm run typecheck:vue
   Error [ERR_PACKAGE_PATH_NOT_EXPORTED]: Package subpath './lib/tsc' is not
   defined by "exports" in .../node_modules/typescript/package.json
       at resolveTscPath (.../vue-tsc/index.js:73)
   ```

   即使繞過入口解析，@volar/typescript 需要經典 `ts.createLanguageService` 等 API，
   TS 7.0.2 並未提供（§2 最小重現）。

3. `vue-tsc@3.1.0-alpha.0`／`3.0.7-alpha.x`（alpha）→ 同為 `@volar/typescript@2.4.23`
   經典 API 鏈，屬同一失敗類別。

4. `@vue/language-core@4.0.0-alpha.0–3`（唯一 TS7-aware 線）→ peer
   `typescript: '>=7.1.0-beta'`，需要 **7.1.0-beta**（本專案固定 7.0.2 不滿足），
   且為 alpha、無對應 vue-tsc 發布可搭配。

未採用的「繞道」及其原因（刻意不做，避免暗中降級）：用 npm 把 vue-tsc 鏈導向
typescript 6.0.3 可讓它跑起來，但 SFC 模板型別檢查會以 TS 6 語意核對 TS 7 程式，
等於暗中降級型別檢查（計畫 3.3：暫時 TS 版本調整需另行批准）。故如實標記 blocker。

**風險與後續**：計畫 G03 的「以 TS 7 語意直跑 SFC 模板型別檢查」仍暫缺
（`typecheck:vue` 已由 §7 的 TS6 啟動器先行啟用）。建議監控
vue-tsc / @vue/language-core 4.x 對 TS 7.1 stable 的支援；屆時升級 vue-tsc 並恢復
直呼叫（§7.3）。在此之前，TS 6 語意的 `typecheck:vue`（§7）、lint（§3）與元件
單測是 SFC 的主要防線。

### 2.2 typescript-eslint：以獨立經典 TS 執行期解決

typescript-eslint 全版本都透過 `ts-api-utils` / `typescript-estree` 在載入時內省
經典 TS API，對 TS 7.0.2 一律崩潰（`Cannot read properties of undefined
(reading 'Intrinsic')`）。且：

- `>= 8.18.0`：硬性 peer `typescript: '>=4.8.4 <5.8.0'`（→ `<6.1.0`）→ 與 7.0.2
  安裝即 ERESOLVE；**所有版本含 canary 8.72.3-alpha.3 皆然**。
- `<= 8.17.0`：typescript peer 為 optional 且無版本範圍 → 安裝乾淨，但執行期崩潰。
- npm `overrides` 試圖替 peer 補嵌套版本不會生效（npm 對 peer 邊在父層解析）：
  `npm error peer overridden typescript@"6.0.3" ... Found: typescript@7.0.2`。
  以 `--force` / `--legacy-peer-deps` 掩蓋衝突為明令禁止。

**採用方案**：devDependencies 以 alias 安裝 `typescript-6: npm:typescript@6.0.3`
（typescript-eslint 鏈宣告支援範圍內的經典 API 版本），`eslint.config.mjs` 在載入
鏈之前以 CJS module cache 重導向，使 lint 鏈的 `require("typescript")` 得到該經典
執行期。要點：

- 專案 `typescript` **固定 7.0.2 不變**：tsc、vue-tsc、Vite、Vitest 一律不受影響；
- 無降級、無 `--force`、lint 鏈（typescript-eslint）安裝樹乾淨無 peer 警告（`ts-api-utils@1.4.3` peer
  `typescript >=4.2.0` 本就接受 7.0.2；typescript-eslint 8.17.0 的 TS peer 為 optional）；
- lint 只啟用**語法層**（非 type-aware）規則集，判定語意與解析器的 TS 版本無關；
- 任何依賴 TS 型別系統的 type-aware 規則集在 TS 7.0.2 工具成熟前不啟用。

ESLint 版本連動：ESLint 10 的支援只存在於帶硬性 TS `<6.1.0` peer 的
typescript-eslint 版本，故選 **ESLint 9.39.5**（9.x 線最新、typescript-eslint
8.17.0 peer `^8.57 || ^9` 滿足）。npm 對 9.39.5 有 deprecation 提示（官方建議 10.x），
屬已知取捨；待 TS 7-capable typescript-eslint 出現後一併升 ESLint 10。

**2026-11-24 重驗**：typescript-eslint 8.74.0（含 canary 8.74.1-alpha.0）硬性 peer
`typescript: '>=4.8.4 <6.1.0'` 仍在，與 typescript@7.0.2 組合 npm 乾跑 ERESOLVE；
ESLint 10.15.0 兩條升級路徑皆 ERESOLVE（8.17.0 的 eslint peer 僅到 `^8.57 || ^9`；
8.74.0 鏈則被上述 TS peer 擋下）；eslint 9.x 線最新仍為 9.39.5。維持釘版
8.17.0 + 9.39.5。新生態訊號（待觀察）：typescript-estree 8.74 起新增可選 peer
`@typescript/native`（宣告值為 `npm:typescript@>=7.1.0-beta`）；
`@vue/language-core@4.0.0-alpha.3` peer `typescript: '>=7.1.0-beta'`——TS 7 工具鏈
橋接線瞄準 TS 7.1 beta，但仍無對應 vue-tsc 發布；待 TS 7.1 stable 與
TS7-capable 工具齊備後一併升級三件。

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
  `../static` 並清空（vite.config.ts 內已註明此危險點）。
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
template 型別錯誤的「typecheck 攔截」驗證屬 §2.1 blocker 範圍（vue-tsc 現階段無法
執行）；目前由 lint 的 template 規則與元件單測補位。

### 3.3 tsconfig 分離

| 檔案 | 範圍 | 說明 |
| --- | --- | --- |
| `tsconfig.json` | `src/**/*.ts` | 既有 legacy classic script 編譯，未擴大 include |
| `tsconfig.node.json` | `../tests/frontend/**/*.ts`、`../scripts/ci/**/*.ts` | 既有 Node 型別檢查；allowlist 型 include，**tests/vue 天然不在其中** |
| `tsconfig.vue.json` | `vue/src/**`（.ts/.vue）、`../tests/vue/**` | moduleResolution `bundler`、strict、noImplicitAny 等價設定 |
| `tsconfig.vite.json` | `vite.config.ts`、`vitest.config.mts` | Vite/Vitest 配置的 Node 型別 |

`tests/vue` 的型別檢查刻意放在 `tsconfig.vue.json`（SFC/瀏覽器語意），不進
`tsconfig.node.json`；因 vue-tsc blocker（§2.1），其靜態型別檢查暫時無法執行，
測試仍由 Vitest 執行期驗證。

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
| vite 8.3.8 | `^20.19.0 \|\| >=22.12.0` | ✅ | ✅ |
| vitest 5.1.1 | `^22.12.0 \|\| ^24.0.0 \|\| >=26.0.0` | ✅ | ✅ |
| jsdom 31.0.1 | `^22.22.2 \|\| ^24.15.0 \|\| >=26.0.0` | ✅ | ✅ |
| eslint 9.39.5 | `^20.19.0 \|\| ^22.13.0 \|\| >=24` | ✅ | ✅ |
| eslint-plugin-vue 10.12.1 | `^18.18.0 \|\| ^20.9.0 \|\| >=21.1.0` | ✅ | ✅ |
| typescript-eslint 8.17.0 | `^18.18.0 \|\| ^20.9.0 \|\| >=21.1.0` | ✅ | ✅ |
| playwright 1.65.1 | `>=20` | ✅ | ✅ |
| typescript 7.0.2 | `>=16.20.0` | ✅ | ✅ |

## 5. 標準驗證命令

```bash
cd frontend
npm run typecheck:legacy   # legacy tsc --noEmit
npm run typecheck:node     # Node 型別（tests/frontend、scripts/ci）
npm run check:no-any       # .ts + .vue <script> 禁 any
npm run lint               # ESLint：.ts + .vue script/template
npm run build              # build:legacy → build:vue → check:assets → publish:assets
npm run test:unit -- --run  # Vitest
npm run test:coverage      # v8 涵蓋率報告（骨架）
npm run typecheck:vue      # 經 §7 TS6 啟動器執行（TS 6 語意）；待 vue-tsc 支援 TS 7 後恢復直跑（§7.3）
```

## 6. P2「共用基礎與測試骨架」新增決策（W04）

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
| `typecheck:vue` blocker 不變 | 本批次 SFC 靜態型別檢查仍缺（§2.1）；防線為 lint（script＋template 規則）、check:no-any 與元件行為單測。 |

標準驗證命令與 §5 相同；P2 起 `npm run test:unit -- --run` 覆蓋 tests/vue/**（core/api/composables/components/adapters/stores 共 19 檔）。

## 7. typecheck:vue 啟用（TS6 checker runtime）

§2.1 的 vue-tsc blocker 以**已核准的暫時調整**解開：`typecheck:vue` 不再直呼叫
vue-tsc，改經 `scripts/frontend/vue-tsc-ts6.cjs` 啟動器，讓 vue-tsc 3.3.14 在
TS 6 checker runtime 上執行 SFC 檢查。本調整僅限檢查期；**專案編譯器維持
`typescript@7.0.2` 不變**（tsc CLI、build:legacy、Vite、Vitest 皆照舊，見 §2）。

### 7.1 啟動器機制

`typescript@7.0.2` 的 `require("typescript")` 只輸出 `version`，vue-tsc/Volar 需要
的 `typescript/lib/*` 經典 checker API 不存在（§2）。啟動器在載入 vue-tsc 之前以
`Module._resolveFilename` 攔截模組解析：所有 `typescript`／`typescript/*` 請求改指
向 devDependencies 的 `typescript-6` npm alias（6.0.3，即 `npm:typescript@6.0.3`）。
解析基準錨定在 `frontend/`（alias 在 `frontend/node_modules`，不在啟動器旁）。
package.json 的 `typecheck:vue` → `node ../scripts/frontend/vue-tsc-ts6.cjs --noEmit -p tsconfig.vue.json`。

同批接線（模組解析必要 wiring，非檢查寬鬆）：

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

- 檢查器是 TS 6.0.3 語意，**不是**專案編譯器 7.0.2 的 Go-native 型別引擎；兩者
  對極端型別案例（條件型別展開、overload 排序）可能有差異。typecheck:vue 綠燈
  是「TS 6 語意下 SFC/測試無型別錯」的證明，不是 7.0.2 的。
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

### 7.3 恢復方式

vue-tsc 發布支援 TS 7.0.2 checker 的版本後：把 package.json 的 `typecheck:vue`
改回直呼叫（`vue-tsc --noEmit -p tsconfig.vue.json`），移除
`scripts/frontend/vue-tsc-ts6.cjs` 與 devDependencies 的 `typescript-6` alias
（若 lint 鏈仍需要則保留 alias，見 §3），並回顧本節記錄的 TS6 語意差異項目在
TS 7 檢查器下複驗一次。屆時本節保留為歷史決策記錄並註記恢復版本。

## 8. 依賴升級與工具鏈重新驗證（2026-11-25）

「專案套件全面升級」盤點 registry 並以隔離探針實測後的結論。前端變更僅
`@types/node` 26.6.6 → 26.6.9（devDependencies；package-lock.json 同步重產、
`npm ci` 重現驗證通過；registry 於驗證期間發布 26.6.9，取樣已更新至該版）；
其餘 npm／Go 依賴經查證全部已是最新版本，維持釘版不變。

### 8.1 被 TS 7.0.2 鎖鏈擋住的升級（維持釘版；實測證據）

| 升級 | 重新驗證結論 |
| --- | --- |
| `typescript` 7.0.2 | 仍為最新 stable（`beta` dist-tag 為 7.1.0-beta、`next` 為 7.1.0-dev）；釘版未落後 |
| `vue-tsc` 直跑 TS7（§2.1／§7.3） | 未解：vue-tsc 3.3.14 仍最新；`@volar/typescript` 2.4.31（最新）仍宣告 peer `typescript <7` |
| `typescript-eslint` 8.17.0 → 8.74.0 | 未解：硬性 peer `typescript >=4.8.4 <6.1.0` 對上 7.0.2，隔離環境 `npm install` 實測 **ERESOLVE 失敗**（npm 明示需 `--force`／`--legacy-peer-deps`，違反 §2.2 乾淨安裝政策）。其新增的 `@typescript/native` peerOptional 通道只接受 TS 7.1.0-beta／7.1.0-dev（`>=7.1.0-dev.20261009.1 ‖ >=7.1.0-beta <7.1.0-dev`），不含 7.0.2 |
| `eslint` 9.39.5 → 10.15.0 | 未解：typescript-eslint 8.17.0 的 eslint peer（`^8.57.0 ‖ ^9.0.0`）不含 ^10，連鎖依賴上一行。eslint-plugin-vue 10.12.1、vue-eslint-parser 10.4.2 均已宣告支援 `^10`，唯一鎖鏈是 typescript peer。9.39.5 已是 9.x 線最新 |
| `typescript-6` alias | 6.0.3 已是 6.x 線最新（npm-check-updates 建議的 7.0.2 為假陽性：別名必須留在 6.x 供經典 API） |

反向驗證：以缺少 §3 cache 導向機制的最小設定實測 lint 鏈，如期崩於
`ts-api-utils` 讀取 `ts.TypeFlags`（`Cannot read properties of undefined`），
確認 eslint.config.mjs 的 CJS cache 導向仍是現行 lint 鏈的必要條件且運作正常。

### 8.2 解鎖路徑（記錄供後續，本次不做）

1. 等 typescript-eslint 將 `typescript` peer 放寬至含 7.x 後直接升級；
2. 重構走 TS 7.1.0-beta ＋ `@typescript/native` 通道（依賴 beta 編譯器；需同步
   重構 §7 啟動器與 eslint.config.mjs 的導向機制）；
3. 以 `--force`／`--legacy-peer-deps` 強裝（違 §2.2 政策，不採）。
