// 由 frontend/src/admin-operations.ts 編譯產生 static/admin-operations.js；請勿手動編輯 static/admin-operations.js。
"use strict";
interface AdminOpBudgetState {
  budget_usd: string | null;
  exceeded: boolean;
  reached: boolean;
  coverage_incomplete?: boolean;
}
interface AdminOpAlertRow {
  id: string;
  title?: string | null;
  message?: string | null;
  kind: string;
  severity: string;
  active?: boolean;
  occurrences?: number;
  created_at?: string | null;
  updated_at?: string | null;
  acknowledged_at?: string | null;
  acknowledged_by?: string | null;
  webhook_state?: string | null;
  attempts?: number;
  next_attempt_at?: string | null;
  delivered_at?: string | null;
  delivery_error?: string | null;
  metadata?: AdminJsonValue;
}
interface AdminOpBackupRow {
  id: string;
  created_at?: string | null;
  status: string;
  size_bytes?: number | null;
  sha256?: string | null;
  error?: string | null;
  finished_at?: string | null;
  storage_mode?: string | null;
}
interface AdminOpManifestKey {
  name: string;
  status: string;
}
interface AdminOpManifestCheck {
  ok: boolean;
  kek_check: string;
  keys: AdminOpManifestKey[];
  required: AdminOpManifestKey[];
  extra_keys: string[];
  warning: string;
}
interface AdminOpPricingRow {
  id: string;
  service_id: string;
  model: string;
  input_usd_per_million?: string | null;
  output_usd_per_million?: string | null;
  updated_at?: string | null;
}
interface AdminOpCatalog {
  status: string;
  stale: boolean;
  source_url: string | null;
  row_count: number;
  fetched_at: string | null;
  checked_at: string | null;
  auto_sync_hours: number | null;
  last_source_url: string | null;
  error: string | null;
}
interface AdminOpCostsTotals {
  estimated_usd: string | null;
  requests: number;
  known: number;
  unknown: number;
  pending: number;
  estimate_complete: boolean;
  budget?: AdminOpBudgetState | null;
}
interface AdminOpCostsOwner {
  owner: string;
  requests: number;
  known: number;
  unknown: number;
  pending: number;
  estimated_usd: string | null;
  estimate_complete: boolean;
  budget?: AdminOpBudgetState | null;
}
interface AdminOpUnpricedRow {
  model: string | null;
  service_id: string | null;
  requests: number;
}
interface AdminOpQualityItem {
  service_name: string | null;
  service_id: string | null;
  model: string | null;
  kind: string;
  successes: number;
  failures: number;
  success_rate: number | null;
  latency_samples: number;
  invalid_durations: number;
  average_ms: number | null;
  p95_ms: number | null;
  completed_attempts: number;
}
interface AdminOpQualityExcluded {
  running?: number;
  blocked?: number;
  other_status?: number;
  invalid_duration?: number;
}
interface AdminOpCostsData {
  month?: string | null;
  currency?: string | null;
  source?: string | null;
  rounding?: string | null;
  coverage?: string | null;
  totals?: AdminOpCostsTotals | null;
  owners: AdminOpCostsOwner[];
  unpriced: AdminOpUnpricedRow[];
}
interface AdminOpQualityData {
  items: AdminOpQualityItem[];
  excluded?: AdminOpQualityExcluded | null;
  start?: string | null;
  end?: string | null;
  timezone?: string | null;
  p95_method?: string | null;
  success_rate_unit?: string | null;
  matched_records?: number;
  sampled_records?: number;
  sampled?: boolean;
  sample_limit?: number;
  omitted_completed_attempts?: number;
  group_limit?: number;
  oldest_retained_at?: string | null;
  coverage?: string | null;
}
interface AdminOpBudgetsData {
  per_owner_usd?: Record<string, string> | null;
  global_usd?: string | null;
  warn_percent?: number | null;
}
interface AdminOpReportData {
  month?: string | null;
  currency?: string | null;
  source?: string | null;
  rounding?: string | null;
  coverage?: string | null;
  totals?: AdminOpCostsTotals | null;
  owners: AdminOpCostsOwner[];
  unpriced: AdminOpUnpricedRow[];
  items: AdminOpQualityItem[];
  excluded?: AdminOpQualityExcluded | null;
  start?: string | null;
  end?: string | null;
  timezone?: string | null;
  p95_method?: string | null;
  success_rate_unit?: string | null;
  matched_records?: number;
  sampled_records?: number;
  sampled?: boolean;
  sample_limit?: number;
  omitted_completed_attempts?: number;
  group_limit?: number;
  oldest_retained_at?: string | null;
  per_owner_usd?: Record<string, string> | null;
  global_usd?: string | null;
  warn_percent?: number | null;
}
interface AdminOpDecimalOptions {
  allowBlank?: boolean;
  maximum?: number;
}
interface AdminOpTextAreaOptions {
  rows?: number;
  placeholder?: string;
  help?: string;
}
interface AdminOpValueField {
  value: string;
}
interface AdminOpAlertSettingsBody {
  enabled: boolean;
  failure_enabled: boolean;
  failure_lookback_minutes: number;
  failure_threshold_percent: number;
  failure_min_samples: number;
  stuck_enabled: boolean;
  stuck_minutes: number;
  quota_enabled: boolean;
  quota_percent: number;
  rate_limit_enabled: boolean;
  rate_limit_min_samples: number;
  login_risk_enabled: boolean;
  login_risk_min_events: number;
  budget_enabled: boolean;
  cooldown_minutes: number;
  webhook_enabled: boolean;
  webhook_url?: string;
}
interface AdminOpPricingBody {
  service_id: string;
  model: string;
  input_usd_per_million: string | null;
  output_usd_per_million: string | null;
}


const OPERATIONS_ALERT_KINDS: Record<string, string> = {
  failure: "AI 失敗率", stuck: "工作停滯", quota: "請求額度", budget: "月預算", diagnostic: "診斷來源",
};
const OPERATIONS_SEVERITIES: Record<string, [string, string]> = {
  info: ["資訊", "muted"], warning: ["警告", "warning"], critical: ["嚴重", "error"],
};
const OPERATIONS_BACKUP_STATUS: Record<string, [string, string]> = {
  running: ["進行中", "teal"], complete: ["可用", "ok"], failed: ["失敗", "error"], invalid: ["驗證失敗", "warning"],
};

function opsAlertKind(value: string) {
  return (OPERATIONS_ALERT_KINDS as Record<string, string>)[value] || value || "—";
}

function opsSeverity(value: string) {
  return badge(...(((OPERATIONS_SEVERITIES as Record<string, [string, string]>)[value] || [value || "未知", "muted"]) as [string, string]));
}

function opsBackupBadge(value: string) {
  return badge(...((OPERATIONS_BACKUP_STATUS[value] || [value || "未知", "muted"]) as [string, string]));
}

function opsUnixDate(value: AdminValue) {
  if (value === null || value === undefined || value === "") return "—";
  const seconds = Number(value);
  if (!Number.isFinite(seconds)) return "時間未提供";
  return utcDate(new Date(seconds * 1000).toISOString());
}

function opsUsd(value: AdminValue) {
  if (value === null || value === undefined || value === "") return "—";
  return `US$ ${String(value)}`;
}

function opsRate(value: AdminValue) {
  if (value === null || value === undefined || value === "" || !Number.isFinite(Number(value))) return "—";
  return `${(Number(value) * 100).toFixed(1)}%`;
}

function opsMetric(label: string, value: AdminValue, caption: string, tone = "") {
  const card = element("div", `metric ${tone}`.trim());
  const labelNode = element("p", "metric-label");
  labelNode.append(element("span", "metric-dot"), document.createTextNode(label));
  card.append(labelNode, element("strong", "metric-value", value), element("p", "metric-caption", caption));
  return card;
}

function opsMetrics(cards: HTMLDivElement[]) {
  const grid = element("div", "metrics-grid");
  cards.forEach((card) => grid.append(card));
  return grid;
}

function opsBudgetBadge(budget: AdminOpBudgetState | null | undefined, compact = false) {
  if (!budget || budget.budget_usd === null || budget.budget_usd === undefined) return badge("未設定預算");
  if (budget.exceeded) return badge(compact ? "已達預算" : "已達月預算", "error");
  if (budget.reached) return badge(compact ? "已達門檻" : "已達警示門檻", "warning");
  return badge("預算內", "ok");
}

function opsBudgetValue(budget: AdminOpBudgetState | null | undefined) {
  if (!budget || budget.budget_usd === null || budget.budget_usd === undefined) return "未設定";
  return budget.reached ? "已警示" : "未達門檻";
}

function opsBudgetCell(budget: AdminOpBudgetState | null | undefined) {
  const stack = element("div", "badge-stack");
  stack.append(opsBudgetBadge(budget, true));
  if (budget?.coverage_incomplete) stack.append(badge("成本涵蓋不完整", "warning"));
  return stack;
}

function opsSettingsButton(label: string, loader: () => void | Promise<void>) {
  return button(label, async (event) => {
    const trigger = event.currentTarget as HTMLButtonElement;
    if (!adminState.authorized || trigger.disabled) return;
    trigger.disabled = true;
    try {
      await loader();
    } catch (error) {
      if (adminState.authorized) notifyAdmin((error as Error).message, true);
    } finally {
      trigger.disabled = false;
    }
  }, "button secondary small");
}

function opsToolbar(data: AdminListData, actions: HTMLButtonElement[]) {
  const toolbar = element("div", "list-toolbar");
  const first = data.total ? data.offset + 1 : 0;
  const last = data.offset + data.items.length;
  toolbar.append(element("p", "list-summary", `共 ${number(data.total)} 筆${data.total ? ` · 顯示 ${number(first)}–${number(last)} 筆` : ""}`));
  if (actions.length) {
    const group = element("div", "row-actions");
    group.append(...actions);
    toolbar.append(group);
  }
  return toolbar;
}

function opsAlertDetail(alert: AdminOpAlertRow) {
  const fields: AdminDetailField[] = [
    ["通知 ID", alert.id],
    ["類型", opsAlertKind(alert.kind)],
    ["嚴重度", ((OPERATIONS_SEVERITIES as Record<string, [string, string]>)[alert.severity] || [alert.severity || "—"])[0]],
    ["條件狀態", alert.active ? "異常中" : "已恢復"],
    ["發生次數", number(alert.occurrences)],
    ["首次建立（UTC）", utcDate(alert.created_at)],
    ["最後更新（UTC）", utcDate(alert.updated_at)],
    ["確認狀態", alert.acknowledged_at ? "已確認" : "待確認"],
    ["確認者", alert.acknowledged_by],
    ["確認時間（UTC）", utcDate(alert.acknowledged_at)],
    ["Webhook 狀態", alert.webhook_state],
    ["投遞嘗試", number(alert.attempts)],
    ["下次嘗試（UTC）", utcDate(alert.next_attempt_at)],
    ["最後投遞時間（UTC）", utcDate(alert.delivered_at)],
    ["投遞錯誤", alert.delivery_error, true],
    ["中繼資料", alert.metadata === undefined ? "唯讀角色不顯示中繼資料。" : JSON.stringify(alert.metadata, null, 2), true],
  ];
  showRecord("通知詳情", fields);
}

function opsAlertRow(alert: AdminOpAlertRow) {
  const title = cellLines(alert.title || "—", alert.message || "");
  title.querySelector(".cell-primary")!.className = "cell-primary alert-title";
  const state = element("div", "badge-stack");
  state.append(alert.active ? badge("異常中", "warning") : badge("已恢復", "ok"));
  if (alert.acknowledged_at) state.append(badge("已確認", "ok"));
  else state.append(badge("待確認"));
  const time = cellLines(`${utcDate(alert.updated_at)} ${timeLabel()}`, `發生 ${number(alert.occurrences)} 次 · 建立 ${utcDate(alert.created_at)}`);
  const delivery = cellLines(alert.webhook_state || "—", alert.delivery_error || "", true);
  return [
    (() => { const stack = element("div", "badge-stack"); stack.append(opsSeverity(alert.severity), badge(opsAlertKind(alert.kind))); return stack; })(),
    title, state, time, delivery,
    actionGroup(
      button("詳情", () => opsAlertDetail(alert)),
      !alert.acknowledged_at && can("alerts.ack") && button("確認", (event) => runAction(event.currentTarget as HTMLButtonElement, {
        path: `/api/admin/alerts/${encodeURIComponent(alert.id)}`,
        method: "PUT",
        body: { acknowledged: true },
        success: "已確認此通知；後續再次發生時會重新提醒。",
      }), "button text small"),
    ),
  ];
}

function opsBackupRow(backup: AdminOpBackupRow) {
  const created = cellLines(`${opsUnixDate(backup.created_at)} ${timeLabel()}`);
  created.prepend(opsBackupBadge(backup.status));
  const artifact = cellLines(bytes(backup.size_bytes), backup.sha256 || "尚未產生雜湊", true);
  if (backup.error) artifact.append(element("p", "field-error", backup.error));
  const finished = opsUnixDate(backup.finished_at);
  const storage = cellLines(backup.storage_mode === "s3" ? "S3（物件需另行備份）" : "本機",
    backup.storage_mode === "s3" ? "不含 S3 物件" : "SQLCipher＋本機媒體");
  const actions = actionGroup(
    can("backups.write") && ["complete", "invalid"].includes(backup.status) && button("驗證", (event) => runAction(event.currentTarget as HTMLButtonElement, {
      path: `/api/admin/backups/${encodeURIComponent(backup.id)}/validate`,
      method: "POST",
      success: (result) => result.backup?.status === "complete" ? "備份驗證通過。" : "備份驗證失敗，已標示為無效。",
    }), "button text small"),
    can("backups.read") && backup.status === "complete" && (() => {
      const link = element("a", "button text small", "下載");
      link.href = `/api/admin/backups/${encodeURIComponent(backup.id)}/download`;
      link.setAttribute("download", "");
      link.setAttribute("aria-label", `下載備份 ${backup.id}`);
      return link;
    })(),
    can("backups.write") && backup.status === "complete" && button("還原", () => openRestoreModal(backup), "button text small subtle-danger"),
    can("backups.write") && backup.status !== "running" && button("刪除", (event) => runAction(event.currentTarget as HTMLButtonElement, {
      title: "永久刪除這份備份？",
      message: "備份檔將從伺服器刪除，此操作無法復原。若仍需保留，請先下載。",
      path: `/api/admin/backups/${encodeURIComponent(backup.id)}`,
      method: "DELETE",
      success: "備份已刪除。",
    }), "button text small subtle-danger"),
  );
  if (adminState.backupRunning) {
    actions.querySelectorAll<HTMLButtonElement | HTMLAnchorElement>("button, a").forEach((action) => {
      if (action.tagName === "A") {
        action.removeAttribute("href");
        action.setAttribute("aria-disabled", "true");
      } else (action as HTMLButtonElement).disabled = true;
    });
  }
  return [created, artifact, storage, finished, actions];
}

function opsPricingRow(price: AdminOpPricingRow) {
  const identity = cellLines(price.service_id, price.model);
  return [
    identity,
    cellLines(opsUsd(price.input_usd_per_million), "每百萬輸入 Token", true),
    cellLines(opsUsd(price.output_usd_per_million), "每百萬輸出 Token", true),
    cellLines(utcDate(price.updated_at), price.updated_at ? timeLabel() : "尚未提供"),
    actionGroup(
      can("pricing.write") && button("編輯", () => openPricingEditor(price), "button text small"),
      can("pricing.write") && button("刪除", (event) => runAction(event.currentTarget as HTMLButtonElement, {
        title: "刪除這筆模型單價？",
        message: "未來的請求若沒有其他完全符合的單價，將被標示為未知成本，不會以零計價。既有估算保留請求當下的單價快照，不會變更。",
        path: `/api/admin/pricing/${encodeURIComponent(price.id)}`,
        method: "DELETE",
        success: "模型單價已刪除。",
      }), "button text small subtle-danger"),
    ),
  ];
}

function opsCatalogPanel(catalog: AdminOpCatalog) {
  const panel = element("section", "panel");
  const syncAction = can("pricing.write") && button("立即同步", (event) => runAction(event.currentTarget as HTMLButtonElement, {
    path: "/api/admin/pricing/sync",
    method: "POST",
    success: (result) => {
      const sync = (result.sync || {}) as AdminSyncResult;
      const backfill = sync.backfilled > 0 ? `，並補算 ${number(sync.backfilled)} 筆歷史請求金額` : "";
      if (sync.status === "not_modified") return `價格目錄已是最新，無需更新${backfill}。`;
      if (sync.status === "unchanged") return `價格目錄已重新檢查，共 ${number(sync.row_count)} 筆${backfill}。`;
      return `價格目錄已更新：新增 ${number(sync.added)}、變更 ${number(sync.updated)}、移除 ${number(sync.removed)} 筆，共 ${number(sync.row_count)} 筆${backfill}。`;
    },
  }), "button secondary small");
  panel.append(panelHeading("自動價格目錄", "定期同步 models.dev 價格目錄；手動單價優先，未匹配時才使用目錄價格。", syncAction));
  const tones: Record<string, string> = { current: "ok", error: "error", never: "muted" };
  const labels: Record<string, string> = { current: "已同步", error: "同步失敗", never: "尚未同步" };
  const state = element("div", "badge-stack");
  state.append(badge(labels[catalog.status] || "等待同步", tones[catalog.status] || "warning"));
  if (catalog.stale) state.append(badge("已超過更新間隔", "warning"));
  const source = element("a", "", catalog.source_url || "—");
  if (catalog.source_url) {
    source.href = catalog.source_url;
    source.target = "_blank";
    source.rel = "noreferrer noopener";
  }
  panel.append(table(["項目", "內容"], [
    ["同步狀態", state],
    ["目錄筆數", number(catalog.row_count)],
    ["最後成功同步", utcDate(catalog.fetched_at)],
    ["最後檢查", utcDate(catalog.checked_at)],
    ["自動更新", catalog.auto_sync_hours ? `每 ${number(catalog.auto_sync_hours)} 小時` : "自動同步已停用，仍可手動同步"],
    ["價格來源", source],
  ], "自動價格目錄狀態"));
  if (catalog.last_source_url && catalog.last_source_url !== catalog.source_url) {
    panel.append(element("p", "inline-note", "價格來源已變更；目前仍使用上次同步的目錄，下一次同步會改用新來源。"));
  }
  if (catalog.error) panel.append(element("p", "inline-note", `最近一次同步錯誤：${catalog.error}`));
  return panel;
}

function renderOperationList(section: string, data: AdminListData) {
  if (section === "backups" && data.managed_by === "coolify") {
    const panel = element("section", "panel");
    panel.append(panelHeading("Coolify 備份", "在 Coolify 專案的 Backups 分別管理 PostgreSQL 與 /data 影片資料卷。需要還原舊 .vdb 時，請先還原到獨立的 SQLite 環境。"));
    return panel;
  }
  const notes: Record<string, string> = {
    alerts: "通知會保留於後台，Webhook 為選用功能。URL 不會回讀，簽章密鑰由部署環境設定；Webhook 採 at-least-once 傳遞，接收端請以 Idempotency-Key 去重。唯讀角色只會看見遮蔽後的內容。",
    backups: "備份在背景執行，完成後自動更新。加密 .vdb 包含 SQLCipher 資料庫與本機媒體，排程預設停用；支援上傳、驗證、下載與安全還原，拒絕舊明碼 ZIP。「完整匯出」會另外產生一份「環境設定與密鑰」清單（vidora-secrets.json，含 VIDORA_DATABASE_KEY 等明文密鑰，伺服器不會保存），讓新機器能完整還原；「完整匯入」逐步上傳、比對密鑰、驗證並完整覆蓋還原。密鑰不會備份到 .vdb，必須另行保存；遺失資料庫金鑰即無法恢復。",
    pricing: "手動單價以服務 ID＋模型完全匹配並優先使用；未匹配時才以正規化模型名稱查詢自動目錄。目錄定期同步 models.dev（美元／每百萬 token）；快取輸入採 cache_read，批次價格未提供時留空；長內容分級價格目前採基礎級距。變更只影響後續請求，歷史估算保留寫入當下快照，不會追溯重算。沒有匹配單價的請求標示為未知，不視為零。",
  };
  const root = element("div");
  root.append(element("p", "inline-note", notes[section]));
  if (section === "pricing" && data.catalog) root.append(opsCatalogPanel(data.catalog));
  const panel = element("section", "panel");
  const filters = renderFilters(section);
  if (filters) panel.append(filters);
  const actions: HTMLButtonElement[] = [];
  if (section === "alerts" && can("settings.write")) actions.push(opsSettingsButton("通知設定", openAlertSettings));
  if (section === "backups") {
    if (can("backups.write")) {
      const fullExport = opsSettingsButton("完整匯出", openFullExportWizard);
      const fullImport = opsSettingsButton("完整匯入", openFullImportWizard);
      const upload = opsSettingsButton("上傳備份", openBackupUploadModal);
      const settings = opsSettingsButton("備份設定", openBackupSettings);
      fullExport.disabled = fullImport.disabled = upload.disabled = settings.disabled = adminState.backupRunning;
      actions.push(fullExport, fullImport, upload, settings);
    }
  }
  if (section === "pricing") panel.append(panelHeading("手動單價", "完全匹配的服務 ID＋模型優先於自動目錄，適合覆寫特定服務的價格。"));
  panel.append(opsToolbar(data, actions));
  if (!data.items.length) {
    const messages: Record<string, [string, string]> = {
      alerts: ["目前沒有符合條件的通知", "系統會依設定定期檢查失敗率、停滯工作、請求配額與月預算；調整篩選條件或稍後重新整理。"],
      backups: ["尚無備份紀錄", "可先檢查備份設定並啟用排程，或使用「立即備份」建立第一份快照。"],
      pricing: ["尚未設定手動模型單價", "未匹配手動單價時會使用自動價格目錄；也可使用「新增模型單價」覆寫特定服務與模型。"],
    };
    panel.append(emptyState(...messages[section]));
  } else if (section === "alerts") {
    panel.append(table(["嚴重度 / 類型", "通知內容", "條件狀態", "更新時間", "Webhook", "操作"],
      data.items.map(opsAlertRow), "異常通知"));
  } else if (section === "backups") {
    panel.append(table(["建立時間 / 狀態", "大小 / SHA-256", "儲存方式", "完成時間（UTC）", "操作"],
      data.items.map(opsBackupRow), "備份清單"));
  } else {
    panel.append(table(["服務 / 模型", "輸入單價", "輸出單價", "最後更新（UTC）", "操作"],
      data.items.map(opsPricingRow), "模型單價"));
  }
  panel.append(renderPagination(section, data));
  root.append(panel);
  if (section === "backups") {
    const guidance = element("section", "panel");
    guidance.append(panelHeading("還原與安全復原", "系統支援管理後台安全線上還原，亦可在停止伺服器後於部署主機執行離線指令還原。"));
    const command = element("code", "", "vidora-archive restore ARCHIVE --confirm RESTORE --acknowledge-separate-secrets");
    const pre = element("pre", "inline-note");
    pre.append(command);
    const recover = element("code", "", "vidora-archive recover");
    const recoverPre = element("pre", "inline-note");
    recoverPre.append(recover);
    guidance.append(
      element("p", "inline-note", "【線上還原】點擊備份清單中「還原」按鈕，系統會在無進行中背景工作且取得安全排他鎖定後，建立 restore-rollback-* 復原點並線上還原資料庫與媒體檔案；排他屏障最多等待 30 秒，逾時即以 409 拒絕。"),
      pre,
      element("p", "inline-note", "【中斷復原】線上還原中途若服務停止，下次啟動會自動回滾未完成的還原；亦可手動執行離線復原指令："),
      recoverPre,
      element("p", "inline-note", "先以原始 VIDORA_DATABASE_KEY 驗證整份 .vdb 的認證標記，再解開並檢查雜湊、結構與 SQLCipher 完整性；錯誤金鑰、損壞或舊明碼 ZIP 均拒絕。伺服器仍執行或上次還原留下的日誌尚未復原時也會拒絕。請分開保存資料庫、AI 憑證及環境／工作階段密鑰。")
    );
    root.append(guidance);
  }
  return root;
}

function opsCostsReport(data: AdminOpCostsData) {
  if (!data.totals || !Array.isArray(data.owners)) throw new Error("成本報表格式不正確，請重新整理後重試。");
  const totals = data.totals;
  const root = element("div");
  const panel = element("section", "panel");
  panel.append(panelHeading(`AI 成本估算 · ${data.month || "—"}`, "依請求當下單價與供應商回報 Token 估算 USD。這是估算，不是供應商帳單。",
    can("budgets.write") ? button("編輯月預算", openBudgetEditor, "button secondary small") : null));
  const filters = renderFilters("costs");
  if (filters) panel.append(filters);
  root.append(panel);
  root.append(opsMetrics([
    opsMetric("估算金額", opsUsd(totals.estimated_usd), "USD · 已定價請求的估算總額"),
    opsMetric("請求數", number(totals.requests), `${number(totals.known)} 已定價 · ${number(totals.unknown)} 未知 · ${number(totals.pending)} 待完成`),
    opsMetric("估算完整度", totals.estimate_complete ? "完整" : "不完整", totals.estimate_complete ? "所有請求都有成本結果" : "未知與待完成成本不視為零", totals.estimate_complete ? "" : "warning"),
    opsMetric("全站預算", opsBudgetValue(totals.budget), totals.budget?.budget_usd ? `US$ ${totals.budget.budget_usd} · 僅警示` : "尚未設定全站月預算"),
  ]));
  const list = element("section", "panel");
  list.append(panelHeading("每位使用者的估算", "所有者電子郵件由伺服器依角色遮蔽。"));
  if (!data.owners.length) list.append(emptyState("本月尚無成本資料", "AI 請求完成後，若已設定完全符合的服務／模型單價，估算會顯示於此。"));
  else list.append(table(["使用者", "請求", "已定價 / 未知 / 待完成", "估算（USD）", "預算狀態"], data.owners.map((owner) => [
    owner.owner,
    number(owner.requests),
    `${number(owner.known)} / ${number(owner.unknown)} / ${number(owner.pending)}`,
    cellLines(opsUsd(owner.estimated_usd), owner.estimate_complete ? "估算完整" : "成本涵蓋不完整", true),
    opsBudgetCell(owner.budget),
  ]), "每位使用者 AI 成本估算"));
  root.append(list);
  const unpriced = Array.isArray(data.unpriced) ? data.unpriced : [];
  if (unpriced.length) {
    const missing = element("section", "panel");
    missing.append(panelHeading("缺少單價的模型", "這些請求建立時找不到單價，因此不列入金額；新增對應單價或價格目錄更新後會自動補算。"));
    missing.append(table(["模型", "服務", "未知請求"], unpriced.map((row: AdminOpUnpricedRow) => [
      row.model || "模型未回報",
      row.service_id || "—",
      number(row.requests),
    ]), "缺少單價的模型"));
    root.append(missing);
  } else if (totals.unknown > 0) {
    list.append(element("p", "inline-note", "未知請求沒有可用的 Token 回報（例如以秒計價的語音轉錄），因此無法換算金額。"));
  }
  const note = element("section", "panel");
  note.append(panelHeading("估算範圍與限制", "未知成本不會以零計算；建立時沒有單價的請求會在取得單價後補算，已有單價快照的請求則永不重算。"));
  const dl = element("dl", "detail-fields");
  [
    ["幣別", data.currency || "USD"], ["來源", data.source || "—"], ["進位方式", data.rounding || "—"],
    ["涵蓋說明", data.coverage || "—"], ["已定價", number(totals.known)], ["未知", number(totals.unknown)], ["待完成", number(totals.pending)],
  ].forEach(([label, value]) => { const row = element("div"); row.append(element("dt", "", label), element("dd", "", value)); dl.append(row); });
  note.append(dl);
  note.append(element("p", "inline-note", "金額以十進位字串傳回，介面不重新四捨五入或轉成浮點數。單價變更不會追溯重算；已定價請求保留寫入當下的價格快照。"));
  root.append(note);
  return root;
}

function opsQualityReport(data: AdminOpQualityData) {
  if (!Array.isArray(data.items)) throw new Error("品質報表格式不正確，請重新整理後重試。");
  const excluded = data.excluded || {};
  const root = element("div");
  const panel = element("section", "panel");
  panel.append(panelHeading("服務品質區間", `${data.start || "—"} 至 ${data.end || "—"}（UTC）；結束日期不含當日，最多 93 天。`));
  const filters = renderFilters("quality");
  if (filters) panel.append(filters);
  panel.append(opsMetrics([
    opsMetric("符合請求", number(data.matched_records), `完成嘗試 ${number(data.items.reduce((sum: number, item: AdminOpQualityItem) => sum + (Number(item.completed_attempts) || 0), 0))}`),
    opsMetric("取樣筆數", number(data.sampled_records), data.sampled ? `超過 ${number(data.sample_limit)} 筆上限，僅取最新樣本` : "未超過樣本上限", data.sampled ? "warning" : ""),
    opsMetric("分組數", number(data.items.length), data.omitted_completed_attempts ? `另有 ${number(data.omitted_completed_attempts)} 筆因分組上限未列出` : `分組上限 ${number(data.group_limit)}`, data.omitted_completed_attempts ? "warning" : ""),
    opsMetric("成功率單位", "0–1", "以成功數 ÷ 完成嘗試計算"),
  ]));
  root.append(panel);
  const list = element("section", "panel");
  list.append(panelHeading("服務／模型品質", "P95 使用 nearest-rank；延遲樣本為供應商回報且有效的完成嘗試。"));
  if (!data.items.length) list.append(emptyState("此區間沒有可分析的完成請求", "調整日期或服務／模型條件；進行中、已阻擋或無效耗時的請求不列入完成嘗試。"));
  else list.append(table(["服務 / 模型", "類型", "成功 / 失敗", "成功率", "延遲樣本", "平均延遲", "P95 延遲"], data.items.map((item: AdminOpQualityItem) => [
    cellLines(item.service_name || item.service_id, `${item.service_id || "—"} · ${item.model || "—"}`),
    kindLabel(item.kind), `${number(item.successes)} / ${number(item.failures)}`, cellLines(opsRate(item.success_rate), "成功數 ÷ 完成嘗試", true),
    cellLines(number(item.latency_samples), item.invalid_durations ? `排除 ${number(item.invalid_durations)} 筆無效耗時` : ""),
    duration(item.average_ms), duration(item.p95_ms),
  ]), "服務品質分析"));
  root.append(list);
  const note = element("section", "panel");
  note.append(panelHeading("樣本、排除與涵蓋範圍", "報表只反映保留中的 AI 使用紀錄；已清理的紀錄無法還原。"));
  const dl = element("dl", "detail-fields");
  [
    ["時區", data.timezone || "UTC"], ["起始（含）", data.start], ["結束（不含）", data.end],
    ["P95 方法", data.p95_method || "nearest_rank"], ["成功率單位", data.success_rate_unit || "fraction"],
    ["進行中排除", number(excluded.running)], ["已阻擋排除", number(excluded.blocked)], ["其他狀態排除", number(excluded.other_status)],
    ["無效耗時排除", number(excluded.invalid_duration)], ["最舊保留紀錄", data.oldest_retained_at ? `${utcDate(data.oldest_retained_at)} ${timeLabel()}` : "—"],
    ["涵蓋說明", data.coverage || "—"],
  ].forEach(([label, value]) => { const row = element("div"); row.append(element("dt", "", label), element("dd", "", value)); dl.append(row); });
  note.append(dl);
  root.append(note);
  return root;
}

function opsBudgetsReport(data: AdminOpBudgetsData) {
  const owners: [string, string][] = data.per_owner_usd && typeof data.per_owner_usd === "object" ? Object.entries(data.per_owner_usd) : [];
  const root = element("div");
  const panel = element("section", "panel");
  panel.append(panelHeading("月預算設定", "依 UTC 月份計算；只告警，永遠不會阻擋 AI 推論。",
    can("budgets.write") ? button("編輯預算", openBudgetEditor, "button secondary small") : null));
  root.append(panel);
  root.append(opsMetrics([
    opsMetric("全站月預算", data.global_usd ? opsUsd(data.global_usd) : "未設定", "未設定代表不產生全站預算警示"),
    opsMetric("警示比例", `${data.warn_percent ?? "—"}%`, "估算達到月預算的此比例時警示"),
    opsMetric("執行方式", "只警告", "warn_only · 不改變請求次數配額"),
    opsMetric("個人預算", number(owners.length), "最多可設定 10,000 位使用者"),
  ]));
  const list = element("section", "panel");
  list.append(panelHeading("每位使用者的月預算", "僅比較估算金額；成本未知時會標示涵蓋不完整。"));
  if (!owners.length) list.append(emptyState("尚未設定個人月預算", "使用「編輯預算」新增使用者電子郵件與 USD 金額；留白代表不設定。"));
  else list.append(table(["使用者", "月預算（USD）"], owners.sort(([a], [b]) => a.localeCompare(b)).map(([owner, amount]) => [owner, opsUsd(amount)]), "每位使用者月預算"));
  root.append(list);
  const note = element("section", "panel");
  note.append(panelHeading("預算注意事項", "預算警示與每月 AI 請求次數配額是兩套獨立機制。"));
  note.append(element("p", "inline-note", "估算來自手動設定的模型單價與供應商回報 Token；未定價或尚未完成的請求會使成本涵蓋不完整。預算只供營運警示，不會停止推論或拒絕請求。變更預算不會回溯修改歷史估算。"));
  root.append(note);
  return root;
}

function renderOperationReport(section: string, data: AdminOpReportData) {
  if (section === "costs") return opsCostsReport(data);
  if (section === "quality") return opsQualityReport(data);
  if (section === "budgets") return opsBudgetsReport(data);
  throw new Error("未知的報表類型。");
}

function opsInteger(input: AdminOpValueField, label: string, minimum: number, maximum: number) {
  const value = Number(input.value);
  if (!Number.isSafeInteger(value) || value < minimum || value > maximum) {
    throw new Error(`${label} 須為 ${minimum}–${maximum} 的整數。`);
  }
  return value;
}

function opsDecimal(input: AdminOpValueField, label: string, options: AdminOpDecimalOptions = {}) {
  const text = String(input.value ?? "").trim();
  if (!text) {
    if (options.allowBlank) return null;
    throw new Error(`${label} 不可留白。`);
  }
  if (!/^(?:0|[1-9]\d*)(?:\.\d{1,6})?$/.test(text) || Number(text) > (options.maximum || 1_000_000_000)) {
    throw new Error(`${label} 須為非負十進位數字，最多 6 位小數且不超過 ${options.maximum || 1_000_000_000}。`);
  }
  return text;
}

function opsTextArea(name: string, label: string, value: string, options: AdminOpTextAreaOptions = {}) {
  const node = element("div", "form-field");
  const id = `editor-${name}`;
  const labelNode = element("label", "", label);
  labelNode.htmlFor = id;
  const input = element("textarea");
  input.id = id;
  input.name = name;
  input.value = value ?? "";
  input.rows = options.rows || 7;
  if (options.placeholder) input.placeholder = options.placeholder;
  node.append(labelNode, input);
  if (options.help) {
    const help = element("p", "field-help", options.help);
    help.id = `${id}-help`;
    input.setAttribute("aria-describedby", help.id);
    node.append(help);
  }
  return { node, input };
}

function opsOwnerBudgets(input: HTMLTextAreaElement) {
  const result: Record<string, string | null> = {};
  input.value.split(/\r?\n/).forEach((line, index) => {
    const text = line.trim();
    if (!text) return;
    const separator = text.indexOf("=");
    if (separator < 1) throw new Error(`第 ${index + 1} 行須使用「電子郵件=USD 金額」格式。`);
    const owner = text.slice(0, separator).trim().toLowerCase();
    if (!owner || owner.length > 320 || /\s/.test(owner)) throw new Error(`第 ${index + 1} 行的使用者電子郵件格式不正確。`);
    if (Object.hasOwn(result, owner)) throw new Error(`使用者 ${owner} 的預算重複設定。`);
    result[owner] = opsDecimal({ value: text.slice(separator + 1) }, `第 ${index + 1} 行的預算`);
  });
  return result;
}

async function openTranscriptionRetrySettings() {
  if (!can("settings.write")) return;
  const settings = await api("/api/admin/transcription-retries");
  const retries = inputField(
    "transcription_retry_count", "額外重試次數", settings.transcription_retry_count,
    { type: "number", min: 0, max: 10, step: 1, required: true,
      help: "0 代表失敗後不重試；最多 10 次。此設定適用於自動轉錄與人工轉錄。" },
  );
  const delay = inputField(
    "transcription_retry_delay_seconds", "每次重試等待秒數", settings.transcription_retry_delay_seconds,
    { type: "number", min: 1, max: 3600, step: 1,
      help: "等待期間會持續檢查工作取消狀態。允許 1–3,600 秒。" },
  );
  showEditor("轉錄重試設定", "失敗的音訊片段會按設定間隔重新嘗試；已完成片段會保留，工作重試時會略過。", [
    retries.node, delay.node,
  ], async () => {
    await api("/api/admin/transcription-retries", { method: "PUT", body: {
      transcription_retry_count: opsInteger(retries.input, "額外重試次數", 0, 10),
      transcription_retry_delay_seconds: opsInteger(delay.input, "重試等待秒數", 1, 3600),
    } });
    return true;
  }, { successMessage: "已更新轉錄重試設定。" });
}

async function openAlertSettings() {
  if (!can("settings.write")) return;
  const settings = await api("/api/admin/alerts/settings");
  const enabled = checkboxField("enabled", "啟用通知評估", settings.enabled);
  const failureEnabled = checkboxField("failure_enabled", "檢查 AI 失敗率", settings.failure_enabled);
  const failureLookback = inputField("failure_lookback_minutes", "失敗率回看區間（分鐘）", settings.failure_lookback_minutes, { type: "number", min: 1, max: 10080, step: 1, required: true });
  const failureThreshold = inputField("failure_threshold_percent", "失敗率門檻（%）", settings.failure_threshold_percent, { type: "number", min: 1, max: 100, step: 1, required: true });
  const failureSamples = inputField("failure_min_samples", "最少完成樣本數", settings.failure_min_samples, { type: "number", min: 1, max: 100000, step: 1, required: true });
  const stuckEnabled = checkboxField("stuck_enabled", "檢查停滯工作", settings.stuck_enabled);
  const stuckMinutes = inputField("stuck_minutes", "工作停滯門檻（分鐘）", settings.stuck_minutes, { type: "number", min: 1, max: 10080, step: 1, required: true });
  const quotaEnabled = checkboxField("quota_enabled", "檢查請求額度", settings.quota_enabled);
  const quotaPercent = inputField("quota_percent", "額度警示比例（%）", settings.quota_percent, { type: "number", min: 1, max: 100, step: 1, required: true });
  const rateLimitEnabled = checkboxField("rate_limit_enabled", "檢查 API 限流觸發", settings.rate_limit_enabled);
  const rateLimitSamples = inputField("rate_limit_min_samples", "15 分鐘內最少拒絕次數", settings.rate_limit_min_samples, { type: "number", min: 1, max: 100000, step: 1, required: true });
  const loginRiskEnabled = checkboxField("login_risk_enabled", "檢查高風險登入活動", settings.login_risk_enabled);
  const loginRiskEvents = inputField("login_risk_min_events", "15 分鐘內最少高風險事件", settings.login_risk_min_events, { type: "number", min: 1, max: 1000, step: 1, required: true });
  const budgetEnabled = checkboxField("budget_enabled", "顯示月預算警示", settings.budget_enabled);
  const cooldown = inputField("cooldown_minutes", "同條件再次提醒間隔（分鐘）", settings.cooldown_minutes, { type: "number", min: 1, max: 10080, step: 1, required: true });
  const webhookEnabled = checkboxField("webhook_enabled", "啟用 HTTPS Webhook 投遞", settings.webhook_enabled);
  const webhookUrl = inputField("webhook_url", "Webhook URL（只寫入，不會回讀）", "", {
    type: "url", maxLength: 2048, autoComplete: "off", placeholder: settings.webhook_url_configured ? "已設定；留白保留現有 URL" : "https://example.com/hooks/vidora",
    help: "僅接受公開 HTTPS、連接埠 443、無使用者資訊／查詢字串／片段。留白會保留現有 URL；不會回傳或顯示既有值。",
  });
  webhookUrl.input.setAttribute("spellcheck", "false");
  webhookUrl.input.setAttribute("autocapitalize", "none");
  const clearUrl = checkboxField("clear_webhook_url", "清除已設定的 Webhook URL（僅能在停用 Webhook 時執行）", false, Boolean(settings.webhook_enabled));
  const syncClear = () => {
    clearUrl.input.disabled = webhookEnabled.input.checked;
    if (clearUrl.input.disabled) clearUrl.input.checked = false;
  };
  webhookEnabled.input.addEventListener("change", syncClear);
  const webhookStatus = element("p", "inline-note", `Webhook URL：${settings.webhook_url_configured ? "已設定（不回讀）" : "尚未設定"}；簽章密鑰：${settings.webhook_secret_ready ? "已由部署環境設定" : "未設定（選用）"}。Webhook 採 at-least-once 投遞，接收端應使用 Idempotency-Key 去重。`);
  const limits = element("p", "inline-note", "通知種類涵蓋 AI 失敗率、停滯工作、請求配額、API 限流觸發、高風險登入活動與月預算；月預算門檻由「月預算」頁面管理，此處不重複設定。通知評估與清理由伺服器定期維護執行。");
  showEditor("通知設定", "調整後台通知條件與選用 Webhook。儲存會立即套用；Webhook URL 不會回讀，亦不會存入瀏覽器。", [
    enabled.node, failureEnabled.node, failureLookback.node, failureThreshold.node, failureSamples.node,
    stuckEnabled.node, stuckMinutes.node, quotaEnabled.node, quotaPercent.node,
    rateLimitEnabled.node, rateLimitSamples.node, loginRiskEnabled.node, loginRiskEvents.node, budgetEnabled.node,
    cooldown.node, webhookEnabled.node, webhookUrl.node, clearUrl.node, webhookStatus, limits,
  ], async () => {
    const url = webhookUrl.input.value.trim();
    if (url && clearUrl.input.checked) throw new Error("請勿同時輸入新 URL 與勾選清除。");
    if (clearUrl.input.checked && webhookEnabled.input.checked) throw new Error("請先停用 Webhook，才能清除已設定的 URL。");
    const body: AdminOpAlertSettingsBody = {
      enabled: enabled.input.checked,
      failure_enabled: failureEnabled.input.checked,
      failure_lookback_minutes: opsInteger(failureLookback.input, "失敗率回看區間", 1, 10080),
      failure_threshold_percent: opsInteger(failureThreshold.input, "失敗率門檻", 1, 100),
      failure_min_samples: opsInteger(failureSamples.input, "最少完成樣本數", 1, 100000),
      stuck_enabled: stuckEnabled.input.checked,
      stuck_minutes: opsInteger(stuckMinutes.input, "工作停滯門檻", 1, 10080),
      quota_enabled: quotaEnabled.input.checked,
      quota_percent: opsInteger(quotaPercent.input, "額度警示比例", 1, 100),
      rate_limit_enabled: rateLimitEnabled.input.checked,
      rate_limit_min_samples: opsInteger(rateLimitSamples.input, "API 限流最少拒絕次數", 1, 100000),
      login_risk_enabled: loginRiskEnabled.input.checked,
      login_risk_min_events: opsInteger(loginRiskEvents.input, "高風險登入最少事件數", 1, 1000),
      budget_enabled: budgetEnabled.input.checked,
      cooldown_minutes: opsInteger(cooldown.input, "再次提醒間隔", 1, 10080),
      webhook_enabled: webhookEnabled.input.checked,
    };
    if (url) body.webhook_url = url;
    else if (clearUrl.input.checked) body.webhook_url = "";
    if (body.webhook_enabled && !url && !settings.webhook_url_configured) throw new Error("啟用 Webhook 前請先設定公開 HTTPS URL。");
    await api("/api/admin/alerts/settings", { method: "PUT", body });
    return true;
  });
}

async function openBackupSettings() {
  if (!can("backups.write")) return;
  const settings = await api("/api/admin/backups/settings");
  const enabled = checkboxField("enabled", "啟用每日排程備份", settings.enabled);
  const daily = inputField("daily_utc", `每日執行時間（${timeLabel()}，24 小時制）`, window.VidoraTime.daily(settings.daily_utc), { type: "time", required: true, help: "儲存時轉回 UTC；同一 UTC 日期僅會執行一次，重啟後不會重複建立。" });
  const retain = inputField("retain_count", "保留份數", settings.retain_count, { type: "number", min: 1, max: 50, step: 1, required: true, help: "保留 1–50 份已完成的備份；失敗紀錄另外保留最近 20 筆，不會擠掉可復原的備份。" });
  const maxGib = settings.max_archive_bytes / 1024 ** 3;
  const maximum = inputField("max_archive_gib", "單一備份大小上限（GiB）", Number(maxGib.toFixed(4)), { type: "number", min: 1 / 1024, max: 100, step: "any", required: true, help: "1 MiB–100 GiB。開始前先估算大小及磁碟空間，超限會顯示原因。" });
  const consistency = element("p", "inline-note", settings.consistency || "伺服器寫入活動整合後才提供一致性保證。");
  const media = element("p", "inline-note", settings.media_notice || "本機媒體備份範圍請參考部署設定。");
  const restore = element("p", "inline-note", settings.restore_guidance || "可在備份清單執行安全線上還原，或停止服務後使用離線 CLI；請另行保存加密與工作階段密鑰。");
  showEditor("備份設定", "備份預設停用。啟用後由伺服器維護執行緒依 UTC 每日排程；手動備份仍可在清單頁建立。", [
    enabled.node, daily.node, retain.node, maximum.node, consistency, media, restore,
  ], async () => {
    const time = window.VidoraTime.daily(daily.input.value.trim(), true);
    if (!time) throw new Error("每日執行時間須為 HH:MM（24 小時制）。");
    const gib = Number(maximum.input.value);
    const maxBytes = Math.round(gib * 1024 ** 3);
    if (!Number.isFinite(gib) || !Number.isSafeInteger(maxBytes) || maxBytes < 1024 ** 2 || maxBytes > 100 * 1024 ** 3) {
      throw new Error("備份大小上限須介於 1 MiB 與 100 GiB 之間。");
    }
    await api("/api/admin/backups/settings", { method: "PUT", body: {
      enabled: enabled.input.checked,
      daily_utc: time,
      retain_count: opsInteger(retain.input, "保留份數", 1, 50),
      max_archive_bytes: maxBytes,
    } });
    return true;
  });
}

function openBackupUploadModal() {
  if (!can("backups.write")) return;
  const file = inputField("backup_file", "選擇備份封存檔案 (.vdb)", "", {
    type: "file",
    accept: ".vdb",
    required: true,
    help: "支援以 SQLCipher 與 AES-256-GCM 封裝之 .vdb 備份檔。上傳後系統會立即驗證雜湊與完整性。",
  });
  const note = element("p", "inline-note", "伺服器將以目前部署之 VIDORA_DATABASE_KEY 驗證封存完整性與密鑰相符性，通過後登錄至備份清單。上傳過程不影響既有服務運作。");

  showEditor("上傳備份檔案", "上傳已存在的 .vdb 加密備份封存檔。伺服器會串流接收並自動驗證。", [file.node, note], async () => {
    const input = file.input as HTMLInputElement;
    const selected = requireArchiveFile(input.files && input.files[0]);
    let response;
    try {
      response = await fetch("/api/admin/backups/upload", {
        method: "POST",
        credentials: "same-origin",
        cache: "no-store",
        headers: {
          "Content-Type": "application/octet-stream",
          "Accept": "application/json",
        },
        body: selected,
      });
    } catch {
      throw new Error("無法連線到伺服器上傳備份檔，請檢查網路後重試。");
    }
    let payload: AdminApiPayload | null = null;
    const isJSON = (response.headers.get("content-type") || "").includes("application/json");
    if (isJSON) {
      try { payload = await response.json(); } catch {}
    }
    if (!response.ok) {
      const message = typeof payload?.error === "string" ? payload.error : `上傳失敗（HTTP ${response.status}）`;
      throw new Error(message);
    }
    return "備份檔上傳成功並完成驗證。";
  }, {
    saveLabel: "確認上傳",
    busyLabel: "正在上傳並驗證…",
    successMessage: "備份檔上傳成功並完成驗證。",
  });
}

function openRestoreModal(backup: AdminOpBackupRow) {
  if (!can("backups.write")) return;
  const warning = element("p", "inline-note warning", "警告：線上還原將覆蓋目前的資料庫與本機媒體檔案！系統會在還原前自動建立復原點（restore-rollback-*）。若有正在處理中的背景工作（如轉錄或對話），或屏障於 30 秒內無法取得，系統將拒絕還原以防止資料不一致。若還原中途服務停止，下次啟動會自動復原被覆蓋的檔案。");
  const info = element("p", "inline-note", `準備還原之備份 ID：${backup.id} · 大小：${bytes(backup.size_bytes)} · 建立時間：${opsUnixDate(backup.created_at)} ${timeLabel()}`);
  const confirmField = inputField("confirm", "請輸入 RESTORE 以確認還原", "", {
    required: true,
    placeholder: "RESTORE",
    autoComplete: "off",
    help: "請輸入大寫 RESTORE 才能執行還原操作。",
  });
  const ackField = checkboxField("acknowledge_separate_secrets", "我了解資料庫與環境密鑰／AI API 金鑰各自獨立管理", false);

  showEditor("線上還原備份", "將系統安全還原至此備份封存點。此操作將覆蓋現有資料庫與媒體檔案。", [
    warning, info, confirmField.node, ackField.node,
  ], async () => {
    if (!await confirmAndRestore(backup.id, confirmField.input.value, Boolean(ackField.input.checked))) return false;
    return "系統已成功還原至指定備份。";
  }, {
    saveLabel: "執行線上還原",
    busyLabel: "正在還原…",
    successMessage: "系統已成功還原至指定備份。",
  });
}

function openPricingEditor(price: AdminOpPricingRow | null = null) {
  if (!can("pricing.write")) return;
  const service = inputField("service_id", "服務 ID", price?.service_id || "", {
    required: true, maxLength: 160, disabled: Boolean(price), autoComplete: "off",
    help: price ? "服務 ID 與模型是價格識別鍵，編輯時不可變更；如需變更請刪除後新增。" : "必須與 AI 服務的識別碼完全相符，區分大小寫。",
  });
  const model = inputField("model", "模型 ID", price?.model || "", {
    required: true, maxLength: 160, disabled: Boolean(price), autoComplete: "off",
    help: "必須與供應商模型名稱完全相符；不做模糊比對或預設回退。",
  });
  const input = inputField("input_usd_per_million", "每百萬輸入 Token 單價（USD）", price?.input_usd_per_million ?? "", {
    required: true, maxLength: 32, autoComplete: "off", help: "非負十進位字串，最多 6 位小數，最大 1,000,000,000。",
  });
  const output = inputField("output_usd_per_million", "每百萬輸出 Token 單價（USD）", price?.output_usd_per_million ?? "", {
    required: true, maxLength: 32, autoComplete: "off", help: "非負十進位字串，最多 6 位小數，最大 1,000,000,000。",
  });
  input.input.inputMode = "decimal";
  output.input.inputMode = "decimal";
  const note = element("p", "inline-note", "價格變更只影響後續請求；既有估算保留寫入當下快照，不會追溯重算。刪除單價可能讓未來請求變成未知成本，未知不會當作零。");
  showEditor(price ? "編輯模型單價" : "新增模型單價", "輸入與輸出 Token 分開計價，單位皆為每百萬 Token 的 USD。", [
    service.node, model.node, input.node, output.node, note,
  ], async () => {
    const body: AdminOpPricingBody = {
      service_id: service.input.value.trim(), model: model.input.value.trim(),
      input_usd_per_million: opsDecimal(input.input, "輸入單價"),
      output_usd_per_million: opsDecimal(output.input, "輸出單價"),
    };
    await api(price ? `/api/admin/pricing/${encodeURIComponent(price.id)}` : "/api/admin/pricing", {
      method: price ? "PUT" : "POST", body,
    });
    return true;
  });
}

async function openBudgetEditor() {
  if (!can("budgets.write")) return;
  const data = await api("/api/admin/budgets");
  const global = inputField("global_usd", "全站月預算（USD）", data.global_usd ?? "", {
    maxLength: 32, autoComplete: "off", placeholder: "未設定（不產生全站預算警示）",
    help: "留白代表不設定；非負十進位字串，最多 6 位小數。全站預算不會阻擋任何推論。",
  });
  global.input.inputMode = "decimal";
  const warn = inputField("warn_percent", "警示比例（%）", data.warn_percent ?? "80", {
    type: "number", min: 0, max: 100, step: 0.000001, required: true,
    help: "估算達到月預算的此比例時產生警示；僅告警，永不阻擋推論。",
  });
  const owners = Object.entries(data.per_owner_usd || {}).sort(([a], [b]) => a.localeCompare(b)).map(([owner, amount]) => `${owner}=${amount}`).join("\n");
  const perOwner = opsTextArea("per_owner_usd", "每位使用者的月預算", owners, {
    rows: 8, placeholder: "user@example.com=50\nanother@example.com=100.5",
    help: "每行「電子郵件=USD 金額」；留白代表不設定。最多 10,000 位。儲存會以此清單完整取代現有個人預算。",
  });
  const note = element("p", "inline-note", "幣別固定 USD，執行方式固定為 warn_only；這些是估算警示，不是供應商帳單，也不會改變既有的每月 AI 請求次數配額。成本未知或待完成時會標示涵蓋不完整。");
  showEditor("編輯月預算", "設定全站與每位使用者在 UTC 月份的估算金額門檻。", [
    global.node, warn.node, perOwner.node, note,
  ], async () => {
    await api("/api/admin/budgets", { method: "PUT", body: {
      currency: "USD",
      global_usd: opsDecimal(global.input, "全站月預算", { allowBlank: true }),
      per_owner_usd: opsOwnerBudgets(perOwner.input),
      warn_percent: opsDecimal(warn.input, "警示比例", { maximum: 100 }),
      enforcement: "warn_only",
    } });
    return true;
  });
}

async function createBackup() {
  if (!can("backups.write") || !adminState.authorized || adminState.backupRunning) return;
  await runAction($admin<HTMLButtonElement>("#createButton"), {
    title: "立即建立備份？",
    message: "開始前會檢查預估大小與磁碟空間。建立快照後在背景壓縮加密；支援硬連結的檔案系統上，網站可照常使用。S3 物件與部署密鑰不包含在內，請另行保存原始 VIDORA_DATABASE_KEY。" ,
    path: "/api/admin/backups",
    method: "POST",
    body: {},
    success: (result) => result.backup?.status === "complete" ? "備份已建立並完成。" : "備份已開始，完成後會自動更新狀態。",
  });
}

// —— 完整匯出／完整匯入精靈 ——
// 「完整匯出」把資料庫、影片與所有使用者資料（加密 .vdb）連同一份「環境設定與
// 密鑰」清單一起交給管理員；清單只在下載當下即時產生，伺服器不會保存。
// 「完整匯入」以「上傳→比對密鑰→驗證→完整覆蓋還原」四步，把匯出的資料帶回系統。

const MANIFEST_STATUS_LABELS: Record<string, [string, string]> = {
  set: ["已設定", "ok"],
  missing: ["未設定", "error"],
  not_in_manifest: ["清單未含", "warning"],
};
const MANIFEST_KEK_LABELS: Record<string, [string, string]> = {
  match: ["金鑰相符", "ok"],
  mismatch: ["金鑰不符", "error"],
  missing: ["金鑰未設定", "error"],
  absent: ["清單未含驗證標記", "warning"],
};

// requireArchiveFile applies the shared .vdb upload rules with one wording for
// every upload entry point.
function requireArchiveFile(selected: File | null | undefined): File {
  if (!selected) throw new Error("請選擇欲上傳的 .vdb 備份檔案。");
  if (!selected.name.toLowerCase().endsWith(".vdb")) throw new Error("僅支援 .vdb 格式之備份檔案。");
  if (selected.size <= 0) throw new Error("備份檔案不可為空。");
  return selected;
}

// confirmAndRestore runs the shared restore ritual for every restore entry
// point: the typed confirmation, the separate-secrets acknowledgement, one
// final confirmation dialog, then the online full restore.
async function confirmAndRestore(id: string, confirmValue: string, acknowledged: boolean): Promise<boolean> {
  if (confirmValue.trim() !== "RESTORE") throw new Error("請輸入大寫 RESTORE 以確認執行還原。");
  if (!acknowledged) throw new Error("請勾選確認已了解密鑰獨立管理事項。");
  const confirmed = await askConfirm("確定要完整覆蓋還原？",
    `將以備份 ${id} 覆蓋目前系統資料庫與媒體檔案。還原期間所有讀寫將短暫暫停，此操作無法中途取消。`,
    "確認執行還原", true);
  if (!confirmed) return false;
  await api(`/api/admin/backups/${encodeURIComponent(id)}/restore`, {
    method: "POST",
    body: { confirm: "RESTORE", acknowledge_separate_secrets: true },
  });
  return true;
}

// opsWizardDialog builds the dialog shell; the caller shows it only after the
// step content is complete, so an open wizard is always fully rendered.
function opsWizardDialog(id: string, title: string, description: string) {
  const dialog = element("dialog", "gdrive-progress-dialog ops-wizard-dialog");
  dialog.id = id;
  dialog.setAttribute("aria-label", title);
  const heading = element("div", "dialog-heading");
  const close = button("×", () => closeAdminDialog(dialog), "icon-button");
  close.setAttribute("aria-label", "關閉視窗");
  heading.append(element("h2", "", title), close);
  const body = element("div", "dialog-body");
  body.append(element("p", "dialog-description", description));
  const footer = element("div", "dialog-footer");
  footer.append(button("關閉視窗", () => closeAdminDialog(dialog), "button secondary"));
  dialog.append(heading, body, footer);
  dialog.addEventListener("close", () => {
    adminState.dialogOpeners.delete(dialog);
    dialog.remove();
  });
  document.body.append(dialog);
  return { dialog, body };
}

function opsWizardStep(heading: string, description: string) {
  const step = element("div", "ops-wizard-step");
  step.append(element("h3", "", heading), element("p", "inline-note", description));
  return step;
}

function opsWizardStatus(id: string) {
  const status = element("p", "inline-note");
  status.id = id;
  status.textContent = "尚未完成。";
  return status;
}

// opsWizardAction runs one wizard step with a busy state and per-step status;
// failures land in the step's status line instead of a page-level toast.
function opsWizardAction(status: HTMLElement, run: () => Promise<string>) {
  return async (event: MouseEvent) => {
    const trigger = event.currentTarget as HTMLButtonElement;
    if (trigger.disabled) return;
    trigger.disabled = true;
    status.className = "inline-note";
    status.textContent = "處理中…";
    try {
      status.textContent = await run();
      status.className = "inline-note";
    } catch (error) {
      status.textContent = (error as Error).message;
      status.className = "inline-note field-error";
    } finally {
      trigger.disabled = false;
    }
  };
}

function opsWizardSelect(id: string, label: string, help = "") {
  const node = element("div", "form-field");
  const labelNode = element("label", "", label);
  labelNode.htmlFor = id;
  const select = element("select");
  select.id = id;
  node.append(labelNode, select);
  if (help) node.append(element("p", "field-help", help));
  return { node, select };
}

function opsWizardFile(id: string, label: string, accept: string) {
  const node = element("div", "form-field");
  const labelNode = element("label", "", label);
  labelNode.htmlFor = id;
  const input = element("input");
  input.type = "file";
  input.id = id;
  input.accept = accept;
  node.append(labelNode, input);
  return { node, input };
}

async function opsWizardBackups(): Promise<AdminOpBackupRow[]> {
  const data = listPayload(await api("/api/admin/backups?limit=50"));
  return data.items as unknown as AdminOpBackupRow[];
}

function opsWizardFill(select: HTMLSelectElement, items: AdminOpBackupRow[], chosen = "") {
  const usable = items.filter((row) => row.status === "complete");
  select.replaceChildren();
  if (!usable.length) {
    const option = element("option", "", "尚無可用備份");
    option.value = "";
    select.append(option);
    select.disabled = true;
    return;
  }
  select.disabled = false;
  for (const row of usable) {
    const option = element("option", "", `${opsUnixDate(row.created_at ?? null)} ${timeLabel()} · ${bytes(row.size_bytes ?? null)} · ${row.id}`);
    option.value = row.id;
    select.append(option);
  }
  if (chosen && usable.some((row) => row.id === chosen)) select.value = chosen;
}

// opsWizardWaitBackup follows one running backup until it settles; it gives up
// quietly when the wizard is closed first.
async function opsWizardWaitBackup(dialog: HTMLDialogElement, id: string, status: HTMLElement): Promise<AdminOpBackupRow | null> {
  for (let attempt = 0; attempt < 900; attempt++) {
    if (!dialog.isConnected) return null;
    const items = await opsWizardBackups();
    const row = items.find((item) => item.id === id) || null;
    if (!row || row.status !== "running") return row;
    status.textContent = "備份進行中，完成後自動更新…";
    await new Promise((resolve) => setTimeout(resolve, 2000));
  }
  return null;
}

function opsWizardAnchor(url: string, filename: string) {
  const link = element("a");
  link.href = url;
  link.download = filename;
  document.body.append(link);
  link.click();
  link.remove();
}

// opsWizardDownloadManifest fetches the secrets manifest and hands it over as
// a browser download; the bytes never touch server storage or this page's DOM.
async function opsWizardDownloadManifest() {
  const response = await fetch("/api/admin/backups/secrets-manifest", {
    method: "POST",
    credentials: "same-origin",
    cache: "no-store",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify({ confirm: "EXPORT" }),
  });
  if (!response.ok) {
    let message = `匯出失敗（HTTP ${response.status}）`;
    try {
      const payload = await response.json() as { error?: string };
      if (payload && typeof payload.error === "string") message = payload.error;
    } catch { /* keep the status message */ }
    throw new Error(message);
  }
  const blob = await response.blob();
  const url = URL.createObjectURL(blob);
  opsWizardAnchor(url, "vidora-secrets.json");
  setTimeout(() => URL.revokeObjectURL(url), 60000);
}

async function openFullExportWizard() {
  if (!can("backups.write") || !adminState.authorized) return;
  if (document.getElementById("exportWizardDialog")) return;
  const { dialog, body } = opsWizardDialog("exportWizardDialog", "完整匯出",
    "把所有資料帶到另一台機器：加密 .vdb（資料庫＋影片＋所有使用者資料設定）＋一份「環境設定與密鑰」清單。依序完成四個步驟；兩個檔案都要妥善保存，密鑰清單是明文，請離線保存。");
  let storageMode = "";
  try {
    const settings = await api("/api/admin/backups/settings") as unknown as { storage_mode?: string };
    storageMode = String(settings.storage_mode || "");
  } catch { /* the wizard still works without the mode hint */ }

  const picker = opsWizardSelect("wizardExportBackup", "要用哪份備份匯出？");
  const step1 = opsWizardStep("步驟 1：建立或選擇備份", "可直接建立一份新備份，或沿用下方清單中已完成的備份。備份在背景執行，完成後此視窗會自動更新。");
  const status1 = opsWizardStatus("wizardExportCreateStatus");
  const create = button("立即建立備份", opsWizardAction(status1, async () => {
    const result = await api("/api/admin/backups", { method: "POST", body: {} }) as unknown as { backup?: AdminOpBackupRow };
    const started = result.backup;
    if (!started) throw new Error("備份未啟動，請稍後再試。");
    await loadSection();
    const finished = await opsWizardWaitBackup(dialog, started.id, status1);
    opsWizardFill(picker.select, await opsWizardBackups(), started.id);
    if (!finished) return "備份仍在進行，可稍後重新開啟精靈繼續。";
    return finished.status === "complete" ? `備份 ${finished.id} 已完成，可在步驟 2 下載。` : `備份未成功：${finished.error || finished.status}`;
  }), "button secondary small");
  step1.append(picker.node, create, status1);

  const step2 = opsWizardStep("步驟 2：下載 .vdb 備份檔",
    `內容包含 SQLCipher 資料庫（所有帳號、設定、字幕、筆記與提問）與本機媒體影片。${storageMode === "s3" ? "注意：S3 儲存模式的物件不在 .vdb 內，請另行備份 S3 物件。" : ""}`);
  const status2 = opsWizardStatus("wizardExportDownloadStatus");
  const download = button("下載 .vdb 備份檔", opsWizardAction(status2, async () => {
    const id = picker.select.value;
    if (!id) throw new Error("請先在步驟 1 建立或選擇一份可用備份。");
    opsWizardAnchor(`/api/admin/backups/${encodeURIComponent(id)}/download`, `vidora-${id}.vdb`);
    return `已開始下載 ${id}。`;
  }), "button secondary small");
  step2.append(download, status2);

  const step3 = opsWizardStep("步驟 3：下載環境設定與密鑰清單",
    "清單（vidora-secrets.json）包含 VIDORA_DATABASE_KEY、VIDORA_KEY_ENCRYPTION_KEY 等環境設定與密鑰的明文，讓新機器能完整還原。伺服器只在下載當下產生，不會保存。");
  const confirmWord = inputField("wizard_export_confirm", "請輸入 EXPORT 以確認下載密鑰清單", "", {
    required: true, placeholder: "EXPORT", autoComplete: "off",
    help: "此檔案包含明文密鑰，下載後請離線妥善保存，勿提交到版本控制或上傳到公開位置。",
  });
  const status3 = opsWizardStatus("wizardExportManifestStatus");
  const downloadManifest = button("下載環境設定與密鑰清單", opsWizardAction(status3, async () => {
    if (confirmWord.input.value.trim() !== "EXPORT") throw new Error("請輸入大寫 EXPORT 以確認下載密鑰清單。");
    await opsWizardDownloadManifest();
    return "已開始下載 vidora-secrets.json（含明文密鑰，請妥善保存）。";
  }), "button secondary small");
  step3.append(confirmWord.node, downloadManifest, status3);

  const step4 = opsWizardStep("步驟 4：完成清單",
    "抵達新機器後：先設定密鑰清單中的環境變數 → 啟動服務（schema 自動建立）→ 用「完整匯入」上傳 .vdb、比對密鑰、驗證並還原。請確認 .vdb 與 vidora-secrets.json 都已離線保存；遺失 VIDORA_DATABASE_KEY 將使資料庫與備份完全無法讀取。S3 儲存模式的物件不在 .vdb 內，需另行備份與還原。");

  body.append(step1, step2, step3, step4);
  opsWizardFill(picker.select, await opsWizardBackups().catch(() => []));
  showDialog(dialog);
}

async function openFullImportWizard() {
  if (!can("backups.write") || !adminState.authorized) return;
  if (document.getElementById("importWizardDialog")) return;
  const { dialog, body } = opsWizardDialog("importWizardDialog", "完整匯入",
    "把「完整匯出」的資料完整帶回系統：上傳 .vdb →（選用）比對環境設定與密鑰清單 → 驗證 → 輸入 RESTORE 執行完整覆蓋還原。還原會取代目前的資料庫與本機媒體，並先自動建立復原點。");
  const picker = opsWizardSelect("wizardImportBackup", "目標備份",
    "上傳後自動帶入；步驟 3 驗證與步驟 4 還原都以此份備份為準。");
  const refresh = async (chosen = "") => opsWizardFill(picker.select, await opsWizardBackups(), chosen);
  await refresh().catch(() => undefined);

  const file = opsWizardFile("wizardImportArchive", "備份封存檔（.vdb）", ".vdb");
  const status1 = opsWizardStatus("wizardImportUploadStatus");
  const upload = button("上傳並登錄", opsWizardAction(status1, async () => {
    const selected = requireArchiveFile(file.input.files && file.input.files[0]);
    const response = await fetch("/api/admin/backups/upload", {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: { "Content-Type": "application/octet-stream", Accept: "application/json" },
      body: selected,
    });
    let payload: { error?: string; backup?: AdminOpBackupRow } | null = null;
    if ((response.headers.get("content-type") || "").includes("application/json")) {
      try { payload = await response.json() as { error?: string; backup?: AdminOpBackupRow }; } catch { /* status governs */ }
    }
    if (!response.ok) throw new Error((payload && payload.error) || `上傳失敗（HTTP ${response.status}）`);
    await loadSection();
    await refresh(payload && payload.backup ? payload.backup.id : "");
    return `備份檔已上傳並通過驗證${payload && payload.backup ? `（${payload.backup.id}）` : ""}。`;
  }), "button secondary small");
  const step1 = opsWizardStep("步驟 1：上傳 .vdb 備份檔",
    "伺服器會串流接收並以目前部署的 VIDORA_DATABASE_KEY 驗證封存完整性與密鑰相符性；上傳過程不影響現有資料。");
  step1.append(file.node, upload, status1);

  const manifestFile = opsWizardFile("wizardImportManifest", "環境設定與密鑰清單（選用，vidora-secrets.json）", ".json,application/json");
  const status2 = opsWizardStatus("wizardImportCheckStatus");
  const resultBox = element("div", "ops-wizard-result");
  const check = button("比對目前環境", opsWizardAction(status2, async () => {
    const selected = manifestFile.input.files && manifestFile.input.files[0];
    if (!selected) throw new Error("請選擇匯出時取得的 vidora-secrets.json。");
    let manifest: AdminApiBody;
    try {
      manifest = JSON.parse(await selected.text()) as AdminApiBody;
    } catch {
      throw new Error("清單不是有效的 JSON 檔，請選擇匯出時取得的 vidora-secrets.json。");
    }
    const result = await api("/api/admin/backups/secrets-manifest/check", { method: "POST", body: manifest }) as unknown as AdminOpManifestCheck;
    resultBox.replaceChildren();
    const kekLabels: [string, string] = MANIFEST_KEK_LABELS[result.kek_check] || [result.kek_check, "muted"];
    resultBox.append(element("span", "", "金鑰加密金鑰（kek_check）"), badge(kekLabels[0], kekLabels[1]));
    for (const entry of result.required) {
      const labels: [string, string] = MANIFEST_STATUS_LABELS[entry.status] || [entry.status, "muted"];
      resultBox.append(element("span", "", `必要金鑰 ${entry.name}`), badge(labels[0], labels[1]));
    }
    for (const entry of result.keys) {
      const labels: [string, string] = MANIFEST_STATUS_LABELS[entry.status] || [entry.status, "muted"];
      resultBox.append(element("span", "", entry.name), badge(labels[0], labels[1]));
    }
    if (result.extra_keys.length) {
      resultBox.append(element("p", "inline-note", `目前環境另有清單未含的設定：${result.extra_keys.join("、")}`));
    }
    if (result.warning) resultBox.append(element("p", "inline-note", result.warning));
    return result.ok ? "比對完成：環境與清單一致，可繼續驗證與還原。" : "比對完成：有項目未設定或清單未含，請先在部署環境補齊後再重新比對。";
  }), "button secondary small");
  const step2 = opsWizardStep("步驟 2：（選用）比對環境設定與密鑰清單",
    "以匯出的清單比對目前部署環境：逐項顯示已設定／未設定（不比對、不回顯任何密鑰值），並以 kek_check 驗證 VIDORA_KEY_ENCRYPTION_KEY 是否相符。比對只在記憶體進行，清單不會保存。");
  step2.append(manifestFile.node, check, status2, resultBox);

  const status3 = opsWizardStatus("wizardImportValidateStatus");
  const validate = button("驗證備份完整性", opsWizardAction(status3, async () => {
    const id = picker.select.value;
    if (!id) throw new Error("請先在步驟 1 上傳，或選擇一份可用備份。");
    const result = await api(`/api/admin/backups/${encodeURIComponent(id)}/validate`, { method: "POST", body: {} }) as unknown as AdminActionResult;
    await loadSection();
    await refresh(id);
    return result.backup && result.backup.status === "complete" ? "備份驗證通過。" : "備份驗證失敗，已標示為無效。";
  }), "button secondary small");
  const step3 = opsWizardStep("步驟 3：驗證備份完整性",
    "驗證會檢查整份 .vdb 的認證標記、雜湊、資料庫結構與 SQLCipher 完整性；錯誤金鑰、損壞或舊明碼 ZIP 均會拒絕。");
  step3.append(validate, status3);

  const confirmField = inputField("wizard_restore_confirm", "請輸入 RESTORE 以確認完整覆蓋還原", "", {
    required: true, placeholder: "RESTORE", autoComplete: "off",
    help: "還原會以目標備份取代目前的資料庫與本機媒體檔案，並先自動建立復原點（restore-rollback-*）。",
  });
  const ackField = checkboxField("wizard_restore_ack", "我了解資料庫與環境密鑰／AI API 金鑰各自獨立管理", false);
  const status4 = opsWizardStatus("wizardImportRestoreStatus");
  const restore = button("執行完整還原", opsWizardAction(status4, async () => {
    const id = picker.select.value;
    if (!id) throw new Error("請先在步驟 1 上傳，或選擇一份可用備份。");
    if (!await confirmAndRestore(id, confirmField.input.value, Boolean(ackField.input.checked))) return "已取消還原。";
    await loadSection();
    await refresh(id);
    return "系統已完整還原至指定備份。";
  }), "button text small subtle-danger");
  const step4 = opsWizardStep("步驟 4：完整覆蓋還原",
    "以步驟 3 驗證過的目標備份整份取代目前系統。若中途服務停止，下次啟動會自動回滾未完成的還原。");
  step4.append(confirmField.node, ackField.node, restore, status4);

  body.append(picker.node, step1, step2, step3, step4);
  showDialog(dialog);
}
