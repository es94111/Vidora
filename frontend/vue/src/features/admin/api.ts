/**
 * Typed admin API facade (W12/W13) over the shared AdminClient.
 *
 * Every URL, parameter name and body field matches the legacy calls
 * line-for-line (admin.ts / admin-operations.ts / admin-updates.ts call
 * sites noted per method). Transport policy is inherited from the client:
 * - single-shot `runOnce` — admin operations are never blindly resent (X29),
 * - 401 is reported once to `onUnauthorized` and never starts a resend loop
 *   (A07/A10: the Go handlers stay the final authority),
 * - payloads are narrowed by the feature decoders (5.3: no `as T`).
 *
 * Sensitive values (key secrets, temporary keys, webhook URLs) travel as
 * request bodies only — never logged, never cached here (X16/M03/M12).
 */
import { decodePromptOverview, promptAdminPath, type PromptOverview } from "../ask/promptReviewApi";
import type { AdminClient } from "../../api/clients/admin";
import {
  decodeActionResult,
  decodeActivityEvent,
  decodeActivityRow,
  decodeAdminSession,
  decodeAlertRow,
  decodeAlertSettings,
  decodeApiRateLimitsData,
  decodeAuditRow,
  decodeBackupRow,
  decodeBackupSettings,
  decodeBudgetsData,
  decodeCostsData,
  decodeErrorRow,
  decodeFeedbackRow,
  decodeGDriveStatus,
  decodeMegaS4Status,
  decodeTunnelStatus,
  decodeHealthData,
  decodeJobLogRow,
  decodeJobRow,
  decodeKeyRow,
  decodeLimitsCatalog,
  decodeListPayload,
  decodeLoginRateLimitData,
  decodeMembershipSettings,
  decodeModelsResult,
  decodeOverviewData,
  decodePricingRow,
  decodeQualityData,
  decodeReadingTTSData,
  decodeRetentionData,
  decodeServiceRow,
  decodeShareList,
  decodeTranscriptionRetrySettings,
  decodeUpdateStatus,
  decodeUsageGroup,
  decodeUsageRow,
  decodeUserRow,
  decodeWebSearchData,
  type AdminActionResult,
  type AdminActivityEvent,
  type AdminActivityRow,
  type AdminAlertRow,
  type AdminAlertSettings,
  type AdminApiRateLimitsData,
  type AdminAuditRow,
  type AdminBackupRow,
  type AdminBackupSettings,
  type AdminBudgetsData,
  type AdminCostsData,
  type AdminErrorRow,
  type AdminFeedbackRow,
  type AdminGDriveStatus,
  type AdminHealthData,
  type AdminMegaS4Status,
  type AdminTunnelStatus,
  type AdminJobLogRow,
  type AdminJobRow,
  type AdminKeyRow,
  type AdminLimitsCatalog,
  type AdminLimitsDocument,
  type AdminListPayload,
  type AdminLoginRateLimitData,
  type AdminMembershipSettings,
  type AdminModelsResult,
  type AdminOverviewData,
  type AdminPricingRow,
  type AdminQualityData,
  type AdminReadingTTSData,
  type AdminRetentionData,
  type AdminServiceRow,
  type AdminSessionInfo,
  type AdminShareRow,
  type AdminTranscriptionRetrySettings,
  type AdminUpdateStatus,
  type AdminUsageGroup,
  type AdminUsageRow,
  type AdminUserRow,
  type AdminWebSearchData,
} from "./types";
import type { AdminSectionId } from "./sections";
import { decodeResticStatus, type ResticSchedule, type ResticStatus } from "./restic";

/** Legacy usage-event sentinel for "no video" groups (admin.ts:2028). */
export const USAGE_NO_VIDEO = "__none__";

export interface AdminListQuery {
  filters?: Record<string, string>;
  limit?: number;
  offset?: number;
  /** `group=video` (grouped usage list) — omitted for exports and lookups. */
  group?: string;
}

function listQueryString(query: AdminListQuery): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query.filters ?? {})) {
    const trimmed = String(value ?? "").trim();
    if (trimmed) params.set(key, trimmed);
  }
  if (query.group) params.set("group", query.group);
  if (query.limit !== undefined) params.set("limit", String(query.limit));
  if (query.offset !== undefined) params.set("offset", String(query.offset));
  const text = params.toString();
  return text ? `?${text}` : "";
}

/* ── request body shapes (legacy Admin*SaveBody verbatim) ─────────────── */

export interface AdminUserSaveBody {
  display_name: string;
  enabled: boolean;
  monthly_limit: number | null;
  membership_role?: string;
  email?: string;
}

export interface AdminKeySaveBody {
  name: string;
  enabled: boolean;
  /** Write-only: sent once, never read back (M03). Omit to keep the old key. */
  secret?: string;
}

export interface AdminServiceSaveBody {
  name: string;
  kind: string;
  base_url: string;
  protocol: string;
  model: string;
  key_id: string;
  backup_id: string;
  enabled: boolean;
  is_default: boolean;
  retry_count: number;
  retry_wait_seconds: number;
  rpm: number;
  tpm: number;
  rpd: number;
  limits_tier: string;
}

export interface AdminModelsQuery {
  base_url: string;
  protocol: string;
  kind: string;
  key_id: string;
  /** Temporary key: rides along with this read only (M03 — never stored). */
  secret?: string;
}

export interface AdminUpdateInstallBody {
  confirm: "UPDATE";
  expected_image_id: string;
}

export interface AdminApi {
  /** GET /api/session (admin.ts:3434 bootstrap). */
  readSection(section: AdminSectionId, query: AdminListQuery, signal?: AbortSignal): Promise<AdminSectionResult>;
  readSectionExtra(section: "users" | "services", signal?: AbortSignal): Promise<AdminSectionExtra>;

  /** GET /api/admin/usage?video_id=… (admin.ts:2036 loadUsageGroup). */
  listUsageEvents(videoId: string | null, limit: number, offset: number, signal?: AbortSignal): Promise<AdminListPayload<AdminUsageRow>>;
  /** GET /api/admin/activity/watch/{id}/events (admin.ts:1835). */
  listWatchEvents(activityId: string, limit: number, offset: number, signal?: AbortSignal): Promise<AdminListPayload<AdminActivityEvent>>;
  /** GET /api/admin/jobs/{id}/logs?after=… (admin.ts:2206). */
  listJobLogs(jobId: string, after: string | number, limit: number, signal?: AbortSignal): Promise<AdminListPayload<AdminJobLogRow>>;

  /** POST/PUT /api/admin/users[/{email}] (admin.ts:2319). */
  saveUser(user: AdminUserRow | null, body: AdminUserSaveBody): Promise<AdminActionResult>;
  /** POST /api/admin/users/{email}/revoke-sessions (admin.ts:1891). */
  revokeUserSessions(email: string): Promise<AdminActionResult>;
  /** GET /api/admin/users/{email}/shares (admin.ts:2353). */
  listUserShares(email: string, signal?: AbortSignal): Promise<AdminShareRow[]>;
  /** POST /api/admin/users/{email}/shares/{id}/revoke (admin.ts:2364). */
  revokeUserShare(email: string, shareId: string): Promise<AdminActionResult>;
  /** POST /api/admin/membership/settings (admin.ts:2334). */
  saveMembershipSettings(body: { registration_open: boolean }): Promise<AdminActionResult>;

  /** POST/PUT /api/admin/keys[/{id}] (admin.ts:2390). */
  saveKey(key: AdminKeyRow | null, body: AdminKeySaveBody): Promise<AdminActionResult>;
  /** DELETE /api/admin/keys/{id} (admin.ts:1923). */
  deleteKey(keyId: string): Promise<AdminActionResult>;

  /** POST/PUT /api/admin/services[/{id}] (admin.ts:2872). */
  saveService(service: AdminServiceRow | null, body: AdminServiceSaveBody): Promise<AdminActionResult>;
  /** DELETE /api/admin/services/{id} (admin.ts:1909). */
  deleteService(serviceId: string): Promise<AdminActionResult>;
  /** POST /api/admin/services/{id}/test (admin.ts:2138). */
  testService(serviceId: string, signal?: AbortSignal): Promise<AdminActionResult>;
  /** POST /api/admin/services/{id}/test-transcription (admin.ts:2175-2179). */
  testTranscription(serviceId: string, file: Blob, extension: string, signal?: AbortSignal): Promise<AdminActionResult>;
  /** POST /api/admin/services/models (admin.ts:2705-2708). */
  readModels(body: AdminModelsQuery, signal?: AbortSignal): Promise<AdminModelsResult>;
  /** PUT /api/admin/model-limits (admin.ts:2591). */
  saveModelLimits(document: AdminLimitsDocument): Promise<AdminActionResult>;

  /** PUT /api/admin/errors/{id} `{ resolved }` (admin.ts:1941). */
  setErrorResolved(errorId: string, resolved: boolean): Promise<AdminActionResult>;
  /** POST /api/admin/jobs/{id}/cancel (admin.ts:1971). */
  cancelJob(jobId: string): Promise<AdminActionResult>;
  /** POST /api/admin/jobs/{id}/retry (admin.ts:1975). */
  retryJob(jobId: string): Promise<AdminActionResult>;
  /** GET/PUT /api/admin/transcription-retries (admin-operations.ts:693/707). */
  getTranscriptionRetries(signal?: AbortSignal): Promise<AdminTranscriptionRetrySettings>;
  saveTranscriptionRetries(body: { transcription_retry_count: number; transcription_retry_delay_seconds: number }): Promise<AdminActionResult>;

  /** PUT /api/admin/alerts/{id} `{ acknowledged }` (admin-operations.ts:336). */
  acknowledgeAlert(alertId: string): Promise<AdminActionResult>;
  /** GET/PUT /api/admin/alerts/settings (admin-operations.ts:717/778). */
  getAlertSettings(signal?: AbortSignal): Promise<AdminAlertSettings>;
  saveAlertSettings(body: Record<string, unknown>): Promise<AdminActionResult>;

  /** GET/PUT /api/admin/backups/settings (admin-operations.ts:785/804). */
  getBackupSettings(signal?: AbortSignal): Promise<AdminBackupSettings>;
  saveBackupSettings(body: { enabled: boolean; daily_utc: string; retain_count: number; max_archive_bytes: number }): Promise<AdminActionResult>;
  /** POST /api/admin/backups (admin-operations.ts:983). */
  createBackup(): Promise<AdminActionResult>;
  /** POST /api/admin/backups/upload (admin-operations.ts:838-845). */
  uploadBackup(file: Blob, signal?: AbortSignal): Promise<AdminActionResult>;
  /** POST /api/admin/backups/{id}/validate (admin-operations.ts:355). */
  validateBackup(backupId: string): Promise<AdminActionResult>;
  /** POST /api/admin/backups/{id}/restore (admin-operations.ts:897-901, X29: never resent). */
  restoreBackup(backupId: string): Promise<AdminActionResult>;
  /** DELETE /api/admin/backups/{id} (admin-operations.ts:370). */
  deleteBackup(backupId: string): Promise<AdminActionResult>;

  /** POST /api/admin/gdrive/connect (admin.ts:3166). */
  connectGDrive(): Promise<AdminActionResult>;
  /** POST /api/admin/gdrive/sync (admin.ts:3137). */
  syncGDrive(): Promise<AdminActionResult>;
  /** POST /api/admin/gdrive/disconnect (admin.ts:3155). */
  disconnectGDrive(): Promise<AdminActionResult>;

  /** GET /api/admin/megas4 — 只讀狀態（搬移進度輪詢用，不經 section 載入路徑）。 */
  getMegaS4(signal?: AbortSignal): Promise<AdminMegaS4Status>;
  /** PUT /api/admin/megas4 — secret_key 留空表示不變更。 */
  saveMegaS4(body: Record<string, unknown>): Promise<AdminActionResult>;
  /** POST /api/admin/megas4/test — 以表單候選值測試連線。 */
  testMegaS4(body: Record<string, unknown>): Promise<AdminActionResult>;
  /** POST /api/admin/megas4/backup — 上傳最新一份本機備份。 */
  backupMegaS4(): Promise<AdminActionResult>;
  /** POST /api/admin/megas4/migrate — 啟動既有本機影片搬移到 bucket 的背景作業。 */
  migrateMegaS4(): Promise<AdminActionResult>;
  saveResticSchedule(body: ResticSchedule): Promise<AdminActionResult>;
  runResticBackup(): Promise<AdminActionResult>;
  /** GET /api/admin/tunnel — 只讀狀態（狀態輪詢用，不經 section 載入路徑）。 */
  getTunnel(signal?: AbortSignal): Promise<AdminTunnelStatus>;
  /** PUT /api/admin/tunnel — token 留空表示不變更；儲存立即生效、不需重啟。 */
  saveTunnel(body: Record<string, unknown>): Promise<AdminActionResult>;

  /** POST /api/admin/updates/check (admin-updates.ts:177). */
  checkUpdates(): Promise<AdminUpdateStatus>;
  /** POST /api/admin/updates/install (admin-updates.ts:170-177). */
  installUpdate(body: AdminUpdateInstallBody, signal?: AbortSignal): Promise<AdminUpdateStatus>;

  /** POST/PUT/DELETE /api/admin/pricing[/{id}] (admin-operations.ts:939/398). */
  savePricing(price: AdminPricingRow | null, body: Record<string, unknown>): Promise<AdminActionResult>;
  deletePricing(priceId: string): Promise<AdminActionResult>;
  /** POST /api/admin/pricing/sync (admin-operations.ts:409). */
  syncPricing(): Promise<AdminActionResult>;

  /** PUT /api/admin/budgets (admin-operations.ts:967). */
  saveBudgets(body: Record<string, unknown>): Promise<AdminActionResult>;

  /** PUT /api/admin/retention (admin.ts:3376). */
  saveRetention(body: { usage_days: number; error_days: number; audit_days: number }): Promise<AdminActionResult>;
  /** POST /api/admin/retention/cleanup (admin.ts:3404). */
  cleanupRetention(): Promise<AdminActionResult>;
  /** PUT /api/admin/login-rate-limit (admin.ts:2975). */
  saveLoginRateLimit(body: Record<string, number>): Promise<AdminActionResult>;
  /** PUT /api/admin/api-rate-limits (admin.ts:3228). */
  saveApiRateLimits(body: Record<string, Record<string, number | boolean>>): Promise<AdminActionResult>;
  /** PUT /api/admin/web-search (admin.ts:3315). */
  saveWebSearch(body: Record<string, string | boolean>): Promise<AdminActionResult>;
  saveReadingTTS(body: Record<string, string | boolean>): Promise<AdminActionResult>;
}

export type AdminSectionResult =
  | { kind: "overview"; data: AdminOverviewData }
  | { kind: "users"; data: AdminListPayload<AdminUserRow> }
  | { kind: "services"; data: AdminListPayload<AdminServiceRow> }
  | { kind: "keys"; data: AdminListPayload<AdminKeyRow> }
  | { kind: "usage"; data: AdminListPayload<AdminUsageGroup> }
  | { kind: "activity"; data: AdminListPayload<AdminActivityRow> }
  | { kind: "errors"; data: AdminListPayload<AdminErrorRow> }
  | { kind: "feedback"; data: AdminListPayload<AdminFeedbackRow> }
  | { kind: "audit"; data: AdminListPayload<AdminAuditRow> }
  | { kind: "jobs"; data: AdminListPayload<AdminJobRow> }
  | { kind: "alerts"; data: AdminListPayload<AdminAlertRow> }
  | { kind: "backups"; data: AdminListPayload<AdminBackupRow> }
  | { kind: "restic"; data: ResticStatus }
  | { kind: "pricing"; data: AdminListPayload<AdminPricingRow> }
  | { kind: "costs"; data: AdminCostsData }
  | { kind: "quality"; data: AdminQualityData }
  | { kind: "budgets"; data: AdminBudgetsData }
  | { kind: "health"; data: AdminHealthData }
  | { kind: "updates"; data: AdminUpdateStatus }
  | { kind: "retention"; data: AdminRetentionData }
  | { kind: "login-rate-limit"; data: AdminLoginRateLimitData }
  | { kind: "api-rate-limits"; data: AdminApiRateLimitsData }
  | { kind: "web-search"; data: AdminWebSearchData }
  | { kind: "reading-tts"; data: AdminReadingTTSData }
  | { kind: "google-drive"; data: AdminGDriveStatus }
  | { kind: "mega-s4"; data: AdminMegaS4Status }
  | { kind: "cloudflare-tunnel"; data: AdminTunnelStatus }
  | { kind: "roles"; data: null }
  | { kind: "ask-prompts"; data: PromptOverview };

export interface AdminSectionExtra {
  membership?: AdminMembershipSettings | null;
  catalog?: AdminLimitsCatalog | null;
}

export interface AdminApiOptions {
  client: AdminClient;
  /** Session probe uses the same 401-once handling (admin.ts:3434 reads /api/session). */
}

function decodeOrThrow<T>(decode: (value: unknown) => T | null): (value: unknown) => T | null {
  // A `null` decode is handed back to the client, which classifies it as the
  // invalid-response error (G21) instead of a JSON crash.
  return decode;
}

const action = (value: unknown): AdminActionResult => decodeActionResult(value);

export function createAdminApi(options: AdminApiOptions): AdminApi {
  const client = options.client;

  function read<T>(path: string, decode: (value: unknown) => T | null, signal?: AbortSignal): Promise<T> {
    return client.read(path, decodeOrThrow(decode), signal);
  }

  function readList<T>(
    path: string,
    decodeRow: (row: unknown) => T | null,
    signal?: AbortSignal,
  ): Promise<AdminListPayload<T>> {
    return client.read(path, decodeOrThrow((value) => decodeListPayload(value, decodeRow)), signal);
  }

  function mutate(path: string, method: "POST" | "PUT" | "DELETE", body?: unknown): Promise<AdminActionResult> {
    return client.mutate(path, body === undefined ? { method } : { method, body }, action);
  }

  async function readSection(
    section: AdminSectionId,
    query: AdminListQuery,
    signal?: AbortSignal,
  ): Promise<AdminSectionResult> {
    switch (section) {
      case "ask-prompts":
        return { kind: "ask-prompts", data: await read(promptAdminPath, decodePromptOverview, signal) };
      case "roles":
        return { kind: "roles", data: null };
      case "overview":
        return { kind: "overview", data: await read("/api/admin/overview", decodeOverviewData, signal) };
      case "users":
        return { kind: "users", data: await readList("/api/admin/users" + listQueryString(query), decodeUserRow, signal) };
      case "services":
        return { kind: "services", data: await readList("/api/admin/services" + listQueryString(query), decodeServiceRow, signal) };
      case "keys":
        return { kind: "keys", data: await readList("/api/admin/keys" + listQueryString(query), decodeKeyRow, signal) };
      case "usage":
        return { kind: "usage", data: await readList("/api/admin/usage" + listQueryString(query), decodeUsageGroup, signal) };
      case "activity":
        return { kind: "activity", data: await readList("/api/admin/activity" + listQueryString(query), decodeActivityRow, signal) };
      case "errors":
        return { kind: "errors", data: await readList("/api/admin/errors" + listQueryString(query), decodeErrorRow, signal) };
      case "feedback":
        return { kind: "feedback", data: await readList("/api/admin/feedback" + listQueryString(query), decodeFeedbackRow, signal) };
      case "audit":
        return { kind: "audit", data: await readList("/api/admin/audit" + listQueryString(query), decodeAuditRow, signal) };
      case "jobs":
        return { kind: "jobs", data: await readList("/api/admin/jobs" + listQueryString(query), decodeJobRow, signal) };
      case "alerts":
        return { kind: "alerts", data: await readList("/api/admin/alerts" + listQueryString(query), decodeAlertRow, signal) };
      case "backups":
        return { kind: "backups", data: await readList("/api/admin/backups" + listQueryString(query), decodeBackupRow, signal) };
      case "restic":
        return { kind: "restic", data: await read("/api/admin/restic", decodeResticStatus, signal) };
      case "pricing":
        return { kind: "pricing", data: await readList("/api/admin/pricing" + listQueryString(query), decodePricingRow, signal) };
      case "costs":
        return { kind: "costs", data: await read("/api/admin/costs" + listQueryString(query), decodeCostsData, signal) };
      case "quality":
        return { kind: "quality", data: await read("/api/admin/quality" + listQueryString(query), decodeQualityData, signal) };
      case "budgets":
        return { kind: "budgets", data: await read("/api/admin/budgets", decodeBudgetsData, signal) };
      case "health":
        return { kind: "health", data: await read("/api/admin/health", decodeHealthData, signal) };
      case "updates":
        return { kind: "updates", data: await read("/api/admin/updates", decodeUpdateStatus, signal) };
      case "retention":
        return { kind: "retention", data: await read("/api/admin/retention", decodeRetentionData, signal) };
      case "login-rate-limit":
        return { kind: "login-rate-limit", data: await read("/api/admin/login-rate-limit", decodeLoginRateLimitData, signal) };
      case "api-rate-limits":
        return { kind: "api-rate-limits", data: await read("/api/admin/api-rate-limits", decodeApiRateLimitsData, signal) };
      case "web-search":
        return { kind: "web-search", data: await read("/api/admin/web-search", decodeWebSearchData, signal) };
      case "reading-tts":
        return { kind: "reading-tts", data: await read("/api/admin/reading-tts", decodeReadingTTSData, signal) };
      case "google-drive":
        // Section id is google-drive but the backend route is gdrive (admin.ts:1331-1335).
        return { kind: "google-drive", data: await read("/api/admin/gdrive", decodeGDriveStatus, signal) };
      case "mega-s4":
        return { kind: "mega-s4", data: await read("/api/admin/megas4", decodeMegaS4Status, signal) };
      case "cloudflare-tunnel":
        return { kind: "cloudflare-tunnel", data: await read("/api/admin/tunnel", decodeTunnelStatus, signal) };
    }
  }

  return {
    readSection,

    readSectionExtra: async (section, signal) => {
      if (section === "users") {
        // Membership settings load only for full admins (admin.ts:1319-1323).
        const membership = await read("/api/admin/membership/settings", decodeMembershipSettings, signal);
        return { membership };
      }
      // The model-limits catalog is best-effort (admin.ts:1325-1328 .catch → null).
      let catalog: AdminLimitsCatalog | null;
      try {
        catalog = await read("/api/admin/model-limits", decodeLimitsCatalog, signal);
      } catch {
        catalog = null;
      }
      return { catalog };
    },

    listUsageEvents: (videoId, limit, offset, signal) => {
      const params = new URLSearchParams({
        video_id: videoId ? String(videoId) : USAGE_NO_VIDEO,
        limit: String(limit),
        offset: String(offset),
      });
      return readList(`/api/admin/usage?${params}`, decodeUsageRow, signal);
    },

    listWatchEvents: (activityId, limit, offset, signal) =>
      readList(`/api/admin/activity/watch/${encodeURIComponent(activityId)}/events?limit=${limit}&offset=${offset}`, decodeActivityEvent, signal),

    listJobLogs: (jobId, after, limit, signal) =>
      readList(`/api/admin/jobs/${encodeURIComponent(jobId)}/logs?after=${encodeURIComponent(String(after))}&limit=${limit}`, decodeJobLogRow, signal),

    saveUser: (user, body) =>
      user
        ? mutate(`/api/admin/users/${encodeURIComponent(user.email)}`, "PUT", body)
        : mutate("/api/admin/users", "POST", body),

    revokeUserSessions: (email) =>
      mutate(`/api/admin/users/${encodeURIComponent(email)}/revoke-sessions`, "POST"),

    listUserShares: async (email, signal) => {
      const payload = await read(`/api/admin/users/${encodeURIComponent(email)}/shares`, decodeShareList, signal);
      return payload.shares;
    },

    revokeUserShare: (email, shareId) =>
      mutate(`/api/admin/users/${encodeURIComponent(email)}/shares/${encodeURIComponent(shareId)}/revoke`, "POST", {}),

    saveMembershipSettings: (body) => mutate("/api/admin/membership/settings", "POST", body),

    saveKey: (key, body) =>
      key
        ? mutate(`/api/admin/keys/${encodeURIComponent(key.id)}`, "PUT", body)
        : mutate("/api/admin/keys", "POST", body),

    deleteKey: (keyId) => mutate(`/api/admin/keys/${encodeURIComponent(keyId)}`, "DELETE"),

    saveService: (service, body) =>
      service
        ? mutate(`/api/admin/services/${encodeURIComponent(service.id)}`, "PUT", body)
        : mutate("/api/admin/services", "POST", body),

    deleteService: (serviceId) => mutate(`/api/admin/services/${encodeURIComponent(serviceId)}`, "DELETE"),

    testService: (serviceId, signal) =>
      client.mutate(`/api/admin/services/${encodeURIComponent(serviceId)}/test`, { method: "POST", signal }, decodeActionResult),

    testTranscription: (serviceId, file, extension, signal) =>
      client.mutate(`/api/admin/services/${encodeURIComponent(serviceId)}/test-transcription`, {
        method: "POST",
        rawBody: file,
        contentType: "application/octet-stream",
        headers: { "X-Audio-Extension": extension },
        signal,
      }, decodeActionResult),

    readModels: async (body, signal) => {
      const decoded = await client.mutate("/api/admin/services/models", { method: "POST", body, signal }, decodeModelsResult);
      return decoded;
    },

    saveModelLimits: (document) => mutate("/api/admin/model-limits", "PUT", { document }),

    setErrorResolved: (errorId, resolved) =>
      mutate(`/api/admin/errors/${encodeURIComponent(errorId)}`, "PUT", { resolved }),

    cancelJob: (jobId) => mutate(`/api/admin/jobs/${encodeURIComponent(jobId)}/cancel`, "POST"),

    retryJob: (jobId) => mutate(`/api/admin/jobs/${encodeURIComponent(jobId)}/retry`, "POST"),

    getTranscriptionRetries: (signal) => read("/api/admin/transcription-retries", decodeTranscriptionRetrySettings, signal),
    saveTranscriptionRetries: (body) => mutate("/api/admin/transcription-retries", "PUT", body),

    acknowledgeAlert: (alertId) => mutate(`/api/admin/alerts/${encodeURIComponent(alertId)}`, "PUT", { acknowledged: true }),

    getAlertSettings: (signal) => read("/api/admin/alerts/settings", decodeAlertSettings, signal),
    saveAlertSettings: (body) => mutate("/api/admin/alerts/settings", "PUT", body),

    getBackupSettings: (signal) => read("/api/admin/backups/settings", decodeBackupSettings, signal),
    saveBackupSettings: (body) => mutate("/api/admin/backups/settings", "PUT", body),
    createBackup: () => mutate("/api/admin/backups", "POST", {}),
    uploadBackup: (file, signal) =>
      client.mutate("/api/admin/backups/upload", {
        method: "POST",
        rawBody: file,
        contentType: "application/octet-stream",
        signal,
      }, action),
    validateBackup: (backupId) => mutate(`/api/admin/backups/${encodeURIComponent(backupId)}/validate`, "POST"),
    restoreBackup: (backupId) =>
      mutate(`/api/admin/backups/${encodeURIComponent(backupId)}/restore`, "POST", {
        confirm: "RESTORE",
        acknowledge_separate_secrets: true,
      }),
    deleteBackup: (backupId) => mutate(`/api/admin/backups/${encodeURIComponent(backupId)}`, "DELETE"),
    saveResticSchedule: (body) => mutate("/api/admin/restic/schedule", "PUT", body),
    runResticBackup: () => mutate("/api/admin/restic/run", "POST", {}),

    connectGDrive: () => mutate("/api/admin/gdrive/connect", "POST", {}),
    syncGDrive: () => mutate("/api/admin/gdrive/sync", "POST"),
    disconnectGDrive: () => mutate("/api/admin/gdrive/disconnect", "POST"),

    getMegaS4: (signal) => read("/api/admin/megas4", decodeMegaS4Status, signal),
    saveMegaS4: (body) => mutate("/api/admin/megas4", "PUT", body),
    testMegaS4: (body) => mutate("/api/admin/megas4/test", "POST", body),
    backupMegaS4: () => mutate("/api/admin/megas4/backup", "POST", {}),
    migrateMegaS4: () => mutate("/api/admin/megas4/migrate", "POST", {}),

    getTunnel: (signal) => read("/api/admin/tunnel", decodeTunnelStatus, signal),
    saveTunnel: (body) => mutate("/api/admin/tunnel", "PUT", body),

    checkUpdates: () => client.mutate("/api/admin/updates/check", { method: "POST", body: {} }, decodeUpdateStatus).then(requireUpdateStatus),
    installUpdate: (body, signal) =>
      client.mutate("/api/admin/updates/install", { method: "POST", body, signal }, decodeUpdateStatus).then(requireUpdateStatus),
    savePricing: (price, body) =>
      price
        ? mutate(`/api/admin/pricing/${encodeURIComponent(price.id)}`, "PUT", body)
        : mutate("/api/admin/pricing", "POST", body),
    deletePricing: (priceId) => mutate(`/api/admin/pricing/${encodeURIComponent(priceId)}`, "DELETE"),
    syncPricing: () => mutate("/api/admin/pricing/sync", "POST"),

    saveBudgets: (body) => mutate("/api/admin/budgets", "PUT", body),

    saveRetention: (body) => mutate("/api/admin/retention", "PUT", body),
    cleanupRetention: () => mutate("/api/admin/retention/cleanup", "POST"),
    saveLoginRateLimit: (body) => mutate("/api/admin/login-rate-limit", "PUT", body),
    saveApiRateLimits: (body) => mutate("/api/admin/api-rate-limits", "PUT", body),
    saveWebSearch: (body) => mutate("/api/admin/web-search", "PUT", body),
    saveReadingTTS: (body) => mutate("/api/admin/reading-tts", "PUT", body),
  };
}

function requireUpdateStatus(value: unknown): AdminUpdateStatus {
  const decoded = decodeUpdateStatus(value);
  if (decoded === null) throw new Error("伺服器回傳的資料格式不正確，請重新整理後重試。");
  return decoded;
}

/** GET /api/session for the admin gate (admin.ts:3434). */
export function createAdminSessionReader(
  client: AdminClient,
): (signal?: AbortSignal) => Promise<AdminSessionInfo> {
  return (signal) => client.read("/api/session", decodeAdminSession, signal);
}
