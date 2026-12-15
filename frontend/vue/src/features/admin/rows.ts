/**
 * List row builders (W12/W13) — pure ports of the legacy row renderers so
 * per-role action visibility and cell copy are directly assertable:
 * - users/services/keys/usage/errors/audit/jobs rows: admin.ts:1875-1980
 * - activity row: admin.ts:1854-1873
 * - alert/backup/pricing rows: admin-operations.ts:299-360
 *
 * Every handler reference is injected (`*RowHandlers`), so a component or a
 * test decides what "編輯 / 測試連線 / 撤銷登入…" do; the rules for *who*
 * sees each action stay here (M01/M02/M03/M08).
 */
import {
  activityOwner,
  activitySeconds,
  activitySource,
  activityType,
  alertKindLabel,
  backupStatusLabel,
  backupStorageLines,
  bytes,
  detailText,
  duration,
  kindLabel,
  loginMismatchReasons,
  number,
  opsRate,
  opsUnixDate,
  opsUsd,
  protocolLabel,
  serviceCallLimits,
  severityLabel,
  sourceLabel,
  statusBadgeLabel,
  watchReporting,
  type AdminClock,
} from "./format";
import { actionGroup, badge, cellLines, type AdminActionModel, type AdminBadgeModel, type AdminCellModel, type AdminLinesCellModel, type AdminRowModel } from "./rowModel";
import { canManageUser, canView } from "./sections";
import type {
  AdminActivityRow,
  AdminAlertRow,
  AdminAuditRow,
  AdminBackupRow,
  AdminErrorRow,
  AdminJobRow,
  AdminKeyRow,
  AdminLimitsDocument,
  AdminPricingRow,
  AdminServiceRow,
  AdminUsageRow,
  AdminUserRow,
} from "./types";

function statusBadge(status: string): AdminBadgeModel {
  const [label, tone] = statusBadgeLabel(status);
  return badge(label, tone as AdminBadgeModel["tone"]);
}

function toneOf(value: string): AdminBadgeModel["tone"] {
  return value as AdminBadgeModel["tone"];
}

/* ── users (admin.ts:1878-1903) ──────────────────────────────────────── */

export interface UserRowHandlers {
  edit(user: AdminUserRow): void;
  showActivity(email: string): void;
  manageShares(user: AdminUserRow): void;
  revokeSessions(user: AdminUserRow): void;
}

export interface UserRowContext {
  clock: AdminClock;
  sessionRole: string;
  sessionEmail: string | null;
  capabilities: readonly string[];
}

export function userRow(user: AdminUserRow, ctx: UserRowContext, handlers: UserRowHandlers): AdminRowModel {
  const session = { authenticated: true, adminRole: ctx.sessionRole, adminCapabilities: [...ctx.capabilities], email: ctx.sessionEmail };
  const identityCell: AdminCellModel = {
    kind: "lines",
    primary: user.displayName || user.email,
    secondary: `${user.email}\n${sourceLabel(user.source)}`,
  };
  const accessBadges: AdminBadgeModel[] = [badge(user.enabled ? "已啟用" : "已停用", user.enabled ? "ok" : "muted")];
  if (user.adminRole || user.isAdmin) {
    const roleLabel = ({ admin: "完整管理員", operator: "營運管理", viewer: "唯讀檢視" } as Record<string, string>)[user.adminRole] || "完整管理員";
    accessBadges.push(badge(roleLabel, "teal"));
  }
  accessBadges.push(badge(({ admin: "產品管理員", user: "使用者", guest: "訪客" } as Record<string, string>)[user.membershipRole] || "使用者", "muted"));

  const manage = canManageUser(session, user);
  const actions: AdminCellModel = manage
    ? actionGroup(
      { label: "編輯", run: () => handlers.edit(user) },
      canView(session, "activity") ? { label: "活動紀錄", run: () => handlers.showActivity(user.email) } : null,
      ctx.sessionRole === "admin" ? { label: "管理分享", run: () => handlers.manageShares(user) } : null,
      {
        label: "撤銷登入",
        tone: "subtle-danger",
        run: () => handlers.revokeSessions(user),
      },
    )
    : { kind: "text", text: "唯讀" };

  return {
    key: user.email,
    cells: [
      identityCell,
      { kind: "badges", badges: accessBadges },
      { kind: "quota", used: user.monthUsed, limit: user.monthlyLimit },
      { kind: "text", text: number(user.videoCount) },
      { kind: "text", text: ctx.clock.format(user.lastLoginAt) },
      actions,
    ],
  };
}

export const USER_HEADERS = ["使用者", "存取權限", "每月 AI 額度", "影片", "最近登入（UTC）", "操作"];

/* ── services (admin.ts:1905-1920) ───────────────────────────────────── */

export interface ServiceRowHandlers {
  edit(service: AdminServiceRow, clone: boolean): void;
  test(service: AdminServiceRow): void;
  testTranscription(service: AdminServiceRow): void;
  remove(service: AdminServiceRow): void;
}

export interface ServiceRowContext {
  capabilities: readonly string[];
  limitsDocument?: AdminLimitsDocument;
}

export function serviceRow(service: AdminServiceRow, ctx: ServiceRowContext, handlers: ServiceRowHandlers): AdminRowModel {
  const stateBadges: AdminBadgeModel[] = [];
  if (service.effective) stateBadges.push(badge("目前生效", "ok"));
  else if (!service.enabled) stateBadges.push(badge("已停用"));
  else if (!service.keyAvailable) stateBadges.push(badge("金鑰不可用", "warning"));
  else stateBadges.push(badge("待命"));
  if (service.isDefault) stateBadges.push(badge("預設", "teal"));

  const writable = ctx.capabilities.includes("services.write");
  const actions: AdminCellModel = writable
    ? actionGroup(
      {
        label: service.readOnly ? "建立自訂設定" : "編輯",
        run: () => handlers.edit(service, Boolean(service.readOnly)),
      },
      { label: "測試連線", run: () => handlers.test(service) },
      service.kind === "transcription" ? { label: "測試轉錄", run: () => handlers.testTranscription(service) } : null,
      !service.readOnly ? { label: "刪除", tone: "subtle-danger", run: () => handlers.remove(service) } : null,
    )
    : { kind: "text", text: "唯讀" };

  return {
    key: service.id,
    cells: [
      cellLines(service.name, service.baseUrl),
      cellLines(kindLabel(service.kind), `${service.model} · ${protocolLabel(service.protocol)}`),
      { kind: "lines", primary: service.keyId || "未綁定", secondary: service.keyAvailable ? "金鑰可用" : "金鑰未設定或已停用", monoSecondary: true },
      { kind: "badges", badges: stateBadges, note: serviceCallLimits(service, ctx.limitsDocument) },
      { kind: "badges", badges: [badge(service.readOnly ? "環境 · 唯讀" : sourceLabel(service.source), service.readOnly ? "muted" : "teal")] },
      actions,
    ],
  };
}

export const SERVICE_HEADERS = ["服務 / 端點", "類型 / 模型", "金鑰綁定", "目前狀態", "來源", "操作"];

/* ── keys (admin.ts:1922-1936) — masked only, never read back (M03) ───── */

export interface KeyRowHandlers {
  edit(key: AdminKeyRow): void;
  remove(key: AdminKeyRow): void;
}

export function keyRow(key: AdminKeyRow, handlers: KeyRowHandlers): AdminRowModel {
  const actions: AdminCellModel = key.readOnly
    ? { kind: "text", text: "請於部署環境變更" }
    : actionGroup(
      { label: "編輯 / 輪替", run: () => handlers.edit(key) },
      { label: "刪除", tone: "subtle-danger", run: () => handlers.remove(key) },
    );
  return {
    key: key.id,
    cells: [
      cellLines(key.name, key.readOnly ? "環境設定 · 唯讀" : "AES-GCM 加密儲存"),
      // M03: only the masked tail + fingerprint; the secret never returns.
      { kind: "lines", primary: key.masked || "僅顯示狀態", secondary: key.fingerprint ? `指紋 ${key.fingerprint}` : "未提供指紋", monoSecondary: true },
      { kind: "badges", badges: [badge(key.enabled ? "已啟用" : "已停用 / 未設定", key.enabled ? "ok" : "muted")] },
      { kind: "text", text: number(key.serviceCount) },
      { kind: "text", text: "" },
      actions,
    ],
  };
}

export const KEY_HEADERS = ["金鑰名稱", "遮罩 / 指紋", "狀態", "服務綁定", "最後使用（UTC）", "操作"];

/** Fill the clock-dependent column after construction (keeps rows pure). */
export function fillKeyLastUsed(row: AdminRowModel, key: AdminKeyRow, clock: AdminClock): void {
  row.cells[4] = { kind: "text", text: clock.format(key.lastUsedAt) };
}

/* ── usage rows (admin.ts:1938-1949) ─────────────────────────────────── */

export interface UsageRowHandlers {
  show(row: AdminUsageRow): void;
}

export function usageRow(row: AdminUsageRow, clock: AdminClock, handlers: UsageRowHandlers): AdminRowModel {
  return {
    key: row.id,
    cells: [
      cellLines(row.owner, clock.format(row.createdAt)),
      cellLines(row.serviceName || row.serviceId || "未指定服務", `${kindLabel(row.kind)} · ${row.model || "未提供模型"}`),
      { kind: "text", text: row.operation },
      { kind: "badges", badges: [statusBadge(row.status)] },
      // X28: "—" for unknown token counts (number()).
      { kind: "text", text: `${number(row.inputTokens)} / ${number(row.outputTokens)}` },
      { kind: "text", text: duration(row.durationMs) },
      actionGroup({ label: "檢視", run: () => handlers.show(row) }),
    ],
  };
}

export const USAGE_HEADERS = ["使用者 / 時間（UTC）", "服務 / 模型", "操作", "結果", "Token（輸入 / 輸出）", "耗時", "詳情"];

/* ── errors (admin.ts:1951-1960) ─────────────────────────────────────── */

export interface ErrorRowHandlers {
  show(row: AdminErrorRow): void;
  toggleResolved(row: AdminErrorRow): void;
}

export function errorRow(row: AdminErrorRow, ctx: { clock: AdminClock; capabilities: readonly string[] }, handlers: ErrorRowHandlers): AdminRowModel {
  const writable = ctx.capabilities.includes("errors.write");
  return {
    key: row.id,
    cells: [
      { kind: "text", text: row.message || "未提供摘要", summary: true },
      cellLines(sourceLabel(row.source), row.operation),
      { kind: "text", text: row.owner || "—" },
      { kind: "badges", badges: [badge(row.resolved ? "已處理" : "待處理", row.resolved ? "ok" : "warning")] },
      { kind: "text", text: ctx.clock.format(row.createdAt) },
      actionGroup(
        { label: "詳情", run: () => handlers.show(row) },
        writable ? { label: row.resolved ? "重新開啟" : "標記已處理", run: () => handlers.toggleResolved(row) } : null,
      ),
    ],
  };
}

export const ERROR_HEADERS = ["錯誤摘要", "來源 / 操作", "使用者", "處理狀態", "發生時間（UTC）", "操作"];

/* ── audit (admin.ts:1962-1969) — read-only, exports leave a record ───── */

export interface AuditRowHandlers {
  show(row: AdminAuditRow): void;
}

export function auditRow(row: AdminAuditRow, clock: AdminClock, handlers: AuditRowHandlers): AdminRowModel {
  return {
    key: row.id,
    cells: [
      { kind: "text", text: row.actor || "—" },
      { kind: "text", text: row.action },
      { kind: "text", text: row.target || "—", mono: true },
      { kind: "text", text: detailText(row.detail), summary: true },
      { kind: "text", text: clock.format(row.createdAt) },
      actionGroup({ label: "檢視", run: () => handlers.show(row) }),
    ],
  };
}

export const AUDIT_HEADERS = ["執行者", "操作", "對象", "摘要", "時間（UTC）", "詳情"];

/* ── jobs (admin.ts:1971-1980) ───────────────────────────────────────── */

export interface JobRowHandlers {
  show(job: AdminJobRow): void;
  cancel(job: AdminJobRow): void;
  retry(job: AdminJobRow): void;
}

export function jobRow(job: AdminJobRow, ctx: { clock: AdminClock; capabilities: readonly string[] }, handlers: JobRowHandlers): AdminRowModel {
  const writable = ctx.capabilities.includes("jobs.write");
  const percent = job.progress !== null && Number.isFinite(Number(job.progress))
    ? Math.max(0, Math.min(100, Number(job.progress)))
    : null;
  return {
    key: job.id,
    cells: [
      cellLines(job.videoTitle || "未提供影片標題", job.owner),
      cellLines(kindLabel(job.kind), job.id, true),
      {
        kind: "progress",
        badge: statusBadge(job.status),
        percent,
        step: job.step,
        note: percent === null ? undefined : `${number(percent)}%${job.step ? ` · ${job.step}` : ""}`,
      },
      { kind: "text", text: number(job.attempt) },
      { kind: "text", text: ctx.clock.format(job.updatedAt) },
      actionGroup(
        { label: "詳情 / 日誌", run: () => handlers.show(job) },
        writable && ["queued", "running"].includes(job.status)
          ? { label: "取消", tone: "subtle-danger", run: () => handlers.cancel(job) }
          : null,
        writable && ["failed", "cancelled"].includes(job.status)
          ? { label: "重試", run: () => handlers.retry(job) }
          : null,
      ),
    ],
  };
}

export const JOB_HEADERS = ["影片 / 擁有者", "工作", "狀態 / 進度", "嘗試次數", "更新時間（UTC）", "操作"];

/* ── activity (admin.ts:1854-1873) ───────────────────────────────────── */

export interface ActivityRowHandlers {
  show(row: AdminActivityRow): void;
  showOwnerActivity(owner: string): void;
}

export function activityRow(row: AdminActivityRow, clock: AdminClock, now: number, handlers: ActivityRowHandlers): AdminRowModel {
  const activityCell: AdminLinesCellModel = row.type === "watch"
    ? cellLines("播放影片", row.videoTitle || row.videoId)
    : row.type === "login"
      ? cellLines(`${row.deviceType || "登入"} · ${row.device?.browser || "未知瀏覽器"} · ${row.ipAddress || "—"}`, row.videoTitle || row.videoId)
      : row.type === "web" || row.type === "api"
        ? cellLines(row.action || "—", row.videoTitle || row.target)
        : cellLines(row.operation || kindLabel(row.kind), row.videoTitle || row.videoId);
  if (row.type === "ai" && row.question) {
    activityCell.summary = true;
    activityCell.secondary = row.question.slice(0, 120) + (row.question.length > 120 ? "…" : "");
  }

  const resultBadges: AdminBadgeModel[] = [statusBadge(row.status)];
  let note: string | undefined;
  if (row.type === "watch") {
    note = `觀看 ${activitySeconds(row.watchSeconds)} · 位置 ${activitySeconds(row.position)} / ${activitySeconds(row.duration)}`;
  } else if (row.type === "web" || row.type === "api") {
    note = `${activitySource(row.source)} · HTTP ${row.statusCode ?? "—"}`;
  } else if (row.type === "ai") {
    note = row.kind === "retrieval" ? "未呼叫模型 · 不計 AI 用量" : `${row.model || "—"} · ${duration(row.durationMs)}`;
  } else if (row.reason) {
    note = row.reason;
  }
  if (row.type === "watch" && watchReporting(row, now).startsWith("回報中斷")) resultBadges.push(badge("回報中斷", "muted"));
  if (row.type === "login" && loginMismatchReasons(row).length) resultBadges.push(badge("裝置訊號矛盾", "warning"));

  return {
    key: row.id,
    cells: [
      { kind: "text", text: clock.format(row.updatedAt) },
      cellLines(activityOwner(row), activityType(row.type)),
      activityCell,
      { kind: "badges", badges: resultBadges, note },
      actionGroup(
        { label: "詳情", run: () => handlers.show(row) },
        row.viewerType === "account" ? { label: "使用者紀錄", run: () => handlers.showOwnerActivity(row.owner) } : null,
      ),
    ],
  };
}

export const ACTIVITY_HEADERS = ["最後更新（UTC）", "使用者 / 類型", "活動 / 影片", "結果 / 進度", "操作"];

/* ── alerts (admin-operations.ts:299-345) ─────────────────────────────── */

export interface AlertRowHandlers {
  show(alert: AdminAlertRow): void;
  acknowledge(alert: AdminAlertRow): void;
}

export function alertRow(alert: AdminAlertRow, ctx: { clock: AdminClock; capabilities: readonly string[] }, handlers: AlertRowHandlers): AdminRowModel {
  const [severityText, severityTone] = severityLabel(alert.severity);
  const stateBadges: AdminBadgeModel[] = [
    alert.active ? badge("異常中", "warning") : badge("已恢復", "ok"),
  ];
  if (alert.acknowledgedAt) stateBadges.push(badge("已確認", "ok"));
  else stateBadges.push(badge("待確認"));
  const canAck = !alert.acknowledgedAt && ctx.capabilities.includes("alerts.ack");
  return {
    key: alert.id,
    cells: [
      { kind: "badges", badges: [badge(severityText, toneOf(severityTone)), badge(alertKindLabel(alert.kind))] },
      { kind: "lines", primary: alert.title || "—", secondary: alert.message || "" },
      { kind: "badges", badges: stateBadges },
      cellLines(`${ctx.clock.format(alert.updatedAt)} ${ctx.clock.label()}`, `發生 ${number(alert.occurrences)} 次 · 建立 ${ctx.clock.format(alert.createdAt)}`),
      { kind: "lines", primary: alert.webhookState || "—", secondary: alert.deliveryError || "", monoSecondary: true },
      actionGroup(
        { label: "詳情", run: () => handlers.show(alert) },
        canAck ? { label: "確認", run: () => handlers.acknowledge(alert) } : null,
      ),
    ],
  };
}

export const ALERT_HEADERS = ["嚴重度 / 類型", "通知內容", "條件狀態", "更新時間", "Webhook", "操作"];

/* ── backups (admin-operations.ts:346-386) ────────────────────────────── */

export interface BackupRowHandlers {
  validate(backup: AdminBackupRow): void;
  restore(backup: AdminBackupRow): void;
  remove(backup: AdminBackupRow): void;
}

export function backupRow(
  backup: AdminBackupRow,
  ctx: { clock: AdminClock; capabilities: readonly string[]; backupRunning: boolean },
  handlers: BackupRowHandlers,
): AdminRowModel {
  const [statusText, statusTone] = backupStatusLabel(backup.status);
  const [storageMain, storageNote] = backupStorageLines(backup.storageMode);
  const canWrite = ctx.capabilities.includes("backups.write");
  const canRead = ctx.capabilities.includes("backups.read");
  const actions: Array<AdminActionModel | null> = [
    canWrite && ["complete", "invalid"].includes(backup.status)
      ? { label: "驗證", run: () => handlers.validate(backup) }
      : null,
    canRead && backup.status === "complete"
      ? {
        label: "下載",
        href: `/api/admin/backups/${encodeURIComponent(backup.id)}/download`,
        download: true,
        ariaLabel: `下載備份 ${backup.id}`,
      }
      : null,
    canWrite && backup.status === "complete"
      ? { label: "還原", tone: "subtle-danger", run: () => handlers.restore(backup) }
      : null,
    canWrite && backup.status !== "running"
      ? { label: "刪除", tone: "subtle-danger", run: () => handlers.remove(backup) }
      : null,
  ];
  // While a backup runs every action is disabled (admin-operations.ts:377-384).
  const cell = actionGroup(...actions);
  if (ctx.backupRunning && cell.kind === "actions") {
    for (const action of cell.actions) action.disabled = true;
  }
  return {
    key: backup.id,
    cells: [
      { kind: "lines", primary: `${opsUnixDate(backup.createdAt, ctx.clock)} ${ctx.clock.label()}`, badges: [badge(statusText, toneOf(statusTone))] },
      { kind: "lines", primary: bytes(backup.sizeBytes), secondary: backup.error ? `${backup.sha256 || "尚未產生雜湊"}\n${backup.error}` : (backup.sha256 || "尚未產生雜湊"), monoSecondary: true },
      cellLines(storageMain, storageNote),
      { kind: "text", text: opsUnixDate(backup.finishedAt, ctx.clock) },
      cell,
    ],
  };
}

export const BACKUP_HEADERS = ["建立時間 / 狀態", "大小 / SHA-256", "儲存方式", "完成時間（UTC）", "操作"];

/* ── pricing (admin-operations.ts:388-410) ────────────────────────────── */

export interface PricingRowHandlers {
  edit(price: AdminPricingRow): void;
  remove(price: AdminPricingRow): void;
}

export function pricingRow(price: AdminPricingRow, ctx: { clock: AdminClock; capabilities: readonly string[] }, handlers: PricingRowHandlers): AdminRowModel {
  const writable = ctx.capabilities.includes("pricing.write");
  return {
    key: price.id,
    cells: [
      cellLines(price.serviceId, price.model),
      { kind: "lines", primary: opsUsd(price.inputUsdPerMillion), secondary: "每百萬輸入 Token", monoSecondary: true },
      { kind: "lines", primary: opsUsd(price.outputUsdPerMillion), secondary: "每百萬輸出 Token", monoSecondary: true },
      cellLines(ctx.clock.format(price.updatedAt), price.updatedAt ? ctx.clock.label() : "尚未提供"),
      actionGroup(
        writable ? { label: "編輯", run: () => handlers.edit(price) } : null,
        writable ? { label: "刪除", tone: "subtle-danger", run: () => handlers.remove(price) } : null,
      ),
    ],
  };
}

export const PRICING_HEADERS = ["服務 / 模型", "輸入單價", "輸出單價", "最後更新（UTC）", "操作"];

/** Quality report rows (admin-operations.ts:596-604). */
export function qualityRowCells(
  item: {
    serviceName: string | null;
    serviceId: string | null;
    model: string | null;
    kind: string;
    successes: number | null;
    failures: number | null;
    successRate: number | null;
    latencySamples: number | null;
    invalidDurations: number | null;
    averageMs: number | null;
    p95Ms: number | null;
  },
): AdminCellModel[] {
  return [
    cellLines(item.serviceName || item.serviceId, `${item.serviceId || "—"} · ${item.model || "—"}`),
    { kind: "text", text: kindLabel(item.kind) },
    { kind: "text", text: `${number(item.successes)} / ${number(item.failures)}` },
    { kind: "lines", primary: opsRate(item.successRate), secondary: "成功數 ÷ 完成嘗試", monoSecondary: true },
    {
      kind: "lines",
      primary: number(item.latencySamples),
      secondary: item.invalidDurations ? `排除 ${number(item.invalidDurations)} 筆無效耗時` : "",
    },
    { kind: "text", text: duration(item.averageMs) },
    { kind: "text", text: duration(item.p95Ms) },
  ];
}

export function costsOwnerRowCells(owner: {
  owner: string;
  requests: number | null;
  known: number | null;
  unknown: number | null;
  pending: number | null;
  estimatedUsd: string | null;
  estimateComplete: boolean;
  budget?: { budgetUsd: string | null; exceeded: boolean; reached: boolean; coverageIncomplete?: boolean } | null;
}): AdminCellModel[] {
  const budgetBadges: AdminBadgeModel[] = [];
  if (!owner.budget || owner.budget.budgetUsd === null) budgetBadges.push(badge("未設定預算"));
  else if (owner.budget.exceeded) budgetBadges.push(badge("已達預算", "error"));
  else if (owner.budget.reached) budgetBadges.push(badge("已達門檻", "warning"));
  else budgetBadges.push(badge("預算內", "ok"));
  if (owner.budget?.coverageIncomplete) budgetBadges.push(badge("成本涵蓋不完整", "warning"));
  return [
    { kind: "text", text: owner.owner },
    { kind: "text", text: number(owner.requests) },
    { kind: "text", text: `${number(owner.known)} / ${number(owner.unknown)} / ${number(owner.pending)}` },
    // X28/M05: an unknown cost renders "—", never US$ 0.
    { kind: "lines", primary: opsUsd(owner.estimatedUsd), secondary: owner.estimateComplete ? "估算完整" : "成本涵蓋不完整", monoSecondary: true },
    { kind: "badges", badges: budgetBadges },
  ];
}

export const QUALITY_HEADERS = ["服務 / 模型", "類型", "成功 / 失敗", "成功率", "延遲樣本", "平均延遲", "P95 延遲"];
export const COSTS_OWNER_HEADERS = ["使用者", "請求", "已定價 / 未知 / 待完成", "估算（USD）", "預算狀態"];
