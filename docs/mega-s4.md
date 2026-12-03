# MEGA S4 影片儲存

Vidora 可以把影片原檔存放在 [MEGA S4](https://mega.io/objectstorage) 的 bucket，
並把本機備份上傳到同一個 bucket。MEGA S4 是 S3 相容服務，Vidora 直接重用既有的
S3 儲存實作（SigV4 簽名、path-style），不需要額外的用戶端程式。

## 設定方式

連線設定**不寫在環境變數**，而是在管理介面設定、加密存放在資料庫：

1. 登入管理介面，進入「錯誤與備份 → 備份與復原 → MEGA S4 儲存」。
2. 填寫：
   - **Endpoint**：MEGA S4 的 S3 端點，形式為 `https://<endpoint-id>.megas4.com`
     （例如 `https://ap-tokyo-1.megas4.com`），必須是 https。
   - **Bucket**：要使用的 bucket 名稱（請先在 MEGA S4 建立）。
   - **簽名 Region**：預設 `us-east-1`。MEGA S4 的簽名 region 與 bucket 的實際
     存放區域無關，留空即用預設值。
   - **Access Key ID / Secret Access Key**：在 MEGA S4 為 Vidora 建立的金鑰組。
     Secret key 加密存放在資料庫，介面只顯示「已設定／未設定」，永不回讀；
     編輯時留空表示不變更。
3. 按「測試連線」確認 endpoint 與金鑰可用（Vidora 會對 bucket 做一次
   只讀的列舉探測，不寫入任何物件）。表單裡尚未儲存的值會直接拿來測試。
4. 勾選「啟用 MEGA S4 作為影片儲存後端」並儲存。

## 生效時機（需要重啟）

影片存放在哪個後端，是 Vidora **啟動時**決定的：

- 啟用並儲存設定後，必須**重啟 Vidora**，新上傳的影片才會改存到 MEGA S4。
- Vidora 同一時間只使用一個儲存後端，且不會自動搬移既有影片：切換前
  上傳的影片仍留在原後端（本機或 AWS S3），切換後將無法讀取，直到把
  物件以相同 key 搬到新 bucket（或切回原後端）。建議在新部署啟用，
  或先規劃好既有物件的搬移再切換。
- 若啟用但設定不完整或連不上，啟動時會在日誌留下明確錯誤並改用原本的
  儲存設定（環境變數 S3 或本機），不會讓整個服務起不來；修正設定後再
  重啟即可。
- 停用（取消勾選並儲存）後同樣要重啟，才會回到原本的後端。

優先順序：MEGA S4（啟用且完整）＞ 環境變數 `VIDORA_S3_BUCKET` 的 S3 ＞ 本機磁碟。

## 備份上傳

> **PostgreSQL 部署不適用**：PostgreSQL 是唯一的執行期後端，而 in-app
> `.vdb` 備份在 PostgreSQL 模式下刻意停用——備份由 Coolify 管理
> （pg_dump 與資料卷備份，見 `docs/migration/postgresql.md`）。因此
> PostgreSQL 部署中「上傳最新備份」會停用，`GET /api/admin/megas4`
> 回應的 `backup_available` 為 `false`，直接呼叫上傳 API 會得到 409。
> 以下說明僅適用於仍有 `.vdb` 本機備份來源的舊版（SQLite）環境。

管理介面的「上傳最新備份」會把「備份與復原」中**最新一份已完成的本機備份**
（`.vdb` 檔）串流上傳到 bucket 的 `backups/<檔名>`：

- 上傳走串流，不會把整個備份載入記憶體；本機備份檔保留、不刪除。
- 結果（時間、物件 key、失敗原因）會記錄在設定上，顯示於設定頁的
  「上次備份上傳」。
- 備份上傳使用目前已儲存的設定，不受「啟用」勾選影響，但設定必須完整
  （endpoint、bucket 與金鑰齊全）。

## 注意事項

- 金鑰權限：Vidora 需要對 bucket 的讀寫與刪除權限（上傳、範圍讀取、
  刪除影片）。連線測試只用到讀取（列舉）權限。
- 播放：存放在 MEGA S4 的影片由 Vidora 代理串流（Range 讀取），bucket
  不需要設為公開。
- 資料庫：設定存放在 `megas4_settings` 資料表（schema v60 起），隨既有
  資料庫備份一起保存；secret key 以部署金鑰加密（與 Google Drive 權杖
  相同的 seal 機制），遺失部署金鑰將無法解密，需重新輸入。
