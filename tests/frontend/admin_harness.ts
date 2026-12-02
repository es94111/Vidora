/** Exercises the real administrator page in an installed Chromium browser, without npm dependencies. */
import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { setTimeout as sleep } from "node:timers/promises";

type AdminHarnessJsonValue = string | number | boolean | null | AdminHarnessJsonValue[] | AdminHarnessJsonObject;
interface AdminHarnessJsonObject { [key: string]: AdminHarnessJsonValue }
interface AdminHarnessRequestBody {
  [key: string]: AdminHarnessJsonValue | undefined;
  acknowledged?: boolean;
  webhook_url?: string;
  clear_webhook_url?: boolean;
  provider?: string;
  fallback_enabled?: boolean;
  kind?: string;
  secret?: AdminHarnessJsonValue;
  enabled?: boolean;
}
type AdminHarnessResponseData = object | string;
type AdminHarnessTableRow = {
  [key: string]: AdminHarnessJsonValue | undefined;
  id?: AdminHarnessJsonValue;
  email?: string;
  owner?: string;
  video_id?: string;
  resolved?: boolean;
  created_at?: AdminHarnessJsonValue;
  status?: string;
};
type AdminHarnessUsageRow = {
  video_id?: string;
  created_at: string;
  status?: string;
};
type AdminHarnessUsageGroup = {
  video_id: string;
  events: number;
  successes: number;
  errors: number;
  first_at: string;
  last_at: string;
  video_title: string | null;
};
type AdminHarnessActivityRecord = {
  id: string;
  type: string;
  owner: string;
  viewer_type: string;
  created_at: string;
  updated_at: string;
  status: string;
  video_id?: string;
  video_title?: string;
  share_id?: string;
  session_id?: string;
  position?: number;
  duration?: number;
  watch_seconds?: number;
  progress?: number;
  event_count?: number;
  ip_address?: string;
  device_type?: string;
  risk?: string;
  reason?: string;
  device?: { browser: string; version: string; os: string; device: string };
  device_fp?: string;
  device_signals?: { model?: string; platform?: string; platform_version?: string; arch?: string; bitness?: string; device_memory?: string; mobile?: string; hint_count?: number; tls?: string; ja4?: string; mismatch?: string[] };
  question?: string;
  snapshot_time_ms?: number;
  operation?: string;
  kind?: string;
  service_name?: string;
  model?: string;
  input_tokens?: number | null;
  output_tokens?: number | null;
  total_tokens?: number | null;
  duration_ms?: number;
};
type AdminHarnessWatchEvent = {
  id: string;
  sequence: number | null;
  created_at: string;
  received_at: string;
  event: string;
  position: number;
  duration: number;
  watch_seconds: number;
};
type AdminHarnessBackup = {
  id: string;
  status: string;
  created_at: number;
  finished_at: number | null;
  size_bytes: number;
  sha256: string;
  storage_mode: string;
  error: string;
  claim_until: number | null;
};
type AdminHarnessPriceRow = {
  id: string;
  service_id: string;
  model: string;
  input_usd_per_million: string;
  output_usd_per_million: string;
  updated_at: string;
};
type AdminHarnessSession = {
  authenticated: boolean;
  admin_role?: string;
  admin_capabilities?: string[] | string;
  email?: string;
};
type AdminHarnessFault = {
  path: string;
  method?: string;
  status?: number;
  type?: string;
  payload?: AdminHarnessResponseData;
};
type AdminHarnessRequestRecord = {
  path: string;
  url: URL;
  method: string | undefined;
  body?: AdminHarnessRequestBody;
  raw: Buffer;
  headers: NodeJS.Dict<string | string[]>;
};
type AdminHarnessCdpParams = Record<string, string | number | boolean>;
type AdminHarnessCdpExceptionDetails = { exception?: { description?: string }; text?: string };
type AdminHarnessCdpResult = {
  exceptionDetails?: AdminHarnessCdpExceptionDetails;
  result?: { value?: unknown };
};
type AdminHarnessCdpMessage = {
  id?: number;
  method?: string;
  error?: { message?: string };
  params?: { exceptionDetails: AdminHarnessCdpExceptionDetails };
  result: AdminHarnessCdpResult;
};
type AdminHarnessCdpPending = {
  resolve: (value: AdminHarnessCdpResult) => void;
  reject: (reason?: unknown) => void;
};
type AdminHarnessCdpTarget = { type: string; webSocketDebuggerUrl: string };
type AdminHarnessEditorValues = Record<string, string | number | boolean>;

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..");
// Packaging can leave a launcher behind that only starts when a snap or flatpak
// runtime is present, so each candidate must answer --version before it is used.
function runs(path: string) {
  if (!existsSync(path)) return false;
  const probe = spawnSync(path, ["--version"], { timeout: 15000, stdio: "ignore" });
  return probe.status === 0;
}
const browser = [
  process.env.VIDORA_TEST_BROWSER,
  process.env.PROGRAMFILES && join(process.env.PROGRAMFILES, "Google", "Chrome", "Application", "chrome.exe"),
  process.env["PROGRAMFILES(X86)"] && join(process.env["PROGRAMFILES(X86)"], "Microsoft", "Edge", "Application", "msedge.exe"),
  process.env.PROGRAMFILES && join(process.env.PROGRAMFILES, "Microsoft", "Edge", "Application", "msedge.exe"),
  "/usr/bin/chromium", "/usr/bin/chromium-browser", "/usr/bin/google-chrome", "/usr/bin/google-chrome-stable",
  "/usr/bin/microsoft-edge", "/snap/bin/chromium",
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
].find((path) => path && runs(path));
if (!browser) {
  console.log("ADMIN_BROWSER_UNAVAILABLE: set VIDORA_TEST_BROWSER to an installed Chromium browser");
  process.exit(0);
}
if (typeof WebSocket !== "function") {
  console.log("ADMIN_BROWSER_UNAVAILABLE: Node.js 22 or later is required for native WebSocket");
  process.exit(0);
}

const stamp = "2026-06-15T12:30:00Z";
const malicious = '<img src=x onerror="window.__injected=true">';
const activityQuestion = `${malicious}\n請完整說明以下程式：\n${"多行的原始提問不可截短或當成 HTML。\n".repeat(15)}`;
const READ_CAPABILITIES = ["overview.read", "users.read", "services.read", "usage.read", "errors.read", "audit.read", "jobs.read", "health.read", "alerts.read", "costs.read", "quality.read"];
const adminCapabilities = [...READ_CAPABILITIES, "users.write", "jobs.write", "errors.write", "alerts.ack", "logs.read", "exports.read", "services.write", "keys.read", "keys.write", "settings.read", "settings.write", "backups.read", "backups.write", "pricing.read", "pricing.write", "budgets.read", "budgets.write", "updates.read", "updates.write"];
const admin = { authenticated: true, admin_role: "admin", admin_capabilities: adminCapabilities, email: "admin@example.test" };
const operator = { authenticated: true, admin_role: "operator", admin_capabilities: [...READ_CAPABILITIES, "users.write", "jobs.write", "errors.write", "alerts.ack", "logs.read"], email: "operator@example.test" };
const viewer = { authenticated: true, admin_role: "viewer", admin_capabilities: [...READ_CAPABILITIES], email: "viewer@example.test" };
const users = [
  { email: "admin@example.test", display_name: "部署管理員", enabled: true, is_admin: true, source: "environment", monthly_limit: null, month_used: 2, video_count: 1, last_login_at: stamp, created_at: stamp },
  { email: "user+tag@example.test", display_name: malicious, enabled: true, is_admin: false, source: "database", monthly_limit: 10, month_used: 3, video_count: 2, last_login_at: stamp, created_at: stamp },
];
const keys = [
  { id: "key-1", name: "團隊金鑰", masked: "••••••••", fingerprint: "1234abcd", enabled: true, read_only: false, source: "database", service_count: 1, created_at: stamp, last_used_at: stamp },
  { id: "environment:chat", name: "環境對話金鑰", masked: "已設定", fingerprint: "", enabled: true, read_only: true, source: "environment", service_count: 0, created_at: "", last_used_at: null },
];
const services = [
  { id: "service-1", name: "主要對話", kind: "chat", base_url: "https://api.example.test/v1", model: "test-model", key_id: "key-1", backup_id: "service-2", backup_name: "備援對話", enabled: true, is_default: true, source: "database", read_only: false, key_available: true, effective: true, retry_count: 2, retry_wait_seconds: 15, rpm: 6, tpm: 50000, rpd: 10, today_requests: 12 },
  { id: "env-transcription", name: "環境轉錄", kind: "transcription", base_url: "https://voice.example.test/v1", model: "test-voice", key_id: "environment:chat", backup_id: "", backup_name: "", enabled: true, is_default: true, source: "environment", read_only: true, key_available: true, effective: true, today_requests: 3 },
  { id: "service-2", name: "備援對話", kind: "chat", base_url: "https://backup.example.test/v1", model: "backup-model", key_id: "key-1", backup_id: "", backup_name: "", enabled: true, is_default: false, source: "database", read_only: false, key_available: true, effective: false, retry_count: 3, retry_wait_seconds: 30, rpm: 0, tpm: 0, rpd: 0, today_requests: 0 },
];
const usageTitles: Record<string, string> = { "video-1": "測試影片", "video-2": "另一部影片" };
const usage = Array.from({ length: 28 }, (_, index) => ({
  id: `usage-${index}`, owner: index % 2 ? "admin@example.test" : "user+tag@example.test", service_id: "service-1", service_name: "主要對話", kind: "chat", model: "test-model", operation: "chat",
  video_id: index < 20 ? "video-1" : index < 26 ? "video-2" : index === 26 ? "video-3" : "", job_id: null, status: index === 1 ? "error" : "success",
  input_tokens: index === 0 ? null : 10, output_tokens: index === 0 ? null : 5, duration_ms: 1500, error: "", created_at: stamp,
}));
const activity: AdminHarnessActivityRecord[] = [
  { id: "watch-1", type: "watch", owner: "user+tag@example.test", viewer_type: "account", created_at: stamp, updated_at: stamp, status: "paused", video_id: "video-1", video_title: malicious, share_id: "", session_id: "watch-session-1", position: 45, duration: 120, watch_seconds: 30, progress: 37.5 },
  { id: "login-1", type: "login", owner: "admin@example.test", viewer_type: "account", created_at: stamp, updated_at: stamp, status: "success", ip_address: "203.0.113.10", device_type: "電腦", risk: "warning", reason: "", device: { browser: "Chrome", version: "120.0", os: "macOS", device: "電腦" }, device_fp: "fee5274ef17f907c8a476865b1718abd20f72d9cc472438931c256e3e3754b38", device_signals: { model: '""', platform: "macOS", platform_version: "27.2.0", arch: '"arm"', bitness: '"64"', device_memory: "8", mobile: "?0", hint_count: 5, tls: "", ja4: "t13d1516h2_8daaf6152771_b186095e22b6", mismatch: [] } },
  { id: "ai-1", type: "ai", owner: "anonymous", viewer_type: "anonymous", created_at: stamp, updated_at: stamp, status: "success", video_id: "video-1", video_title: "測試影片", share_id: "share-1", operation: "分享連結提問", kind: "chat", service_name: "主要對話", model: "activity-model", input_tokens: null, output_tokens: 15, total_tokens: null, duration_ms: 1200 },
];
activity[0].event_count = 101;
Object.assign(activity[2], { question: activityQuestion, snapshot_time_ms: 45000 });
activity.push(...Array.from({ length: 26 }, (_, index) => ({ ...activity[0], id: `watch-extra-${index}`, owner: "unknown", viewer_type: "unknown", video_title: "歷史觀看", event_count: 1 })));
const watchEvents: AdminHarnessWatchEvent[] = Array.from({ length: 101 }, (_, index) => ({
  id: `event-${index}`, sequence: index,
  created_at: new Date(Date.parse(stamp) + index * 15000).toISOString(),
  received_at: new Date(Date.parse(stamp) + 2000000).toISOString(),
  event: index === 0 ? "start" : index === 50 ? "seek" : index === 100 ? "ended" : "heartbeat",
  position: index, duration: 120, watch_seconds: index / 4,
}));
const errors = [{ id: "error-1", owner: "user+tag@example.test", source: "ai", operation: "chat", service_id: "service-1", job_id: null, video_id: "video-1", message: malicious, resolved: false, created_at: stamp }];
const audit = [{ id: "audit-1", actor: admin.email, action: "user.update", target: "user+tag@example.test", detail: { enabled: true }, created_at: stamp }];
const jobs = [
  { id: "job-1", video_id: "video-1", owner: "user+tag@example.test", video_title: "測試影片", kind: "process", status: "running", step: "transcription", progress: 40, attempt: 1, error: "", created_at: stamp, updated_at: stamp },
  { id: "job-2", video_id: "video-2", owner: "other@example.test", video_title: "另一部影片", kind: "process", status: "failed", step: "chat", progress: 50, attempt: 2, error: "服務暫時不可用", created_at: stamp, updated_at: stamp },
];
const logs = Array.from({ length: 102 }, (_, index) => ({ id: index + 1, level: "info", stage: "process", message: `日誌 ${index + 1}`, created_at: stamp }));
let loginRateLimit = { attempts: 10, window_seconds: 300, cooldown_seconds: 600 };
let transcriptionRetrySettings = { transcription_retry_count: 3, transcription_retry_delay_seconds: 30 };
let retention = { usage_days: 90, error_days: 90, audit_days: 365, minimum_audit_days: 30, last_cleanup_at: "" };
let webSearchSettings = {
  provider: "serpkite", provider_saved: "serpkite", label: "SerpKite", fallback_enabled: true,
  available: true, notice: "", encryption_ready: true,
  providers: [
    { id: "serpkite", label: "SerpKite", configured: true, source: "database", fingerprint: "0123456789abcdef",
      stored: true, environment_configured: false, error: "", env: "SERPKITE_API_KEY" },
    { id: "exa", label: "Exa", configured: false, source: "", fingerprint: "",
      stored: false, environment_configured: false, error: "", env: "EXA_API_KEY" },
  ],
};
const health = { status: "ok", checked_at: stamp, checks: [{ name: "SQLite", status: "ok", detail: "本機設定正常" }], storage: { total_bytes: 1024 ** 3, free_bytes: 1024 ** 2, database_bytes: 2048 } };
let alertSettings = {
  enabled: true, failure_enabled: true, failure_lookback_minutes: 60, failure_threshold_percent: 20, failure_min_samples: 10,
  stuck_enabled: true, stuck_minutes: 30, quota_enabled: true, quota_percent: 80, rate_limit_enabled: true, rate_limit_min_samples: 10,
  login_risk_enabled: true, login_risk_min_events: 1,
  budget_enabled: true, cooldown_minutes: 60,
  webhook_enabled: false, webhook_url_configured: true, webhook_secret_ready: false,
};
let apiRateLimits = {
  recent_blocks: 2,
  window_hours: 24,
  policies: [
    { id: "ask", title: "Ask AI 提問", description: "限制 LLM 呼叫。", concurrency_supported: false, enabled: true, attempts: 30, window_seconds: 300, cooldown_seconds: 60, concurrency: 0 },
    { id: "upload", title: "影片上傳", description: "限制上傳。", concurrency_supported: true, enabled: true, attempts: 10, window_seconds: 600, cooldown_seconds: 120, concurrency: 2 },
    { id: "import", title: "網址匯入", description: "限制匯入。", concurrency_supported: true, enabled: true, attempts: 5, window_seconds: 600, cooldown_seconds: 120, concurrency: 1 },
    { id: "admin", title: "管理端點", description: "限制管理請求。", concurrency_supported: false, enabled: true, attempts: 240, window_seconds: 60, cooldown_seconds: 30, concurrency: 0 },
  ],
};
let modelLimitsCatalog: AdminHarnessJsonValue = {
  schema_version: 1,
  updated_at: "2026-11-09",
  providers: [
    {
      id: "openai", name: "OpenAI", docs: "https://developers.openai.com/api/docs/guides/rate-limits",
      tiers: [
        { id: "build", name: "Build", qualify: "累計購買 $5 點數" },
        { id: "grow", name: "Grow", qualify: "累計購買 $500 點數" },
      ],
      models: [
        {
          id: "gpt-5.5", name: "GPT-5.5", kind: "chat", match: ["gpt-5.5*"],
          limits: { build: { rpm: 5000, tpm: 1000000, rpd: null }, grow: { rpm: 15000, tpm: 30000000, rpd: null } },
          source: { url: "https://developers.openai.com/api/docs/models/gpt-5.5", retrieved: "2026-11-09" },
        },
        {
          id: "gpt-5.4", name: "GPT-5.4", kind: "chat", match: ["gpt-5.4*"],
          limits: { build: { rpm: 5000, tpm: 1000000, rpd: null }, grow: { rpm: 15000, tpm: 30000000, rpd: null } },
          source: { url: "https://developers.openai.com/api/docs/models/gpt-5.4", retrieved: "2026-11-09" },
        },
      ],
    },
  ],
};
const alerts = [{
  id: "alert-1", kind: "failure", severity: "warning", title: "AI 失敗率超過門檻", message: malicious, active: true,
  occurrences: 3, created_at: stamp, updated_at: stamp, acknowledged_at: null, acknowledged_by: "",
  webhook_state: "disabled", attempts: 0, next_attempt_at: null, delivered_at: null, delivery_error: "", metadata: { window_minutes: 60 },
}, {
  id: "alert-2", kind: "stuck", severity: "critical", title: "工作停滯過久", message: "有工作需要人工檢查。", active: true,
  occurrences: 1, created_at: stamp, updated_at: stamp, acknowledged_at: null, acknowledged_by: "",
  webhook_state: "disabled", attempts: 0, next_attempt_at: null, delivered_at: null, delivery_error: "", metadata: { job_id: "job-1" },
}];
let backupSettings = {
  enabled: false, daily_utc: "03:00", retain_count: 7, max_archive_bytes: 100 * 1024 ** 3, storage_mode: "local",
  consistency: "快照一致性取決於所有寫入活動整合。", media_notice: "包含 DATA_DIR/media；S3 物件需另行備份。",
  restore_guidance: "停止伺服器後使用離線還原 CLI。",
};
const backups: AdminHarnessBackup[] = [{
  id: "backup-1", status: "complete", created_at: 1781526600, finished_at: 1781526660, size_bytes: 2048,
  sha256: "a".repeat(64), storage_mode: "local", error: "", claim_until: null,
}];
const pricing: AdminHarnessPriceRow[] = [{ id: "price-1", service_id: "service-1", model: "test-model", input_usd_per_million: "0.150000", output_usd_per_million: "0.600000", updated_at: stamp }];
const pricingCatalog = {
  source_url: "https://models.dev/api.json?type=all",
  last_source_url: "https://models.dev/api.json?type=all",
  etag: "abc", last_modified: "Mon, 15 Jun 2026 12:30:00 GMT", fetched_at: stamp, checked_at: stamp,
  status: "current", error: "", row_count: 236, auto_sync_hours: 24, stale: false,
};
let budgets = { currency: "USD", global_usd: "10.000000", per_owner_usd: { "user+tag@example.test": "2.500000" }, warn_percent: "80.000000", enforcement: "warn_only" };
const costs = {
  month: "2026-06", currency: "USD", source: "estimate_not_provider_bill", rounding: "half_up_per_request_microdollar",
  totals: {
    known: 20, unknown: 2, pending: 1, requests: 23, estimated_usd: "1.234567", estimate_complete: false,
    budget: { budget_usd: "10.000000", threshold_usd: "8.000000", reached: false, exceeded: false, enforcement: "warn_only", coverage_incomplete: true },
  },
  owners: [{ owner: "user+tag@example.test", requests: 23, known: 20, unknown: 2, pending: 1, estimated_usd: "1.234567", estimate_complete: false, coverage_incomplete: true, budget: { budget_usd: "2.500000", threshold_usd: "2.000000", reached: false, exceeded: false, enforcement: "warn_only", coverage_incomplete: true } }],
  unpriced: [{ service_id: "service-1", model: "test-model", requests: 2 }],
  budgets, coverage: "已清理的歷史請求無法估算。",
};
const quality = {
  items: [{ service_id: "service-1", service_name: "主要對話", model: "test-model", kind: "chat", successes: 9, failures: 1, invalid_durations: 1, completed_attempts: 10, success_rate: 0.9, latency_samples: 8, average_ms: 1200, p95_ms: 1800 }],
  start: "2026-05-17", end: "2026-06-15", timezone: "UTC", matched_records: 12, sampled_records: 12, sample_limit: 100000, sampled: false,
  group_limit: 500, omitted_completed_attempts: 0, excluded: { running: 1, blocked: 1, other_status: 0, invalid_duration: 1 },
  oldest_retained_at: "2026-03-01T00:00:00Z", coverage: "只涵蓋保留中的紀錄。", p95_method: "nearest_rank", success_rate_unit: "fraction",
};
const updateBase = { configured: true, reachable: true, phase: "idle", message: "尚未檢查更新", can_update: false, app_version: "1.0.0", build_commit: "1234567", current_version: "1.0.0", latest_version: "1.1.0", current_image_id: `sha256:${"a".repeat(64)}`, latest_image_id: `sha256:${"b".repeat(64)}`, checked_at: stamp };
let updateStatus = { ...updateBase };
// Google 顯示名稱與同步摘要都是外部字串；摘要刻意用惡意樣本，驗證只當純文字繪製。
let gdrive = { connected: true, reauth_required: false, email: "admin@example.test", folder_id: "folder-1", folder_name: "Vidora 影片備份", last_sync_at: stamp, last_sync: malicious, syncing: false, progress: { total: 0, completed: 0, uploaded: 0, skipped: 0, failed: 0, current_file: "", current_bytes: 0, current_file_bytes: 0 }, file_count: 3 };
const requests: AdminHarnessRequestRecord[] = [];
let session: AdminHarnessSession = { ...admin };
let fault: AdminHarnessFault | null = null;
let keyPaging = false;
let usageGroupPaging = false;
const delays = new Map<string, number>();
const runtimeErrors: AdminHarnessCdpExceptionDetails[] = [];

function response(res: ServerResponse, data: AdminHarnessResponseData, status = 200, type = "application/json") {
  if (res.destroyed) return;
  res.writeHead(status, { "Content-Type": type, "Cache-Control": "no-store" });
  res.end(type.includes("json") ? JSON.stringify(data) : String(data));
}
function listed<T>(items: T[], url: URL) {
  const limit = Number(url.searchParams.get("limit") || 25);
  const offset = Number(url.searchParams.get("offset") || 0);
  return { items: items.slice(offset, offset + limit), total: items.length, limit, offset };
}
function usageGroups(rows: AdminHarnessUsageRow[]) {
  const groups = new Map<string, AdminHarnessUsageGroup>();
  rows.forEach((row) => {
    const key = row.video_id || "";
    const group = groups.get(key) || { video_id: key, events: 0, successes: 0, errors: 0, first_at: row.created_at, last_at: row.created_at, video_title: usageTitles[key] || null };
    group.events += 1;
    if (row.status === "success") group.successes += 1;
    if (row.status === "error") group.errors += 1;
    if (row.created_at < group.first_at) group.first_at = row.created_at;
    if (row.created_at > group.last_at) group.last_at = row.created_at;
    groups.set(key, group);
  });
  return [...groups.values()].sort((left, right) => right.last_at.localeCompare(left.last_at) || right.video_id.localeCompare(left.video_id));
}
function fixture(path: string, url: URL, method: string | undefined, body: AdminHarnessRequestBody) {
  if (path === "/api/session") return session;
  if (path === "/api/admin/activity") {
    let rows = activity;
    for (const field of ["type", "owner", "video_id"] as const) if (url.searchParams.get(field)) rows = rows.filter((row) => row[field] === url.searchParams.get(field));
    if (url.searchParams.get("q")) rows = rows.filter((row) => JSON.stringify(row).toLowerCase().includes(url.searchParams.get("q")!.toLowerCase()));
    return { ...listed(rows, url), retention_days: 90 };
  }
  if (/^\/api\/admin\/activity\/watch\/[^/]+\/events$/.test(path)) {
    const complete = path.includes("/watch-1/");
    const events = complete ? watchEvents : [{ ...watchEvents[0], sequence: null, event: "snapshot" }];
    return { ...listed(events, url), history_complete: complete };
  }
  if (path === "/api/admin/overview") return { period_days: 30, stats: { users: users.length, enabled_users: 2, requests: 28, errors: 1, success_rate: 96.43, input_tokens: null, output_tokens: 140, active_jobs: 1 }, trend: [{ day: "2026-06-14", requests: 12, errors: 1 }, { day: "2026-06-15", requests: 16, errors: 0 }], services };
  if (path === "/api/admin/updates") return updateStatus;
  if (path === "/api/admin/updates/check") return (updateStatus = { ...updateBase, phase: "checking", message: "正在檢查更新" });
  if (path === "/api/admin/updates/install") return (updateStatus = { ...updateBase, phase: "updating", message: "正在更新容器" });
  if (path === "/api/admin/health") return health;
  if (path === "/api/admin/login-rate-limit") {
    if (method === "PUT") loginRateLimit = { ...body } as typeof loginRateLimit;
    return loginRateLimit;
  }
  if (path === "/api/admin/api-rate-limits") {
    if (method === "PUT") {
      apiRateLimits = {
        ...apiRateLimits,
        policies: apiRateLimits.policies.map((policy) => ({ ...policy, ...((body[policy.id] || {}) as { enabled?: boolean; attempts?: number; window_seconds?: number; cooldown_seconds?: number; concurrency?: number }) })),
      };
    }
    return apiRateLimits;
  }
  if (path === "/api/admin/model-limits") {
    if (method === "PUT") modelLimitsCatalog = body.document!;
    return { document: modelLimitsCatalog, path: "/data/ai-model-limits.json", seed_written: true };
  }
  if (path === "/api/admin/web-search") {
    if (method === "PUT") {
      webSearchSettings = {
        ...webSearchSettings,
        provider: body.provider!,
        provider_saved: body.provider!,
        fallback_enabled: body.fallback_enabled!,
        providers: webSearchSettings.providers.map((item) => {
          if (body[`clear_${item.id}`]) return { ...item, configured: false, source: "", fingerprint: "", stored: false };
          if (body[`${item.id}_key`]) return { ...item, configured: true, source: "database", fingerprint: "fedcba9876543210", stored: true };
          return item;
        }),
      };
      webSearchSettings.available = webSearchSettings.providers.some((item) => item.configured);
    }
    return webSearchSettings;
  }
  if (path === "/api/admin/gdrive") return gdrive;
  if (path === "/api/admin/gdrive/sync" && method === "POST") {
    gdrive = { ...gdrive, syncing: true, progress: { total: 3, completed: 0, uploaded: 0, skipped: 0, failed: 0, current_file: "", current_bytes: 0, current_file_bytes: 0 } };
    return { accepted: true, total: 3 };
  }
  if (path === "/api/admin/retention") {
    if (method === "PUT") retention = { ...retention, ...body } as typeof retention;
    return retention;
  }
  if (path === "/api/admin/transcription-retries") {
    if (method === "PUT") transcriptionRetrySettings = { ...body } as typeof transcriptionRetrySettings;
    return transcriptionRetrySettings;
  }
  if (path === "/api/admin/retention/cleanup") return { deleted: { usage: 2, errors: 1, audit: 0 } };
  if (path === "/api/admin/alerts/settings") {
    if (method === "PUT") {
      Object.assign(alertSettings, body);
      if (body.webhook_url === "") alertSettings.webhook_url_configured = false;
      else if (body.webhook_url) alertSettings.webhook_url_configured = true;
    }
    return alertSettings;
  }
  if (path === "/api/admin/backups/settings") {
    if (method === "PUT") Object.assign(backupSettings, body);
    return backupSettings;
  }
  if (path === "/api/admin/budgets") {
    if (method === "PUT") budgets = { ...body } as typeof budgets;
    return budgets;
  }
  if (path === "/api/admin/costs") return costs;
  if (path === "/api/admin/quality") return quality;
  if (path === "/api/admin/alerts" && method === "GET") {
    let items = alerts;
    if (url.searchParams.has("acknowledged")) items = items.filter((row) => Boolean(row.acknowledged_at) === (url.searchParams.get("acknowledged") === "1"));
    if (url.searchParams.has("active")) items = items.filter((row) => row.active === (url.searchParams.get("active") === "1"));
    return listed(items, url);
  }
  if (/^\/api\/admin\/alerts\/[^/]+$/.test(path) && method === "PUT") {
    const alert = alerts.find((row) => row.id === decodeURIComponent(path.split("/").at(-1)!));
    if (alert && body?.acknowledged) Object.assign(alert, { acknowledged_at: stamp, acknowledged_by: session.email });
    return { alert };
  }
  if (/^\/api\/admin\/backups\/[^/]+\/restore$/.test(path) && method === "POST") {
    const backup = backups.find((row) => row.id === decodeURIComponent(path.split("/")[4]));
    return { ok: true, restored: true, backup_id: backup ? backup.id : "backup-1" };
  }
  if (path === "/api/admin/backups") {
    if (method === "POST") {
      const backup = { ...backups[0], id: "backup-created", status: "running", created_at: 1781527000, finished_at: null };
      backups.unshift(backup);
      return { backup };
    }
    return { ...listed(backups, url), running: backups.some((row) => row.status === "running") };
  }
  if (/^\/api\/admin\/backups\/[^/]+\/validate$/.test(path) && method === "POST") {
    const backup = backups.find((row) => row.id === decodeURIComponent(path.split("/")[4]));
    if (backup) backup.status = "complete";
    return { backup };
  }
  if (/^\/api\/admin\/backups\/[^/]+\/download$/.test(path)) {
    return { download: true };
  }
  if (/^\/api\/admin\/backups\/[^/]+$/.test(path) && method === "DELETE") {
    const index = backups.findIndex((row) => row.id === decodeURIComponent(path.split("/").at(-1)!));
    if (index >= 0) backups.splice(index, 1);
    return { deleted: true };
  }
  if (path === "/api/admin/pricing") {
    if (method === "POST") {
      const price = { ...pricing[0], id: "price-created", ...body, updated_at: stamp } as AdminHarnessPriceRow;
      pricing.unshift(price);
      return { price };
    }
    return { ...listed(pricing, url), catalog: pricingCatalog };
  }
  if (path === "/api/admin/pricing/sync" && method === "POST") {
    pricingCatalog.checked_at = stamp;
    return { sync: { ...pricingCatalog, status: "unchanged", checked_at: stamp } };
  }
  if (/^\/api\/admin\/pricing\/[^/]+$/.test(path)) {
    const index = pricing.findIndex((row) => row.id === decodeURIComponent(path.split("/").at(-1)!));
    if (method === "PUT" && index >= 0) {
      pricing[index] = { ...pricing[index], ...body, updated_at: stamp } as AdminHarnessPriceRow;
      return { price: pricing[index] };
    }
    if (method === "DELETE") {
      if (index >= 0) pricing.splice(index, 1);
      return { deleted: true };
    }
  }
  if (/\/services\/[^/]+\/test$/.test(path)) return { ok: true, message: "模型清單連線成功；已送出 SAY HI 測試推論並取得回覆。", latency_ms: 123, reply: "HI" };
  if (/\/services\/[^/]+\/test-transcription$/.test(path)) return { ok: true, message: "實際轉錄推論成功；音訊與逐字稿均未保存。", latency_ms: 123, character_count: 18, segment_count: 1 };
  if (path === "/api/admin/services/models" && method === "POST") {
    return {
      kind: body?.kind,
      models: [{ id: "picked-model", label: "Picked Model", methods: ["generateContent"] }],
      other: [{ id: "other-model", label: "Other Model", methods: [] }],
      total: 1, other_total: 1, filtered: 2, truncated: false, latency_ms: 12,
    };
  }
  if (/\/jobs\/[^/]+\/logs$/.test(path)) {
    const after = Number(url.searchParams.get("after") || 0);
    return listed(logs.filter((row) => row.id > after), url);
  }
  if (/\/users\/[^/]+\/revoke-sessions$/.test(path)) return { revoked: 1 };
  if (/\/jobs\/[^/]+\/(retry|cancel)$/.test(path)) return { job: { id: path.split("/")[4] } };
  const match = /^\/api\/admin\/(users|services|keys|usage|errors|audit|jobs)(?:\/([^/]+))?$/.exec(path);
  if (!match) return {};
  const [, section, identifier] = match;
  let items = (({ users, services, keys, usage, errors, audit, jobs }) as Record<string, AdminHarnessTableRow[]>)[section];
  if (keyPaging && section === "keys") items = [...keys, ...Array.from({ length: 103 }, (_, id) => ({ ...keys[0], id: `extra-key-${id}`, name: `金鑰 ${id}` }))];
  if (method === "GET") {
    if (url.searchParams.has("owner")) items = items.filter((row) => row.owner === url.searchParams.get("owner"));
    if (url.searchParams.has("resolved")) items = items.filter((row) => Boolean(row.resolved) === (url.searchParams.get("resolved") === "1"));
    if (section === "usage" && url.searchParams.has("video_id")) {
      const wanted = url.searchParams.get("video_id");
      items = items.filter((row) => (row.video_id || "__none__") === wanted);
    }
    if (section === "usage" && url.searchParams.get("group") === "video") {
      let groups = usageGroups(items as AdminHarnessUsageRow[]);
      if (usageGroupPaging) groups = [...groups, ...Array.from({ length: 120 }, (_, id) => ({ video_id: `extra-video-${id}`, events: 1, successes: 1, errors: 0, first_at: stamp, last_at: stamp, video_title: null }))];
      const limit = Number(url.searchParams.get("limit") || 25);
      const offset = Number(url.searchParams.get("offset") || 0);
      return { items: groups.slice(offset, offset + limit), total: groups.length, events: items.length, limit, offset, grouped_by: "video" };
    }
    return listed(items, url);
  }
  if (method === "PUT" && identifier) {
    const item = items.find((row) => String(row.id || row.email) === decodeURIComponent(identifier));
    if (item) {
      const safe = { ...body };
      delete safe.secret;
      Object.assign(item, safe);
    }
  }
  if (method === "POST") {
    const safe = { ...body };
    delete safe.secret;
    items.push({ id: `${section}-created`, ...safe, source: "database", read_only: false, masked: "••••••••", fingerprint: "", service_count: 0, month_used: 0, video_count: 0 });
  }
  return { ok: true };
}

const server = createServer(async (req: IncomingMessage, res: ServerResponse) => {
  try {
    const url = new URL(req.url!, "http://127.0.0.1");
    const path = url.pathname;
    const assets: Record<string, [string, string]> = { "/admin": ["admin.html", "text/html; charset=utf-8"], "/static/admin.js": ["admin.js", "text/javascript; charset=utf-8"], "/static/admin-operations.js": ["admin-operations.js", "text/javascript; charset=utf-8"], "/static/admin-updates.js": ["admin-updates.js", "text/javascript; charset=utf-8"], "/static/admin.css": ["admin.css", "text/css; charset=utf-8"], "/static/favicon.svg": ["favicon.svg", "image/svg+xml"] };
    if (["/static/timezone.js", "/static/timezone.css", "/static/theme.js", "/static/theme.css"].includes(path)) assets[path] = [path.split("/").at(-1)!, path.endsWith(".js") ? "text/javascript; charset=utf-8" : "text/css; charset=utf-8"];
    if (assets[path]) {
      res.writeHead(200, { "Content-Type": assets[path][1] });
      res.end(readFileSync(join(ROOT, "static", assets[path][0])));
      return;
    }
    const chunks: Buffer[] = [];
    for await (const chunk of req) chunks.push(chunk);
    const raw = Buffer.concat(chunks);
    const method = req.method;
    const contentType = (req.headers["content-type"] || "").split(";")[0].trim().toLowerCase();
    const isJSON = contentType === "application/json";
    // Binary uploads are intentionally not JSON; everything else must be.
    const isUpload = path === "/api/admin/backups/upload" && method === "POST" && contentType === "application/octet-stream";
    const isTranscriptionUpload = /^\/api\/admin\/services\/[^/]+\/test-transcription$/.test(path) && method === "POST" && contentType === "application/octet-stream";
    const body: AdminHarnessRequestBody = !raw.length || isUpload || isTranscriptionUpload ? (raw.length ? raw : undefined) : isJSON ? JSON.parse(raw.toString("utf8")) : undefined;
    requests.push({ path, url, method, body, raw, headers: req.headers });
    const injected = fault && fault.path === path && (!fault.method || fault.method === method) ? fault : null;
    if (injected) fault = null;
    const delay = delays.get(path);
    if (delay) { delays.delete(path); await sleep(delay); }
    if (injected) return response(res, injected.payload ?? { error: "測試操作失敗" }, injected.status || 200, injected.type || "application/json");
    if (method !== "GET" && !isJSON && !isUpload && !isTranscriptionUpload) return response(res, { error: "JSON or supported binary upload required" }, 415);
    if (!path.startsWith("/api/")) return response(res, "not found", 404, "text/plain");
    if (isUpload) {
      const text = raw.toString("utf8");
      if (!raw.length) return response(res, { error: "上傳備份檔案不可為空。" }, 400);
      if (!text.startsWith("VDBA")) return response(res, { error: "無效或已損毀的備份檔案: 檔案標頭不正確" }, 400);
      const backup = { ...backups[0], id: "backup-uploaded", status: "complete", created_at: 1781527100, finished_at: 1781527160, size_bytes: raw.length };
      backups.unshift(backup);
      return response(res, { backup }, 201);
    }
    if (path === "/api/admin/backups/secrets-manifest" && method === "POST") {
      if (!body || body.confirm !== "EXPORT") return response(res, { error: "請輸入 EXPORT 以確認匯出環境設定與密鑰清單。" }, 400);
      return response(res, {
        format: "vidora-secrets", format_version: 1, created_at: "2026-06-15T12:00:00Z", app_version: "1.2.3",
        kek_check: "sealed-verification-token",
        required_keys: ["VIDORA_DATABASE_KEY", "VIDORA_KEY_ENCRYPTION_KEY"],
        recommended_keys: ["VIDORA_SESSION_SECRET"],
        env: { VIDORA_DATABASE_KEY: "db-key-secret-value", VIDORA_KEY_ENCRYPTION_KEY: "kek-secret-value", VIDORA_SESSION_SECRET: "session-secret-value" },
        restore_steps: ["步驟一：設定環境變數"],
      });
    }
    if (path === "/api/admin/backups/secrets-manifest/check" && method === "POST") {
      const manifestEnv = ((body && body.env) || {}) as Record<string, AdminHarnessJsonValue>;
      const keys = Object.keys(manifestEnv).sort().map((name) => ({ name, status: name === "VIDORA_SESSION_SECRET" ? "missing" : "set" }));
      return response(res, {
        ok: false, kek_check: "mismatch", keys,
        required: [{ name: "VIDORA_DATABASE_KEY", status: "set" }, { name: "VIDORA_KEY_ENCRYPTION_KEY", status: "missing" }],
        extra_keys: ["AWS_REGION"],
        warning: "本回應只回報名稱與是否已設定，不比對、不回顯任何密鑰值。",
      });
    }
    response(res, fixture(path, url, method, body));
  } catch (error) { response(res, { error: (error as Error).message }, 500); }
});
await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
const profile = mkdtempSync(join(tmpdir(), "vidora-admin-browser-"));
const downloads = join(profile, "downloads");
mkdirSync(downloads);
let processHandle!: ReturnType<typeof spawn>;
let browserExited!: Promise<true>;
let cdp!: CDP;
let browserCDP!: CDP;

class CDP {
  declare socket: WebSocket;
  declare nextId: number;
  declare pending: Map<number, AdminHarnessCdpPending>;
  constructor(socket: WebSocket) {
    this.socket = socket;
    this.nextId = 1;
    this.pending = new Map();
    socket.addEventListener("close", () => {
      for (const pending of this.pending.values()) pending.reject(new Error("Browser disconnected"));
      this.pending.clear();
    });
    socket.addEventListener("message", ({ data }: MessageEvent) => {
      const message = JSON.parse(String(data)) as AdminHarnessCdpMessage;
      if (message.method === "Runtime.exceptionThrown") runtimeErrors.push(message.params!.exceptionDetails);
      if (!message.id) return;
      const pending = this.pending.get(message.id);
      if (!pending) return;
      this.pending.delete(message.id);
      if (message.error) pending.reject(new Error(JSON.stringify(message.error)));
      else pending.resolve(message.result);
    });
  }
  send(method: string, params: AdminHarnessCdpParams = {}) {
    if (this.socket.readyState !== WebSocket.OPEN) {
      return Promise.reject(new Error(`Browser disconnected before ${method}`));
    }
    const id = this.nextId++;
    return new Promise<AdminHarnessCdpResult>((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.socket.send(JSON.stringify({ id, method, params }));
    });
  }
  async evaluate<T = unknown>(expression: string): Promise<T> {
    const result = await this.send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true, userGesture: true });
    if (result.exceptionDetails) throw new Error(JSON.stringify(result.exceptionDetails));
    return result.result!.value as T;
  }
}

async function connectCDP(endpoint: string) {
  const socket = new WebSocket(endpoint);
  await new Promise((resolve, reject) => {
    socket.addEventListener("open", resolve, { once: true });
    socket.addEventListener("error", reject, { once: true });
  });
  return new CDP(socket);
}

async function waitFor(expression: string, label: string = expression, timeout: number = 6000) {
  const start = Date.now();
  while (Date.now() - start < timeout) {
    if (await cdp.evaluate(`(() => { try { return Boolean(${expression}); } catch (_) { return false; } })()`)) return;
    await sleep(25);
  }
  throw new Error(`Timed out: ${label}\n${await cdp.evaluate('document.body.innerText.slice(-2000)')}`);
}
async function waitRequest(predicate: (row: AdminHarnessRequestRecord, index: number) => boolean) {
  const start = Date.now();
  while (Date.now() - start < 4000) {
    if (requests.some(predicate)) return;
    await sleep(20);
  }
  throw new Error("Expected request was not sent");
}
let reloadCount = 0;
async function reload(hash: string = "overview") {
  await cdp.evaluate("globalThis.__oldAdminDocument = true");
  await cdp.send("Page.navigate", { url: `${base}/admin?test=${++reloadCount}#${hash}` });
  await waitFor('!globalThis.__oldAdminDocument && typeof adminState !== "undefined" && !document.querySelector("#retryAuthButton").disabled', "bootstrap completes");
}
const text = (selector: string) => cdp.evaluate<string>(`document.querySelector(${JSON.stringify(selector)}).textContent`);
const lastMutation = (path: string) => requests.filter((row) => row.path === path && row.method !== "GET").at(-1)!;
async function clickText(label: string, scope: string = "#pageContent") {
  const found = await cdp.evaluate(`(() => { const button = [...document.querySelectorAll(${JSON.stringify(`${scope} button`)})].find(node => node.textContent.trim() === ${JSON.stringify(label)}); if (!button) return false; button.click(); return true; })()`);
  assert.equal(found, true, `button ${label} exists in ${scope}`);
}
async function confirm(accepted: boolean = true) {
  await waitFor('document.querySelector("#confirmDialog").open', "confirmation opens");
  await cdp.evaluate(`document.querySelector(${JSON.stringify(accepted ? "#confirmProceedButton" : "#confirmCancelButton")}).click()`);
}
async function submitEditor(values: AdminHarnessEditorValues) {
  await cdp.evaluate(`(() => { const form = document.querySelector("#editorForm"); for (const [key, value] of Object.entries(${JSON.stringify(values)})) { const input = form.elements.namedItem(key); if (input.type === "checkbox") input.checked = value; else input.value = value; } form.requestSubmit(); })()`);
}
async function submitFile(field: string, name: string, content: string) {
  await cdp.evaluate(`(() => {
    const form = document.querySelector("#editorForm");
    const input = form.elements.namedItem(${JSON.stringify(field)});
    const transfer = new DataTransfer();
    transfer.items.add(new File([${JSON.stringify(content)}], ${JSON.stringify(name)}, { type: "application/octet-stream" }));
    input.files = transfer.files;
    form.requestSubmit();
  })()`);
}
async function clickEditorButton(label: string) {
  const found = await cdp.evaluate(`(() => { const button = [...document.querySelectorAll("#editorDialog button")].find(node => node.textContent.trim() === ${JSON.stringify(label)}); if (!button) return false; button.click(); return true; })()`);
  assert.equal(found, true, `button ${label} exists in editor`);
}
async function editorClosed() {
  await waitFor('!document.querySelector("#editorDialog").open && !document.querySelector("#refreshButton").disabled', "editor saves and list refreshes");
}

// Runs inside the page (it is serialised with toString) and returns every way the layout breaks the design rules:
// text under 12px, cramped lines, controls under 40px (44px on touch), anything scrolling or sticking out sideways,
// destructive row actions that are not last, and dialogs whose footer is not on screen.
function layoutAudit() {
  const problems = [];
  const coarse = matchMedia("(pointer:coarse)").matches;
  const minTarget = coarse ? 44 : 40;
  const describe = (el: Element) => `${el.tagName.toLowerCase()}${el.id ? `#${el.id}` : ""}${typeof el.className === "string" && el.className.trim() ? `.${el.className.trim().split(/\s+/)[0]}` : ""}`;
  const drawer = document.querySelector("#adminSidebar") as HTMLElement;
  const dialog = document.querySelector("dialog[open]") as HTMLDialogElement | null;
  const scope = dialog || (document.body.classList.contains("nav-open") ? drawer : document.body);
  const shown = (el: Element) => {
    if (!dialog && drawer.inert && drawer.contains(el)) return false; // a closed drawer is off screen
    for (let node: Element | null = el; node && node !== document.documentElement; node = node.parentElement) {
      const style = getComputedStyle(node);
      if (style.display === "none" || style.visibility === "hidden") return false;
    }
    const box = el.getBoundingClientRect();
    return box.width > 1 || box.height > 1; // screen-reader-only text is a 1px box
  };
  if (document.documentElement.scrollWidth > innerWidth) problems.push(`the page scrolls sideways (${document.documentElement.scrollWidth} > ${innerWidth})`);
  for (const el of scope.querySelectorAll(".table-scroll, .dialog-body, .log-list, .page-content")) {
    if (shown(el) && el.scrollWidth > el.clientWidth + 1) problems.push(`${describe(el)} scrolls sideways`);
  }
  for (const el of scope.querySelectorAll("*")) {
    if (["SCRIPT", "STYLE", "NOSCRIPT", "OPTION", "OPTGROUP"].includes(el.tagName) || !shown(el)) continue;
    const own = [...el.childNodes].filter((node) => node.nodeType === Node.TEXT_NODE).map((node) => node.nodeValue).join("").trim();
    if (!own) continue;
    const style = getComputedStyle(el);
    const size = parseFloat(style.fontSize);
    if (size < 12) problems.push(`${describe(el)} text is ${size}px: ${own.slice(0, 20)}`);
    const display = /^H[1-6]$/.test(el.tagName) || el.classList.contains("metric-value");
    const lineHeight = style.lineHeight === "normal" ? 1.2 : parseFloat(style.lineHeight) / size;
    if (!display && own.length >= 24 && lineHeight < 1.499) problems.push(`${describe(el)} lines are only ${lineHeight.toFixed(2)} apart: ${own.slice(0, 20)}`);
  }
  const controls = scope.querySelectorAll("button, a[href], input:not([type=hidden]):not([type=checkbox]), select, textarea, summary, label.check-field");
  for (const el of controls) {
    if (!shown(el) || el.tagName === "A" && !el.classList.contains("button") && getComputedStyle(el).display === "inline") continue;
    const box = el.getBoundingClientRect();
    const name = `${describe(el)} "${(el.textContent || el.getAttribute("aria-label") || "").trim().slice(0, 12)}"`;
    if (box.height < minTarget - 0.5) problems.push(`${name} is ${Math.round(box.height)}px tall, ${minTarget}px needed`);
    if (el.classList.contains("icon-button") && box.width < minTarget - 0.5) problems.push(`${name} is ${Math.round(box.width)}px wide, ${minTarget}px needed`);
    if (box.left < -0.5 || box.right > innerWidth + 0.5) problems.push(`${name} sticks out of the ${innerWidth}px screen`);
  }
  const scroller = (el: Element) => {
    for (let node: Element | null = el.parentElement; node && node !== document.body; node = node.parentElement) {
      const style = getComputedStyle(node);
      if (style.overflowX !== "visible" || style.overflowY !== "visible") return node;
    }
    return document.body;
  };
  const targets = [...scope.querySelectorAll("button, a[href], input:not([type=hidden]), select, textarea, summary")].filter((el) => shown(el)
    && !(el.tagName === "INPUT" && (el as HTMLInputElement).type === "checkbox" && el.closest("label.check-field")) && !(el.tagName === "A" && !el.classList.contains("button") && getComputedStyle(el).display === "inline"));
  for (let first = 0; first < targets.length; first++) {
    for (let second = first + 1; second < targets.length; second++) {
      const a = targets[first], b = targets[second];
      if (a.contains(b) || b.contains(a) || scroller(a) !== scroller(b)) continue;
      const boxA = a.getBoundingClientRect(), boxB = b.getBoundingClientRect();
      const gap = Math.hypot(Math.max(0, boxA.left - boxB.right, boxB.left - boxA.right), Math.max(0, boxA.top - boxB.bottom, boxB.top - boxA.bottom));
      if (gap < 7.5) problems.push(`${describe(a)} and ${describe(b)} are only ${gap.toFixed(1)}px apart`);
    }
  }
  for (const group of scope.querySelectorAll(".row-actions")) {
    const items = [...group.children];
    const firstDanger = items.findIndex((item) => item.classList.contains("subtle-danger"));
    if (firstDanger >= 0 && items.slice(firstDanger).some((item) => !item.classList.contains("subtle-danger"))) problems.push("a destructive row action is not the last one");
  }
  if (dialog) {
    const box = dialog.getBoundingClientRect();
    const footer = dialog.querySelector(".dialog-footer")!.getBoundingClientRect();
    if (box.top < -0.5 || box.bottom > innerHeight + 0.5) problems.push("the dialog does not fit the screen");
    if (footer.bottom > innerHeight + 0.5) problems.push("the dialog footer is below the fold");
  }
  return problems;
}

browserTest: try {
  processHandle = spawn(browser, ["--headless=new", "--disable-gpu", "--disable-extensions", "--disable-background-networking", "--disable-sync", "--disable-component-update", "--no-first-run", "--no-default-browser-check", "--no-sandbox", "--disable-dev-shm-usage", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "about:blank"], {
    stdio: ["ignore", "ignore", "pipe"],
    env: { ...process.env, TEMP: profile, TMP: profile, TMPDIR: profile },
  });
  browserExited = new Promise((resolve) => processHandle.once("exit", () => resolve(true)));
  let endpoint!: string;
  try {
    endpoint = await new Promise<string>((resolve, reject) => {
      let output = "";
      const timeout = setTimeout(() => reject(new Error(`Browser start timed out: ${output.slice(-1000)}`)), 20000);
      processHandle.once("error", (error: Error) => { clearTimeout(timeout); reject(error); });
      processHandle.once("exit", (code: number | null) => { clearTimeout(timeout); reject(new Error(`Browser exited ${code}: ${output.slice(-1000)}`)); });
      processHandle.stderr!.on("data", (chunk: Buffer) => {
        output += chunk;
        const match = /DevTools listening on (ws:\/\/[^\s]+)/.exec(output);
        if (match) { clearTimeout(timeout); resolve(match[1]); }
      });
    });
  } catch (error) {
    console.log(`ADMIN_BROWSER_UNAVAILABLE: ${browser} could not start: ${(error as Error).message}`);
    break browserTest;
  }
  const debuggerBase = endpoint.replace(/^ws:/, "http:").split("/devtools/")[0];
  const targets = await (await fetch(`${debuggerBase}/json/list`)).json() as AdminHarnessCdpTarget[];
  const page = targets.find((target) => target.type === "page")!;
  browserCDP = await connectCDP(endpoint);
  await browserCDP.send("Browser.setDownloadBehavior", { behavior: "allow", downloadPath: downloads });
  cdp = await connectCDP(page.webSocketDebuggerUrl);
  await cdp.send("Runtime.enable");
  await cdp.send("Page.enable");

  for (const denied of [
    { session: { authenticated: false }, message: /請使用部署者授權的 Google 帳號登入/ },
    { session: { authenticated: true, email: "nobody@example.test" }, message: /未獲部署者授予管理角色/ },
    { session: { authenticated: true, email: "nobody@example.test", admin_role: "admin", admin_capabilities: "all" }, message: /未獲部署者授予管理角色/ },
  ]) {
    session = denied.session;
    const start = requests.length;
    await reload();
    assert.equal(await cdp.evaluate('document.querySelector("#adminShell").hidden'), true);
    assert.equal(await cdp.evaluate('document.querySelector("#authGate").hidden'), false);
    assert.equal(requests.slice(start).some((row) => row.path.startsWith("/api/admin/")), false, "denied session does not request administrator data");
    assert.match(await text("#authMessage"), denied.message);
    assert.equal(await text("#authTitle"), denied.session.authenticated ? "需要管理員權限" : "請先登入");
    assert.equal(await cdp.evaluate('document.querySelector("#authActions a").getAttribute("href")'), "/login");
  }
  for (const status of [401, 403]) {
    fault = { path: "/api/session", status, payload: { error: "session rejected" } };
    await reload();
    assert.equal(await text("#authTitle"), status === 401 ? "請先登入" : "需要管理員權限");
    assert.equal(await cdp.evaluate('document.querySelector("#adminShell").hidden'), true);
  }
  session = { ...admin };
  await reload();
  assert.equal(await cdp.evaluate('document.querySelector("#adminShell").hidden'), false);
  assert.match(await text("#pageContent"), /96\.43%/);
  assert.equal(await cdp.evaluate('document.querySelectorAll(".trend-column").length'), 2);
  assert.match(await text(".chart-data"), /2026-06-14.*12.*1/);
  // Pin 自動重新整理 off for the request-count assertions below; its own block
  // re-enables it explicitly. The stored choice also covers later reloads.
  await cdp.evaluate('localStorage.setItem("vidora.admin-auto-refresh", "0"); adminState.autoRefreshMs = 0; scheduleAutoRefresh()');

  for (const section of ["users", "roles", "jobs", "activity", "services", "keys", "usage", "costs", "quality", "pricing", "budgets", "alerts", "backups", "errors", "audit", "health", "updates", "retention", "login-rate-limit", "api-rate-limits", "web-search", "google-drive"]) {
    await cdp.evaluate(`navigate(${JSON.stringify(section)})`);
    assert.equal(await cdp.evaluate('document.querySelector("#pageContent").getAttribute("aria-busy")'), "false");
    assert.equal(await cdp.evaluate('document.querySelector(".failure-state") !== null'), false, `${section} renders`);
    assert.equal(await cdp.evaluate(`document.querySelector('[data-section="${section}"]').getAttribute("aria-current")`), "page");
    assert.equal(await cdp.evaluate('window.__injected === true'), false);
    assert.equal(await cdp.evaluate('document.querySelector("#pageContent img") !== null'), false, "untrusted API strings remain text");
  }

  await cdp.evaluate("navigate('web-search')");
  assert.match(await text("#pageContent"), /SerpKite.*Exa/s);
  assert.match(await text("#pageContent"), /0123456789abcdef/);
  assert.equal(await cdp.evaluate('document.querySelectorAll("#pageContent input[type=password]").length'), 2);

  // 區塊識別碼 google-drive 對應的後台路由是 gdrive：載入與操作都必須打
  // gdrive 路徑。把識別碼當路徑打會 404「找不到後台路徑。」，而 stub 對未登記
  // 的路徑回 {}，所以要明確斷言實際請求路徑才能擋住這個回歸。
  const driveStart = requests.length;
  await cdp.evaluate("navigate('google-drive')");
  assert.match(await text("#pageContent"), /已連接：admin@example\.test/);
  assert.match(await text("#pageContent"), /已備份檔案：3 個/);
  assert.equal(requests.slice(driveStart).some((row) => row.path === "/api/admin/gdrive"), true, "google-drive section loads through the gdrive route");
  assert.equal(requests.slice(driveStart).some((row) => row.path === "/api/admin/google-drive"), false, "google-drive is never sent as an API path");
  await clickText("立即備份影片與字幕");
  await confirm();
  await waitFor("adminState.pending.size === 0");
  assert.ok(lastMutation("/api/admin/gdrive/sync"), "the sync button posts the gdrive/sync route");
  assert.equal(await cdp.evaluate('document.querySelector("#gdriveProgressDialog")?.open'), true, "starting a backup opens the progress dialog");
  assert.match(await text("#gdriveProgressDialog"), /備份會在背景持續執行/);
  await clickText("關閉視窗", "#gdriveProgressDialog");
  assert.equal(await cdp.evaluate('document.querySelector("#gdriveProgressDialog")?.open'), false, "the progress dialog can be dismissed");
  const continued = await cdp.evaluate<{ syncing: boolean }>("api('/api/admin/gdrive')");
  assert.equal(continued.syncing, true, "dismissing the dialog does not cancel the server-side backup");
  const gdriveRequestsBeforeNavigation = requests.length;
  await cdp.evaluate("navigate('activity')");
  await waitRequest((row, index) => index >= gdriveRequestsBeforeNavigation && row.path === "/api/admin/gdrive" && row.method === "GET");
  assert.equal(await cdp.evaluate('adminState.active'), "activity", "progress polling continues after leaving the Google Drive section");
  gdrive = { ...gdrive, syncing: false };
  await sleep(2100);

  // Google 授權失效：只給一個「重新授權」動作，不再顯示備份按鈕誤導
  // （授權失效後舊版會對每個檔案各噴一次「Google 授權失敗」）。
  gdrive = { ...gdrive, reauth_required: true, syncing: false };
  const reauthStart = requests.length;
  await cdp.evaluate("navigate('google-drive')");
  assert.match(await text("#pageContent"), /Google 授權已失效/);
  assert.match(await text("#pageContent"), /Google 授權已過期或被撤銷/);
  assert.equal(await cdp.evaluate('document.querySelector("#gdriveSync") !== null'), false, "the backup button is gone while reauthorization is needed");
  await clickText("重新授權 Google 帳號");
  await waitRequest((row, index) => index >= reauthStart && row.path === "/api/admin/gdrive/connect" && row.method === "POST");
  assert.ok(lastMutation("/api/admin/gdrive/connect"), "the re-auth button starts the consent flow again");
  gdrive = { ...gdrive, reauth_required: false };
  await cdp.evaluate("navigate('activity')");


  assert.match(await text("#pageContent"), /最近 90 天.*自動清理/s);
  assert.match(await text("#pageContent"), /觀看 0:30 · 位置 0:45 \/ 2:00/);
  assert.match(await text("#pageContent"), /匿名訪客/);
  assert.equal(await cdp.evaluate('document.querySelectorAll("tbody tr").length'), 25);
  await clickText("詳情", "tbody tr:nth-child(1)");
  assert.match(await text("#detailContent"), /37\.5%/);
  assert.match(await text("#detailContent"), /watch-session-1/);
  assert.match(await text("#detailContent"), /台灣時間/);
  await waitFor('document.querySelector("#detailContent h3")?.textContent === "觀看事件時間軸"');
  assert.match(await text("#detailContent"), /#1 開始／恢復播放.*#51 跳轉/s);
  assert.match(await text("#detailContent"), /接收時間.*共 101 筆 · 第 1 頁/s);
  assert.equal(await cdp.evaluate('document.querySelectorAll("#detailContent tbody tr").length'), 100);
  await clickText("下一頁 →", "#detailContent");
  await waitFor('document.querySelectorAll("#detailContent tbody tr").length === 1');
  assert.match(await text("#detailContent"), /#101 結束／離開.*第 2 頁/s);
  assert.equal(requests.filter((row) => row.path.endsWith("/watch-1/events")).at(-1)!.url.searchParams.get("offset"), "100");
  await cdp.evaluate("closeDetail()");
  await clickText("詳情", "tbody tr:nth-child(4)");
  await waitFor('document.querySelector("#detailContent h3")?.textContent === "觀看事件時間軸"');
  assert.match(await text("#detailContent"), /升級前摘要.*無法還原先前逐次事件.*歷史摘要/s);
  await cdp.evaluate("closeDetail()");
  const watchEventPath = "/api/admin/activity/watch/watch-1/events";
  fault = { path: watchEventPath, status: 503, payload: { error: "觀看事件暫時無法載入" } };
  await clickText("詳情", "tbody tr:nth-child(1)");
  await waitFor('document.querySelector("#detailContent").textContent.includes("觀看事件暫時無法載入")');
  await clickText("重新載入", "#detailContent");
  await waitFor('document.querySelectorAll("#detailContent tbody tr").length === 100');
  await cdp.evaluate("closeDetail()");
  delays.set(watchEventPath, 250);
  const previousWatchRequests = requests.filter((row) => row.path === watchEventPath).length;
  await clickText("詳情", "tbody tr:nth-child(1)");
  await waitFor('document.querySelector("#detailContent").textContent.includes("正在載入觀看事件")');
  await cdp.evaluate("closeDetail()");
  await clickText("詳情", "tbody tr:nth-child(2)");
  await sleep(350);
  assert.equal(requests.filter((row) => row.path === watchEventPath).length, previousWatchRequests + 1);
  assert.doesNotMatch(await text("#detailContent"), /觀看事件時間軸/);
  assert.match(await text("#detailContent"), /203\.0\.113\.10/);
  await cdp.evaluate("closeDetail()");
  await clickText("詳情", "tbody tr:nth-child(2)");
  assert.match(await text("#detailContent"), /203\.0\.113\.10.*Chrome 120\.0.*macOS/s);
  // Client Hints 存的是 structured header 引號字串（型號未回報時甚至是 ""）；
  // 詳情必須顯示去引號後的值，不能把 `"arm" "64"-bit` 這類原始字串漏給使用者。
  const signalField = (label: string) =>
    `[...document.querySelectorAll("#detailContent dd")].find(node => node.previousElementSibling.textContent === ${JSON.stringify(label)}).textContent`;
  assert.equal(await cdp.evaluate(signalField("硬體型號")), "瀏覽器未回報");
  assert.equal(await cdp.evaluate(signalField("平台 / 版本")), "macOS 27.2.0");
  assert.equal(await cdp.evaluate(signalField("架構 / 記憶體")), "arm 64-bit · 8 GB");
  assert.equal(await cdp.evaluate(signalField("JA4 指紋")), "t13d1516h2_8daaf6152771_b186095e22b6");
  await cdp.evaluate("closeDetail()");
  await clickText("詳情", "tbody tr:nth-child(3)");
  assert.match(await text("#detailContent"), /匿名訪客.*分享連結提問.*activity-model/s);
  assert.match(await text("#detailContent"), /輸入 Token—.*輸出 Token15.*總 Token—/s);
  assert.match(await text("#detailContent"), /提問時影片位置0:45/);
  assert.equal(await cdp.evaluate('[...document.querySelectorAll("#detailContent dd")].find(node => node.previousElementSibling.textContent === "提問全文").textContent'), activityQuestion);
  assert.equal(await cdp.evaluate('getComputedStyle([...document.querySelectorAll("#detailContent dd")].find(node => node.previousElementSibling.textContent === "提問全文")).whiteSpace'), "pre-wrap");
  assert.equal(await cdp.evaluate('document.querySelector("#detailContent img") !== null || window.__injected === true'), false);
  assert.equal(await cdp.evaluate('document.querySelector("#pageContent .cell-summary").textContent.length'), 121, "list previews do not expand the full question");
  await cdp.evaluate("closeDetail()");
  await clickText("下一頁 →");
  await waitFor('document.querySelectorAll("tbody tr").length === 4');
  assert.equal(requests.filter((row) => row.path === "/api/admin/activity").at(-1)!.url.searchParams.get("offset"), "25");
  await cdp.evaluate('for (const [name,value] of Object.entries({type:"ai",owner:"anonymous",video_id:"video-1",q:"activity-model",from:"2026-06-15",to:"2026-06-15"})) document.querySelector(`.filter-bar [name=${name}]`).value=value; document.querySelector(".filter-bar").requestSubmit()');
  await waitFor('document.querySelectorAll("tbody tr").length === 1');
  const activityQuery = requests.filter((row) => row.path === "/api/admin/activity").at(-1)!.url.searchParams;
  for (const [name, value] of Object.entries({ type: "ai", owner: "anonymous", video_id: "video-1", q: "activity-model", from: "2026-06-15", to: "2026-06-15", offset: "0" })) assert.equal(activityQuery.get(name), value);
  const activityExport = new URL(await cdp.evaluate('document.querySelector("a[download]").href'));
  assert.equal(activityExport.pathname, "/api/admin/export/activity");
  for (const name of ["type", "owner", "video_id", "q", "from", "to"]) assert.equal(activityExport.searchParams.get(name), activityQuery.get(name));
  await cdp.evaluate("navigate('users')");
  await clickText("活動紀錄", "tbody tr:nth-child(2)");
  await waitFor('adminState.active === "activity" && document.querySelectorAll("tbody tr").length === 1');
  const userActivityQuery = requests.filter((row) => row.path === "/api/admin/activity").at(-1)!.url.searchParams;
  assert.equal(userActivityQuery.get("owner"), "user+tag@example.test");
  assert.equal(userActivityQuery.get("offset"), "0");
  for (const name of ["type", "video_id", "q", "from", "to"]) assert.equal(userActivityQuery.has(name), false, "user navigation clears unrelated filters");
  await clickText("重設");
  await waitFor('document.querySelectorAll("tbody tr").length === 25');
  await clickText("使用者紀錄", "tbody tr:nth-child(2)");
  await waitFor('document.querySelectorAll("tbody tr").length === 1');
  assert.equal(requests.filter((row) => row.path === "/api/admin/activity").at(-1)!.url.searchParams.get("owner"), "admin@example.test");
  await clickText("重設");
  await waitFor('document.querySelectorAll("tbody tr").length === 25');

  await cdp.evaluate("navigate('backups')");
  assert.match(await text("#pageContent"), /2026\/06\/15 20:30:00 台灣時間/);
  await cdp.evaluate('document.querySelector("[data-timezone-toggle] select").value="UTC"; document.querySelector("[data-timezone-toggle] select").dispatchEvent(new Event("change", {bubbles:true}))');
  await waitFor('document.querySelector("#pageContent").getAttribute("aria-busy") === "false"');
  assert.match(await text("#pageContent"), /完成時間（UTC）/);
  assert.match(await text("#pageContent"), /2026\/06\/15 12:30:00 UTC/);
  assert.doesNotMatch(await text("#pageContent"), /20:30:00/);
  await reload("backups");
  assert.equal(await cdp.evaluate('document.querySelector("[data-timezone-toggle] select").value'), "UTC", "Display timezone persists across reloads");
  await cdp.evaluate('window.VidoraTime.set("Asia/Taipei")');
  await waitFor('document.querySelector("#pageContent").getAttribute("aria-busy") === "false"');
  assert.match(await text("#pageContent"), /完成時間（台灣時間）/);

  // --- 自動重新整理 reloads on its own and never replaces the manual button ---
  await cdp.evaluate("navigate('users')");
  await waitFor('document.querySelector("#pageContent").getAttribute("aria-busy") === "false"');
  assert.equal(await cdp.evaluate('document.querySelector("#refreshButton").hidden'), false, "the manual 重新整理 button stays");
  await cdp.evaluate('localStorage.removeItem("vidora.admin-auto-refresh")');
  assert.equal(await cdp.evaluate("storedAutoRefreshSeconds()"), 30, "auto refresh defaults to every 30 秒");
  await cdp.evaluate('(() => { const select = document.querySelector("#autoRefreshSelect"); select.value = "15"; select.dispatchEvent(new Event("change")); })()');
  assert.equal(await cdp.evaluate("adminState.autoRefreshMs"), 15000, "the picker drives the timer");
  assert.equal(await cdp.evaluate('localStorage.getItem("vidora.admin-auto-refresh")'), "15", "the interval choice is remembered");
  const autoStart = requests.length;
  await cdp.evaluate("adminState.autoRefreshMs = 150; scheduleAutoRefresh()");
  await waitRequest((row, index) => index >= autoStart && row.path === "/api/admin/users");
  // 先停表並等載入收尾再斷言：loadSection 載入中本來就會暫時停用「重新整理」
  // （手動重新整理也一樣），request 一送達就斷言會撞上這個過渡狀態。
  await cdp.evaluate("adminState.autoRefreshMs = 0; scheduleAutoRefresh()");
  await waitFor('document.querySelector("#pageContent").getAttribute("aria-busy") === "false"');
  assert.equal(await cdp.evaluate('document.querySelector("#refreshButton").disabled'), false, "auto refresh leaves the manual button enabled");
  await sleep(300);
  // Unsubmitted filter input defers the reload instead of being wiped by it.
  await cdp.evaluate('document.querySelector("#pageContent .filter-bar input[name=q]").value = "draft"');
  const blockedStart = requests.length;
  await cdp.evaluate("adminState.autoRefreshMs = 150; scheduleAutoRefresh()");
  await sleep(600);
  assert.equal(requests.slice(blockedStart).some((row) => row.path === "/api/admin/users"), false, "unsubmitted filter input defers auto refresh");
  await cdp.evaluate('document.querySelector("#pageContent .filter-bar input[name=q]").value = ""');
  await waitRequest((row, index) => index >= blockedStart && row.path === "/api/admin/users");
  await cdp.evaluate("adminState.autoRefreshMs = 0; scheduleAutoRefresh()");
  await sleep(300);
  // An open editor defers it the same way, so typing is never interrupted.
  await cdp.evaluate("openUserEditor()");
  await waitFor('document.querySelector("#editorDialog").open');
  const editorStart = requests.length;
  await cdp.evaluate("adminState.autoRefreshMs = 150; scheduleAutoRefresh()");
  await sleep(600);
  assert.equal(requests.slice(editorStart).some((row) => row.path === "/api/admin/users"), false, "an open editor defers auto refresh");
  await cdp.evaluate("closeEditor(); adminState.autoRefreshMs = 0; scheduleAutoRefresh()");
  await sleep(300);
  // 關閉 stops the timer, and the manual button keeps reloading on demand.
  await cdp.evaluate('(() => { const select = document.querySelector("#autoRefreshSelect"); select.value = "0"; select.dispatchEvent(new Event("change")); })()');
  assert.equal(await cdp.evaluate("adminState.autoRefreshMs"), 0, "關閉 turns auto refresh off");
  const manualStart = requests.length;
  await sleep(500);
  assert.equal(requests.slice(manualStart).some((row) => row.path === "/api/admin/users"), false, "關閉 leaves the page quiet");
  await cdp.evaluate('document.querySelector("#refreshButton").click()');
  await waitRequest((row, index) => index >= manualStart && row.path === "/api/admin/users");

  updateStatus = { ...updateBase, configured: false, reachable: false, phase: "unavailable", message: "尚未啟用網頁更新" };
  await cdp.evaluate("navigate('updates')");
  await waitFor('document.querySelector("#pageContent").textContent.includes("查看新版 Compose 部署方式")');
  const checkUpdateButton = '[...document.querySelectorAll("#pageContent button")].find(node => node.textContent.trim() === "檢查最新版")';
  assert.equal(await cdp.evaluate(`${checkUpdateButton}.disabled`), true);
  updateStatus = { ...updateBase, reachable: false, phase: "unavailable", message: "正在等待更新器建立通訊權杖" };
  await clickText("重新讀取狀態");
  await waitFor('document.querySelector("#pageContent").textContent.includes("正在重新讀取更新器狀態")');
  updateStatus = { ...updateBase };
  await waitFor(`!${checkUpdateButton}.disabled`, "startup status polling enables the check button");
  await clickText("檢查最新版");
  await waitRequest((row) => row.path === "/api/admin/updates/check");
  await waitFor('document.querySelector(".update-status").textContent.includes("正在檢查更新")');
  assert.deepEqual(lastMutation("/api/admin/updates/check").body!, {});
  assert.equal(await cdp.evaluate('[...document.querySelectorAll("#pageContent button")].every(node => node.disabled)'), true);
  updateStatus = { ...updateBase, phase: "available", can_update: true, message: "已有新版本" };
  await waitFor('document.querySelector(".update-status").textContent.includes("已有新版本")');
  const installsBefore = requests.filter((row) => row.path === "/api/admin/updates/install").length;
  await clickText("更新至最新版");
  await confirm(false);
  await waitFor("adminState.pending.size === 0");
  assert.equal(requests.filter((row) => row.path === "/api/admin/updates/install").length, installsBefore, "cancelling never updates Docker");
  await clickText("更新至最新版");
  await waitFor('document.querySelector("#confirmDialog").open');
  assert.match(await text("#confirmDialog"), /切回舊容器不會還原資料庫/);
  await confirm();
  await waitFor('document.querySelector(".update-status").textContent.includes("正在更新容器")');
  assert.deepEqual(lastMutation("/api/admin/updates/install").body!, { confirm: "UPDATE", expected_image_id: updateBase.latest_image_id });
  fault = { path: "/api/admin/updates", status: 503 };
  await waitFor('document.querySelector(".update-status").textContent.includes("正在等待重新啟動")');
  assert.equal(await cdp.evaluate('document.querySelector("#authGate").hidden'), true, "a restarting container does not sign out the admin");
  updateStatus = { ...updateBase, phase: "succeeded", message: "新版啟動成功" };
  await waitFor('document.querySelector(".update-status").textContent.includes("新版啟動成功")');
  assert.match(await text("#pageContent"), /重新載入新版頁面/);
  assert.equal(requests.filter((row) => row.path === "/api/admin/updates/install").length, installsBefore + 1, "reconnecting never retries the update POST");
  updateStatus = { ...updateBase, phase: "rolled_back", message: "已復原舊容器", can_update: false };
  await cdp.evaluate("loadSection()");
  assert.match(await text("#pageContent"), /已復原舊容器/);
  assert.equal(await cdp.evaluate('[...document.querySelectorAll("#pageContent button")].find(node => node.textContent === "更新至最新版").disabled'), true, "rollback requires a fresh update check");
  updateStatus = { ...updateBase, phase: "updating", message: "更新尚未完成" };
  await cdp.evaluate("loadSection()");
  const updateReads = requests.filter((row) => row.path === "/api/admin/updates").length;
  await cdp.evaluate("navigate('health')");
  await sleep(2100);
  assert.equal(requests.filter((row) => row.path === "/api/admin/updates").length, updateReads, "leaving the section stops update polling");
  assert.match(await text("#pageContent"), /本機系統檢查正常/);
  await cdp.evaluate("navigate('updates')");
  await cdp.evaluate("adminState.updateDeadline = Date.now() - 1; loadSection()");
  assert.match(await text("#pageContent"), /尚未確認完成/);
  updateStatus = { ...updateBase };
  await cdp.evaluate("loadSection()");


  await cdp.evaluate("navigate('alerts')");
  assert.match(await text("#pageContent"), /AI 失敗率超過門檻/);
  assert.match(await text("#pageContent"), /發生 3 次/);
  await clickText("詳情");
  assert.match(await text("#detailContent"), /window_minutes/);
  await cdp.evaluate("closeDetail()");
  await clickText("確認");
  await waitFor("adminState.pending.size === 0");
  assert.deepEqual(lastMutation("/api/admin/alerts/alert-1").body!, { acknowledged: true });

  await waitFor('document.querySelector("#pageContent").getAttribute("aria-busy") === "false"');
  await clickText("通知設定");
  await waitFor('document.querySelector("#editorDialog").open');
  assert.equal(await cdp.evaluate('document.querySelector("#editor-webhook_url").value'), "", "write-only webhook URL is never prefilled");
  assert.match(await cdp.evaluate('document.querySelector("#editor-webhook_url").placeholder'), /已設定/);
  await submitEditor({ webhook_enabled: false });
  await editorClosed();
  const omittedUrl = lastMutation("/api/admin/alerts/settings");
  assert.equal(Object.hasOwn(omittedUrl.body!, "webhook_url"), false, "blank webhook field preserves the stored URL");
  await clickText("通知設定");
  await waitFor('document.querySelector("#editorDialog").open');
  await submitEditor({ webhook_enabled: false, clear_webhook_url: true });
  await editorClosed();
  assert.equal(lastMutation("/api/admin/alerts/settings").body!.webhook_url, "");
  await clickText("通知設定");
  await waitFor('document.querySelector("#editorDialog").open');
  const beforeInvalidWebhook = requests.length;
  await submitEditor({ webhook_enabled: true, clear_webhook_url: false });
  await waitFor('!document.querySelector("#editorError").hidden && !adminState.editorBusy');
  assert.match(await text("#editorError"), /請先設定公開 HTTPS URL/);
  assert.equal(requests.length, beforeInvalidWebhook);
  await cdp.evaluate("closeEditor()");

  await cdp.evaluate("navigate('backups')");
  assert.match(await text("#pageContent"), /2026\/06\/15/);
  assert.doesNotMatch(await text("#pageContent"), /Invalid Date|1970-01-01|NaN/);
  assert.match(await text("#pageContent"), /SQLCipher＋本機媒體/);
  assert.match(await text("#pageContent"), /加密 \.vdb/);
  assert.match(await text("#pageContent"), /VIDORA_DATABASE_KEY/);
  assert.match(await text("#pageContent"), /拒絕舊明碼 ZIP/);
  assert.equal(await cdp.evaluate('document.querySelector(\'a[download][href*="/download"]\').getAttribute("href")'), "/api/admin/backups/backup-1/download");
  fault = {
    path: "/api/admin/backups", method: "POST", status: 500,
    payload: { error: 'Database references missing local media (1 missing): "media/missing.mp4"', error_id: "backup-error-123" },
  };
  await cdp.evaluate('document.querySelector("#createButton").click()');
  await confirm();
  await waitFor("adminState.pending.size === 0");
  assert.match(await text("#pageNotice"), /Database references missing local media.*media\/missing\.mp4/);
  assert.match(await text("#pageNotice"), /錯誤代碼：backup-error-123/);
  await cdp.evaluate('document.querySelector("#createButton").click()');
  await confirm();
  await waitFor("adminState.pending.size === 0");
  assert.deepEqual(lastMutation("/api/admin/backups").body!, {});
  assert.equal(await cdp.evaluate('document.querySelector("#createButton").disabled'), true);
  assert.match(await text("#pageContent"), /進行中/);
  assert.equal(await cdp.evaluate('document.querySelectorAll(\'a[download][href*="/download"]\').length'), 0);
  await cdp.evaluate("navigate('users')");
  assert.equal(await cdp.evaluate('document.querySelector("#createButton").disabled'), false, "Leaving backups restores other sections' create controls");
  assert.equal(await cdp.evaluate("adminState.backupTimer"), null, "Leaving backups cancels polling");
  const readsAfterLeaving = requests.filter((row) => row.path === "/api/admin/backups").length;
  await sleep(3200);
  assert.equal(requests.filter((row) => row.path === "/api/admin/backups").length, readsAfterLeaving);
  await cdp.evaluate("navigate('backups')");
  backups.find((row) => row.id === "backup-created")!.status = "complete";
  await waitFor('!document.querySelector("#createButton").disabled', "Backup completion is picked up without refreshing", 8000);
  assert.equal(await cdp.evaluate("adminState.backupTimer"), null);
  await clickText("驗證");
  await waitFor("adminState.pending.size === 0");
  assert.equal(lastMutation("/api/admin/backups/backup-created/validate").method, "POST");
  await clickText("刪除");
  await confirm();
  await waitFor("adminState.pending.size === 0");
  assert.equal(lastMutation("/api/admin/backups/backup-created").method, "DELETE");
  await cdp.evaluate('document.querySelector("#createButton").click()');
  await confirm();
  await waitFor("adminState.pending.size === 0");
  Object.assign(backups.find((row) => row.id === "backup-created")!, { status: "failed", error: "預估備份大小超過設定上限。" });
  await waitFor('!document.querySelector("#createButton").disabled', "Failure stops polling and allows retry", 8000);
  assert.match(await text("#pageContent"), /預估備份大小超過設定上限/);
  assert.equal(await cdp.evaluate("adminState.backupTimer"), null);
  await clickText("備份設定");
  await waitFor('document.querySelector("#editorDialog").open');
  assert.equal(await cdp.evaluate('document.querySelector("#editor-max_archive_gib").value'), "100");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-daily_utc").value'), "11:00");
  await cdp.evaluate('window.VidoraTime.set("UTC")');
  assert.equal(await cdp.evaluate('window.VidoraTime.zone()'), "Asia/Taipei", "An open editor blocks timezone changes");
  await submitEditor({ enabled: true, daily_utc: "04:05", retain_count: "5", max_archive_gib: "1" });
  await editorClosed();
  assert.deepEqual(lastMutation("/api/admin/backups/settings").body!, {
    enabled: true, daily_utc: "20:05", retain_count: 5, max_archive_bytes: 1024 ** 3,
  });

  await clickText("上傳備份");
  const backupRows = await cdp.evaluate<number>('[...document.querySelectorAll("tbody tr")].length');
  await waitFor('document.querySelector("#editorDialog").open');
  assert.equal(await text("#editorTitle"), "上傳備份檔案");
  await submitFile("backup_file", "backup.zip", "VDBA-not-a-real-archive");
  await waitFor('!document.querySelector("#editorError").hidden', "non-.vdb upload is refused in the browser");
  assert.match(await text("#editorError"), /僅支援 \.vdb/);
  await submitFile("backup_file", "backup.vdb", "not-a-backup");
  await waitFor('document.querySelector("#editorError").textContent.includes("已損毀")', "server rejection is rendered");
  assert.equal(lastMutation("/api/admin/backups/upload").headers["content-type"], "application/octet-stream");
  await submitFile("backup_file", "backup.vdb", "VDBA-online-restore-payload");
  await editorClosed();
  const upload = lastMutation("/api/admin/backups/upload");
  assert.equal(upload.headers["content-type"], "application/octet-stream");
  assert.equal(upload.raw.toString(), "VDBA-online-restore-payload");
  assert.equal(await cdp.evaluate('[...document.querySelectorAll("tbody tr")].length'), backupRows + 1, "the uploaded backup is listed");

  await cdp.evaluate('[...document.querySelectorAll("tbody tr")].find(row => row.querySelector(\'a[href*="backup-1/download"]\')).querySelectorAll("button").forEach(button => { if (button.textContent.trim() === "還原") button.click(); })');
  await waitFor('document.querySelector("#editorDialog").open');
  assert.equal(await text("#editorTitle"), "線上還原備份");
  await submitEditor({ confirm: "RESTORE", acknowledge_separate_secrets: true });
  await confirm();
  await editorClosed();
  assert.deepEqual(lastMutation("/api/admin/backups/backup-1/restore").body!, {
    confirm: "RESTORE", acknowledge_separate_secrets: true,
  });

  // —— 完整匯出／完整匯入精靈 ——
  await clickText("完整匯出");
  await waitFor('document.querySelector("#exportWizardDialog")?.open === true', "export wizard opens");
  const exportText = await text("#exportWizardDialog");
  for (const step of ["步驟 1：建立或選擇備份", "步驟 2：下載 .vdb 備份檔", "步驟 3：下載環境設定與密鑰清單", "步驟 4：完成清單"]) {
    assert.match(exportText, new RegExp(step), `${step} is listed`);
  }
  const manifestBefore = requests.filter((row) => row.path === "/api/admin/backups/secrets-manifest").length;
  await cdp.evaluate('(() => { const dialog = document.querySelector("#exportWizardDialog"); dialog.querySelector("#editor-wizard_export_confirm").value = "export"; [...dialog.querySelectorAll("button")].find((node) => node.textContent.trim() === "下載環境設定與密鑰清單").click(); })()');
  await waitFor('document.querySelector("#wizardExportManifestStatus").textContent.includes("請輸入大寫 EXPORT")', "manifest refuses a lowercase confirmation");
  assert.equal(requests.filter((row) => row.path === "/api/admin/backups/secrets-manifest").length, manifestBefore, "no manifest request without the typed confirmation");
  await cdp.evaluate('(() => { const dialog = document.querySelector("#exportWizardDialog"); dialog.querySelector("#editor-wizard_export_confirm").value = "EXPORT"; [...dialog.querySelectorAll("button")].find((node) => node.textContent.trim() === "下載環境設定與密鑰清單").click(); })()');
  await waitRequest((row) => row.path === "/api/admin/backups/secrets-manifest" && row.method === "POST");
  assert.deepEqual(lastMutation("/api/admin/backups/secrets-manifest").body!, { confirm: "EXPORT" });
  await waitFor('document.querySelector("#wizardExportManifestStatus").textContent.includes("vidora-secrets.json")', "manifest download confirms");
  const downloadedManifest = join(downloads, "vidora-secrets.json");
  for (let attempt = 0; attempt < 100 && !existsSync(downloadedManifest); attempt++) await sleep(50);
  assert.ok(existsSync(downloadedManifest), "mock secrets manifest must stay in the temporary download directory");
  const manifest = JSON.parse(readFileSync(downloadedManifest, "utf8")) as { format?: string };
  assert.equal(manifest.format, "vidora-secrets");
  await clickText("下載 .vdb 備份檔", "#exportWizardDialog");
  await waitFor('document.querySelector("#wizardExportDownloadStatus").textContent.includes("已開始下載 backup-uploaded")', "the selected backup is downloaded");
  await cdp.evaluate('document.querySelector(\'#exportWizardDialog button[aria-label="關閉視窗"]\').click()');
  await waitFor('!document.querySelector("#exportWizardDialog")', "export wizard closes");

  await clickText("完整匯入");
  await waitFor('document.querySelector("#importWizardDialog")?.open === true', "import wizard opens");
  const importText = await text("#importWizardDialog");
  for (const step of ["步驟 1：上傳 .vdb 備份檔", "步驟 2：（選用）比對環境設定與密鑰清單", "步驟 3：驗證備份完整性", "步驟 4：完整覆蓋還原"]) {
    assert.match(importText, new RegExp(step), `${step} is listed`);
  }
  const uploadsBefore = requests.filter((row) => row.path === "/api/admin/backups/upload").length;
  await cdp.evaluate(`(() => {
    const input = document.querySelector("#wizardImportArchive");
    const transfer = new DataTransfer();
    transfer.items.add(new File(["zip"], "backup.zip", { type: "application/octet-stream" }));
    input.files = transfer.files;
    [...document.querySelectorAll("#importWizardDialog button")].find((node) => node.textContent.trim() === "上傳並登錄").click();
  })()`);
  await waitFor('document.querySelector("#wizardImportUploadStatus").textContent.includes("僅支援 .vdb")', "non-.vdb import is refused in the browser");
  assert.equal(requests.filter((row) => row.path === "/api/admin/backups/upload").length, uploadsBefore);
  await cdp.evaluate(`(() => {
    const input = document.querySelector("#wizardImportArchive");
    const transfer = new DataTransfer();
    transfer.items.add(new File(["VDBA-wizard-restore-payload"], "wizard.vdb", { type: "application/octet-stream" }));
    input.files = transfer.files;
    [...document.querySelectorAll("#importWizardDialog button")].find((node) => node.textContent.trim() === "上傳並登錄").click();
  })()`);
  await waitFor('document.querySelector("#wizardImportUploadStatus").textContent.includes("已上傳並通過驗證")', "archive uploads");
  assert.equal(lastMutation("/api/admin/backups/upload").raw.toString(), "VDBA-wizard-restore-payload");
  await cdp.evaluate(`(() => {
    const input = document.querySelector("#wizardImportManifest");
    const transfer = new DataTransfer();
    transfer.items.add(new File([JSON.stringify({ format: "vidora-secrets", format_version: 1, kek_check: "token", env: { VIDORA_DATABASE_KEY: "db-key-secret-value", VIDORA_SESSION_SECRET: "session-secret-value" } })], "vidora-secrets.json", { type: "application/json" }));
    input.files = transfer.files;
    [...document.querySelectorAll("#importWizardDialog button")].find((node) => node.textContent.trim() === "比對目前環境").click();
  })()`);
  await waitFor('document.querySelector("#wizardImportCheckStatus").textContent.includes("比對完成")', "manifest comparison finishes");
  assert.equal(lastMutation("/api/admin/backups/secrets-manifest/check").body!.format, "vidora-secrets");
  const checkText = await text("#importWizardDialog");
  assert.match(checkText, /金鑰不符/, "a key mismatch is flagged");
  assert.match(checkText, /未設定/, "a missing key is flagged");
  assert.match(checkText, /AWS_REGION/, "extra environment keys are listed by name");
  assert.doesNotMatch(checkText, /db-key-secret-value/, "the comparison never renders secret values");
  await clickText("驗證備份完整性", "#importWizardDialog");
  await waitFor('document.querySelector("#wizardImportValidateStatus").textContent.includes("備份驗證通過")', "archive validation runs");
  await cdp.evaluate('(() => { document.querySelector("#editor-wizard_restore_confirm").value = "restore"; document.querySelector("input[name=wizard_restore_ack]").checked = true; [...document.querySelectorAll("#importWizardDialog button")].find((node) => node.textContent.trim() === "執行完整還原").click(); })()');
  await waitFor('document.querySelector("#wizardImportRestoreStatus").textContent.includes("請輸入大寫 RESTORE")', "restore refuses a lowercase confirmation");
  await cdp.evaluate('(() => { document.querySelector("#editor-wizard_restore_confirm").value = "RESTORE"; document.querySelector("input[name=wizard_restore_ack]").checked = true; [...document.querySelectorAll("#importWizardDialog button")].find((node) => node.textContent.trim() === "執行完整還原").click(); })()');
  await confirm();
  await waitRequest((row) => row.path === "/api/admin/backups/backup-uploaded/restore" && row.method === "POST");
  assert.deepEqual(lastMutation("/api/admin/backups/backup-uploaded/restore").body!, {
    confirm: "RESTORE", acknowledge_separate_secrets: true,
  });
  await waitFor('document.querySelector("#wizardImportRestoreStatus").textContent.includes("系統已完整還原")', "restore completes");
  await cdp.evaluate('document.querySelector(\'#importWizardDialog button[aria-label="關閉視窗"]\').click()');
  await waitFor('!document.querySelector("#importWizardDialog")', "import wizard closes");

  await cdp.evaluate("navigate('pricing')");
  assert.match(await text("#pageContent"), /US\$ 0\.150000/);
  assert.match(await text("#pageContent"), /自動價格目錄/);
  assert.match(await text("#pageContent"), /236/);
  await clickText("立即同步");
  await waitFor("adminState.pending.size === 0");
  assert.equal(lastMutation("/api/admin/pricing/sync").method, "POST");
  await cdp.evaluate('document.querySelector("#createButton").click()');
  await waitFor('document.querySelector("#editorDialog").open');
  await submitEditor({ service_id: "service-2", model: "priced-model", input_usd_per_million: "0.25", output_usd_per_million: "1.5" });
  await editorClosed();
  assert.deepEqual(lastMutation("/api/admin/pricing").body!, { service_id: "service-2", model: "priced-model", input_usd_per_million: "0.25", output_usd_per_million: "1.5" });
  await clickText("編輯");
  await waitFor('document.querySelector("#editorDialog").open');
  assert.equal(await cdp.evaluate('document.querySelector("#editor-service_id").disabled'), true);
  await submitEditor({ input_usd_per_million: "0.3", output_usd_per_million: "1.75" });
  await editorClosed();
  assert.deepEqual(lastMutation("/api/admin/pricing/price-created").body!, { service_id: "service-2", model: "priced-model", input_usd_per_million: "0.3", output_usd_per_million: "1.75" });
  await clickText("刪除");
  await confirm();
  await waitFor("adminState.pending.size === 0");
  assert.equal(lastMutation("/api/admin/pricing/price-created").method, "DELETE");

  await cdp.evaluate("navigate('budgets')");
  assert.match(await text("#pageContent"), /US\$ 10\.000000/);
  await clickText("編輯預算");
  await waitFor('document.querySelector("#editorDialog").open');
  await submitEditor({ global_usd: "20.5", warn_percent: "75", per_owner_usd: "user+tag@example.test=5\nother@example.test=3.25" });
  await editorClosed();
  assert.deepEqual(lastMutation("/api/admin/budgets").body!, {
    currency: "USD", global_usd: "20.5", per_owner_usd: { "user+tag@example.test": "5", "other@example.test": "3.25" }, warn_percent: "75", enforcement: "warn_only",
  });

  await cdp.evaluate("navigate('costs')");
  assert.match(await text("#pageContent"), /US\$ 1\.234567/);
  assert.match(await text("#pageContent"), /不完整/);
  assert.match(await text("#pageContent"), /僅警示/);
  assert.match(await text("#pageContent"), /缺少單價的模型/);
  assert.match(await text("#pageContent"), /test-model/);
  await cdp.evaluate("navigate('quality')");
  assert.match(await text("#pageContent"), /90\.0%/);
  assert.match(await text("#pageContent"), /結束（不含）/);
  assert.match(await text("#pageContent"), /nearest_rank/);

  for (const deniedActivity of [
    { ...operator, admin_capabilities: [...operator.admin_capabilities, "exports.read"] },
    { ...viewer, admin_capabilities: [...viewer.admin_capabilities, "exports.read"] },
    { ...admin, authenticated: false },
  ]) {
    session = deniedActivity;
    const activityStart = requests.length;
    await reload("activity");
    assert.equal(await cdp.evaluate('document.querySelector("[data-section=activity]").hidden'), true);
    await cdp.evaluate("navigate('activity')");
    assert.equal(requests.slice(activityStart).some((row) => row.path === "/api/admin/activity"), false, "activity requires a signed-in full administrator even with exports.read");
  }
  session = operator;
  await reload();
  const operatorNav = await cdp.evaluate<Record<string, boolean>>("Object.fromEntries([...document.querySelectorAll('[data-section]')].map(link => [link.dataset.section, link.hidden]))");
  for (const hidden of ["activity", "backups", "pricing", "budgets", "keys", "retention", "login-rate-limit", "updates"]) assert.equal(operatorNav[hidden], true, `operator cannot open ${hidden}`);
  for (const visible of ["overview", "users", "roles", "alerts", "costs", "quality"]) assert.equal(operatorNav[visible], false, `operator can open ${visible}`);
  await cdp.evaluate("navigate('alerts')");
  assert.equal(await cdp.evaluate('[...document.querySelectorAll("tbody button")].some(node => node.textContent.trim() === "確認")'), true, "operators may acknowledge alerts");

  session = viewer;
  await reload();
  await cdp.evaluate("navigate('alerts')");
  assert.equal(await cdp.evaluate('[...document.querySelectorAll("tbody button")].some(node => node.textContent.trim() === "確認")'), false, "viewers cannot acknowledge alerts");
  await cdp.evaluate("navigate('usage')");
  assert.equal(await cdp.evaluate('document.querySelector("a[download]") !== null'), false, "viewers cannot export CSV");
  await cdp.evaluate("navigate('users')");
  assert.equal(await cdp.evaluate('[...document.querySelectorAll("tbody button")].length'), 0, "viewers cannot mutate users");
  session = admin;
  await reload();

  await cdp.evaluate("navigate('usage')");
  await waitFor('document.querySelectorAll(".usage-group").length === 4');
  assert.match(await text(".list-summary"), /共 4 個影片 · 28 筆請求 · 顯示 1–4 個影片/);
  assert.match(await text("#pageStatus"), /共 4 個影片、28 筆請求/);
  assert.deepEqual(await cdp.evaluate('[...document.querySelectorAll(".usage-group-id")].map(node => node.textContent)'), ["video-3", "video-2", "video-1", "未指定影片"]);
  assert.equal(await cdp.evaluate('document.querySelector(".usage-group .usage-group-body").children.length'), 0, "group events load lazily");
  const groupStart = requests.length;
  await cdp.evaluate('[...document.querySelectorAll(".usage-group")].find(node => node.querySelector(".usage-group-id").textContent === "video-1").querySelector("summary").click()');
  await waitFor('document.querySelectorAll(".usage-event").length === 20', "video group events load");
  const groupRequest = requests.slice(groupStart).find((row) => row.path === "/api/admin/usage")!;
  assert.equal(groupRequest.url.searchParams.get("video_id"), "video-1");
  assert.equal(groupRequest.url.searchParams.get("limit"), "25");
  assert.match(await cdp.evaluate('[...document.querySelectorAll(".usage-group")].find(node => node.querySelector(".usage-group-id").textContent === "video-1").textContent'), /已載入 20 \/ 20 筆事件/);
  assert.equal(await cdp.evaluate('document.querySelector(".usage-event").open'), false, "events start collapsed");
  await cdp.evaluate('document.querySelector(".usage-event summary").click()');
  assert.match(await text(".usage-event"), /Token — \/ —/);
  assert.match(await text(".usage-event"), /影片 IDvideo-1/);
  assert.match(await text(".usage-event"), /操作chat/);
  const orphanStart = requests.length;
  await cdp.evaluate('[...document.querySelectorAll(".usage-group")].find(node => node.querySelector(".usage-group-id").textContent === "未指定影片").querySelector("summary").click()');
  await waitFor('document.querySelectorAll(".usage-event").length === 21', "orphan group events load");
  assert.equal(requests.slice(orphanStart).find((row) => row.path === "/api/admin/usage")!.url.searchParams.get("video_id"), "__none__");
  await cdp.evaluate('document.querySelector(".filter-bar [name=from]").value="2026-06-20"; document.querySelector(".filter-bar [name=to]").value="2026-06-01"; document.querySelector(".filter-bar").requestSubmit()');
  assert.match(await text(".filter-validation"), /起始日期不能晚於結束日期/);
  await cdp.evaluate('document.querySelector(".filter-bar [name=owner]").value="user+tag@example.test"; document.querySelector(".filter-bar [name=q]").value="test&model"; document.querySelector(".filter-bar [name=from]").value="2026-06-01"; document.querySelector(".filter-bar [name=to]").value="2026-06-30"; document.querySelector(".filter-bar").requestSubmit()');
  await waitFor('document.querySelector(".list-summary").textContent.includes("14")');
  const exportUrl = new URL(await cdp.evaluate('document.querySelector("a[download]").href'));
  assert.equal(exportUrl.pathname, "/api/admin/export/usage");
  assert.equal(exportUrl.searchParams.get("q"), "test&model");
  assert.equal(exportUrl.searchParams.get("owner"), "user+tag@example.test");
  assert.equal(exportUrl.searchParams.get("from"), "2026-06-01");
  assert.equal(exportUrl.searchParams.has("offset"), false);
  assert.equal(exportUrl.searchParams.has("group"), false);
  assert.match(await text(".export-note"), /10,000/);
  await clickText("重設");
  await waitFor('document.querySelectorAll(".usage-group").length === 4', "filters reset");
  usageGroupPaging = true;
  await cdp.evaluate("loadSection()");
  await waitFor('document.querySelectorAll(".usage-group").length === 25', "grouped pagination page one");
  assert.match(await text(".list-summary"), /共 124 個影片 · 28 筆請求 · 顯示 1–25 個影片/);
  await clickText("下一頁 →");
  await waitFor('document.querySelector(".list-summary").textContent.includes("26–50")', "grouped pagination page two");
  assert.equal(requests.filter((row) => row.path === "/api/admin/usage" && row.url.searchParams.get("group") === "video").at(-1)!.url.searchParams.get("offset"), "25");
  usageGroupPaging = false;

  await cdp.evaluate("(async () => { await navigate('users'); openUserEditor(); })()");
  await submitEditor({ email: "new@example.test", display_name: "新使用者", monthly_limit: "" });
  await editorClosed();
  assert.equal(lastMutation("/api/admin/users").body!.monthly_limit, null);
  assert.equal(Object.hasOwn(lastMutation("/api/admin/users").body!, "is_admin"), false);
  await cdp.evaluate("openUserEditor()");
  await submitEditor({ email: "blocked@example.test", monthly_limit: "0" });
  await editorClosed();
  assert.equal(lastMutation("/api/admin/users").body!.monthly_limit, 0);
  await clickText("編輯");
  assert.equal(await cdp.evaluate('document.querySelector("#editorForm [name=enabled]").disabled'), true, "admin cannot be disabled");
  assert.equal(await cdp.evaluate('document.querySelector("#editorForm [name=email]").disabled'), true);
  await cdp.evaluate("closeEditor()");

  await cdp.evaluate("openUserEditor({email:'user+tag@example.test', enabled:true, monthly_limit:10})");
  await submitEditor({ enabled: false });
  await confirm(false);
  await waitFor("!adminState.editorBusy");
  assert.equal(await cdp.evaluate('document.querySelector("#editorForm [name=enabled]").disabled'), false);
  const userPath = "/api/admin/users/user%2Btag%40example.test";
  delays.set(userPath, 250);
  await submitEditor({ enabled: false });
  await confirm();
  await waitRequest((row) => row.path === userPath && row.method === "PUT");
  assert.equal(await cdp.evaluate('document.querySelector("#editorForm [name=display_name]").disabled'), true, "save freezes editable fields");
  await editorClosed();
  assert.equal(lastMutation(userPath).body!.enabled, false);
  await clickText("撤銷登入");
  await confirm(false);
  await waitFor("adminState.pending.size === 0");

  await cdp.evaluate("(async () => { await navigate('keys'); openKeyEditor(); })()");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-secret").type'), "password");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-secret").autocomplete'), "new-password");
  await cdp.evaluate('globalThis.closedSecretField=document.querySelector("#editor-secret"); closedSecretField.value="unsaved-test-secret"; void requestCloseEditor()');
  await confirm();
  assert.equal(await cdp.evaluate("closedSecretField.value"), "", "discard clears even detached password input");
  assert.equal(await cdp.evaluate('document.querySelector("#editorFields").childElementCount'), 0);
  await cdp.evaluate("openKeyEditor()");
  await submitEditor({ name: "新的金鑰", secret: "new-test-secret" });
  await editorClosed();
  assert.equal(lastMutation("/api/admin/keys").body!.secret, "new-test-secret");
  assert.equal(await cdp.evaluate('document.body.textContent.includes("new-test-secret")'), false);
  await clickText("編輯 / 輪替");
  await submitEditor({ name: "更新名稱", secret: "" });
  await editorClosed();
  assert.equal(Object.hasOwn(lastMutation("/api/admin/keys/key-1").body!, "secret"), false, "blank rotation leaves existing secret unchanged");
  const environmentRow = await cdp.evaluate('[...document.querySelectorAll("tbody tr")].find(row => row.textContent.includes("環境對話金鑰")).querySelectorAll("button").length');
  assert.equal(environmentRow, 0, "environment key metadata is read-only");
  fault = { path: "/api/admin/keys/key-1", method: "DELETE", status: 409, payload: { error: "金鑰使用中，請先解除綁定" } };
  await clickText("刪除");
  await confirm();
  await waitFor('!document.querySelector("#pageNotice").hidden');
  assert.match(await text("#pageNotice"), /金鑰使用中/);
  assert.equal(lastMutation("/api/admin/keys/key-1").headers["content-type"], "application/json");
  assert.equal(lastMutation("/api/admin/keys/key-1").body!, undefined);

  await cdp.evaluate("navigate('services')");
  assert.match(await text("#pageContent"), /不會自動改回環境服務/);
  assert.match(await text("#pageContent"), /重試 2 次／15 秒 · RPM 6 · TPM 50,000 · RPD 10/, "the service list summarises retry and pacing knobs");
  assert.match(await text("#pageContent"), /今日 12 次（已達 RPD 額度，僅提醒）/, "the advisory RPD figure is flagged once today's count passes it");
  assert.match(await text("#pageContent"), /內建重試 · 不限速 · 今日 3 次/, "environment services show the built-in retry policy");
  assert.match(await text("#pageContent"), /備援 備援對話/, "the service list names each service's backup");
  assert.match(await text(".model-limits-catalog"), /AI 限額目錄/, "the rate-limit catalog panel renders above the services list");
  assert.equal(await cdp.evaluate('document.querySelectorAll(".model-limits-catalog input[data-field]").length'), 12, "every model and tier gets editable RPM/TPM/RPD cells");
  assert.match(await text(".model-limits-catalog"), /models.dev\/ 沒有 RPM／TPM／RPD 資料/, "the panel records why the figures come from vendor docs");
  await cdp.evaluate(`(() => { const input = document.querySelector('.model-limits-catalog input[data-model="gpt-5.5"][data-tier="build"][data-field="rpd"]'); input.value = "1200"; })()`);
  const catalogSaveStart = requests.length;
  const catalogLoadGeneration = await cdp.evaluate<number>("adminState.generation");
  await clickText("儲存限額目錄");
  await waitRequest((row, index) => index >= catalogSaveStart && row.path === "/api/admin/model-limits" && row.method === "PUT");
  const catalogPut = lastMutation("/api/admin/model-limits");
  assert.equal(catalogPut.headers["content-type"], "application/json");
  const savedCatalog = JSON.stringify(catalogPut.body!.document);
  assert.match(savedCatalog, /"rpd":\s*1200/, "the edited figure reaches the structured document");
  assert.match(savedCatalog, /"rpm":\s*5000/, "unedited figures ride along untouched");
  await waitFor(`adminState.generation > ${catalogLoadGeneration} && document.querySelector("#pageContent").getAttribute("aria-busy") === "false"`, "services reload after the catalog is saved");
  keyPaging = true;
  const keyRequestStart = requests.length;
  await clickText("建立自訂設定");
  await waitFor('document.querySelector("#editorDialog").open');
  assert.equal(await text("#editorTitle"), "建立自訂服務設定");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-key_id").options.length'), keys.length + 104);
  assert.deepEqual(await cdp.evaluate('Array.from(document.querySelector("#editor-backup_id").options, (option) => option.value)'), [""], "a transcription service lists no cross-kind backups");
  assert.equal(requests.slice(keyRequestStart).filter((row) => row.path === "/api/admin/keys").length, 2, "service key selector loads all metadata pages");
  await cdp.evaluate(`(() => { const form = document.querySelector("#editorForm"); form.elements.namedItem("base_url").value = "https://managed.example.test/v1"; form.elements.namedItem("key_id").value = "key-1"; })()`);
  const catalogueStart = requests.length;
  await clickEditorButton("讀取可用模型");
  await waitRequest((row, index) => index >= catalogueStart && row.path === "/api/admin/services/models");
  await waitFor('!document.querySelector("#editor-model-options").disabled', "model catalogue is populated");
  const catalogueRequest = requests.slice(catalogueStart).find((row) => row.path === "/api/admin/services/models")!;
  assert.equal(catalogueRequest.method, "POST");
  assert.deepEqual(catalogueRequest.body, { base_url: "https://managed.example.test/v1", protocol: "auto", kind: "transcription", key_id: "key-1" });
  assert.equal(catalogueRequest.headers["content-type"], "application/json");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-model-options").options.length'), 3);
  assert.equal(await cdp.evaluate('JSON.stringify([...document.querySelectorAll("#editor-model-options optgroup")].map((group) => group.label))'), JSON.stringify(["適用於語音轉錄", "其他模型（用途未確認，請自行判斷）"]), "model options are grouped by suitability");
  assert.match(await text(".model-status"), /已讀取 1 個適用於語音轉錄的模型/);
  assert.match(await text(".model-status"), /另有 1 個用途未確認的模型/);
  assert.match(await text(".model-status"), /已隱藏 2 個不相容此服務的模型/);
  await cdp.evaluate(`(() => { const select = document.querySelector("#editor-model-options"); select.value = "picked-model"; select.dispatchEvent(new Event("change")); })()`);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-model").value'), "picked-model");
  await cdp.evaluate('document.querySelector("#editor-secret").value = "temporary-key-not-stored"');
  assert.equal(await cdp.evaluate('document.querySelector("#editor-secret").name'), "", "temporary key never becomes a saved form field");
  const temporaryStart = requests.length;
  await clickEditorButton("讀取可用模型");
  await waitRequest((row, index) => index >= temporaryStart && row.path === "/api/admin/services/models");
  await waitFor('!document.querySelector("#editor-model-options").disabled', "temporary-key model catalogue is populated");
  const temporaryRequest = requests.slice(temporaryStart).find((row) => row.path === "/api/admin/services/models")!;
  assert.equal(temporaryRequest.body!.secret, "temporary-key-not-stored");
  assert.equal(temporaryRequest.body!.kind, "transcription");
  assert.equal(await cdp.evaluate('document.body.textContent.includes("temporary-key-not-stored")'), false);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-model-options").value'), "picked-model");
  await cdp.evaluate(`(() => { const select = document.querySelector("#editor-kind"); select.value = "chat"; select.dispatchEvent(new Event("change")); })()`);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-model-options").disabled'), true);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-model-options").options.length'), 1);
  assert.match(await text(".model-status"), /服務類型已變更/);
  const chatCatalogueStart = requests.length;
  await clickEditorButton("讀取可用模型");
  await waitRequest((row, index) => index >= chatCatalogueStart && row.path === "/api/admin/services/models");
  await waitFor('!document.querySelector("#editor-model-options").disabled', "chat model catalogue is populated");
  const chatRequest = requests.slice(chatCatalogueStart).find((row) => row.path === "/api/admin/services/models")!;
  assert.equal(chatRequest.body!.kind, "chat", "the picker re-reads models for the selected service kind");
  assert.match(await text(".model-status"), /適用於對話的模型/);
  assert.equal(await cdp.evaluate('JSON.stringify([...document.querySelectorAll("#editor-model-options optgroup")].map((group) => group.label))'), JSON.stringify(["適用於對話", "其他模型（用途未確認，請自行判斷）"]));
  assert.deepEqual(await cdp.evaluate('Array.from(document.querySelector("#editor-backup_id").options, (option) => option.value)'), ["", "service-1", "service-2"], "backup options follow the selected service kind");
  await cdp.evaluate(`(() => { const select = document.querySelector("#editor-kind"); select.value = "transcription"; select.dispatchEvent(new Event("change")); })()`);
  await cdp.evaluate(`(() => { const input = document.querySelector("#editor-base_url"); input.value = "https://changed.example.test/v1"; input.dispatchEvent(new Event("input")); })()`);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-model-options").disabled'), true);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-model-options").options.length'), 1);
  assert.match(await text(".model-status"), /重新讀取模型清單/);
  await submitEditor({ base_url: "https://secret@example.test/v1?key=not-allowed" });
  await waitFor('!document.querySelector("#editorError").hidden');
  assert.match(await text("#editorError"), /不可包含帳號密碼/);
  const beforeUnsafeEndpoint = requests.length;
  await submitEditor({ base_url: "http://voice.example.test/v1" });
  await waitFor('!document.querySelector("#editorError").hidden && !adminState.editorBusy');
  assert.match(await text("#editorError"), /僅支援 HTTPS/);
  assert.equal(requests.length, beforeUnsafeEndpoint, "HTTP endpoints are rejected before sending key bindings");
  for (const base_url of ["http://0177.0.0.1:8317/v1", "http://127.1:8317/v1", "http://203.0.113.10:8317/v1"]) {
    await submitEditor({ base_url });
    await waitFor('!document.querySelector("#editorError").hidden && !adminState.editorBusy');
    assert.match(await text("#editorError"), /僅支援 HTTPS/);
    assert.equal(requests.length, beforeUnsafeEndpoint, `${base_url} is rejected before sending key bindings`);
  }
  await submitEditor({ base_url: "http://100.110.146.34:8317/v1", name: "自訂轉錄", key_id: "key-1", retry_count: "5", retry_wait_seconds: "12", rpm: "6", tpm: "50000", rpd: "900" });
  await confirm();
  await editorClosed();
  assert.equal(lastMutation("/api/admin/services").body!.base_url, "http://100.110.146.34:8317/v1", "private HTTP endpoints are saved");
  assert.equal(lastMutation("/api/admin/services").body!.model, "picked-model", "the selected model reaches the create request");
  assert.equal(lastMutation("/api/admin/services").body!.kind, "transcription");
  assert.equal(Object.hasOwn(lastMutation("/api/admin/services").body!, "read_only"), false);
  assert.equal(lastMutation("/api/admin/services").body!.protocol, "auto", "protocol defaults to auto");
  assert.equal(lastMutation("/api/admin/services").body!.backup_id, "", "the backup binding reaches the API");
  assert.deepEqual(
    {
      retry_count: lastMutation("/api/admin/services").body!.retry_count,
      retry_wait_seconds: lastMutation("/api/admin/services").body!.retry_wait_seconds,
      rpm: lastMutation("/api/admin/services").body!.rpm,
      tpm: lastMutation("/api/admin/services").body!.tpm,
      rpd: lastMutation("/api/admin/services").body!.rpd,
    },
    { retry_count: 5, retry_wait_seconds: 12, rpm: 6, tpm: 50000, rpd: 900 },
    "call limits reach the API as JSON numbers",
  );
  keyPaging = false;
  await clickText("編輯");
  await waitFor('document.querySelector("#editorDialog").open');
  assert.equal(await cdp.evaluate('document.querySelector("#editor-kind").disabled'), true, "managed service kind cannot change");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-base_url").maxLength'), 1000);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-model").maxLength'), 160);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-retry_count").value'), "2", "the editor loads the saved retry count");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-retry_wait_seconds").value'), "15", "the editor loads the saved error wait");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-rpm").value'), "6");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-tpm").value'), "50000");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-rpd").value'), "10");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-backup_id").value'), "service-2", "the editor loads the saved backup service");
  assert.deepEqual(await cdp.evaluate('Array.from(document.querySelector("#editor-backup_id").options, (option) => option.value)'), ["", "service-2"], "a service cannot back itself up");
  assert.deepEqual(
    await cdp.evaluate('Array.from(document.querySelector("#editor-protocol").options, (option) => option.value)'),
    ["auto", "openai", "gemini", "openai_compatible"],
  );
  assert.deepEqual(
    await cdp.evaluate('Array.from(document.querySelector("#editor-limits_tier").options, (option) => option.value)'),
    ["", "openai:build", "openai:grow"],
    "the tier selector lists 自訂 plus every catalog tier",
  );
  await cdp.evaluate(`(() => { const model = document.querySelector("#editor-model"); model.value = "gpt-5.5-20260101"; model.dispatchEvent(new Event("input")); })()`);
  await cdp.evaluate(`(() => { const select = document.querySelector("#editor-limits_tier"); select.value = "openai:grow"; select.dispatchEvent(new Event("change")); })()`);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-rpm").disabled'), true, "tier-bound pacing fields lock to the catalog");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-tpm").value'), "30000000", "the bound tier fills the catalog figures");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-rpm").value'), "6", "a figure above the manual field cap keeps the manual value");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-rpd").value'), "10", "an unpublished figure keeps the manual value");
  assert.match(await text(".tier-status"), /OpenAI — Grow（GPT-5\.5）：RPM 15,000 · TPM 30,000,000/, "the tier status shows the exact catalog figures");
  await cdp.evaluate(`(() => { const select = document.querySelector("#editor-limits_tier"); select.value = ""; select.dispatchEvent(new Event("change")); })()`);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-rpm").disabled'), false, "switching back to 自訂 unlocks the fields");
  await cdp.evaluate("closeEditor()");
  await cdp.evaluate("openServiceEditor()");
  await waitFor('document.querySelector("#editorDialog").open');
  assert.equal(await cdp.evaluate('document.querySelector("#editor-retry_count").value'), "3", "new services default to three retries");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-retry_wait_seconds").value'), "30", "new services default to a thirty-second error wait");
  assert.equal(await cdp.evaluate('document.querySelector("#editor-rpm").value'), "0", "new services default to no pacing cap");
  assert.deepEqual(await cdp.evaluate('Array.from(document.querySelector("#editor-backup_id").options, (option) => option.value)'), ["", "service-1", "service-2"], "a new chat service can name any same-kind backup");
  await submitEditor({ name: "備用服務", base_url: "https://backup.example.test/v1", protocol: "gemini", model: "backup-model", key_id: "key-1", backup_id: "service-1", is_default: false });
  await waitFor('document.querySelector("#confirmDialog").open');
  assert.match(await text("#confirmMessage"), /沒有啟用中的預設服務/);
  assert.match(await text("#confirmMessage"), /自動改用備援服務/, "the confirmation explains the failover binding");
  await confirm(false);
  await waitFor("!adminState.editorBusy");
  await cdp.evaluate("closeEditor()");
  await clickText("測試連線");
  await waitFor('document.querySelector(".test-result") !== null');
  assert.match(await text("#detailContent"), /SAY HI.*測試回覆：HI/s);
  assert.equal(lastMutation("/api/admin/services/service-1/test").headers["content-type"], "application/json");
  await cdp.evaluate("closeDetail()");

  await cdp.evaluate(`(() => {
    const nativeClick = HTMLInputElement.prototype.click;
    HTMLInputElement.prototype.click = function() {
      if (this.type === "file" && this.accept.includes(".wav")) {
        const transfer = new DataTransfer();
        transfer.items.add(new File(["fixture audio sample"], "model-test.wav", { type: "audio/wav" }));
        this.files = transfer.files;
        this.dispatchEvent(new Event("change", { bubbles: true }));
        HTMLInputElement.prototype.click = nativeClick;
        return;
      }
      return nativeClick.call(this);
    };
  })()`);
  const transcriptionStart = requests.length;
  await clickText("測試轉錄");
  await waitRequest((row, index) => index >= transcriptionStart && row.path === "/api/admin/services/env-transcription/test-transcription");
  await waitFor('document.querySelector(".test-result") !== null');
  const transcriptionRequest = lastMutation("/api/admin/services/env-transcription/test-transcription");
  assert.equal(transcriptionRequest.headers["content-type"], "application/octet-stream");
  assert.equal(transcriptionRequest.headers["x-audio-extension"], ".wav");
  assert.equal(transcriptionRequest.raw.toString(), "fixture audio sample");
  assert.match(await text("#detailContent"), /轉錄測試成功.*音訊與逐字稿均未保存/s);
  await cdp.evaluate("closeDetail()");

  delays.set("/api/admin/services/service-1/test", 250);
  const serviceTestStart = requests.length;
  await clickText("測試連線");
  await waitRequest((row, index) => index >= serviceTestStart && row.path === "/api/admin/services/service-1/test");
  await cdp.evaluate("showRecord('另一份紀錄', [['狀態', '保留此內容']])");
  await sleep(350);
  assert.equal(await text("#detailContent"), "狀態保留此內容", "late connection tests do not replace another detail view");
  await cdp.evaluate("closeDetail()");

  await cdp.evaluate("navigate('errors')");
  await cdp.evaluate('document.querySelector(".filter-bar [name=resolved]").value="0"; document.querySelector(".filter-bar").requestSubmit()');
  await waitFor('document.querySelector(".list-summary") !== null');
  assert.equal(requests.filter((row) => row.path === "/api/admin/errors").at(-1)!.url.searchParams.get("resolved"), "0");
  await clickText("標記已處理");
  await waitFor("adminState.pending.size === 0");
  assert.equal(lastMutation("/api/admin/errors/error-1").body!.resolved, true);
  assert.equal(await cdp.evaluate('document.querySelector(".empty-state") !== null'), true);

  await cdp.evaluate("navigate('jobs')");
  await clickText("轉錄重試設定");
  await waitFor('document.querySelector("#editorDialog").open');
  assert.equal(await cdp.evaluate('document.querySelector("#editor-transcription_retry_count").value'), "3");
  await submitEditor({ transcription_retry_count: "2", transcription_retry_delay_seconds: "45" });
  await editorClosed();
  assert.deepEqual(lastMutation("/api/admin/transcription-retries").body!, {
    transcription_retry_count: 2, transcription_retry_delay_seconds: 45,
  });
  await clickText("詳情 / 日誌");
  await waitFor('document.querySelectorAll(".log-list li").length === 100');
  await clickText("載入較後的日誌", "#detailContent");
  await waitFor('document.querySelectorAll(".log-list li").length === 102');
  assert.equal(requests.filter((row) => /\/logs$/.test(row.path)).at(-1)!.url.searchParams.get("after"), "100");
  await cdp.evaluate("closeDetail()");
  await clickText("取消");
  await confirm();
  await waitFor("adminState.pending.size === 0");
  assert.equal(lastMutation("/api/admin/jobs/job-1/cancel").headers["content-type"], "application/json");
  await clickText("重試");
  await confirm();
  await waitFor("adminState.pending.size === 0");
  assert.ok(lastMutation("/api/admin/jobs/job-2/retry"));

  await cdp.evaluate("navigate('login-rate-limit')");
  assert.equal(await cdp.evaluate('document.querySelector("#login-limit-attempts").value'), "10");
  await cdp.evaluate('document.querySelector("#login-limit-attempts").value="5"; document.querySelector(".retention-form").requestSubmit(); document.querySelector(".retention-form").requestSubmit()');
  await waitFor('!document.querySelector(".retention-form button").disabled');
  assert.equal(lastMutation("/api/admin/login-rate-limit").body!.attempts, 5);
  assert.equal(requests.filter((row) => row.path === "/api/admin/login-rate-limit" && row.method === "PUT").length, 1, "login policy blocks duplicate submissions");
  await cdp.evaluate("loadSection()");
  assert.equal(await cdp.evaluate('document.querySelector("#login-limit-attempts").value'), "5");

  await cdp.evaluate("navigate('retention')");
  await cdp.evaluate('document.querySelector("#retention-usage_days").value="60"; document.querySelector("#retention-usage_days").dispatchEvent(new Event("input", {bubbles:true}))');
  assert.equal(await cdp.evaluate("adminState.retentionDirty"), true);
  await cdp.evaluate("void navigate('health')");
  await confirm(false);
  assert.equal(await cdp.evaluate("adminState.active"), "retention");
  await cdp.evaluate('document.querySelector(".retention-form").requestSubmit()');
  await waitFor('document.querySelector("#confirmDialog").open');
  assert.equal(await cdp.evaluate('document.querySelector("#retention-usage_days").disabled'), true);
  await confirm();
  await waitFor('!adminState.retentionBusy && !adminState.retentionDirty && document.querySelector("#retention-usage_days").value === "60"');
  assert.equal(lastMutation("/api/admin/retention").body!.usage_days, 60);
  await clickText("立即清理過期紀錄");
  await confirm();
  await waitFor("!adminState.retentionBusy");
  assert.match(await text("#toast"), /使用 2 筆、錯誤 1 筆、稽核 0 筆/);
  assert.match(await text("#pageContent"), /不會因清理而重新取得額度/);

  const usageStart = requests.length;
  delays.set("/api/admin/usage", 350);
  await cdp.evaluate("void navigate('usage')");
  await waitRequest((row, index) => index >= usageStart && row.path === "/api/admin/usage");
  await cdp.evaluate("navigate('health')");
  await sleep(450);
  assert.match(await text("#pageContent"), /本機系統檢查正常/);
  assert.equal(await cdp.evaluate("adminState.active"), "health", "stale list responses do not repaint a new section");

  fault = { path: "/api/admin/health", status: 503, payload: { error: malicious } };
  await cdp.evaluate("loadSection()");
  assert.match(await text(".failure-state"), /<img src=x/);
  assert.equal(await cdp.evaluate('document.querySelector("#pageContent img") !== null'), false);
  fault = { path: "/api/admin/health", type: "text/html", payload: "<html>not JSON</html>" };
  await cdp.evaluate("loadSection()");
  assert.match(await text(".failure-state"), /資料格式不正確/);
  await cdp.evaluate("loadSection()");

  await cdp.send("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await waitFor('document.querySelector("#adminSidebar").inert');
  assert.equal(await cdp.evaluate("document.documentElement.scrollWidth > window.innerWidth"), false, "mobile page does not horizontally overflow");
  await cdp.evaluate('document.querySelector("#openNavButton").click()');
  assert.equal(await cdp.evaluate('document.querySelector("#mainContent").inert'), true);
  assert.equal(await cdp.evaluate('document.querySelector("#adminSidebar").inert'), false);
  await cdp.evaluate('document.querySelector("#closeNavButton").click()');
  assert.equal(await cdp.evaluate('document.querySelector("#mainContent").inert'), false);
  assert.equal(await cdp.evaluate('document.querySelector("#adminSidebar").inert'), true);
  await cdp.send("Emulation.clearDeviceMetricsOverride");

  // Design audit: the console stays readable and operable on a desktop, a tablet and a touch phone.
  const AUDITED_SECTIONS = ["overview", "users", "roles", "jobs", "activity", "services", "keys", "usage", "costs", "quality", "pricing", "budgets", "alerts", "backups", "errors", "audit", "health", "updates", "login-rate-limit", "retention"];
  const audit = `(${layoutAudit.toString()})()`;
  const settled = (selector: string) => waitFor(`${selector}.getAnimations().length === 0`, `${selector} stops animating`);
  for (const [width, height, touch] of [[1440, 900, false], [1024, 768, false], [390, 844, true]]) {
    await cdp.send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: touch });
    await cdp.send("Emulation.setTouchEmulationEnabled", { enabled: touch, maxTouchPoints: touch ? 5 : 1 });
    assert.equal(await cdp.evaluate('matchMedia("(pointer:coarse)").matches'), touch, "touch emulation switches the pointer media feature");
    for (const section of AUDITED_SECTIONS) {
      await cdp.evaluate(`navigate(${JSON.stringify(section)})`);
      if (section === "usage") {
        await cdp.evaluate('document.querySelector(".usage-group summary").click()');
        await waitFor('document.querySelectorAll(".usage-event").length > 0', "usage events load");
        await cdp.evaluate('document.querySelector(".usage-event summary").click()');
      }
      await waitFor('[...document.querySelectorAll(".table-scroll")].every((node) => (node.scrollWidth > node.clientWidth + 1) === node.hasAttribute("tabindex"))', `${section}: a table is a focusable scroll region only while it scrolls`);
      assert.deepEqual(await cdp.evaluate(audit), [], `${section} at ${width}px`);
    }
    await cdp.evaluate("navigate('alerts')");
    await cdp.evaluate("openAlertSettings()");
    await waitFor('document.querySelector("#editorDialog").open');
    await settled('document.querySelector("#editorDialog")');
    assert.deepEqual(await cdp.evaluate(audit), [], `the long editor dialog at ${width}px`);
    await cdp.evaluate("closeEditor()");
    await cdp.evaluate('void askConfirm("永久刪除這把 AI 金鑰？", "將刪除「團隊金鑰」的加密金鑰。刪除後無法還原；使用中的金鑰須先解除服務綁定。", "確認刪除")');
    await settled('document.querySelector("#confirmDialog")');
    assert.deepEqual(await cdp.evaluate(audit), [], `the confirmation at ${width}px`);
    await cdp.evaluate("settleConfirmation(false)");
    await cdp.evaluate("showRecord('服務錯誤詳情', errorFields({ id: 'error-1', owner: 'user+tag@example.test', source: 'ai', operation: 'chat', service_id: 'service-1', job_id: null, video_id: 'video-1', resolved: false, created_at: '2026-06-15T12:30:00Z', message: '服務暫時不可用，請稍後再試。' }))");
    await settled('document.querySelector("#detailDialog")');
    assert.deepEqual(await cdp.evaluate(audit), [], `the record details at ${width}px`);
    await cdp.evaluate("closeDetail()");
    if (touch) {
      await cdp.evaluate('document.querySelector("#openNavButton").click()');
      await settled('document.querySelector("#adminSidebar")');
      assert.deepEqual(await cdp.evaluate(audit), [], `the navigation drawer at ${width}px`);
      await cdp.evaluate('document.querySelector("#closeNavButton").click()');
      await settled('document.querySelector("#adminSidebar")');
    }
  }
  await cdp.send("Emulation.setTouchEmulationEnabled", { enabled: false });
  await cdp.send("Emulation.clearDeviceMetricsOverride");

  await cdp.evaluate("(async () => { await navigate('keys'); openKeyEditor(); })()");
  fault = { path: "/api/admin/keys", method: "POST", status: 503, payload: { error: "請設定 VIDORA_KEY_ENCRYPTION_KEY" } };
  await submitEditor({ name: "設定檢查", secret: "never-display-test-secret" });
  await waitFor('!document.querySelector("#editorError").hidden');
  assert.match(await text("#editorError"), /VIDORA_KEY_ENCRYPTION_KEY/);
  assert.equal(await cdp.evaluate('document.querySelector("#editor-secret").disabled'), false);
  fault = { path: "/api/admin/keys", method: "POST", status: 401, payload: { error: "session expired" } };
  await cdp.evaluate('globalThis.expiringSecretField=document.querySelector("#editor-secret"); document.querySelector("#editorForm").requestSubmit()');
  await waitFor('!document.querySelector("#authGate").hidden');
  assert.equal(await cdp.evaluate('document.querySelector("#adminShell").hidden'), true);
  assert.equal(await cdp.evaluate('document.querySelector("#pageContent").childElementCount'), 0);
  assert.equal(await cdp.evaluate('document.querySelector("dialog[open]") !== null'), false);
  assert.equal(await cdp.evaluate("expiringSecretField.value"), "", "expired sessions clear password fields");
  assert.equal(await cdp.evaluate("adminState.authorized"), false);
  assert.equal(await text("#authTitle"), "請先登入");
  assert.equal(await cdp.evaluate('document.querySelector("#authActions a").getAttribute("href")'), "/login");
  await cdp.evaluate("bootstrap()");
  fault = { path: "/api/admin/keys", status: 403, payload: { error: "forbidden" } };
  await cdp.evaluate("loadSection()");
  assert.match(await text("#authMessage"), /無法在前台自行提升權限/);
  assert.equal(await text("#authTitle"), "需要管理員權限");

  for (const request of requests.filter((row) => row.method !== "GET")) {
    const expected = request.path === "/api/admin/backups/upload" || request.path.endsWith("/test-transcription") ? "application/octet-stream" : "application/json";
    assert.equal(request.headers["content-type"], expected, `${request.method} ${request.path} sends ${expected} content type`);
  }
  assert.deepEqual(runtimeErrors, [], "no browser runtime exceptions");
  console.log(`ADMIN_FRONTEND_HARNESS_OK (${requests.length} requests; auth, all sections, forms, filters, paging, keys, actions, races, mobile, expiry)`);
} finally {
  if (browserCDP) {
    try { await Promise.race([browserCDP.send("Browser.close"), sleep(1000, undefined, { ref: false })]); }
    catch (_) { /* Closing can disconnect before the acknowledgement. */ }
    browserCDP.socket.close();
  }
  cdp?.socket.close();
  if (processHandle?.pid) {
    if (!browserCDP) processHandle.kill();
    if (!(await Promise.race([browserExited, sleep(3000, false, { ref: false })]))) {
      processHandle.kill("SIGKILL");
      await browserExited;
    }
  }
  server.closeAllConnections();
  await new Promise((resolve) => server.close(resolve));
  for (let attempt = 0; attempt < 8; attempt++) {
    try { rmSync(profile, { recursive: true, force: true }); break; }
    catch (error) { if (attempt === 7) throw error; await sleep(250); }
  }
}
