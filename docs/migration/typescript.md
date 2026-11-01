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
- 產出物必須與原始碼一起提交，因為部署與 `tests/test_homepage.py` 之類的既有測試
  都直接讀 `static/`，不會先跑 `npm run build`。
- 未轉換的 JavaScript 仍照原來的方式維護，新舊可以並存。

編譯失敗時 `noEmitOnError` 會阻止輸出，因此不會出現「原始碼有錯但 static/ 仍是
舊檔」而誤部署的情況。

## 測試守門

`tests/test_frontend_build.py` 會（在 `frontend/node_modules` 不存在時跳過）：

1. 執行 `tsc --noEmit`，型別檢查必須通過。
2. 編譯到暫存目錄，逐位元組比對 `static/*.js`；不一致即代表有人改了原始碼卻忘了
   重新編譯，或手動改了產出物。
3. 檢查每個 `src/*.ts` 都有對應的產出物，且產出物帶有「請勿手動編輯」標記。
4. 檢查產出物沒有 `import`／`export`／`require`，確保仍是傳統 script。
5. 檢查 `tsconfig.json` 的 `strict`、`noEmitOnError`、`rootDir`、`outDir`、`target`
   沒有被放寬。

## 目前進度

| 檔案 | 完成於 | 備註 |
| --- | --- | --- |
| `home.js` | PR-03 | 管線驗證；舊 `#video=<uuid>` 連結導向 `/workspace#video=…` |
| `timezone.js` | PR-04 | `window.VidoraTime`；含 `timezone_harness.mjs` |
| `history.js` | PR-04 | GET `/api/session`、`/api/user/history`、POST `/auth/logout` |
| `login.js` | PR-04 | Turnstile、429 冷卻、分享連結登入；含 `login_harness.mjs` |
| `update-notice.js` | PR-04 | 版本檢查與播放位置保留；含 `update_notice_harness.mjs` |

其餘 10 個檔案（`app.js`、`share.js`、`player-controls.js` 等）由 PR-05 依計畫書
順序遷移。每次遷移都必須保持載入順序與行為不變，並同步更新對應的 Node harness。

### 轉換時實際需要的型別調整

- 全域介面（`Window.VidoraTime`、`Window.VidoraUpdates`）以 `interface Window` 合併
  宣告，執行期物件形狀不變。
- DOM 查詢用 `document.getElementById(...)!` 直接斷言，缺少節點時的失敗點與原本的
  手寫 JavaScript 相同，不會提前拋錯。
- `new URLSearchParams(new FormData(form))` 在瀏覽器可用，但 `lib.dom` 沒有這個多載，
  以 `as unknown as Record<string, string>` 保留原本的執行期行為。
- `clearTimeout` 在 TS 7 的 DOM 型別不接受 `null`，計時器改以 `undefined` 表示未排程。
