# PR-07：認證、Cookie 與權限管理

本文件是 PR-07 的決策紀錄與實測結果。契約來源是 `vidora/auth.py`、`vidora/access.py`、
`vidora/transport.py`、`vidora/user_sessions.py`、`vidora/login_limits.py`、
`vidora/rate_limits.py` 與 `vidora/login_activity.py`；Go 只重寫實作，不改語意。

## 結論

- **既有 Cookie 不需重新登入**：Go 的 `auth.Manager.ReadSession` 使用同一組
  HMAC-SHA256 規則（`base64url(payload).base64url(sig)`、`VIDORA_SESSION_SECRET`），
  以 Python 簽出的 Cookie 直接餵給 Go 驗證即可通過。黃金樣本 `TestSessionCookiesMatchPython`
  的 `valid` 案例就是 Python 簽發、Go 驗證，簽章驗證失敗會讓整組測試紅燈。
- **撤銷清單是真正的判斷來源**：`valid` 之外另有五個撤銷案例（單一 session、帳號層級在
  同一秒／之後／之前登出）。Python 的規則是 `issued <= revoked_before`，同一秒也算撤銷；
  Go 必須完全相同，否則「登出所有裝置」後仍有一秒鐘的視窗可用。
- **權限矩陣由黃金樣本凍結**：`internal/access` 的 61 組 method＋suffix 對照、五種角色 ×
  30 個 capability 的完整矩陣都逐格比對，新增 capability 卻忘記給角色時測試會直接失敗。
- **傳輸層嚴格失敗**：`internal/transport` 是 `vidora/transport.py` 的完整移植，
  `FromEnv()` 在啟動時驗證設定，`internal/web` 的 middleware 對每個請求先解析
  canonical origin，再決定是否放行；設定錯誤會讓服務起不來，而不是默默信任標頭。
- **限流鍵取自 `Policy.ClientIP`**：只有在營運者明確開啟 `VIDORA_TRUST_PROXY_CLIENT_IP=1`
  且來源是受信任代理時才採用 `X-Forwarded-For`，因此偽造標頭無法規避限流。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/auth/token.go` | `auth.py`（session 部分） | `Config`／`Load`／`Validate`、`Manager`、`CreateSession`、`ReadSession`、`RevokeSession`、`RevokeAccountSessions`、`Fingerprint` |
| `internal/auth/state.go` | `auth.new_state`、`consume_state` | OAuth state cookie，含 TTL 與記憶體內待驗清單 |
| `internal/auth/google.go` | `auth.build_authorization_url`、`exchange_*`、`sign_in_member` | OAuth 授權 URL、代碼交換、白名單成員登入、登入活動寫入 |
| `internal/auth/turnstile.go` | `auth.verify_turnstile` | Cloudflare Turnstile 驗證 |
| `internal/auth/limits.go` | `login_limits.py`、`rate_limits.py` | 登入冷卻與 API 限流（含併發上限、事件記錄、`Prune`） |
| `internal/access/access.go` | `access.py` | 角色、capability、`EndpointCapability`、`MaskedEmail`、`RedactRecords`、`PublicServices` |
| `internal/account/activity.go` | `login_activity.py` | 登入活動紀錄、風險旗標、`Prune` |
| `internal/store/session.go` | `user_sessions.py` 的資料存取 | `user_sessions` 的讀寫與撤銷表查詢 |
| `internal/store/device.go` | `user_sessions.py`（UA／IP 部分） | `CleanUserAgent`、`AgentHash`、`DescribeAgent`、`CleanIP`、`Network` |
| `internal/store/redact.go` | `redact.py`（日誌遮蔽） | `RedactText` 等遮蔽規則 |
| `internal/geoip/geoip.go` | `geoip.py` | 地理定位查詢（風險判斷用） |
| `internal/transport/transport.go` | `transport.py` | `Policy`、`Origin`、`RequestOrigin`、`ClientIP`、`ActivityIP`、`SameOrigin`、`FromEnv`、`ValidateConfig` |
| `internal/web/transport.go` | `server.py` 的 `parse_request`／`end_headers` | 傳輸 middleware、安全性標頭、CSP、登入與 API 限流的 429 回應 |

`internal/access` 之所以獨立成套件，是為了切斷 `auth` 與 `account` 的循環匯入：兩者都需要
角色判斷，但角色判斷不該反過來依賴 session。

## 與 Python 的差異（刻意）

- **沒有任何差異**。所有可觀察行為（Cookie 格式、錯誤訊息、狀態碼、`Retry-After`、
  capability 判定）都以黃金樣本比對，訊息字串沿用 `vidora/server.py` 的原文。
- Go 的 `http.Request` 把 `Host` 放在結構欄位而非標頭 map，`internal/web` 會在呼叫
  `transport.Policy.RequestOrigin` 前補回 `Host`，讓兩邊看到同一個輸入。

## 黃金樣本

`internal/auth/testdata/auth.json`（40,674 bytes）由 `scripts/export_auth.py` 產生，
分成七個區段：

| 區段 | 內容 | 對應測試 |
| --- | --- | --- |
| `session` | 16 個讀取案例、4 個授權 URL、7 個成員登入案例、payload／token／fingerprint | `TestSessionConfigurationMatchesPython`、`TestSessionCookiesMatchPython`、`TestMintedSessionMatchesPython`、`TestAuthorizationURLMatchesPython`、`TestSignInMemberMatchesPython` |
| `capabilities` | 角色、capability 清單、完整矩陣、61 組 endpoint、遮蔽信箱 | `internal/access/golden_test.go` 全部測試 |
| `devices` | 10 組位址、8 組 User-Agent | `TestDevicesMatchPython` |
| `redact` | 12 組日誌遮蔽 | `TestRedactMatchesPython` |
| `login_limits` | 5 組嘗試序列（含冷卻、視窗重置、IPv4-mapped 位址、非法 peer） | `TestLoginLimitsMatchPython` |
| `rate_limits` | 3 組（含併發與停用政策）＋政策 metadata | `TestRateLimitPoliciesMatchPython`、`TestRateLimitsMatchPython` |
| `activity` | 距離、地點標籤、門檻常數 | `internal/account/activity_test.go` |

`session` 區段的 token 由 Python 以固定 `iat`／`exp` 簽發，`jti` 也被固定
（`scripts/export_auth.py` 的 `JTI`）；否則每次執行都會得到不同 token，`--check` 永遠不會通過。

## 驗收對照

| 計畫要求 | 實作 | 證明 |
| --- | --- | --- |
| Google OAuth | `internal/auth/google.go` | `TestAuthorizationURLMatchesPython`、`TestSignInMemberMatchesPython` |
| 登入 Session | `internal/auth/token.go` | `TestSessionCookiesMatchPython`、`TestMintedSessionMatchesPython` |
| Session 撤銷與裝置管理 | `RevokeSession`、`RevokeAccountSessions`、`internal/store/session.go`、`internal/store/device.go` | 五個撤銷案例、`TestDevicesMatchPython` |
| 使用者角色與 Owner 隔離 | `internal/access` | 角色矩陣與 61 組 endpoint |
| CSRF／Same-Origin | `internal/transport.SameOrigin`、`internal/web` middleware | `TestCrossOriginMutationIsRefused` |
| Trusted Proxy／HTTPS Policy | `internal/transport.Policy`、`FromEnv` | `internal/transport/golden_test.go`、`TestTrustedProxyRequestIsAccepted`、`TestUntrustedPeerIsRefused` |
| 登入與 API 限流 | `internal/auth/limits.go`、`internal/web` 的 429 | `TestLoginLimitsMatchPython`、`TestRateLimitsMatchPython`、`TestLoginThrottleMatchesPython`、`TestAPIRateLimitMatchesPython` |

## 執行方式

```bash
PATH=/opt/homebrew/bin:$PATH go test -tags 'sqlite_fts5 sqlite_json1' -count=1 \
  ./internal/auth/ ./internal/access/ ./internal/account/ ./internal/transport/ ./internal/web/
.venv/bin/python scripts/export_auth.py            # 重新產生黃金樣本
.venv/bin/python scripts/export_auth.py --check    # 只檢查是否過期
PATH=/opt/homebrew/bin:$PATH .venv/bin/python -m unittest tests.test_go_auth
```

`tests/test_go_auth.py` 同時守住「fixture 與 Python 同步」與「Go 測試真的跑起來」兩件事：
沒有 Go 工具鏈時它回報 skip，而不是假裝通過。

## 尚未涵蓋

- **登入／登出與裝置管理的 HTTP 路由**：PR-07 完成的是被路由呼叫的層（policy、限流、
  session 讀寫、capability 判定）；`/auth/google`、`/auth/callback`、`/auth/logout`、
  `/api/user/sessions` 等端點隨 PR-11 的管理後台路由一起接上。
- **Turnstile 的線上驗證**：`internal/auth/turnstile.go` 已實作請求與錯誤對應，
  但只用注入的 `http.Client` 做單元測試，不做真實站台驗證。
