# AI 工具 API（/api/v1、/mcp）

Vidora 提供一組給 AI 工具與自動化腳本使用的對外 API，和網頁本身的 `/api/*`（以登入 cookie 驗證）完全分開。網頁 API 不變，對外 API 只接受 Bearer 憑證。完整欄位與回應格式見 `GET /openapi.yaml` 中 `ai-api` 與 `oauth` 兩個 tag。

## 啟用條件

- 必須啟用 Google 登入（多使用者模式）。單人模式下 `/api/v1`、`/mcp`、`/oauth/*` 與 `.well-known` 端點都回 404。
- 訪客（guest）帳號不能建立金鑰，也不能完成 OAuth 授權；帳號被改成訪客或停用後，既有憑證立即失效。
- 使用者「登出所有裝置」、管理員「撤銷工作階段」或停用帳號時，該帳號所有 API 金鑰與 OAuth 授權（含尚未兌換的授權碼）會一起撤銷，之後要重新建立。

## 兩種憑證

| | 個人 API 金鑰（PAT） | OAuth 2.1 |
|---|---|---|
| 適合 | 自己的腳本、Claude Desktop 等可貼金鑰的工具 | 支援 MCP 授權流程的 AI 用戶端 |
| 取得方式 | 工作區「帳號安全」→「API 金鑰」 | 用戶端自動註冊，使用者在同意頁核准 |
| 格式 | `vdr_pat_` + 43 字元 | 存取權杖 `vdr_at_…`（1 小時）、更新權杖 `vdr_rt_…` |
| 有效期 | 預設 90 天、最長 1 年；含管理員權限最長 30 天 | 授權最長 90 天；含管理員權限最長 30 天 |
| 數量 | 每人最多 10 把 | 每個用戶端一組授權 |

共同規則：

- 資料庫只存 SHA-256 雜湊，完整金鑰只在建立當下顯示一次。
- 每把憑證每分鐘最多 60 次請求，超過回 429 與 `Retry-After`。連續驗證失敗也會被節流。
- 金鑰與授權都可以在「帳號安全」頁隨時撤銷，立即生效。金鑰不能用來管理金鑰。
- 回應一律 `Cache-Control: no-store`。

## 權限範圍（scope）

- `vidora.read` 為預設權限。可讀取自己帳號的影片、原檔下載、字幕、筆記、工作、AI 對話及個人辭典。已核發的唯讀憑證也能讀取這些新增項目。更新前請檢查仍有效的授權，撤銷不再信任的連線。
- `vidora.write` 可修改、刪除、移動與分享內容，包含讀取私人分享設定、編輯字幕、個人辭典及語音偏好。這些操作可能改變他人的存取權或觸發通知。開放分享頁 AI 或設定非空的匿名額度還需 `vidora.ai`，關閉 AI 和清除額度只需修改權限。設定本身不會啟動 AI。只有寫入權限的憑證也能取得該次變更的結果。
- `vidora.ai` 必須搭配 `vidora.write` 及每次的使用者同意，才能呼叫可能產生費用的服務。既有唯讀金鑰不會自動得到這兩項權限。
- `vidora.admin`：只有後台管理員帳號（`VIDORA_ADMIN_EMAILS`、`VIDORA_OPERATOR_EMAILS`、`VIDORA_VIEWER_EMAILS`）能取得。透過 `/api/v1/admin/*` 呼叫後台 `/api/admin/*`，權限和該帳號在後台的權限完全一致（例如 viewer 仍然不能寫入）。每筆非 GET 管理請求都會寫進稽核紀錄（`api.admin_request`）。

非管理員授權時會移除 `vidora.admin`，若只申請這一項則改為 `vidora.read`。

## 使用個人金鑰

```bash
curl -H "Authorization: Bearer $VIDORA_TOKEN" "$BASE/api/v1/me"
curl -H "Authorization: Bearer $VIDORA_TOKEN" "$BASE/api/v1/videos?limit=20"
curl -H "Authorization: Bearer $VIDORA_TOKEN" "$BASE/api/v1/videos/$VIDEO_ID/reading"
```

影片及工作列表的 `limit` 為 1 到 200（預設 50），`offset` 最多 100000。

## 個人辭典的讀寫

下列範例只使用個人辭典，不會執行 AI。請先讀取自己的版本號。範例的 `0` 只適用於尚未編輯過的帳號。

```bash
curl -H "Authorization: Bearer $VIDORA_TOKEN" "$BASE/api/v1/dictionaries/transcription"
curl -X POST -H "Authorization: Bearer $VIDORA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"revision":0,"add":"A,B,C > A1"}' "$BASE/api/v1/dictionaries/transcription"
```

路徑最後一段可用 `transcription`（直接替換）或 `proofreading`（依語境建議）。GET 可帶 `q` 搜尋。POST 可同時指定 `remove` 和 `add`，先刪再加，整批成功才會儲存。移除時只填正確詞會移除該組所有錯誤寫法。PUT 用 `text` 和必要的 `revision` 覆寫整本，空字串會清空。請勿用搜尋結果覆寫整本。兩本共用版本號，遇到 409 應保留草稿並重新核對。手動把同一來源詞加入另一本會移動該詞。

## 每次付費操作的確認

先向使用者說明數量、單位與原因，得到當次明確同意才送出。伺服器會核對權限與以下三個欄位，無法獨立確認使用者和用戶端之間的對話。請只授權可信任的用戶端。

| REST 標頭 | MCP 工具參數 | 內容 |
|---|---|---|
| `X-Vidora-AI-Confirmed` | `ai_confirmed` | REST 用字串 `true`，MCP 用布林值 true |
| `X-Vidora-AI-Quantity` | `ai_quantity` | 1 到 10000 的整數，播放清單確認須與 `selected_ids` 的項目數一致 |
| `X-Vidora-AI-Reason` | `ai_reason` | 1 到 300 字的原因，REST 用 URL 查詢字串編碼，MCP 用原文 |

僅帶權限而缺少確認欄位時 REST 回 428，權限不足回 403。MCP 請查工具結果的 `isError`。把標頭加在外層 `/mcp` 請求不能代替工具參數。管理端服務測試、提示詞生成與驗證、工作重試也受此限制。

轉錄、校正、提問、翻譯、章節、閱讀版、語音生成、可能自動處理的網址匯入和通用工作建立都採此規則。上傳媒體與完成續傳只有啟用 `auto_process=1` 或 `true` 時才要求確認。取消工作只需要修改權限，重試須重新取得同意。單項工作可能切片、分輪、分階段或重試，項目數無法限制供應商請求次數或帳單金額。逾時後先查進度，避免重送造成重複費用。這項檢查適用於 Bearer API 和 MCP，網頁本身與分享頁仍沿用各自流程。

## MCP（Streamable HTTP）

端點：`POST $BASE/mcp`，支援協定版本 2025-11-25、2025-06-18、2025-03-26。無狀態、回 JSON，不開 SSE 串流（`GET /mcp` 回 405）。

設定範例（支援遠端 MCP 的用戶端）：

```json
{
  "mcpServers": {
    "vidora": {
      "url": "https://your-vidora.example/mcp",
      "headers": { "Authorization": "Bearer vdr_pat_..." }
    }
  }
}
```

支援 MCP 授權的用戶端可以不填 `headers`：未帶憑證時伺服器回 401，`WWW-Authenticate` 指向 `/.well-known/oauth-protected-resource/mcp`，用戶端再依 RFC 9728 → RFC 8414 → 動態註冊（RFC 7591）→ 授權碼＋PKCE 完成登入。

### 查找及呼叫

- 常用查詢有 `whoami`、`list_videos`、`get_video`、`get_chapters`、`get_reading`、`get_notes`、`list_folders`、`list_jobs`、`get_job`。
- 用 `find_api` 搜尋用途、方法或路徑，例如 `{"query":"筆記","method":"POST"}`。回傳工具名稱、路徑範本、權限、請求及回應格式。每次最多 10 筆、64 KiB。再用 `api_request` 帶入實際 ID，`query` 是字串值物件，`body` 是 JSON。管理員使用 `admin_api_request`，工具路徑為 `/api/admin/...`，REST 路徑為 `/api/v1/admin/...`。
- 辭典可直接使用 `get_dictionary` 和 `change_dictionary`。兩者都需指定 `kind`，後者另傳 `add` 或 `remove`，建議附上剛讀取的 `revision`。
- [一般操作清單](../internal/web/library_routes.txt)每行是一種方法與路徑。路徑的 `/api/` 替換為 `/api/v1/` 即可供 Bearer 使用。`json` 表示同時支援 MCP，`rest` 表示檔案或影音傳輸僅走 HTTP。管理端 CSV 匯出也要用 REST。大型 JSON 超過 MCP 回應上限時請改用 REST，寫入可能已完成。
- 完整欄位請讀取 `/openapi.yaml` 的 `x-vidora-scope`、`x-vidora-mcp`、`x-vidora-paid` 與 `x-vidora-paid-when`。登入、裝置、金鑰、OAuth 授權管理、分享觀看者與瀏覽器本機操作有自己的驗證流程，未開放一般工具代操作。

## OAuth 2.1 細節

- 中繼資料：`/.well-known/oauth-authorization-server`、`/.well-known/oauth-protected-resource`（及 `/mcp` 版本）。
- 只接受公開用戶端（`token_endpoint_auth_method: none`），必須使用 PKCE S256，不支援 implicit 與 password grant。
- `redirect_uri` 必須事先註冊並完全相符：https、本機迴路 http（`127.0.0.1`、`[::1]`、`localhost`，連接埠可變），或 App 自訂 scheme。`javascript:`、`data:`、`file:` 等一律拒絕。
- 授權碼 60 秒內有效且只能用一次。同一個授權碼在 10 分鐘內被再次使用時，第一次換到的權杖會一併撤銷。更新權杖每次使用都會輪替，舊的更新權杖被重用時，整組授權立即撤銷。
- 授權回應帶 `iss`（RFC 9207），權杖綁定 `resource`（RFC 8707）。
- 同意頁有 CSP、禁止被嵌入，並綁定登入工作階段；別的工作階段拿到 request id 也無法核准。

## 操作紀錄

- 每一次已驗證身分的 `/api/v1` 與 `/mcp` 呼叫（含讀取、被拒絕的工具呼叫）都會記錄：時間、帳號、金鑰 ID 或 OAuth 應用程式 ID、動作、對象路徑、操作結果狀態碼（MCP 以操作結果為準，可能與 HTTP 回應不同）與 IP。不保存回應內容。
- 使用者可以在工作區「帳號安全」→「我的操作紀錄」看到自己的紀錄；完整管理員可以在後台「使用者活動紀錄」以「AI 工具操作」類型篩選。
- 紀錄保留 90 天。`GET /api/user/activity` 只接受登入後的網頁工作階段，API 金鑰不能讀取自己的操作紀錄。

## 已知限制

- 瀏覽器內的跨網域 JavaScript 用戶端不能直接呼叫（未開 CORS）。
- 速率限制在單一程序記憶體內計算；多個實例並行時，每個實例各自計算。
- `vidora.admin` 權限很大，請只交給可信任的工具，並保持較短的有效期。
