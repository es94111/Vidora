# Vidora 使用 Supabase 作為資料庫

Vidora 的 PostgreSQL 後端是通用實作，因此 Supabase（託管 PostgreSQL）可以直接作為資料庫後端，不需要額外的程式或手動遷移步驟。本指南說明啟用方式、從 SQLite 搬移資料的方法與免費方案的限制。

## SQLite 後端已移除

Vidora 伺服器執行期的本機 SQLCipher（SQLite）後端已移除，**PostgreSQL 是唯一後端**（自架或 Supabase 皆可）。`VIDORA_DATABASE_DRIVER=sqlite`（或任何非 `postgres` 的值）會讓伺服器拒絕啟動並顯示遷移指引。既有 SQLCipher 資料請先用映像內的 `vidora-db-migrate` 搬移到 PostgreSQL 再升級（順序見 [PostgreSQL 部署與遷移](migration/postgresql.md) 與下方「從 SQLite 搬移資料」）。

保留未刪的只有離線能力：`vidora-db-migrate`（SQLCipher → PostgreSQL 匯入）、`vidora-archive`／`vidora-ciphercheck` 與 `.vdb` 封存備份還原——它們處理的是離線封存檔，不是執行期後端。

## 前提

- 一個 Supabase 專案（免費方案即可，限制見下節）。
- Vidora 部署環境能對外連線到 Supabase 的 pooler 主機（IPv4 即可）。
- 資料庫密碼只放在部署的 secrets／環境變數中，不要提交到 Git。

## 免費方案限制（Supabase Free）

- 同時最多 **2 個 active 專案**（以帳號計算，跨所有組織）。
- 每個專案資料庫上限 **500 MB**；Vidora 的逐字稿與索引會持續成長，請留意用量，接近上限時 Supabase 會將資料庫切為唯讀。
- 免費專案約 **1 週無活動會自動暫停**；暫停後**不會**因連線自動喚醒，必須到 Supabase Dashboard 對該專案按 **Resume project** 手動恢復（或用 Management API 的 restore 端點），等專案回到運行狀態後再啟動／重啟 Vidora。重啟 Vidora 本身無法喚醒已暫停的專案。
- **無自動備份**（含 point-in-time recovery）。請自行以 `pg_dump` 定期備份，或升級付費方案。

## 建立 Supabase 專案

1. 在 Supabase Dashboard 建立專案，記下建立時設定的資料庫密碼（只會在部署 secrets 中使用）。
2. 到專案的 **Connect** 頁面取得連線字串。Vidora 需要的是 **Session pooler**（port 5432）那一條：
   - 主機形如 `aws-0-<region>.pooler.supabase.com`
   - 使用者為 `postgres.<project-ref>`，資料庫名固定為 `postgres`
3. 不要用 Direct 連線（`db.<project-ref>.supabase.co`）作為預設：免費方案的 direct 主機預設僅提供 IPv6，IPv4-only 的部署環境連不上。Session pooler 同時支援 IPv4 與 IPv6。

## 設定環境變數

在部署 secrets 中設定（其餘設定與一般 PostgreSQL 部署相同）：

```dotenv
VIDORA_DATABASE_DRIVER=postgres
VIDORA_DATABASE_URL=postgres://postgres.<project-ref>:<password>@aws-0-<region>.pooler.supabase.com:5432/postgres?sslmode=verify-full
```

- `sslmode=verify-full` 是建議值。不寫 `sslmode` 也可以：程式偵測到 Supabase 主機時會自動套用同等級的驗證 TLS（TLS 1.2 以上、驗證憑證與主機名），並移除 pgx 預設 prefer 模式的明文 fallback。
- Transaction pooler（port 6543）會使用 simple protocol，避開 transaction pooling 不支援 prepared statements 的限制。Vidora 長駐服務的主要連線池最多使用一條連線，就緒檢查與 Tunnel 設定共用另一個最多一條連線的唯讀探測池。離線匯入工具使用 COPY API，**建議統一使用 Session pooler（5432）**。

## 啟動與 schema

直接啟動 Vidora 即可。程式會沿用既有的啟動自動遷移路徑：在 Supabase 的空資料庫逐版建立 schema、既有資料庫套用尚未套用的步驟，並以 `schema_migrations` 記錄，不需要、也沒有任何手動遷移指令或開關。`candidate`／`draining` 部署角色不執行遷移等既有安全閘門維持不變。

## 從 SQLite 搬移資料

使用映像內既有的 `vidora-db-migrate` 工具，流程與搬到自架 PostgreSQL 相同（見 [PostgreSQL 部署與遷移](migration/postgresql.md)）：

```sh
vidora-db-migrate snapshot --source /source/vidora.sqlite3 --target /staging/vidora.sqlite3
vidora-db-migrate import --source /staging/vidora.sqlite3
vidora-db-migrate verify --source /staging/vidora.sqlite3
```

**匯入時 `VIDORA_DATABASE_URL` 必須指向 Session pooler（5432）或 Direct 連線，不可使用 Transaction pooler（6543）**：匯入工具使用 pgx 原生 COPY API 與交易，transaction pooling 會在交易之間切換後端連線，COPY 與 prepared statements 都無法運作。搬移完成後，應用程式本身仍建議用 Session pooler；若應用程式要改用 6543，請在搬移完成後再切換。

## 安全

- 資料庫密碼只放部署 secrets／環境變數，不要寫入 repo、文件或日誌；程式的連線錯誤訊息也不會帶出連線字串或密碼。
- 本整合只使用 Supabase 的 Postgres 資料庫本身：**不使用** Supabase Auth、Storage、Realtime，也不需要 `service_role` key 或 anon key，不要為了 Vidora 把這些金鑰加入部署設定。
- Vidora 的使用者登入、權限與欄位加密維持原有設計，資料表不依賴 Supabase 的 Row Level Security。

### 必要加固：關閉 Data API 對 Vidora 資料表的存取

這一步是啟用 Supabase 時的**必要步驟**，不是可選項。

Vidora 的資料表建在 Supabase 的 `public` schema，而 Supabase 會把 `public` schema 透過 Data API（PostgREST）對外暴露，且預設權限讓 `anon`／`authenticated` 這兩個 API 角色可以存取新建的資料表。只要專案的 anon／publishable key 外流（例如同一個 Supabase 專案又被拿去做前端網站，金鑰必然會出現在瀏覽器裡），攻擊者就能繞過 Vidora 自己的登入與權限，直接用 Data API 讀寫 Vidora 的資料表。「Vidora 不使用那些 key」並不能關閉這個端點，必須明確撤銷權限。

執行分成兩個時機，順序不能顛倒（完整 SQL 已存成 [supabase-hardening.sql](supabase-hardening.sql)，在 Supabase Dashboard → **SQL Editor** 以 postgres 身分執行，可重複執行）：

**步驟 A（第一次啟動 Vidora 之前，先跑這三行）**：先把預設權限改掉，讓 Vidora 之後建的每一張表從出生就不給 API 角色。若等到建表之後才處理，新表在空窗期會帶著預設的 `anon`／`authenticated` 權限，anon key 已外流時即可被 Data API 存取。

```sql
alter default privileges in schema public revoke all on tables from anon, authenticated;
alter default privileges in schema public revoke all on sequences from anon, authenticated;
alter default privileges in schema public revoke all on functions from anon, authenticated;
```

注意 `alter default privileges` 只對「執行此 SQL 的角色未來建立的物件」生效，因此務必在 SQL Editor 以 postgres 執行——Vidora 正是以 postgres 連線建表，兩邊角色一致才有效。Vidora 升級時會新增資料表，也同樣受這三行保護，不必再跑。

**步驟 B（專案已經啟動過、已有資料表時，再補跑這三行）**：清理在步驟 A 之前就已建立的既有物件。全新專案只跑步驟 A 即可，這三行對空 schema 執行也無副作用。

```sql
revoke all on all tables in schema public from anon, authenticated;
revoke all on all sequences in schema public from anon, authenticated;
revoke all on all functions in schema public from anon, authenticated;
```

- Vidora 本身以資料庫使用者 `postgres` 連線，兩步驟都不受影響。
- 替代方案：在第一次啟動 Vidora 之前，先在 Supabase Dashboard 停用該專案的 Data API，同樣能關閉空窗期（之後也不必為了 Vidora 再開啟）。
- 其他加碼：不要把同一個 Supabase 專案給任何前端專案使用、不要外流 anon key。兩者與上面的 revoke 並行不悖。

## 改用自架 PostgreSQL

把 `VIDORA_DATABASE_URL` 換成自架伺服器的連線字串即可（Supabase 專屬預設只依主機名判斷，其他主機完全套用 pgx 預設與既有行為）。SQLite 後端已移除，不能再切回 SQLite 執行；舊 SQLCipher 檔案僅供離線工具讀取與匯入。

## 疑難排解

- **連線逾時或 DNS 解析後連不上**：多半是用了 Direct 連線主機（`db.<ref>.supabase.co`）但部署環境只有 IPv4。改用 Session pooler 主機（`*.pooler.supabase.com`）。
- **啟動時連線失敗且持續失敗**：免費專案可能已因無活動自動暫停，暫停中的專案不會被連線喚醒，重試或重啟 Vidora 都沒有用。先到 Supabase Dashboard 開啟該專案並按 **Resume project**（或呼叫 Management API 的 restore 端點），等專案恢復運行（通常數分鐘）後再重啟 Vidora。若部署不能容忍這種手動恢復與等待，考慮升級付費方案（付費專案不自動暫停）。
- **資料庫突然變唯讀**：通常是超過免費方案 500 MB 上限。清理資料或升級方案後恢復寫入。
- **匯入工具在 COPY 階段失敗**：確認 `VIDORA_DATABASE_URL` 用的是 5432（Session pooler 或 Direct），不是 6543。
