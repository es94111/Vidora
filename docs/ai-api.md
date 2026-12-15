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

- `vidora.read`：一般使用者唯讀。可讀自己的影片列表、影片、章節、閱讀版、筆記、資料夾與工作狀態。看不到別人的影片（回 404），不能寫入，也不包含 Ask AI。
- `vidora.admin`：只有後台管理員帳號（`VIDORA_ADMIN_EMAILS`、`VIDORA_OPERATOR_EMAILS`、`VIDORA_VIEWER_EMAILS`）能取得。透過 `/api/v1/admin/*` 呼叫後台 `/api/admin/*`，權限和該帳號在後台的權限完全一致（例如 viewer 仍然不能寫入）。每筆非 GET 管理請求都會寫進稽核紀錄（`api.admin_request`）。

非管理員用 OAuth 要求 `vidora.admin` 時，會被自動降為 `vidora.read`。

## 使用個人金鑰

```bash
curl -H "Authorization: Bearer $VIDORA_TOKEN" "$BASE/api/v1/me"
curl -H "Authorization: Bearer $VIDORA_TOKEN" "$BASE/api/v1/videos?limit=20"
curl -H "Authorization: Bearer $VIDORA_TOKEN" "$BASE/api/v1/videos/$VIDEO_ID/reading"
```

列表的 `limit` 為 1 到 200（預設 50），`offset` 最多 100000。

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

工具：`whoami`、`list_videos`、`get_video`、`get_chapters`、`get_reading`、`get_notes`、`list_folders`、`list_jobs`、`get_job`；管理員金鑰另有 `admin_api_request`（標記為具破壞性，用戶端應在執行前向使用者確認）。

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
