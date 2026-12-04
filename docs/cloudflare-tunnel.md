# Cloudflare Tunnel 整合

Vidora 可以自行管理 [Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/) 的用戶端 `cloudflared`：啟用後，Vidora 以子程序方式執行 cloudflared，讓這台 Vidora 成為一個 remotely-managed tunnel 的 replica 對外服務；**Vidora 本身不健康時，tunnel 會跟著中斷**，Cloudflare edge 隨即停止把流量送到這台，改走其他健康的 replica。

## 為什麼要讓 tunnel 跟著服務一起中斷

同一個 tunnel 在兩台機器各跑一份 cloudflared（雙開）時，Cloudflare 只看得到 cloudflared 連線是否在線，看不到它背後的應用是否健康：機器活著、cloudflared 活著、但 Vidora 容器壞掉時，流量照樣被送進來打到壞掉的服務。Vidora 的整合補上這一層：

- supervisor 每 **10 秒**檢查一次本機的 `/readyz`（會驗證資料庫、schema 與資料目錄，不是只回 ok 的 `/healthz`，也不打公開網址）。
- **連續 3 次失敗** → 停止 cloudflared。這台 replica 從 tunnel 下線，edge 把流量全部送到另一台健康的 replica。
- **連續 2 次恢復** → 重新啟動 cloudflared，自動回到線上。
- Vidora 優雅關閉時先停 cloudflared 再關 HTTP server；Vidora 主程序死亡時，Linux 的 Pdeathsig 會一併送 SIGTERM 給 cloudflared，不留殭屍 replica。

## 開通步驟

1. 在 Cloudflare 後台（Zero Trust → Networks → Tunnels）建立一個 **remotely-managed tunnel**，複製它的 **token**。
2. 為 tunnel 新增 public hostname（例如 `vidora.example.com`），service 指向 `http://localhost:8000`（改成這台 Vidora 實際的連接埠）。
3. 登入 Vidora 管理介面，進入「錯誤與備份 → 系統狀態 → Cloudflare Tunnel」。
4. 把 token 貼到「Tunnel Token」欄位，勾選「啟用 Cloudflare Tunnel 整合」，按「儲存設定」。
5. 儲存**立即生效、不需重啟**：supervisor 在本機健康檢查連續通過後自動拉起 cloudflared，面板上的「目前狀態」會即時顯示（運行中／已暫停／錯誤與最後錯誤原因）。

## Token 的保管

- Token **加密存放在資料庫**（與 MEGA S4 secret 相同的部署金鑰密封），管理介面只顯示「已設定／未設定」，永不回讀；編輯時留空表示不變更。
- Token 只經由 `TUNNEL_TOKEN` 環境變數交給 cloudflared，**不放在命令列參數**，不會出現在程序清單或 Vidora 的日誌裡。
- **不要把 token 貼到聊天、工單或任何日誌**。Token 等同 tunnel 的鑰匙：持有它的人可以把任意服務掛上你的 tunnel。外洩時請在 Cloudflare 後台輪替 token，再回面板更新。

## 雙開 failover 行為

同一個 remotely-managed tunnel 的 token 可以貼到**兩台** Vidora（例如 oracle 主機與家中 Mac mini 各一台），兩台的 public hostname 設定相同，Cloudflare 會在兩個 replica 之間分流：

| 情況 | 行為 |
| --- | --- |
| 兩台都健康 | 流量由 Cloudflare 在兩個 replica 間分配（不可指定主備、不可設定權重） |
| 一台 Vidora 不健康（/readyz 連續 3 次失敗） | 該台 cloudflared 被 supervisor 停止，流量全走另一台 |
| 一台整機關機／斷線 | cloudflared 連線消失，流量全走另一台 |
| 不健康的那台恢復（連續 2 次 /readyz 通過） | cloudflared 自動重啟，重新加入分流 |
| 兩台都不健康 | 兩台都下線，服務中斷（tunnel 沒有健康的 replica 可送） |
| 部署角色非 active（candidate／draining） | 該台不參與 tunnel：cloudflared 不啟動（已啟動者立即停止），面板狀態顯示「未參與」；經部署訊號轉回 active 後，健康檢查通過才重新加入 |

前提：兩台的資料狀態必須一致或外部化（例如資料庫共用同一座 PostgreSQL、檔案放物件儲存）。Tunnel 只負責把流量送到活著的那台，不同步任何資料。

## 限制

- cloudflared 沒有可嵌入的 Go 函式庫，整合方式是 Vidora 以 supervisor 子程序管理官方 binary；Docker 映像已內含釘版的 cloudflared（見 Dockerfile）。自行以 binary 部署時，請把 cloudflared 安裝到 PATH，否則面板會顯示「找不到 cloudflared 執行檔」的錯誤狀態——Vidora 本體不受影響、不會因此無法啟動。
- 健康判斷只到「這台 Vidora 的 /readyz」：資料庫或資料目錄異常會連 tunnel 一起停，這是刻意的（這種狀態下本來就不該接流量）。
- Replica 模式沒有 session affinity，也不能指定主備；需要權重、主備或更細的健康監控，請改用 Cloudflare Load Balancing（付費），並為每台機器建立各自的 tunnel。
- 停用整合（取消勾選並儲存）會立刻停止 cloudflared；已儲存的 token 會保留，重新啟用不需再貼一次。
