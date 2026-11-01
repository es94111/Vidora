# PR-08：對外分享與觀看授權

本文件是 PR-08 的決策紀錄與實測結果。契約來源是 `vidora/sharing.py`（864 行）、
`vidora/share_ai.py` 與 `vidora/share_routes.py`；Go 只重寫實作，不改語意。

## 結論

- **一次交易只發一張授權**：`max_views=1` 的連結在併發開啟時最多核發一次。
  `OpenView` 在 `BEGIN IMMEDIATE` 對應的交易內重讀 `view_count`，只有仍在容量內才
  `INSERT share_views` 並遞增 `view_count`；八個 goroutine 同時開啟的測試
  （`TestConcurrentOpenOfOneViewLinkIssuesExactlyOneGrant`）驗證只有一個成功。
- **設定變更會立刻作廢既有授權**：`Update` 在非「名稱／次數上限」的變更時把
  `share_views.expires_at` 壓成 `now`，因此改密碼或改白名單後，先前拿到的 cookie
  下一個請求就失效（`errViewInvalid`，401）。純外觀變更（label、max_views）則保留授權，
  避免只是改個名字就把觀看者踢出去。
- **授權不得比連結本身活得久**：`OpenView` 取 `expires = min(now + VIEW_TTL, share.expires_at)`，
  測試 `TestGrantNeverOutlivesTheLink` 證明續期不會繞過連結的到期時間。
- **撤銷與到期是即時的**：`Revoke`／`AdminRevoke` 寫入 `revoked_at` 並清掉
  `share_challenges`；`assertActive` 在每個讀取點重算狀態，不依賴任何快取。
- **分享者的帳號狀態會傳染給連結**：`ownerAllowed` 呼叫 `account.AllowedWithin`，
  被停權或移出部署的帳號，其所有連結一律回「這個分享連結已無法使用。」
- **AI 次數是配額而非旗標**：`RequireOpen` 逐項回 403／429，匿名上限用完回 429，
  `SpendAnonymous` 只在同一交易內計數，避免併發請求吃到同一份配額。

## 分層與檔案

| 檔案 | 對應 Python | 內容 |
| --- | --- | --- |
| `internal/share/share.go` | `sharing.py` 的狀態機 | `Share`、`SelectShare`、`Status`、`statusMessage`、`Enabled`、`ownerAllowed`、`assertActive`、`payload`、`changeSummary`、`changeHistory`、`folderVideos`、`findShare`、`lookup` |
| `internal/share/service.go` | `create_share`、`list_shares`、`update_share`、`revoke_share`、`update_selection`、`admin_revoke_share` | `Service`、`Scope`、`Create`、`List`、`Update`、`UpdateSelection`、`Revoke`、`AdminRevoke`、`transaction` |
| `internal/share/settings.go` | `_settings`、`_expiry`、`_email`、`_boolean` | `Settings`、`SettingsFromPayload`、`parseExpiry`、`normaliseEmails` |
| `internal/share/token.go` | `_share_token`、`_hash`、`_password_hash`、`_password_matches`、`_masked_email`、`_email` | `Token`、`TokenShareID`、`HashValue`、`NewPasswordHash`、`PasswordMatches`、`MaskedEmail`、常數 |
| `internal/share/view.go` | `open_view`、`authorized_view`、`folder_view`、`authorized_video`、`share_info`、`share_is_folder`、`chapter_view_payload`、`_limits`、`_access_limit`、`create_google_identity`、`read_google_identity` | `OpenView`、`AuthorizedView`、`FolderView`、`Info`、`RequestCode` |
| `internal/share/ai.go` | `share_ai.py` | `ValidateAIPayload`、`normaliseAI`、`PolicyFor`、`UpdateAI`、`RequireOpen`、`SpendAnonymous`、`Cancel` |
| `internal/share/folder.go` | `notify_folder_changes` | `NotifyFolderChanges`、`changeIDs`、`recipientList`、`SetMailer` |
| `internal/share/mail.go` | `_smtp_config`、`_send_mail` | `SMTPConfig`、`EmailAvailable`、`Send` |
| `internal/share/errors.go` | `ShareError` | `Error`、`StatusOf`、狀態常數 |
| `internal/share/db.go` | 共用資料存取 | `querier`、`row`、`queryRows`、`queryOne`、`textOf`、`intOf` |
| `internal/store/chapter.go` | `chapters.py` 的讀取面 | `LatestChapters`、`GetChapters` |
| `internal/account/audit.go` | `admin._audit` | `Audit`（含 `store.Redact`） |

## 與 Python 的差異（刻意）

- **交易內的所有檢查都吃呼叫端的連線**：`vidora/db.py` 的 SQLCipher 連線是
  `SetMaxOpenConns(1)`，而 Python 的 `sqlite3` 單連線允許交易內再讀。Go 若在
  `s.transaction` 內呼叫 `s.store.DB()` 會向池子要第二條連線而**死鎖**。
  因此 `account.AllowedWithin`、`s.ownerAllowed(ctx, db, …)` 與
  `s.assertActive(ctx, db, …)` 都接受 `querier`，交易內一律傳 `tx`。
  這是移植特有的 bug，不是契約差異，已在 `TestOpeningALinkIssuesOneGrant` 等測試中固定。
- **`MaskedEmail` 對格式錯誤的輸入回空字串**：Python 會拋 `ShareError(400)`，
  Go 回 `""` 讓呼叫端決定；管理介面本來就只餵已驗證的位址。
- **`AdminRevoke` 用 `share.Error`**：Python 拋 `admin.AdminError(403/404)`，
  Go 目前還沒有 `internal/admin`（PR-11），所以先沿用分享層的錯誤型別，
  狀態碼與訊息完全相同，PR-11 接線時直接對應。
- **`SettingsFromPayload(nil, …)` 仍回 400**：`null` 主體不是「用預設值」而是客戶端錯誤，
  黃金樣本 `empty_payload_is_not_an_object` 固定了這個判斷。

## 黃金樣本

`internal/share/testdata/share.json`（26,937 bytes）由 `scripts/export_share.py` 產生，
分成七個區段：

| 區段 | 內容 | 對應測試 |
| --- | --- | --- |
| `constants` | `VIEW_TTL`、`HISTORY_DAYS`、`PASSWORD_ITERATIONS`、`TOKEN_PATTERN`、`SETTINGS_FIELDS` | `TestConstantsMatchPython` |
| `settings` | 35 組設定驗證（含沿用既有值、清除密碼、到期時間格式、白名單排序去重） | `TestSettingsMatchPython` |
| `status` | 15 組連結狀態（撤銷、到期、來源變更、次數用盡、資料夾封存、`capacity=false`） | `TestStatusMatchesPython` |
| `password` | 9 組雜湊比對（含錯字、空密碼、亂序前綴、迭代次數不足、非 PBKDF2） | `TestPasswordFixtures` |
| `tokens` | 3 組 token ↔ UUID 對應 | `TestTokenDerivationMatchesPython`、`TestStatusMessages` |
| `emails` | 4 組位址正規化 | `TestEmailMatchesPython` |
| `masks` | 5 組遮蔽結果 | `TestMaskedEmailMatchesPython` |

`scripts/export_share.py` 凍結三件事，否則 `--check` 永遠不會通過：
`sharing.time`（`NOW = 1700000000`）、`secrets.token_hex`（固定 salt
`00112233445566778899aabbccddeeff`）與 `VIDORA_SESSION_SECRET`（40 個 `s`）。

`password_exact_minimum` 這個案例無法逐字比對：`NewPasswordHash` 每次用新的隨機 salt，
所以 Go 測試改成「payload 帶非空密碼時只驗證 `PasswordMatches`，再把期望雜湊覆蓋回去
比較其餘欄位」。這保留了「雜湊格式正確」的保證，同時不強迫 Go 產生固定 salt。

## 資料庫情境測試

`internal/share/scenario_test.go` 有 26 個測試，跑在真正遷移過的 SQLCipher 資料庫上
（不是 mock），因為這一層的契約幾乎都跟交易邊界有關。

| 測試 | 證明的行為 |
| --- | --- |
| `TestOpeningALinkIssuesOneGrant` | 開連結只發一張授權、`view_count` 只加一、來源標題不外洩 |
| `TestGrantNeverOutlivesTheLink` | 續期不會超過連結到期時間 |
| `TestExhaustedLinkKeepsExistingGrantsButIssuesNoNewOnes` | 次數用盡後舊授權仍可用，但不再核發新授權 |
| `TestConcurrentOpenOfOneViewLinkIssuesExactlyOneGrant` | 八個併發開啟只有一個成功（`max_views=1`） |
| `TestRevocationAndExpiryAreImmediate` | 撤銷與到期在下一個請求就生效 |
| `TestPasswordChangeInvalidatesExistingGrants` | 改密碼會作廢既有授權 |
| `TestAllowlistChangeInvalidatesExistingGrants` | 改白名單會作廢既有授權 |
| `TestCosmeticChangeKeepsGrantsUsable` | 只改名稱不會踢掉觀看者 |
| `TestUpdateRejectsAStaleSettingsRevision` | 設定版本不符回 409，不覆蓋別人的變更 |
| `TestSourceChangeInvalidatesTheLink` | 換掉媒體檔案後舊連結失效 |
| `TestFolderShareSelectsOnlyOwnPlayableVideos` | 資料夾分享只露出自己擁有且可播放的影片 |
| `TestFolderSelectionEditsAreImmediate` | 調整選取立刻反映在觀看清單 |
| `TestUpdateSelectionRejectsAStaleContentRevision` | 內容版本不符回 409 |
| `TestFolderSelectionRejectsInvalidVideos` | 別人的影片與重複清單都被拒絕 |
| `TestAnonymousAIPolicy` | AI 配額逐次遞減且不跨連結共用 |
| `TestUpdateAIRequiresTheCurrentRevision` | AI 設定版本不符回 409，成功時寫 `admin_audit` |
| `TestAccessLimitBlocksRepeatedAttempts` | 同一 IP 的嘗試次數會被擋下 |
| `TestProtectedLinkHasATighterAttemptBudget` | 有密碼的連結額度更緊 |
| `TestOpenViewNeedsACompleteGoogleSetup` | 未設定 Google 時白名單連結不能開 |
| `TestGoogleIdentityCookieRoundTrip` | Google 身分 cookie 只在同一連結、未過期時有效 |
| `TestInfoReportsTheRequiredFactors` | `share_info` 正確回報所需驗證因子 |
| `TestNotifyFolderChangesNeedsAMailerButKeepsContent` | 沒設 SMTP 時不寄信、不 claim、內容保留 |
| `TestNotifyFolderChangesRecordsUnknownOnTransportFailure` | 寄送失敗記 `unknown` 且不重寄 |
| `TestRequestCodeIsRetired` | 舊的一次性驗證碼流程已下架，不再核發 |
| `TestViewerSessionsMustBeReal` | 觀看者 session 必須對應真實存在的授權 |
| `TestAdminRevokeNeedsTheAdminRoleAndLeavesATrail` | 只有管理員能跨帳號撤銷，且寫入 `audit` |

## 驗收對照

| 計畫要求 | 實作 | 證明 |
| --- | --- | --- |
| 分享連結建立／更新／撤銷 | `Create`、`Update`、`Revoke` | `TestCosmeticChangeKeepsGrantsUsable`、`TestUpdateRejectsAStaleSettingsRevision` |
| 兩請求同時開 `max_views=1` 最多核發一次 | `OpenView` 的交易內重讀 | `TestConcurrentOpenOfOneViewLinkIssuesExactlyOneGrant` |
| 設定變更與續期競態不得繞過權限 | `Update` 壓 `share_views.expires_at`、`OpenView` 取 `min` | `TestPasswordChangeInvalidatesExistingGrants`、`TestGrantNeverOutlivesTheLink` |
| 密碼與 Google 白名單 | `PasswordMatches`、`CreateGoogleIdentity`、`ReadGoogleIdentity` | `TestPasswordFixtures`、`TestAllowlistChangeInvalidatesExistingGrants` |
| 資料夾分享與選取 | `folderVideos`、`UpdateSelection` | `TestFolderShareSelectsOnlyOwnPlayableVideos`、`TestFolderSelectionEditsAreImmediate` |
| 分享 AI 配額 | `PolicyFor`、`RequireOpen`、`SpendAnonymous` | `TestAnonymousAIPolicy`、`TestUpdateAIRequiresTheCurrentRevision` |
| 資料夾變更通知 | `NotifyFolderChanges` | 兩個 `TestNotifyFolderChanges*` |
| 管理員跨帳號撤銷 | `AdminRevoke` | `TestAdminRevokeNeedsTheAdminRoleAndLeavesATrail` |

## 執行方式

```bash
PATH=/opt/homebrew/bin:$PATH go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./internal/share/ ./internal/store/
.venv/bin/python scripts/export_share.py            # 重新產生黃金樣本
.venv/bin/python scripts/export_share.py --check    # 只檢查是否過期
PATH=/opt/homebrew/bin:$PATH .venv/bin/python -m unittest tests.test_go_sharing
```

`tests/test_go_sharing.py` 同時守住「fixture 與 Python 同步」與「Go 測試真的跑起來」兩件事：
沒有 Go 工具鏈時它回報 skip，而不是假裝通過。

## 尚未涵蓋

- **HTTP 路由**：`/s/<token>/`、`/s/<token>/open`、`/api/shares*` 等端點隨 PR-11 接上
  （`vidora/share_routes.py` 的 payload 形狀已對齊，路由層尚未接線）。
- **真實 SMTP 站台**：`SMTPSender` 只用注入的 `Mailer` 做單元測試，不做真實寄送。
- **真實 Google OAuth**：`create_google_identity`／`read_google_identity` 只驗證 cookie
  往返與過期，不呼叫 Google 端點（那是 PR-07 的 `internal/auth/google.go`）。
