# Vidora

Vidora 是一個私密、以逐字稿為優先的影片學習工作區。v1 版本會為語音與匯入的字幕建立索引，讓學習者能檢視雙語字幕、搜尋逐字稿，並提出問題且連結回原影片時間。關鍵影格擷取、視覺分析與視覺檢索則保留至 v2。

## Vue 工作區工具

Vue 工作區提供以下操作；舊版介面維持相容，不會自動新增所有 Vue 工具。兩套前端的各頁面均沿用既有 Vidora SVG 圖示，Vue 圖示由建置管線輸出為同源資產，不需要額外設定。

- **媒體庫**：可搜尋標題、檔名與來源網址，按名稱排序資料夾，編輯影片標籤並篩選；較多標籤可從 `+N` 展開。影片更多操作集中於工作區選單，保留原有上傳、分享、字幕及工作中心入口。
- **工作區配置**：可調整側欄與 Ask AI 面板寬度，手機使用抽屜式導覽；外觀設定沿用自動／亮色／暗色主題，快捷鍵說明列出可用操作。
- **Ask AI**：提問範本加入尚未送出的草稿，不會直接送出問題；已儲存對話可下載為 Markdown。關閉側邊面板不會清除草稿或取消正在生成的回答。
- **時間戳記筆記**：在影片下方新增、修改或刪除個人學習筆記，點擊時間可跳播。筆記保存在資料庫並依影片擁有者隔離，不會因分享影片而公開給觀看者。
- **問題回報**：可提交問題描述，並自行選擇是否附上目前影片資訊；完整管理員可在後台「問題回報」分頁檢視。表單不會自動附加對話內容、密碼或原始服務日誌。
- **閱讀朗讀**：閱讀文件可使用瀏覽器提供的語音、速度與暫停／繼續／停止控制。可用語音與處理方式取決於瀏覽器及所選語音，不保證全部在本機處理；不支援的瀏覽器會顯示不可用狀態。
- **音訊匯出**：從影片既有音軌建立 MP3 或 M4A（AAC）檔案，使用可追蹤及取消的背景工作；需要伺服器的 FFmpeg 與 FFprobe，不需要 AI 服務。M4A 是重新編碼的 AAC 音訊，不是原始或無損輸出；沒有音軌的影片會回報明確錯誤。

筆記與問題回報使用 schema v54。啟動新版容器時會由既有自動遷移路徑建立資料表，不需手動執行遷移；部署角色與資料庫版本安全檢查維持不變。回滾仍需保留前版映像與升級前資料備份。上述工具不新增國語配音、OCR、每位使用者的 Google Drive OAuth 備份或 Ask AI 自動編輯功能；既有管理員 Google Drive 備份不受影響。

## 包含功能

- **亮色／暗色主題**：首頁、工作區、分享頁、登入、觀看紀錄與管理後台都提供同一顆「主題」切換按鈕，循環 **自動 → 亮色 → 暗色**；預設「自動」即時跟隨瀏覽器的淺色／深色外觀設定（含系統切換時的即時更新），選擇記在瀏覽器 localStorage（`vidora-theme`）並同步所有分頁。整站以共用色彩代幣一次翻轉（`static/theme.css` 的 `html[data-theme="light"]`），文字與背景在兩種主題都保持 4.5:1 以上對比；暗色模式不出現白色版面、亮色模式不出現深色版面，只有影片周邊（全螢幕黑邊、影片內字幕底色、浮水印與縮圖預覽底色）固定維持深色以襯托影片內容。切換前套用已存偏好，不會閃爍錯誤主題。

- **AI 影片小節**：已設定對話 AI 時，背景轉錄與完整處理會自動產生小節；重新轉錄會更新 AI 小節，但保留人工編修。也可從工具列的 **小節** 手動啟動生成，依字幕主題轉折整理每節名稱、最多 5 個重點、開始／結束時間與時長；AI 自動合併不足 5 秒的碎節，整片不足 5 秒則保留單一小節，人工編修仍可精調較短小節；不裁切、不重新編碼原影片。模型輸出的小節邊界未嚴格連續時（字幕 ID 引用誤差、缺口、重疊或頭尾未涵蓋），會自動修復成依序完整涵蓋字幕的分段，通過完整檢查後才儲存，不會因此讓背景工作失敗。完全無法使用的回應（例如不是 JSON、沒有小節清單）會帶著錯誤原因向模型重試最多兩次；跨段落的合併判斷讀不懂時保持分開，同樣不影響背景工作。點選小節即可跳播，可看目前小節、上一節／下一節，預設連續播放。可人工修改名稱、重點與時間，或先預覽合併／拆分再儲存；相鄰時間同步調整，儲存時檢查整段連續、無重疊且不超出影片。生成在背景進行，可停止或失敗後重試；手動重新生成須確認，成功前保留舊內容與人工編修，版本衝突不覆蓋本機草稿。字幕或來源變更會標記需更新，人工編修不會抹除該狀態。有字幕且已設定 AI 才可生成，不分析無字幕的純畫面內容；長逐字稿分段處理，不截掉後半段。只有語音轉文字服務時仍可正常轉錄，會略過自動小節生成。小節預設不公開，分享者可另外勾選 **公開影片小節**，觀看者僅能閱讀與跳播，無法生成或編修。

- **小節播放進度條**：主頁與分享頁共用 YouTube 式分段進度條，依實際時間比例顯示小節邊界，滑過顯示小節名稱與時間，可點擊、拖曳或用方向鍵跳轉，並保留原本播放／暫停狀態。滑鼠移到進度條上也會顯示縮圖預覽（與 YouTube 相同）：伺服器以 FFmpeg 從原片均勻取樣 100 個畫格拼成一張 1600×900 的 sprite（每格 160×90，非 16:9 影片留黑邊），瀏覽器以背景位移顯示游標位置的畫格；sprite 以來源版本快取在 `VIDORA_DATA_DIR/storyboards`，可隨時重新產生、不納入媒體備份，首次懸停才開始取樣，尚未就緒或無 FFmpeg 時自動退回純文字預覽。開啟影片就會載入已儲存的小節，不必先開啟小節面板，也不會因此呼叫 AI；儲存編修或完成生成後同步更新，沒有小節則顯示一般進度條。控制列包含播放、靜音／音量、時間、倍速與全螢幕，與 YouTube 一樣覆蓋在影片畫面下緣：播放中沒有操作時控制列與游標一起自動淡出，移動指標、輕點、暫停、跳轉或聚焦控制項就會回來，控制列顯示時底部字幕自動上移讓開、淡出後落回，全螢幕行為相同。分享頁只顯示分享者已公開的小節，切換影片、撤銷或到期會清除舊內容；腳本未啟用時保留瀏覽器原生控制列。
- **Google Drive 備份與匯入**：後台「Google Drive 備份」連接管理員的 Google 帳號（OAuth `drive.file` 與電子郵件範圍；授權權杖以金鑰加密保存、永不回傳前端），在雲端硬碟的「Vidora 影片備份」資料夾下為每部影片建立專屬子資料夾，並將影片原檔與現有字幕匯出檔（與影片同名、格式與語言沿用影片設定）一併放入。Drive 裡的影片是一般可播放的 mp4／mov 檔，等於雲端影片庫。影片原檔大小未變、字幕內容未變時會略過；字幕內容更新即使檔案大小相同也會重新備份。既有平面備份會在重新備份時移入對應影片資料夾；本機來源移除後雲端副本保留（只增不刪）。備份資料夾或雲端副本在 Drive 端被刪除時，下一次備份會自動重建資料夾並重新上傳，不會因舊識別碼失效而整批失敗。上傳採續傳協定，單一檔案失敗只記錄不中斷整批。新增影片可直接貼 Google Drive 的「知道連結的人」分享連結匯入（由既有下載工作取得）。首次連接請在 Google Cloud 主控台為 OAuth 用戶端加入重新導向 URI `https://你的網域/api/admin/gdrive/callback`。影片原檔存放在 S3 的部署不含本機媒體，此備份會拒絕執行，請用「備份與復原」保存 S3 內容。

- **Ask AI 問題建議**：主頁與分享頁初始只提供「核心內容、目前畫面、關鍵步驟、常見問題」4 題通用問題，不呼叫 AI；開始提問後建議問題即隱藏，回答完成後不再顯示其他問題。等待回答時以載入動畫呈現，不顯示文字提示。主頁與分享頁的回答保留模型名稱，但不顯示輸入／輸出、總量、快取或上下文 token 數，也不顯示「用量未提供」；管理後台的用量紀錄不受影響。

- 上傳並播放影片，採 WebM（VP9／Opus）優先、必要時回退原始格式，支援位元組範圍跳轉。媒體預設保存在本機磁碟，也可存放於 S3。
- Docker 更新時容許短暫斷線並自動重連，保留目前畫面與播放位置；新版就緒後由使用者選擇立即重新整理或繼續使用，不強制刷新。
- 將影片整理到具名資料夾、搜尋影片庫、封存或還原資料夾、標記收藏，並從上次儲存的播放位置接續播放。影片清單顯示播放紀錄：已看完的影片標示「✓ 已看完」（播放進入影片最後 1.5 秒即視為看完，與續播判斷一致），看一半的顯示「上次 3:20」這類位置，尚未觀看的不標示。
- 貼上 yt-dlp 支援的公開影片頁面網址即可匯入影片；YouTube 播放清單會先顯示可用影片清單，選取要匯入的項目後才建立影片與背景工作。不可用的項目會略過並回報數量；一般單部影片網址仍直接匯入。
- 重新抓取以取代來源網址匯入、下載原始影片，或下載包含摘要與逐字稿匯出的 ZIP 壓縮檔。
- 匯入 ASS、SRT、WebVTT、JSON 或純文字逐字稿。ASS 的 Dialogue 還原成片段文字：`\N`、`\n` 變成換行、`\h` 變成空格、`\{` `\}` 還原成大括號、`{\fs}` 字級覆寫保留，其他覆寫標記（定位、動畫、卡拉 OK 等）移除；WebVTT 匯入會解碼字元參照。JSON 可包含雙語片段及其原始毫秒時間碼。
- 先在本機執行 FFmpeg 靜音偵測，再將僅含語音的片段送往相容於 OpenAI 的轉錄 API。逐字稿會還原原始片段的位移量；長影片的片段會平行送出（`VIDORA_TRANSCRIPTION_CONCURRENCY`，預設 4），且每段都以輸入端 seek 擷取，不必為每個片段重新解碼整部影片。短暫停頓會留在同一個片段內，每次請求最多涵蓋 `VIDORA_TRANSCRIPTION_CLIP_SECONDS` 秒（預設 120，可設 10–240），因此一小時的對話影片約三十次請求就能送完，而不是每個停頓各送一次。
- 選擇轉錄語言、直接在行內校正原文或譯文，並在逐字稿變更後重新產生摘要。網頁不再於播放器旁顯示逐字稿面板：逐句編輯器位於獨立的 **字幕編輯** 對話方塊，從 **更多動作** 選單開啟，讓閱讀欄位保有完整寬度供摘要與 Ask AI 使用。
- 批次校正字幕：可跨原文、譯文或兩者進行搜尋與取代，使用字面文字（預設）或正規表示式，並提供大小寫敏感開關與取代次數上限，另有 **移除字面 \N** 開關，用於移除部分字幕檔留下、代表換行的兩個字面字元。**批次校正** 會在寫入任何內容前預覽結果，然後儲存為一個新的修訂版本；**版本** 會列出保留的修訂版本，讓較早的字幕集可讀回並比較。字幕片段 ID 保持穩定，若儲存所依據的修訂版本已過期，會回應 `409`，因此兩個分頁無法互相覆寫。每個片段的行內編輯器也可將其與上一個或下一個片段合併、刪除，或調整時間；這些編輯使用同一個批次端點、保留存留片段的 ID，並產生一個修訂版本。
- 將轉錄校正與翻譯術語分開。**轉錄校正詞庫** 最多可保存 200 條字面 `wrong → right` 規則（每個欄位 120 個字元），在轉錄後、翻譯前套用於辨識出的原文。比對採字面（絕不使用正規表示式），ASCII 部分區分大小寫，且需要 ASCII 字詞邊界，因此 `cat` 不會比對到 `concatenate` 或 `cat_1`；漢字不屬於字詞字元，因此中文規則仍可在句子中比對。同一位置上以最長規則優先，取代不會連鎖（`A → B` 與 `B → C` 會留下 `B`），整個處理程序是對原文的一次掃描。新工作會快照規則及其起始修訂版本，因此規則變更後重試仍可重現相同輸出；未比對到任何內容的處理不會建立修訂版本，未校正的原文會保留為字幕修訂版本。編輯在單一對話方塊中完成並有未儲存變更保護；若儲存所依據的修訂版本已過期（`409`），會保留本機草稿，遠端修訂版本仍可讀取。
- 以 AI 多層迭代校正逐字稿。轉錄完成並套用校正詞庫後、翻譯之前，工作會以 AI 分批校正原文：每一批都以「逐字稿語言、影片主題（預設為影片標題）、校正詞庫、術語表與前一段已校正的原文」為語境。預設兩層——第一層校正語音辨識的錯字並整理字幕格式，第二層比對原始片段覆核，保留刪除填充音、修正標點與大小寫等正常校正，還原前一層實質增刪或改寫意思的內容——層數可用 `VIDORA_AI_CORRECTION_PASSES`（0–4，0 關閉），`ai_correct` 工作也可用 `passes` 與 `theme` 參數覆寫部署預設。模型修正同音字、近音字、拼寫、標點、大小寫與專有名詞（同一術語全片採一致寫法、縮寫使用標準大寫、英文採美式拼字、單一峰值與第一個極小值等單一個體用單數），長句在語意完整處斷句，插入語、非限定 which、連接句子的 so／and 與同位語數字兩側加逗號，引導子句與主要子句同段時加逗號、段尾不留懸空逗號，刪除口吃重複與 um、uh、嗯、呃 等填充音（重複包含連續重複的多字詞、片語、數字與跨段重複的字詞；整段都是重複或只有填充音時原樣保留，新句子的刻意重複與 so、like、you know 等口語用語照常保留），複合詞與作修飾語的數字加單位採連字號寫法（例如 three-dimensional、diffraction-limited、high-NA、half-maximum），公式、百分比與帶單位數值使用阿拉伯數字，百萬以上的數目與次方序數也用阿拉伯數字（例如 3 million、minus 9th）；不得改寫、摘要或增添內容，也不得合併字幕、拆分字幕或翻譯；回覆以逐片段驗證，空白、大幅刪減或大幅膨脹的回應會以同一批重試，持續失敗才中斷工作，批次進度會存進工作檢查點，重試從未完成的批次接續。全部層次完成後一次寫入：只更新與原文不同的片段，未校正的原文先封存為字幕版本（`ai-transcript-correction`），字詞時間清除、既有譯文以保守對應重新掛回，閱讀產物標記為需更新。`transcribe`／`pipeline` 工作會自動執行此階段；只有語音服務、沒有對話 AI 的工作僅跳過校正而不失敗。`ai_correct` 是獨立的工作種類，可用來校正已存在的影片或只匯入字幕的影片（不需要媒體檔）。
- 設定 AI API 金鑰後，影片上傳與網址匯入會啟動背景轉錄、翻譯、摘要與小節產生。工作會在頁面關閉後繼續、在伺服器重新啟動後從最後完成的階段接續、可取消或重試，並將進度、日誌與錯誤保存在 SQLite。處理狀態只在 **處理工作** 顯示；影片上方不再顯示 AI 轉錄、小節之類的進度、完成或錯誤提示，工作中心仍是完整的狀態、錯誤與日誌入口。
- 以符合上下文的批次將字幕翻譯成台灣繁體中文，並使用每部影片專屬的術語表讓技術用語保持一致。譯文採台灣用語與學界常用譯名（例如分布、摺積、螢光團、半高強度、受繞射限制）並全片一致，equation 用方程式、imaging 用成像；原文縮寫保留縮寫（NA 譯作數值孔徑），不以括號附註原文或縮寫；字幕結尾不加句號、逗號、頓號、分號或冒號，句首的連接詞後加逗號，探問原因或方式的問句可用「呢？」，不使用引號「」『』與刪節號……，中文與英文、數字或希臘字母之間加半形空格；公式與計算式的數字、次方用阿拉伯數字（例如 2 乘以光的波長、10 的負 9 次方），百萬以上的數目用阿拉伯數字加萬（例如 300 萬），年代換算成世紀，歷史科學家用通用中譯（恩斯特・阿貝），機構名稱保留品牌名、描述部分照常翻譯（Nikon 成像中心）。轉錄與字幕分段保持分離：保留供應商提供的字詞時間、允許為目標語言可讀性編輯／合併／分割翻譯片段，並保留來源片段與字詞範圍的對應。若無字詞時間，使用原始片段的時間範圍，而不是自行發明字詞層級對齊。在播放器中預覽對應的翻譯時間，並匯入／匯出 JSON v2 以保留獨立的翻譯片段及其來源對應。
- 自動翻譯影片標題。當標題被輸入、從網址匯入或重新命名時，設定的 AI 服務會將其轉為自然的台灣繁體中文標題，並存放在 `translated_title`，與未更動的原文並列。播放器標頭與麵包屑會先顯示譯文、下方顯示原文，影片庫搜尋則可比對任一標題。沒有 AI 金鑰、呼叫失敗，或用戶端提供明確翻譯時，仍會儲存原始標題，且不會顯示過期的翻譯。
- 播放字幕僅提供 **無／中文／雙語** 三個選項，並以完整的 ASS 參數集設定樣式：字型家族／大小／粗體／斜體／底線／刪除線、四種顏色與 `&HAABBGGRR` 透明度、外框／陰影群組（邊框樣式、外框寬度、陰影深度）、九宮格對齊與左／右／垂直邊界、縮放／間距／旋轉，以及進階樣式名稱、編碼與 `{\\fs}` 開關。全部 25 個欄位都來自伺服器擁有並傳送給頁面的單一結構定義，因此介面繪製的控制項範圍與伺服器強制執行的範圍完全一致，預覽顯示的值就是 ASS 檔案收到的值；計畫中的六個參數群組均已涵蓋，僅儲存上／中／下位置的影片會一次性移轉為對應的九宮格值，因此位置不會被重設。開啟 `{\\fs}` 會讓作者在文字中的字級覆寫保留在匯出檔中，預設則會跳脫大括號，避免多餘文字改變外觀——無論哪種方式，儲存的片段文字都不會被修改。可匯出 ASS、VTT、SRT 或 JSON，並建立內嵌字幕的影片副本。ASS 時間碼採 `h:mm:ss.cc`，以四捨五入量化到百分之一秒；WebVTT 匯出會把 `&`、`<`、`>` 跳脫成字元參照（SRT 保持純文字），可直接通過嚴格的 WebVTT 解析器。播放器下方字幕列的格式按鈕只改變螢幕上的呈現——絕不下載檔案，也絕不動到播放頭、暫停狀態或音量——下載格式在匯出選單中另行選擇。一般 WebVTT 播放不顯示技術說明；切換為 ASS 時，保留近似呈現與原生全螢幕備援的限制提示。字型家族、大小、粗細、顏色、外框、陰影、九宮格位置（也會移動預覽文字欄）、左／右邊界與縮放／間距／旋轉，都是匯出所用的相同儲存值，而垂直邊界與 ASS 專屬欄位在輸出檔中則是精確值。**重設為預設樣式** 是一鍵完成：會將每個樣式欄位還原為結構定義預設值，且不動字幕文字。字幕參數會記住最後一次實際調整的值（樣式欄位與 ASS／VTT 格式），並自動套用到新建立的影片；播放語言與術語表不在此限。分享頁訪客的調整同樣會記住，同一個分享內尚未自己調整過的影片沿用訪客最後一次的值，各影片自己已存的調整永遠優先，**恢復分享者預設** 可一鍵清除該影片與記住的全部調整。外框／陰影群組是單一儲存樣式，因此播放與 ASS 匯出（以及由此寫入的影片副本）都使用相同值，匯出的 ASS 樣式行會帶有所選的 `BorderStyle`、`Outline` 與 `Shadow`。播放器與輸出語言預設為目前使用中版面配置的標準語言模式（沒有使用中版面配置時為雙語）；播放時原文模式會改用雙語，輸出仍保留原文選項。明確指定語言會覆寫各自的預設。播放器的 **無** 只會關閉播放字幕（包含原生字幕軌與覆蓋層），僅供播放器的語言覆寫不會改變輸出預設值。背景匯出／內嵌副本會固定其語言與要求的版面配置快照以供重試。字幕包一律包含原文／譯文／雙語 WebVTT 與雙語 SRT／ASS，即使使用中的版面配置只有單一語言。內嵌副本支援：MP4、M4V 與 MOV 使用 SRT；MKV 可使用 SRT、WebVTT 或 ASS，並將所選語言與格式寫入字幕軌中繼資料。匯出與燒錄的 ASS 字幕會沿用字幕設定中所選的大小、顏色、位置、背景方塊、外框與陰影，而不是固定樣式。
- 為問題檢索逐字稿段落，並顯示附時間戳記的來源。每部影片各自保存個人對話，因此重新開啟影片會還原其問題與回答；清除對話會刪除個人聊天內容，但不刪除另存 90 天、僅完整管理員可查閱的提問管理紀錄。一般使用者與其他觀看者無法讀取你的個人對話。每個問題都會記錄提問時刻、摘要修訂版本與影格選擇，因此回答可追溯至其上下文。擷取畫面會固定該時刻：預覽、時間標記與下一個問題都指向同一張快照，播放可繼續進行而不移動上下文。標記會變成可跳回擷取時刻的控制項；移除圖片會回到即時播放頭且不傳送影像；切換影片會捨棄舊快照。全新的原始摘要會連同其來源字幕修訂版本提供給模型；由較舊字幕產生的摘要會被拒絕，回答也會說明；檢索到的片段會與擷取時刻前後的片段串接，全部都在同一個上下文預算內。回答生成期間，檢視者可停止（停止按鈕，或問題輸入框中的 `Esc`）：伺服器會將該次生成標記為已取消、不將問題與回答寫入個人對話（已提交的問題仍依管理紀錄政策保存），且已取消的識別碼永遠無法復活，因此停止或清除的回答不會重新出現。問題屬於提問時所在的影片：若檢視者在回答仍在生成時切換影片或清除對話，遲到的回答會被丟棄，不會出現在另一部影片，也不會作為上下文隨下一個問題送出。設定 AI 後，Ask AI 也可包含擷取的影片畫面與選用的 SerpKite 或 Exa 搜尋結果。開啟網路搜尋時，會先以一次模型呼叫，依檢索到的逐字稿片段、目前的播放時刻，以及（模型支援畫面時）擷取的畫面，為問題撰寫一組搜尋關鍵字，再以關鍵字去找佐證資料；關鍵字無法生成時會退回原始問題搜尋，並在回答的提示中說明。整片簡介、核心內容、重點、關鍵概念或操作步驟類問題會輸出結構化整理：主題標題、講者簡介與分節說明；簡介類以 📌 核心問題、🔑 編號重點與 💡 一句話總結呈現，概念與操作類依問題面向分節（如「一、關鍵概念」「二、實務操作建議」），實務操作建議涵蓋影片示範流程與由內容推得的評估、判讀提醒；每個要點標註逐字稿的單點或區間時間戳（保留實例與具體數字），限制處以「注意：」或 ⚠️ 標示並以一句話總結收尾；時間戳只引用逐字稿標註的時間，單一細節問題則維持精簡。
- 產生兩篇導讀與四篇摘要（原文與繁體中文），並可閱讀或複製九種摘要／逐字稿檢視。每個產生的成品都會記錄其來源字幕修訂版本，因此每條編輯路徑（行內片段儲存、批次校正、重新匯入、重新翻譯、來源切換）都會保留最後可讀版本並標記為需要更新，而不是默默刪除；保留的舊版本仍保存在伺服器（`GET /api/videos/{id}/reading-versions`），閱讀視窗不再顯示入口。模型撰寫的成品會以受控的 Markdown 檢視呈現——標題、段落、清單、引用、程式碼區塊與連結——以 DOM 節點建構，絕不當作標記，因此文字中的 HTML 會保持為可見文字，只有絕對 http(s) 網址會變成連結；逐字稿檢視保留自己的換行，絕不將片段變成清單項目。**複製內容** 會複製儲存的文字，而不是呈現後的版面，因此複製的內容仍可貼回為 Markdown；長內容只會在閱讀區內捲動。
- 將閱讀素材下載為文字 ZIP、將字幕下載為字幕 ZIP（WebVTT、SRT、ASS 與 JSON），或兩者一起下載；每個壓縮包都會以 README 開頭，註明字幕修訂版本與任何需要更新的成品。**建立內嵌字幕副本** 與 **背景輸出字幕影片** 都會開啟同一個選擇視窗，在佇列任何工作前詢問輸出語言（原文、繁體中文或雙語）與格式（SRT、WebVTT 或 ASS）。視窗會列出支援的容器格式，只提供目前容器能容納的格式——MP4、M4V 或 MOV 僅限 SRT，MKV 可接受全部三種——並在工作開始前說明降級情況，而不是默默變更；完全無法承載字幕的容器不能提交，字幕模式 **無** 也不再自行決定輸出語言。字幕影片也可作為可追蹤的背景工作呈現（**背景輸出字幕影片**）：工作中心會顯示其進度並提供完成檔案下載，影片本身的媒體則保持不變。**建立內嵌字幕副本** 會佇列同類工作，產生包含所選字幕的獨立影片，因此原始影片永遠不會被改寫；工作中心會提供開啟副本的選項，失敗的工作會移除建到一半的副本，而不是留下空白影片。格式與容器會在佇列前檢查，因此 MP4 永遠不會接受它無法容納的 WebVTT 或 ASS 軌，降級也會在工作開始前說明。長錄影會分段摘要後再合併，因此逐字稿的每一分鐘都會納入：不會被截斷，工作也會回報目前正在摘要哪一段。
- 版面依操作習慣分區，避免擁擠：左側是影片庫（資料夾、影片清單，勾選影片時底部會換成批次移動列，可收合成圖示軌道）；視窗高度低於 800px 的低解析度螢幕會自動收緊側欄（間距與工具列縮小、影片列改單行標題與小縮圖、時區選單改用小控制項高度、隱藏版本號），優先保留資料夾與影片清單；中間是影片，字幕模式與畫面格式按鈕就在影片正下方，影片標籤在其後，播放器下方不再重複顯示檔名、大小、時長或字幕片段數；頂部列只放常用的 **閱讀**、**分享**、**小節**、**Ask AI** 與 **更多動作**，所有其他動作依 **字幕**、**AI 處理**、**語音語言**、**匯出與下載**、**影片**、**其他** 分組，**刪除影片** 單獨放在最後。右側面板以分頁提供 **Ask AI**、**小節** 與 **字幕樣式**，空間不足時改為浮動層，手機上改為全螢幕。手機版的主要工具移到底部列，對話框改為從下方滑出的面板；文字最小為 12px，觸控裝置的控制項至少 44px，輸入框為 16px 以避免 iOS 自動放大。所有視窗不論作業系統是淺色或深色都使用同一套深色外觀。
- 使用播放與導覽鍵盤快速鍵——包括加速快轉（重複按 `←`／`→` 會依序移動 5、10、20、40 秒）、以 `↑`／`↓` 切換上一個問題，以及以 `Esc` 停止生成——應用程式內建說明；對話方塊擁有鍵盤，因此其後方的內容不會播放、跳轉或切換影片，關閉對話方塊會將焦點還給開啟它的控制項。每個對話方塊都透過同一個輔助函式開啟與關閉，這正是行為一致的關鍵。將影片、逐字稿、資料夾、設定、摘要、收藏與播放進度儲存在 SQLite。
- 重新命名影片與資料夾、為影片設定專屬標籤、依標籤篩選影片庫，並以影片本身的標題、翻譯標題或檔名搜尋影片。影片庫只在瀏覽器中記住資料夾與封存分頁；未指定影片的工作區入口不會自動開啟第一部或上次觀看的影片，切換資料夾後也會等待使用者選片。主動點選影片後仍會還原其播放進度，但不自動播放；`/workspace#video=<id>` 可直接開啟指定影片，舊的 `/#video=<id>` 連結也會轉至工作區。
- 為每部影片選擇口說語言：自動偵測、單一固定語言，或最多四個候選語言。列出 32 種語言及其區域變體，區域變體會送出共用的供應商代碼。候選模式仍允許供應商偵測語言，然後在選擇旁回報偵測到的語言；若結果不在候選範圍內會標示，而不是假裝已遵守限制。匯入前（新增影片對話方塊）、上傳檔案、重新轉錄與重新執行完整處理流程時，都使用相同的選擇器與相同的 `{mode, ids}` 承載資料，因此不必重複選擇；匯入會將選擇記錄在影片上，單次工作則會固定該選擇而不改變影片本身的設定。
- 管理全帳號的術語翻譯詞庫，並有修訂版本檢查，因此兩個分頁無法默默互相覆寫。翻譯時會合併帳號詞庫與每部影片自己的術語，並以影片的用語優先。
- 將每個長時間操作都排入同一個背景工作服務：轉錄、翻譯、摘要產生與字幕呈現各自建立工作，工作會在頁面關閉後繼續、從最後完成的階段接續，並可從 **處理工作** 取消或重試。檢視器不再等待長時間的同步請求，第二次點擊也無法將相同工作重複排入佇列。
- 啟用 Google 登入時，新帳號預設可註冊為「訪客」；管理員可在後台關閉新帳號註冊，但不影響既有啟用帳號登入。完整管理員可搜尋及篩選所有成員、核准訪客成為使用者、降級、停用／還原及撤銷登入。產品成員角色（管理員／使用者／訪客）與部署維運角色（admin／operator／viewer）分開管理；既有獲准帳號保留為使用者，部署保護的管理員不會被降級。訪客在分享頁使用 Ask AI 時與使用者共用同一套帳號每月 AI 額度；訪客不能呼叫私有 AI API。
- 登入使用者可在「觀看紀錄」查看個人分享影片播放進度，並跨登入與裝置接續播放。紀錄只屬於目前帳號，不會揭露已撤銷／失效分享的標題或縮圖；每次續播仍須重新驗證分享連結、密碼／Email 與有效期限。未登入觀看不會保存個人進度。訪客可觀看仍授權的分享影片，但不能上傳、匯入、建立或管理私有影片／資料夾／字幕／分享，也不能使用私有 AI 功能（分享版 Ask AI 屬於該頁面，不會接觸私人影片庫）。
- 啟用登入後，將影片或資料夾透過可撤銷、可設密碼與期限的獨立連結分享給免註冊訪客；支援觀看上限與統計、限定 Google 帳號驗證（不寄送驗證碼）、視覺浮水印，以及不更換網址的分享設定編輯。連結可**撤銷**（停用但保留紀錄）或**永久刪除**（分享清單移除，並一併刪除該連結的觀看統計與相關紀錄，無法復原；分享中的連結刪除後已開啟的播放頁會停止授權）。
- 開啟 **管理後台**（`/admin`）進行依角色範圍的維運：使用者、AI 供應商與加密金鑰、請求／錯誤歷史、告警、備份、成本估算與預算、品質分析、管理員稽核、跨使用者工作、健康檢查、CSV 匯出、保留政策，以及 30 天總覽。角色只來自部署環境變數。後台與工作區共用同一套版面規範：文字不小於 12px、按鈕與欄位至少 40px 高（觸控裝置 44px）、相鄰可點目標至少 8px；窄螢幕上表格自動改為卡片、對話框改為由下方滑出的面板，操作不會藏在橫向捲動裡。
- 可選擇使用 ChatGPT Desktop 本機 stdio MCP，以唯讀方式搜尋 Vidora 錯誤紀錄；設定與隱私限制見[本機 MCP 說明](docs/chatgpt-mcp.md)。
- 保留先前的字幕修訂版本與閱讀素材版本，因此取代來源、重新轉錄、翻譯或編輯字幕都不會破壞先前的結果。

## 字幕顯示大小

播放字幕依實際可見的影片畫面縮放，與 ASS 匯出共用 1920×1080 樣式座標，不會因原始影片解析度較低、切換 WebM 或中繼資料載入而突然變大。預設字級 22 在 640×360 畫面約為 14px；放大播放器或進入全螢幕時會跟著畫面放大，雙語字幕仍保留原文較小、譯文為主的層級。

可在 **字幕樣式 → 文字 → 字級** 繼續調整大小。播放縮放不修改字幕文字、時間碼、已儲存的樣式設定或匯出檔案。

## WebM 優先播放

私人影片、單片分享與資料夾分享共用 WebM 優先播放策略。伺服器在有授權的播放請求中，按需以 FFmpeg 產生真正的 VP9／Opus WebM 副本（最高 1280×720、30 fps，保持比例、不放大原片）。不只是改副檔名或 MIME。瀏覽器不支援 WebM、副本尚在準備、FFmpeg／編碼器不可用或轉檔失敗時，仍嘗試播放原始影片；回退是否能播放仍取決於瀏覽器對原始編碼的支援。正常播放、背景準備與回退不顯示技術狀態；只有實際播放失敗、連線中斷或來源變更時才提示觀看者，恢復可播放後會清除播放錯誤提示。

轉檔在背景執行，預設一個 worker、FFmpeg 兩條執行緒，最多八個待處理工作，單次最長六小時，避免每個觀看者各啟動轉檔。產物位於 `VIDORA_DATA_DIR/playback`，即使原片在 S3，播放副本仍保存在本機。快取依來源版本隔離，採 10 GiB／七天的清理政策；處理中原片暫存與輸出仍需要額外工作磁碟空間，10 GiB 不是所有暫存用量的硬上限。服務啟動與下一次轉檔前會以跨程序鎖安全回收中斷轉檔的工作目錄，不刪除仍在使用中的暫存。此目錄可於停止服務後刪除並重新產生，不納入原始媒體備份。進度條懸停縮圖的 sprite 快取同理放在 `VIDORA_DATA_DIR/storyboards`（2 GiB／七天清理），首次懸停才產生、單 worker 序列執行，不會與播放轉檔搶併發。

WebM 與原片的串流都維持原有擁有者／分享授權、撤銷及 Range 跳轉檢查；播放格式不會改變原片、原始下載、字幕輸出或影片分享網址。

## 選擇匯入 YouTube 播放清單

1. 在 **新增影片 → 影片網址** 貼上公開播放清單網址。若網址同時帶有 `v` 與 `list`，先選擇 **只匯入目前這一部影片**，或 **預覽播放清單，再選擇要匯入的影片**。
2. 預覽只讀取中繼資料，不建立私人影片／背景工作、不下載影音、不呼叫 AI。清單顯示原始順序、標題、縮圖、YouTube 提供的片長，以及私人、已刪除、受限或重複項目的略過原因。沒有固定的前 100 部上限；若 YouTube 回報的總數大於已讀取內容，介面會明確標示不完整，而不宣稱已取得完整清單。
3. 勾選個別影片，或搜尋標題／影片 ID 後按 **全選目前搜尋結果**。搜尋不會清除隱藏項目的勾選；**清除全部選取** 則連隱藏選項一起清除。選取數量會即時更新，無法提供的項目不能勾選。
4. 檢查或調整目的資料夾與語音語言（自動、固定或候選），再按 **匯入所選影片**。只有勾選項目會依播放清單順序加入資料夾，各自建立可追蹤的下載／處理工作；某一部後續變成私人或下載失敗時，工作中心會顯示該部的失敗原因，不影響其他工作。未設定 AI 時仍可先下載影片。

預覽快照只屬於目前帳號，有效 **30 分鐘**，保存在同一個 SQLCipher 加密資料庫中。**取消選擇**、關閉視窗、變更網址或匯入模式會取消舊預覽；已取消或過期的快照不能排程，請重新預覽。預覽期間仍可更改資料夾與語言，按下確認後設定與選取暫時鎖定。

API 使用 `POST /api/videos/import-url` 建立預覽（`import_mode: "playlist"`；混合網址可改為 `"single"`），以 `POST /api/videos/import-url/confirm` 傳送 `preview_id`、快照中的 `selected_ids` 及選定的 `folder_id`／`language_selection`；不能以任意影片網址取代項目 ID。重複 ID 會去重，順序以快照為準。取消使用 `POST /api/videos/import-url/cancel`。確認會在單一資料庫交易中消耗快照並建立影片、工作與初始事件；相同確認在重送、並行請求或伺服器重啟後都回傳原結果，不重複建立資料。對已使用的快照改選影片、資料夾或語言會收到 `409`；確認已取消／過期的快照也會收到 `409`，不屬於目前帳號的快照為 `404`。一般單部影片網址仍直接回傳單部影片與工作，不經播放清單選擇。

## 在本機執行

需求：Go 1.27 或更新版本，以及可用的 C 工具鏈（macOS 的 Xcode Command Line Tools 或 Linux 的 `build-essential`），因為 SQLCipher 以 CGO 靜態連結。自動轉錄需要 FFmpeg 與 ffprobe；FFmpeg 也用於 WebM 播放副本（需支援 `libvpx-vp9`／`libopus`），以及在網址匯入時合併分開的視訊與音訊串流。只有在設定 S3 儲存時才需要 AWS 認證。網址影片匯入使用 `yt-dlp`，這是應用程式唯一的外部 Python 工具（`pipx install yt-dlp`），請確認它在 `PATH` 中。YouTube 匯入還需要在 `PATH` 中有 Deno 2.3 或更新版本；請依[官方說明](https://docs.deno.com/runtime/getting_started/installation/)安裝。Docker 映像檔已包含 yt-dlp、Deno 與 FFmpeg。

```sh
# 產生一次並安全保存：兩個變數只放在環境或機密管理工具，不要提交
export VIDORA_DATA_DIR="$PWD/data"
export VIDORA_DATABASE_KEY="$(openssl rand -hex 32)"
vidora_build='-tags sqlite_fts5 sqlite_json1'
go run $vidora_build ./cmd/vidora-ciphercheck selfcheck
go run $vidora_build ./cmd/vidora
```

Go 伺服器只讀環境變數，不會載入 `.env`；`.env.example` 是給 Docker Compose 的 `env_file` 用的。前端執行檔 `static/*.js` 是編譯產物、**不入版控**：本機首次執行前（以及每次更新前端原始碼後）需另裝 Node 26，以 `cd frontend && npm ci && npm run build` 產生；缺少產物時伺服器仍會啟動，但頁面只會有靜態內容、沒有互動功能。開發前端時可改用 `npm run watch` 持續編譯。

開啟 <http://127.0.0.1:8000> 瀏覽公開官網首頁，點選 **進入工作區**（`/workspace`）管理影片與開始學習。首頁沿用工作區的深色、青綠色風格，產品畫面為靜態示意，不會請求私人影片資料或載入媒體；不需要 JavaScript 也可閱讀功能介紹與進入工作區。應用程式預設繫結至 localhost，並將 SQLCipher 加密資料庫與媒體存放在 `./data` 下。**啟動前必須設定 `VIDORA_DATABASE_KEY`**，新安裝也不會自動產生金鑰；既有明碼資料請先依下方「明碼資料的停機轉換」處理。

### 資料庫整體加密

使用 SQLCipher 4（`github.com/mutecomm/go-sqlcipher/v4` 靜態連結的 libsqlcipher），而非只加密 API 金鑰欄位。完整資料庫頁面、rollback journal 與 WAL 的資料頁均加密；SHM 仍含鎖定／索引中繼資料，不含明碼列。SQLite 暫存資料強制放在記憶體（`temp_store=MEMORY`）；此功能不是整台主機的磁碟加密，請另行保護 swap、休眠、core dump、主機快照與程序記憶體。資料庫以 0600 建立，schema 升級前快照也維持 SQLCipher 加密。實體影片／字幕檔的日常儲存方式不變；檔案名稱、大小及一般應用程式紀錄不在資料庫加密保護範圍。

`VIDORA_DATABASE_KEY` 必須是 64 個十六進位字元（32 個隨機位元組），保存在資料目錄與備份以外的環境設定／機密管理工具，並另行安全備份。它與既有 AI 憑證用的 `VIDORA_KEY_ENCRYPTION_KEY` 是兩把不同金鑰，兩者都需保留。**遺失原始資料庫金鑰，就無法讀取資料庫或還原任何 .vdb 備份**；不要在重啟、升級或搬遷時重新產生。缺少／錯誤金鑰、明碼或既存空資料庫、損壞資料、SQLCipher 不可用都會拒絕存取，不會另建明碼資料庫或靜默清空資料。

驅動程式以 CGO 靜態連結上游 libsqlcipher，已驗證 macOS ARM64 與 Docker `linux/amd64`、`linux/arm64`，保留 FTS5、JSON、外鍵與 WAL 支援，不需自行安裝 Homebrew SQLCipher，執行階段也不需要額外的 `libsqlcipher`。`go run -tags 'sqlite_fts5 sqlite_json1' ./cmd/vidora-ciphercheck selfcheck` 只在新建臨時目錄用隨機測試金鑰驗證靜態函式庫、FTS／JSON／WAL、重開及標準 SQLite／錯誤金鑰拒絕，不讀取部署資料。Docker 每個目標架構建置時也會執行。

### 明碼資料的停機轉換

這是升級的**必要人工步驟**，啟動程序不會自動轉換。先停止所有 Vidora 服務、背景工作、MCP 與外部寫入者，確認沒有其他程序使用資料庫。保留原始資料庫及相符的 `-wal`／`-shm`；不要在轉換前任意刪除 WAL。隔離所有舊明碼檔案與備份，設定並另存新的 `VIDORA_DATABASE_KEY`，再從載入該環境的終端機執行（目的檔必須不存在）：

```sh
# 實際資料檔名依部署而定；此命令只讀來源，輸出全新的加密檔
vidora-archive encrypt-storage database /path/data/vidora.sqlite3 /path/data/vidora.encrypted.sqlite3 --confirm ENCRYPT
# 舊版 ZIP 備份需獨立轉換；正常還原不接受明碼 ZIP
vidora-archive encrypt-storage archive /isolated/old-backup.zip /isolated/converted-backup.vdb --confirm ENCRYPT
```

（等價的原始碼執行方式：`go run -tags 'sqlite_fts5 sqlite_json1' ./cmd/vidora-archive …`。）

轉換會先檢查完整性，保留 schema 版本、FTS、索引、觸發器與已提交的 WAL 資料；輸出在同檔案系統的私有暫存目錄完成加密與驗證後，才以不可覆寫方式發佈。來源保持不變。ZIP 轉換會把封存內的資料庫成員解到 0700 的暫存目錄再以頁面等價方式匯出（不會產生明碼 TAR，也不會把整份備份展開到資料目錄）；資料庫成員上限 512 MiB。超過上限時請從原始資料庫以 `database` 命令轉換，然後建立新的備份。

確認轉換成功後，在服務仍停止時，將舊資料庫及其 WAL／SHM **一起移至受限制的隔離目錄**，再將加密輸出放到原資料庫路徑，保持服務帳號擁有權與 0600 權限；絕不能把舊 WAL／SHM 與新加密資料庫配對。以相同金鑰啟動並驗證影片、搜尋、字幕、使用者與新 .vdb 備份的離線還原。舊的 schema migration SQLite 快照也要逐一使用 `database` 命令轉換。

**來源資料庫、舊 WAL、原始 ZIP、舊快照仍是明碼**。轉換不會刪除它們以免資料遺失；完成並驗證切換及還原演練後，由操作員依保留政策移除／隔離，包含既有主機備份與同步副本。軟體無法保證安全抹除 SSD、檔案系統歷史區塊、快照或遠端備份；需要主機磁碟加密與相應的媒體處置政策。新加密輸出不會回溯保護歷史明碼。

## 登入驗證與 HTTPS 部署

預設僅允許 localhost／`127.0.0.1`／`::1` 的 HTTP 開發存取；未設定 OAuth 時保留本機免登入模式，但跨來源寫入一樣會拒絕。不得以 `0.0.0.0` 配合 HTTP 對外開放。瀏覽器傳輸使用標準 TLS 與瀏覽器憑證驗證，沒有自製加密、略過憑證驗證或信任任意 `X-Forwarded-*` 的模式。

### 管理員可設定的登入限流

完整管理員可在「管理後台 → 登入限流」設定全站政策；一般使用者、viewer、operator 不能讀寫此設定，也沒有個人停用開關。`GET /api/admin/login-rate-limit` 讀取、`PUT` 以完整 JSON `{ "attempts": 10, "window_seconds": 300, "cooldown_seconds": 600 }` 更新；僅接受真正整數，範圍分別為 1–100 次、60–3600 秒、30–86400 秒。政策存於 SQLCipher 資料庫，migration 自動建立保守初始值 10 次／300 秒、冷卻 600 秒；重啟仍保留，更新對後續要求生效，並寫入管理稽核。既有冷卻不因調整而提前解除。

登入啟動（啟用 Turnstile 時包含 Siteverify）與 OAuth callback 各自使用獨立的固定時間窗 bucket；所有被接受的成功、失敗、缺碼／無效 state 嘗試均計數，不因成功重設。超過次數的要求先回應 `429`、整數秒 `Retry-After` 與 `Cache-Control: no-store`，不發出 Cloudflare／Google 驗證要求、不消耗 callback state；超限要求不延長冷卻。登入頁顯示倒數、阻止重複提交，callback 限流頁提供回登入頁的冷卻提示。格式／傳輸／來源檢查先行拒絕的請求不計數；已登入使用者的啟動導回首頁、本機免登入與 `/healthz` 不消耗額度。訪客分享 password／OTP 保留原本獨立限流。

預設 `VIDORA_TRUST_PROXY_CLIENT_IP=0`，限流僅用實際 TCP peer IP（IPv4／IPv6 正規化、IPv4-mapped IPv6 合併），不使用 XFF／X-Real-IP 決定 bucket，因此代理後所有訪客共享該代理額度，適合保持舊部署相容；登入活動與裝置資訊的 IP 則獨立解析，見下方說明。若需依訪客計數，必須先完成下方代理覆寫契約，再設定 `VIDORA_TRUST_PROXY_CLIENT_IP=1`：只支援已配置 canonical HTTPS origin 及可信 TCP proxy 的公開模式；啟用後每個代理請求必須有**恰好一個純 IP 的 `X-Forwarded-For`**，缺漏、重複標頭、逗號鏈、空值、port、IPv6 zone ID 或畸形值一律 403。`Forwarded` 仍禁止，`X-Real-IP` 不作來源依據；本機 HTTP 仍拒絕 forwarded 標頭。不要讓任意瀏覽器提供的 XFF 決定 bucket。啟用 `VIDORA_TRUST_CLOUDFLARE_IPS=1` 且 TCP peer 位於 Cloudflare 邊緣網段時，訪客 IP 改取**唯一且 canonical 的 `CF-Connecting-IP`**，僅在該標頭完全缺少時才回退為上述單一純 IP 的 `X-Forwarded-For`；`CF-Connecting-IP` 重複或畸形時選項 1 同樣回應 403，且不會改用 `X-Forwarded-For` 補救，詳見「選用：信任 Cloudflare 邊緣網段與 JA4」。此選項只接受 `0`／`1`，需重啟套用。

計數與冷卻由單程序 lock 原子保護，最多 8192 個來源／階段 bucket；容量滿時先清理失效項目，仍滿就拒絕新來源（不淘汰有效冷卻或計數）。重啟會清空計數／冷卻，但不清除政策。與既有 OAuth state／Turnstile replay cache 相同，**只支援單一服務程序**，不提供多副本共享限流；不能依賴 sticky session 實現全站額度。多副本／重啟間強制防濫用應在可信入口加獨立共享限流；這不是 DDoS 防護。政策被設得很嚴格可能使共用 IP 的管理員也暫時無法登入，請先評估 NAT／代理拓撲。

### 高耗能 API 限流

完整管理員可在「管理後台 → API 限流」調整四個政策：Ask AI 提問、影片上傳、網址匯入與管理端點。預設分別為 30 次／300 秒、10 次／600 秒、5 次／600 秒、240 次／60 秒，各自具有 60、120、120、30 秒冷卻；上傳與網址匯入另有同時進行上限 2 與 1。`GET /api/admin/api-rate-limits` 讀取、`PUT` 以完整 JSON 物件更新；每個政策都必須包含 `enabled`、`attempts`、`window_seconds`、`cooldown_seconds`、`concurrency`，僅接受真正整數且不支援並行的政策必須將 `concurrency` 設為 0。設定存於 SQLCipher 資料庫（migration 28），更新寫入管理稽核並立即對後續要求生效。

被拒絕的要求回應 `429`、整數秒 `Retry-After` 與 `Cache-Control: no-store`；既有冷卻不因重複觸發而延長。計數以帳號為鍵，管理端點以管理員帳號或來源 IP 為鍵；上傳與匯入的並行名額在要求完成或失敗後釋放。分塊上傳只在建立工作階段時計一次並立即釋放並行名額，後續區塊不計次數，改由每位使用者最多 2 個進行中工作階段與全站 64 個的上限控制。計數與冷卻只存在單一服務程序的記憶體，重啟後歸零，**不支援多副本共享限流**；多副本部署仍需在可信入口加上共享節流。此機制不是 DDoS 防護，也無法阻止刻意輪替大量帳號。

每次拒絕（同一鍵最多每 5 秒一筆）會寫入 `api_rate_limit_events`，保留 30 日並由定期維護清除；後台顯示最近 24 小時拒絕次數。通知中心可在 15 分鐘內拒絕次數達門檻時發出 `rate_limit` 告警，門檻與開關位於「通知設定」。

### AI 模型呼叫與重試限制

完整管理員可在「管理後台 → AI 服務管理」為每個自訂 AI 服務（模型）各自設定五個參數：**失敗重試次數**（0–10，預設 3）、**錯誤等待秒數**（1–3600，預設 30）、**每分鐘請求數 RPM**（0–10000）、**每分鐘 Token 數 TPM**（0–1000000000）與**每日請求數 RPD**（0–1000000000）；RPM／TPM／RPD 設為 0 代表不限制。設定存於 SQLCipher 資料庫（migration 50）的 `ai_services` 欄位，透過既有 `POST`／`PUT /api/admin/services` 一併送出（`retry_count`、`retry_wait_seconds`、`rpm`、`tpm`、`rpd` 可省略，省略時沿用原值；僅接受真正整數），更新寫入管理稽核並對下一次呼叫生效。

- **失敗重試與錯誤等待**：對話與轉錄呼叫失敗（限流 429、503，或連線在送出前失敗）時，按設定次數額外重試，每次先等待設定的錯誤等待秒數；供應商回傳 `Retry-After` 時以該值為準（上限 60 秒）。重試次數為 0 代表失敗後不重試。環境預設（環境變數）服務為唯讀、沿用內建重試階梯（連線 2／5 秒、限流 5／15／30／60 秒）；需要自訂參數時請用「建立自訂設定」建立自訂服務。
- **排隊節流（RPM／TPM）**：同一模型的對話與轉錄呼叫進入 FIFO 佇列，以固定間隔（60／RPM 秒）依序送出；超過速率的請求排隊等待，不會同時大量呼叫。TPM 依供應商回報的 token 用量計算最近 60 秒視窗，接近上限時新請求排隊等待（單一在途請求可能在自身用量回報前通過）。佇列等待隨工作取消而中止；等待不計入呼叫逾時。此為單一服務程序內的節流，重啟後計數歸零，多副本部署各自獨立。
- **RPD 僅提醒不攔截**：服務清單顯示今日請求數與 RPD 對照，今日數達 RPD 時標示「已達 RPD 額度，僅提醒」；不會拒絕任何呼叫。今日請求數以排隊閘門的記憶體計數為準（本地日界線），服務程序重啟後歸零。

### AI 限額目錄（RPM／TPM／RPD 結構化文件與付費等級）

RPM／TPM／RPD 的參考數值不寫死在程式碼裡，而是存於一份**結構化 JSON 文件**（`schema_version: 1`）：預設路徑 `<資料目錄>/ai-model-limits.json`（Docker 即 `./data/ai-model-limits.json`），可用 `VIDORA_AI_MODEL_LIMITS_FILE` 指定其他路徑。檔案不存在時由內建範本（`internal/limits/seed.json`，本身也是一份可讀的結構化資源）建立一份，之後以使用者的檔案為準——直接編輯該檔（重啟或重新整理生效），或在「管理後台 → AI 服務管理」最上方的「AI 限額目錄」直接修改並儲存（`GET`／`PUT /api/admin/model-limits`，寫回同一檔案並記入管理稽核；上限 1 MiB）。

文件結構為 `providers[] → tiers[]（付費等級）＋ models[] → limits{等級: {rpm, tpm, rpd}}`，每列可附 `source`（原廠文件網址與取得日期）與備註。數值語意：**`null`＝原廠未公布**、**`0`＝明示不限制**、正整數＝公布的額度；模型以 `id` 精確對應服務或 `match` 萬用字元樣式（大小寫不敏感、`*` 任意字元，樣式越長越優先）對應服務的模型名稱，`kind` 可限縮 chat／transcription。驗證會拒絕未知欄位、重複 ID、引用未宣告的付費等級與超出範圍（RPM ≤ 1,000,000、TPM／RPD ≤ 1,000,000,000）的數值；檔案解析失敗時沿用最後一次成功內容並顯示錯誤，不會覆蓋使用者檔案。

每個自訂 AI 服務可綁定一個**付費等級**（`limits_tier`，migration 53，`provider:tier` 格式）或選「自訂」：

- **付費等級**：每次呼叫即時從目錄解析該模型該等級的 RPM／TPM／RPD；改選等級或修改目錄檔案後**下一次呼叫即生效**。目錄未公布（`null`）的項目沿用服務自身的 rpm／tpm／rpd 欄位；目錄沒有符合該模型的項目時整體回退自訂值（服務清單會標示）。編輯表單會顯示目錄真值並鎖定三個欄位；切換回「自訂」時帶入剛才的目錄數值供微調（超過手動欄位上限 10000 RPM 的數值只顯示、不寫入欄位——該數值仍由等級解析生效）。
- **自訂**（預設，與既有行為相同）：完全使用服務自身的 rpm／tpm／rpd 欄位（0 代表不限制，欄位上限 10000／1000000000／1000000000）。

數值來源與查證（2026-11-09 取得）：

- **https://models.dev/ 已查證沒有 RPM／TPM／RPD 資料**（僅有定價與 context／output 上限），故目錄一律以各原廠官方文件為準，每列 `source` 記錄來源網址與取得日期。
- **OpenAI**（Free／Build／Launch／Grow，依累計購買點數）與 **Anthropic**（Evaluation／Start／Build／Scale／Custom）：各模型每級距表。Anthropic 的 token 額度分 ITPM（未快取輸入）與 OTPM（輸出）兩個桶，目錄的 `tpm` 欄採 ITPM、OTPM 記錄於備註；OpenAI／Anthropic 均未公布 RPD（`rpd: null`）。OpenAI 長上下文（>272K／>128K 輸入）另有較低限額，記錄於模型備註。
- **Google Gemini（AI Studio）**（Free／Tier 1／Tier 2／Tier 3）：官方已不在文件公布各模型 RPM／TPM／RPD（僅顯示於需登入的 AI Studio Rate limits 頁面），目錄保留各系列佔位列並附說明，請登入儀表板查看您專案的實際數值後填入；官方仍有公布的 Gemini Omni Flash 每模型表已收錄。
- **Azure AI Speech**（Free F0／Standard S0）：語音轉文字（快速＋批次共用 600 RPM）、即時語音轉文字（官方為**並行上限** 100／1，非速率，故 RPM 欄留空並以備註記錄）、即時／批次 TTS、Voice Live 等；配額以每 Azure Speech 資源計算，無每日上限。

新增供應商、模型或調整任何數值只需編輯這份文件（或後台目錄編輯）；不需要改程式碼。等級選擇器與服務清單的有效值即時反映目前目錄內容。

### AI 備援服務與自動切換

「AI 服務管理」中每個自訂服務都可指定一個同類型的**備援服務**（`backup_id`，migration 51）；備援服務本身可再指定備援、依序形成切換鏈，但不可形成循環（A 備援 B、B 備援 A 會被拒絕）。綁定透過既有 `POST`／`PUT /api/admin/services` 的 `backup_id` 欄位送出（可省略，省略時沿用原值；空字串清除綁定；只能指向同類型的既有自訂服務），更新寫入管理稽核並對下一次呼叫生效。刪除服務時，其他服務對它的備援綁定會自動清除。

- **切換時機**：主服務無法使用時自動改送備援——連線失敗、逾時（沒有回應送達）、401／403（金鑰被拒）、404（模型不存在）、408、429（限流）或 5xx。主服務自身的「失敗重試次數／錯誤等待秒數」用盡仍失敗後才切換；主服務未綁定可用金鑰（停用或金鑰不可用）時直接使用備援，備援停用或金鑰不可用時自動略過、改試下一個。請求內容錯誤（超過模型上下文的 413／overflow 訊息、其他 4xx）**不會**切換，因為備援會拒絕同一個請求；這類錯誤沿用既有縮短提示詞的重試路徑。
- **適用範圍**：對話（Ask AI、摘要、翻譯、章節、標題等）與語音轉錄都支援；轉錄逐段切換，失敗的段落改送備援，已完成的段落不重跑。環境預設（環境變數）服務不支援備援設定，需要時請建立自訂服務。
- **使用紀錄**：每次實際執行的呼叫（含失敗的主服務嘗試與接手的備援呼叫）都以執行服務的名義分開記入 AI 使用紀錄。連線測試／測試轉錄只測所選服務本身，不會自動切換。
- **全部失敗**：主服務與所有備援都失敗時，錯誤訊息會並列主服務與最後一個備援的失敗原因（「主服務與備援服務都無法使用：…（備援：…）」）。

### 已登入裝置與工作階段

登入後可在帳號區「安全性」開啟裝置管理，查看目前有效的瀏覽器工作階段：裝置／瀏覽器、概略位置、最近活動時間與是否為目前裝置。`GET /api/user/sessions` 列出最多 50 筆未撤銷且未到期的 session；`POST /api/user/sessions/revoke-others` 撤銷其他裝置；`DELETE /api/user/sessions/<jti>` 撤銷單一裝置，對目前裝置回 `400`，未知或跨帳號的 jti 回 `404`。撤銷會寫入既有 `revoked_sessions`，該裝置下一次要求即回 `401`，目前裝置不受影響。

Session metadata 存於 `user_sessions`（migration 29），包含 jti、帳號、裝置指紋、User-Agent、IP、建立／最近活動／到期／撤銷時間。最近活動每分鐘最多更新一次；舊版 cookie 於首次讀取時回填。裝置指紋忽略版本號，避免瀏覽器更新被視為新裝置；IP 網段以 IPv4 `/24`、IPv6 `/48` 歸戶。

概略位置預設呼叫 `https://ipwho.is`，可改用 `ipinfo.io` 或完全停用：

```dotenv
VIDORA_GEOIP_PROVIDER=ipwho.is   # 或 ipinfo.io、none
VIDORA_GEOIP_CACHE_SECONDS=86400 # 300–2592000
```

私網、loopback、link-local、保留與 multicast 位址不會送到外部服務；查詢結果快取於 `geoip_cache`，失敗以 300 秒負快取避免重試風暴，請求固定使用 HTTPS、2 秒逾時與 32 KB 上限。啟用外部 GeoIP 表示使用者 IP 會傳送給該供應商，請依部署地區確認隱私與法規要求；`none` 完全不外傳，只顯示 IP。撤銷超過 30 日的 session 與逾期的 GeoIP 快取由定期維護清除。

### 登入活動與異常警示

每次 Google 登入成功，以及已完成電子郵件驗證但未獲授權、或電子郵件未驗證的失敗，都會寫入 `user_login_activity`（migration 30）：時間、IP、User-Agent、裝置類型、狀態與原因，並保存當時的概略位置。帳號擁有者可在「安全性」對話框查看最近 30 天、最多 50 筆紀錄；`GET /api/user/login-activity` 回傳同樣範圍。紀錄保留 90 日，由定期維護刪除。缺少 state、使用者取消或根本沒有 code 的失敗沒有可歸屬帳號，因此不寫入。

每筆登入另記錄（migration 44）不可偽造的**裝置硬體指紋** `device_fp` 與來源證據 `device_signals`，供後台「使用者活動紀錄」回答「該使用者是用哪台裝置登入」：裝置分類（電腦／手機／平板）由 User-Agent 與 Client Hints 的行動標記、硬體型號（`Sec-CH-UA-Model` 等）仲裁；硬體指紋是 HMAC-SHA256 加簽雜湊，金鑰由 `VIDORA_SESSION_SECRET` 經網域分離派生且永不離開伺服器，雜湊輸入涵蓋版本剝除的 User-Agent、品牌列表、行動標記、硬體型號、平台、架構、位元、裝置記憶體與（TLS 在本程序終止時的）連線層參數。防偽造性質：使用者改動任何 header 只會得到一個全新的「新裝置」指紋並觸發 `new_device` 警示，無法計算或重放已知裝置的指紋值；一般瀏覽器／OS 更新不改變指紋，換手機、換架構才是新裝置；訊號彼此矛盾（例如宣稱行動裝置卻是桌面 UA、型號與平台不合）時標記 `device_mismatch` 並在後台顯示「裝置訊號矛盾」警示。登入頁以 `Accept-CH`／`Critical-CH` 向瀏覽器索取硬體提示，使 OAuth callback 攜帶完整證據；轉動 `VIDORA_SESSION_SECRET` 會使所有指紋重置為新裝置。**能力上限**：瀏覽器不對網頁提供真正的硬體序號（MAC／CPU ID），同型硬體＋同版瀏覽器會得到相同指紋；反向代理終止 TLS 時本程序無法自行採集握手層（JA3／JA4 類）訊號，此部署下完全複製受害者全部 header 的進階使用者可產生相同指紋，須由既有 IP／網路／旅行風險旗標與可選的 Turnstile 登入驗證補足（TLS 於本程序終止時，連線層參數自動納入雜湊，此類複製亦會失敗）。若可信代理或 Cloudflare 邊緣 peer（`cf-ja4` 需 Enterprise 與 Bot Management）轉送 `cf-ja4`，登入紀錄會把它存為 `device_signals.ja4`，並在管理後台顯示為「JA4 指紋」；它**僅供稽核**，不納入 `device_fp`（瀏覽器更新就會改變 JA4，納入會讓同一台裝置被誤判為新裝置），單獨的 JA4 也不會建立裝置身分，未採集時為空字串。

登入活動與新建立的裝置工作階段，會獨立於登入限流設定解析訪客 IP：只接受 canonical HTTPS 模式、實際 TCP peer 位於 `VIDORA_TRUSTED_PROXIES`，且代理覆寫為**唯一、單一純 IP 的 `X-Forwarded-For`**；啟用 `VIDORA_TRUST_CLOUDFLARE_IPS=1` 時，peer 位於 Cloudflare 邊緣網段同樣視為可信，並優先採用唯一的 `CF-Connecting-IP`，缺少時才回退為上述 `X-Forwarded-For`。即使 `VIDORA_TRUST_PROXY_CLIENT_IP=0`，有效的訪客 IP 仍會寫入紀錄並用於概略位置查詢，限流仍以代理 TCP peer 計數。缺漏、重複、逗號鏈、port、zone 或畸形值不作來源依據，選項 0 時回退為 TCP peer；選項 1 仍依既有嚴格規則回應 403。不信任 `X-Real-IP` 或未設定的代理，也不從伺服器對外查詢 IP 來冒充訪客。代理必須遵守下方覆寫契約，否則無法取得可信訪客 IP；若仍顯示 `172.26.0.1` 等 Docker gateway，請檢查代理是否送出單一訪客 IP，而非擴大可信網段。舊紀錄無法還原當時未保存的公共 IP；更新並重新登入後，新紀錄與裝置才會使用修正後的 IP。

系統以版本無關的裝置指紋比對既有工作階段；首次使用的裝置標記「新裝置」。同一帳號 15 分鐘內出現 3 個以上不同來源 IP 標記「多個來源 IP」；15 分鐘內累積 5 次失敗標記「連續登入失敗」。若與最近一次成功登入相距 24 小時內、直線距離超過 500 公里且換算速度超過 900 km/h，標記「地理位置異常」。新裝置標記為 `warning`；新來源網段會留下標記，但不單獨提高風險等級；地理位置異常、多來源 IP 與連續失敗為 `high`。GeoIP 為近似城市定位，行動網路、VPN 與 CGNAT 可能造成誤判，標籤僅供使用者自行判斷，不會自動封鎖帳號。

高風險事件會併入管理員通知中心：15 分鐘內高風險事件達「通知設定 → 檢查高風險登入活動」門檻時建立 `login_risk` 告警；有地理位置異常時嚴重度為 `critical`，否則為 `warning`。告警只含事件數與帳號數，不含電子郵件、IP 或 User-Agent。已啟用 Webhook 時依既有通知設定投遞；未設定時只顯示於後台告警，不會寄送電子郵件。

### Google 登入與 Cloudflare Turnstile

完整設定原有 Google OAuth／允許清單後即可登入，**不必同時設定 Cloudflare Turnstile**，本機與公開 HTTPS 模式皆適用。三個 `VIDORA_TURNSTILE_*` 欄位均留空時不啟用人機驗證；Google 登入與登入限流仍正常運作。若要額外啟用 Turnstile，可設定：

```dotenv
VIDORA_TURNSTILE_ENABLED=1
VIDORA_TURNSTILE_SITE_KEY=<public-site-key>
VIDORA_TURNSTILE_SECRET_KEY=<server-only-secret-key>
```

`VIDORA_TURNSTILE_ENABLED` 留空但已設定金鑰時仍自動啟用，保留既有部署的驗證；只填一個金鑰會拒絕啟動，不會悄悄略過。明確設定 `VIDORA_TURNSTILE_ENABLED=0` 可在本機或公開 HTTPS 停用 Turnstile，即使保留舊金鑰；設定為 `1` 則必須具備完整 Google OAuth 與兩個 Turnstile 金鑰。完全未設定 OAuth 時仍維持原有本機免登入模式，且不需要 Turnstile。

啟用 Turnstile 時，請在 Cloudflare 管理介面建立 widget 並允許實際登入 hostname，將 secret 放在部署環境而非 Git。瀏覽器登入使用的 hostname 必須與 `VIDORA_GOOGLE_REDIRECT_URI` 的 hostname 相同；localhost 開發也須一致（`localhost` 與 `127.0.0.1` 不同）。

所有影片工作區與後台的登入入口都先前往 `/login`；該頁才會依設定載入 Turnstile，驗證完成前 Google 登入按鈕維持停用。舊書籤 `/auth/google` 在已啟用 Turnstile 時，以及直接開啟 `/static/login.html`，都會導回正式登入頁，避免略過驗證介面或套用錯誤的頁面 CSP。若驗證指令碼或設定載入失敗，頁面會顯示錯誤且不啟動 OAuth；後台也會區分尚未登入與已登入但沒有管理角色。

一般 Vidora 登入與分享訪客 Google 驗證啟用 Turnstile 時，後端在發出 Google 授權導向前，以有正常 CA 憑證驗證的 HTTPS 呼叫 Siteverify，驗證 `success=true`、預期 hostname、固定 action `login`、最多 300 秒的時效與單次使用。已啟用但設定不完整、網路錯誤或失敗驗證均拒絕登入；直接瀏覽 `/auth/google` 不能繞過已啟用的 challenge。無論是否啟用 Turnstile，OAuth callback 都檢查瀏覽器 state cookie，並消耗伺服器發出的單次、10 分鐘有效 state，然後才執行既有 Google 身分／允許名單驗證及 session 建立。短期 state／重放防護只保存在單一服務程序記憶體；重啟後進行中的登入須重試。目前支援單一 Vidora 程序，未支援多副本登入 state 共享。

### 支援的對外路徑：同機可信 TLS 反向代理

目前沒有公開部署；以下為未來部署設定，不表示已替任何網域簽發憑證或完成真實金鑰整合。

1. 準備指向主機的網域、有效受信任 TLS 憑證及反向代理（例如 Caddy 自動取得憑證）。僅公開代理的 80／443；Vidora 後端不可直接公開。
2. 設定完整 OAuth 及以下環境變數，Turnstile 為選用；Google console callback 必須完全一致：

   ```dotenv
   VIDORA_HOST=127.0.0.1
   VIDORA_PORT=8000
   VIDORA_PUBLIC_ORIGIN=https://video.example.com
   VIDORA_TRUSTED_PROXIES=127.0.0.1/32
   VIDORA_GOOGLE_REDIRECT_URI=https://video.example.com/auth/callback
   ```

3. 同機 Caddyfile 範例（替換範例網域；Caddy 的 DNS／憑證／防火牆前置條件仍須由維運者完成）：

   ```caddyfile
   video.example.com {
       reverse_proxy 127.0.0.1:8000 {
           header_up Host video.example.com
           header_up X-Forwarded-Host video.example.com
           header_up X-Forwarded-Proto https
           header_up X-Forwarded-For {remote_host}
           header_up -Forwarded
       }
   }
   ```

   代理必須覆寫（不是追加或轉送瀏覽器提供的）協定與主機標頭，不可重寫 Origin，不可對 `/s/`、媒體、字幕、Range 或 callback 使用會破壞原始路徑／標頭的轉換，也不可快取個人回應。`VIDORA_TRUSTED_PROXIES` 僅列出實際 TCP peer 的精確 IP／最小 CIDR，絕不能設為所有網路。Caddy 預設保留 Range 與回應標頭；不要加入會破壞影片跳轉的自訂轉換。不要關閉瀏覽器或代理的憑證驗證。

   要讓登入活動與裝置資訊取得訪客 IP，上例 `header_up X-Forwarded-For {remote_host}` 是必要安全契約，不受登入限流選項影響：只能覆寫為 Caddy 實際看見的 TCP client，不能用傳入 XFF 或自動追加的鏈。`VIDORA_TRUST_PROXY_CLIENT_IP=1` 另會使用此 IP 決定限流 bucket，並強制所有代理請求符合單一 IP 契約。Caddy 前若還有 CDN／另一層代理，`remote_host` 只會是該層代理 IP（登入紀錄也會顯示上游代理 IP，仍會共享額度）；請在可信最外層驗證來源、移除使用者提供值，再將唯一驗證過的 IP 安全傳至最末層，未完成前保留選項 0。若 Vidora 直接看到的 TCP peer 就是 Cloudflare 邊緣，可改用 `VIDORA_TRUST_CLOUDFLARE_IPS=1`，見下方「選用：信任 Cloudflare 邊緣網段與 JA4」。其他代理亦必須覆寫而非追加，例如直接面向訪客的 Nginx：`proxy_set_header X-Forwarded-For $remote_addr;`（不要用 `$proxy_add_x_forwarded_for`），並同時保留 canonical Host、覆寫 `X-Forwarded-Proto https`、清空 `Forwarded`；不可隨意啟用 real-IP 重寫來信任未知上游。確保後端只能被明確可信代理連線，否則同一可信網段中的惡意 peer 可偽造訪客 IP。上線前應驗證瀏覽器偽造 XFF 被覆寫、登入紀錄與裝置資訊使用正確訪客 IP，且 `/healthz` 仍只能走原本直接 loopback 例外；啟用選項 1 時另驗證兩個訪客有獨立 bucket，缺少／多值 XFF 被應用拒絕。

4. 公開模式啟動時驗證 HTTPS origin、可信代理、callback 與完整 OAuth 設定；有啟用 Turnstile 時也檢查其完整設定，不符合便拒絕啟動。所有一般請求還須來自可信代理、帶有單一 `X-Forwarded-Proto: https` 及 canonical Host。非可信的 forwarded headers、錯誤 Host／Origin 及跨來源修改會回應 403；沒有 Origin 的非瀏覽器客戶端仍可使用既有 API，但不能用來開始 Turnstile 登入。所有安全模式的 session／state／訪客 cookie 均使用 Secure；另提供 HSTS、nosniff、no-referrer、防嵌框與登入頁專用 CSP。訪客的獨立 CSP、簽署授權及媒體 Range 行為不變。

Docker 本機發布埠也應用 `-p 127.0.0.1:8000:8000`，不能使用不指定主機 IP 的公開 bind。容器內若需 `VIDORA_HOST=0.0.0.0`，同樣需要上面的 HTTPS／可信代理設定，瀏覽器經同機 TLS 代理存取；可信 peer 應是實際容器看見的代理／host gateway IP（依 Docker 平台確認，勿直接複製網段或信任所有容器）。這條路徑僅支援同機／隔離的 backend 通道，不應將明文 backend HTTP 穿越公網或不可信網路。單純以 loopback 開發不需要代理。

健康探針可在主機／容器內執行 `curl --fail http://127.0.0.1:8000/healthz`：只允許直接 loopback、localhost Host、無 forwarded headers 的精確 `GET /healthz`，僅回傳固定 liveness，不授予應用程式／資料庫／管理員存取。公開代理不應發布此探針；它不是資料庫 readiness 檢查。

**維運者上線前必做驗證：** 測試 Google callback、有效 TLS 憑證／HTTP→HTTPS 導向、Secure cookie、分享影片 Range／字幕與代理來源 IP；有啟用 Turnstile 時，另使用真實 widget key／允許網域測試人機驗證。儲存庫測試只使用模擬 Siteverify，不會向 Cloudflare／Google 傳送真實憑證；通過模擬測試不代表已完成真實網域整合。另需驗證登入限流後台政策、429／Retry-After 與可信來源 IP 選項；可用性與共享額度限制見上方說明。

### 選用：信任 Cloudflare 邊緣網段與 JA4

目前沒有公開部署；以下說明 Vidora 的 TCP peer 直接是 Cloudflare 邊緣時的行為與建議，尚未經真實部署驗證。

```dotenv
VIDORA_PUBLIC_ORIGIN=https://video.example.com
VIDORA_GOOGLE_REDIRECT_URI=https://video.example.com/auth/callback
VIDORA_TRUST_CLOUDFLARE_IPS=1
# 建議：讓登入限流依訪客分桶；須先完成上方的代理契約
VIDORA_TRUST_PROXY_CLIENT_IP=1
```

- **信任範圍**：`VIDORA_TRUST_CLOUDFLARE_IPS=1` 把 Cloudflare 公布的邊緣網段（[IPv4](https://www.cloudflare.com/ips-v4/)、[IPv6](https://www.cloudflare.com/ips-v6/)）視為可信代理，可與 `VIDORA_TRUSTED_PROXIES` 並用，任一命中即為可信 peer。此選項只接受 `0`／`1`，必須同時設定 `VIDORA_PUBLIC_ORIGIN`，需重啟套用。
- **訪客 IP**：peer 位於 Cloudflare 網段時，優先採用唯一、canonical 的 `CF-Connecting-IP`（Cloudflare 會把訪客 IP 附加在瀏覽器自帶的 `X-Forwarded-For` 之後，後者可能是一條鏈），缺少時才回退為單一純 IP 的 `X-Forwarded-For`；位於 `VIDORA_TRUSTED_PROXIES` 的 peer 仍只看 `X-Forwarded-For`，忽略 `CF-Connecting-IP`。其餘請求規則不變：恰好一個 `X-Forwarded-Proto: https`、不得有 `Forwarded`、Host 必須是 canonical origin，否則 403。
- **自動更新**：程式內建一份官方清單快照作為起點，啟動後立即抓取一次，之後約每 24 小時（±10% 抖動）在背景更新；失敗時從 1 分鐘起倍增退避、上限 1 小時，並沿用上一份有效名單。抓取只走 https、不跟隨重新導向、只接受 200、本文上限 64 KiB、逾時 10 秒；任何一行格式錯誤、範圍過大、與私有／保留位址重疊或超過 256 筆，整份清單都會被拒絕，IPv4 與 IPv6 皆成功才會一起替換。連續 7 天未成功只會把日誌由 Warn 升為 Error，**不會改變信任範圍**。主機需能以 HTTPS 連到 `www.cloudflare.com`。
- **JA4**：只有 Cloudflare Enterprise 搭配 Bot Management，並啟用 Managed Transform「Add bot protection headers」時才會送出 `cf-ja4`；非 TLS 流量、TLS session resumption 等情況也可能沒有。Vidora 只在已設定 `VIDORA_PUBLIC_ORIGIN` 且 peer 可信（Cloudflare 網段或 `VIDORA_TRUSTED_PROXIES`）時，接受**唯一、不超過 64 字元、只含英數字與底線**的 `Cf-Ja4`，其餘一律視為未採集。它只寫入登入紀錄的稽核證據，不進 `device_fp`（見上方登入活動說明）。

**拓撲與安全限制：**

- 網段信任只在 Vidora 實際看到的 TCP peer 本身就是 Cloudflare 邊緣 IP 時才有作用。Vidora 後端只提供 HTTP，邊緣直連後端的那一跳是明文，與上方「不應將明文 backend HTTP 穿越公網或不可信網路」的要求相衝突；網段信任不提供任何傳輸加密，請自行評估風險。
- 若前面還有同機 Caddy／Nginx 或 Cloudflare Tunnel，peer 是本機位址，請改用 `VIDORA_TRUSTED_PROXIES`；此時 `CF-Connecting-IP` 會被忽略，訪客 IP 仍須符合上方單一純 IP 的 `X-Forwarded-For` 契約（Cloudflare 會附加在瀏覽器自帶的值之後，需先由代理覆寫）。`cf-ja4` 同樣會被這類可信代理轉送的請求接受，代理應只轉送來自 Cloudflare 的值，否則移除。
- 網段信任只證明對端是「某個」Cloudflare 邊緣，不代表請求經過你自己的 zone；請以來源防火牆只放行 Cloudflare 網段，若前面有自己的 TLS 代理，建議在該代理啟用 Authenticated Origin Pulls。
- 不要啟用 Managed Transform「Remove visitor IP headers」：它會移除 `CF-Connecting-IP`／`True-Client-IP` 等訪客 IP 標頭，Vidora 便取不到訪客 IP。

## 測試

測試全部是 Go `testing` 與 Node 執行的 TypeScript 腳本，不再需要 Python。Go 測試使用 `httptest` 與用完即丟的 SQLCipher 資料庫，fixture 自動提供合成金鑰，不使用真實部署資料；測試不需要網路，AI、儲存與下載供應商都以模擬物件取代。前端測試需要在 `PATH` 中有 Node（22.18 以上、可直接執行 `.ts`；CI 固定 Node 26），缺少時 `go test` 會略過標記為需要 Node 的案例。原生 FTS5／JSON 支援由 `vidora-ciphercheck selfcheck` 驗證。

```sh
go test -tags 'sqlite_fts5 sqlite_json1' -count=1 ./...
go test -tags 'sqlite_fts5 sqlite_json1' -race -count=1 ./internal/web/ ./internal/store/ ./internal/share/
node tests/frontend/run-all.ts            # 所有 DOM harness，含 markup-contract
node tests/frontend/markup-contract.ts    # 只跑靜態頁面與文案契約
```

| 套件 | 涵蓋範圍 |
| --- | --- |
| `internal/transport` | Turnstile 驗證／重放、OAuth state、可信 HTTPS 代理、來源／cookie／安全標頭 |
| `internal/store` | 遷移（全新與從 v0 升級）、凍結 schema 指紋、擁有者隔離、工作租約／心跳／回收／重試、每月配額、字幕修訂版本、閱讀素材 |
| `internal/media` | 取代來源時保留或捨棄已儲存的物件、WebM 播放副本、Range／授權與原始格式回退 |
| `internal/downloader` | 匯入位址政策、重新導向驗證、大小限制與播放清單解析 |
| `internal/jobs` | 工作 HTTP 端點、逐階段接續、取消與工作日誌 |
| `internal/search`、`internal/account` | 標籤、搜尋、分頁、資料夾摘要與刪除；90 天活動紀錄與匯出 |
| `internal/corrections` | 轉錄校正規則引擎（大小寫、字詞邊界、最長規則、不連鎖）與術語表版本衝突 |
| `internal/ai` | AI 逐字稿校正層（多層覆核、批次驗證、檢查點）、Ask AI 結構化回答、關鍵字生成與供應商抽象 |
| `internal/chapters` | 完整字幕分章、不可變修訂歷史、時間驗證、來源過期與版本衝突 |
| `internal/captions`、`internal/subtitles` | ASS 樣式、VTT／SRT 輸出、內嵌字幕、語言選擇；Unicode 安全換行與版面配置預覽／套用／還原 |
| `internal/speech`、`internal/languages` | 語音片段探索與轉錄進度回呼；語言目錄、選擇規則與偵測回報 |
| `internal/share` | 分享授權、觀看上限並行交易、密碼／Google 驗證、設定版本衝突、匿名累積池、429／403／410 |
| `internal/archive` | 分幀加密與舊格式相容、manifest 契約、hostile ZIP、下載串流、離線還原與 legacy 轉換 |
| `internal/updater` | Docker 更新／復原狀態機、容器規格 allowlist、指紋比對、HTTP 契約 |
| `internal/admin` | 權限與能力閘門、加密金鑰、受管服務、告警、成本與品質統計、備份 |
| `internal/legacy` | 明碼資料庫與 v1 ZIP 備份的離線轉換（來源不變、目的地不可覆寫、頁面等價匯出） |
| `internal/web` | 路由分派、公開路由凍結、頁面占位符替換、靜態檔與 CSP |
| `cmd/vidora-mcp` | MCP stdio JSON-RPC 協定（工具清單、錯誤查詢、初始化） |
| `tests/frontend/run-all.ts` | 18 個案例：播放器續播封套、字幕引擎、字幕版面數學、首頁、登入與 Turnstile、管理台、章節、時區、更新提示、斷線續播、觀看活動回報、分享頁（owner／guest × 時區） |
| `tests/frontend/captions-layout-harness.ts` | 真實 Chrome 的 21 項字幕大小檢查：跨解析度、長字串／雙語、窄畫面、黑邊、ASS 變形、原生字幕與全螢幕可見範圍 |
| `tests/frontend/markup-contract.ts` | 靜態頁面與指令碼契約，包含「觀看者可見頁面不得出現觀看事件保存說明」（見 `AGENTS.md`） |

需要真實 Chrome 的 `captions-layout-harness.ts` 與影片轉檔／縮圖測試，在缺少瀏覽器或 FFmpeg 時會明確回報略過。

## 安全性自動化

本儲存庫會自動執行以下檢查：

| 工作流程 | 觸發條件 | 檢查 |
| --- | --- | --- |
| `.github/workflows/ci.yml` | 對 `main` 的 Pull Request 與推送 | Go 工作（`gofmt`、`go vet`、建置 `vidora`／`vidora-archive`／`vidora-ciphercheck`／`vidora-updater`／`vidora-mcp`、`go test -tags 'sqlite_fts5 sqlite_json1'`，以及 `internal/web`、`internal/store`、`internal/share` 的 `-race`）與前端工作（`npm ci`、型別檢查（前端原始碼與 `tests/`／`scripts/` 的 Node 端 TypeScript）、禁止明示 `any`（`npm run check:no-any`，見 `scripts/ci/check-no-any.ts`）、建置（`static/*.js` 編譯產物不入版控，建置後直接供 harness 與映像使用），並執行 `node tests/frontend/run-all.ts`）。 |
| `.github/workflows/security.yml` | Pull Request、對 `main` 的推送，以及每週排程 | `govulncheck`（只回報實際被呼叫到的漏洞）、`npm audit --audit-level=high`、對完整 Git 歷史執行 Gitleaks、Semgrep `p/golang` 規則，以及對工作流程檔案執行 zizmor。 |
| `.github/workflows/container-security.yml` | `Dockerfile`、`go.mod`／`go.sum`、`frontend/package*.json` 或 `.trivyignore.yaml` 變更、對 `main` 的推送，以及每週排程 | 建置唯一的映像檔並以 Trivy 掃描其作業系統與 Go／npm 套件。 |

每次掃描都會將報告寫入工作流程執行摘要，並上傳為成品保留 30 天。符合設定門檻的發現（Trivy 為 HIGH/CRITICAL，Semgrep 為 ERROR）會使工作失敗，因此必要的檢查會阻擋有弱點的變更。

Dependabot 設定於 `.github/dependabot.yml`，每週分組更新 Go modules、前端 npm 套件、GitHub Actions 與 Docker 基礎映像檔。儲存庫已啟用 Dependabot 警示與自動安全性修正，因此一旦發佈安全公告就會提出安全性更新；請在 CI 與安全性檢查通過後合併。

GitHub 原生的程式碼掃描、相依性審查與機密掃描需要私人儲存庫具備 GitHub Code Security。上述工作流程使用不需要該授權的工具。若要在安全性分頁查看發現、上傳 SARIF 與使用推送保護，請一併啟用 Code Security。Gitleaks Action 對個人帳號免費；組織需要免費的 `GITLEAKS_LICENSE` 機密。

為使閘門有效，請在 **Settings → Branches** 中要求 `main` 上的 CI 與安全性工作，並保持預設分支受保護。

在本機執行相同檢查：

```sh
go install golang.org/x/vuln/cmd/govulncheck@v1.9.0
"$(go env GOPATH)/bin/govulncheck" -tags 'sqlite_fts5 sqlite_json1' ./...
(cd frontend && npm audit --audit-level=high)
uvx semgrep==1.183.0 scan --config p/golang --severity ERROR --error --metrics=off
gitleaks detect --source . --config .gitleaks.toml
docker build -t vidora:scan .
docker run --rm -v "$PWD:/work" aquasec/trivy:0.76.1 image \
  --severity HIGH,CRITICAL --ignore-unfixed \
  --ignorefile /work/.trivyignore.yaml vidora:scan
```

`.trivyignore.yaml` 只列出經過評估的個別檔案，並在 `statement` 寫明理由（目前只有上游 yt-dlp 內建的範例金鑰）；`paths` 讓規則在其他檔案維持生效，不會掩蓋自家的洩漏。

### 自架 macOS runner

上述五個工作流程（CI、安全性掃描、容器掃描、Docker 映像檔發佈、發版）都跑在自架的 macOS runner 上，每個工作都使用 `runs-on: [self-hosted, macOS, ARM64]`。改用自架 runner 的原因是不受 GitHub 代管 runner 的帳號計費限制影響，工作流程本身其餘內容不變；`container-security.yml` 因為是在 ARM64 主機上建置 `linux/amd64` 映像檔，額外註冊了 QEMU 來模擬。

安裝（每台機器只需一次；`TOKEN` 以 `gh api -X POST repos/es94111/Vidora/actions/runners/registration-token --jq .token` 取得）：

```sh
cd ~ && mkdir -p actions-runner-vidora && cd actions-runner-vidora
curl -fsSL -o runner.tar.gz \
  https://github.com/actions/runner/releases/download/v2.338.1/actions-runner-osx-arm64-2.338.1.tar.gz
tar xzf runner.tar.gz
./config.sh --url https://github.com/es94111/Vidora --token "$TOKEN" \
  --name vidora-mac --labels macOS,ARM64 --unattended --replace
./svc.sh install
./svc.sh start
```

`./svc.sh install` 會建立登入時自動啟動的 LaunchAgent（`~/Library/LaunchAgents/actions.runner.es94111-Vidora.vidora-mac.plist`），重新開機後會自行連回 GitHub；`./svc.sh status`、`stop`、`start` 可控制服務，日誌在 `~/Library/Logs/actions.runner.es94111-Vidora.vidora-mac/`。

同一台機器只註冊一個 runner：再開一個終端機用 `./run.sh` 跑第二個 runner，兩者標籤相同會互相搶工作、共用同一個系統暫存目錄，而且終端機一關工作就中斷，它的工作目錄一旦損壞（例如殘留 `refs/heads/main 2`）還會讓 `actions/checkout` 失敗於 `fatal: bad object`。要移除多餘的 runner，先停掉它的程序，再以 `gh api -X POST repos/es94111/Vidora/actions/runners/remove-token --jq .token` 取得 token 後執行 `./config.sh remove --token "$TOKEN"`。

`actions/setup-python` 在 macOS 上會固定把工具目錄指到 `/Users/runner/hostedtoolcache`（上游 `v7.1.0` 仍是如此），自架 runner 沒有 root 權限建立該目錄而失敗，因此工作流程改用 `astral-sh/setup-uv` 取得 `uv`，以 `uvx semgrep==1.183.0` 執行 Semgrep，不需要預先在這台 Mac 安裝 Python 或 pip 套件。Go 與前端版本分別由 `actions/setup-go`（讀 `go.mod`）與 `actions/setup-node` 提供；三處 `setup-go` 都設了 `check-latest: true`，會取得該次要版本的最新修補版，不會沿用 runner 工具快取裡較舊的修補版，否則 `govulncheck` 會回報已在新修補版修正的標準函式庫弱點（例如 GO-2026-6859）。這一步需要連得到 Go 的版本清單。

CI、安全性掃描與發版共用固定的 uv `0.13.6`，與最近成功驗證的版本一致。不要省略版本或改為 `latest`：解析最新版會在檢查工具快取前下載版本清單，清單連線失敗時連已快取的工具都無法使用。固定完整版本可直接重用對應的工具快取；全新 runner 或快取清空後仍需要正常的 HTTPS 下載連線與可信任的憑證，不可關閉 TLS 或下載檔案的校驗驗證。

服務是由最小環境啟動，工作需要的工具必須位於 runner 目錄 `.path` 檔案所列的 `PATH` 中（`gh`、`docker`、`git` 等；Homebrew 的 `/opt/homebrew/bin` 與 Docker CLI 所在的 `~/.docker/bin` 都不在預設 `PATH`）。修改 `.path` 或 `.env` 後要 `./svc.sh stop && ./svc.sh start` 才會生效。`gh` 由工作流程提供的 `GH_TOKEN` 認證，不需要在 runner 上登入。

從 launchd 啟動的 runner 沒有可互動的登入 session，Docker CLI 在 macOS 的預設憑證來源又是登入鑰匙圈，鑰匙圈一旦上鎖，任何 `docker pull` 都會失敗於 `keychain cannot be accessed because the current session does not allow user interaction`。只在 `DOCKER_CONFIG` 裡留空的 `credsStore` 沒有用：CLI 找不到設定時會退回 darwin 內建的 `osxkeychain`，實測仍會呼叫 `docker-credential-osxkeychain`。因此 `docker-publish.yml` 與 `container-security.yml` 會先執行「Configure Docker client for CI」，用 `$RUNNER_TEMP` 建立 CI 專用的 `DOCKER_CONFIG` 與 `DOCKER_HOST`，再把 `scripts/ci/docker-credential-store.ts` 連同以 `docker-credential-osxkeychain` 為名的啟動 wrapper（sh 腳本，以 Node 26 直接執行該 .ts）放進 `PATH` 前面。這個檔案版 helper 遵守 Docker 的 helper 協定，查無憑證時回報 `credentials not found in native keychain` 讓 CLI 退回匿名拉取，`docker login` 則把憑證寫進 `$RUNNER_TEMP` 下的 `credentials.json`（權限 600），發佈時再從同一個檔案讀回。不會讀寫使用者的登入憑證或鑰匙圈，也不會修改原有 Docker 設定。

隔離 `DOCKER_CONFIG` 也會改變 CLI 外掛的搜尋路徑，因此這兩個工作流程會在切換設定前，從 `docker info` 的本機 CLI 外掛資訊取得已安裝 Buildx 的目錄，僅透過 `cliPluginsExtraDirs` 保留該搜尋路徑，不複製原設定的認證資訊。如此 `setup-buildx-action` 可直接使用 Docker Desktop 提供的 Buildx，不會因找不到外掛而額外下載版本清單。僅固定 Buildx 版本不足以避免這次問題：安裝動作在檢查二進位快取之前仍會查詢 release 資料。runner 應先確認 `docker buildx version` 可用；未預裝 Buildx 時，安裝動作仍需要正常的 HTTPS 下載連線，不能關閉憑證驗證。

多架構建置還必須考慮 Docker VM 的記憶體，而非僅看主機 CPU 數。`docker-publish.yml` 對該工作建立的 BuildKit builder 設定 `[worker.oci] max-parallelism = 1`，避免 `amd64` 與 `arm64` 的套件安裝階段同時執行而耗盡記憶體；仍會建置並發布兩種架構，只是改為依序處理。不會調整主機或 Docker Desktop 的全域資源設定。

Docker Desktop 也可能在 runner 運作期間被關閉（例如重新開機或登出後沒有跟著啟動）。此時 `docker` 指令仍在，但每個需要 daemon 的步驟都會失敗於 `Cannot connect to the Docker daemon`，例如 QEMU 設定或 `docker run`。因此 CI 的 Go 工作（`scripts/check-compose.sh` 與 `scripts/edge-smoke.sh` 會執行容器）、`container-security.yml` 與 `docker-publish.yml` 會先執行 `scripts/ci/ensure-docker.sh`：以 `docker info --format '{{.ServerVersion}}'` 確認 daemon 有回應（只讀用戶端資訊的格式不會連線，不能拿來判斷）；沒有回應時，在 macOS 上執行 `open -a Docker` 並等待，預設最多 180 秒，可用 `DOCKER_READY_TIMEOUT` 調整。逾時會直接以明確的錯誤失敗，不會拖到後面的步驟才出現難懂的訊息。這需要 Mac 已登入圖形介面；建議同時在 Docker Desktop 設定中開啟「Start Docker Desktop when you sign in」，讓重新登入後不必等工作來啟動它。

若已發布版本的 Docker 工作流程失敗，不要移動 Tag，也不要只重跑仍使用舊 YAML 的工作。將修正合併到 `main` 後，可用新版工作流程重建既有版本：

```sh
gh workflow run docker-publish.yml --ref main -f release_tag=v1.33.0
```

`release_tag` 只會 checkout 對應的 `refs/tags/`，並確認程式的 `VERSION` 與 Tag 相符；映像的版本、來源 commit 與 OCI revision 標籤均取自實際 checkout 的版本，不會把 `main` 的程式碼標成舊版本。此模式只補發指定版本的映像標籤，不更新 `main` 或 `latest`；未指定此參數時，維持原有發佈行為。

同理，`gitleaks-action` 會把下載中的壓縮檔寫到 `$TMPDIR/gitleaks.tmp`，系統暫存目錄在自架 runner 上不會自動清空，殘檔會讓之後每次執行都失敗於 `Destination file path ... already exists`。`security.yml` 的 Secret scan 步驟把 `TMPDIR` 指到每個工作專屬的 `$RUNNER_TEMP`，殘檔會隨工作結束被清掉，同時執行的多個工作也不會互搶同一個檔名。遇到類似「動作把狀態寫到固定路徑」的問題時，都可以比照處理。

注意事項：

- Mac 必須保持開機、已登入且不睡眠（例如 `sudo pmset -a sleep 0 disksleep 0`），否則排入的工作會空等，超過工作的 `timeout-minutes` 就失敗。
- CI 的 Go 工作、`container-security.yml` 與 `docker-publish.yml` 需要 Docker Desktop；daemon 沒有執行時，這些工作會先嘗試自動啟動（見上），仍起不來才失敗。建置 `linux/amd64` 映像檔靠 QEMU 模擬，會比 GitHub 代管 runner 慢。
- 只有一台 runner 時，9 個工作會依序執行，同時推送多個分支後面的工作就得排隊。
- 自架 runner 直接在自己的檔案系統上執行儲存庫的程式碼，只適合私人儲存庫，也不要允許來自 fork 的工作自動執行。要改回 GitHub 代管 runner 時，把各工作的 `runs-on` 改回 `ubuntu-latest`，並移除 `container-security.yml` 的 QEMU 步驟即可。

## 以 Docker 執行

使用具名磁碟區建置並啟動 Vidora，讓資料庫與本機儲存的影片在容器被替換後仍可使用：

```sh
docker build -t vidora:latest .
# .env 必須設定原始資料庫金鑰、PUBLIC_ORIGIN 及精確的 TRUSTED_PROXIES（或 VIDORA_TRUST_CLOUDFLARE_IPS=1）
# HTTPS 代理需先設定完成；詳見登入驗證與 HTTPS 部署說明
# 容器路徑需覆寫 .env.example 的本機預設值
docker run --name vidora --env-file .env -e VIDORA_HOST=0.0.0.0 -e VIDORA_DATA_DIR=/data \
  -p 127.0.0.1:8000:8000 -v vidora-data:/data vidora:latest
```

請透過 `VIDORA_PUBLIC_ORIGIN=https://你的主機` 的 HTTPS 代理網址存取，不要改成公開的 `-p 8000:8000`。容器內監聽 `0.0.0.0`，即使主機只發佈至回送位址，仍必須設定 `VIDORA_PUBLIC_ORIGIN` 與精確的 `VIDORA_TRUSTED_PROXIES`（應用程式實際看到的代理 peer IP／CIDR；若 peer 直接是 Cloudflare 邊緣，則改設 `VIDORA_TRUST_CLOUDFLARE_IPS=1`，見「選用：信任 Cloudflare 邊緣網段與 JA4」）；代理保留公開 Host 並覆寫 `X-Forwarded-Proto=https`，沒有不安全 LAN 例外。代理的讀取逾時（如 nginx 的 `proxy_read_timeout`）請設為至少 300 秒：Ask AI 與測試轉錄等單一請求最長等待 300 秒，被代理切斷會在介面顯示 HTTP 502／504。Google OAuth 不要求 Turnstile；未設定 Turnstile 時不啟用，若選擇啟用則需完整 site／secret key，也可用 `VIDORA_TURNSTILE_ENABLED=0` 在公開模式明確停用人機驗證。Docker healthcheck 僅使用容器內 `http://127.0.0.1:8000/healthz` 的直接回送靜態存活探針，不透過代理、也不代表登入／資料庫／AI 已就緒。`--env-file` 會傳入上述設定及資料庫金鑰；`.env` 不可放進資料磁碟區或備份。映像檔內含 FFmpeg、Deno 與靜態連結的 SQLCipher，支援兩種 Linux 架構。

建置分成三個階段：Node 26 執行 `npm ci`、型別檢查與 `tsc` 產生前端產物；Go 階段以 `CGO_ENABLED=1` 與 `-tags 'sqlite_fts5 sqlite_json1'` 編譯 `vidora`、`vidora-archive`、`vidora-ciphercheck`、`vidora-updater` 與 `vidora-mcp`；執行階段保留這些執行檔、前端產物、FFmpeg、Deno，以及 yt-dlp 專用的 Python 虛擬環境（`yt-dlp` 本身仍需 Python，見「明碼資料的停機轉換」）。虛擬環境裝好 yt-dlp 後會移除 `pip` 與 `setuptools`：執行階段用不到它們，而 pip 內附的 `msgpack`、`urllib3` 與 `setuptools` 版本帶著未修補的 CVE，留著只會讓映像掃描永遠失敗；需要 `pip` 時請在該層之前使用。SQLCipher 由 CGO 靜態連結進執行檔，執行階段不需要額外的 libsqlcipher；建置時以隨機測試金鑰執行 `vidora-ciphercheck selfcheck`，確認 FTS5、JSON1、WAL 與明碼拒絕。容器以非 root 使用者 `vidora` 執行、資料目錄為 `/data`、連接埠 8000，healthcheck 以映像內的 Deno 執行 `fetch('http://127.0.0.1:8000/healthz')`（Deno 仍需保留給 yt-dlp 使用）；`vidora-updater -healthcheck` 只供 `compose.updates.yaml` 的更新服務探測自己的 `/status`，與應用程式 healthcheck 無關。

多架構建置：

```sh
docker buildx build --platform linux/amd64,linux/arm64 -t YOUR_DOCKERHUB_USERNAME/vidora:latest --push .
```

`container-security.yml` 會建置並掃描這個映像檔。`linux/amd64` 映像在 ARM64 runner 上透過 QEMU 執行完整的編譯與 `selfcheck`，因此「可以建置」同時代表該架構的 SQLCipher 函式庫可用。

### 從網頁更新 Docker Compose

完整管理員可在 **管理後台 → 系統更新** 檢查及更新 Vidora 的 `latest` 映像，不必每次登入伺服器。這不是 Docker Engine 升級，也不會更新其他 Compose 服務。需要 **Docker Engine 20.10 以上**（更新服務會先向 Docker daemon 協商 Engine API 版本，支援 1.41–1.45；較新的引擎一律以 v1.45 呼叫，低於 1.41 會明確拒絕）。因此 Synology Container Manager 內建的 Docker 24.0.2 也能使用；完整流程已在 Docker 26 驗證，較舊引擎建議先在測試環境確認。此協商需要 **v1.28.9 以上**的映像。先部署**包含本功能的 Vidora 映像**並進行一次性設定；沒有 Docker 權限的舊網頁無法自行啟用更新服務。

**既有部署請沿用原 Compose 檔案與 project 名稱**，將 `compose.updates.yaml` 疊加在原設定上；若原主服務不是 `vidora`，請先修改 overlay 的服務名稱。將 `.env` 的 `VIDORA_CONTAINER_NAME` 設為原容器的完整名稱（包括 Compose 自動產生的前綴）；`VIDORA_DOCKER_IMAGE` 指向相同 Vidora repository 的可更新標籤。overlay 不改動資料掛載：**不要為了啟用更新改用新的空 volume，也不要拿範例 `compose.yaml` 覆蓋既有部署**。請保留原始 `VIDORA_DATABASE_KEY`、工作階段與金鑰加密密鑰、OAuth、S3、代理／DNS 及網路設定。若有自訂代理網路，確認疊加後主容器仍保有該網路。新部署才可使用附帶的 `compose.yaml`（`./data:/data`、主機回送連接埠 8000）；仍需先設定 HTTPS 代理與完整 OAuth 管理員帳號。

1. 在部署用 `.env` 加入獨立、不可預測的 `VIDORA_UPDATER_TOKEN`（32–256 個英數字、`-` 或 `_`），不要重用資料庫／登入金鑰：
   ```sh
   openssl rand -hex 32
   ```
   將產生的值安全填入 `.env`，不要提交到 Git。保留既有 `.env`，**不要用範例覆蓋或重新產生資料庫金鑰**。
2. 備份資料，完成原有工作，再於**原部署目錄、原 Compose project**啟用（以下 `compose.yaml` 請換成你的原檔名；原本若使用 `-p` 也須加上相同值）：
   ```sh
   docker compose -f compose.yaml -f compose.updates.yaml pull
   docker compose -f compose.yaml -f compose.updates.yaml up -d
   ```
   之後管理 Compose 服務時，繼續使用這兩個 `-f`，避免下次 `up` 移除更新設定。第一次仍需這次部署操作；後續一般 Vidora 更新可全程在網頁完成。
3. 以 `VIDORA_ADMIN_EMAILS` 中的 Google 帳號登入 `/admin#updates`，按 **檢查最新版**。下載期間不停止目前服務；頁面會比對實際 image ID，顯示目前／可用版本及檢查時間。確認備份與停機提示後按 **更新至最新版**。只安裝本次確認的 immutable image ID，標籤稍後改變也不會偷偷換版本。重啟期間頁面自動重連、只重讀狀態，**不會重送更新命令**；完成後按「重新載入新版頁面」。營運管理、唯讀角色及本機免登入模式都不能更新。

部署安全與限制：

- 更新服務啟動後才向 Docker daemon 查詢 `/version` 並協商 Engine API 版本（1.41–1.45），結果快取到容器重啟；低於 API 1.41（Docker 20.10）會在變更任何容器前停止並顯示版本需求。
- `updater` 重用 Vidora 映像，以 `vidora-updater` 執行，只有它掛載 `/var/run/docker.sock`；主網頁不掛 socket。helper 僅加入 `internal` 網路，**不可 publish 8080、不可讓反向代理轉送其端點**。Docker socket 即使掛成唯讀仍可呼叫寫入 API，權限等同主機管理員；只能在信任的單一主機上啟用。不要在此網路加入不受信任的服務。共用權杖僅供伺服器間驗證，絕不傳給瀏覽器。
- helper 不載入主程式 `.env` 或掛載主程式資料卷，僅透過 Docker inspect 保留目標的環境、埠、資料掛載、重新啟動策略與網路；操作狀態存於獨立的 `vidora-updater-state` volume。請保留該狀態卷供中斷復原，並限制存取；復原紀錄可能包含敏感部署資訊，不要貼到公開日誌。既有命名／匿名資料卷沿用其實際名稱，不會換成新空資料卷；新版的 `VIDORA_VERSION`／`VIDORA_BUILD_COMMIT` 則由新映像更新，避免沿用舊版顯示資訊。
- 檢查與更新前，目標必須已啟動且 Docker healthcheck 為 `healthy`，並使用正規化絕對路徑的 `VIDORA_DATA_DIR`（例如 `/data`），由可寫入的 bind mount 或 volume 覆蓋。相對路徑、唯讀／tmpfs 資料目錄、缺少健康檢查或無法安全重建的設定，會在停機前拒絕。請先備份並透過原 Compose 修正部署，不要刪除既有資料。
- 目前支援同一 Docker daemon 上指定的單一 Linux Vidora 容器；保留原映像的架構／variant，包括 ARM 主機上指定 amd64 的部署。多個自訂網路採先建立主連線、再逐一接回其他網路，避免舊版 Engine 不接受建立時同時指定多網路；停止容器也會沿用原本的停止寬限。不適用 Swarm／Kubernetes、多副本、`AutoRemove`、`VolumesFrom`、舊式 `Links`、`ContainerIDFile` 或 `container:` namespace 共用。這些部署須先改為獨立容器、明確持久掛載及一般網路／DNS 別名。helper 只更新指定主容器，自己的版本可在維護時以原 Compose 指令更新。`latest` 需為 Docker daemon 可匿名拉取的公開映像；私有 registry 認證不由網頁接收。helper 的健康檢查僅確認內部 API 可連線及權杖有效，不代表目標應用程式或 Docker daemon 已就緒。
- 更新會停止／替換容器，進行中的上傳與工作可能中斷；**不會自動替你建立備份**。先確認沒有備份／還原工作正在執行。新版必須通過原 Docker healthcheck 才會刪除舊容器；健康檢查只代表程序存活，並不保證登入、AI 或資料庫完全可用。啟動失敗時會嘗試復原原容器，但**不還原新版已寫入的資料或 schema**，跨版本資料庫不相容時仍可能需要人工還原備份。
- 不執行 volume 刪除或 image prune。新版已健康啟動後，舊備援容器清理失敗不會再停止新版；若留下已停止的備援容器，請由管理員核對後處理，切勿刪除資料卷。若頁面超過 15 分鐘仍不能確認狀態，先重新整理，不要重複更新。成功復原後必須重新「檢查最新版」，不能沿用上次確認直接重試。若 Docker daemon／主機故障或自動復原失敗，仍需主機管理員介入；保留資料卷、狀態卷及任何 `vidora` 備援容器，使用原 Compose 設定／原資料庫密鑰及已驗證備份恢復，**不要執行 `down -v`**。

若頁面顯示「無法自動還原容器」，更新服務會鎖住後續操作；單純重啟不會解除，也沒有網頁重設端點。主機管理員應依序：

1. 停止 updater，保留狀態卷中的 `/state/status.json`、備援容器及應用程式資料。私下檢查紀錄中的 `transaction`，確認原容器 ID／名稱、備援名稱、映像 ID、操作 UUID 與網路設定。
2. 只有同時符合紀錄中的新映像 ID **及** `io.vidora.updater.operation` 標籤的容器，才能視為本次替換容器；不要刪除剛好占用相同名稱的其他容器。停止並移除已驗證的替換容器時，不要刪除資料卷。
3. 還原原容器名稱、缺少的網路連接／別名／固定 IP，啟動後驗證原映像 ID 及 Docker `healthy`。若無法復原，先完成已知良好版本與資料備份的人工恢復。
4. **確認服務已恢復後**，才將失敗的 `status.json` 安全封存，讓 updater 在沒有該狀態檔的情況下啟動，再重新檢查更新。不要提前清除鎖定或復原紀錄。

### 零中斷（藍綠）更新

單容器更新會有短暫空窗；需要「更新時服務不中斷」時，改用藍綠部署（`compose.bluegreen.yaml`：HAProxy edge＋雙色＋部署控制器 `vidora-deploy`）。日常更新、首次導入、回切、排程自動更新與災難復原邊界，見 [`docs/deploy/runbook.md`](docs/deploy/runbook.md)；計畫與驗收標準見 `零中斷自動更新計畫書.md`。管理後台「Vidora 零中斷更新」面板與指令走同一套單一交易流程；藍綠模式下舊式網頁 updater 會拒跑，兩套機制互斥。

### 更新期間的畫面與播放

這是單容器替換與短暫重連，**不是零停機部署**。主工作區、分享頁、觀看紀錄與後台會檢查不含私人資料的 `/api/app-version`；偵測新版或暫時斷線時顯示提示，不自動導頁或刷新。使用者可按 **繼續使用目前畫面**，或在服務恢復後自行 **重新整理頁面**。一閃而過的探測失敗（休眠喚醒、切回分頁、瞬間網路抖動）恢復後維持安靜；只有中斷持續可見時才顯示「服務已重新連線」確認，且該確認會在數秒後自動收起，不長時間殘留要求重新整理。HTML／版本資訊不沿用舊快取，靜態資源重新驗證，避免手動刷新仍載入過時檔案。

- 網路錯誤、逾時、`408`、`429` 及 `5xx` 視為暫時無法連線：保留畫面、播放位置與既有字幕，等待重連。若媒體連線中斷，同一來源會重新載入並恢復位置、速度及暫停狀態；一般授權失效、撤銷、到期或影片被移除仍立即停止，不以更新為由繞過驗權。
- 從更新提示或後台的重新載入按鈕主動刷新時，播放器狀態以一次性 `sessionStorage` 最多暫存十分鐘；頁面與來源只保存 SHA-256 指紋，不保存分享 token、密碼、cookie 或原始媒體網址。重新載入後需同一頁面、同一來源版本且重新取得授權才恢復；原片與其 WebM 副本視為同一來源，換片或來源已更換時不套用舊位置。這不建立匿名帳號觀看紀錄，也不改變分享計次規則。
- 瀏覽器禁止儲存或自動播放時，恢復可能受限，需要手動按播放；任意瀏覽器工具列刷新不保證同樣的狀態恢復。未提交的編輯、進行中的上傳／請求不保證保留，刷新前請先儲存；不自動重送可能已成功的寫入或更新命令。舊頁面與新版 API 若不相容，仍可能需要使用者自行刷新。

`deploy.sh`／`deploy.ps1` 現在僅供首次安裝：先確認 Docker 與下載映像，偵測到既有 `vidora` 容器即拒絕，不再先刪容器再拉映像。既有部署請依上節保留原 Compose project、資料掛載、金鑰及更新服務設定；需要手動維護時仍以原部署設定為準，不要用首次安裝腳本重新建立猜測的掛載。

### 使用 GitHub Actions 發佈到 Docker Hub

建立名為 `vidora` 的 Docker Hub 儲存庫，然後在 **Settings → Secrets and variables → Actions** 中加入以下儲存庫機密：

- `DOCKERHUB_USERNAME`：你的 Docker Hub 使用者名稱
- `DOCKERHUB_TOKEN`：具有讀取與寫入權限的 Docker Hub 存取權杖

`.github/workflows/docker-publish.yml` 中的工作流程會在程式碼推送到 `main` 時建置並發佈 `YOUR_DOCKERHUB_USERNAME/vidora:latest`。推送 `v1.0.0` 之類的 Git 標籤也會發佈該標籤的映像檔。每次執行都會發佈涵蓋 `linux/amd64` 與 `linux/arm64` 的多架構映像 manifest，因此相同標籤可在 Intel/AMD 主機，以及 Apple Silicon 與 ARM 伺服器等 ARM64 主機上使用。只有一個映像：`latest`、`<sha>` 與標籤版本的 `vX.Y.Z` 都由同一個 `Dockerfile` 建置。Docker Hub 認證會儲存為 GitHub Actions 機密，不應提交到儲存庫。

若要在本機建置相同的多架構映像檔，請建立支援兩種平台的建置器，並將結果直接推送到登錄檔：

```sh
docker buildx create --use --name vidora-builder
docker buildx build --platform linux/amd64,linux/arm64 -t YOUR_DOCKERHUB_USERNAME/vidora:latest --push .
```

單一架構映像檔請繼續使用 `docker build -t vidora:latest .`，以符合你建置所在機器的架構。

### 自動發版

根目錄的 `VERSION` 檔（由 `internal/version` 讀取）是唯一的版本來源。變更版號的提交合併到 `main` 後，`.github/workflows/release.yml` 會先執行完整測試，通過後才建立 `vX.Y.Z` 的 annotated tag，並以 `docs/releases/vX.Y.Z.md` 作為發佈說明建立 GitHub Release，最後觸發 `docker-publish.yml` 建置該版本的映像檔。已存在的 tag 或 Release 會自動跳過，重跑不會重複發版；若只有 tag 而沒有 Release，會補上 Release。網頁右下角的版號由伺服器以執行中的版本注入，因此一定與 GitHub Release 一致。

Ask AI 每次送出提問時，會自動使用目前影片的整部逐字稿（含原文、譯文與時間碼）、目前播放時間及即時截圖；支援影像且影片可播放時預設附圖，可自行取消。自動截圖不會固定時間，下一題會重新擷取；手動按「擷取畫面」則固定該畫面與時間，主工作區可解除固定，固定時提問欄位會顯示附件預覽。分享頁的提問欄位也會顯示要附上的畫面（勾選附圖時為即時預覽），其「擷取畫面」不再顯示於影片下方，移除附件即停止附圖。畫面擷取失敗或模型不支援影像時，仍可使用逐字稿與時間提問。全文、相關字幕、摘要、對話及選用搜尋預設不設長度上限，整部逐字稿全文送出；模型回應長度超限時，自動改以 8000 token 預算（保留 1500 給回答）縮短內容重試一次，縮短或略過的部分在介面與模型提示都會明確標示，不會宣稱已送出全文。可設定 `VIDORA_ASK_BUDGET_TOKENS` 為固定 token 上限（至少 2000）讓每次提問全程限量，0 或未設定表示不設上限。

AI 功能需要環境或 `.env` 中的 API 金鑰。對話功能——翻譯、摘要、影片小節與 Ask AI——使用對話供應商（`VIDORA_CHAT_API_KEY`、`VIDORA_CHAT_BASE_URL`、`VIDORA_CHAT_MODEL`）；自動轉錄使用語音轉文字供應商（`VIDORA_TRANSCRIPTION_API_KEY`、`VIDORA_TRANSCRIPTION_BASE_URL`、`VIDORA_TRANSCRIPTION_MODEL`）。兩者都是相容於 OpenAI 的端點，會回退到 `OPENAI_API_KEY` 與 `OPENAI_BASE_URL`；轉錄會持續沿用對話設定，直到你提供自己的金鑰或基底網址，因此單一金鑰仍可設定兩者，而第二個供應商可接手音訊。API 格式會從網址偵測，`VIDORA_CHAT_PROTOCOL`／`VIDORA_TRANSCRIPTION_PROTOCOL`（`auto`、`openai`、`gemini` 或 `openai_compatible`）可強制指定，例如用於主機名稱無法揭露格式的代理伺服器；管理頁面中的每個 AI 服務都有相同的「API 格式」選項。管理員儲存的服務端點要求 HTTPS，但明確的本機端點與私有 IPv4 網段除外（`localhost`、`127.x.x.x`、`::1`、`*.localhost`、`host.docker.internal`、`10/8`、`172.16/12`、`192.168/16`、`100.64/10`）；HTTP 不加密，僅應在可信任的區域網路或 VPN 使用。查詢字串、片段與認證資訊仍不允許。Vidora 在 Docker 中執行時，回送服務網址（`localhost`、`127.x.x.x`、`::1`、`*.localhost`）會自動改送至 `host.docker.internal`，因此在主機上設定的供應商可在容器內繼續運作（部署指令碼會設定該主機閘道對應）。Google Gemini 網址（`https://generativelanguage.googleapis.com/v1beta`）也會處理：對話會送到其 `/openai` 下的 OpenAI 相容層，語音轉文字則使用原生轉錄 API，每次互動會以 Base64 內嵌接收每個語音片段，並回傳字詞層級時間戳記。Gemini 的代理伺服器同樣不需要 Files API：`auto` 也會將 Gemini 模型名稱視為原生格式，而當 `/audio/transcriptions` 回應 `404` 時，片段會在閘道的 `/v1beta/interactions` 重試一次（會記住該網址，因此後續片段會略過缺少的端點）。因此，以 `http://127.0.0.1:8317/v1` 這類 OpenAI 風格網址設定的代理伺服器，不需要第二個語音服務即可運作。若兩個端點都不存在，錯誤會說明缺少 `/audio/transcriptions`，並建議選擇 Gemini API 格式。未設定模型時會依供應商預設（OpenAI 為 `gpt-4o-mini` 與 `whisper-1`，Gemini 為 Gemini 對話模型與 `gemini-3.5-transcribe`，Meta 為 `muse-voice-transcribe-1.0`，MAI（`*.services.ai.azure.com`）為 `MAI-Transcribe-2-Streaming`）。轉錄需要 FFmpeg，且只送出偵測到的語音片段；翻譯、摘要、小節與產生的回答會將逐字稿文字送至對話供應商。只有在使用者保持啟用「附上目前畫面」並提出問題時，Ask AI 才會送出靜態影像。當設定的模型無法辨識影像時，請設定 `VIDORA_VISION_MODEL=none`：核取方塊會停用、請求會在送出前說明，畫面會被捨棄，而不是送往會忽略它的供應商。儲存的問題會記錄是否實際使用了畫面。網路搜尋上下文為選用，支援 SerpKite 與 Exa；金鑰可在管理頁面或環境變數設定。容器需要可用的 DNS 與對供應商主機的外送 HTTPS；當查詢失敗（`Temporary failure in name resolution`）或在送出任何內容前連線被拒絕時，請求會在 2 秒與 5 秒後重試兩次；持續失敗時會指出無法解析的主機。回應 `429`（速率限制或配額）或 `503`（無法使用）的供應商也會重試，分別在 5 秒、15 秒、30 秒與 60 秒後（`Retry-After` 標頭或 Gemini 的 `retryDelay` 會取代預定等待，上限 60 秒），因為這些回應表示請求未被處理；持續的速率限制會說明已重試，並建議降低同時執行的工作數。對話請求（翻譯、摘要、小節與 Ask AI）單次最多等待 300 秒，讓回應較慢的思考模型有足夠時間完成一整批字幕；若供應商仍未回應，工作會停止並說明原因，重試時從上一個完成的翻譯批次接續，不會重送已完成的部分。若仍持續失敗，請明確設定解析器（Compose 中的 `dns:`，或 `docker run` 的 `--dns`）。

Gemini 的串流轉錄模型（例如 `gemini-3.5-transcribe-live`）改走 Live API 的 WebSocket 工作階段：Vidora 等待 `setupComplete` 後，以 100 毫秒為單位送出 16 kHz 單聲道 PCM，最後送出 `audioStreamEnd`，再收集定稿的 `inputTranscription` 語句。未指定語言時由模型自動辨識，指定語言時會放入 `languageCodes`。Live API 單一工作階段上限為 10 分鐘，而 Vidora 的語音片段最長 240 秒，仍在限制內。Live API 只提供語句層級的時間，不提供字詞時間戳記或說話者分離；有回報 `startOffset`／`endOffset` 時直接採用，否則依文字長度分配該片段的時間，因此字幕時間是估計值，Vidora 不會輸出虛構的字詞時間。此路徑需要代理伺服器轉送 WebSocket（Vidora 使用 Go 的 WebSocket 用戶端，不需額外套件）；若服務不支援 Live API，請改用非串流的 `gemini-3.5-transcribe`。

Meta Muse 也可作為轉錄供應商：在環境變數將 `VIDORA_TRANSCRIPTION_BASE_URL` 設為 `https://api.meta.ai/v1`（或在管理頁面建立相同網址的轉錄服務，並填入模型 `muse-voice-transcribe-1.0`），環境變數的模型留空時也會自動使用 `muse-voice-transcribe-1.0`。Vidora 會把每個語音片段以 multipart 送到 `/v1/asr/transcribe`，要求 `DIARIZATION` 模式，因此可使用語句層級時間戳記、模型端的自動語音活動偵測與說話者分離；非 WAV 音訊會先以 FFmpeg 轉成單聲道 16 kHz PCM WAV。未指定語言時由模型自動辨識；指定語言時會轉成 Muse 接受的英文名稱放入 `languageBias`，不在支援清單中的語言會在送出前拒絕。Muse 的檔案上傳限制為 32 MB、10 分鐘，Vidora 預設每次最多只送 240 秒，通常遠低於上限。Meta 目前不回報辨識到的語言代碼，因此自動偵測時逐字稿的語言欄位會留空；說話者標籤只屬於單次請求，跨片段可能改變，並非跨影片的固定人物身分。結構化逐字稿與 JSON 匯出保留 `speaker` 欄位供修訂往返，但畫面字幕、預覽及 VTT／SRT／ASS 匯出不會自動加上 `A:`、`B:` 等說話者標籤；原文或譯文本來就有的 `A:` 文字不會被刪除。

Microsoft Foundry 的 MAI 轉錄可作為轉錄供應商，依模型名稱與 Microsoft 端點分流兩種格式（明確指定 `openai`／`gemini` 格式時不會走這些路徑）。批次模型（`MAI-Transcribe-2`、`MAI-Transcribe-1.5`；名稱含 `mai-transcribe` 且不含 `streaming`）走 Fast Transcription API：以 multipart 送到 `/speechtotext/transcriptions:transcribe?api-version=2025-10-15`（`Ocp-Apim-Subscription-Key` 標頭驗證），`definition` 送出 `enhancedMode`（`model` 填模型名稱、`modelOptions.timestamps: "word"`）與 `diarization.enabled: true`，指定語言時 `locales` 放單一語言代碼（菲律賓文 `fil`、挪威文 `nb`，目錄的 `tl`、`no` 自動對應；不在模型語言清單中的語言會在送出前拒絕），未指定時由模型自動偵測。回傳的 `phrases` 逐段附**真實的詞級時間戳記**（`offsetMilliseconds`／`durationMilliseconds`）與說話者標籤（`speaker`，僅限單次請求內一致、跨片段可能改變），`locale` 為偵測到的語言，Vidora 直接採用、不做估計；說話者標籤保留於結構化逐字稿與 JSON 匯出供修訂往返，但畫面字幕、預覽及 VTT／SRT／ASS 匯出不會自動加上 `A:`、`B:` 等說話者標籤（同 Muse 的處理）。端點填資源根網址（`https://<resource>.cognitiveservices.azure.com`）或區域端點（`https://<region>.api.cognitive.microsoft.com`，Azure 入口網站與語音服務快速入門顯示的 `https://eastus.api.cognitive.microsoft.com/` 即屬此類）；模型留空時這些端點自動使用批次模型 `MAI-Transcribe-2`。模型部署須在 MAI-Transcribe 支援的區域（Microsoft「LLM 語音」區域清單目前含 `centralindia`、`eastus`、`northeurope`、`southeastasia`、`westus`、`westus2`，請以官方文件為準）。後台「取得模型清單」對這些端點顯示內建的 MAI 模型（此類端點沒有 OpenAI 的 `/models` 清單）；「測試連線」以空的 Fast Transcription 請求驗證端點與金鑰（不送出推論、不計費），串流模型則改以「測試轉錄」驗證。

串流模型（`MAI-Transcribe-2-Streaming`；名稱含 `mai-transcribe` 與 `streaming`）改走 Realtime API 的 WebSocket 工作階段：以 WebSocket 連線 `/mai/v1/realtime?intent=transcription` 並以 `api-key` 標頭驗證，等 `session.created` 後送出 `session.update`（`turn_detection`、`noise_reduction` 均為 `null`，由 Vidora 自行提交），再以 100 毫秒為單位送出 16 kHz 單聲道 PCM16；與管線 silence filter 相同的 0.45 秒停頓、無停頓語句滿 8 秒、以及片段結束時送出 `input_audio_buffer.commit`，逐段收集 `delta` 定稿（照原文附加、不增刪空格）與每次提交的 `completed` 全文，`intermediate` 臨時後綴不採用。Realtime API 的事件只有文字、不回報語言與時間戳記：指定語言時放入 `session` 的 `language`（語言對應同批次模型），自動偵測時逐字稿的語言欄位留空；Vidora 以每段提交內的有聲範圍推估語句時間，字幕時間是估計值，不會輸出虛構的字詞時間（與 Live API 相同的處理），需要精確詞級時間戳記請改用批次模型 `MAI-Transcribe-2`。端點填 Foundry 資源根網址（`https://<resource>.services.ai.azure.com`；模型留空時在 Foundry 網址自動使用 `MAI-Transcribe-2-Streaming`），單一工作階段上限 1 小時、Vidora 的語音片段最長 240 秒仍在限制內；此路徑需要代理伺服器轉發 WebSocket（Vidora 使用 Go 的 WebSocket 用戶端，不需額外套件）。MAI 兩種模型皆為公開預覽、無服務等級協定，不建議用於生產工作負載。

網路搜尋為選用，支援 [SerpKite](https://serpkite.com/docs) 與 [Exa](https://exa.ai/docs)。管理員可在 **/admin > 網路搜尋** 直接選擇供應商並貼上 API 金鑰：金鑰以 AES-256-GCM 加密存放於資料庫，畫面只顯示來源與 SHA-256 指紋，不會回讀明文；資料庫金鑰優先於環境變數。也可以在部署環境（或 `.env`）設定 `SERPKITE_API_KEY`、`EXA_API_KEY` 與選用的 `VIDORA_SEARCH_PROVIDER`（`serpkite` 或 `exa`，預設 `serpkite`）。預設會在主要供應商沒有金鑰或查詢失敗時改用另一個供應商；備援可在管理頁面關閉。`/api/config` 會回報 `web_search_available=true`（並保留舊欄位 `google_search_available` 供既有用戶端使用）。未設定任何金鑰時，Ask AI 核取方塊會保持停用並說明可在後台設定；分享頁面在連結開放 AI 時也提供同一個選用核取方塊，但只顯示通用說明，不會透露環境變數名稱。在將搜尋視為可用前，請以真實的公開查詢驗證。

登出會立即在伺服器上撤銷工作階段：即使 Cookie 被複製也會失效，而 **登出所有裝置** 會使該帳號在該時刻之前簽發的所有工作階段失效。紀錄會在工作階段原本就會到期的時間過後清理，且只儲存 Cookie 的 SHA-256 指紋，絕不儲存權杖本身。媒體回應會標記 `Cache-Control: private`，因此共用快取無法保留另一個帳號的影片。

若要要求受限制的 Google 登入，請設定 `VIDORA_GOOGLE_CLIENT_ID`、`VIDORA_GOOGLE_CLIENT_SECRET`、`VIDORA_GOOGLE_REDIRECT_URI`、`VIDORA_SESSION_SECRET`（至少 32 個字元），並在 `VIDORA_AUTH_ALLOWED_EMAILS` 或 `VIDORA_ADMIN_EMAILS` 中設定至少一個地址（以逗號分隔）。使用 `openssl rand -hex 32` 產生工作階段密鑰。選用的 `VIDORA_SHARE_LINK_SECRET`（設定時同樣至少 32 個字元）把分享連結、觀看者 Cookie 與觀看者記憶金鑰的簽章從工作階段密鑰中拆開，一處外流不再能偽造另一處；未設定時沿用 `VIDORA_SESSION_SECRET`，既有分享連結持續有效。在 Google OAuth 用戶端中註冊重新導向 URI。Turnstile 為獨立選用功能，不設定其欄位即可只使用 Google OAuth；若有設定 Turnstile 金鑰而要停用，可明確設為 `VIDORA_TURNSTILE_ENABLED=0`。公開部署仍必須使用 HTTPS callback、`VIDORA_PUBLIC_ORIGIN` 與 `VIDORA_TRUSTED_PROXIES`（或在 peer 直接是 Cloudflare 邊緣時改用 `VIDORA_TRUST_CLOUDFLARE_IPS=1`），代理保留 canonical Host 並覆寫協定標頭，完整設定見上方「登入驗證與 HTTPS 部署」。啟動時會拒絕不完整的 OAuth、已啟用但不完整的 Turnstile，或不符要求的公開傳輸設定。OAuth 設定為空時，Vidora 在本機使用時不驗證身分。Go 伺服器只讀環境變數，不會載入 `.env`，在本機執行時請先 `set -a; . ./.env; set +a`；Docker 透過 `--env-file` 讀取同一個檔案。官網首頁 `/` 一律公開。啟用 OAuth 後，沒有有效工作階段就開啟 `/workspace` 會重新導向至 `/login`；登入成功後前往工作區，訪客則前往個人觀看紀錄（`/history`）。登入後側邊欄會顯示帳號的顯示名稱（在管理頁面設定）與電子郵件地址。

上傳與網址匯入預設限制為 2 GB 與 3 小時。只有在部署有足夠儲存與處理容量時，才調整 `VIDORA_MAX_UPLOAD_BYTES` 與 `VIDORA_MAX_DURATION_SECONDS`。時長驗證需要 `ffprobe`。

瀏覽器上傳採用分塊續傳，因此不需要提高 Cloudflare 方案的 100 MB 單一請求上限，也不受快取規則影響（POST／PUT 本來就不會快取）。前端以 `POST /api/videos/{id}/uploads` 建立工作階段，再以 `PUT /api/videos/{id}/uploads/{upload_id}?offset=N` 逐塊送出，最後 `POST …/complete`；每個區塊預設 4 MiB，低於 Free／Pro 的 100 MB 限制，也比較不會撞上代理約 100 秒的請求逾時。區塊大小可用 `VIDORA_UPLOAD_CHUNK_BYTES` 調整（1 MiB–64 MiB）；若使用者上行頻寬很低，調小區塊比調大更能避免逾時。傳輸中斷時前端會查詢工作階段目前位移並從該處續傳，伺服器也會回報 `409` 與實際 `offset` 來校正。舊的單一 `PUT /api/videos/{id}/media` 仍保留相容，但經過 Cloudflare 代理時仍受 100 MB 限制。

上傳工作階段只存在單一服務程序的記憶體中，預設 24 小時未使用即失效（`VIDORA_UPLOAD_SESSION_TTL_SECONDS`），維護執行緒每分鐘清除過期工作階段與暫存檔，程序啟動時也會刪除前次執行留下的 `vidora-upload-*` 暫存檔；重啟後用戶端必須重新開始。為避免長時間佔用磁碟，每位使用者最多同時保有 2 個工作階段、全站最多 64 個，宣告總量上限 16 GiB，且建立時保留至少 256 MiB 磁碟空間；工作階段建立只計入一次上傳限流，後續區塊不重複計次。若 Vidora 前方另有 Nginx，請把 `client_max_body_size` 設為至少一個區塊（預設 4 MiB）；Caddy 預設沒有請求主體上限。使用 S3 媒體儲存時，`complete` 會在下一個請求中把完整檔案上傳到 S3，超大檔可能超過 Cloudflare 約 100 秒的來源逾時；這種情況應改用本機儲存，或改採瀏覽器直傳 S3／R2 的預簽章網址方案。

只有在位址、每個重新導向跳轉與連線的對等端都解析到全域可路由位址時，才會接受網址匯入，因此無法透過 Vidora 觸及回送、私人、連結本機與中繼資料位址。若回報的時長或檔案大小超過限制，會在下載開始前拒絕；下載期間傳輸大小超過限制則會中止。下載器會取得重新導向鏈中經驗證的最終位址；`yt-dlp` 自身的請求也走同一組守衛連線，包含它自行跟隨的重新導向、格式清單、HLS／DASH 資訊清單與片段網址，且只允許 HTTP、HTTPS 與 `data:`。每次連線後都會以實際對等端位址再檢查一次，因此重新綁定 DNS 的名稱也無法繞過。

長時間工作會在具上限的背景工作集區中執行（`VIDORA_JOB_CONCURRENCY`，預設 2）。工作者會以執行租約（`VIDORA_JOB_LEASE_SECONDS`，預設 120）認領工作，執行期間傳送心跳，並在每個完成的階段後儲存檢查點。程序停止或租約到期時，工作會回到佇列，從最後的檢查點接續，而不是從頭開始。使用 `POST /api/jobs/{id}/cancel` 停止工作：佇列中的工作會立即停止，執行中的工作會在下一個階段界線停止，且絕不寫回剩餘階段。`POST /api/jobs/{id}/retry` 會佇列新的嘗試，沿用原始輸入與已完成階段。`GET /api/jobs/{id}/logs` 會傳回已移除認證資訊、Cookie 與簽署網址的診斷日誌。工作失敗時，日誌還會包含獨立的 `錯誤詳細資料` 事件，內含例外類型、供應商原始回應（例如翻譯服務回傳的不相符字幕）與追蹤記錄的結尾，因此即使工作列只顯示簡短訊息，完整原因仍在下載的報告中。當翻譯服務回傳的字幕少於送出數量，或有片段的譯文是空白時，Vidora 會只針對缺少與空白的項目（以及回報缺漏時最後一個回傳、可能被截斷的項目）再要求最多 2 次，仍不完整時才以該報告讓工作失敗；原文本來就是空白的片段不會送給翻譯服務，也不會被當成空白譯文。

若要將影片存放在 S3，請設定 `VIDORA_S3_BUCKET` 與 `AWS_REGION`。認證會透過標準 AWS SDK 認證鏈載入。請保持儲存貯體為私人，並為你的部署設定其生命週期與存取政策。

常用設定：

| 變數 | 預設值 | 用途 |
| --- | --- | --- |
| `VIDORA_HOST` | `127.0.0.1` | HTTP 繫結位址 |
| `VIDORA_PORT` | `8000` | HTTP 連接埠 |
| `VIDORA_DATA_DIR` | `./data` | SQLCipher 資料庫與本機媒體目錄 |
| `VIDORA_DATABASE_KEY` | 必填、無預設 | 64 個十六進位字元；資料庫與 .vdb 的外部金鑰，須分開安全保存 |
| `VIDORA_MAX_UPLOAD_BYTES` | `2147483648` | 最大上傳大小（2 GB） |
| `VIDORA_UPLOAD_CHUNK_BYTES` | `4194304` | 分塊上傳的區塊大小（4 MiB；範圍 1 MiB–64 MiB） |
| `VIDORA_UPLOAD_SESSION_TTL_SECONDS` | `86400` | 未完成上傳工作階段的保留時間（60 秒–7 天） |
| `VIDORA_MAX_DURATION_SECONDS` | `10800` | 最大影片時長（3 小時） |
| `VIDORA_JOB_CONCURRENCY` | `2` | 背景工作工作者數量 |
| `VIDORA_JOB_LEASE_SECONDS` | `120` | 執行租約與回收時間窗 |
| `VIDORA_MIGRATION_OWNER` | `local` | 在擁有者隔離之前建立之資料的擁有者 |
| `VIDORA_BUILD_COMMIT` | 空 | `/api/config` 與頁尾回報的提交；Docker 映像檔會從 `BUILD_COMMIT` 設定 |
| `VIDORA_VISION_MODEL` | 對話模型 | 對純文字模型設為 `none`，以便事先拒絕畫面 |
| `VIDORA_CHAT_API_KEY` | `OPENAI_API_KEY` | 用於翻譯、摘要與 Ask AI 的對話供應商金鑰 |
| `VIDORA_CHAT_BASE_URL` | `OPENAI_BASE_URL` | 對話供應商基底網址 |
| `VIDORA_CHAT_PROTOCOL` | `auto` | 對話 API 格式：`auto`（從網址偵測）、`openai`、`gemini` 或 `openai_compatible` |
| `VIDORA_CHAT_MODEL` | 供應商預設 | 對話模型（`gpt-4o-mini`，或 Gemini 網址使用 Gemini 模型） |
| `VIDORA_TRANSCRIPTION_API_KEY` | 對話金鑰 | 語音轉文字金鑰；與基底網址一起設定以使用第二個供應商 |
| `VIDORA_TRANSCRIPTION_BASE_URL` | 對話基底網址 | 語音轉文字基底網址 |
| `VIDORA_TRANSCRIPTION_PROTOCOL` | 對話協定，否則 `auto` | 語音轉文字 API 格式；值與 `VIDORA_CHAT_PROTOCOL` 相同，`auto` 會在缺少 `/audio/transcriptions` 時於 Gemini 的 `/v1beta/interactions` 重試 |
| `VIDORA_TRANSCRIPTION_MODEL` | 供應商預設 | 語音轉文字模型（`whisper-1`，Gemini 使用 `gemini-3.5-transcribe`，Meta 使用 `muse-voice-transcribe-1.0`，MAI 使用 `MAI-Transcribe-2` 或 `MAI-Transcribe-2-Streaming`）；Gemini 名稱也會在代理伺服器後方選擇原生 API；Gemini 的 `-transcribe-live` 名稱則使用 Live API WebSocket 串流；含 `mai-transcribe` 的名稱走 MAI 格式——含 `streaming` 者用 Realtime API WebSocket 串流（估計時間），其餘（`MAI-Transcribe-2`、`MAI-Transcribe-1.5`）用 Fast Transcription 批次 API（真實詞級時間戳記與說話者分離） |
| `VIDORA_TRANSCRIPTION_CONCURRENCY` | `4` | 同一部影片可同時送出的語音片段數；長影片會平行轉錄，供應商限制併發時設為 `1` |
| `VIDORA_TRANSCRIPTION_CLIP_SECONDS` | `240` | 單次轉錄請求最多涵蓋的秒數（10–240）；調高可減少請求次數，但每次上傳與回應也更大 |
| `SERPKITE_API_KEY` | 空 | SerpKite 搜尋 API 金鑰；也可在管理頁面「網路搜尋」加密儲存 |
| `EXA_API_KEY` | 空 | Exa 搜尋 API 金鑰；也可在管理頁面「網路搜尋」加密儲存 |
| `VIDORA_SEARCH_PROVIDER` | `serpkite` | 預設搜尋供應商：`serpkite` 或 `exa`；管理頁面儲存的選擇優先 |

帳號術語表可從側邊欄的 **翻譯術語** 編輯，轉錄校正規則則從 **轉錄校正詞庫** 編輯。每次儲存都會送出其所依據的修訂版本；若另一個分頁先儲存，請求會回應 `409` 及目前的規則本，編輯器會保留本機草稿，並可依要求重新載入遠端版本。空白的儲存會清除規則本，修訂版本會持續遞增，因此舊分頁永遠無法勝出。
| `VIDORA_S3_BUCKET` | 空 | 設為啟用 S3 媒體儲存 |
| `VIDORA_GOOGLE_CLIENT_ID` | 空 | 與其他 OAuth 值一起設定以要求 Google 登入 |
| `VIDORA_AUTH_ALLOWED_EMAILS` | 空 | 以逗號分隔的登入允許清單 |
| `SERPKITE_API_KEY` | 空 | 啟用選用的 SerpKite 搜尋上下文；管理頁面可覆寫 |
| `EXA_API_KEY` | 空 | 啟用選用的 Exa 搜尋上下文；管理頁面可覆寫 |
| `VIDORA_SEARCH_PROVIDER` | `serpkite` | 預設搜尋供應商（`serpkite` 或 `exa`） |

當所有 OAuth 欄位、工作階段密鑰與兩個電子郵件允許清單都為空時，Vidora 沒有使用者驗證。部分設定的驗證會使啟動失敗，而不是退回本機模式。免登入模式僅限 loopback HTTP 開發；所有對外部署都必須啟用 OAuth 與可信 HTTPS 代理，Turnstile 則為選用；不能僅以私人 LAN 或代理驗證取代必要的 OAuth／HTTPS 條件。

背景處理會顯示在影片詳細資料下方。工作失敗時，錯誤會保持可見，動作選單可重新處理影片。因伺服器重新啟動而中斷的工作會重新接手，並從最後完成的階段接續。沒有 AI 金鑰時，網址匯入仍會在背景下載；設定金鑰後可稍後再開始處理。

刪除影片會移除其擁有的每個已儲存物件，包括先前被取代的來源，因此本機磁碟與 S3 不會累積孤兒物件。

`POST /api/videos/{id}/jobs` 會佇列一個背景工作（`kind` 為 `pipeline`、`transcribe`、`translate`、`translate_preview`、`summarize`、`ai_correct`、`refetch`、`export` 或 `embed`），並以 `202` 回應工作記錄，包括工作所依據的輸入修訂版本。已有工作執行中時提交第二個工作會回應 `409` 及執行中的工作。每個工作回應都會保留既有欄位。啟用驗證時，影片、資料夾、工作與工作日誌只有擁有者可見，而在擁有者隔離之前建立的資料屬於 `VIDORA_MIGRATION_OWNER`。`transcribe`、`pipeline` 與 `ai_correct` 工作會快照語言選擇（`language_selection`，見下文；`ai_correct` 亦沿用影片現有選擇）與帳號的校正規則，因此重試會重現原始請求，而不是套用之後變更的設定。`ai_correct` 不需要媒體檔，因此只匯入字幕的影片也能校正；它接受選用的 `theme`（最多 200 個字元，覆寫以影片標題推導的主題）與 `passes`（0–4，覆寫 `VIDORA_AI_CORRECTION_PASSES`），並需要對話 AI 金鑰。`export` 與 `embed` 接受 `subtitle_format` 與 `language`（或放在 body 中），並共用相同的驗證，因此不支援的容器／格式組合會在佇列任何內容前被拒絕。`embed` 工作會將字幕影片副本呈現為新影片，並將其 ID 記錄在工作 `checkpoint.embed_video` 中；失敗的 `embed` 工作會移除建到一半的副本，而不是留下空白影片。

背景 `transcribe` 工作在轉錄、詞庫校正與 AI 逐字稿校正後自動產生小節；完整 `pipeline` 則在翻譯與摘要完成後，使用最終字幕產生小節。小節在原工作內執行並保存來源快照，不會額外排入互相衝突的工作。重新轉錄會更新過期的 AI 小節；已儲存的人工編修（包含生成途中才儲存的編修）一律保留，最新的 AI 小節則不重複生成。只有語音服務、沒有對話 AI 時，略過小節生成但轉錄仍成功；只下載影片、單獨翻譯或產生摘要不會自動生成小節。小節失敗或取消不會移除已完成的字幕、摘要與舊小節；重試沿用已完成階段與原來源快照，若來源已變更須重新建立工作。生成結果與工作完成狀態會在同一交易發布，完成後網頁自動重載播放器的小節進度條，不必開啟小節面板；同片重新載入不會覆蓋尚未儲存的編修草稿。

`translate_preview` 會從目前字幕修訂版本建立依擁有者範圍的候選版本，且不寫入即時逐字稿。其工作檢查點會在審查就緒時提供候選版本 ID。`GET /api/videos/{id}/translation-previews/{preview_id}` 會傳回來源、目前與候選文字以供比較；`POST /api/videos/{id}/translation-previews/{preview_id}/apply` 只有在來源字幕修訂版本未變更時才會套用、封存先前的字幕，若另一個編輯贏得競態則回應 `409`。未套用的預覽會在一日後到期。

`POST /api/videos/{id}/ask` 接受 `snapshot_time_ms`（擷取畫面的時刻），未擷取快照時回退到 `current_time_ms`；生成記錄會保留該時刻、實際使用的摘要修訂版本，以及是否送出畫面。

工作區 Ask AI 勾選「附上目前畫面」時，提問氣泡會立即顯示本次擷取的縮圖與時間，手動固定的快照則沿用原始畫面與時間。回應及保存的對話 `context.frame_status` 區分：
- `sent`：模型請求成功回應，已送交畫面；不代表模型一定讀懂圖片。
- `unavailable`：未設定 AI 或未開放影像能力，畫面未送交模型。
- `failed`：模型呼叫失敗，改用字幕檢索，畫面未用於本次回答。
- 空字串：未附圖。

手動送出與點擊初始問題使用相同的附圖流程。影片仍在載入或跳轉時，介面先顯示「擷取中」，最多等待 5 秒讓畫面就緒，再連同圖片送出；不會因畫面尚未就緒而略過勾選的附件。擷取失敗或逾時會標示未附圖並提供重試，問題不會送出；等待擷取時也可按「停止」取消。背景載入的歷史對話不會覆蓋已開始的新提問與附件。

介面在等待回應時顯示傳送中，連線中斷或取消而未取得確認時顯示「畫面傳送未確認」。重新載入後仍保留已保存的附圖狀態與大小限制內的縮圖。

匯入、上傳、重新轉錄與完整重新處理都使用同一種承載資料選擇語言：

```json
{ "language_selection": { "mode": "candidates", "ids": ["ja", "ko"] } }
```

`mode` 為 `auto`、`fixed`（恰好一個 ID）或 `candidates`（兩到四個 ID）。較舊的 `language` 字串仍會被接受，表示「強制使用此語言」；`es-MX` 之類的區域 ID 會送出共用的供應商代碼。上傳會以 `language_selection` 查詢參數中的 JSON 字串傳送同一個物件。`GET /api/languages` 會列出目錄、模式與候選數量上限。

`GET /api/lexicon` 與 `PUT /api/lexicon` 管理翻譯術語。`GET /api/correction-lexicon` 與 `PUT /api/correction-lexicon` 以相同的修訂版本檢查管理轉錄校正規則：承載資料為 `{ "entries": [{ "source": "...", "target": "..." }], "revision": <current> }`，若儲存所依據的修訂版本已過期，會回應 `409` 並在 `correction_lexicon` 下提供目前的規則本，呼叫端則保留其草稿。回應會回報 `limit`（200）與 `max_field_length`（120）。

`GET /api/app-version` 提供公開、不可快取的 `{version, build_commit, revision}`；`revision` 是程式與前端資源的版本指紋，用於提示更新，不暴露帳號或部署憑證。`GET /api/config` 另會回報 `client_build`，以及執行中的 `version`、`build_commit` 與能力旗標（`ai_available`、`transcription_available`、`vision_available`、`web_search_available`）與上傳限制。GitHub Actions 建置 Docker 映像檔時一律讀取根目錄的 `VERSION` 檔作為版本號並注入 `BUILD_VERSION`；有發佈 tag 時會先確認 tag 與 `VERSION` 相符，不相符即拒絕建置。網頁右下角的版號由伺服器在回應頁面時以執行中的版本注入，不寫死在靜態檔，因此一定會與 GitHub Release 一致。本機建置若未提供版本，會使用程式內的開發預設值。映像檔也會記錄建置它的提交（`BUILD_COMMIT`，匯出為 `VIDORA_BUILD_COMMIT`）；空值只表示未記錄提交。

升級前，資料庫會複製到 `VIDORA_DATA_DIR/backups/vidora-v<version>-<timestamp>.sqlite3`，因此結構定義變更可透過還原該檔案回復。

## 影片對外分享

啟用完整 Google OAuth 登入後，影片擁有者可從播放器工具列開啟 **分享**，為同一部影片建立多個獨立連結。訪客不需要 Vidora 帳號，只能在獨立頁面播放該片與分享者開放的字幕；若分享者另外開啟分享版 Ask AI，訪客可在該頁就這部影片提問，但仍不能上傳、編輯、存取其他影片或呼叫私人 AI API。未登入的內部 API 仍會拒絕存取；本機免登入模式不開放建立或使用對外分享，請勿將免登入部署直接暴露在公開網路。

每個連結可設定名稱、8–128 字元密碼、含時區的到期時間、觀看次數上限、最多 20 個允許的 Google 帳號、字幕開關、分享版 Ask AI 政策，以及視覺浮水印。空白密碼表示不額外要求密碼；若指定帳號，仍須通過 Google 登入驗證。空白到期與觀看上限表示不限制。浮水印預設開啟，包含自訂文字、已驗證的訪客 Email（若有）與觀看時間。分享管理清單提供狀態、累積次數、最後觀看時間、近 30 個 UTC 日的每日統計與最近 20 次入場紀錄，Email 會遮罩。

- **分享後可調整設定**：在既有連結展開「一般分享設定」，即可修改名稱、期限、觀看上限、Google 帳號名單、浮水印與字幕開關；密碼可選擇保留、更換或移除，舊密碼與雜湊不會送回瀏覽器。網址、累積統計與歷史不變；已到期／額滿連結可延長期限或調整上限，已撤銷連結則不能恢復。時間欄位使用瀏覽器本地時區。變更密碼、名單、期限、浮水印或字幕時，既有觀看授權會失效，訪客需重新驗證；只改名稱或觀看上限不會中斷現有授權。
- **設定衝突保護**：影片與資料夾的一般設定使用各自管理端點 `PUT /api/videos/{id}/shares/{share_id}`／`PUT /api/folders/{id}/shares/{share_id}`；送出欲變更欄位與管理 GET 回傳的 `expected_settings_revision: share.settings_revision`。未送 `password` 保留密碼，空字串移除；過時版本回應 `409`，介面重新載入後由使用者確認再儲存。一般設定、AI 政策、資料夾內容與通知必須分開送出，各自版本互不覆蓋。

- **連結可重複顯示**：擁有者可隨時重新開啟分享清單，查看與複製同一網址。網址使用隨機分享 ID 與獨立用途的 HMAC 簽章產生，資料庫仍不儲存明文觀看憑證。舊版隨機網址僅存雜湊、無法還原，因此清單提供同一分享的新固定網址；原網址仍有效，兩者共用密碼、到期、觀看上限、統計及撤銷狀態，不會建立另一份分享或重設額度。密碼使用加鹽 PBKDF2-SHA256 儲存，無法取回明碼。
- **資料夾分享**：從資料庫的資料夾工具列開啟分享，可為同一資料夾建立多個獨立連結，各自選取目前可播放的影片，並沿用上述密碼、收件人、到期、觀看上限與統計。新建或移入的影片預設不分享；擁有者可隨時增減選取，亦可暫時清空而保留網址。影片移出、刪除或替換來源後會移除該分享的選取，即使移回也必須重新勾選；封存資料夾會清空選取並停止訪客存取。訪客只能看到選取清單，順序與擁有者的資料夾手動排序一致。
- **資料夾排序與批次移動**：在資料夾內使用拖曳或上移／下移按鈕調整影片順序，重新載入後仍保留；搜尋時不提供排序，以免覆蓋隱藏影片順序。新建或移入影片依序附加在末尾。勾選多部影片後可一次移入指定的自有、未封存資料夾；只移動勾選項目，整批先驗證再寫入，保留原有單片移動。每次批次移動、分享選取或完整排序最多處理 1,000 部影片；超過上限的資料夾仍可瀏覽，但不能一次重排。
- **排序衝突保護**：排序清單與持久版本在同一個資料庫 snapshot 讀取；多分頁／多裝置同時編輯時，伺服器在寫入交易內比較版本。舊版本回應 `409`，不覆蓋新排序；介面提示衝突並載入最新狀態，不會自動重送舊清單。新增、刪除、單片／批次移動、排序、復原及資料夾封存／owner 改變都會使相關版本失效，移出再移回也不能繞過檢查。
- **批次移動復原**：影片庫列出最近 24 小時內尚未使用的批次移動紀錄，可一鍵還原原資料夾與精確排序位置；紀錄依 owner 隔離，持久儲存在現有 SQLCipher 加密資料庫，重新整理或重啟後仍可使用。整批移動沒有實際改變資料夾時不建立紀錄。復原只能成功一次；若影片／資料夾已刪除、owner／使用中範圍改變，或任一來源／目的地資料夾的成員或排序有後續變動，會整批拒絕並提示衝突，不會部分復原。**復原絕不重建先前撤回的分享授權**；影片離開目的地時也會依正常規則撤回該處的分享選取，若需公開必須重新勾選。
- **分享內容變更提醒**：資料夾分享的每次實際新增／移除都會記錄，包含移出、刪除、來源／擁有者變更與封存造成的自動撤回。重排或重存相同選取不產生假變更。管理清單顯示累計摘要、逐片標題快照與寄送結果；建立時選取與升級前既有內容視為基準，不補造歷史。變更摘要只在分享管理介面顯示，訪客的影片清單不顯示變更說明；摘要不包含已撤回影片的標題或 ID。
  - **每次自由選擇是否寄信**：儲存選取預設不寄信，內容先獨立完成。若要通知，再勾選變更與本次收件者，按「寄送所選變更通知」。沿用下方 TLS SMTP 設定，不建立背景訂閱，不預選收件者，也不變更觀看權限。**通知收件者不得超出觀看授權**：連結設有指定觀看者清單時，收件者必須在清單內（比對不分大小寫），任一不在清單即整批拒絕、不寄信也不記錄；未設清單的開放連結才可自由輸入收件者。無 SMTP 仍可更新分享與查看摘要。郵件只含分享識別碼與本次尚未通知事件的新增／移除數，不含影片標題、分享 token、密碼、OTP 或 SMTP 憑證。
  - **交付狀態與去重**：各事件／收件者在連線 SMTP **之前**持久記錄嘗試；成功顯示「已交付 SMTP」（不保證進入信箱），例外顯示「失敗或結果不明」。程序中斷可能留下「處理中或結果不明」。SMTP 無法保證 exactly-once，因此採保守 at-most-once：相同事件不會對相同收件者重寄，包含逾時、並行請求與回應遺失後重送；無法確認的通知可能未送達，需另外聯絡對方。寄送失敗不回滾選取，不顯示為內容更新失敗。多位收件者各自寄送，不互相暴露地址；部分成功可在紀錄中辨識。
  - **保留上限**：每個連結保留最近 1000 筆逐片事件與對應寄送去重；超出時由 SQL trigger 原子清理舊事件及其寄送資料，累計數與 revision 不受影響。已清理事件的 ID 不再接受通知請求，避免去重清理後重寄。每次最多選 100 筆、20 位收件者，每筆事件累計最多 20 位不同收件者；刪除分享會連帶清除其事件／寄送資料。
  - **API**：`PUT /api/folders/{folder_id}/shares/{share_id}` 的 `{video_ids, expected_revision}` 只更新選取；`expected_revision` 取管理 GET 所得 `share.changes.revision`，過時回覆 409，應先重新整理確認。分開送 `{notification: {change_ids: [整數事件 ID], recipients: [Email]}}` 才寄信，不可與 `video_ids` 混用。通知回覆 HTTP 200 與逐事件／收件者 `deliveries`（`sent`／`unknown`／`attempted`），並標示 `content_saved: true`；格式／權限／SMTP 設定錯誤仍回覆對應 4xx／503，但不影響先前已儲存內容。通知事件選擇是逐筆歷史差異，不會把曾新增又移除的兩筆事件合併成未變更。
- **分享觀看版面**：單片與資料夾分享沿用一般使用者工作區的主題、可收合影片側欄、頂部工具列、播放器與右側學習面板；單片清單顯示唯一的已選取影片，清單僅使用已獲授權的標題與時長。未授權的功能直接隱藏，不顯示上傳、匯入、編輯、分享管理或私人閱讀入口；Ask AI 與字幕樣式依分享權限顯示，個人觀看紀錄入口僅在確認觀看者已登入後顯示。窄螢幕使用同款影片抽屜與底部工具列，學習面板改為浮層／全頁面板；清單按鈕支援鍵盤並標示展開狀態，資料夾尚未選片時預設展開，選片後與單片分享預設收合。重新整理不重載仍獲准的目前影片、不另計觀看；若影片被移除，會清除播放並重新展開清單。版面共用不改變授權：分享頁仍只載入分享專用程式並呼叫分享範圍 API。
- **分享版 Ask AI**：分享者逐連結決定是否開放。預設關閉，匿名累計上限不預填，必須明確填入整數（0–1,000,000）後才允許未登入觀看者提問；調高上限只增加剩餘次數，不重設已用量。提問自動使用該分享影片的整部逐字稿、目前時間與畫面（可取消附圖），不會讀取其他影片或寫入擁有者的私人對話；超出共用長度預算會明確提示裁切。自動截圖保留目前字幕與分享浮水印，附上的畫面以附件預覽顯示於提問欄位（勾選「附上目前畫面」時為即時預覽，手動擷取則固定畫面及其原始時間），不會顯示在影片下方；移除附件即停止附圖，重新勾選即恢復自動擷取。獲准使用 AI 的訪客與登入使用者功能一致：可沿用最新的影片摘要、附上目前畫面、延續同一分頁的追問，也能自行勾選網路搜尋（需部署端已設定搜尋服務）；回答以 Markdown 呈現，字幕時間戳可跳回該片段，影片字幕與外部網路來源分開列出，字幕不足或未開啟搜尋時會明確說明，而部署端的搜尋設定訊息不會外流到公開頁面。個人對話以不可逆的識別碼保存於該連結與影片範圍，重新載入可續、可隨時清除；未登入的觀看者由一方 Cookie 識別，登入後則以帳號識別。已登入的觀看者優先使用自己的每月額度，不足時直接拒絕，不會改扣連結的匿名池；未登入者每次提問扣一次連結累計次數，不扣分享者個人月額度。送出即計次，失敗或停止不退，相同 `request_id` 的傳輸重送只扣一次；停止後即使回答已完成也不顯示內容。關閉 AI、撤銷連結或額度用盡都在呼叫模型前拒絕。分享頁會顯示本次可用額度與「登入者優先使用個人額度」的說明；匿名未開放時仍允許已登入者提問，因此按鈕不會預先停用。`view.ai` 與 `folder.ai` 提供開關、匿名上限／剩餘、revision 與 `vision_available` 影像能力布林值，不含擁有者或 token；其中 `web_search` 僅提供 `available` 與服務名稱 `label`，不含環境變數名稱或金鑰。
- **個人觀看紀錄**：同一登入帳號的每個分享連結只列一筆，重複開啟不增加列表項目；資料夾分享連回最近觀看且仍獲准的影片，各影片的續播進度分別保留。資料夾影片清單顯示同一份播放紀錄：已看完的影片標示「✓ 已看完」，未看完的顯示上次位置，未登入觀看者沒有紀錄也不顯示標示。既有同一連結的多筆影片進度也會自動合併顯示，不刪除進度。若最近影片已被移出分享，改用較早但仍有效的觀看紀錄；沒有仍有效的影片、連結已過期／撤銷或分享者停用時不列出。不同分享連結與不同帳號維持獨立，歷史入口不會略過分享密碼或 Google 帳號驗證，也不揭露影片名稱或縮圖。
- **個人觀看操作**：播放設定收在工作區工具列的「更多」選單；全螢幕只顯示影片舞台、字幕與浮水印，不包含工具列。訪客可播放／暫停、跳轉、調整 0.25–3 倍速度與音量／靜音、重複播放；提供劇院模式、保留浮水印的全螢幕與播放快速鍵。倍速等播放操作不寫回擁有者資料；除主動更新刷新所需的一次性分頁續播暫存外，不另外儲存在瀏覽器。
- **分享字幕與主播放器一致**：兩頁使用相同 `captions.js`／`captions.css`、影片下方字幕模式列與右側字幕樣式面板，提供 6 組共 25 個樣式欄位，播放字幕只提供 **無／中文／雙語** 三個選項，另可選擇 VTT／ASS。未手動選擇時仍依有效核准排版的語言決定中文或雙語；舊「原文」偏好與原文排版預設在播放時改用雙語，按鈕始終標示實際播放模式。此限制不影響字幕編輯、排版與匯出的原文能力。每次載入影片先繼承分享者目前的字幕預設及有效核准排版，再疊加此瀏覽器對**此分享、此影片**調整過的欄位；未調整欄位仍使用新的分享者預設。原文參考字級維持譯文的 0.72，保留核准換行與原始空白、獨立譯文時間碼、缺譯提示及文字本身的 `A:`／`B:`，不自動加入說話者標籤。字幕關閉的分享不傳送文字、排版、設定或結構定義，亦無法取得字幕下載或從介面啟用。
  - **只存我的字幕調整**：僅在瀏覽器 `localStorage` 的 `vidora:share-captions:v1:<share_id>:<video_id>` 保存經共用結構定義正規化的局部樣式、語言與格式覆寫。ID 由已授權回應明確提供，不使用觀看 token、密碼、驗證碼、challenge、grant 或 cookie 作為鍵／值，不新增匿名帳號觀看歷史／進度；主動更新刷新所需的一次性分頁續播狀態另見「更新期間的畫面與播放」。舊全域字幕偏好不會覆蓋所有分享者的預設；儲存不可用或資料損壞時回退至記憶體／分享者預設。**恢復分享者預設**只清除此範圍的字幕覆寫，不重設時間、暫停、倍速、音量、重複播放或劇院模式，也不呼叫擁有者設定 API。
  - **全螢幕限制**：ASS 在頁內／容器全螢幕使用共用樣式層；沒有浮水印的分享若進入原生 VIDEO 全螢幕，改用預載的可讀 WebVTT 備援，退出後恢復樣式層，介面說明近似呈現限制。啟用浮水印時只允許包含浮水印的容器全螢幕；偵測到繞過容器的原生全螢幕會退出並說明，平台不支援容器時請用劇院模式。字幕樣式、模式、格式與全螢幕切換不會重載媒體或改動播放狀態。
- **本機截圖**：可擷取並儲存 PNG，使用共用引擎的目前字幕選取與樣式；ASS 取目前可見分頁／核准行，譯文模式只取譯文，無字幕或未開放字幕不畫字幕，並保留目前浮水印。Canvas 的樣式是近似，不保證重現全部 ASS 變形／文字內字級。截圖不會上傳、不會呼叫 AI，也不是影片或字幕下載功能。授權失效、切換影片或離開頁面會清除截圖、字幕軌及 Blob／CSSOM／監聽資源，但已取得的文字、已儲存的檔案無法追回。
- **計次方式**：每次新開或重新整理分享頁，成功通過驗證後算一次；密碼／Google 驗證失敗不計次。資料夾連結以整次入場計一次，切換影片或重新整理清單不另計次；播放、拖曳、Range 請求、字幕與狀態檢查亦不重複計次。觀看上限以資料庫交易原子扣額，已成功入場者可繼續播放，額滿只拒絕新入場；這是入場次數，不是獨立人數或看完次數。
- **授權時效**：一次入場最長 8 小時，且不得超過分享本身的到期時間。取消分享、到期、影片刪除、來源檔案被替換或擁有者帳號被停用，都會使既有授權失效。串流期間重新驗權，觀看頁每 15 秒檢查狀態；已緩衝或已取得的內容無法追回。來源替換後需重新建立分享，避免舊連結不知情地播放新內容。
- **紀錄保留**：觀看明細與每日統計保留最近 30 日，在後續成功入場時清理；累積次數持續保留。限流鍵只存經 HMAC 處理的連線資訊，不保存原始 IP。

### 資料夾排序與復原 API

需 owner 登入；寫入沿用 same-origin 檢查。

- `GET /api/folders/{id}/order`：回傳同一個讀取交易的 `{videos, revision}`，包含完整排序清單（不受搜尋／分頁影響）。
- `PUT /api/folders/{id}/order`：body 為 `{video_ids, expected_revision}`；必須使用上述 snapshot 的整數版本與完整 ID 清單。缺少／無效版本為 `400`，版本過時為 `409`，成功回傳 `{videos}`。下一次編輯應重新取得 snapshot，不可把另一次 `/api/folders` 的版本與舊清單拼接。
- `POST /api/videos/move`：body 為 `{video_ids, folder_id}`，回傳 `{videos, undo}`；`undo` 為 `{id, created_at, expires_at, video_count}`，無實際移動時為 `null`。
- `GET /api/videos/move-undos`：回傳 `{undos}`，僅含目前 owner 的未用、未到期紀錄摘要，不公開內部位置快照。
- `POST /api/videos/move-undos/{id}/undo`：無需 body，成功回傳 `{restored: true, video_ids}`；不存在／其他 owner 為 `404`，已用／到期／資料衝突為 `409`。衝突時不修改任何影片或消耗紀錄；相依資料夾任一成員異動即保守拒絕復原。

### 限定 Google 帳號與選用 SMTP

在影片或資料夾分享中填入允許的 Google 帳號 Email，即可要求訪客按「使用 Google 帳號驗證」。沿用既有 Google OAuth 設定與 callback，不需要額外 SMTP、寄送驗證碼或註冊 Vidora。伺服器只信任 Google 回傳且已驗證的地址，不接受訪客自行填寫的 Email 作為身份。訪客可切換帳號；若還有觀看密碼，Google 返回後需重新輸入。已登入 Vidora 的獲准 Google 帳號可直接使用目前身份。

分享驗證使用一次性、綁定該分享的 OAuth state，以及最長 8 小時、僅限該分享路徑的 HttpOnly cookie；不會建立 Vidora 帳號、私人媒體庫登入或繞過一般登入／註冊限制。此獨立身份流程沿用登入限流及全站 Turnstile 設定：啟用時，影片與資料夾訪客都先前往 `/s/{token}/login` 完成人機驗證，再啟動 Google 登入；直接呼叫 `/s/{token}/google` 也必須通過後端驗證，缺少、過期或重複使用的 challenge 均不會簽發 OAuth state。只有專用驗證頁允許 Cloudflare 指令碼與 frame，分享播放頁維持原有嚴格 CSP。登入後固定返回原分享，停用 Turnstile 時則維持原有 Google 驗證流程；一般 Vidora 會員准入政策不變。升級時會清除舊驗證碼、使舊版限定收件人的觀看授權失效，但保留既有分享網址與統計，訪客改用 Google 重新驗證。

若通過驗證的 Google 帳號本來就是獲准的 Vidora 成員（管理員准入政策或 `VIDORA_AUTH_ALLOWED_EMAILS` 名單），驗證成功會一併簽發一般登入的 `vidora_session` cookie，讓該成員直接登入並保持登入狀態，分享頁標題會顯示其帳號與「個人觀看紀錄」連結。非成員僅取得該分享的觀看權限，不會自動建立帳號或登入；分享被拒、取消或帳號不在該分享允許名單時，一律不簽發登入 cookie。

**SMTP 僅用於資料夾內容變更通知，與觀看驗證無關。** 需要手動寄送通知時，才在部署環境或 `.env` 設定下列變數並重啟服務。SMTP 憑證不會寫入影片資料庫。

| 變數 | 預設值 | 用途 |
| --- | --- | --- |
| `VIDORA_SMTP_HOST` | 空 | SMTP 伺服器主機名稱 |
| `VIDORA_SMTP_PORT` | `587`／`465` | STARTTLS／SSL 連接埠 |
| `VIDORA_SMTP_FROM` | 空 | 寄件人純 Email 地址，不含顯示名稱 |
| `VIDORA_SMTP_SECURITY` | `starttls` | `starttls` 或 `ssl`；不允許明文 SMTP |
| `VIDORA_SMTP_USERNAME` | 空 | SMTP 帳號；與密碼一起設定 |
| `VIDORA_SMTP_PASSWORD` | 空 | SMTP 密碼或服務商應用程式密碼 |

只支援加密 SMTP。若 TLS relay 不需帳密，可同時留空帳號與密碼；TLS 憑證仍會驗證。SMTP 未設定或暫時故障不影響 Google 驗證、建立／修改分享、內容選取或播放。舊 `/s/{token}/code` 端點回應 `410`，不再寄出驗證碼。

### 公開部署與限制

公開分享必須使用 HTTPS，並正確設定 OAuth callback 與 `VIDORA_PUBLIC_ORIGIN`。反向代理應避免快取 `/s/*`，也應關閉或遮蔽這些路徑的存取日誌，因為路徑含觀看憑證；Vidora 自己的請求日誌會遮蔽分享權杖，分享頁與媒體會回應 `no-store`、不送出 Referer、不允許 iframe 嵌入並要求搜尋引擎不要索引。限流採 TCP 連線的實際對等 IP，不信任 `X-Forwarded-For`；使用反向代理時訪客可能共用一組限流，請在代理層加上適合部署規模的節流策略。

請妥善保存 `VIDORA_SESSION_SECRET`；輪替會改變管理清單重顯的簽章網址，先前重顯且並非最初建立時取得的網址會失效。資料庫雜湊保留的最初建立網址（包含舊版隨機網址）仍依原分享限制有效；若要停止所有網址，請撤銷該分享，不要以輪替密鑰代替撤銷。

觀看頁不提供影片／字幕下載、逐字稿或 AI 摘要入口；但原生播放與視覺浮水印**不是 DRM**，無法完全防止錄影、截圖或技術性下載。持有未限定 Google 帳號的連結與密碼者仍可轉交他人，敏感內容建議同時使用限定 Google 帳號、短效期限與浮水印。

## 管理員後台

完成 Google OAuth 設定後，以 `VIDORA_ADMIN_EMAILS`、`VIDORA_OPERATOR_EMAILS`、`VIDORA_VIEWER_EMAILS` 指派管理員、操作員與檢視者 Google 帳號，登入後從側欄 **管理後台** 或 `/admin` 進入。一般使用者、未登入者與本機免登入模式都不能存取 `/api/admin/*`。角色只讀取部署環境，且每次請求重新驗證；後台不能授予或變更角色，要求變更角色的請求會直接拒絕。同一帳號同時列於多個名單時依管理員 → 操作員 → 檢視者順序取最高權限；角色名單中的帳號不必重複列於 `VIDORA_AUTH_ALLOWED_EMAILS`。修改環境名單後重新啟動服務。官網首頁 `/` 可公開瀏覽；啟用 Google 登入後，未登入造訪 `/workspace`（或相容入口 `/static/index.html`）才會導向 `/login` 登入頁，登入成功後返回工作區。側欄會顯示後台設定的顯示名稱與 Google 電子郵件。

### 功能與權限

- **角色範圍**：管理員擁有全部功能；操作員可讀取報表、管理一般使用者與背景工作、處理服務錯誤、確認告警，但不能讀取或修改金鑰、服務設定、備份、價格、預算、設定與 CSV 匯出。檢視者只能讀取報表，且使用者、操作者、訊息與告警內容會遮罩。環境指定的工作人員帳號不可從後台停用，操作員也不能修改其他工作人員。
- **總覽**：最近 30 個 UTC 日的請求／錯誤趨勢、成功率、已回報 token 數、使用者與執行中工作。未回報的 token 保持未知，不推算金額。
- **使用者**：新增 Google 登入白名單、顯示名稱、停用／恢復、撤銷所有裝置工作階段、每月配額。停用立即使現有登入失效，但保留影片資料；環境指定的管理員不可從後台停用。移除環境一般使用者會取消其環境授權；資料庫明確新增的使用者仍以後台設定為準。
- **AI 服務與金鑰**：管理 chat（翻譯、摘要、問答）與 transcription（語音轉錄）兩種服務，設定 HTTPS API 網址（HTTP 僅限 `localhost`、`127.x.x.x`、`::1`、`*.localhost`、`host.docker.internal` 與私有 IPv4 網段 `10/8`、`172.16/12`、`192.168/16`、`100.64/10`；HTTP 不加密，僅應在可信任的區域網路或 VPN 使用）、模型、綁定金鑰、啟停與每類唯一預設。不得在網址加入帳密、查詢參數或片段。Vidora 若以 Docker 執行，設定為 loopback（`localhost`、`127.x.x.x`、`::1`、`*.localhost`）的服務會自動改走 `host.docker.internal`，因此主機上的 AI 服務不需另外改網址；部署腳本會設定 Docker 主機閘道映射。服務編輯器可先綁定金鑰或輸入一次性臨時 API Key，按「讀取可用模型」向供應商 `/models` 取得模型清單並從選單選擇，仍可手動輸入模型 ID；清單會依服務類型過濾：對話服務只列出對話模型，語音轉錄服務只列出轉錄模型，已知不相容的模型（如 TTS、圖片、影片、嵌入、即時對話與審核模型）會隱藏；轉錄模型的串流版本（例如 `gemini-3.5-transcribe-live`）仍會列在轉錄服務，用途無法確認的模型則歸在「其他模型」由使用者自行判斷。臨時金鑰只隨該次讀取送出，不會儲存或寫入稽核，儲存服務仍需綁定已建立的金鑰。每個服務可選「API 格式」：自動偵測（預設，依網址判斷；模型名稱是 Gemini 時也走 Gemini 原生格式）、OpenAI、Gemini 或 OpenAI 相容，用於網址無法判斷格式的代理或閘道。轉錄服務回報 `/audio/transcriptions` 404 時，自動偵測會改試代理的 `/v1beta/interactions`，成功後同一工作不再重試缺少的端點。回應 401／403 時，錯誤訊息會提示確認金鑰與 API 格式，並附上供應商回應狀態碼；Gemini 回應 400 時也會提醒確認使用的是 Gemini API 金鑰。連線測試會讀取 `/models`；對話服務接著送出一次 `SAY HI` 測試推論並顯示回覆，推論會計入 AI 使用紀錄與配額，但不保存提示詞或回覆。轉錄服務的連線測試仍只讀取 `/models`，實際推論請使用「測試轉錄」。測試回覆僅供連線參考，不保證模型支援所有功能。
- **使用者活動紀錄**：僅完整且已登入的管理員可查看最近 90 天的觀看、登入與 AI 使用紀錄，支援使用者／活動類型／影片／UTC 日期／關鍵字篩選、分頁、詳情與 CSV。操作員、檢視者及本機免登入模式均不開放。觀看包含逐次事件、實際播放時間與位置，登入包含結果、IP 與精簡裝置資訊，AskAI 包含提問全文、提問時影片位置、處理結果與服務／模型／用量；不保存 AI 回答、完整供應商提示詞或原始瀏覽器識別字串。使用者列表可直接開啟該帳號的活動紀錄。
- **AI 使用紀錄**：記錄使用者、服務、模型、操作、影片／工作識別碼、時間、耗時、狀態與供應商回報 token；不保存提示詞、回答或媒體內容。清單依影片 ID 分組（沒有影片的請求歸在「未指定影片」），展開影片才載入該影片的 AI 事件，事件可再逐筆展開查看完整欄位；可用影片 ID 精確篩選，或直接搜尋影片 ID。匯出仍維持每筆請求一列。
- **服務錯誤／操作稽核**：彙整 AI、背景工作及伺服器錯誤，可標記已處理；設定修改、撤銷登入、工作操作、匯出與清理都有管理員與時間紀錄。後台錯誤訊息只含分類與狀態，不保存原始請求或供應商回應。既有工作詳細日誌可能含字幕診斷內容，只限授權的使用者／管理員查看。
- **背景工作**：跨使用者查看狀態及日誌、取消等待／執行中工作、重試失敗或已取消工作。取消在安全檢查點停止，不保證能中止已送出的供應商請求；重試沿用原輸入與完成階段。列表／操作回應不提供原始 params、詞庫或 checkpoint。
- **健康狀態**：SQLite 快速完整性檢查、資料磁碟容量、FFmpeg／FFprobe、登入／加密／AI 設定與媒體儲存類型。這些是本機／設定檢查，不代表遠端 S3 或 AI 可連線。
- **告警中心**：持續保存的服務錯誤率、工作卡住、配額與預算警示，可個別確認；恢復後自動標記已解決。管理員可選擇啟用 HTTPS Webhook 推送到自建端點，不寄送電子郵件。
- **備份與還原**：預設備份關閉，啟用後每天建立 SQLCipher 與本機媒體的加密 .vdb 快照；排程依選取時區輸入並轉為 UTC。可手動在背景建立、上傳、驗證、下載、刪除及安全線上還原，也保留停止服務後使用的離線 CLI。
- **AI 成本與預算**：管理員可為精確的服務／模型組合設定每百萬 token 的輸入與輸出美元價格，取得依實際 token 計算的每筆估算與 UTC 月彙總；可設定全域或每位使用者的月預算警示。這是估算，不是供應商帳單。
- **服務品質**：以保留的請求紀錄呈現各服務／模型的成功失敗數、成功率與延遲 P95；超過取樣上限時只取最新紀錄並明確標示。
- **匯出與保留**：使用紀錄、錯誤、稽核可依條件匯出 UTF-8 BOM CSV，每次最多最近 10,000 筆，並防護試算表公式注入。日期篩選包含起訖 UTC 日期。使用與錯誤預設保留 90 天、稽核 365 天；可調整為 7–3650 天（稽核至少 30 天），手動清理或由服務每天清理一次（每小時檢查）。保留政策不刪除影片、既有工作日誌、每月配額計數或成本帳本，請另行規劃資料庫／媒體備份與儲存政策。
- **重新整理**：每個頁面右上角保留手動「↻ 重新整理」按鈕，並可選擇自動重新整理間隔（關閉／15 秒／30 秒／1 分鐘／5 分鐘，預設每 30 秒，記在瀏覽器）。自動重新整理只在整頁閒置時進行：編輯或確認視窗、進行中的操作、未送出的表單與篩選輸入、背景分頁，以及正在輪詢的更新／備份狀態都會讓該輪略過，不會以重新載入覆寫輸入內容。

### 金鑰加密與服務切換

以以下指令產生 32 bytes 隨機主金鑰，設定至 `VIDORA_KEY_ENCRYPTION_KEY`，再重新啟動服務：

```sh
openssl rand -base64 32
```

後台輸入的 API 金鑰以 AES-256-GCM 加密後存入 SQLite，每筆使用獨立 nonce 與識別碼驗證；API 只回傳遮罩與不可逆指紋，不能讀回明文。編輯留白保留原金鑰，輸入新值即可輪替；被服務引用的金鑰不能刪除。環境金鑰僅顯示已設定／未設定，不能由後台讀取、編輯或刪除。不設定 AI 憑證主金鑰 `VIDORA_KEY_ENCRYPTION_KEY` 仍可使用原有環境 AI 設定，但完整資料庫金鑰 `VIDORA_DATABASE_KEY` 永遠必填。

**主金鑰必須與資料庫分開安全保存及備份，不要提交至 Git。** 遺失或直接更換主金鑰會使既有儲存金鑰無法解密，需要重新輸入 API 金鑰；不能只還原 SQLite 就恢復服務。主金鑰不是登入工作階段密鑰，不要重用 `VIDORA_SESSION_SECRET`。

沒有自訂服務的類型沿用既有環境設定；某類新增自訂服務後，只使用該類的自訂預設。停用預設服務、停用其金鑰、取消預設或無法解密時會停止該類 AI 功能，**不會偷偷退回環境金鑰**。刪除該類全部自訂服務才會恢復環境預設；chat 與 transcription 分開設定，自訂 chat 不會暗中把金鑰送到環境 transcription 網址。新增／切換網址會向該供應商傳送所綁定的金鑰及推論資料，請只設定信任的服務，部署端應限制對外網路與私人網段存取。

### 使用者活動紀錄與隱私

完整管理員從後台 **使用者活動紀錄** 查看觀看、登入與 AI 三類紀錄，或從使用者列表按「活動紀錄」精確篩選該帳號。清單依最後更新時間排列；觀看「詳情」可逐頁查看開始／恢復、播放回報、暫停／緩衝、跳轉、結束／離開事件的發生與伺服器接收時間。觀看在真正開始播放時建立工作階段，每 15 秒回報累計播放秒數；暫停、緩衝與拖曳不計觀看時間，也不把跳到片尾當成看完整部影片。播放位置百分比不是已觀看內容的百分比。

回報會等待有效影片長度；暫時斷線、逾時、限流與伺服器錯誤會保留頁面記憶體中的原始事件，依序退避重送，恢復連線時立即再試。每個事件以工作階段與序號去重，保留原發生時間，延遲補送不會被誤判為瞬間暴增觀看秒數；授權失效仍停止回報。換片的佇列彼此隔離，不讓失效來源卡住新影片。播放中的紀錄超過 60 秒未更新會標示「回報中斷」。回報失敗不阻擋播放；瀏覽器強制關閉、離線時離頁、超過 24 小時才補送或未能取得有效影片長度仍可能遺失尚未送達的事件，不會推測補齊。不持久化分享權杖或建立裝置指紋；這不是防作弊、出席認證或計費依據。

分享頁以目前授權的實際觀看／提問者歸屬紀錄，不以影片擁有者代替。匿名觀看標示 `anonymous`，無法確定實際操作者的歷史 AI 紀錄標示 `unknown`；不為匿名訪客建立跨分享追蹤識別碼。單片與資料夾分享均須由觀眾實際播放才建立觀看紀錄，關閉字幕也不影響追蹤；只開啟分享頁不算觀看。每次回報都重新驗證分享期限、撤銷狀態及影片權限。本機免登入模式不建立虛構帳號觀看紀錄。

Ask AI 即使只回傳字幕檢索結果，或關閉聊天保存，仍會記錄實際提問者、影片與分享來源；純檢索標示「字幕檢索／未呼叫模型」，不建立推論使用紀錄、不扣 AI 配額或費用，未回報的模型與 token 留空。真正推論沿用既有使用紀錄同步活動，不重複計次；分享配額預檢拒絕也會記錄「已阻擋」，重送同一個已認領的推論請求則不新增活動。未通過分享授權或格式驗證的請求不冒充成功提問。通過授權與輸入驗證後即獨立保存提問全文、提問時影片位置與處理結果（包含失敗、阻擋、取消），與個人聊天分開；匿名提問也保存，清除對話或 `persist: false` 不會刪除管理提問紀錄。真正推論會原子合併至同一筆活動，不額外扣額；取消生成仍保留已提交的問題。僅保存使用者提交的問題，不保存 AI 回答、完整供應商提示詞、對話上下文、影格或供應商錯誤內容。提問介面明示管理用途、90 天保存與完整管理員可見範圍。

只完成分享用 Google 身分驗證的訪客也會留下成功登入活動，但不因此建立 Vidora 會員或應用程式工作階段；既有會員不會重複記錄。已驗證但未獲分享存取權的帳號留下失敗登入活動。一般登入與分享登入均依上述可信代理規則記錄訪客 IP，不改變登入限流的計數來源；歷史 Docker gateway IP 無法還原，須更新後重新登入驗證新紀錄。

`GET /api/admin/activity` 與 `/api/admin/export/activity` 使用相同篩選：`type=watch|login|ai`、完整使用者 Email／`anonymous`／`unknown` 的 `owner`、精確 `video_id`、UTC 起訖日期 `from`／`to`、字面關鍵字 `q`；清單用 `limit`／`offset` 分頁，CSV 最多 10,000 筆、UTF-8 BOM，並防護公式注入。關鍵字也搜尋已收集的提問；CSV 包含提問全文，每筆觀看仍匯出摘要。`GET /api/admin/activity/watch/<id>/events` 另提供觀看事件分頁（`limit` 最大 200、`offset`）；所有端點均要求已登入的完整管理員，僅有報表讀取或匯出能力不足以取得紀錄。日期依紀錄開始時間篩選。活動及其事件／提問獨立保留 90 天並自動清理，不因既有 AI 使用報表設定較短保留期或刪除影片而提早消失；不改動配額或帳務。Migration 43 保留舊觀看的最後摘要並標示不完整，不從個人聊天回填歷史提問，先前未收集或已刪除的歷史無法還原。詳情不含 AI 回答、完整供應商提示詞、Cookie、分享權杖、原始 User-Agent 或裝置指紋。登入 IP 與精簡裝置資訊僅供授權管理員檢查使用情況。

### 日期時間顯示

影片工作區、分享頁、觀看紀錄與管理後台皆可切換 **台灣 UTC+8**／**UTC**，首次預設台灣時間，並在同一瀏覽器記住選擇、跨分頁同步。切換只更新日期時間，不重新載入影片、不變更播放頭。分享到期時間與備份每日排程依選取時區雙向轉換；管理或分享編輯視窗開啟時會暫緩切換，以免未儲存輸入被重新解讀。資料庫與 API 仍使用 UTC；日期篩選、每日統計、CSV 匯出及月配額／預算繼續依 UTC 計算，介面會明確標示。

### 每月配額與計數

每位使用者預設不限量，可設定非負整數；`0` 表示禁止新 AI 推論。每次 `complete` 或音訊片段轉錄在送出前以 SQLite 交易原子預扣一次，並行請求不會超額；供應商失敗仍算一次，超額拒絕與尚未設定金鑰則不計。一次影片轉錄、翻譯、分段摘要、格式補問可能產生多次請求；Gemini 先嘗試 `/audio/transcriptions`、再改用原生端點的偵測重試，屬於同一片段推論的輔助操作，不另外計次。DNS／連線拒絕前未送出資料的安全重試不額外計次；供應商以 429／503 拒絕後的自動重試也包含在同一筆片段請求內。不使用估算金額或 token 限額。

配額月份以 UTC 月份區分，自動進入新月份；清理紀錄不會重設配額。達到上限後同步 API 回應 `429`，背景工作標示失敗並可在調高配額／下個月後重試。已預扣並開始的請求不會因調低配額而中斷；伺服器中斷或紀錄寫回失敗時已預扣的次數保留，未完成的使用紀錄不代表供應商成功或失敗；不擅自替其他 worker 判定結果，紀錄到保留期限後一併清理。

### 告警與 Webhook

告警保存在 SQLite，不是只存在瀏覽器的工作階段：服務錯誤率超過門檻且有足夠樣本、工作執行過久、每月請求配額接近上限、估算 AI 支出達到預算門檻時各建立一筆；相同條件在冷卻時間內不重複建立提醒，恢復後自動標記解決。操作員與管理員可確認告警，重複確認不會產生重複稽核紀錄。Webhook 預設關閉，只在管理員設定 HTTPS 網址後推送；網址為寫入專用，讀取設定只回報是否已設定，不會回傳網址，留白提交則保留原網址。

Webhook 內容刻意最小化，只含告警識別碼、類型、嚴重度、發生時間與次數；不會包含使用者、影片、提示詞、供應商回應或金鑰。設定 `VIDORA_ALERT_WEBHOOK_SECRET` 後，每次請求附上 `X-Vidora-Timestamp`（UTC Unix 秒）與 `X-Vidora-Signature: sha256=<HMAC-SHA256(timestamp + "." + 原始 JSON bytes)>`，並帶 `Idempotency-Key`。傳送為 at-least-once，接收端必須依 Idempotency-Key 去重。Vidora 只連線解析後的公開 DNS／IP，固定實際連線位址以防 DNS 重綁，不快取、不跟隨重導、不經代理、不讀回應內容，單次逾時 5 秒，每個告警最多嘗試 5 次、每輪最多送出 10 則。Webhook 是額外通知管道；告警本身仍在後台可見。

### 備份與還原

備份預設關閉，必須由管理員在後台啟用。啟用後每天在指定時間（`HH:MM`）建立一次快照；介面依選取時區顯示與輸入，伺服器仍按 UTC 排程。單檔上限可設為 1 MiB–100 GiB，預設 100 GiB；升級時只有原本為 2 GiB 的舊預設會自動提高，其他自訂值保持不變。開始前保守估算未壓縮大小及磁碟空間，不足時以中文說明且不開始封存。手動建立回應 HTTP `202` 後在背景執行，後台每 3 秒更新狀態與失敗原因；離開備份頁即停止輪詢。可保留 1–50 份已完成備份，失敗紀錄另留最近 20 筆，不會擠掉可復原的備份。每日建立有耐久 claim，同一 UTC 日期重啟或失敗後不會重複建立；程序崩潰留下的未完成檔案會在後續檢查中標為失敗並清理。封存期間再次建立、驗證、上傳或下載等衝突操作會立即回應 `409`，不會堆積請求。

備份僅在建立 SQLCipher 資料庫快照與本機媒體硬連結時短暫取得寫入屏障；壓縮與加密在屏障外以背景執行緒串流處理，不會整段鎖住網站讀寫。原子替換與刪除媒體不影響舊檔快照；若偵測到原地改寫會重新快照，持續變動則安全失敗。檔案系統不支援硬連結時才退回全程寫入屏障，期間寫入可能等待；備份完成需保有足夠磁碟空間。關閉服務時會等待背景備份收尾。

下載檔名為 `.vdb`（`application/octet-stream`），gzip TAR 以 AES-256-GCM 分幀串流加密，每幀使用獨立序號 nonce 與認證資料，避免大型封存超過單一 GCM 訊息限制；結束幀防止截斷，且驗證幀順序與尾加資料。隨機 salt／nonce，透過 HKDF-SHA256 從資料庫金鑰派生獨立用途金鑰；標頭與所有內容皆認證，讀取仍相容舊 v2 封存。包含的 SQLite 一致性副本本身仍是 SQLCipher 加密，另含 `VIDORA_DATA_DIR/media` 中已登記的媒體檔與 manifest；不在磁碟建立明碼資料庫或整份明碼 TAR。**只有當 Vidora 服務持有伺服器鎖，且所有資料庫／媒體寫入都經過共用活動鎖時，快照才保證一致**；直接修改資料庫或媒體目錄、或同時執行另一個未協調的寫入者，可能得到不一致內容。備份不含 `VIDORA_DATABASE_KEY`、AI 憑證主金鑰、環境變數或登入工作階段密鑰，這些必須另外安全保存。使用 S3 媒體時，Vidora 不會為了備份而連線 S3，媒體必須由部署端另行備份。

管理後台可對完成的備份執行安全線上還原：先輸入 `RESTORE`、確認密鑰需獨立保存，再次確認後才執行。系統要求沒有進行中的背景工作，並在最多 30 秒內取得排他屏障；條件不符回應 `409`，不會直接覆蓋。還原前建立 `restore-rollback-*` 復原點，還原期間讀寫會暫停；若服務中途停止，下次啟動會復原未完成的還原。請事先通知使用者並保留獨立備份。

也可使用離線 CLI。先停止所有 Vidora 程序，再執行：

```sh
vidora-archive restore ARCHIVE --confirm RESTORE --acknowledge-separate-secrets
```

先在環境載入原始 `VIDORA_DATABASE_KEY`。CLI 會在解開任何成員之前驗證整份 `.vdb` 的 GCM 認證，再串流檢查 SHA-256、安全路徑、schema 版本、SQLCipher `quick_check` 與頁面認證。錯誤金鑰、修改、截斷或舊明碼 ZIP 都會拒絕，原始資料不會被替換。解開的資料庫仍加密；還原的實體媒體維持原有儲存方式。保留可回滾的舊資料庫目錄及 WAL／SHM（若原先是舊明碼資料庫，該回滾目錄也需隔離清理）。執行中的服務持有伺服器鎖時會拒絕還原。若上次還原中斷，會留下 `.restore-pending` 紀錄並拒絕自動重試，需依訊息手動完成或回滾。還原後以相同資料庫、AI 憑證及環境／工作階段密鑰啟動。

### AI 成本估算、預算與品質

管理員可為精確的 `service_id` 與 `model` 組合設定輸入、輸出價格（美元／每百萬 token，最多 6 位小數、上限 1e9）。每次請求在預扣配額的同一交易中保存當下價格快照，完成後以實際回報 token 計算；每筆合併估算四捨五入（half-up）到微美元，月彙總以整數文字保存以避免 SQLite 溢位。**這是估算，不是供應商帳單**；未回報 token、逾時或沒有價格的請求標為未知或待定，未知不等於 0。建立時找不到價格的請求先標為未知，待對應價格（手動價格或價格目錄同步）出現後自動補算一次；已有價格快照的請求永不重算，因此調價不會改動既有金額。啟動時會把上次中斷的待定請求結算為未知，並補算上述缺價紀錄；報表的 `unpriced` 會列出仍缺單價的模型與筆數。全程未回報 token 的請求（例如以秒計價的語音轉錄）永遠維持未知，不會以 0 計算；已清理的歷史紀錄無法恢復。成本帳本與月彙總不受使用紀錄保留政策刪除，以維持冪等與月報表。

沒有手動單價時，系統會定期同步 [models.dev](https://models.dev/) 的 [`api.json`](https://models.dev/api.json?type=all)，以正規化模型名稱建立自動價格目錄。目錄採用 models.dev 的 `cost` 欄位（美元／每百萬 token）：`input`、`output` 分別對應輸入與輸出，`cache_read` 對應快取輸入；來源沒有批次價，因此批次欄位留空。同一模型若由多個供應商列出，優先採用第一方供應商（OpenAI、Anthropic、Google 等），其次才是雲平台與轉售／閘道；沒有 token 價格的模型（例如純影像模型）會略過。供應商以命名空間前綴標示模型時（例如 `google/gemini-3.5-transcribe`），會以最後一段模型名稱建立鍵值，因此 `gemini-3.5-transcribe` 也能匹配。

查價順序是：完全符合的 `service_id`＋`model` 手動單價優先，其次才是目錄中的同名模型；供應商 ID 把思考強度寫成後綴時（例如 `gemini-3.8-flash-high` 對應目錄的 `Gemini 3.8 Flash (High)`），會先找完全相同的鍵，找不到才回退到基礎模型（`Gemini 3.8 Flash`）。升級前已安裝、仍保留前綴鍵的舊目錄也會回退比對，啟動補算或下一次同步後即可套用。預設每 24 小時檢查一次，使用 ETag／Last-Modified 條件請求，來源未變更時不重建目錄；同步失敗會保留上一份可用目錄並在後台顯示錯誤，格式不符、沒有可用價格或筆數異常的 JSON 不會覆蓋既有資料。可用 `VIDORA_PRICING_URL` 指向其他相容 JSON 來源，以 `VIDORA_PRICING_SYNC_HOURS` 調整間隔（0–168 小時，0 表示停用自動同步，仍可由管理員手動同步）。目錄目前採基礎級距價格，models.dev 的長內容分級（例如 >200k tokens）尚未套用到既有平面費率帳本。

預算可設全域或每位使用者的 UTC 月上限與警示百分比（預設 80%），只會產生 warning 等級告警，永遠不會阻擋推論；硬性限制仍只有「每月請求次數配額」。當月有未知或待定請求時，報表會標示覆蓋不完整（`coverage_incomplete`），預算判斷可能偏低。價格與預算只有管理員能修改，非管理員回應會移除原始預算設定，檢視者的 owner 電子郵件會遮罩。

服務品質報表使用保留的 `ai_usage`：UTC 日期 `start` 含、`end` 不含，預設最近 30 天、最多 93 天，允許未來日期。成功率為成功數 ÷ 已完成嘗試數（0–1 的小數），只計 `success`／`error`；延遲只用有效的非負整數毫秒，P95 採 nearest-rank。超過 100,000 筆時只取最新樣本並標示 `sampled`，最多呈現 500 個服務／模型／類型群組；已刪除或超過保留期限的紀錄不在報表內。

## 播放字幕與原生全螢幕

主播放器與分享播放器均由同一個自託管引擎 `static/captions.js`／`static/captions.css` 產生 25 個結構定義控制項、選取字幕／核准換行、套用樣式及管理字幕軌。ASS 在一般畫面與容器全螢幕使用 DOM 樣式層；瀏覽器／iOS 的**原生影片全螢幕**無法包含影片外的 DOM，因此會顯示事先載入的原生 WebVTT 備援，退出後恢復 ASS 樣式層。無／中文／雙語、獨立譯文時間碼及缺譯提示均沿用相同選取邏輯，不會自動加入說話者前綴。進出全螢幕不會重新載入影片或變動播放時間、暫停狀態、倍速與音量。原生備援以可讀為準，ASS 旋轉、縮放、文字內字級及部分樣式受平台限制，**不保證逐像素一致**。

長字幕依**實際影像範圍**排版，而非整個含黑邊的播放器外框；無空白的長字串也能換行。雙語、核准換行、ASS 字級與變形會受可用寬高約束，過長內容會分頁呈現而不是直接裁掉。影片中繼資料、視窗大小、字型載入或全螢幕狀態改變時會重新計算，不修改儲存的字幕文字或輸出檔內容。窄畫面、直式影片、原生 WebVTT 與 ASS 原生全螢幕備援均有瀏覽器版面回歸檢查。

### 共用字幕引擎介面

載入 `<link rel="stylesheet" href="/static/captions.css" data-vidora-captions>`，並在主程式之前載入 `/static/captions.js`。引擎不讀取擁有者全域狀態、不發出網路請求，也不自行儲存設定；其他頁面整合時必須僅傳入已授權的字幕資料與設定。

```js
const captions = VidoraCaptions.create({
  player, overlay, source, translation, track, panel, container,
  schema: () => captionStyleSchema, controlPrefix: "viewerCaption_",
  data: () => ({ id, revision, duration_ms, settings, segments, translation_cues, layout, enabled }),
  onStyleInput: (values, event) => saveViewerOverrides(values),
  onPresentationChange: ({ note, nativeFullscreen }) => showCaptionNotice(note),
});
captions.renderControls();
captions.apply();
```

`player`／`overlay`／`source`／`translation` 必填；`track` 是 `<track kind="subtitles">`，`panel` 是控制項容器，兩者可省略。`schema` 與 `data` 可為物件或提供函式；結構定義必須來自伺服器的 `caption_style`（主頁）或 `view.captions.schema`（分享頁），兩者均由 `captions.style_schema()` 提供。`layout` 接受既有 store／API 版面配置封裝；`mode` 可選擇明確覆寫 `original`／`translated`／`bilingual`／`none`，`enabled: false` 會關閉字幕。`settings` 是擁有者預設值合併觀看者本地覆寫的結果。另可傳入 `document`、`styleSheet` 與 `groupLabels`。

- 控制與樣式：`schema()`、`style(settings?)`、`defaults()`、`renderControls()`、`syncControls(settings?)`、`readControls()`；輸入回呼不會改寫資料，宿主更新資料後呼叫 `apply()` 即可同步控制項與播放預覽。
- 播放與清理：`apply()`、`render()`、`presentation()`、`setData(objectOrProvider)`、`invalidate()`、`clear()`、`destroy()`。替換字幕／譯文陣列或版面配置物件、或推進 `revision`，會重建本地 VTT；原地修改內容後須呼叫 `invalidate()`。尺寸變更只重算呈現，不重載影片或 VTT。`destroy()` 會移除監聽器、觀察器、CSSOM 規則及 Blob URL。
- 擷取與共用選取：`snapshot(milliseconds?)` 回傳 `mode`、`sourceLines`／`translatedLines`、`sourceApproved`／`translatedApproved`、`segment`／`translationCue` 及兩種時間碼；`nativePayload()` 回傳 WebVTT，`syncNativeTrack(data?, style?)` 同步原生軌，`pages(text, element)` 提供長段落分頁。
- 純函式：`VidoraCaptions.styleSchema`、`normaliseValues`、`normaliseStyle`、`captionMode`、`playbackMode`、`canonicalLanguage`、`layoutLanguage`、`layoutItems`、`layoutCueFor`、`layoutLines`、`selectCaption(data, milliseconds)`、`nativePayload(data, style)`，以及 `SOURCE_FONT_SCALE`／`MISSING_TRANSLATION` 常數。`playbackMode(settings, layout)` 將既有設定解析為播放介面的 `none`／`translated`／`bilingual`，舊 `original` 會轉為 `bilingual`；底層引擎仍支援明確的 `mode: "original"`。

共用引擎不建立行內 `<style>`，而是修改上述同源樣式表的受控 CSSOM 規則及個別樣式屬性，無須 `unsafe-inline`、`unsafe-eval` 或外部資產。分享頁已載入同一組靜態資產，CSP 僅將 `media-src 'self'` 改為 `media-src 'self' blob:`，供本地 WebVTT 使用；`script-src`／`style-src`／`img-src`／`connect-src` 仍只有 `'self'`，不允許其他 Blob／data／第三方來源。

分享頁在既有單片 `open` 或已授權資料夾影片回應的 `view.captions` 接收最小契約，不呼叫私人 owner API：

- 開放字幕：`{enabled, id, revision, preference_scope: {share_id, video_id}, schema, duration_ms, settings, segments, translation_cues, layout}`。`schema` 來自 `captions.style_schema()`；`settings` 僅含 25 個樣式欄位、`caption_format`、`caption_mode`、`caption_language_override`。
- `segments` 僅含 `id`／`ordinal`／`start_ms`／`end_ms`／`source_text`／`translated_text`；獨立 `translation_cues` 僅含 `id`／`ordinal`／`start_ms`／`end_ms`／`text`。
- `layout` 為 `null` 或 `{language_mode?, layouts: [{cue_id, ordinal, source?: {raw_lines}, translated?: {raw_lines}}]}`，僅傳目前字幕修訂的有效核准排版。無關的影片設定、詞庫、聊天室、編輯備註、說話者／逐字時間與來源對應、帳號及排版歷史／保護中繼資料不會公開。
- 未開放字幕：僅 `{enabled: false}`，既有 `caption_tracks` 為空，字幕端點回應 `403`。既有獲准 VTT 路徑仍可用；首次資料夾清單不含字幕內容，選取且獲准的單片才取得上述契約。所有讀取沿用 owner／選取／來源版本及即時 grant 檢查，回應文字前再次驗權。

## 逐字稿 JSON 格式

時間可使用秒（`start` / `end`）或毫秒（`start_ms` / `end_ms`）。文字欄位可為 `source_text` 與 `translated_text`，或 `text` 與 `translation`。選用的 `speaker` 會保留說話者識別資料（最多 40 個字元）供 JSON 往返使用，但不會在畫面或 VTT／SRT／ASS 字幕中自動加入前綴；原文或譯文本身的 `A:`、`B:` 文字仍會保留。

```json
{
  "segments": [
    {
      "start_ms": 1200,
      "end_ms": 4300,
      "source_text": "A transcript line.",
      "translated_text": "一段逐字稿。",
      "speaker": "A"
    }
  ]
}
```

## v1 / v2 界線

**v1：** 僅逐字稿檢索。應用程式不會擷取影格、呼叫視覺模型，或索引視覺描述。

**v2：** 關鍵影格偵測、視覺分析、視覺描述與視覺檢索可加入現有的逐字稿時間軸。
