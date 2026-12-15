/**
 * Admin display formatting and label maps (W12/W13).
 *
 * Every string and rule mirrors the legacy helpers verbatim:
 * - number/bytes/duration/utcDate/timeHeading: admin.ts:1035-1065
 * - kindLabel/sourceLabel/protocolLabel: admin.ts:1067-1085
 * - activity helpers + login signal display: admin.ts:1770-1836
 * - operations money/rate/unix-time helpers: admin-operations.ts:196-208
 * - model rate-limit catalog matching mirrors internal/limits
 *   (admin.ts:2428-2508) — the editor preview must agree with the Go side.
 *
 * X28: `number()` renders "—" for null/undefined/blank and never substitutes
 * 0; `opsUsd()` keeps the server's decimal string (no float round-trip).
 */
import { parseLoginSignalsString, type AdminActivityRow,  type AdminJsonValue, type AdminLimitsDocument, type AdminLimitsEntry, type AdminLimitsModel, type AdminLoginSignals, type AdminServiceRow } from "./types";

/** Time display surface injected by the timezone service (useTimezone). */
export interface AdminClock {
  format(value: unknown): string;
  label(): string;
}

/** admin.ts:1035-1037 — unknown values stay "—" (X28). */
export function number(value: unknown): string {
  return value === null || value === undefined || value === "" || !Number.isFinite(Number(value))
    ? "—"
    : Number(value).toLocaleString("zh-TW");
}

/** admin.ts:1050-1057. */
export function bytes(value: unknown): string {
  if (value === null || value === undefined || !Number.isFinite(Number(value))) return "—";
  const amount = Math.max(0, Number(value));
  for (const [size, unit] of ([[1024 ** 4, "TB"], [1024 ** 3, "GB"], [1024 ** 2, "MB"], [1024, "KB"]] as [number, string][])) {
    if (amount >= size) return `${(amount / size).toFixed(1)} ${unit}`;
  }
  return `${number(amount)} B`;
}

/** admin.ts:1059-1062. */
export function duration(value: unknown): string {
  if (value === null || value === undefined || !Number.isFinite(Number(value))) return "—";
  return Number(value) >= 1000 ? `${(Number(value) / 1000).toFixed(2)} 秒` : `${number(value)} 毫秒`;
}

/** admin.ts:1080-1085 — headings carrying a time meaning swap UTC for the display zone. */
export function timeHeading(value: string, clock: AdminClock): string {
  return /時間|登入|最後使用|最後更新|最後檢查|操作完成|首次建立|下次嘗試/.test(value)
    ? value.replace("（UTC）", `（${clock.label()}）`)
    : value;
}

const KIND_LABELS: Record<string, string> = {
  chat: "對話",
  retrieval: "字幕檢索（未呼叫模型）",
  transcription: "語音轉錄",
  process: "完整處理",
  translate: "翻譯",
  summary: "摘要",
  transcribe: "語音轉錄",
  download: "影片下載",
  embed_captions: "內嵌字幕",
  export_captions: "字幕輸出",
  tts: "朗讀合成",
  search: "網頁搜尋",
};

/** admin.ts:1067-1069. */
export function kindLabel(value: string): string {
  return KIND_LABELS[value] || value || "—";
}

const SOURCE_LABELS: Record<string, string> = {
  environment: "環境設定",
  database: "後台設定",
  ai: "AI 請求",
  job: "背景工作",
  http: "HTTP",
  "reading-tts": "朗讀 TTS",
  "reading-client": "朗讀前端",
};

/** admin.ts:1071-1073. */
export function sourceLabel(value: string): string {
  return SOURCE_LABELS[value] || value || "—";
}

export const PROTOCOL_CHOICES: [string, string][] = [
  ["auto", "自動偵測"],
  ["openai", "OpenAI"],
  ["gemini", "Gemini"],
  ["openai_compatible", "OpenAI 相容"],
];

/** admin.ts:1077-1079. */
export function protocolLabel(value: string): string {
  return Object.fromEntries(PROTOCOL_CHOICES)[value || "auto"] || value;
}

/** admin.ts:1753-1755. */
export function activityType(type: string): string {
  return ({ watch: "觀看紀錄", login: "登入紀錄", ai: "AI 使用紀錄", web: "網頁操作", api: "AI 工具操作" } as Record<string, string>)[type] || "未知活動";
}

/** Where an operation row came from: the workspace, /api/v1 or MCP. */
export function activitySource(source: string | null): string {
  return ({ web: "網頁", api: "REST API", mcp: "MCP" } as Record<string, string>)[source || ""] || source || "—";
}

/** admin.ts:1757-1759 — anonymous/unknown viewers are never re-identified (M07). */
export function activityOwner(row: Pick<AdminActivityRow, "viewerType" | "owner">): string {
  return row.viewerType === "anonymous" ? "匿名訪客" : row.viewerType === "unknown" ? "未知使用者" : row.owner || "未知使用者";
}

/** admin.ts:1761-1764. */
export function activitySeconds(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return "—";
  const seconds = Math.max(0, Math.floor(value));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}

/** admin.ts:1830-1833 — a stale "playing" row is flagged, never re-counted. */
export function watchReporting(row: Pick<AdminActivityRow, "status" | "updatedAt">, now: number): string {
  return row.status === "playing" && now - Date.parse(row.updatedAt) > 60000
    ? "回報中斷（最後回報為播放中，不代表仍在觀看）"
    : "以最後收到的事件為準";
}

const MISMATCH_LABELS: Record<string, string> = {
  mobile_hint_vs_ua: "宣稱行動裝置但 UA 是桌面系統",
  desktop_hint_vs_ua: "宣稱桌面但 UA 是 iPhone",
  model_vs_platform: "硬體型號與宣稱平台矛盾",
};

/** admin.ts:1810-1818 — device_signals may arrive as a JSON string on old rows. */
export function loginSignals(row: Pick<AdminActivityRow, "deviceSignals">): AdminLoginSignals {
  if (!row.deviceSignals) return {};
  if (typeof row.deviceSignals === "string") return parseLoginSignalsString(row.deviceSignals);
  return row.deviceSignals;
}

/** signalText strips Client Hint structured-header quotes (admin.ts:1821-1824). */
export function signalText(value: string | undefined): string {
  return (value || "").trim().replace(/^"(.*)"$/, "$1").trim();
}

/** admin.ts:1826-1829. */
export function loginMismatchReasons(row: Pick<AdminActivityRow, "deviceSignals">): string[] {
  const reasons = loginSignals(row).mismatch || [];
  return reasons.map((reason) => MISMATCH_LABELS[reason] || reason);
}

/** admin.ts:2088-2090. */
export function detailText(value: AdminJsonValue | undefined): string {
  if (value === null || value === undefined || value === "") return "—";
  return typeof value === "object" ? JSON.stringify(value, null, 2) : String(value);
}

/** admin-operations.ts:202-204 — the server decimal string is displayed as-is. */
export function opsUsd(value: unknown): string {
  if (value === null || value === undefined || value === "") return "—";
  return `US$ ${String(value)}`;
}

/** admin-operations.ts:206-209. */
export function opsRate(value: unknown): string {
  if (value === null || value === undefined || value === "" || !Number.isFinite(Number(value))) return "—";
  return `${(Number(value) * 100).toFixed(1)}%`;
}

/** admin-operations.ts:196-201 — backup timestamps are Unix seconds. */
export function opsUnixDate(value: unknown, clock: AdminClock): string {
  if (value === null || value === undefined || value === "") return "—";
  const seconds = Number(value);
  if (!Number.isFinite(seconds)) return "時間未提供";
  return clock.format(new Date(seconds * 1000).toISOString());
}

/** admin-operations.ts:281-283 (alert kinds) / :283-285 (severities) / :286-288 (backups). */
export const ALERT_KIND_LABELS: Record<string, string> = {
  failure: "AI 失敗率",
  stuck: "工作停滯",
  quota: "請求額度",
  budget: "月預算",
  diagnostic: "診斷來源",
};

export function alertKindLabel(value: string): string {
  return ALERT_KIND_LABELS[value] || value || "—";
}

export const SEVERITY_LABELS: Record<string, [string, string]> = {
  info: ["資訊", "muted"],
  warning: ["警告", "warning"],
  critical: ["嚴重", "error"],
};

export function severityLabel(value: string): [string, string] {
  return SEVERITY_LABELS[value] || [value || "未知", "muted"];
}

/** admin.ts:975-986 statusBadge. */
export const STATUS_BADGE_LABELS: Record<string, [string, string]> = {
  running: ["進行中", "teal"],
  success: ["成功", "ok"],
  error: ["失敗", "error"],
  blocked: ["已阻擋", "warning"],
  playing: ["播放中", "teal"],
  paused: ["已暫停", "muted"],
  ended: ["已結束", "ok"],
  retrieval: ["字幕檢索", "ok"],
  queued: ["排隊中", "warning"],
  completed: ["已完成", "ok"],
  failed: ["失敗", "error"],
  cancelled: ["已取消", "muted"],
  ok: ["正常", "ok"],
  warning: ["需要留意", "warning"],
};

export function statusBadgeLabel(status: string): [string, string] {
  return STATUS_BADGE_LABELS[status] || [status || "未知", "muted"];
}

export const BACKUP_STATUS_LABELS: Record<string, [string, string]> = {
  running: ["進行中", "teal"],
  complete: ["可用", "ok"],
  failed: ["失敗", "error"],
  invalid: ["驗證失敗", "warning"],
};

export function backupStatusLabel(value: string): [string, string] {
  return BACKUP_STATUS_LABELS[value] || [value || "未知", "muted"];
}

export const UPDATE_BUSY_PHASES: ReadonlySet<string> = new Set([
  "checking", "updating", "restarting",
]);

/** admin-updates.ts:26-43. */
export const UPDATE_PHASE_LABELS: Record<string, [string, string]> = {
  idle: ["尚未檢查", "muted"],
  checking: ["正在下載並檢查", "teal"],
  current: ["已是最新版", "ok"],
  available: ["有可用更新", "warning"],
  updating: ["正在更新", "teal"],
  restarting: ["等待新版啟動", "teal"],
  succeeded: ["更新完成", "ok"],
  rolled_back: ["已切回舊容器", "warning"],
  failed: ["更新失敗", "error"],
  unavailable: ["更新服務未就緒", "warning"],
};

/** admin-operations.ts:325-327 — S3 backups exclude object storage. */
export function backupStorageLines(mode: string | null): [string, string] {
  return mode === "s3"
    ? ["S3（物件需另行備份）", "不含 S3 物件"]
    : ["本機", "SQLCipher＋本機媒體"];
}

/** admin.ts:3033-3042 gdriveByteLabel. */
export function gdriveByteLabel(value: number | null): string {
  const amount = Math.max(0, Number(value ?? 0) || 0);
  if (amount < 1024) return `${amount} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let size = amount / 1024;
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024;
    unit += 1;
  }
  return `${size.toFixed(1)} ${units[unit]}`;
}

/** admin.ts:1696-1708 quotaCell math (percent capped, 0-limit treated as full). */
export function quotaPercent(used: number | null, limit: number | null): number | null {
  if (limit === null || used === null || !Number.isFinite(used) || !Number.isFinite(limit)) return null;
  if (limit === 0) return 100;
  return Math.max(0, Math.min(100, (used / limit) * 100));
}

/* ── model rate-limit catalog matching (mirrors internal/limits) ──────── */

/** admin.ts:2428-2447 — classic wildcard walk anchored to the whole name. */
export function limitsMatchPattern(pattern: string, name: string): boolean {
  const p = pattern.trim().toLowerCase();
  const n = name.trim().toLowerCase();
  if (!p) return false;
  let star = -1;
  let mark = 0;
  let i = 0;
  let j = 0;
  while (j < n.length) {
    if (i < p.length && p[i] === n[j]) {
      i += 1;
      j += 1;
    } else if (i < p.length && p[i] === "*") {
      star = i;
      mark = j;
      i += 1;
    } else if (star >= 0) {
      mark += 1;
      i = star + 1;
      j = mark;
    } else {
      return false;
    }
  }
  while (i < p.length && p[i] === "*") i += 1;
  return i === p.length;
}

/** admin.ts:2449-2451. */
export function limitsPatternScore(pattern: string): number {
  return [...pattern].filter((rune) => rune !== "*").length;
}

export interface ResolvedLimits {
  model: AdminLimitsModel;
  entry: AdminLimitsEntry;
}

/**
 * admin.ts:2453-2484 resolveLimitsEntry — exact model id wins, then the most
 * specific matching pattern; a kind-narrowed entry wins ties. An entry may
 * exist with all-null figures ("原廠未公布").
 */
export function resolveLimitsEntry(
  document: AdminLimitsDocument | undefined,
  modelName: string,
  kind: string,
  reference: string,
): ResolvedLimits | null {
  if (!document) return null;
  const separator = reference.indexOf(":");
  if (separator <= 0 || separator === reference.length - 1 || reference.indexOf(":", separator + 1) >= 0) return null;
  const providerID = reference.slice(0, separator);
  const tierID = reference.slice(separator + 1);
  const provider = document.providers.find((item) => item.id === providerID);
  if (!provider || !provider.tiers.some((tier) => tier.id === tierID)) return null;
  let best: AdminLimitsModel | null = null;
  let bestScore = -1;
  let bestKindMatch = false;
  for (const model of provider.models) {
    if (model.kind && kind && model.kind !== kind) continue;
    if (model.id.toLowerCase() === modelName.trim().toLowerCase()) {
      best = model;
      break;
    }
    for (const pattern of model.match || []) {
      if (!limitsMatchPattern(pattern, modelName)) continue;
      const score = limitsPatternScore(pattern);
      const kindMatch = Boolean(model.kind) && model.kind === kind;
      if (score > bestScore || (score === bestScore && kindMatch && !bestKindMatch)) {
        best = model;
        bestScore = score;
        bestKindMatch = kindMatch;
      }
    }
  }
  if (!best) return null;
  const entry = best.limits[tierID];
  return entry ? { model: best, entry } : null;
}

/** admin.ts:2486-2495 — "供應商 — 等級" for a "provider:tier" reference. */
export function limitsTierLabel(reference: string, document: AdminLimitsDocument | undefined): string {
  const separator = reference.indexOf(":");
  if (document && separator > 0) {
    const provider = document.providers.find((item) => item.id === reference.slice(0, separator));
    const tier = provider?.tiers.find((item) => item.id === reference.slice(separator + 1));
    if (provider && tier) return `${provider.name} — ${tier.name}`;
  }
  return reference;
}

/** admin.ts:2497-2503 — all-null figures read as "未公布數值" (X28). */
export function limitsValueLabel(entry: AdminLimitsEntry): string {
  const parts: string[] = [];
  if (entry.rpm != null) parts.push(`RPM ${number(entry.rpm)}`);
  if (entry.tpm != null) parts.push(`TPM ${number(entry.tpm)}`);
  if (entry.rpd != null) parts.push(`RPD ${number(entry.rpd)}`);
  return parts.length ? parts.join(" · ") : "未公布數值";
}

/** admin.ts:2568-2573 — catalog URLs are data; non-http(s) degrade to text. */
export function limitsAnchorSafe(url: string): string | null {
  return /^https?:\/\//i.test(url) ? url : null;
}

/**
 * admin.ts:1584-1606 serviceCallLimits — retry/pacing summary beside today's
 * dispatch count. Pacing shows the effective figures (catalog tier first);
 * the RPD figure is advisory and never refuses calls.
 */
export function serviceCallLimits(
  service: AdminServiceRow,
  document: AdminLimitsDocument | undefined,
): string {
  const parts: string[] = [];
  const rpm = service.rpmEffective ?? service.rpm ?? 0;
  const tpm = service.tpmEffective ?? service.tpm ?? 0;
  const rpd = service.rpdEffective ?? service.rpd ?? 0;
  if (service.readOnly || service.retryCount === undefined) {
    parts.push("內建重試 · 不限速");
  } else {
    parts.push(`重試 ${number(service.retryCount)} 次／${number(service.retryWaitSeconds ?? 0)} 秒`);
    const pacing: string[] = [];
    if (rpm) pacing.push(`RPM ${number(rpm)}`);
    if (tpm) pacing.push(`TPM ${number(tpm)}`);
    if (rpd) pacing.push(`RPD ${number(rpd)}`);
    parts.push(pacing.length ? pacing.join(" · ") : "不限速");
    if (service.limitsTier) {
      const label = limitsTierLabel(service.limitsTier, document);
      parts.push(service.limitsSource === "catalog"
        ? `付費等級 ${label}`
        : `付費等級 ${label}（目錄無符合值，暫用自訂）`);
    }
  }
  if (service.backupId) parts.push(service.backupName ? `備援 ${service.backupName}` : "備援（已刪除）");
  let today = `今日 ${number(service.todayRequests ?? 0)} 次`;
  if (rpd && (service.todayRequests ?? 0) >= rpd) today += "（已達 RPD 額度，僅提醒）";
  parts.push(today);
  return parts.join(" · ");
}
