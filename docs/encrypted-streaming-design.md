# 加密串流設計規格：雙 Bucket（原片保險庫 ＋ CENC 加密交付）

> 狀態：**設計規格，尚未實作**（2026-12-05 定稿方向）
> 適用範圍：Vidora 影片儲存於 MEGA S4 時的內容保護串流。此文件只定義架構、資料模型與實作分期；實作另開 PR。
> 2026-12-05 更新：HY 決定**雙 bucket 與加密先緩**，下文「播放加速清單」的項目與加密無關、也不依賴雙 bucket，可獨立先行實作；加密部分維持本規格備案，待日後啟動。

## 背景與決策

需求（HY 2026-12-05 提出）：

1. 使用者不能直接下載可播放的原始 MP4；即使取得影片網址或檔案，也無法直接播放。
2. 播放接近秒開、支援任意位置拖曳與快速切換，不需下載完整影片，加密不應明顯拖慢播放。
3. 影片資料由 MEGA S4 直接傳輸至使用者裝置；Server 只負責身分驗證、存取控制與金鑰授權，不做即時轉碼／加解密，不需 GPU。
4. 免費、開源、可自架；個人開發者可用，不依賴需企業資格的 Widevine／FairPlay DRM。
5. 保留 MP4 格式、避免大量切片檔案。
6. 金鑰遺失、忘記密碼、Server 故障或資料庫損毀，都不得造成影片永久無法解密。

**核心決策：雙 bucket 儲存。** MEGA S4 同時保存兩份物件：

- **未加密原片**進保險庫 bucket（vault）——它是金鑰體系的最終救回來源。只要原片還在，任何金鑰遺失都只是「重新加密一次」，不是災難。
- **CENC 加密版**進交付 bucket（stream）——一般使用者播放只會接觸這一份。

因此本設計中「影片加密金鑰」不是人類要記住的密碼，而是機器產生、可銷毀重生的 DEK；真正的資產是原片，金鑰管理只需做到「不外洩給未授權者」，不需要做到「永遠不能遺失」。

## 安全定位（先講清楚界線）

- 不用 Widevine／FairPlay 的前提下，**不存在**能擋住決意破解者的方案：解密金鑰最終必須送達瀏覽器。本設計的目標是：擋住一般使用者下載後直接播放、讓擷取金鑰的成本高到不值得、讓外洩可追蹤可撤銷。
- 浮水印、短效授權、每片獨立金鑰都是為這個定位服務；文件與 UI 文案不得宣稱「無法破解」或「DRM 等級保護」。

## 架構總覽

```
                        ┌─────────────────────────────┐
   上傳（管理者）        │  MEGA S4                     │
 ─────────────────────► │  ┌───────────────────────┐  │
        │               │  │ vidora-vault（保險庫）  │  │  未加密原片
        │  ① 原片寫入    │  │  原片物件               │  │  Vidora 執行期只有寫入權
        ├──────────────►│  └───────────────────────┘  │  讀取金鑰只離線保管
        │  ② 加密一次    │  ┌───────────────────────┐  │
        └──────────────►│  │ vidora-stream（交付）   │  │  CENC 加密 MP4 ＋ .mpd
                        │  │  加密物件               │  │
                        │  └──────────▲────────────┘  │
                        └─────────────┼───────────────┘
                                      │ ③ 預簽 URL + Range 直連
   使用者瀏覽器 ── 驗身分/換授權 ──► Vidora Server ── 金鑰授權（幾 KB）
        │                                    │
        └── Shaka Player（EME ClearKey 解密播放）◄┘
```

播放路徑上，Vidora Server **不經手影片位元組**：只回傳（a）stream bucket 的短效預簽 GET URL、（b）經授權的解密金鑰。影片流量全部是 MEGA S4 → 使用者裝置直連。

> 與現況的差異：目前 Vidora 播放是經 Server 代理串流（`Storage.OpenRange`），且同一時間只有一個啟用後端、一支影片只有一個 `storage_key`。本設計需要新增預簽能力與第二個物件 key，見「實作分期」。

## Bucket 與憑證分離（本設計的安全核心）

| 項目 | vidora-vault（原片） | vidora-stream（加密版） |
| --- | --- | --- |
| 內容 | 未加密 MP4 原片 | CENC 加密 MP4 ＋ DASH manifest |
| 對使用者 | 永不發給任何存取 URL | 驗證通過後發 5–10 分鐘預簽 URL |
| Vidora 執行期憑證 | **僅 PutObject（寫入）**，無 Get／List／Delete | Get／Put／Delete（上傳產生、播放簽發、刪除影片） |
| 管理者讀取憑證 | 另一組獨立金鑰，**只存 Bitwarden／離線，不設定進 Vidora** | 不需要 |
| 版本控管 | 開啟（誤刪／覆寫可救回） | 開啟（建議） |
| 公開存取 | 禁止 | 禁止（一律走預簽） |

原則：

- 兩組憑證不得共用。stream 端憑證外洩，攻擊者最多拿到加密物件與（若同時攻破 Server）播放授權；vault 原片在另一把鑰匙後面，且 Vidora 本身連讀都讀不到。
- vault 的讀取只能由管理者在 Vidora 之外、用離線保管的金鑰執行（災難恢復流程，見下）。
- 若 MEGA S4 的金鑰權限無法切到「僅寫入」粒度，退而求其次：vault 使用**不同 bucket ＋ 不同金鑰組**，且 Vidora 設定中不保存 vault 讀取金鑰；此降級要在管理介面標示提醒。

## 加密規格

| 項目 | 規格 |
| --- | --- |
| 格式 | ISO-BMFF Common Encryption（CENC），`cenc` scheme（AES-128-CTR） |
| 工具 | Bento4 `mp4encrypt` 或 Shaka Packager（皆開源、離線執行） |
| 時機 | 上傳管線中**只做一次**；播放期不做任何加解密運算於 Server |
| 檔案形態 | 單一 `.mp4`（moov 前置／faststart、含 sidx 索引）＋ 一個 `.mpd`（SegmentBase 模式，幾 KB 的文字檔）。不是切片堆 |
| 金鑰 | 每支影片一把獨立 DEK（128-bit）與獨立 KID；一支外洩不波及其他影片 |
| 明文保留 | moov／sidx 等索引結構不加密，播放器可算出任意時間點的 byte offset，以 Range 請求直接跳播 |

播放器：**Shaka Player**（開源、Apache-2.0），走 EME ClearKey。前端目前只有 Vue＋原生播放流程，需新增 shaka-player 依賴與播放器封裝。

## 金鑰管理與災難恢復

信封式加密，但**故意不讓它成為單點故障**：

- DEK 以 Master KEK（AES-256-GCM）包覆後存入資料庫（`wrapped_dek`）；KEK 比照 MEGA S4 secret 的既有作法，以部署金鑰密封保存。
- 包覆後的 DEK 同時寫一份 sidecar 檔，跟加密物件放在 stream bucket 同目錄——資料庫損毀時可由 bucket 清單重建目錄與金鑰對應。
- KEK 另以 age 加密做一份離線 escrow，分存 NAS 與另一實體位置（3-2-1）。

恢復矩陣（本設計存在的理由）：

| 事故 | 恢復方式 | 影片損失 |
| --- | --- | --- |
| 忘記／遺失單支影片 DEK | 用 vault 管理者金鑰取回原片 → 產生新 DEK 重新加密 → 覆蓋 stream 物件、更新 KID | 無 |
| Master KEK 遺失 | 同上：原片還在，全部影片逐支重加密換新 KEK 即可 | 無（需批次重加密時間） |
| 資料庫損毀 | 以 DB 備份還原；或掃 stream bucket 的 sidecar 重建目錄 | 無 |
| stream bucket 物件誤刪 | 由 vault 原片重新加密產生 | 無 |
| vault 原片與所有備份同時遺失 | 無法恢復（這是唯一真正的單點） | 全部——故 vault 必須開版本控管並另做一份異地備份 |

每季執行一次還原演練：隨機挑一支影片，走「取回原片 → 重加密 → 播放驗證」完整流程並記錄結果。沒驗證過的備份視同不存在。

## 資料模型變更（示意，實作時以 migration 為準）

`media_assets` 新增欄位（或等價的新表 `encrypted_assets`，實作時擇一並在 PR 說明理由）：

| 欄位 | 說明 |
| --- | --- |
| `vault_key` | 原片在 vault bucket 的物件 key（現行 `storage_key` 語意轉為此欄或保留原欄位） |
| `stream_key` | 加密版在 stream bucket 的物件 key；未產生時為 NULL |
| `stream_manifest_key` | `.mpd` 物件 key |
| `encryption_status` | `none`／`pending`／`ready`／`failed`（含最後錯誤） |
| `kid` | 本支影片的 Key ID（公開資訊，可放 manifest） |
| `wrapped_dek` | KEK 包覆後的 DEK（密文） |
| `encryption_revision` | 每次重新加密遞增，讓快取與授權可失效 |

設定面：新增 `streaming_settings`（比照 `megas4_settings`／`tunnel_settings` 的單列表格＋密封作法），保存 stream bucket 連線、啟用旗標、授權有效期、浮水印開關。**vault 的讀取金鑰不進任何設定表**；vault 寫入憑證若與 stream 共用同一組 MEGA S4 連線設定，需在文件與 UI 明確標示其權限範圍。

Schema 版本：接在實作當時 main 的最新版之後——只在 `migrations.json` **追加**新版本步驟（不得改舊步驟）、兩份 manifest 同步、`in_place` 比對、同步更新凍結基準 `testdata/schema_fingerprint.txt` 與遷移測試；升級沿用既有啟動時自動遷移路徑，使用者不需任何手動步驟（依 repo 既定決策）。

## API 設計（示意）

| 端點 | 行為 |
| --- | --- |
| `POST /api/videos/:id/playback-session` | 驗登入與觀看權限 → 回傳預簽 URL（stream 物件與 manifest）、KID、session token、到期時間。回應 `Cache-Control: no-store` |
| `POST /api/videos/:id/license` | 驗 session token（綁 userId＋videoId＋到期）→ 回傳 ClearKey 授權（JWK 格式）。速率限制＋併發 session 上限在此執行 |
| `GET /api/admin/streaming` / `PUT` | 管理設定（比照 megas4 面板模式，secret 永不回填） |
| `POST /api/admin/videos/:id/re-encrypt` | 管理者觸發單支影片重新加密（金鑰輪替／恢復用） |

提高金鑰擷取難度的配套（皆為提高成本，非絕對防護）：

- 金鑰不寫入 HTML／JS bundle，只在播放當下經 license 端點取得、只存活於記憶體。
- license 請求需帶 HMAC 簽章（綁 userId、videoId、時間戳），A 片的授權不能解 B 片。
- 播放器疊加使用者識別浮水印（CSS overlay，含使用者 ID），對付螢幕錄影外流。
- 預簽 URL 與 license 任一外洩，效力都只到到期時間（≤10 分鐘）為止。

## 上傳管線

1. 原片串流寫入 vault bucket（Vidora 寫入權限），比對大小驗證。
2. 加密工作（背景佇列，比照既有搬移作業的進度回報模式）：取原片 → 產生 DEK／KID → `mp4encrypt` 加密 → 上傳 stream bucket＋manifest＋sidecar → 更新 `encryption_status=ready`。
3. 加密失敗：影片維持不可對外播放（或依管理者設定降級為舊代理播放，須在 UI 明示），原片保留、可重跑。
4. 加密在上傳當下一次完成；若部署環境 CPU 有限，可改由管理者本機工具加密後直傳 stream bucket（Server 只驗證與登記），規格不綁定加密執行位置。

既有影片遷移：以背景作業逐支把現行 bucket 中的原片複製進 vault、加密進 stream，驗證後才切換該支影片的播放路徑；中途失敗保留原播放方式，可重跑續傳（比照既有 MEGA S4 搬移作業的語意）。

## MEGA S4 前置需求（實作前須實測確認）

- 預簽 GET URL 支援 Range 請求且回應 `Accept-Ranges`、`Content-Length` 等必要標頭。
- CORS：允許 Vidora 網域對 stream bucket 發 GET／HEAD、暴露 `Content-Range` 等標頭（Shaka 需要）。
- 金鑰權限粒度：能否建立「僅 PutObject」的金鑰組（決定 vault 分離是強版或降級版）。
- 以上任一項不支援時的備案：播放改回 Server 代理串流加密物件（Server 負擔上升，但加密與金鑰設計不變）；此備案要在實作 PR 的第一階段先驗證完再往下做。

## 播放加速清單（與加密無關，可先行）

以下項目對**未加密**的現行影片就有效，全部不依賴雙 bucket 與 CENC；日後啟動加密時，加密版同樣適用（預簽直連、faststart 都是傳輸層的事），先做不會白費。排序依預期效益。

| # | 項目 | 現況（2026-12-05 對照程式碼） | 做法 |
| --- | --- | --- | --- |
| 1 | **預簽 URL 直連**（效益最大） | 播放經 Vidora Server 代理串流（`Storage.OpenRange` 轉發 Range），路徑為瀏覽器 → Server → MEGA S4；Server 頻寬與延遲是瓶頸，若經 Cloudflare Tunnel 更甚 | Server 驗身分後改發短效（5–10 分鐘）預簽 GET URL，瀏覽器以 Range 直連 MEGA S4。Server 不再經手影片位元組；bucket 維持 private。需為 S3 儲存層新增 presign 能力，並實測 MEGA S4 預簽＋Range＋CORS（同 P0 清單） |
| 2 | **原片 faststart 補強** | 只有 ffmpeg 產生的播放副本帶 `+faststart`；判定可直接播放的原片（`WebPlayable`）是原樣供應，moov 在檔尾的原片開播與拖曳都慢 | 上傳完成時檢查 moov 位置，非 faststart 者以 `ffmpeg -c copy -movflags +faststart` 無損重排（不轉碼、秒級、無 GPU），取代原物件或存為原片的標準形態 |
| 3 | **播放副本上傳時預產** | 播放副本在第一位觀眾開啟時才即時生成（`PlaybackCache` 惰性路徑），第一位觀眾要等轉檔 | 上傳完成後背景先產生播放副本（既有 1080p 上限＋faststart 邏輯不變），第一位觀眾即秒開；惰性路徑保留為兜底 |
| 4 | **MEGA S4 區域就近** | endpoint 區域決定延遲下限 | 選離主要使用者最近的區域（如台灣使用者選東京）；屬設定與物件搬移，不需改程式 |
| 5 | **前端預載** | 前端已有部分 `preload` 處理 | 補：對 MEGA S4 網域 `preconnect`、播放器 `preload="metadata"`／適當時 `auto`、清單頁對即將播放的下一支預抓開頭區段（小 Range 請求） |
| 6 | **低碼率副本**（選配） | 播放副本僅一檔（≤1080p） | 額外多存一支 720p MP4 供慢速網路切換；仍是單一 MP4 檔案、不是切片，代價是多佔儲存空間 |

不需要做的：Range 支援——Vidora 的 S3 讀取已正確傳遞 Range 並處理 206（`internal/media/range.go`、`s3.go`），拖曳播放的底層已通，缺的是第 1、2 項把路徑拉直。

## 實作分期

| 期 | 內容 | 驗收 |
| --- | --- | --- |
| S（先行，與加密無關） | 「播放加速清單」第 1–3 項：預簽 URL 直連、原片 faststart 補強、播放副本上傳時預產（第 4–6 項為設定／前端小改與選配，可隨同或獨立進行） | 未加密影片改走直連播放：開播時間與拖曳延遲不劣於代理模式、Server 播放流量趨近零；第一位觀眾開啟未預產過的影片不再等待轉檔 |
| P0 | 實測 MEGA S4 預簽＋Range＋CORS＋金鑰粒度（若 S 期已完成預簽實測，本期只剩金鑰粒度） | 單支手工加密影片可由瀏覽器直連 MEGA S4 播放、可拖曳 |
| P1 | 雙 bucket 設定面＋資料模型 migration＋上傳管線（寫 vault、背景加密） | 新上傳影片自動產生加密版，狀態在管理介面可見 |
| P2 | playback-session／license 端點＋Shaka 播放器＋浮水印 | 未登入拿不到授權；下載加密檔無法以一般播放器開啟；秒開與拖曳體驗不劣於現行 |
| P3 | 既有影片遷移作業＋重新加密／恢復工具＋還原演練腳本 | 隨機一支影片完成「模擬 KEK 遺失 → 由 vault 重生」演練 |

## 非目標

- 不做 ABR 多碼率（維持單一 MP4；未來若要做，是多個加密 MP4 而非切片）。
- 不做離線下載播放、不做原生 App 播放器。
- 不承諾 Safari／iOS 的 ClearKey 支援：Safari 對 ClearKey／MSE 支援有限，iOS 若列為硬需求，需另案評估 HLS 備案（會犧牲「不切片」原則，需 HY 另行決定）。

## 待 HY 決定的開放問題

1. iOS／Safari 播放是否為硬需求？（影響是否需要 HLS 備案）
2. 加密執行位置：Vidora Server 上傳時背景加密（方便、吃一次 CPU），或管理者本機加密後直傳（Server 最輕、流程較手工）？
3. 儲存成本約 2 倍（原片＋加密版）是否接受？或原片改存較便宜的異地位置（例如 NAS＋MEGA S4 只放加密版），vault 的存放位置可再議——但「原片必須存在且與 stream 分離」這一點不建議讓步。
