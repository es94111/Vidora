// 由 frontend/src/admin-updates.ts 編譯產生 static/admin-updates.js；請勿手動編輯 static/admin-updates.js。
"use strict";
interface AdminUpdateStatus {
  mode?: string;
  txn_id?: string | null;
  from_colour?: string | null;
  to_colour?: string | null;
  target_configured?: boolean;
  target_source?: string | null;
  update_source?: string | null;
  auto_update?: boolean;
  phase: string;
  reachable: boolean;
  configured: boolean;
  can_update: boolean;
  message: string;
  app_version: string | null;
  build_commit: string | null;
  current_version: string | null;
  latest_version: string | null;
  current_image_id: string | null;
  latest_image_id: string | null;
  checked_at: string | null;
  finished_at: string | null;
}
type AdminUpdateOperation = "check" | "install";


const UPDATE_BUSY_PHASES = new Set(["checking", "updating", "restarting",
  "preparing", "switching", "observing", "draining", "committing"]);
const UPDATE_PHASE_LABELS: Record<string, [string, string]> = {
  idle: ["尚未檢查", "muted"], checking: ["正在下載並檢查", "teal"], current: ["已是最新版", "ok"],
  available: ["有可用更新", "warning"], updating: ["正在更新", "teal"], restarting: ["等待新版啟動", "teal"],
  succeeded: ["更新完成", "ok"], rolled_back: ["已切回舊容器", "warning"], failed: ["更新失敗", "error"],
  unavailable: ["更新服務未就緒", "warning"],
  // 藍綠部署交易階段（deploy-journal）。
  preparing: ["準備候選", "teal"], switching: ["切換流量", "teal"], observing: ["觀察期", "teal"],
  draining: ["排空舊色", "teal"], committing: ["退役舊色", "teal"], committed: ["更新完成", "ok"],
  deferred: ["退役已延後", "warning"],
};

function renderUpdates(data: AdminUpdateStatus) {
  const busy = UPDATE_BUSY_PHASES.has(data.phase);
  if (busy && !adminState.updateDeadline) adminState.updateDeadline = Date.now() + 15 * 60 * 1000;
  if (data.reachable && !busy) adminState.updateDeadline = 0;
  const bluegreen = data.mode === "bluegreen";
  const panel = element("section", "panel");
  panel.append(bluegreen
    ? panelHeading("Vidora 零中斷更新（藍綠）", "以部署控制器執行零中斷更新：候選驗證通過才切換流量；觀察期失敗自動回切，切換後寫入保留。")
    : panelHeading("Vidora Docker 更新", "更新部署環境指定的 latest 映像；不會更新 Docker 引擎，也不會修改其他服務。"));
  const state = element("div", "update-status");
  state.setAttribute("role", "status");
  state.setAttribute("aria-live", "polite");
  const phaseLabel = bluegreen && data.phase === "idle"
    ? ["尚無部署交易", "muted"] as [string, string]
    : (UPDATE_PHASE_LABELS[data.phase] || ["狀態未提供", "muted"]) as [string, string];
  state.append(badge(...phaseLabel),
    element("p", "inline-note", data.message || (bluegreen
      ? "按「檢查最新版」比對可用的發行版本；檢查不會重啟目前服務。"
      : "按「檢查最新版」下載並比對映像，檢查不會重啟目前服務。")));
  const fields: Array<[string, string | null] | [string, string | null, boolean]> = [
    ["目前網頁版本", data.app_version], ["目前程式提交", data.build_commit],
    ["執行中映像版本", data.current_version], ["可用映像版本", data.latest_version],
    ["執行中映像 ID", data.current_image_id, true], ["可用映像 ID", data.latest_image_id, true],
    ["最後檢查（UTC）", utcDate(data.checked_at)], ["操作完成（UTC）", utcDate(data.finished_at)],
  ];
  if (bluegreen) {
    fields.push(["部署交易", data.txn_id ?? null],
      ["顏色", data.from_colour && data.to_colour ? `${data.from_colour} → ${data.to_colour}` : null],
      ["排程自動更新", data.auto_update ? "已啟用" : "已停用"]);
  }
  panel.append(state, fieldDetails(fields));
  if (bluegreen && !busy && data.latest_version) {
    panel.append(element("p", "inline-note", data.target_configured
      ? "更新目標由 VIDORA_DEPLOY_TARGET_IMAGE 固定（tag 或 digest）。"
      : `可用版本自動取自 Docker Hub 映像標籤（${data.update_source || "https://hub.docker.com/r/es94111/vidora"}），與排程自動更新同一允許版本集。`));
  }
  if (!data.reachable) {
    panel.append(element("p", "inline-note", bluegreen
      ? "找不到部署狀態目錄；請確認 VIDORA_DEPLOY_STATE_DIR 與 compose.bluegreen.yaml 的 deploy-state volume 掛載一致。"
      : data.configured
        ? "若正在重啟，頁面會等待重新連線。否則請確認 updater 已啟動、共用權杖一致且沒有對外發佈更新服務連接埠。"
        : "需要一次性部署設定：依 README「從網頁更新 Docker Compose」加入獨立 updater 服務，設定 VIDORA_UPDATER_URL 與 VIDORA_UPDATER_TOKEN。不要把 Docker socket 掛入 Vidora 網頁容器。"));
  }
  panel.append(element("p", "inline-note", bluegreen
    ? "零中斷更新不會切斷觀看、上傳與登入；舊色排空未完成時會延後退役並保留執行中，不會強制停止。進行中的背景工作由新舊實例依租約接續；切回舊版本不會還原資料庫，切換後的寫入一律保留。"
    : "更新時服務會短暫重連，但不會強制重新整理使用者畫面；更新完成後可自行決定何時刷新，並嘗試保留播放位置與速度。進行中的背景工作仍可能中斷，請先儲存編輯並建立備份；保留資料卷與設定，但切回舊容器不會還原資料庫。"));
  const check = button("檢查最新版",
    (event) => requestDockerUpdate(event.currentTarget as HTMLButtonElement, "check", data), "button secondary");
  const install = button(bluegreen && data.target_configured ? "更新至目標版本" : "更新至最新版",
    (event) => requestDockerUpdate(event.currentTarget as HTMLButtonElement, "install", data), "button primary");
  check.disabled = !can("updates.write") || !data.reachable || busy || adminState.pending.has("docker-update");
  install.disabled = check.disabled || data.can_update !== true;
  const actions = actionGroup(check, install);
  actions.classList.add("update-actions");
  if (bluegreen && can("updates.write")) {
    const auto = button(data.auto_update ? "停用排程自動更新" : "啟用排程自動更新",
      (event) => requestAutoSchedule(event.currentTarget as HTMLButtonElement, !data.auto_update), "button secondary");
    auto.disabled = adminState.pending.has("docker-update");
    actions.append(auto);
  }
  if (data.phase === "succeeded" || data.phase === "committed") actions.append(button("重新載入新版頁面", () => window.VidoraUpdates
    ? window.VidoraUpdates.refresh() : window.location.reload(), "button secondary"));
  panel.append(actions);
  if (adminState.updateDeadline && Date.now() >= adminState.updateDeadline) {
    adminState.updateDeadline = 0;
    panel.append(element("p", "inline-note", "等待更新已超過 15 分鐘，尚未確認完成。請稍後重新整理狀態，不要重複送出更新要求。"));
  } else scheduleUpdatePoll(data);
  return panel;
}

function scheduleUpdatePoll(previous: AdminUpdateStatus) {
  clearTimeout(adminState.updateTimer!);
  if (!adminState.authorized || adminState.active !== "updates"
    || !UPDATE_BUSY_PHASES.has(previous.phase) && !(adminState.updateDeadline && !previous.reachable)) return;
  const generation = adminState.generation;
  adminState.updateTimer = setTimeout(async () => {
    if (!adminState.authorized || adminState.active !== "updates" || generation !== adminState.generation) return;
    let data: AdminUpdateStatus;
    try {
      data = await api("/api/admin/updates", { signal: adminState.controller?.signal });
    } catch (error) {
      if ((error as Error).name === "AbortError" || !adminState.authorized) return;
      if (window.VidoraUpdates?.isTransientError(error)) window.VidoraUpdates.noteUnavailable();
      data = { ...previous, phase: "unavailable", reachable: false, can_update: false,
        message: "更新期間服務暫時無法連線，正在等待重新啟動；不會重複送出更新要求。" };
    }
    if (!adminState.authorized || adminState.active !== "updates" || generation !== adminState.generation) return;
    $admin("#pageContent").replaceChildren(renderUpdates(data));
    $admin("#pageStatus").textContent = data.message || "更新狀態已重新整理";
    $admin("#updatedAt").textContent = `更新於 ${utcDate(new Date().toISOString())} ${timeLabel()}`;
  }, 2000);
}

async function requestAutoSchedule(trigger: HTMLButtonElement, enabled: boolean) {
  if (!adminState.authorized || !can("updates.write") || trigger.disabled || adminState.pending.has("docker-update")) return;
  adminState.pending.add("docker-update");
  trigger.disabled = true;
  try {
    const data: AdminUpdateStatus = await api("/api/admin/updates/auto",
      { method: "POST", body: { confirm: "AUTO", enabled } });
    if (adminState.authorized && adminState.active === "updates") {
      $admin("#pageContent").replaceChildren(renderUpdates(data));
      $admin("#pageStatus").textContent = data.auto_update ? "排程自動更新已啟用" : "排程自動更新已停用";
    }
  } catch (error) {
    if (adminState.authorized) $admin("#pageStatus").textContent = (error as Error).message;
  } finally {
    adminState.pending.delete("docker-update");
    trigger.disabled = false;
  }
}

async function requestDockerUpdate(trigger: HTMLButtonElement, operation: AdminUpdateOperation, previous: AdminUpdateStatus) {
  if (!adminState.authorized || !can("updates.write") || trigger.disabled || adminState.pending.has("docker-update")) return;
  adminState.pending.add("docker-update");
  trigger.disabled = true;
  try {
    const bluegreen = previous.mode === "bluegreen";
    const confirmTitle = bluegreen ? "執行零中斷更新？" : "更新 Vidora 並重新啟動？";
    const confirmBody = bluegreen
      ? `即將以零中斷流程更新至 ${previous.latest_version || "目標版本"}。候選驗證通過才切換流量；觀察期失敗會自動回切，切換後寫入保留；舊色排空未完成會延後退役、不強制停止。`
      : `即將安裝 ${previous.latest_version || "已檢查的 latest 映像"}（${previous.latest_image_id}）。服務會短暫重連，畫面不會強制刷新；更新完成後由使用者選擇是否重新整理。背景工作仍可能中斷，請先儲存編輯並備份資料；切回舊容器不會還原資料庫。`;
    if (operation === "install" && !await askConfirm(confirmTitle, confirmBody, "確認更新")) return;
    if (!adminState.authorized || adminState.active !== "updates") return;
    const generation = adminState.generation;
    adminState.updateDeadline = Date.now() + 15 * 60 * 1000;
    clearTimeout(adminState.updateTimer!);
    const body = operation === "check" ? {}
      : bluegreen
        // The blue-green install binds the confirmation to the image the admin
        // saw: the server refuses a target that moved in between (審查 C3-3).
        ? { confirm: "UPDATE", expected_ref: previous.latest_version || "", expected_image_id: previous.latest_image_id || "" }
        : { confirm: "UPDATE", expected_image_id: previous.latest_image_id };
    let data: AdminUpdateStatus;
    try {
      data = await api(`/api/admin/updates/${operation}`, { method: "POST", body });
    } catch (error) {
      if (!adminState.authorized) return;
      if (window.VidoraUpdates?.isTransientError(error)) window.VidoraUpdates.noteUnavailable();
      data = { ...previous, reachable: false, phase: "unavailable", can_update: false,
        message: `${(error as Error).message} 將重新讀取狀態，不會自動重送要求。` };
    }
    adminState.pending.delete("docker-update");
    if (adminState.authorized && adminState.active === "updates" && generation === adminState.generation) {
      $admin("#pageContent").replaceChildren(renderUpdates(data));
    }
  } finally {
    adminState.pending.delete("docker-update");
    trigger.disabled = false;
  }
}
