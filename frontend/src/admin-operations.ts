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
function opsAlertKind(value: string) {
  return (OPERATIONS_ALERT_KINDS as Record<string, string>)[value] || value || "—";
}

function opsSeverity(value: string) {
  return badge(...(((OPERATIONS_SEVERITIES as Record<string, [string, string]>)[value] || [value || "未知", "muted"]) as [string, string]));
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
  const notes: Record<string, string> = {
    alerts: "通知會保留於後台，Webhook 為選用功能。URL 不會回讀，簽章密鑰由部署環境設定；Webhook 採 at-least-once 傳遞，接收端請以 Idempotency-Key 去重。唯讀角色只會看見遮蔽後的內容。",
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
  if (section === "pricing") panel.append(panelHeading("手動單價", "完全匹配的服務 ID＋模型優先於自動目錄，適合覆寫特定服務的價格。"));
  panel.append(opsToolbar(data, actions));
  if (!data.items.length) {
    const messages: Record<string, [string, string]> = {
      alerts: ["目前沒有符合條件的通知", "系統會依設定定期檢查失敗率、停滯工作、請求配額與月預算；調整篩選條件或稍後重新整理。"],
      pricing: ["尚未設定手動模型單價", "未匹配手動單價時會使用自動價格目錄；也可使用「新增模型單價」覆寫特定服務與模型。"],
    };
    panel.append(emptyState(...messages[section]));
  } else if (section === "alerts") {
    panel.append(table(["嚴重度 / 類型", "通知內容", "條件狀態", "更新時間", "Webhook", "操作"],
      data.items.map(opsAlertRow), "異常通知"));
  } else {
    panel.append(table(["服務 / 模型", "輸入單價", "輸出單價", "最後更新（UTC）", "操作"],
      data.items.map(opsPricingRow), "模型單價"));
  }
  panel.append(renderPagination(section, data));
  root.append(panel);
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
