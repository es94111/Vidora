# Vidora iPhone App

SwiftUI 原生 iPhone App（iOS 18 以上），連線到 Vidora 伺服器（1.87.0 以上；直接播放 MP4 需 1.88.0，MP4 播放副本需 1.91.0）。預設伺服器為
`https://tt.shao.one`，可在登入頁或「設定 → 變更伺服器」修改。

## 功能

- **未登入首頁與登入**　App 內建網站的手機版首頁，離線也能顯示。點「開始你的學習」或「進入工作區」開啟登入畫面，再透過系統瀏覽器和 PKCE 使用 Google 登入。工作階段自登入成功起固定有效 30 天，登出或過期會回首頁。既有 App 在伺服器升級後，下次登入即可取得新的期限。伺服器端點詳見根目錄 README 的「iPhone App 與推播通知」。
- **影片庫（資料夾首頁）**：最上面是可以接著看的影片，以及 AI 校正後等你確認的影片。影片列有代表畫面、片長與看到哪裡（需伺服器 1.128.0）。接著第一列是「全部影片」（使用中資料夾的影片總數），接著列出每個資料夾與影片數，「已封存」預設收合。首頁搜尋會找所有使用中的影片；下拉重新整理，處理中的工作會標示在影片上。
- **資料夾管理**：右上角「＋」可新增影片或資料夾；資料夾可用滑動或長按改名、封存（先確認，封存只隱藏、不刪除），已封存的資料夾可以點開查看並還原。手機上不提供永久刪除，也沒有子資料夾。
- **整理影片**：影片可用滑動或長按「移動到資料夾…」，或在資料夾的「更多 → 選取」一次移動多部；移動後下方提示 8 秒內可按「復原」。目的資料夾清單只列使用中的資料夾、目前所在的資料夾不能選，也可以先新增資料夾再直接移入；移到其他資料夾後，原資料夾的分享連結不再包含這支影片。影片頁的「更多」也有「移動到資料夾…」。
- **調整順序**：使用中的資料夾（未搜尋時）可從「更多 → 調整順序」拖曳排序，按「儲存」一次寫入；資料夾在其他地方被修改時會重新載入最新順序並提示再調整一次。
- **新增影片**：貼上連結匯入；從資料夾內開啟時預設匯入該資料夾，從首頁或「全部影片」開啟時使用「預設資料夾」。YouTube 播放清單會先預覽再勾選匯入。也可在 YouTube、Safari 按「分享 → Vidora」匯入單支影片，播放清單會交給 App 選擇。
- **下載解析度**。App 和「分享 → Vidora」在匯入單支影片前會查詢並列出來源提供的解析度。300 秒未選擇就使用清單中最高的一項。來源未提供可確認的尺寸時，可使用「自動選擇解析度」。播放清單在 App 勾選影片後，為這批影片選擇同一個上限。
- **音檔與背景圖**。在影片庫按「＋」開啟新增表單，再選「從檔案上傳音檔」。支援 MP3、M4A、WAV，連線中斷後按「重試上傳」可接續原進度。播放器可調整倍速、轉錄、選背景圖，並從「更多」下載原始音檔。可從「照片」或「檔案」上傳圖片到個人圖庫，供其他音檔重用。
- **播放**：WebView 播放器。伺服器 1.88.0 起，網址匯入優先存成 H.264／AAC MP4，播放狀態標示 `direct` 時直接播放原檔。伺服器 1.91.0 起，其他影片在上傳或匯入後就於背景產生 H.264／AAC MP4 播放副本，App 不論裝置是否支援 WebM 都優先使用已完成的副本；打開影片時副本還沒好會先請伺服器開始準備，原始檔無法播放時每 3 秒查詢一次並顯示「正在準備 iPhone 可播放的版本… 42%」這類進度，完成後從目前位置接著播放。連線到 1.91.0 以前的伺服器時，WebM 副本仍只在裝置支援 WebM 時使用；副本轉檔失敗時提示改用電腦網頁版。原生全螢幕與子母畫面會顯示目前選擇的原文／譯文／雙語字幕，外觀依 iOS「字幕與隱藏式字幕」設定。
- **字幕**：原文／譯文／雙語，播放中的段落自動標示與跟隨，點一下跳到該段；可修改原文、譯文與開始／結束時間（±0.1 秒或設為目前位置）。
- **AI 校正**（需伺服器 1.128.0）：轉錄時可選最高品質、標準、快速或不校正。逐字稿會標出等你確認的句子，按「開始確認」就一次問一處，可以先聽原音再決定，影片留在畫面上方。「報告」列出每一輪改善多少、改了哪些句子，並能逐句改回原文。
- **閱讀摘要與逐字稿**。從影片頁右上角的書本圖示開啟閱讀視窗，切換摘要、簡介與各語言逐字稿，使用 iPhone 語音朗讀。伺服器設定服務金鑰後，也可以選擇 OpenAI 或 ElevenLabs。若伺服器提供音色清單，可在「音色」選單挑選。
- **AI**：針對影片提問（帶目前播放時間與最近 10 則對話）、可停止生成、點字幕來源跳轉；瀏覽與產生 AI 小節。伺服器模型支援畫面時，可用相機鍵在送出當下附上目前畫面；附有畫面的提問（包含網頁版建立的歷史對話）會顯示縮圖，點一下全螢幕查看。
- **重新轉錄／重新翻譯**：重新翻譯會先產生候選譯文，逐段比較後再決定是否套用。
- **工作清單**：查看所有背景工作，可取消或重試。
- **推播通知**：轉錄完成或失敗時通知，點通知開啟該影片（伺服器需設定 APNs）。

## 專案結構

| 路徑 | 內容 |
| --- | --- |
| `Vidora/` | App 本體（畫面、播放器、推播） |
| `VidoraShare/` | 分享擴充功能 |
| `Shared/` | App 與分享擴充功能共用：API client、資料模型、PKCE、Keychain、網址處理 |
| `VidoraTests/` | 單元測試（Swift Testing） |
| `Config/` | Info.plist 與 entitlements |
| `scripts/` | 圖示產生與 TestFlight 上傳腳本 |

識別碼：Team `3J24GFN36S`、Bundle ID `one.shao.vidora`／`one.shao.vidora.share`、App Group `group.one.shao.vidora`。

## 開發

```sh
open ios/Vidora.xcodeproj           # 用 Xcode 開啟，選 Vidora scheme 執行
xcodebuild -project ios/Vidora.xcodeproj -scheme Vidora \
  -destination 'platform=iOS Simulator,name=iPhone 17' test
```

本機開發伺服器可用 `http://localhost:8000`（只有 localhost、127.0.0.1 與 `.local` 允許 HTTP）。模擬器也可用啟動參數指定：`-serverURL http://localhost:8000`。

App 圖示由 `scripts/AppIcon.svg` 產生：`ios/scripts/make-app-icon.sh`（需要 `rsvg-convert`；輸出為不透明 1024×1024 PNG）。

## 上傳 TestFlight（內部測試）

1. 伺服器先升級到 1.87.0，並在伺服器 `.env` 設定 APNs（見根目錄 README），確認 `/api/config` 的 `push_available` 為 `true`。
2. 第一次：`ios/scripts/testflight.sh --archive`，讓 Xcode 自動註冊 Bundle ID、App Group 與推播 capability。
3. 第一次：到 [App Store Connect](https://appstoreconnect.apple.com) → App → ＋ 新增 App：平台 iOS、名稱「Vidora」（被占用時改「Vidora 影片學習」）、主要語言繁體中文、Bundle ID `one.shao.vidora`、SKU `vidora-ios`。
4. 上傳：`ios/scripts/testflight.sh`。建置號自動使用 UTC 時間（`YYYYMMDD.HHMM`，時分去掉前導零，例如 `20261119.812`），每次上傳都不同。
5. App Store Connect → TestFlight → 內部測試：建立群組、加入自己、開啟自動發布；Apple 處理完成後用 TestFlight App 安裝。

`ExportOptions.plist` 設定 `testFlightInternalTestingOnly`，這個建置只能給內部測試者，不能送外部測試或 App Store 審核。App 宣告不使用非豁免加密（`ITSAppUsesNonExemptEncryption = NO`），並附隱私清單 `PrivacyInfo.xcprivacy`。
