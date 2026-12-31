# 部署、升級與資料管理

[回到 Vidora](../README.md) · [設定登入](#登入驗證與-https-部署) · [變數](#環境變數) · [更新](#手動更新-docker-compose) · [舊資料搬遷](migration/postgresql.md)

首次部署請先完成 [README 的必要設定](../README.md#登入驗證與-https-部署)。官方 Compose 啟動 Vidora 和準備資料目錄的服務，PostgreSQL 與 HTTPS 代理由部署方提供。下列命令均從專案根目錄執行。

## 以 Docker 執行

首次部署請從 `.env.example` 建立 `.env`，設定資料庫、HTTPS 代理與登入。預設執行 `docker compose up -d`、`./deploy.sh` 或 `./deploy.ps1` 都會啟動 Vidora，並套用部署目錄下的 Compose 覆寫設定。官方範本會先準備部署目錄下的空 `./data`。若目錄已存放資料，會保留原目錄權限。部署後請從設定好的 HTTPS 網址存取。

使用官方範本的自訂主機資料路徑時，在 `.env` 設定 `VIDORA_HOST_DATA_DIR`。主站和 `prepare-data` 會共用這個路徑。若透過 Compose 覆寫掛載類型，例如改用具名磁碟區，請讓兩個服務掛載同一個資料來源到 `/data`。自訂容器名稱請透過 `VIDORA_CONTAINER_NAME` 設定。

### 本機建置

要從原始碼在本機建置並執行 Vidora，請準備 PostgreSQL 資料庫，並用具名磁碟區保存影片等本機資料。

```sh
docker build -t vidora:latest .
# .env 必須設定 VIDORA_DATABASE_URL、VIDORA_PUBLIC_ORIGIN 及精確的 VIDORA_TRUSTED_PROXIES
# HTTPS 代理需先設定完成；詳見登入驗證與 HTTPS 部署說明
# 容器路徑需覆寫 .env.example 的本機預設值
docker run --name vidora --add-host host.docker.internal:host-gateway --env-file .env -e VIDORA_HOST=0.0.0.0 -e VIDORA_DATA_DIR=/data \
  -p 127.0.0.1:8000:8000 -v vidora-data:/data vidora:latest
```

請透過 `VIDORA_PUBLIC_ORIGIN=https://你的主機` 的 HTTPS 代理網址存取，不要改成公開的 `-p 8000:8000`。容器內監聽 `0.0.0.0`，即使主機只發佈至回送位址，仍必須設定 `VIDORA_PUBLIC_ORIGIN` 與精確的 `VIDORA_TRUSTED_PROXIES`（應用程式實際看到的代理 peer IP／CIDR；若 peer 直接是 Cloudflare 邊緣，則改設 `VIDORA_TRUST_CLOUDFLARE_IPS=1`，見「選用：信任 Cloudflare 邊緣網段與 JA4」）；代理保留公開 Host 並覆寫 `X-Forwarded-Proto=https`，沒有不安全 LAN 例外。代理的讀取逾時（如 nginx 的 `proxy_read_timeout`）請設為至少 300 秒：Ask AI 與測試轉錄等單一請求最長等待 300 秒，被代理切斷會在介面顯示 HTTP 502／504。Google OAuth 不要求 Turnstile；未設定 Turnstile 時不啟用，若選擇啟用則需完整 site／secret key，也可用 `VIDORA_TURNSTILE_ENABLED=0` 在公開模式明確停用人機驗證。Docker healthcheck 直接請求容器內的 `http://127.0.0.1:8000/healthz`，不透過代理、也不代表登入／資料庫／AI 已就緒。`--env-file` 會提供上述設定與 PostgreSQL 連線網址；`.env` 不可放進資料磁碟區或備份。映像檔內含 FFmpeg、yt-dlp、QuickJS-NG 與靜態連結的 SQLCipher，支援兩種 Linux 架構。

### 容器日誌

Vidora 把伺服器日誌（含請求記錄、啟動與關閉訊息）寫到容器的 **stdout**，背景工作的進度、警告與失敗也會以對應等級（info／warn／error）鏡像到同一處。因此在 Synology Container Manager 的容器「日誌」頁籤、`docker logs vidora` 或任何收集容器 stdout 的日誌系統上，都看得到錯誤與工作輸出，不必再進網頁工作中心查。日誌內容包含：

- 啟動、關閉與部署訊號（draining／active）等生命週期訊息。
- 每個 HTTP 請求的路徑與狀態（路徑已遮蔽分享權杖）。
- 背景工作的進度訊息、警告與失敗原因（含取消與執行權轉移）。
- 外部工具（ffmpeg、yt-dlp）**失敗時**的輸出結尾片段（約 500 字元）；成功時不記錄工具輸出。

所有字串都經全域遮蔽（`store.Redact`）：憑證、Cookie 與簽署網址不會出現在日誌（含標準 log 的 panic／信號處理路徑）。外部工具的輸出結尾只進伺服器日誌，不進使用者可見的錯誤訊息或工作日誌。管理員專用的診斷細節（`錯誤詳細資料`、診斷事件）仍只在工作中心的下載報告，不寫入容器日誌。

疑難排解：Container Manager 的「日誌」頁籤顯示的是容器 stdout；若頁籤空白，請確認（1）選取的是 `vidora` 容器；（2）容器正在執行且已過啟動期；（3）重新整理頁籤——它不會即時滾動；（4）Docker 的 logging driver 不是 `none`（`docker inspect --format '{{.HostConfig.LogConfig.Type}}' vidora` 應顯示 `json-file` 或 `local`；Compose 若設了 `logging: driver: none` 會吃掉所有容器輸出）。以 SSH 執行 `docker logs --tail 100 vidora` 可看到同一份輸出；`docker logs` 合併 stdout 與 stderr，是最終的確認方式。

### 建置環境與媒體工具

Dockerfile 固定 Node 26、Go 及 Debian Bookworm slim 的多架構索引 digest。Go 階段透過 CGO 靜態連結 SQLCipher。建置時用一次性測試金鑰檢查 FTS5、JSON1、WAL 與明碼拒絕，自檢工具透過建置掛載執行。容器以非 root 使用者 `vidora` 執行，持久資料存於 `/data`。

影片處理使用 Debian 的 FFmpeg 與 FFprobe，保留軟體編解碼器和 Debian 套件資訊。桌面 Mesa DRI 驅動及其 LLVM／Z3 檔案於安裝時排除。Docker 內的 yt-dlp 使用 QuickJS-NG 執行內建 EJS，宿主程式只提供腳本輸入與 `console.log`。QuickJS-NG 原始碼固定 Git commit 與 SHA-256，更新時需同步修改 Dockerfile，並重跑兩種架構的 EJS 與媒體測試。

yt-dlp 與其執行期套件由 `docker/requirements.txt` 固定版本及 SHA-256。更新 `docker/requirements.in` 後，可從 repo 根目錄重新產生鎖檔。AMD64 和 ARM64 的 CI 都會驗證可安裝的 wheel。

```sh
uv pip compile --python-version 3.11 --python-platform x86_64-manylinux_2_28 \
  --generate-hashes --only-binary :all: --no-strip-extras --upgrade \
  --output-file docker/requirements.txt docker/requirements.in
```

多架構建置：

```sh
docker buildx build --platform linux/amd64,linux/arm64 -t YOUR_DOCKERHUB_USERNAME/vidora:latest --push .
```

`container-security.yml` 使用 GitHub 代管的 AMD64 與 ARM64 runner，各自建置、執行容器測試並用 Trivy 掃描。發布流程在建立映像標籤之前，也會驗證兩種架構的發布 digest。

### 手動更新 Docker Compose

1. 備份資料，確認備份或還原工作已結束。沿用原部署目錄、Compose 專案名稱與資料掛載。既有 PostgreSQL 部署沿用 `.env` 的資料庫連線設定。若仍使用 SQLite／SQLCipher，先依 [PostgreSQL 搬遷指引](migration/postgresql.md#搬遷現有-sqlite) 搬移並驗證資料，將 `.env` 更新為 `VIDORA_DATABASE_DRIVER=postgres` 及新的 `VIDORA_DATABASE_URL`，再升級映像。
2. 若 HTTPS 入口依賴 Vidora 內建的 Cloudflare Tunnel，先將流量切換至獨立的反向代理或 Tunnel 連接器，驗證原公開網址可正常使用。新版映像不會啟動內建連接器。
3. 若舊部署有網頁更新器，先等更新結束，再使用原本的 Compose 檔、專案名稱及疊加參數，執行 `docker compose stop updater` 與 `docker compose rm updater`。即使更新器已停止，也要移除該容器。
4. 套用新版 `compose.yaml`，從 Compose 指令和覆寫設定移除舊 updater 服務及其疊加檔。沿用其他自訂服務及資料掛載，將 `.env` 的 `VIDORA_DOCKER_IMAGE` 設為要部署的版本標籤或 digest。
5. 拉取映像並啟動，接著確認公開網址與資料庫就緒。

   ```sh
   docker compose pull
   docker compose up -d
   ```

備份請由部署平台管理 PostgreSQL 與媒體資料。若舊部署有獨立的 Vidora Restic 工作程式，請先驗證替代備份，再停用舊排程。舊的 Restic 快照、Google Drive 上的檔案和本機封存保留在原處。升級後從 Vidora 刪除影片或資料夾時，舊的 Drive 副本須在 Google Drive 裡管理，原先等待的 Drive 刪除紀錄也不再執行。

### 更新期間的畫面與播放

這是 Docker image 更新時的單容器替換與短暫重連。主工作區、分享頁、觀看紀錄與後台會檢查不含私人資料的 `/api/app-version`；偵測新版或暫時斷線時顯示提示，不自動導頁或刷新。使用者可按 **繼續使用目前畫面**，或在服務恢復後自行 **重新整理頁面**。一閃而過的探測失敗（休眠喚醒、切回分頁、瞬間網路抖動）恢復後維持安靜；只有中斷持續可見時才顯示「服務已重新連線」確認，且該確認會在數秒後自動收起，不長時間殘留要求重新整理。HTML／版本資訊不沿用舊快取，靜態資源重新驗證，避免手動刷新仍載入過時檔案。

- 網路錯誤、逾時、`408`、`429` 及 `5xx` 視為暫時無法連線：保留畫面、播放位置與既有字幕，等待重連。若媒體連線中斷，同一來源會重新載入並恢復位置、速度及暫停狀態；一般授權失效、撤銷、到期或影片被移除仍立即停止，不以更新為由繞過驗權。
- 從更新提示主動刷新時，播放器狀態以一次性 `sessionStorage` 最多暫存十分鐘；頁面與來源只保存 SHA-256 指紋，不保存分享 token、密碼、cookie 或原始媒體網址。重新載入後需同一頁面、同一來源版本且重新取得授權才恢復；原片與其 MP4 播放副本視為同一來源，換片或來源已更換時不套用舊位置。這不建立匿名帳號觀看紀錄，也不改變分享計次規則。
- 瀏覽器禁止儲存或自動播放時，恢復可能受限，需要手動按播放；任意瀏覽器工具列刷新不保證同樣的狀態恢復。未提交的編輯、進行中的上傳／請求不保證保留，刷新前請先儲存；不自動重送可能已成功的寫入。舊頁面與新版 API 若不相容，仍可能需要使用者自行刷新。

`deploy.sh` 與 `deploy.ps1` 供首次安裝。腳本會先檢查既有容器和 Compose 專案，再下載映像並啟動 Vidora。既有部署請依上節在原專案更新。符合下節條件的單容器部署也可使用 `upgrade.sh`。

### 低停機手動升級（upgrade.sh）

若舊版使用內建 Tunnel 或網頁更新器，先依[手動更新 Docker Compose](#手動更新-docker-compose)完成 HTTPS 入口切換及舊更新器清理。若原容器仍使用 SQLite／SQLCipher，請先完成 [PostgreSQL 資料搬遷](migration/postgresql.md#搬遷現有-sqlite)，再用原部署工具以新的 PostgreSQL 環境變數重建容器。`upgrade.sh` 沿用原容器的環境變數。

[upgrade.sh](../upgrade.sh) 會等既有請求結束後切換容器。未指定映像時，腳本預設使用 `es94111/vidora:latest`，與 Compose 範本固定版本的行為不同。操作前請明確指定目標映像，並確認資料庫與媒體已備份。

```sh
: "${VIDORA_DOCKER_IMAGE:?請先指定已驗證的完整映像名稱和版本或摘要}"
VIDORA_DOCKER_IMAGE="$VIDORA_DOCKER_IMAGE" ./upgrade.sh
```

腳本僅支援標準部署形態：容器 `vidora`（可用 `VIDORA_CONTAINER_NAME` 覆寫）、僅發佈 `127.0.0.1:8000:8000`、`/data` 由單一可寫入的 bind mount 或 named volume 覆蓋、網路無固定 IP／自訂別名，且不得覆寫重建後會還原成映像預設值或引擎預設值的設定——命令、Entrypoint、使用者、工作目錄、Hostname、健康檢查、停止訊號、日誌驅動、資源限制（記憶體／CPU）、SecurityOpt、ulimit、DNS、GroupAdd、命名空間（IPC／PID／UTS／cgroup）等一律不接受自訂值。形態不符會在交接前完全拒絕並保留現況，請透過原本的部署工具手動更新。環境變數、資料掛載、重啟策略、停止寬限與標籤沿用執行中的容器（僅 `VIDORA_VERSION`／`VIDORA_BUILD_COMMIT` 由新映像帶入，`VIDORA_REVISION` 等部署端設定原樣保留），平台沿用原映像的架構。腳本不會建立資料備份：升級前請自行備份，並確認沒有備份／還原工作正在執行。新容器通過存活檢查後，腳本就會移除備份容器；自動還原失敗時會保留備份容器與資料卷，請管理者登入伺服器恢復服務，**不要刪除資料卷**。注意：自動還原僅適用新版尚未寫入資料庫 schema 的情況——含 schema 遷移的版本無法以舊映像自動還原（舊程式遇到較新的資料庫會保守拒啟），跨版本回滾需保留前版映像與升級前資料備份。升級完成後請重新載入頁面使用新版介面。

舊版映像若遇到較新的資料庫結構會拒絕啟動。需要回復時先保存現況，使用前版映像、相符的設定與升級前同批資料庫及媒體備份。詳見[備份及還原](migration/postgresql.md#備份及還原)。

## 登入驗證與 HTTPS 部署

預設僅允許 localhost／`127.0.0.1`／`::1` 的 HTTP 開發存取；未設定 OAuth 時保留本機免登入模式，但跨來源寫入一樣會拒絕。不得以 `0.0.0.0` 配合 HTTP 對外開放。瀏覽器傳輸使用標準 TLS 與瀏覽器憑證驗證，沒有自製加密、略過憑證驗證或信任任意 `X-Forwarded-*` 的模式。

### 管理員可設定的登入限流

完整管理員可在「管理後台 → 登入限流」設定全站政策；一般使用者、viewer、operator 不能讀寫此設定，也沒有個人停用開關。`GET /api/admin/login-rate-limit` 讀取、`PUT` 以完整 JSON `{ "attempts": 10, "window_seconds": 300, "cooldown_seconds": 600 }` 更新；僅接受真正整數，範圍分別為 1–100 次、60–3600 秒、30–86400 秒。政策存於 PostgreSQL 資料庫，migration 自動建立保守初始值 10 次／300 秒、冷卻 600 秒；重啟仍保留，更新對後續要求生效，並寫入管理稽核。既有冷卻不因調整而提前解除。

登入啟動（啟用 Turnstile 時包含 Siteverify）與 OAuth callback 各自使用獨立的固定時間窗 bucket；所有被接受的成功、失敗、缺碼／無效 state 嘗試均計數，不因成功重設。超過次數的要求先回應 `429`、整數秒 `Retry-After` 與 `Cache-Control: no-store`，不發出 Cloudflare／Google 驗證要求、不消耗 callback state；超限要求不延長冷卻。登入頁顯示倒數、阻止重複提交，callback 限流頁提供回登入頁的冷卻提示。格式／傳輸／來源檢查先行拒絕的請求不計數；已登入使用者的啟動導回首頁、本機免登入與 `/healthz` 不消耗額度。訪客分享 password／OTP 保留原本獨立限流。

預設 `VIDORA_TRUST_PROXY_CLIENT_IP=0`，限流僅用實際 TCP peer IP（IPv4／IPv6 正規化、IPv4-mapped IPv6 合併），不使用 XFF／X-Real-IP 決定 bucket，因此代理後所有訪客共享該代理額度，適合保持舊部署相容；登入活動與裝置資訊的 IP 則獨立解析，見下方說明。若需依訪客計數，必須先完成下方代理覆寫契約，再設定 `VIDORA_TRUST_PROXY_CLIENT_IP=1`：只支援已配置 canonical HTTPS origin 及可信 TCP proxy 的公開模式；啟用後每個代理請求必須有**恰好一個純 IP 的 `X-Forwarded-For`**，缺漏、重複標頭、逗號鏈、空值、port、IPv6 zone ID 或畸形值一律 403。`Forwarded` 仍禁止，`X-Real-IP` 不作來源依據；本機 HTTP 仍拒絕 forwarded 標頭。不要讓任意瀏覽器提供的 XFF 決定 bucket。啟用 `VIDORA_TRUST_CLOUDFLARE_IPS=1` 且 TCP peer 位於 Cloudflare 邊緣網段時，訪客 IP 改取**唯一且 canonical 的 `CF-Connecting-IP`**，僅在該標頭完全缺少時才回退為上述單一純 IP 的 `X-Forwarded-For`；`CF-Connecting-IP` 重複或畸形時選項 1 同樣回應 403，且不會改用 `X-Forwarded-For` 補救，詳見「選用：信任 Cloudflare 邊緣網段與 JA4」。此選項只接受 `0`／`1`，需重啟套用。

計數與冷卻由單程序 lock 原子保護，最多 8192 個來源／階段 bucket；容量滿時先清理失效項目，仍滿就拒絕新來源（不淘汰有效冷卻或計數）。重啟會清空計數／冷卻，但不清除政策。此限流計數**只在單一服務程序中生效**，不提供多副本共享限流；不能依賴 sticky session 實現全站額度。多副本／重啟間強制防濫用應在可信入口加獨立共享限流；這不是 DDoS 防護。政策被設得很嚴格可能使共用 IP 的管理員也暫時無法登入，請先評估 NAT／代理拓撲。

### 高耗能 API 限流

完整管理員可在「管理後台 → API 限流」調整四個政策：Ask AI 提問、影片上傳、網址匯入與管理端點。預設分別為 30 次／300 秒、10 次／600 秒、5 次／600 秒、240 次／60 秒，各自具有 60、120、120、30 秒冷卻；上傳與網址匯入另有同時進行上限 2 與 1。`GET /api/admin/api-rate-limits` 讀取、`PUT` 以完整 JSON 物件更新；每個政策都必須包含 `enabled`、`attempts`、`window_seconds`、`cooldown_seconds`、`concurrency`，僅接受真正整數且不支援並行的政策必須將 `concurrency` 設為 0。設定存於 PostgreSQL 資料庫（migration 28），更新寫入管理稽核並立即對後續要求生效。

被拒絕的要求回應 `429`、整數秒 `Retry-After` 與 `Cache-Control: no-store`；既有冷卻不因重複觸發而延長。計數以帳號為鍵，管理端點以管理員帳號或來源 IP 為鍵；上傳與匯入的並行名額在要求完成或失敗後釋放。分塊上傳只在建立工作階段時計一次並立即釋放並行名額，後續區塊不計次數，改由每位使用者最多 2 個進行中工作階段與全站 64 個的上限控制。計數與冷卻只存在單一服務程序的記憶體，重啟後歸零，**不支援多副本共享限流**；多副本部署仍需在可信入口加上共享節流。此機制不是 DDoS 防護，也無法阻止刻意輪替大量帳號。

每次拒絕（同一鍵最多每 5 秒一筆）會寫入 `api_rate_limit_events`，保留 30 日並由定期維護清除；後台顯示最近 24 小時拒絕次數。通知中心可在 15 分鐘內拒絕次數達門檻時發出 `rate_limit` 告警，門檻與開關位於「通知設定」。

登出會立即在伺服器上撤銷工作階段：即使 Cookie 被複製也會失效，而 **登出所有裝置** 會使該帳號在該時刻之前簽發的所有工作階段失效。紀錄會在工作階段原本就會到期的時間過後清理，且只儲存 Cookie 的 SHA-256 指紋，絕不儲存權杖本身。媒體回應會標記 `Cache-Control: private`，因此共用快取無法保留另一個帳號的影片。

若要要求受限制的 Google 登入，請設定 `VIDORA_GOOGLE_CLIENT_ID`、`VIDORA_GOOGLE_CLIENT_SECRET`、`VIDORA_GOOGLE_REDIRECT_URI`、`VIDORA_SESSION_SECRET`（至少 32 個字元），並在 `VIDORA_AUTH_ALLOWED_EMAILS` 或 `VIDORA_ADMIN_EMAILS` 中設定至少一個地址（以逗號分隔）。使用 `openssl rand -hex 32` 產生工作階段密鑰。選用的 `VIDORA_SHARE_LINK_SECRET`（設定時同樣至少 32 個字元）把分享連結、觀看者 Cookie 與觀看者記憶金鑰的簽章從工作階段密鑰中拆開，一處外流不再能偽造另一處；未設定時沿用 `VIDORA_SESSION_SECRET`，既有分享連結持續有效。在 Google OAuth 用戶端中註冊重新導向 URI。Turnstile 為獨立選用功能，不設定其欄位即可只使用 Google OAuth；若有設定 Turnstile 金鑰而要停用，可明確設為 `VIDORA_TURNSTILE_ENABLED=0`。公開部署仍必須使用 HTTPS callback、`VIDORA_PUBLIC_ORIGIN` 與 `VIDORA_TRUSTED_PROXIES`（或在 peer 直接是 Cloudflare 邊緣時改用 `VIDORA_TRUST_CLOUDFLARE_IPS=1`），代理保留 canonical Host 並覆寫協定標頭，完整設定見上方「登入驗證與 HTTPS 部署」。啟動時會拒絕不完整的 OAuth、已啟用但不完整的 Turnstile，或不符要求的公開傳輸設定。OAuth 設定為空時，Vidora 在本機使用時不驗證身分。Go 伺服器只讀環境變數，不會載入 `.env`，在本機執行時請先 `set -a; . ./.env; set +a`；Docker 透過 `--env-file` 讀取同一個檔案。官網首頁 `/` 一律公開。啟用 OAuth 後，沒有有效工作階段就開啟 `/workspace` 會重新導向至 `/login`；登入成功後前往工作區，訪客則前往個人觀看紀錄（`/history`）。登入後側邊欄會顯示帳號的顯示名稱（在管理頁面設定）與電子郵件地址。

當所有 OAuth 欄位、工作階段密鑰與兩個電子郵件允許清單都為空時，Vidora 沒有使用者驗證。部分設定的驗證會使啟動失敗，而不是退回本機模式。免登入模式僅限 loopback HTTP 開發；所有對外部署都必須啟用 OAuth 與可信 HTTPS 代理，Turnstile 則為選用；不能僅以私人 LAN 或代理驗證取代必要的 OAuth／HTTPS 條件。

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

啟用 Turnstile 時，瀏覽器先讀取 `/api/auth/config`。會員與 App 登入使用 `action`（`login`），分享訪客使用 `share_action`（`share_login`）。兩個入口都必須由同源網頁提交，代理須保留瀏覽器的 `Origin`。更新時請一併發布前端和後端，並重新整理已開啟的分享登入頁。

後端先保留一次性驗證結果的指紋，再以 HTTPS 呼叫 [Siteverify](https://developers.cloudflare.com/turnstile/get-started/server-side-validation/)。只接受 HTTP 200、完整且不超過 64 KiB 的 JSON、成功狀態、相符的主機名稱與動作，以及 300 秒內的驗證時間。遇到重新導向、網路錯誤或驗證失敗時，請重新完成人機驗證。OAuth 回呼仍須核對瀏覽器的 state cookie，再執行 Google 身分與允許名單驗證。

OAuth state（10 分鐘）與已送出的人機驗證指紋（330 秒）保存在共用資料庫的 `auth_ephemeral` 表。重啟服務不會清除這些紀錄。登入限流計數仍由各服務程序分別維護。詳見[代理與驗證檢查步驟](cloudflare-tunnel.md)。

### 支援的對外路徑：同機可信 TLS 反向代理

以下以同機代理為例。請用實際的公開網址和 Vidora 收到的代理來源位址設定，並在放行流量前驗證登入。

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

## 上傳、背景工作與媒體儲存

上傳與網址匯入不限制影片時長，預設檔案大小上限為 2 GB。只有在部署有足夠儲存與處理容量時，才調整 `VIDORA_MAX_UPLOAD_BYTES`；讀取影片時長仍需要 `ffprobe`。舊版的 `VIDORA_MAX_DURATION_SECONDS` 設定不再生效。

瀏覽器上傳採用分塊續傳，因此不需要提高 Cloudflare 方案的 100 MB 單一請求上限，也不受快取規則影響（POST／PUT 本來就不會快取）。前端以 `POST /api/videos/{id}/uploads` 建立工作階段，再以 `PUT /api/videos/{id}/uploads/{upload_id}?offset=N` 逐塊送出，最後 `POST …/complete`；每個區塊預設 4 MiB，低於 Free／Pro 的 100 MB 限制，也比較不會撞上代理約 100 秒的請求逾時。區塊大小可用 `VIDORA_UPLOAD_CHUNK_BYTES` 調整（1 MiB–64 MiB）；若使用者上行頻寬很低，調小區塊比調大更能避免逾時。傳輸中斷時前端會查詢工作階段目前位移並從該處續傳，伺服器也會回報 `409` 與實際 `offset` 來校正。舊的單一 `PUT /api/videos/{id}/media` 仍保留相容，但經過 Cloudflare 代理時仍受 100 MB 限制。

上傳工作階段只存在單一服務程序的記憶體中，預設 24 小時未使用即失效（`VIDORA_UPLOAD_SESSION_TTL_SECONDS`），維護執行緒每分鐘清除過期工作階段與暫存檔，程序啟動時也會刪除前次執行留下的 `vidora-upload-*` 暫存檔；重啟後用戶端必須重新開始。為避免長時間佔用磁碟，每位使用者最多同時保有 2 個工作階段、全站最多 64 個，宣告總量上限 16 GiB，且建立時保留至少 256 MiB 磁碟空間；工作階段建立只計入一次上傳限流，後續區塊不重複計次。若 Vidora 前方另有 Nginx，請把 `client_max_body_size` 設為至少一個區塊（預設 4 MiB）；Caddy 預設沒有請求主體上限。使用 S3 媒體儲存時，`complete` 會在下一個請求中把完整檔案上傳到 S3，超大檔可能超過 Cloudflare 約 100 秒的來源逾時；這種情況應改用本機儲存，或改採瀏覽器直傳 S3／R2 的預簽章網址方案。

只有在位址、每個重新導向跳轉與連線的對等端都解析到全域可路由位址時，才會接受網址匯入，因此無法透過 Vidora 觸及回送、私人、連結本機與中繼資料位址。若回報的檔案大小超過限制，會在下載開始前拒絕；下載期間傳輸大小超過限制則會中止。下載器會取得重新導向鏈中經驗證的最終位址；`yt-dlp` 自身的請求也走同一組守衛連線，包含它自行跟隨的重新導向、格式清單、HLS／DASH 資訊清單與片段網址，且只允許 HTTP、HTTPS 與 `data:`。每次連線後都會以實際對等端位址再檢查一次，因此重新綁定 DNS 的名稱也無法繞過。

長時間工作會在具上限的背景工作集區中執行（`VIDORA_JOB_CONCURRENCY`，預設 2）。工作者會以執行租約（`VIDORA_JOB_LEASE_SECONDS`，預設 120）認領工作，執行期間傳送心跳，並在每個完成的階段後儲存檢查點。程序停止或租約到期時，工作會回到佇列，從最後的檢查點接續，而不是從頭開始。背景回收掃描也會接手所有仍在佇列中的工作，因此建立或重試當下的交接若因程序重啟、部署角色切換（`candidate`／`draining` 不認領工作，收到 `SIGUSR2` 啟用後接手佇列）或由其他實例代收而遺失，任何可認領工作的程序都會在數秒內認領，工作不會永遠停在等待處理。使用 `POST /api/jobs/{id}/cancel` 停止工作：佇列中的工作會立即停止，執行中的工作會在下一個階段界線停止，且絕不寫回剩餘階段。`POST /api/jobs/{id}/retry` 會佇列新的嘗試，沿用原始輸入與已完成階段。`GET /api/jobs/{id}/logs` 會傳回已移除認證資訊、Cookie 與簽署網址的診斷日誌。工作失敗時，日誌還會包含獨立的 `錯誤詳細資料` 事件，內含例外類型、供應商原始回應（例如翻譯服務回傳的不相符字幕）與追蹤記錄的結尾，因此即使工作列只顯示簡短訊息，完整原因仍在下載的報告中。當翻譯服務回傳的字幕少於送出數量，或有片段的譯文是空白時，Vidora 會只針對缺少與空白的項目（以及回報缺漏時最後一個回傳、可能被截斷的項目）再要求最多 2 次，仍不完整時才以該報告讓工作失敗；原文本來就是空白的片段不會送給翻譯服務，也不會被當成空白譯文。

若要將影片存放在 S3，請設定 `VIDORA_S3_BUCKET` 與 `AWS_REGION`。認證會透過標準 AWS SDK 認證鏈載入。請保持儲存貯體為私人，並為你的部署設定其生命週期與存取政策。

## 環境變數

完整範例見 [.env.example](../.env.example)。下表列出常用設定。

| 變數 | 預設值 | 用途 |
| --- | --- | --- |
| `VIDORA_HOST` | `127.0.0.1` | HTTP 繫結位址 |
| `VIDORA_PORT` | `8000` | HTTP 連接埠 |
| `VIDORA_DATA_DIR` | Go 未設定，Compose 為 `/data` | 資料目錄（本機媒體與封存檔；主資料庫在 PostgreSQL） |
| `VIDORA_DATABASE_DRIVER` | 選填，預設 `postgres` | 僅 `postgres`（SQLite 後端已移除，設定 `sqlite` 會拒絕啟動） |
| `VIDORA_DATABASE_URL` | 必填（設定資料目錄時） | 私有 PostgreSQL 連線 URL，部署時使用驗證主機名稱的 TLS |
| `VIDORA_DATABASE_KEY` | 選填，無預設 | 64 個十六進位字元，主資料庫已不使用；僅供舊 SQLCipher 快照與 .vdb 封存工具，須分開安全保存 |
| `VIDORA_MAX_UPLOAD_BYTES` | `2147483648` | 最大上傳大小（2 GB） |
| `VIDORA_UPLOAD_CHUNK_BYTES` | `4194304` | 分塊上傳的區塊大小（4 MiB；範圍 1 MiB–64 MiB） |
| `VIDORA_UPLOAD_SESSION_TTL_SECONDS` | `86400` | 未完成上傳工作階段的保留時間（60 秒–7 天） |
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
| `VIDORA_TRANSCRIPTION_MODEL` | 供應商預設 | 語音轉文字模型（`whisper-1`，Gemini 使用 `gemini-3.5-transcribe`，Meta 使用 `muse-voice-transcribe-1.0`，MAI 使用 `MAI-Transcribe-2` 或 `MAI-Transcribe-2-Streaming`）；Gemini 名稱也會在代理伺服器後方選擇原生 API；Gemini 的 `-transcribe-live` 名稱則使用 Live API WebSocket 串流；含 `mai-transcribe` 的名稱走 MAI 格式——含 `streaming` 者用 Realtime API WebSocket 串流（估計時間），其餘（`MAI-Transcribe-2`、`MAI-Transcribe-2.5`）用 Fast Transcription 批次 API（真實詞級時間戳記與說話者分離） |
| `VIDORA_TRANSCRIPTION_CONCURRENCY` | `4` | 同一部影片可同時送出的語音片段數；長影片會平行轉錄，供應商限制併發時設為 `1` |
| `VIDORA_TRANSCRIPTION_CLIP_SECONDS` | `240` | 單次轉錄請求最多涵蓋的秒數（10–240），包含前後各約 5 秒的重疊；調低會增加請求次數與重疊的用量 |
| `SERPKITE_API_KEY` | 空 | SerpKite 搜尋 API 金鑰；也可在管理頁面「網路搜尋」加密儲存 |
| `EXA_API_KEY` | 空 | Exa 搜尋 API 金鑰；也可在管理頁面「網路搜尋」加密儲存 |
| `VIDORA_SEARCH_PROVIDER` | `serpkite` | 預設搜尋供應商：`serpkite` 或 `exa`；管理頁面儲存的選擇優先 |
| `VIDORA_S3_BUCKET` | 空 | 設為啟用 S3 媒體儲存 |
| `VIDORA_GOOGLE_CLIENT_ID` | 空 | 與其他 OAuth 值一起設定以要求 Google 登入 |
| `VIDORA_AUTH_ALLOWED_EMAILS` | 空 | 以逗號分隔的登入允許清單 |

## 舊資料離線處理

以下只適用於舊版 SQLite 檔案與封存。現行伺服器使用 PostgreSQL。先在隔離環境依[遷移指南](migration/postgresql.md)確認處理順序。

### 舊版 SQLCipher 資料庫加密

使用 SQLCipher 4（`github.com/mutecomm/go-sqlcipher/v4` 靜態連結的 libsqlcipher），而非只加密 API 金鑰欄位。完整資料庫頁面、rollback journal 與 WAL 的資料頁均加密；SHM 仍含鎖定／索引中繼資料，不含明碼列。SQLite 暫存資料強制放在記憶體（`temp_store=MEMORY`）；此功能不是整台主機的磁碟加密，請另行保護 swap、休眠、core dump、主機快照與程序記憶體。資料庫以 0600 建立，schema 升級前快照也維持 SQLCipher 加密。實體影片／字幕檔的日常儲存方式不變；檔案名稱、大小及一般應用程式紀錄不在資料庫加密保護範圍。

`VIDORA_DATABASE_KEY` 必須是 64 個十六進位字元（32 個隨機位元組），保存在資料目錄與備份以外的環境設定／機密管理工具，並另行安全備份。它與既有 AI 憑證用的 `VIDORA_KEY_ENCRYPTION_KEY` 是兩把不同金鑰，兩者都需保留。**遺失原始資料庫金鑰，就無法讀取資料庫或還原任何 .vdb 備份**；不要在重啟、升級或搬遷時重新產生。缺少／錯誤金鑰、明碼或既存空資料庫、損壞資料、SQLCipher 不可用都會拒絕存取，不會另建明碼資料庫或靜默清空資料。

驅動程式以 CGO 靜態連結上游 libsqlcipher，已驗證 macOS ARM64 與 Docker `linux/amd64`、`linux/arm64`，保留 FTS5、JSON、外鍵與 WAL 支援，不需自行安裝 Homebrew SQLCipher，執行階段也不需要額外的 `libsqlcipher`。`go run -tags 'sqlite_fts5 sqlite_json1' ./cmd/vidora-ciphercheck selfcheck` 只在新建臨時目錄用隨機測試金鑰驗證靜態函式庫、FTS／JSON／WAL、重開及標準 SQLite／錯誤金鑰拒絕，不讀取部署資料。Docker 每個目標架構建置時也會執行。

### 明碼資料的停機轉換

這是處理舊版明碼 SQLite 檔案的離線步驟。轉換完成後，依 [PostgreSQL 搬遷指引](migration/postgresql.md#搬遷現有-sqlite) 搬移資料，或用支援 SQLite 的舊版在隔離環境驗證。新版 Vidora 伺服器使用 PostgreSQL。先停止所有 Vidora 服務、背景工作、MCP 與外部寫入者，確認沒有其他程序使用資料庫。保留原始資料庫及相符的 `-wal`／`-shm`；不要在轉換前任意刪除 WAL。隔離所有舊明碼檔案與備份，設定並另存新的 `VIDORA_DATABASE_KEY`，再從載入該環境的終端機執行（目的檔必須不存在）：

```sh
# 實際資料檔名依部署而定；此命令只讀來源，輸出全新的加密檔
vidora-archive encrypt-storage database /path/data/vidora.sqlite3 /path/data/vidora.encrypted.sqlite3 --confirm ENCRYPT
# 舊版 ZIP 備份需獨立轉換；正常還原不接受明碼 ZIP
vidora-archive encrypt-storage archive /isolated/old-backup.zip /isolated/converted-backup.vdb --confirm ENCRYPT
```

（等價的原始碼執行方式：`go run -tags 'sqlite_fts5 sqlite_json1' ./cmd/vidora-archive …`。）

轉換會先檢查完整性，保留 schema 版本、FTS、索引、觸發器與已提交的 WAL 資料；輸出在同檔案系統的私有暫存目錄完成加密與驗證後，才以不可覆寫方式發佈。來源保持不變。ZIP 轉換會把封存內的資料庫成員解到 0700 的暫存目錄再以頁面等價方式匯出（不會產生明碼 TAR，也不會把整份備份展開到資料目錄）；資料庫成員上限 512 MiB。超過上限時請從原始資料庫以 `database` 命令轉換，然後建立新的備份。

確認轉換成功後，在服務仍停止時，將舊資料庫及其 WAL／SHM **一起移至受限制的隔離目錄**，再將加密輸出放到原資料庫路徑，保持服務帳號擁有權與 0600 權限；絕不能把舊 WAL／SHM 與新加密資料庫配對。以相同金鑰在隔離環境驗證 SQLite 資料與 .vdb 備份的離線還原。舊的 schema migration SQLite 快照也要逐一使用 `database` 命令轉換。

**來源資料庫、舊 WAL、原始 ZIP、舊快照仍是明碼**。轉換不會刪除它們以免資料遺失；完成並驗證切換及還原演練後，由操作員依保留政策移除／隔離，包含既有主機備份與同步副本。軟體無法保證安全抹除 SSD、檔案系統歷史區塊、快照或遠端備份；需要主機磁碟加密與相應的媒體處置政策。新加密輸出不會回溯保護歷史明碼。

### 舊版 SQLite 封存還原

目前部署請依 [PostgreSQL 備份與還原](migration/postgresql.md#備份及還原) 分別保護資料庫與媒體。舊 `.vdb` 可用原始 `VIDORA_DATABASE_KEY` 在隔離的 SQLite 資料目錄離線還原，再依 [PostgreSQL 搬遷指引](migration/postgresql.md#搬遷現有-sqlite) 匯入並驗證。

在服務停止後，先於環境載入原始金鑰，並把下列範例路徑改成現有封存檔與隔離的 SQLite 目錄。

```sh
vidora-archive verify /path/to/backup.vdb
VIDORA_DATABASE_DRIVER=sqlite VIDORA_DATA_DIR=/path/to/isolated-sqlite \
  vidora-archive restore /path/to/backup.vdb --confirm RESTORE --acknowledge-separate-secrets
```

使用原始的資料庫金鑰讀取加密封存，並另外保存 AI 憑證與工作階段金鑰。S3 上的媒體物件需獨立還原。若舊離線還原中斷，使用同一把金鑰與同一隔離目錄執行：

```sh
VIDORA_DATABASE_DRIVER=sqlite VIDORA_DATA_DIR=/path/to/isolated-sqlite \
  vidora-archive recover
```
