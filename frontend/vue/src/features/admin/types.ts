/**
 * Admin wire DTOs and decoders (W12/W13, P8).
 *
 * Wire shapes follow the legacy admin payloads (frontend/src/admin.ts,
 * admin-operations.ts, admin-updates.ts) verbatim — field names keep the HTTP
 * contract (1.4.4), only in-memory names are camelCased. Decoders narrow
 * `unknown` with the core/validate guard vocabulary and never assert with
 * `as T` (計畫 5.3). A structurally invalid payload decodes to `null`, which
 * the admin client turns into an invalid-response error (G21).
 *
 * X28: nullable numbers/decimals stay `number | null` / `string | null` — an
 * unknown token count or cost is never coerced to 0 here or downstream.
 */
import { isRecord, readBoolean, readNonEmptyString, readString, readOptionalString, readStringList } from "../../core/validate";

/* ── primitive readers (null-preserving, X28) ─────────────────────────── */

function num(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

function int(value: unknown): number | null {
  const parsed = num(value);
  return parsed !== null && Number.isInteger(parsed) ? parsed : null;
}

function bool(value: unknown, fallback = false): boolean {
  return readBoolean(value, fallback);
}

function str(value: unknown): string {
  return readString(value);
}

function optStr(value: unknown): string | null {
  return readOptionalString(value);
}

/** Legacy `AdminJsonValue` for audit details; kept as decodable JSON values. */
export type AdminJsonValue = string | number | boolean | null | AdminJsonValue[] | { [key: string]: AdminJsonValue };

function jsonValue(value: unknown): AdminJsonValue | undefined {
  if (value === null || typeof value === "string" || typeof value === "boolean") return value;
  if (typeof value === "number") return Number.isFinite(value) ? value : null;
  if (Array.isArray(value)) {
    return value.map((entry) => jsonValue(entry) ?? null);
  }
  if (isRecord(value)) {
    const result: { [key: string]: AdminJsonValue } = {};
    for (const [key, entry] of Object.entries(value)) result[key] = jsonValue(entry) ?? null;
    return result;
  }
  return undefined;
}

/* ── session / capabilities (X24/M01: only this drives UI visibility) ──── */

export interface AdminSessionInfo {
  authenticated: boolean;
  /** "" | "admin" | "operator" | "viewer" — empty means no admin role. */
  adminRole: string;
  adminCapabilities: string[];
  isFullAdmin?: boolean;
  email: string | null;
}

export function decodeAdminSession(value: unknown): AdminSessionInfo | null {
  if (!isRecord(value)) return null;
  return {
    authenticated: bool(value.authenticated),
    adminRole: str(value.admin_role),
    ...(value.is_admin === true ? { isFullAdmin: true } : {}),
    adminCapabilities: readStringList(value.admin_capabilities),
    email: optStr(value.email),
  };
}

/* ── shared list envelope ─────────────────────────────────────────────── */

export interface AdminListPayload<T> {
  items: T[];
  total: number;
  limit: number;
  offset: number;
  running?: boolean;
  managedBy?: string | null;
  groupedBy?: string | null;
  events?: number;
  /** Pricing list only: the auto price-catalog status (admin-operations.ts:412). */
  catalog?: AdminOpCatalog | null;
  /** Watch-events payloads only (admin.ts:1838); null = legacy summary rows. */
  historyComplete?: boolean | null;
}

export function decodeListPayload<T>(
  value: unknown,
  decodeRow: (row: unknown) => T | null,
): AdminListPayload<T> | null {
  if (!isRecord(value)) return null;
  const rawItems = value.items;
  if (!Array.isArray(rawItems)) return null;
  const total = int(value.total);
  const limit = int(value.limit);
  const offset = int(value.offset);
  if (total === null || total < 0 || limit === null || limit <= 0 || offset === null || offset < 0) return null;
  const items: T[] = [];
  for (const row of rawItems) {
    const decoded = decodeRow(row);
    if (decoded !== null) items.push(decoded);
  }
  return {
    items,
    total,
    limit,
    offset,
    running: bool(value.running),
    ...(value.managed_by === "coolify" ? { managedBy: "coolify" } : {}),
    groupedBy: optStr(value.grouped_by),
    events: int(value.events) ?? 0,
    catalog: "catalog" in value ? decodeOpCatalog(value.catalog) : null,
    historyComplete: "history_complete" in value ? bool(value.history_complete) : null,
  };
}

/* ── rows ─────────────────────────────────────────────────────────────── */

export interface AdminDeviceSummary {
  browser: string | null;
  version: string | null;
  os: string | null;
}

/** Stored User-Agent Client Hints + TLS evidence behind one sign-in. */
export interface AdminLoginSignals {
  model?: string;
  platform?: string;
  platform_version?: string;
  arch?: string;
  bitness?: string;
  device_memory?: string;
  mobile?: string;
  hint_count?: number;
  tls?: string;
  tls_terminated_here?: boolean;
  ja4?: string;
  mismatch?: string[];
}

export interface AdminUserRow {
  id: string;
  email: string;
  displayName: string | null;
  source: string;
  enabled: boolean;
  adminRole: string;
  isAdmin: boolean;
  membershipRole: string;
  /** null = 不限次數 (X28: never coerced to 0). */
  monthlyLimit: number | null;
  monthUsed: number | null;
  videoCount: number | null;
  lastLoginAt: string | null;
}

export function decodeUserRow(value: unknown): AdminUserRow | null {
  if (!isRecord(value)) return null;
  const email = str(value.email);
  return {
    id: str(value.id) || email,
    email,
    displayName: optStr(value.display_name),
    source: str(value.source),
    enabled: bool(value.enabled),
    adminRole: str(value.admin_role),
    isAdmin: bool(value.is_admin),
    membershipRole: str(value.membership_role),
    monthlyLimit: int(value.monthly_limit),
    monthUsed: int(value.month_used),
    videoCount: int(value.video_count),
    lastLoginAt: optStr(value.last_login_at),
  };
}

export interface AdminServiceRow {
  id: string;
  name: string;
  kind: string;
  baseUrl: string | null;
  model: string;
  protocol: string;
  source: string;
  effective: boolean;
  enabled: boolean;
  keyAvailable: boolean;
  isDefault: boolean;
  readOnly: boolean;
  keyId: string | null;
  backupId?: string;
  backupName?: string | null;
  retryCount?: number;
  retryWaitSeconds?: number;
  rpm?: number;
  tpm?: number;
  rpd?: number;
  limitsTier?: string;
  rpmEffective?: number;
  tpmEffective?: number;
  rpdEffective?: number;
  limitsSource?: string;
  todayRequests?: number;
}

export function decodeServiceRow(value: unknown): AdminServiceRow | null {
  if (!isRecord(value)) return null;
  const row: AdminServiceRow = {
    id: str(value.id),
    name: str(value.name),
    kind: str(value.kind),
    baseUrl: optStr(value.base_url),
    model: str(value.model),
    protocol: str(value.protocol),
    source: str(value.source),
    effective: bool(value.effective),
    enabled: bool(value.enabled),
    keyAvailable: bool(value.key_available),
    isDefault: bool(value.is_default),
    readOnly: bool(value.read_only),
    keyId: optStr(value.key_id),
  };
  const backupId = optStr(value.backup_id);
  if (backupId !== null) row.backupId = backupId;
  row.backupName = optStr(value.backup_name);
  const retryCount = int(value.retry_count);
  if (retryCount !== null) row.retryCount = retryCount;
  const retryWait = int(value.retry_wait_seconds);
  if (retryWait !== null) row.retryWaitSeconds = retryWait;
  const rpm = int(value.rpm);
  if (rpm !== null) row.rpm = rpm;
  const tpm = int(value.tpm);
  if (tpm !== null) row.tpm = tpm;
  const rpd = int(value.rpd);
  if (rpd !== null) row.rpd = rpd;
  const tier = optStr(value.limits_tier);
  if (tier !== null) row.limitsTier = tier;
  const rpmEffective = int(value.rpm_effective);
  if (rpmEffective !== null) row.rpmEffective = rpmEffective;
  const tpmEffective = int(value.tpm_effective);
  if (tpmEffective !== null) row.tpmEffective = tpmEffective;
  const rpdEffective = int(value.rpd_effective);
  if (rpdEffective !== null) row.rpdEffective = rpdEffective;
  const limitsSource = optStr(value.limits_source);
  if (limitsSource !== null) row.limitsSource = limitsSource;
  const today = int(value.today_requests);
  if (today !== null) row.todayRequests = today;
  return row;
}

export interface AdminKeyRow {
  id: string;
  name: string;
  readOnly: boolean;
  enabled: boolean;
  /** Only the masked tail is ever returned; the secret is write-only (M03). */
  masked: string | null;
  fingerprint: string | null;
  serviceCount: number | null;
  lastUsedAt: string | null;
}

export function decodeKeyRow(value: unknown): AdminKeyRow | null {
  if (!isRecord(value)) return null;
  return {
    id: str(value.id),
    name: str(value.name),
    readOnly: bool(value.read_only),
    enabled: bool(value.enabled),
    masked: optStr(value.masked),
    fingerprint: optStr(value.fingerprint),
    serviceCount: int(value.service_count),
    lastUsedAt: optStr(value.last_used_at),
  };
}

export interface AdminUsageRow {
  id: string;
  owner: string;
  createdAt: string;
  updatedAt: string;
  serviceName: string | null;
  serviceId: string | null;
  kind: string;
  model: string | null;
  operation: string;
  status: string;
  /** X28: tokens are reported per request; unknown stays null, never 0. */
  inputTokens: number | null;
  outputTokens: number | null;
  durationMs: number | null;
  videoId: string | null;
  jobId: string | null;
  error: string | null;
  question: string | null;
  /** Issue #248 tracking fields; unknown values stay null, never 0. */
  requestId: string | null;
  providerRequestId: string | null;
  upstreamStatus: number | null;
  errorCode: string | null;
  reportedChars: number | null;
  estimatedChars: number | null;
  generationId?: string | null;
  segmentRef: string | null;
}

export function decodeUsageRow(value: unknown): AdminUsageRow | null {
  if (!isRecord(value)) return null;
  return {
    id: str(value.id),
    owner: str(value.owner),
    createdAt: str(value.created_at),
    updatedAt: str(value.updated_at),
    serviceName: optStr(value.service_name),
    serviceId: optStr(value.service_id),
    kind: str(value.kind),
    model: optStr(value.model),
    operation: str(value.operation),
    status: str(value.status),
    inputTokens: int(value.input_tokens),
    outputTokens: int(value.output_tokens),
    durationMs: num(value.duration_ms),
    videoId: optStr(value.video_id),
    jobId: optStr(value.job_id),
    error: optStr(value.error),
    question: optStr(value.question),
    requestId: optStr(value.request_id),
    providerRequestId: optStr(value.provider_request_id),
    upstreamStatus: int(value.upstream_status),
    errorCode: optStr(value.error_code),
    reportedChars: int(value.reported_chars),
    estimatedChars: int(value.estimated_chars),
    generationId: optStr(value.generation_id),
    segmentRef: optStr(value.segment_ref),
  };
}

export interface AdminUsageGroup {
  videoId: string | null;
  videoTitle: string | null;
  events: number | null;
  errors: number | null;
  firstAt: string;
  lastAt: string;
}

export function decodeUsageGroup(value: unknown): AdminUsageGroup | null {
  if (!isRecord(value)) return null;
  return {
    videoId: optStr(value.video_id),
    videoTitle: optStr(value.video_title),
    events: int(value.events),
    errors: int(value.errors),
    firstAt: str(value.first_at),
    lastAt: str(value.last_at),
  };
}

export interface AdminErrorRow {
  id: string;
  message: string | null;
  source: string;
  operation: string;
  owner: string | null;
  resolved: boolean;
  createdAt: string;
  serviceId: string | null;
  jobId: string | null;
  videoId: string | null;
}

export function decodeErrorRow(value: unknown): AdminErrorRow | null {
  if (!isRecord(value)) return null;
  return {
    id: str(value.id),
    message: optStr(value.message),
    source: str(value.source),
    operation: str(value.operation),
    owner: optStr(value.owner),
    resolved: bool(value.resolved),
    createdAt: str(value.created_at),
    serviceId: optStr(value.service_id),
    jobId: optStr(value.job_id),
    videoId: optStr(value.video_id),
  };
}

export interface AdminFeedbackRow {
  id: string;
  owner: string;
  videoId: string;
  videoTitle: string;
  description: string;
  createdAt: string;
}

export function decodeFeedbackRow(value: unknown): AdminFeedbackRow | null {
  if (!isRecord(value)) return null;
  const id = int(value.id);
  const owner = readNonEmptyString(value.owner);
  const description = readNonEmptyString(value.description);
  const createdAt = readNonEmptyString(value.created_at);
  if (id === null || id <= 0 || owner === null || description === null || createdAt === null) return null;
  return {
    id: String(id),
    owner,
    videoId: str(value.video_id),
    videoTitle: str(value.video_title),
    description,
    createdAt,
  };
}

export interface AdminAuditRow {
  id: string;
  actor: string | null;
  action: string;
  target: string | null;
  detail?: AdminJsonValue;
  createdAt: string;
}

export function decodeAuditRow(value: unknown): AdminAuditRow | null {
  if (!isRecord(value)) return null;
  const row: AdminAuditRow = {
    id: str(value.id),
    actor: optStr(value.actor),
    action: str(value.action),
    target: optStr(value.target),
    createdAt: str(value.created_at),
  };
  if ("detail" in value) row.detail = jsonValue(value.detail);
  return row;
}

export interface AdminJobRow {
  id: string;
  videoId: string | null;
  videoTitle: string | null;
  owner: string;
  kind: string;
  status: string;
  step: string | null;
  attempt: number | null;
  progress: number | null;
  createdAt: string;
  updatedAt: string;
  error: string | null;
}

export function decodeJobRow(value: unknown): AdminJobRow | null {
  if (!isRecord(value)) return null;
  return {
    id: str(value.id),
    videoId: optStr(value.video_id),
    videoTitle: optStr(value.video_title),
    owner: str(value.owner),
    kind: str(value.kind),
    status: str(value.status),
    step: optStr(value.step),
    attempt: int(value.attempt),
    progress: num(value.progress),
    createdAt: str(value.created_at),
    updatedAt: str(value.updated_at),
    error: optStr(value.error),
  };
}

export interface AdminJobLogRow {
  id: string | number;
  createdAt: string;
  level: string | null;
  stage: string | null;
  message: string | null;
}

export function decodeJobLogRow(value: unknown): AdminJobLogRow | null {
  if (!isRecord(value)) return null;
  const id = typeof value.id === "string" ? value.id : int(value.id);
  if (id === null) return null;
  return {
    id,
    createdAt: str(value.created_at),
    level: optStr(value.level),
    stage: optStr(value.stage),
    message: optStr(value.message),
  };
}

export interface AdminActivityDevice {
  browser: string | null;
  version: string | null;
  os: string | null;
}

export interface AdminActivityRow {
  id: string;
  type: string;
  owner: string;
  viewerType: string;
  createdAt: string;
  updatedAt: string;
  videoTitle: string | null;
  videoId: string | null;
  shareId: string | null;
  status: string;
  watchSeconds: number | null;
  position: number | null;
  duration: number | null;
  progress: number | null;
  sessionId: string | null;
  eventCount: number | null;
  device: AdminActivityDevice | null;
  ipAddress: string | null;
  deviceType: string | null;
  /** Masked HMAC fingerprint; null on pre-upgrade records (M07). */
  deviceFp: string | null;
  deviceSignals: AdminLoginSignals | string | null;
  risk: string | null;
  reason: string | null;
  operation: string | null;
  serviceName: string | null;
  kind: string;
  model: string | null;
  durationMs: number | null;
  inputTokens: number | null;
  outputTokens: number | null;
  totalTokens: number | null;
  snapshotTimeMs: number | null;
  question: string | null;
  /** Ask AI reply, stored for questions asked after the logging upgrade. */
  answer: string | null;
  /** web | api | mcp on operation rows (type web / api). */
  source: string | null;
  action: string | null;
  method: string | null;
  target: string | null;
  statusCode: number | null;
  tokenId: string | null;
  clientId: string | null;
}

function decodeDevice(value: unknown): AdminActivityDevice | null {
  if (!isRecord(value)) return null;
  return { browser: optStr(value.browser), version: optStr(value.version), os: optStr(value.os) };
}

/** `device_signals` may be an object or a JSON string on pre-1.57 rows. */
function decodeSignalsObject(value: Record<string, unknown>): AdminLoginSignals {
  const signals: AdminLoginSignals = {};
  for (const key of [
    "model", "platform", "platform_version", "arch", "bitness",
    "device_memory", "mobile", "tls", "ja4",
  ] as const) {
    const text = optStr(value[key]);
    if (text !== null) signals[key] = text;
  }
  const hintCount = int(value.hint_count);
  if (hintCount !== null) signals.hint_count = hintCount;
  if ("tls_terminated_here" in value) signals.tls_terminated_here = bool(value.tls_terminated_here);
  const mismatch = readStringList(value.mismatch);
  if (mismatch.length) signals.mismatch = mismatch;
  return signals;
}

/** Legacy rows stored signals as a JSON string; parse defensively (admin.ts:1810-1818). */
export function parseLoginSignalsString(raw: string): AdminLoginSignals {
  try {
    const parsed: unknown = JSON.parse(raw);
    if (isRecord(parsed)) return decodeSignalsObject(parsed);
    return {};
  } catch {
    return {};
  }
}

function decodeLoginSignals(value: unknown): AdminLoginSignals | string | null {
  if (typeof value === "string") return value;
  if (!isRecord(value)) return null;
  return decodeSignalsObject(value);
}

export function decodeActivityRow(value: unknown): AdminActivityRow | null {
  if (!isRecord(value)) return null;
  return {
    id: str(value.id),
    type: str(value.type),
    owner: str(value.owner),
    viewerType: str(value.viewer_type),
    createdAt: str(value.created_at),
    updatedAt: str(value.updated_at),
    videoTitle: optStr(value.video_title),
    videoId: optStr(value.video_id),
    shareId: optStr(value.share_id),
    status: str(value.status),
    watchSeconds: num(value.watch_seconds),
    position: num(value.position),
    duration: num(value.duration),
    progress: num(value.progress),
    sessionId: optStr(value.session_id),
    eventCount: int(value.event_count),
    device: decodeDevice(value.device),
    ipAddress: optStr(value.ip_address),
    deviceType: optStr(value.device_type),
    deviceFp: optStr(value.device_fp),
    deviceSignals: decodeLoginSignals(value.device_signals),
    risk: optStr(value.risk),
    reason: optStr(value.reason),
    operation: optStr(value.operation),
    serviceName: optStr(value.service_name),
    kind: str(value.kind),
    model: optStr(value.model),
    durationMs: num(value.duration_ms),
    inputTokens: int(value.input_tokens),
    outputTokens: int(value.output_tokens),
    totalTokens: int(value.total_tokens),
    snapshotTimeMs: num(value.snapshot_time_ms),
    question: optStr(value.question),
    answer: optStr(value.answer),
    source: optStr(value.source),
    action: optStr(value.action),
    method: optStr(value.method),
    target: optStr(value.target),
    statusCode: int(value.status_code),
    tokenId: optStr(value.token_id),
    clientId: optStr(value.client_id),
  };
}

export interface AdminActivityEvent {
  createdAt: string;
  receivedAt: string;
  sequence: number | null;
  event: string;
  position: number | null;
  duration: number | null;
  watchSeconds: number | null;
}

export function decodeActivityEvent(value: unknown): AdminActivityEvent | null {
  if (!isRecord(value)) return null;
  return {
    createdAt: str(value.created_at),
    receivedAt: str(value.received_at),
    sequence: int(value.sequence),
    event: str(value.event),
    position: num(value.position),
    duration: num(value.duration),
    watchSeconds: num(value.watch_seconds),
  };
}

export interface AdminShareRow {
  id: string;
  label: string | null;
  folder: boolean;
  status: string;
  expiresAt: string | null;
  revokedAt: string | null;
}

export function decodeShareRow(value: unknown): AdminShareRow | null {
  if (!isRecord(value)) return null;
  return {
    id: str(value.id),
    label: optStr(value.label),
    folder: bool(value.folder),
    status: str(value.status),
    expiresAt: optStr(value.expires_at),
    revokedAt: optStr(value.revoked_at),
  };
}

export function decodeShareList(value: unknown): { shares: AdminShareRow[] } | null {
  if (!isRecord(value) || !Array.isArray(value.shares)) return null;
  const shares: AdminShareRow[] = [];
  for (const entry of value.shares) {
    const share = decodeShareRow(entry);
    if (share) shares.push(share);
  }
  return { shares };
}

export interface AdminAlertRow {
  id: string;
  title: string | null;
  message: string | null;
  kind: string;
  severity: string;
  active: boolean;
  occurrences: number | null;
  createdAt: string | null;
  updatedAt: string | null;
  acknowledgedAt: string | null;
  acknowledgedBy: string | null;
  webhookState: string | null;
  attempts: number | null;
  nextAttemptAt: string | null;
  deliveredAt: string | null;
  deliveryError: string | null;
  /** Absent for viewer roles ("唯讀角色不顯示中繼資料。"). */
  metadata?: AdminJsonValue;
}

export function decodeAlertRow(value: unknown): AdminAlertRow | null {
  if (!isRecord(value)) return null;
  const row: AdminAlertRow = {
    id: str(value.id),
    title: optStr(value.title),
    message: optStr(value.message),
    kind: str(value.kind),
    severity: str(value.severity),
    active: bool(value.active),
    occurrences: int(value.occurrences),
    createdAt: optStr(value.created_at),
    updatedAt: optStr(value.updated_at),
    acknowledgedAt: optStr(value.acknowledged_at),
    acknowledgedBy: optStr(value.acknowledged_by),
    webhookState: optStr(value.webhook_state),
    attempts: int(value.attempts),
    nextAttemptAt: optStr(value.next_attempt_at),
    deliveredAt: optStr(value.delivered_at),
    deliveryError: optStr(value.delivery_error),
  };
  if ("metadata" in value) row.metadata = jsonValue(value.metadata);
  return row;
}

export interface AdminBackupRow {
  id: string;
  /** Unix seconds from the server (opsUnixDate); null = 未提供. */
  createdAt: number | null;
  status: string;
  sizeBytes: number | null;
  sha256: string | null;
  error: string | null;
  finishedAt: number | null;
  storageMode: string | null;
}

export function decodeBackupRow(value: unknown): AdminBackupRow | null {
  if (!isRecord(value)) return null;
  return {
    id: str(value.id),
    createdAt: num(value.created_at),
    status: str(value.status),
    sizeBytes: num(value.size_bytes),
    sha256: optStr(value.sha256),
    error: optStr(value.error),
    finishedAt: num(value.finished_at),
    storageMode: optStr(value.storage_mode),
  };
}

export interface AdminPricingRow {
  id: string;
  serviceId: string;
  model: string;
  inputUsdPerMillion: string | null;
  outputUsdPerMillion: string | null;
  updatedAt: string | null;
}

export function decodePricingRow(value: unknown): AdminPricingRow | null {
  if (!isRecord(value)) return null;
  return {
    id: str(value.id),
    serviceId: str(value.service_id),
    model: str(value.model),
    inputUsdPerMillion: optStr(value.input_usd_per_million),
    outputUsdPerMillion: optStr(value.output_usd_per_million),
    updatedAt: optStr(value.updated_at),
  };
}

/* ── model rate-limit catalog (services section) ──────────────────────── */

export interface AdminLimitsEntry {
  rpm: number | null;
  tpm: number | null;
  rpd: number | null;
  note?: string;
}

export interface AdminLimitsSource {
  url: string;
  retrieved?: string;
  note?: string;
}

export interface AdminLimitsModel {
  id: string;
  name?: string;
  kind?: string;
  match?: string[];
  limits: Record<string, AdminLimitsEntry>;
  source?: AdminLimitsSource;
  note?: string;
}

export interface AdminLimitsTier {
  id: string;
  name: string;
  qualify?: string;
  note?: string;
}

export interface AdminLimitsProvider {
  id: string;
  name: string;
  docs?: string;
  tiers: AdminLimitsTier[];
  models: AdminLimitsModel[];
}

export interface AdminLimitsDocument {
  schemaVersion: number;
  updatedAt?: string;
  note?: string;
  providers: AdminLimitsProvider[];
}

export interface AdminLimitsCatalog {
  document?: AdminLimitsDocument;
  path: string;
  seedWritten?: boolean;
  error?: string;
}

function decodeLimitsEntry(value: unknown): AdminLimitsEntry {
  const entry: AdminLimitsEntry = {
    rpm: isRecord(value) ? int(value.rpm) : null,
    tpm: isRecord(value) ? int(value.tpm) : null,
    rpd: isRecord(value) ? int(value.rpd) : null,
  };
  const note = isRecord(value) ? optStr(value.note) : null;
  if (note !== null) entry.note = note;
  return entry;
}

function decodeLimitsModel(value: unknown): AdminLimitsModel | null {
  if (!isRecord(value)) return null;
  const model: AdminLimitsModel = { id: str(value.id), limits: {} };
  const name = optStr(value.name);
  if (name !== null) model.name = name;
  const kind = optStr(value.kind);
  if (kind !== null) model.kind = kind;
  const match = readStringList(value.match);
  if (match.length) model.match = match;
  if (isRecord(value.limits)) {
    for (const [tierId, entry] of Object.entries(value.limits)) model.limits[tierId] = decodeLimitsEntry(entry);
  }
  if (isRecord(value.source)) {
    model.source = { url: str(value.source.url) };
    const retrieved = optStr(value.source.retrieved);
    if (retrieved !== null) model.source.retrieved = retrieved;
    const note = optStr(value.source.note);
    if (note !== null) model.source.note = note;
  }
  const note = optStr(value.note);
  if (note !== null) model.note = note;
  return model;
}

export function decodeLimitsDocument(value: unknown): AdminLimitsDocument | null {
  if (!isRecord(value)) return null;
  const providers: AdminLimitsProvider[] = [];
  const rawProviders = Array.isArray(value.providers) ? value.providers : [];
  for (const raw of rawProviders) {
    if (!isRecord(raw)) continue;
    const tiers: AdminLimitsTier[] = [];
    for (const rawTier of Array.isArray(raw.tiers) ? raw.tiers : []) {
      if (!isRecord(rawTier)) continue;
      const tier: AdminLimitsTier = { id: str(rawTier.id), name: str(rawTier.name) };
      const qualify = optStr(rawTier.qualify);
      if (qualify !== null) tier.qualify = qualify;
      const note = optStr(rawTier.note);
      if (note !== null) tier.note = note;
      tiers.push(tier);
    }
    const models: AdminLimitsModel[] = [];
    for (const rawModel of Array.isArray(raw.models) ? raw.models : []) {
      const model = decodeLimitsModel(rawModel);
      if (model) models.push(model);
    }
    const provider: AdminLimitsProvider = { id: str(raw.id), name: str(raw.name), tiers, models };
    const docs = optStr(raw.docs);
    if (docs !== null) provider.docs = docs;
    providers.push(provider);
  }
  const document: AdminLimitsDocument = {
    schemaVersion: int(value.schema_version) ?? 0,
    providers,
  };
  const updatedAt = optStr(value.updated_at);
  if (updatedAt !== null) document.updatedAt = updatedAt;
  const note = optStr(value.note);
  if (note !== null) document.note = note;
  return document;
}

export function decodeLimitsCatalog(value: unknown): AdminLimitsCatalog | null {
  if (!isRecord(value)) return null;
  const catalog: AdminLimitsCatalog = { path: str(value.path) };
  const document = isRecord(value.document) ? decodeLimitsDocument(value.document) : null;
  if (document) catalog.document = document;
  catalog.seedWritten = bool(value.seed_written);
  const error = optStr(value.error);
  if (error !== null) catalog.error = error;
  return catalog;
}

/* ── report payloads (overview / costs / quality / budgets / health) ──── */

export interface AdminTrendPoint {
  day: string;
  requests: number | null;
  errors: number | null;
}

export interface AdminOverviewStats {
  requests: number | null;
  errors: number | null;
  /** null = success rate unknown (X28). */
  successRate: number | null;
  activeJobs: number | null;
  users: number | null;
  enabledUsers: number | null;
  inputTokens: number | null;
  outputTokens: number | null;
}

export interface AdminOverviewData {
  stats: AdminOverviewStats;
  trend: AdminTrendPoint[];
  services: AdminServiceRow[];
  periodDays: number | null;
}

export function decodeOverviewData(value: unknown): AdminOverviewData | null {
  if (!isRecord(value) || !isRecord(value.stats) || !Array.isArray(value.trend)) return null;
  const stats: AdminOverviewStats = {
    requests: int(value.stats.requests),
    errors: int(value.stats.errors),
    successRate: num(value.stats.success_rate),
    activeJobs: int(value.stats.active_jobs),
    users: int(value.stats.users),
    enabledUsers: int(value.stats.enabled_users),
    inputTokens: int(value.stats.input_tokens),
    outputTokens: int(value.stats.output_tokens),
  };
  const trend: AdminTrendPoint[] = [];
  for (const point of value.trend) {
    if (!isRecord(point)) continue;
    trend.push({ day: str(point.day), requests: int(point.requests), errors: int(point.errors) });
  }
  const services: AdminServiceRow[] = [];
  for (const raw of Array.isArray(value.services) ? value.services : []) {
    const service = decodeServiceRow(raw);
    if (service) services.push(service);
  }
  return { stats, trend, services, periodDays: int(value.period_days) };
}

export interface AdminBudgetState {
  budgetUsd: string | null;
  exceeded: boolean;
  reached: boolean;
  coverageIncomplete?: boolean;
}

export interface AdminCostsTotals {
  /** Decimal string; null = unknown, never rendered as 0 (X28/M05). */
  estimatedUsd: string | null;
  requests: number | null;
  known: number | null;
  unknown: number | null;
  pending: number | null;
  estimateComplete: boolean;
  budget?: AdminBudgetState | null;
}

export interface AdminCostsOwner {
  owner: string;
  requests: number | null;
  known: number | null;
  unknown: number | null;
  pending: number | null;
  estimatedUsd: string | null;
  estimateComplete: boolean;
  budget?: AdminBudgetState | null;
}

export interface AdminUnpricedRow {
  model: string | null;
  serviceId: string | null;
  requests: number | null;
}

export interface AdminOpCatalog {
  status: string;
  stale: boolean;
  sourceUrl: string | null;
  rowCount: number | null;
  fetchedAt: string | null;
  checkedAt: string | null;
  autoSyncHours: number | null;
  lastSourceUrl: string | null;
  error: string | null;
}

function decodeOpCatalog(value: unknown): AdminOpCatalog | null {
  if (!isRecord(value)) return null;
  return {
    status: str(value.status),
    stale: bool(value.stale),
    sourceUrl: optStr(value.source_url),
    rowCount: int(value.row_count),
    fetchedAt: optStr(value.fetched_at),
    checkedAt: optStr(value.checked_at),
    autoSyncHours: int(value.auto_sync_hours),
    lastSourceUrl: optStr(value.last_source_url),
    error: optStr(value.error),
  };
}

function decodeBudgetState(value: unknown): AdminBudgetState | null {
  if (!isRecord(value)) return null;
  const state: AdminBudgetState = {
    budgetUsd: optStr(value.budget_usd),
    exceeded: bool(value.exceeded),
    reached: bool(value.reached),
  };
  state.coverageIncomplete = bool(value.coverage_incomplete);
  return state;
}

function decodeCostsTotals(value: unknown): AdminCostsTotals | null {
  if (!isRecord(value)) return null;
  const totals: AdminCostsTotals = {
    estimatedUsd: optStr(value.estimated_usd),
    requests: int(value.requests),
    known: int(value.known),
    unknown: int(value.unknown),
    pending: int(value.pending),
    estimateComplete: bool(value.estimate_complete),
    budget: decodeBudgetState(value.budget),
  };
  return totals;
}

export function decodeCostsData(value: unknown): AdminCostsData | null {
  if (!isRecord(value) || !Array.isArray(value.owners)) return null;
  const owners: AdminCostsOwner[] = [];
  for (const raw of value.owners) {
    if (!isRecord(raw)) continue;
    owners.push({
      owner: str(raw.owner),
      requests: int(raw.requests),
      known: int(raw.known),
      unknown: int(raw.unknown),
      pending: int(raw.pending),
      estimatedUsd: optStr(raw.estimated_usd),
      estimateComplete: bool(raw.estimate_complete),
      budget: decodeBudgetState(raw.budget),
    });
  }
  const unpriced: AdminUnpricedRow[] = [];
  for (const raw of Array.isArray(value.unpriced) ? value.unpriced : []) {
    if (!isRecord(raw)) continue;
    unpriced.push({ model: optStr(raw.model), serviceId: optStr(raw.service_id), requests: int(raw.requests) });
  }
  return {
    month: optStr(value.month),
    currency: optStr(value.currency),
    source: optStr(value.source),
    rounding: optStr(value.rounding),
    coverage: optStr(value.coverage),
    totals: decodeCostsTotals(value.totals),
    owners,
    unpriced,
  };
}

export interface AdminCostsData {
  month: string | null;
  currency: string | null;
  source: string | null;
  rounding: string | null;
  coverage: string | null;
  totals: AdminCostsTotals | null;
  owners: AdminCostsOwner[];
  unpriced: AdminUnpricedRow[];
}

export interface AdminQualityItem {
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
  completedAttempts: number | null;
}

export interface AdminQualityExcluded {
  running: number | null;
  blocked: number | null;
  otherStatus: number | null;
  invalidDuration: number | null;
}

export interface AdminQualityData {
  items: AdminQualityItem[];
  excluded: AdminQualityExcluded;
  start: string | null;
  end: string | null;
  timezone: string | null;
  p95Method: string | null;
  successRateUnit: string | null;
  matchedRecords: number | null;
  sampledRecords: number | null;
  sampled: boolean;
  sampleLimit: number | null;
  omittedCompletedAttempts: number | null;
  groupLimit: number | null;
  oldestRetainedAt: string | null;
  coverage: string | null;
}

export function decodeQualityData(value: unknown): AdminQualityData | null {
  if (!isRecord(value) || !Array.isArray(value.items)) return null;
  const items: AdminQualityItem[] = [];
  for (const raw of value.items) {
    if (!isRecord(raw)) continue;
    items.push({
      serviceName: optStr(raw.service_name),
      serviceId: optStr(raw.service_id),
      model: optStr(raw.model),
      kind: str(raw.kind),
      successes: int(raw.successes),
      failures: int(raw.failures),
      successRate: num(raw.success_rate),
      latencySamples: int(raw.latency_samples),
      invalidDurations: int(raw.invalid_durations),
      averageMs: num(raw.average_ms),
      p95Ms: num(raw.p95_ms),
      completedAttempts: int(raw.completed_attempts),
    });
  }
  const rawExcluded = isRecord(value.excluded) ? value.excluded : {};
  return {
    items,
    excluded: {
      running: int(rawExcluded.running),
      blocked: int(rawExcluded.blocked),
      otherStatus: int(rawExcluded.other_status),
      invalidDuration: int(rawExcluded.invalid_duration),
    },
    start: optStr(value.start),
    end: optStr(value.end),
    timezone: optStr(value.timezone),
    p95Method: optStr(value.p95_method),
    successRateUnit: optStr(value.success_rate_unit),
    matchedRecords: int(value.matched_records),
    sampledRecords: int(value.sampled_records),
    sampled: bool(value.sampled),
    sampleLimit: int(value.sample_limit),
    omittedCompletedAttempts: int(value.omitted_completed_attempts),
    groupLimit: int(value.group_limit),
    oldestRetainedAt: optStr(value.oldest_retained_at),
    coverage: optStr(value.coverage),
  };
}

export interface AdminBudgetsData {
  perOwnerUsd: Record<string, string | null> | null;
  globalUsd: string | null;
  warnPercent: string | null;
}

export function decodeBudgetsData(value: unknown): AdminBudgetsData | null {
  if (!isRecord(value)) return null;
  let perOwner: Record<string, string | null> | null = null;
  if (isRecord(value.per_owner_usd)) {
    perOwner = {};
    for (const [owner, amount] of Object.entries(value.per_owner_usd)) perOwner[owner] = optStr(amount);
  }
  return {
    perOwnerUsd: perOwner,
    globalUsd: optStr(value.global_usd),
    warnPercent: optStr(value.warn_percent),
  };
}

export interface AdminHealthStorage {
  totalBytes: number | null;
  freeBytes: number | null;
  databaseBytes: number | null;
}

export interface AdminHealthCheck {
  name: string;
  detail: string | null;
  status: string;
}

export interface AdminHealthData {
  status: string;
  checkedAt: string | null;
  storage: AdminHealthStorage;
  checks: AdminHealthCheck[];
}

export function decodeHealthData(value: unknown): AdminHealthData | null {
  if (!isRecord(value) || !isRecord(value.storage) || !Array.isArray(value.checks)) return null;
  const checks: AdminHealthCheck[] = [];
  for (const raw of value.checks) {
    if (!isRecord(raw)) continue;
    checks.push({ name: str(raw.name), detail: optStr(raw.detail), status: str(raw.status) });
  }
  return {
    status: str(value.status),
    checkedAt: optStr(value.checked_at),
    storage: {
      totalBytes: num(value.storage.total_bytes),
      freeBytes: num(value.storage.free_bytes),
      databaseBytes: num(value.storage.database_bytes),
    },
    checks,
  };
}

/* ── settings payloads ────────────────────────────────────────────────── */

export interface AdminRetentionData {
  usageDays: number | null;
  errorDays: number | null;
  auditDays: number | null;
  minimumAuditDays: number | null;
  lastCleanupAt: string | null;
}

export function decodeRetentionData(value: unknown): AdminRetentionData | null {
  if (!isRecord(value)) return null;
  return {
    usageDays: int(value.usage_days),
    errorDays: int(value.error_days),
    auditDays: int(value.audit_days),
    minimumAuditDays: int(value.minimum_audit_days),
    lastCleanupAt: optStr(value.last_cleanup_at),
  };
}

export interface AdminLoginRateLimitData {
  attempts: number | null;
  windowSeconds: number | null;
  cooldownSeconds: number | null;
}

export function decodeLoginRateLimitData(value: unknown): AdminLoginRateLimitData | null {
  if (!isRecord(value)) return null;
  return {
    attempts: int(value.attempts),
    windowSeconds: int(value.window_seconds),
    cooldownSeconds: int(value.cooldown_seconds),
  };
}

export interface AdminApiRatePolicy {
  id: string;
  title: string;
  description: string;
  enabled: boolean;
  attempts: number | null;
  windowSeconds: number | null;
  cooldownSeconds: number | null;
  concurrency?: number | null;
  concurrencySupported: boolean;
}

export interface AdminApiRateLimitsData {
  policies: AdminApiRatePolicy[];
  recentBlocks: number | null;
}

export function decodeApiRateLimitsData(value: unknown): AdminApiRateLimitsData | null {
  if (!isRecord(value) || !Array.isArray(value.policies)) return null;
  const policies: AdminApiRatePolicy[] = [];
  for (const raw of value.policies) {
    if (!isRecord(raw)) continue;
    const policy: AdminApiRatePolicy = {
      id: str(raw.id),
      title: str(raw.title),
      description: str(raw.description),
      enabled: bool(raw.enabled),
      attempts: int(raw.attempts),
      windowSeconds: int(raw.window_seconds),
      cooldownSeconds: int(raw.cooldown_seconds),
      concurrencySupported: bool(raw.concurrency_supported),
    };
    policy.concurrency = int(raw.concurrency);
    policies.push(policy);
  }
  return { policies, recentBlocks: int(value.recent_blocks) };
}

interface AdminProviderKey {
  id: string;
  label: string;
  source: string;
  configured: boolean;
  fingerprint: string | null;
  environmentConfigured: boolean;
  error: string | null;
  stored: boolean;
}

export interface AdminWebSearchProvider extends AdminProviderKey {
  env: string;
}

export interface AdminReadingTTSData {
  providers: AdminProviderKey[];
  encryptionReady: boolean;
}

function decodeAdminProviderKey(raw: Record<string, unknown>): AdminProviderKey {
  return {
    id: str(raw.id),
    label: str(raw.label),
    source: str(raw.source),
    configured: bool(raw.configured),
    fingerprint: optStr(raw.fingerprint),
    environmentConfigured: bool(raw.environment_configured),
    error: optStr(raw.error),
    stored: bool(raw.stored),
  };
}

export function decodeReadingTTSData(value: unknown): AdminReadingTTSData | null {
  if (!isRecord(value) || !Array.isArray(value.providers)) return null;
  return {
    providers: value.providers.filter(isRecord).map(decodeAdminProviderKey),
    encryptionReady: bool(value.encryption_ready),
  };
}

export interface AdminWebSearchData {
  providers: AdminWebSearchProvider[];
  notice: string | null;
  encryptionReady: boolean;
  provider: string;
  fallbackEnabled: boolean;
}

export function decodeWebSearchData(value: unknown): AdminWebSearchData | null {
  if (!isRecord(value) || !Array.isArray(value.providers)) return null;
  const providers: AdminWebSearchProvider[] = [];
  for (const raw of value.providers) {
    if (!isRecord(raw)) continue;
    providers.push({ ...decodeAdminProviderKey(raw), env: str(raw.env) });
  }
  return {
    providers,
    notice: optStr(value.notice),
    encryptionReady: bool(value.encryption_ready),
    provider: str(value.provider),
    fallbackEnabled: bool(value.fallback_enabled),
  };
}

export interface AdminMembershipSettings {
  registrationOpen: boolean;
}

export function decodeMembershipSettings(value: unknown): AdminMembershipSettings | null {
  if (!isRecord(value)) return null;
  return { registrationOpen: bool(value.registration_open) };
}

export interface AdminTranscriptionRetrySettings {
  transcriptionRetryCount: number | null;
  transcriptionRetryDelaySeconds: number | null;
}

export function decodeTranscriptionRetrySettings(value: unknown): AdminTranscriptionRetrySettings | null {
  if (!isRecord(value)) return null;
  return {
    transcriptionRetryCount: int(value.transcription_retry_count),
    transcriptionRetryDelaySeconds: int(value.transcription_retry_delay_seconds),
  };
}

export interface AdminAlertSettings {
  enabled: boolean;
  failureEnabled: boolean;
  failureLookbackMinutes: number | null;
  failureThresholdPercent: number | null;
  failureMinSamples: number | null;
  stuckEnabled: boolean;
  stuckMinutes: number | null;
  quotaEnabled: boolean;
  quotaPercent: number | null;
  rateLimitEnabled: boolean;
  rateLimitMinSamples: number | null;
  loginRiskEnabled: boolean;
  loginRiskMinEvents: number | null;
  budgetEnabled: boolean;
  cooldownMinutes: number | null;
  webhookEnabled: boolean;
  webhookUrlConfigured: boolean;
  webhookSecretReady: boolean;
}

export function decodeAlertSettings(value: unknown): AdminAlertSettings | null {
  if (!isRecord(value)) return null;
  return {
    enabled: bool(value.enabled),
    failureEnabled: bool(value.failure_enabled),
    failureLookbackMinutes: int(value.failure_lookback_minutes),
    failureThresholdPercent: int(value.failure_threshold_percent),
    failureMinSamples: int(value.failure_min_samples),
    stuckEnabled: bool(value.stuck_enabled),
    stuckMinutes: int(value.stuck_minutes),
    quotaEnabled: bool(value.quota_enabled),
    quotaPercent: int(value.quota_percent),
    rateLimitEnabled: bool(value.rate_limit_enabled),
    rateLimitMinSamples: int(value.rate_limit_min_samples),
    loginRiskEnabled: bool(value.login_risk_enabled),
    loginRiskMinEvents: int(value.login_risk_min_events),
    budgetEnabled: bool(value.budget_enabled),
    cooldownMinutes: int(value.cooldown_minutes),
    webhookEnabled: bool(value.webhook_enabled),
    webhookUrlConfigured: bool(value.webhook_url_configured),
    webhookSecretReady: bool(value.webhook_secret_ready),
  };
}

export interface AdminBackupSettings {
  enabled: boolean;
  dailyUtc: string;
  retainCount: number | null;
  maxArchiveBytes: number | null;
  consistency: string | null;
  mediaNotice: string | null;
  restoreGuidance: string | null;
}

export function decodeBackupSettings(value: unknown): AdminBackupSettings | null {
  if (!isRecord(value)) return null;
  return {
    enabled: bool(value.enabled),
    dailyUtc: str(value.daily_utc),
    retainCount: int(value.retain_count),
    maxArchiveBytes: num(value.max_archive_bytes),
    consistency: optStr(value.consistency),
    mediaNotice: optStr(value.media_notice),
    restoreGuidance: optStr(value.restore_guidance),
  };
}

export interface AdminGDriveProgress {
  total: number | null;
  completed: number | null;
  uploaded: number | null;
  skipped: number | null;
  failed: number | null;
  currentFile: string;
  currentBytes: number | null;
  currentFileBytes: number | null;
}

export interface AdminGDriveStatus {
  connected: boolean;
  /** Google rejected the grant; only a 重新授權 restores the backup. */
  reauthRequired: boolean;
  email: string;
  folderId: string;
  folderName: string;
  lastSyncAt: string;
  lastSync: string;
  syncing: boolean;
  progress: AdminGDriveProgress;
  fileCount: number | null;
}

function decodeGDriveProgress(value: unknown): AdminGDriveProgress {
  const raw = isRecord(value) ? value : {};
  return {
    total: int(raw.total),
    completed: int(raw.completed),
    uploaded: int(raw.uploaded),
    skipped: int(raw.skipped),
    failed: int(raw.failed),
    currentFile: str(raw.current_file),
    currentBytes: num(raw.current_bytes),
    currentFileBytes: num(raw.current_file_bytes),
  };
}

export function decodeGDriveStatus(value: unknown): AdminGDriveStatus | null {
  if (!isRecord(value)) return null;
  return {
    connected: bool(value.connected),
    reauthRequired: bool(value.reauth_required),
    email: str(value.email),
    folderId: str(value.folder_id),
    folderName: str(value.folder_name),
    lastSyncAt: str(value.last_sync_at),
    lastSync: str(value.last_sync),
    syncing: bool(value.syncing),
    progress: decodeGDriveProgress(value.progress),
    fileCount: int(value.file_count),
  };
}

/* ── mega-s4 (MEGA S4 儲存設定；secret key 只回報 has_secret) ─────────── */

export interface AdminMegaS4Status {
  enabled: boolean;
  endpoint: string;
  /** 由 endpoint 解析出的 bucket 實際區域（例如 ap-tokyo-1），無法解析時為空字串 */
  endpointRegion: string;
  bucket: string;
  region: string;
  accessKeyId: string;
  hasSecret: boolean;
  configured: boolean;
  backupAvailable: boolean;
  updatedAt: string;
  lastBackupAt: string;
  lastBackupKey: string;
  lastBackupError: string;
  /** "" | idle | running | completed | partial | failed | interrupted */
  migrateStatus: string;
  migrateTotal: number;
  migrateDone: number;
  migrateSkipped: number;
  migrateMissing: number;
  migrateFailed: number;
  migrateBytes: number;
  migrateStartedAt: string;
  migrateFinishedAt: string;
  migrateError: string;
  migrateFailedKeys: string[];
  /** 目前 process 是否已實際以 MEGA S4 為儲存後端（搬移的安全閘門） */
  migrateBackendActive: boolean;
  /** 啟動後 endpoint、bucket 或 Access Key 是否已被改存成另一個目的地（搬移需重啟才可執行） */
  migrateDestinationChanged: boolean;
}

export function decodeMegaS4Status(value: unknown): AdminMegaS4Status | null {
  if (!isRecord(value)) return null;
  return {
    enabled: bool(value.enabled),
    endpoint: str(value.endpoint),
    endpointRegion: str(value.endpoint_region),
    bucket: str(value.bucket),
    region: str(value.region),
    accessKeyId: str(value.access_key_id),
    hasSecret: bool(value.has_secret),
    configured: bool(value.configured),
    backupAvailable: bool(value.backup_available),
    updatedAt: str(value.updated_at),
    lastBackupAt: str(value.last_backup_at),
    lastBackupKey: str(value.last_backup_key),
    lastBackupError: str(value.last_backup_error),
    migrateStatus: str(value.migrate_status),
    migrateTotal: int(value.migrate_total) ?? 0,
    migrateDone: int(value.migrate_done) ?? 0,
    migrateSkipped: int(value.migrate_skipped) ?? 0,
    migrateMissing: int(value.migrate_missing) ?? 0,
    migrateFailed: int(value.migrate_failed) ?? 0,
    migrateBytes: int(value.migrate_bytes) ?? 0,
    migrateStartedAt: str(value.migrate_started_at),
    migrateFinishedAt: str(value.migrate_finished_at),
    migrateError: str(value.migrate_error),
    migrateFailedKeys: Array.isArray(value.migrate_failed_keys)
      ? value.migrate_failed_keys.filter((key): key is string => typeof key === "string")
      : [],
    migrateBackendActive: bool(value.migrate_backend_active),
    migrateDestinationChanged: bool(value.migrate_destination_changed),
  };
}

/* ── cloudflare-tunnel (Tunnel token 只回報 has_token；state 是 supervisor 即時狀態) ── */

export interface AdminTunnelStatus {
  enabled: boolean;
  hasToken: boolean;
  configured: boolean;
  /** disabled | running | suspended-unhealthy | stopped | ineligible | error */
  state: string;
  lastError: string;
  updatedAt: string;
}

export function decodeTunnelStatus(value: unknown): AdminTunnelStatus | null {
  if (!isRecord(value)) return null;
  return {
    enabled: bool(value.enabled),
    hasToken: bool(value.has_token),
    configured: bool(value.configured),
    state: str(value.state),
    lastError: str(value.last_error),
    updatedAt: str(value.updated_at),
  };
}

/* ── updates (M11/X29: the server state machine is the verdict) ───────── */

export interface AdminUpdateStatus {
  phase: string;
  reachable: boolean;
  configured: boolean;
  canUpdate: boolean;
  message: string;
  appVersion: string | null;
  buildCommit: string | null;
  currentVersion: string | null;
  latestVersion: string | null;
  currentImageId: string | null;
  latestImageId: string | null;
  checkedAt: string | null;
  finishedAt: string | null;
}

export function decodeUpdateStatus(value: unknown): AdminUpdateStatus | null {
  if (!isRecord(value)) return null;
  return {
    phase: str(value.phase),
    reachable: bool(value.reachable),
    configured: bool(value.configured),
    canUpdate: bool(value.can_update),
    message: str(value.message),
    appVersion: optStr(value.app_version),
    buildCommit: optStr(value.build_commit),
    currentVersion: optStr(value.current_version),
    latestVersion: optStr(value.latest_version),
    currentImageId: optStr(value.current_image_id),
    latestImageId: optStr(value.latest_image_id),
    checkedAt: optStr(value.checked_at),
    finishedAt: optStr(value.finished_at),
  };
}

/* ── action results / service tests ───────────────────────────────────── */

export interface AdminSyncResult {
  status: string;
  backfilled: number | null;
  rowCount: number | null;
  added: number | null;
  updated: number | null;
  removed: number | null;
}

export function decodeSyncResult(value: unknown): AdminSyncResult | null {
  if (!isRecord(value)) return null;
  return {
    status: str(value.status),
    backfilled: int(value.backfilled),
    rowCount: int(value.row_count),
    added: int(value.added),
    updated: int(value.updated),
    removed: int(value.removed),
  };
}

export interface AdminActionResult {
  /** Newly queued Ask AI evaluation. */
  id?: string;
  accepted?: boolean;
  total?: number | null;
  backup?: { status: string | null } | null;
  deleted?: boolean | { usage: number | null; errors: number | null; audit: number | null } | null;
  sync?: AdminSyncResult | null;
  /** Test results (services/{id}/test, test-transcription). */
  ok?: boolean;
  message?: string;
  reply?: string | null;
  latencyMs?: number | null;
  characterCount?: number | null;
  segmentCount?: number | null;
  /** gdrive/connect. */
  authorizeUrl?: string | null;
}

export function decodeActionResult(value: unknown): AdminActionResult {
  if (!isRecord(value)) return {};
  const result: AdminActionResult = {};
  if ("accepted" in value) result.accepted = bool(value.accepted);
  if ("total" in value) result.total = int(value.total);
  if ("backup" in value) {
    result.backup = isRecord(value.backup) ? { status: optStr(value.backup.status) } : null;
  }
  if ("deleted" in value) {
    result.deleted = typeof value.deleted === "boolean"
      ? value.deleted
      : isRecord(value.deleted)
        ? { usage: int(value.deleted.usage), errors: int(value.deleted.errors), audit: int(value.deleted.audit) }
        : null;
  }
  if ("sync" in value) result.sync = decodeSyncResult(value.sync);
  if ("ok" in value) result.ok = bool(value.ok);
  if ("message" in value) result.message = str(value.message);
  if ("reply" in value) result.reply = optStr(value.reply);
  if ("latency_ms" in value) result.latencyMs = num(value.latency_ms);
  if ("character_count" in value) result.characterCount = int(value.character_count);
  if ("segment_count" in value) result.segmentCount = int(value.segment_count);
  if ("authorize_url" in value) result.authorizeUrl = optStr(value.authorize_url);
  return result;
}

export interface AdminModelOption {
  id: string;
  label: string | null;
}

export interface AdminModelsResult {
  models: AdminModelOption[];
  other: AdminModelOption[];
  total: number | null;
  otherTotal: number | null;
  filtered: number | null;
  truncated: boolean;
}

export function decodeModelsResult(value: unknown): AdminModelsResult | null {
  if (!isRecord(value) || !Array.isArray(value.models)) return null;
  const clean = (items: unknown[]): AdminModelOption[] => {
    const options: AdminModelOption[] = [];
    for (const entry of items) {
      if (!isRecord(entry)) continue;
      const id = optStr(entry.id);
      if (!id) continue;
      options.push({ id, label: optStr(entry.label) });
    }
    return options;
  };
  return {
    models: clean(value.models),
    other: Array.isArray(value.other) ? clean(value.other) : [],
    total: int(value.total),
    otherTotal: int(value.other_total),
    filtered: int(value.filtered),
    truncated: bool(value.truncated),
  };
}

/** `{ ok, message, reply?, latency_ms }` envelopes decode into the result. */
export function decodeTestResult(value: unknown): AdminActionResult | null {
  if (!isRecord(value)) return null;
  return decodeActionResult(value);
}
