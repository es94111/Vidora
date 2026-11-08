# Vidora 藍綠部署操作手冊（Runbook）

適用：`compose.bluegreen.yaml` 藍綠部署（HAProxy edge＋雙色）與 `vidora-deploy` 部署控制器。計畫背景見 `零中斷自動更新計畫書.md`；開發與驗收對照見 `零中斷更新開發步驟.md`。單容器部署不適用本手冊，請沿用 README「從網頁更新 Docker Compose」。

## 0. 元件與命令一覽

| 元件 | 說明 |
| --- | --- |
| `edge` | HAProxy：NAS 反向代理唯一上游（回送埠 8000），runtime socket 在共享 volume `vidora-haproxy-state` |
| `vidora-blue` / `vidora-green` | 應用雙色；探測埠 8001／8002（僅回送）；共用資料掛載與 `.env`；不碰 Docker socket，面板更新以請求檔交接給看護，見 §7 |
| `deploy-recover` | 每 10 秒執行 `vidora-deploy recover` 與 `vidora-deploy run-pending` 的看護：edge／NAS 重啟後重建 100/0 與角色交還，並接手執行面板排入的更新請求 |
| `vidora-deploy` | 部署控制器（映像內建）：`status`／`recover`／`resume`／`update <image>`／`check <image>`／`adopt <colour>`／`run-pending`／`auto …` |
| `scripts/zero-downtime-update.sh` | 操作者入口（薄殼）：在帶齊 docker.sock 與共享 volume 的一次性容器裡執行 `vidora-deploy` |
| `scripts/update-observer.sh` | 更新期間外部探測（計畫 T2） |
| `scripts/bluegreen-onboard.sh` | 單容器 → 藍綠的首次導入助手 |
| `scripts/scheduled-update.sh` | 無人值守排程腳本（DSM 任務計畫呼叫） |

狀態檔案位於 volume `vidora-deploy-state`（掛載 `/state`）：`deploy-journal.json`（交易紀錄）、`deploy.lock`（單一交易鎖）、`auto-update.enabled`（排程開關）。

常用命令（在 NAS 的 SSH）：

```sh
./scripts/zero-downtime-update.sh status          # 現役／交易／分類與建議
./scripts/zero-downtime-update.sh update <映像>   # 完整零中斷更新（固定 tag 或 digest）
./scripts/zero-downtime-update.sh recover         # 確定性恢復（冪等）：權重＋角色
./scripts/zero-downtime-update.sh resume          # 續行被中斷的交易
./scripts/zero-downtime-update.sh check <映像>    # 相容性閘門（不碰資料）
```

## 1. 首次導入（單容器 → 藍綠）

前置（計畫 Phase 0）：確認 DSM／Container Manager／Compose 版本、CPU 架構、RAM 與磁碟餘裕、原容器與資料實際掛載／網路；完成一致性備份並**演練還原**；訂出維護窗口與回報管道。

```sh
./scripts/bluegreen-onboard.sh --dry-run   # 只讀盤點：容器、掛載、環境變數名稱（不列值）、埠
./scripts/bluegreen-onboard.sh             # 依指示執行導入（含明確確認）
```

要點：

- 導入窗口是**一次性維護窗口**（估 5–10 秒的入口交接＋schema 升級時間），不套用日常更新的無感承諾；首次部署含 schema v48／v49 升級。
- NAS 反向代理規則保持指向 `127.0.0.1:8000`；edge 接手後日常更新不再動 NAS 設定。
- `VIDORA_TRUSTED_PROXIES` 需涵蓋 compose 網路（app 把 edge 視為可信代理）。
- 失敗回退：依腳本輸出的指引恢復原入口；涉及資料復原時另依第 5 節。

## 2. 日常更新（近零中斷）

```sh
./scripts/zero-downtime-update.sh status            # 先確認狀態一致
./scripts/update-observer.sh https://你的網域 &     # 可選：外部探測（T2 紀錄）
./scripts/zero-downtime-update.sh update es94111/vidora:vX.Y.Z
```

流程保證（依計畫 §4.2）：候選驗證（`/readyz`＋建置身分）通過才切換流量 → 切換瞬間完成工作角色交還 → 觀察期失敗**自動回切**（兩色保留、切換後寫入保留）→ 舊色連線歸零才優雅停止；排空未完成則 `deferred` **保留舊色執行中**，不強制停止。

注意：

- 僅限**經驗證相容**的版本（schema 不變）；不相容時 `check`／`update` 會拒絕，走第 5 節維護流程。
- 更新期間不需重新整理使用者畫面；上傳、登入、Ask AI、播放不中斷。
- 管理後台「Vidora 零中斷更新」面板執行同一流程（單一交易鎖，併發觸發會被拒）：面板把請求寫入 `deploy-state`，由 `deploy-recover` 看護接手執行（見第 7 節）。

## 3. 狀態、排空與延後

- `status` 的分類含三源比對（journal／Docker／edge runtime）與建議動作；`Safe=false` 時任何破壞性動作都會被拒。
- 交易紀錄**內容**無法解析（撕裂）時：`recover` 會把損壞檔案封存為 `deploy-journal.json.corrupt-…`（內容保留供人工確認）並依 Docker／edge 現況重建；現況不明時仍拒絕破壞動作。狀態檔一律以 0644（`deploy-journal.json`／`auto-update.enabled`）與 0666（`deploy.lock`）寫入；舊版遺留的 0600 私有模式會在讀取時自動修復回 0644（內容與交易不變，有效紀錄絕不因模式問題被封存），root 看護與 `vidora` 使用者都可讀寫。
- **deferred（退役延後）**：流量已在新版；舊色保留排空。處理：等待長工作／上傳完成或人工結束後停止舊色容器，之後 `recover` 會解除擋新交易。期間不應開新交易。
- 長工作由租約與檢查點自動接續；逾時不中斷使用者為先，退役可延後多次。

## 4. 回切與中斷恢復

| 情境 | 動作 |
| --- | --- |
| 觀察期失敗 | 自動回切（< 1 秒）；journal=`rolled_back` |
| 切換後才發現問題、舊色仍活 | `recover` 判定後 `resume` 或直接 `update <舊 digest>`（完整閘門） |
| 舊色已停 | `./scripts/zero-downtime-update.sh update <舊 digest>`（`rollback-last` 的語意；舊版需與目前資料相容，見第 5 節） |
| 更新程序崩潰 | `status` 判定 → `recover`（冪等）→ 必要時 `resume` 續行到終態 |
| edge／NAS 重啟 | `deploy-recover` 看護自動重建 100/0 與角色；手動等效：`recover` |

**回切不會還原資料庫**：切換後已接受的寫入一律保留，舊版必須能處理。還原舊備份屬災難復原（可能丟失備份後資料），需停寫並由管理員決策，絕不自動執行。

## 5. 不相容版本與災難復原邊界

- schema 升級、資料還原、金鑰輪替、edge／Docker／DSM 更新不在零中斷範圍；各走維護流程（備份 → 停寫 → 操作 → 驗證）。
- `check <image>` 依 `compat.json` 嚴格比對 schema 範圍／api_contract／checkpoint；缺 manifest 一律拒。
- NAS 斷電、硬體／儲存故障不保證不中斷（單 NAS 非高可用）；依備份復原流程處理。

## 6. 排程自動更新（無人值守）

前置：第 2 節流程已實戰驗收兩次以上；管理員明確啟用：

```sh
./scripts/zero-downtime-update.sh auto enable     # 寫入 auto-update.enabled（管理後台亦可切換）
./scripts/zero-downtime-update.sh auto status
```

DSM「任務計畫」建立每日排程，命令指向 `scripts/scheduled-update.sh`。腳本行為：未啟用即退出 → 維護窗口外退出 → 從 Docker Hub 標籤 API 取得允許版本集中 `last_updated` 最新的標籤（`VIDORA_UPDATE_ALLOW` regexp 白名單）→ 已是最新則退出 → `update` + 通知（`VIDORA_DEPLOY_WEBHOOK`）→ 失敗退避（指數 marker，不重試同一 digest）。停用（`auto disable`）即回一鍵模式。

## 7. 後台更新面板的環境合約

- **「檢查最新版」**：與排程腳本同源——讀取 Docker Hub 映像標籤（檢查點 `https://hub.docker.com/r/es94111/vidora`；`VIDORA_UPDATE_REPOSITORY` 可改，預設 `es94111/vidora`），經 `VIDORA_UPDATE_ALLOW`（regexp，預設 `^v[0-9]+\.[0-9]+\.[0-9]+$`）篩選後取 `last_updated` 最新推送者，與執行中版本比對，回報「已是最新／有可用更新」；**通過檢查才會解鎖升級按鈕**。標籤 API 基底可用 `VIDORA_UPDATE_TAGS_API` 覆寫（預設 `https://hub.docker.com/v2`；供 Docker Hub 相容鏡像站或測試使用）。網頁容器需能對外連線該 API。
- `VIDORA_DEPLOY_TARGET_IMAGE`：選用的固定目標（tag 或 digest）。設定後即為「可用版本」與更新目的地（按鈕顯示「更新至目標版本」）；**未設定時面板自動取上述最新映像標籤**（按鈕顯示「更新至最新版」），排程腳本另依允許版本集選版。
- **面板更新的執行通道**：`compose.bluegreen.yaml` 已把面板更新的交接預設接好——面板把更新請求寫入 `deploy-state` 的 `deploy-request.json`，由 `deploy-recover` 看護以 `vidora-deploy run-pending` 接手執行（每 10 秒檢查一次；執行輸出留在 `docker logs vidora-deploy-recover`）。**兩色 app 容器不掛載 docker.sock、不以 root 執行**：app 被攻破也無法觸及主機 Docker。看護端會重新驗證請求映像——僅接受 `VIDORA_DEPLOY_TARGET_IMAGE` 固定目標，或 `VIDORA_UPDATE_REPOSITORY` 儲存庫中符合 `VIDORA_UPDATE_ALLOW` 的發行標籤——偽造的請求檔無法部署任意映像。執行結果（含失敗原因與失敗類別：Docker socket 連線、映像拉取被拒／中斷、引擎 HTTP 狀態）寫回同一文件並顯示於面板，失敗紀錄不會因重啟而消失。看護逾時未接手時面板會明確提示（常見原因：deploy-recover 仍執行未含 `run-pending` 的舊映像）。CLI（第 2 節）／排程（第 6 節）不受影響，皆與面板共用同一把交易鎖。
- `VIDORA_DEPLOY_OBSERVE_SECONDS`：觀察窗口（預設 60）；`VIDORA_DEPLOY_WEBHOOK`：通知。
- `VIDORA_BLUE_CONTAINER`／`VIDORA_GREEN_CONTAINER`／`VIDORA_EDGE_CONTAINER`：自訂容器名稱時同步設定（CLI 入口會把它們帶進控制器）。

## 8. updater 模式說明

`VIDORA_DEPLOY_MODE=single`：既有單容器＋網頁 updater 行為不變。`bluegreen`：舊式 updater 一律拒跑（`VIDORA_UPDATER_URL` 不再使用），所有更新走本手冊流程。兩套機制互斥，避免互相拆容器。
