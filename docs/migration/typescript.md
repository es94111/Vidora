# TypeScript 編譯流程（PR-03）

本文件記錄 PR-03 建立的建置管線。目標是在**不改動 HTML Script 載入方式、不引入
bundler 或框架**的前提下，讓前端原始碼逐步從手寫 JavaScript 換成 TypeScript。

## 管線

```text
frontend/src/<name>.ts  --tsc-->  static/<name>.js   （由瀏覽器直接載入）
```

- `tsc` 是唯一的建置工具；沒有 Webpack、Vite、Babel，也沒有 `package.json` 的
  runtime 依賴。
- `rootDir` 為 `frontend/src`、`outDir` 為 `static`，因此 `src/home.ts` 一定產出
  `static/home.js`，檔名與既有 `<script src>` 一致。
- 產出物維持**傳統 script**（非 ES module）。原因是 HTML 目前以多個 `<script>`
  標籤依序載入，改成 module 會改變執行時機與全域可見度；ES Modules 留待後續
  PR 評估。
- TypeScript 版本固定為 `7.0.2`（`package.json` 無 `^`），避免不同機器編出不同
  結果。

## 指令

```bash
cd frontend
npm ci          # 依 package-lock.json 安裝（CI 與新環境用）
npm run build   # 編譯並覆寫 static/*.js
npm run typecheck
npm run watch   # 開發時持續編譯
```

## 產出物政策

`static/` 底下凡是從 TypeScript 編譯而來的檔案都是**產出物**：

- 不得手動編輯；要改就改 `frontend/src/<name>.ts` 再 `npm run build`。
- 原始碼第一行固定帶著 `由 frontend/src/<name>.ts 編譯產生 static/<name>.js；
  請勿手動編輯 static/<name>.js。`，`removeComments` 保持關閉，確保這段標記會留
  在產出物裡。
- 產物**不入版控**（`.gitignore` 的 `/static/*.js`，2026-11-03 起）：Docker 映像在
  建置階段編譯，CI 先 `npm run build` 再跑 harness 與建置映像；本地開發在 `go run`
  前先 `cd frontend && npm ci && npm run build`。缺少產物時伺服器仍會啟動，但頁面
  只會有靜態內容，`tests/frontend/run-all.ts` 會快速失敗並提示建置指令。
- 沒有未轉換的 JavaScript：前端原始碼、Node 端測試與 CI 腳本全為 TypeScript，
  git 倉庫內唯一的 `.js` 只會是本機建置出來、被 `.gitignore` 排除的產物。

編譯失敗時 `noEmitOnError` 會阻止輸出，因此不會出現「原始碼有錯但 static/ 仍是
舊檔」而誤部署的情況。

## 測試守門

舊 `tests/test_frontend_build.py` 的守門已隨 PR-13 的 Python 移除一併退場，現在由
`.github/workflows/ci.yml` 的前端工作接手：

1. `npm run typecheck`（`tsc --noEmit`）與 `npm run typecheck:node`（`tests/frontend`、
   `scripts/ci` 的 Node 端 TypeScript），型別檢查必須通過。
2. `npm run check:no-any`（`scripts/ci/check-no-any.ts`）確保明示 `any` 不會回流。
3. `npm run build` 在同一工作流程內先產生 `static/*.js`，harness 直接執行剛建置的
   產物（產物不入版控，不存在「提交內容與編譯結果不一致」的問題）。
4. `node tests/frontend/run-all.ts` 在 DOM stub 中實際執行 `static/` 的程式碼，
   18 項 harness 逐項印出預期標記才算通過。

產出物必須仍是傳統 script（不得有 `import`／`export`／`require`，D-07），目前以原始碼
不寫模組語法維持；`tsconfig.json` 的 `strict`、`noEmitOnError`、`rootDir`、`outDir`、
`target` 是刻意的管線保證，見上方「管線」。

## 目前進度

| 檔案 | 完成於 | 備註 |
| --- | --- | --- |
| `home.js` | PR-03 | 管線驗證；舊 `#video=<uuid>` 連結導向 `/workspace#video=…`；首頁的滑鼠場景（時間、章節、遠近景與柔光，與 Vue 版共用 `tests/frontend/fixtures/home-scene.json`）；含 `home-harness.ts` |
| `timezone.js` | PR-04 | `window.VidoraTime`；含 `timezone_harness.ts` |
| `history.js` | PR-04 | GET `/api/session`、`/api/user/history`、POST `/auth/logout` |
| `login.js` | PR-04 | Turnstile、429 冷卻、分享連結登入；含 `login_harness.ts` |
| `update-notice.js` | PR-04 | 版本檢查與播放位置保留；含 `update_notice_harness.ts` |
| `player-controls.js` | PR-05a | 播放／暫停、拖曳、鍵盤與畫質控制 |
| `watch-activity.js` | PR-05a | 觀看事件上報；`VidoraWatch` |
| `chapters.js` | PR-05a | 章節列表與捲動跟隨；含 `chapters_harness.ts` |
| `captions.js` | PR-05b | 字幕排版與雙語顯示；`VidoraCaptions` |
| `share-manager.js` | PR-05b | 分享連結管理；`VidoraSharing` |
| `share.js` | PR-05b | 分享頁播放器與 Ask AI；含 `sharing_harness.ts` |
| `admin-operations.js` | PR-05c | 管理員列表操作、分頁、定價編輯器 |
| `admin-updates.js` | PR-05c | 版本與更新流程面板 |
| `admin.js` | PR-05c | 管理員外殼；含 `admin_harness.ts` |
| `app.js` | PR-05d | 工作區主程式（約 6,100 行）；含 `harness.ts`、`streaming_harness.ts` |

至此 `static/` 底下每一支腳本都有對應的 `frontend/src/*.ts` 原始檔，PR-05 完成。

### 收官狀態（2026-11-03）

- 強型別化完成：`frontend/src`、`tests/frontend`、`scripts/ci` 的明示 `any` 全數以
  真實型別取代（遷移計畫書 v1.7），`npm run check:no-any` 防止回歸。
- 倉庫內已無手寫 JavaScript：`.github/workflows/docker-publish.yml`、
  `container-security.yml` 內嵌的 `node -e` 片段改寫為 `scripts/ci/docker-config-init.ts`
  （與 `docker-credential-store.ts`、`check-no-any.ts` 一樣由 Node 26 型別剝離直接執行，
  輸出與原片段逐位元組等價）。
- 唯一剩下的 JavaScript 是 `static/*.js` 編譯產物——瀏覽器只能執行 JavaScript，HTML
  以傳統 `<script>` 載入，原始碼一律是 `frontend/src/*.ts`。Go 測試與
  `internal/downloader/testdata` 內的 JS 字樣是測試字串常數（fixture），不是程式碼。
- 編譯產物已移出版控（2026-11-03，`.gitignore` 的 `/static/*.js`）：git 倉庫內零
  `.js` 檔，JavaScript 只在建置產物與執行期存在。

### 轉換時實際需要的型別調整

- 全域介面（`Window.VidoraTime`、`Window.VidoraUpdates`）以 `interface Window` 合併
  宣告，執行期物件形狀不變。
- DOM 查詢用 `document.getElementById(...)!` 直接斷言，缺少節點時的失敗點與原本的
  手寫 JavaScript 相同，不會提前拋錯。
- `new URLSearchParams(new FormData(form))` 在瀏覽器可用，但 `lib.dom` 沒有這個多載，
  以 `as unknown as Record<string, string>` 保留原本的執行期行為。
- `clearTimeout` 在 TS 7 的 DOM 型別不接受 `null`，計時器改以 `undefined` 表示未排程。

### PR-05 的過渡期型別政策

PR-05 的目標是**只換語言、不改行為**，所以沒有趁機替既有資料流補上完整模型。實際
做法是先把「編譯器看得懂但形狀還不確定」的地方放寬成 `any`，讓編譯輸出與原本的
手寫 JavaScript 逐 token 相同，之後再由 PR-06 之後的資料層 PR 逐步收斂。

- `$` 一律是 `(selector: any): any => document.querySelector(selector)`。若不這樣寫，
  所有 `$("#x").value` 都會因為 `Element` 沒有 `value` 而失敗，等於被迫在數百處加
  斷言。
- 模組層狀態物件（`state`、`adminState`）標為 `any`。它們的鍵在整支檔案中不斷被
  條件式增刪，逐鍵宣告只會製造維護負擔，等介面穩定後再收斂。
- 以執行期字串索引的 lookup 表（`SECTIONS`、`JOB_KIND_LABELS`、`CAPTION_FORMAT_LABELS`
  等）標為 `any`，避免為了 `as keyof typeof` 而改動呼叫端。
- `catch (error)` 一律寫成 `catch (error: any)`。TypeScript 7 的 `useUnknownInCatchVariables`
  會把 catch 參數推成 `unknown`，但既有程式碼大量直接讀 `error.payload`／`error.status`，
  改成 `unknown` 等於要求每一處都先做型別收斂。
- 參數若原本沒有預設值就不要加上預設值。`param?: any` 會被抹除，`param: any = null`
  則會在產出物插入 `= null` 並把 `undefined` 變成 `null`，是會改變行為的假等價。
- 需要 `!`／`as any`／泛型引數的地方優先選用會被抹除的寫法（`document.querySelector<HTMLElement>(...)`、
  `event.target!`、`new Map<any, any>()`），避免為了型別而讓產出物多出執行期程式碼。

### 全域命名衝撞

轉換後所有 classic script 共用同一個 TypeScript 全域作用域，但瀏覽器端仍是「每個
頁面只載入自己那幾支腳本」。因此出現兩類刻意的不一致：

- 真正會撞名且必須改的：`admin.js` 的 `$`、`notify`、`closeDialog` 改成 `$admin`、
  `notifyAdmin`、`closeAdminDialog`，因為 `app.js` 保留了原名。`app.js` 的 `$` 被
  harness 以裸名求值，不能改。
- 不會同時載入卻仍撞名的：`app.ts` 與 `admin.ts` 都有 `bootstrap`，兩個頁面各用一份。
  兩邊以 `@ts-expect-error` 加上說明標示這是刻意的同名宣告，執行期介面與原本相同。

改名前務必確認不是誤傷字面量：`$` 換成 `$admin` 時，用字串取代會連正則表達式的行尾
錨點（`/^\d+$/`）一起改掉，導致驗證靜默失效。改名後要檢查
`grep '\$admin' | grep -v '\$admin('` 是否只剩預期位置。

### 縮排不再是穩定介面

`tsc` 以 4 空白縮排輸出，與原本手寫的 2 空白不同。任何以「縮排字串」切片 `static/`
原始碼的測試都會失去意義，PR-05 期間已把 `tests/test_frontend_contract.py` 的字幕
堆疊檢查改成括號配對。要斷言原始碼結構時，請用括號配對或 token 比對，不要依賴縮排。

## Node 端 TypeScript（`tests/frontend/` 與 `scripts/`）

`static/` 之外的手寫 JavaScript——`tests/frontend/` 全部 16 支（15 支 harness／契約測試
與彙整入口 `run-all.ts`）以及 `scripts/ci/docker-credential-store.ts`——已全部改寫成
TypeScript。型別政策與 PR-05 相同：只加會被抹除的標註、動態形狀保留 `any`、執行期
輸出與原本逐位元組一致。

- **執行不需要建置**：harness 由 Node 22.18+（23.6 起預設）的內建型別剝離直接執行
  `.ts`；CI 與文件固定 Node 26。TypeScript 仍只負責型別檢查與瀏覽器端編譯，
  不引入 bundler 或 runtime 依賴。
- **型別檢查**：`npm run typecheck:node`（`frontend/tsconfig.node.json`，`strict` +
  `noEmit`）。沿用 `frontend/` 單一 npm 安裝；`typescript` 固定 `7.0.2`（npm
  `latest`），`@types/node` 固定完整版本。
- **語法限制**：只使用可抹除語法（型別註解、`as`、泛型參數、`!`）。禁止 `enum`、
  `namespace`、參數預設值、參數屬性；不得以 `@ts-ignore`／`@ts-nocheck` 繞過檢查。
  參數原本沒有預設值就不要補預設值（同 PR-05 原則）。這條限制只適用於
  Node 型別剝離直接執行的檔案（`tests/frontend/` 與 `scripts/ci/`）；`tests/vue/`
  由 Vitest 轉譯並以 `typecheck:vue` 檢查，沿用一般 TypeScript 語法。
- **`run-all.ts` 仍是唯一測試入口**，逐支 spawn `node <harness>.ts`，成功時印出
  `FRONTEND_HARNESS_SUITE_OK 18`；CI 以 `npm run typecheck:node` 加在建置之前守門。
- **Docker credential helper**：工作流程把 `docker-credential-store.ts` 與一個名為
  `docker-credential-osxkeychain` 的 sh 啟動 wrapper（`exec node docker-credential-store.ts "$@"`）
  一起放進 PATH；`actions/setup-node` 固定 Node 26，確保執行環境具備型別剝離能力，
  不依賴 runner 自裝的舊版 node。
