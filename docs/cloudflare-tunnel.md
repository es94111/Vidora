# Cloudflare Tunnel

Vidora 已移除內建的 Cloudflare Tunnel 設定與連接器。使用這項整合提供 HTTPS 入口的部署，請先將入口切換到獨立的反向代理或 Cloudflare Tunnel 連接器，驗證外部網址可正常存取，再升級 Vidora。

官方 Compose 預設將 Vidora 發佈於主機的 `127.0.0.1:8000`。連接器要能從其執行環境存取 Vidora 的 HTTP 服務。請依 [HTTPS 部署設定](../README.md#登入驗證與-https-部署) 保留原有公開網址及代理信任設定。
