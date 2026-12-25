# Cloudflare Tunnel

Vidora 已移除內建的 Cloudflare Tunnel 設定與連接器。使用這項整合提供 HTTPS 入口的部署，請先將入口切換到獨立的反向代理或 Cloudflare Tunnel 連接器，驗證外部網址可正常存取，再升級 Vidora。

官方 Compose 預設將 Vidora 發佈於主機的 `127.0.0.1:8000`。連接器要能從其執行環境存取 Vidora 的 HTTP 服務。請依 [HTTPS 部署設定](../README.md#登入驗證與-https-部署) 保留原有公開網址及代理信任設定。

## 升級前的檢查順序

1. **確認來源。** 以 Vidora 實際接到連線的上一站為準。若上一站是獨立反向代理或 `cloudflared`，只在 `VIDORA_TRUSTED_PROXIES` 填該代理的精確位址或必要網段。只有 Cloudflare 邊緣直接連入時才使用 `VIDORA_TRUST_CLOUDFLARE_IPS=1`。兩種架構的來源不同，請先對照 [Cloudflare Tunnel 連線方式](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/)。
2. **確認代理轉送。** 保留公開 Host 與瀏覽器 Origin，覆寫為單一 `X-Forwarded-Proto: https`，移除 `Forwarded`。若有中間代理，應由代理依已驗證的上一站產生單一訪客 IP。確定代理能履行此契約後再啟用 `VIDORA_TRUST_PROXY_CLIENT_IP=1`。保留預設值時，同一代理的訪客會共用登入限流額度。請參考 [Cloudflare HTTP 標頭](https://developers.cloudflare.com/fundamentals/reference/http-headers/)。
3. **確認登入設定。** 正式站的 Turnstile widget 只允許實際使用的網站，開發用網域分開設定。OAuth 回呼主機名稱須與公開登入頁相符。請勿將密鑰寫進前端、日誌或版本庫。停用驗證時須確認是部署者的明確選擇。保留既有的會員與訪客授權條件。
4. **同步更新登入頁與伺服器。** 驗證動作分成會員及 App 的 `login` 和分享訪客的 `share_login`。兩種頁面都會在登入未完成時重設自己的 widget。代理不應快取登入設定、登入頁或 OAuth 回應。如有 Cloudflare 快取規則請檢查這些路徑是否遵循來源的快取指示。
5. **先驗證再切換。** 在受控測試環境使用獲授權的帳號，依序確認會員、App 和限制收件人的分享登入。確認登入失敗時留在登入頁，重試後取得新的驗證結果，分享登入只回原分享。若要退回前版，前端與後端須一起復原。本次登入調整不涉及資料庫結構變更。

## 本機回歸測試

下列測試使用本機模擬的驗證服務，不需要 Cloudflare 密鑰。涵蓋啟用條件、代理規則、驗證回應、一次性使用、登入分流和重試。實際網域、Cloudflare 帳戶規則與真人登入仍須分開驗收。

```sh
go test -race -tags 'sqlite_fts5 sqlite_json1' -count=1 -run 'Turnstile|Cloudflare|ReserveChallenge' ./internal/auth ./internal/web ./internal/transport
(cd frontend && npm run build:legacy && npm run test:unit -- --run login turnstile)
node tests/frontend/login_harness.ts
```
