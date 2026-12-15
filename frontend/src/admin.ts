// 由 frontend/src/admin.ts 編譯產生 static/admin.js；請勿手動編輯 static/admin.js。
"use strict";
type AdminValue = string | number | boolean | null | undefined;
type AdminTimeValue = string | number | null | undefined;
type AdminJsonValue = string | number | boolean | null | AdminJsonArray | AdminJsonObject;
interface AdminJsonArray extends Array<AdminJsonValue> {}
interface AdminJsonObject { [key: string]: AdminJsonValue; }
type AdminApiBody = BodyInit | object;
type AdminFormControl = HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement;
type AdminCell = AdminValue | Element;

interface AdminRequestInit {
  method: string;
  credentials: RequestCredentials;
  cache: RequestCache;
  headers: Record<string, string>;
  signal?: AbortSignal;
  body?: BodyInit | null;
}
interface AdminRequestError extends Error {
  status?: number;
  errorId?: string;
}
interface AdminApiOptions {
  method?: string;
  signal?: AbortSignal;
  contentType?: string;
  headers?: Record<string, string>;
  body?: AdminApiBody;
  rawBody?: boolean;
}
interface AdminSyncResult {
  status: string;
  backfilled: number;
  row_count: number;
  added: number;
  updated: number;
  removed: number;
}
interface AdminActionResult {
  accepted?: boolean;
  total?: number;
  backup?: { status?: string | null } | null;
  deleted?: { usage?: number | null; errors?: number | null; audit?: number | null } | null;
  sync?: AdminSyncResult | null;
}
interface AdminActionOptions {
  title?: string;
  message?: string;
  path: string;
  method?: string;
  body?: AdminApiBody;
  success?: string | ((result: AdminActionResult) => string);
  after?: ((result: AdminActionResult) => void) | null;
}
interface AdminEditorOptions {
  saveLabel?: string;
  busyLabel?: string;
  successMessage?: string;
}
interface AdminFieldOptions {
  type?: string;
  min?: number;
  max?: number;
  step?: number | string;
  required?: boolean;
  maxLength?: number;
  disabled?: boolean;
  help?: string;
  placeholder?: string;
  accept?: string;
  autoComplete?: string;
  choices?: string[][];
}
interface AdminSectionSpec {
  title: string;
  eyebrow: string;
  description: string;
  create?: string;
  export?: boolean;
}
interface AdminFilterSpec {
  key: string;
  label: string;
  placeholder?: string;
  type?: string;
  choices?: [string, string][];
}
interface AdminSession {
  authenticated?: boolean;
  admin_role?: string;
  admin_capabilities?: string[];
  email?: string | null;
}
interface AdminPageState {
  filters: Record<string, string>;
  limit: number;
  offset: number;
}
interface AdminEditorState {
  submit: () => Promise<string | boolean>;
  baseline: string;
  origin: string;
  saveLabel: string;
  busyLabel: string;
  successMessage?: string;
}
interface AdminState {
  authorized: boolean;
  session: AdminSession | null;
  active: string;
  generation: number;
  controller: AbortController | null;
  pages: Record<string, AdminPageState>;
  editor: AdminEditorState | null;
  editorBusy: boolean;
  confirm: ((accepted: boolean) => void) | null;
  detailGeneration: number;
  retentionDirty: boolean;
  retentionBusy: boolean;
  toastTimer: ReturnType<typeof setTimeout> | null;
  pending: Set<string>;
  dialogOpeners: Map<HTMLDialogElement, HTMLElement | null>;
  updateTimer: ReturnType<typeof setTimeout> | null;
  updateDeadline: number;
  backupTimer: ReturnType<typeof setTimeout> | null;
  backupRunning: boolean;
  gdriveTimer: ReturnType<typeof setTimeout> | null;
  gdriveStatus: AdminGDriveStatus | null;
  gdriveProgressDialog: HTMLDialogElement | null;
  autoRefreshTimer: ReturnType<typeof setTimeout> | null;
  autoRefreshMs: number;
}
type AdminDetailField = [string, AdminValue, boolean?];
interface AdminActivityDevice {
  browser?: string | null;
  version?: string | null;
  os?: string | null;
}
// AdminLoginSignals is the stored device evidence behind one sign-in's
// hardware fingerprint: the User-Agent Client Hints and TLS state the server
// hashed, plus the spoof-contradiction verdict.
interface AdminLoginSignals {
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
interface AdminGDriveProgress {
  total: number;
  completed: number;
  uploaded: number;
  skipped: number;
  failed: number;
  current_file: string;
  current_bytes: number;
  current_file_bytes: number;
}
interface AdminGDriveStatus {
  connected: boolean;
  // Google 已拒絕這份授權：重新授權前只顯示一個明確錯誤。
  reauth_required: boolean;
  email: string;
  folder_id: string;
  folder_name: string;
  last_sync_at: string;
  last_sync: string;
  syncing: boolean;
  progress: AdminGDriveProgress;
  file_count: number;
}
interface AdminUserRow {
  id: string;
  email: string;
  display_name: string | null;
  source: string;
  enabled: boolean;
  admin_role: string;
  is_admin: boolean;
  membership_role: string;
  monthly_limit: number | null;
  month_used: number | null;
  video_count: number;
  last_login_at: string | null;
}
interface AdminServiceRow {
  id: string;
  name: string;
  kind: string;
  base_url: string | null;
  model: string;
  protocol: string;
  source: string;
  effective: boolean;
  enabled: boolean;
  key_available: boolean;
  is_default: boolean;
  read_only: boolean;
  key_id: string | null;
  backup_id?: string;
  backup_name?: string | null;
  retry_count?: number;
  retry_wait_seconds?: number;
  rpm?: number;
  tpm?: number;
  rpd?: number;
  limits_tier?: string;
  rpm_effective?: number;
  tpm_effective?: number;
  rpd_effective?: number;
  limits_source?: string;
  today_requests?: number;
}
interface AdminLimitsEntry {
  rpm: number | null;
  tpm: number | null;
  rpd: number | null;
  note?: string;
}
interface AdminLimitsSource {
  url: string;
  retrieved?: string;
  note?: string;
}
interface AdminLimitsModel {
  id: string;
  name?: string;
  kind?: string;
  match?: string[];
  limits: Record<string, AdminLimitsEntry>;
  source?: AdminLimitsSource;
  note?: string;
}
interface AdminLimitsTier {
  id: string;
  name: string;
  qualify?: string;
  note?: string;
}
interface AdminLimitsProvider {
  id: string;
  name: string;
  docs?: string;
  tiers: AdminLimitsTier[];
  models: AdminLimitsModel[];
}
interface AdminLimitsDocument {
  schema_version: number;
  updated_at?: string;
  note?: string;
  providers: AdminLimitsProvider[];
}
interface AdminLimitsCatalog {
  document?: AdminLimitsDocument;
  path: string;
  seed_written?: boolean;
  error?: string;
}
interface AdminKeyRow {
  id: string;
  name: string;
  read_only: boolean;
  enabled: boolean;
  masked: string | null;
  fingerprint: string | null;
  service_count: number;
  last_used_at: string | null;
}
interface AdminUsageRow {
  id: string;
  owner: string;
  created_at: string;
  updated_at: string;
  service_name: string | null;
  service_id: string | null;
  kind: string;
  model: string | null;
  operation: string;
  status: string;
  input_tokens: number;
  output_tokens: number;
  duration_ms: number | null;
  video_id: string | null;
  job_id: string | null;
  error: string | null;
  question: string | null;
  request_id: string | null;
  provider_request_id: string | null;
  upstream_status: number | null;
  error_code: string | null;
  reported_chars: number | null;
  estimated_chars: number | null;
  generation_id?: string | null;
  segment_ref: string | null;
}
interface AdminUsageGroup {
  video_id: string | null;
  video_title: string | null;
  events: number;
  errors: number;
  first_at: string;
  last_at: string;
}
interface AdminErrorRow {
  id: string;
  message: string | null;
  source: string;
  operation: string;
  owner: string | null;
  resolved: boolean;
  created_at: string;
  service_id: string | null;
  job_id: string | null;
  video_id: string | null;
}
interface AdminAuditRow {
  id: string;
  actor: string | null;
  action: string;
  target: string | null;
  detail?: AdminJsonValue;
  created_at: string;
}
interface AdminJobRow {
  id: string;
  video_id: string | null;
  video_title: string | null;
  owner: string;
  kind: string;
  status: string;
  step: string | null;
  attempt: number;
  progress: number | null;
  created_at: string;
  updated_at: string;
  error: string | null;
}
interface AdminJobLogRow {
  id: string | number;
  created_at: string;
  level: string | null;
  stage: string | null;
  message: string | null;
}
interface AdminActivityRow {
  id: string;
  type: string;
  owner: string;
  viewer_type: string;
  created_at: string;
  updated_at: string;
  video_title: string | null;
  video_id: string | null;
  share_id: string | null;
  status: string;
  watch_seconds: number;
  position: number;
  duration: number;
  progress: number | null;
  session_id: string | null;
  event_count: number;
  device: AdminActivityDevice | null;
  ip_address: string | null;
  device_type: string | null;
  device_fp: string | null;
  device_signals: AdminLoginSignals | string | null;
  risk: string | null;
  reason: string | null;
  operation: string | null;
  service_name: string | null;
  kind: string;
  model: string | null;
  duration_ms: number | null;
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  snapshot_time_ms: number | null;
  question: string | null;
  source?: string | null;
  action?: string | null;
  method?: string | null;
  target?: string | null;
  status_code?: number | null;
  token_id?: string | null;
  client_id?: string | null;
}
interface AdminActivityEvent {
  created_at: string;
  received_at: string;
  sequence: number | null;
  event: string;
  position: number;
  duration: number;
  watch_seconds: number;
}
interface AdminShareRow {
  id: string;
  label: string | null;
  folder: boolean;
  status: string;
  expires_at: string | null;
  revoked_at: string | null;
}
interface AdminTrendPoint {
  day: string;
  requests: number;
  errors: number;
}
interface AdminOverviewStats {
  requests: number;
  errors: number;
  success_rate: number | null;
  active_jobs: number;
  users: number;
  enabled_users: number;
  input_tokens: number;
  output_tokens: number;
}
interface AdminModelOption {
  id: string;
  label?: string | null;
}
interface AdminHealthStorage {
  total_bytes: number;
  free_bytes: number;
  database_bytes: number;
}
interface AdminHealthCheck {
  name: string;
  detail: string | null;
  status: string;
}
interface AdminApiRatePolicy {
  id: string;
  title: string;
  description: string;
  enabled: boolean;
  attempts: number;
  window_seconds: number;
  cooldown_seconds: number;
  concurrency?: number;
  concurrency_supported: boolean;
}
interface AdminProviderKey {
  id: string;
  label: string;
  source: string;
  configured: boolean;
  fingerprint: string | null;
  environment_configured: boolean;
  error: string | null;
  stored: boolean;
}
interface AdminWebSearchProvider extends AdminProviderKey {
  env: string;
}
interface AdminReadingTTSData {
  providers: AdminProviderKey[];
  encryption_ready: boolean;
}
interface AdminListData {
  items: AdminListItem[];
  total: number;
  limit: number;
  offset: number;
  running?: boolean;
  managed_by?: string;
  grouped_by?: string | null;
  events?: number;
  catalog?: AdminOpCatalog | null;
}
interface AdminOverviewData {
  stats: AdminOverviewStats;
  trend: AdminTrendPoint[];
  services: AdminServiceRow[];
  period_days: number;
}
interface AdminHealthData {
  status: string;
  checked_at: string | null;
  storage: AdminHealthStorage;
  checks: AdminHealthCheck[];
}
interface AdminLoginRateLimitData {
  attempts: number;
  window_seconds: number;
  cooldown_seconds: number;
}
interface AdminApiRateLimitsData {
  policies: AdminApiRatePolicy[];
  recent_blocks: number;
}
interface AdminWebSearchData {
  providers: AdminWebSearchProvider[];
  notice: string | null;
  encryption_ready: boolean;
  provider: string;
  fallback_enabled: boolean;
}
interface AdminRetentionData {
  usage_days: number;
  error_days: number;
  audit_days: number;
  minimum_audit_days: number;
  last_cleanup_at: string | null;
}
interface AdminMembershipSettings {
  registration_open: boolean;
}
interface AdminUserSaveBody {
  display_name: string;
  enabled: boolean;
  monthly_limit: number | null;
  membership_role?: string;
  email?: string;
}
interface AdminKeySaveBody {
  name: string;
  enabled: boolean;
  secret?: string;
}
interface AdminListItem {
  id: string;
  created_at: string;
  updated_at: string;
  email: string;
  display_name: string;
  source: string;
  enabled: boolean;
  admin_role: string;
  is_admin: boolean;
  membership_role: string;
  monthly_limit: number;
  month_used: number;
  video_count: number;
  last_login_at: string;
  name: string;
  kind: string;
  base_url: string;
  model: string;
  protocol: string;
  effective: boolean;
  key_available: boolean;
  is_default: boolean;
  read_only: boolean;
  key_id: string;
  masked: string;
  fingerprint: string;
  service_count: number;
  last_used_at: string;
  owner: string;
  service_name: string;
  service_id: string;
  operation: string;
  status: string;
  input_tokens: number;
  output_tokens: number;
  duration_ms: number;
  video_id: string;
  video_title: string;
  job_id: string;
  error: string;
  question: string;
  request_id: string | null;
  provider_request_id: string | null;
  upstream_status: number | null;
  error_code: string | null;
  reported_chars: number | null;
  estimated_chars: number | null;
  generation_id?: string | null;
  segment_ref: string | null;
  message: string;
  resolved: boolean;
  actor: string;
  action: string;
  target: string;
  detail: AdminJsonValue;
  step: string;
  attempt: number;
  progress: number;
  level: string;
  stage: string;
  type: string;
  viewer_type: string;
  share_id: string;
  watch_seconds: number;
  position: number;
  duration: number;
  session_id: string;
  event_count: number;
  device: AdminActivityDevice;
  ip_address: string;
  device_type: string;
  device_fp: string;
  device_signals: AdminLoginSignals | string;
  risk: string;
  reason: string;
  total_tokens: number;
  snapshot_time_ms: number;
  events: number;
  errors: number;
  first_at: string;
  last_at: string;
  received_at: string;
  sequence: number;
  event: string;
  title: string;
  severity: string;
  active: boolean;
  occurrences: number;
  acknowledged_at: string;
  acknowledged_by: string;
  webhook_state: string;
  attempts: number;
  next_attempt_at: string;
  delivered_at: string;
  delivery_error: string;
  metadata: AdminJsonValue;
  finished_at: string;
  size_bytes: number;
  sha256: string;
  storage_mode: string;
  input_usd_per_million: string;
  output_usd_per_million: string;
  successes: number;
  failures: number;
  success_rate: number;
  latency_samples: number;
  invalid_durations: number;
  average_ms: number;
  p95_ms: number;
  completed_attempts: number;
}
interface AdminApiPayload {
  error: string | null;
  error_id: string | null;
  authenticated: boolean;
  admin_role: string;
  admin_capabilities: string[];
  email: string | null;
  items: AdminListItem[];
  total: number;
  limit: number;
  offset: number;
  running: boolean;
  managed_by?: string;
  grouped_by: string | null;
  events: number;
  catalog: AdminOpCatalog | null;
  stats: AdminOverviewStats;
  trend: AdminTrendPoint[];
  services: AdminServiceRow[];
  period_days: number;
  history_complete: boolean;
  shares: AdminShareRow[];
  registration_open: boolean;
  transcription_retry_count: number;
  transcription_retry_delay_seconds: number;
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
  webhook_url_configured: boolean;
  webhook_secret_ready: boolean;
  daily_utc: string;
  retain_count: number;
  max_archive_bytes: number;
  consistency: string | null;
  media_notice: string | null;
  restore_guidance: string | null;
  backup: { status: string | null } | null;
  deleted: { usage: number | null; errors: number | null; audit: number | null } | null;
  sync: AdminSyncResult | null;
  ok: boolean;
  message: string;
  reply: string | null;
  latency_ms: number | null;
  character_count: number;
  segment_count: number;
  models: AdminModelOption[];
  other: AdminModelOption[];
  other_total: number;
  filtered: number;
  truncated: boolean;
  status: string;
  checked_at: string | null;
  storage: AdminHealthStorage;
  checks: AdminHealthCheck[];
  attempts: number;
  window_seconds: number;
  cooldown_seconds: number;
  policies: AdminApiRatePolicy[];
  recent_blocks: number;
  providers: AdminWebSearchProvider[];
  notice: string | null;
  encryption_ready: boolean;
  provider: string;
  fallback_enabled: boolean;
  usage_days: number;
  error_days: number;
  audit_days: number;
  minimum_audit_days: number;
  last_cleanup_at: string | null;
  global_usd: string | null;
  warn_percent: number | null;
  per_owner_usd: Record<string, string> | null;
  month: string | null;
  currency: string | null;
  source: string | null;
  rounding: string | null;
  coverage: string | null;
  totals: AdminOpCostsTotals;
  owners: AdminOpCostsOwner[];
  unpriced: AdminOpUnpricedRow[];
  excluded: AdminOpQualityExcluded;
  start: string | null;
  end: string | null;
  timezone: string | null;
  p95_method: string | null;
  success_rate_unit: string | null;
  matched_records: number;
  sampled_records: number;
  sampled: boolean;
  sample_limit: number;
  omitted_completed_attempts: number;
  group_limit: number;
  oldest_retained_at: string | null;
  phase: string;
  reachable: boolean;
  configured: boolean;
  can_update: boolean;
  app_version: string | null;
  build_commit: string | null;
  current_version: string | null;
  latest_version: string | null;
  current_image_id: string | null;
  latest_image_id: string | null;
  finished_at: string | null;
}


const $admin = <T extends Element = HTMLElement>(selector: string): T => document.querySelector(selector) as T;
const SECTIONS: Record<string, AdminSectionSpec> = {
  overview: { title: "總覽", eyebrow: "WORKSPACE AT A GLANCE", description: "掌握使用者、AI 請求與背景工作的實際狀態。所有數據來自此工作區。" },
  users: { title: "使用者管理", eyebrow: "PEOPLE & ACCESS", description: "管理登入授權與每月 AI 請求額度。停用帳號不會刪除既有影片與檔案。", create: "新增使用者" },
  services: { title: "AI 服務管理", eyebrow: "YOUR AI INFRASTRUCTURE", description: "管理對話與語音轉錄服務，為每種類型選擇一個預設服務，並設定各自的重試與 RPM／TPM／RPD 呼叫限制；可指定備援服務，主服務無法使用時自動切換。", create: "新增 AI 服務" },
  keys: { title: "AI 金鑰管理", eyebrow: "SECRETS, KEPT SECRET", description: "集中管理加密金鑰與服務綁定。只顯示遮罩與指紋，不提供金鑰回讀。", create: "新增 AI 金鑰" },
  activity: { title: "使用者活動紀錄", eyebrow: "WATCH, SIGN IN & ASK", description: "查看最近 90 天的觀看、登入與 AI 使用紀錄；僅完整管理員可存取。", export: true },
  usage: { title: "AI 使用紀錄", eyebrow: "REQUESTS & UTILIZATION", description: "追蹤請求結果、模型、耗時與可取得的 Token 數量，不記錄提示詞或模型回答。", export: true },
  errors: { title: "服務錯誤紀錄", eyebrow: "ISSUES TO INVESTIGATE", description: "集中檢查 AI、背景工作與 HTTP 錯誤；確認排除後可標記為已處理。", export: true },
  audit: { title: "管理稽核紀錄", eyebrow: "AN ACCOUNTABLE WORKSPACE", description: "檢視管理員操作的執行者、時間與變更摘要。稽核紀錄唯讀；檢視與匯出紀錄本身不另外記錄。", export: true },
  jobs: { title: "處理工作", eyebrow: "CROSS-WORKSPACE OPERATIONS", description: "檢視所有使用者的背景工作與處理日誌，可取消進行中的工作或重試失敗的工作。" },
  health: { title: "系統健康", eyebrow: "LOCAL SYSTEM READINESS", description: "檢查本機設定、儲存空間與必要相依項目。此處不是外部 AI 服務的即時健康探測。" },
  updates: { title: "系統更新", eyebrow: "UPDATE WITHOUT A SERVER LOGIN", description: "由完整管理員檢查並更新 Vidora Docker 映像，保留資料卷與設定，並追蹤重啟結果。" },
  retention: { title: "資料保留政策", eyebrow: "KEEP ONLY WHAT YOU NEED", description: "設定紀錄保留期限，讓系統定期維護；必要時也可手動執行清理。" },
  "login-rate-limit": { title: "登入限流", eyebrow: "LOGIN ADMISSION CONTROL", description: "全站登入與 OAuth callback 保護；僅完整管理員可設定，不影響訪客分享的獨立限流。" },
  "api-rate-limits": { title: "API 限流", eyebrow: "EXPENSIVE ENDPOINTS, BOUNDED", description: "限制 Ask AI、影片上傳、網址匯入與管理端點的請求頻率與並行數；超限回傳 429 與 Retry-After。" },
  "web-search": { title: "網路搜尋", eyebrow: "LIVE SOURCES, YOUR KEYS", description: "設定 Ask AI 使用的搜尋供應商與加密金鑰；資料庫金鑰優先於環境變數，只顯示指紋不回讀。" },
  "reading-tts": { title: "朗讀語音（TTS）", eyebrow: "", description: "設定閱讀摘要與逐字稿使用的 OpenAI 和 ElevenLabs 金鑰。" },
  roles: { title: "管理角色", eyebrow: "LEAST PRIVILEGE BY DESIGN", description: "管理角色僅能由部署環境授予。每次 API 都重新驗證權限，無法在網頁自行升級。" },
  alerts: { title: "異常通知", eyebrow: "KNOW BEFORE IT ESCALATES", description: "集中追蹤失敗率、卡住工作、請求配額及預算警示；可啟用自訂 HTTPS Webhook。" },
  backups: { title: "備份與復原", eyebrow: "RECOVERY WITH CONFIDENCE", description: "排程資料庫與本機媒體備份，支援備份檔上傳、驗證、下載與安全還原。", create: "立即備份" },
  "google-drive": { title: "Google Drive 備份", eyebrow: "VIDEOS, OFF-SITE", description: "連接 Google 帳號，每部影片各自備份到一個資料夾，內含影片原檔與字幕檔。" },
  costs: { title: "AI 成本報表", eyebrow: "ESTIMATES, NOT INVOICES", description: "依請求當下單價與供應商回報 Token 估算 USD。未知成本不當作零，預算只告警、不阻擋。" },
  quality: { title: "服務品質分析", eyebrow: "MEASURE WHAT MATTERS", description: "比較各服務／模型的成功率、平均與 P95 延遲。排除尚未完成及被配額阻擋的請求。" },
  pricing: { title: "模型單價", eyebrow: "TRANSPARENT TOKEN PRICING", description: "手動單價優先；未匹配時使用自動同步的 models.dev 價格目錄。變更不會追溯重算歷史請求。", create: "新增模型單價" },
  budgets: { title: "月預算", eyebrow: "WARN, NEVER BLOCK", description: "設定全站與每使用者的 UTC 月預算及警示比例；僅供估算警示，不取代原有請求次數配額。" },
};
const SECTION_CAPABILITIES: Record<string, string> = { "login-rate-limit": "settings.read", "api-rate-limits": "settings.read", "web-search": "settings.read", "reading-tts": "settings.read", retention: "settings.read", "google-drive": "settings.read", pricing: "pricing.read", budgets: "budgets.read", roles: "users.read" };
const ROLE_LABELS: Record<string, string> = { admin: "完整管理員", operator: "營運管理", viewer: "唯讀檢視" };
function can(capability: string) { return adminState.session?.admin_capabilities?.includes(capability) === true; }
function canView(section: string) {
  if (section === "activity") return adminState.session?.authenticated === true && adminState.session?.admin_role === "admin" && can("exports.read");
  return can(SECTION_CAPABILITIES[section] || `${section}.read`);
}
function canManageUser(user: AdminUserRow) { return can("users.write") && (adminState.session?.admin_role === "admin" || !user.admin_role && !user.is_admin); }
const LIST_SECTIONS = new Set(["users", "services", "keys", "usage", "activity", "errors", "audit", "jobs", "alerts", "backups", "pricing"]);
const FILTERS: Record<string, AdminFilterSpec[]> = {
  users: [
    { key: "q", label: "搜尋使用者", placeholder: "電子郵件或顯示名稱", type: "search" },
    { key: "membership_role", label: "會員身分", choices: [["", "所有會員身分"], ["admin", "管理員"], ["user", "使用者"], ["guest", "訪客"]] },
    { key: "enabled", label: "帳號狀態", choices: [["", "所有狀態"], ["1", "已啟用"], ["0", "已停用"]] },
  ],
  services: [], keys: [], backups: [], pricing: [],
  activity: [
    { key: "type", label: "活動類型", choices: [["", "全部活動"], ["watch", "觀看紀錄"], ["login", "登入紀錄"], ["ai", "AI 使用紀錄"], ["web", "網頁操作"], ["api", "AI 工具操作"]] },
    { key: "owner", label: "使用者", placeholder: "電子郵件、anonymous 或 unknown", type: "text" },
    { key: "video_id", label: "影片 ID", placeholder: "完整影片 ID", type: "text" },
    { key: "q", label: "搜尋紀錄", placeholder: "影片、提問、模型、登入 IP 或關鍵字", type: "search" },
    { key: "from", label: "起始日期（UTC）", type: "date" }, { key: "to", label: "結束日期（UTC）", type: "date" },
  ],
  alerts: [{ key: "acknowledged", label: "確認狀態", choices: [["", "全部通知"], ["0", "待確認"], ["1", "已確認"]] }, { key: "active", label: "條件狀態", choices: [["", "全部條件"], ["1", "異常中"], ["0", "已恢復"]] }],
  costs: [{ key: "month", label: "UTC 月份", type: "month" }],
  quality: [
    { key: "start", label: "起始日期（UTC，含）", type: "date" }, { key: "end", label: "結束日期（UTC，不含）", type: "date" },
    { key: "service_id", label: "服務 ID", type: "text" }, { key: "model", label: "模型", type: "text" },
  ],
  usage: [
    { key: "q", label: "搜尋紀錄", placeholder: "模型、操作、影片或紀錄關鍵字", type: "search" },
    { key: "event", label: "事件編號", placeholder: "EVT-XXXXXXXX", type: "text" },
    { key: "owner", label: "使用者", placeholder: "電子郵件", type: "text" },
    { key: "video_id", label: "影片 ID", placeholder: "完整影片 ID", type: "text" },
    { key: "service_id", label: "供應商", placeholder: "服務 ID", type: "text" },
    { key: "operation", label: "功能", placeholder: "操作名稱", type: "text" },
    { key: "kind", label: "服務類型", choices: [["", "所有類型"], ["chat", "對話"], ["transcription", "語音轉錄"], ["tts", "朗讀合成"], ["search", "網頁搜尋"]] },
    { key: "status", label: "請求狀態", choices: [["", "所有狀態"], ["running", "進行中"], ["success", "成功"], ["error", "失敗"], ["local_error", "本機失敗"], ["cache_hit", "播放已存音檔"], ["cancelled", "已取消"], ["blocked", "已阻擋"]] },
    { key: "from", label: "起始日期（UTC）", type: "date" }, { key: "to", label: "結束日期（UTC）", type: "date" },
  ],
  errors: [
    { key: "q", label: "搜尋錯誤", placeholder: "錯誤摘要或操作關鍵字", type: "search" },
    { key: "event", label: "事件編號", placeholder: "EVT-XXXXXXXX", type: "text" },
    { key: "owner", label: "使用者", placeholder: "電子郵件", type: "text" },
    { key: "service_id", label: "供應商", placeholder: "服務 ID", type: "text" },
    { key: "operation", label: "功能", placeholder: "操作名稱", type: "text" },
    { key: "source", label: "錯誤來源", choices: [["", "所有來源"], ["ai", "AI 請求"], ["job", "背景工作"], ["http", "HTTP"], ["reading-tts", "朗讀 TTS"], ["reading-client", "朗讀前端"]] },
    { key: "resolved", label: "處理狀態", choices: [["", "所有狀態"], ["0", "待處理"], ["1", "已處理"]] },
    { key: "from", label: "起始日期（UTC）", type: "date" }, { key: "to", label: "結束日期（UTC）", type: "date" },
  ],
  audit: [
    { key: "q", label: "搜尋稽核紀錄", placeholder: "執行者、操作或對象", type: "search" },
    { key: "from", label: "起始日期（UTC）", type: "date" }, { key: "to", label: "結束日期（UTC）", type: "date" },
  ],
  jobs: [
    { key: "q", label: "搜尋工作", placeholder: "影片標題、工作 ID 或錯誤", type: "search" },
    { key: "owner", label: "使用者", placeholder: "電子郵件", type: "text" },
    { key: "status", label: "工作狀態", choices: [["", "所有狀態"], ["queued", "排隊中"], ["running", "進行中"], ["completed", "已完成"], ["failed", "失敗"], ["cancelled", "已取消"]] },
  ],
};
const AUTO_REFRESH_KEY = "vidora.admin-auto-refresh";
const AUTO_REFRESH_SECONDS = [0, 15, 30, 60, 300];
const DEFAULT_AUTO_REFRESH_SECONDS = 30;
// The interval picker persists its choice; a missing or stale value falls back to 30 秒.
function storedAutoRefreshSeconds() {
  try {
    const stored = window.localStorage.getItem(AUTO_REFRESH_KEY);
    const seconds = Number(stored);
    return stored !== null && AUTO_REFRESH_SECONDS.includes(seconds) ? seconds : DEFAULT_AUTO_REFRESH_SECONDS;
  } catch (_) { return DEFAULT_AUTO_REFRESH_SECONDS; }
}

const adminState: AdminState = {
  authorized: false, session: null, active: "overview", generation: 0, controller: null,
  pages: Object.fromEntries([...LIST_SECTIONS, "costs", "quality"].map((section) => [section, { filters: {}, limit: 25, offset: 0 }] as [string, AdminPageState])),
  editor: null, editorBusy: false, confirm: null, detailGeneration: 0,
  retentionDirty: false, retentionBusy: false, toastTimer: null, pending: new Set(), dialogOpeners: new Map(),
  updateTimer: null, updateDeadline: 0, backupTimer: null, backupRunning: false,
  gdriveTimer: null, gdriveStatus: null, gdriveProgressDialog: null,
  autoRefreshTimer: null, autoRefreshMs: storedAutoRefreshSeconds() * 1000,
};

// limitsCatalog caches the structured AI model rate-limit catalog between the
// services list and the service editor; it is re-fetched per section load so
// direct file edits show up on 重新整理.
let limitsCatalog: AdminLimitsCatalog | null = null;

function element<K extends keyof HTMLElementTagNameMap>(tag: K, className = "", text: AdminValue = null): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== null && text !== undefined) node.textContent = String(text);
  return node;
}

function button(label: AdminValue, handler: (event: MouseEvent) => void, className = "button text small") {
  const node = element("button", className, label);
  node.type = "button";
  node.addEventListener("click", handler);
  return node;
}

function number(value: AdminValue) {
  return value === null || value === undefined || value === "" || !Number.isFinite(Number(value))
    ? "—" : Number(value).toLocaleString("zh-TW");
}

function utcDate(value: AdminTimeValue) {
  return window.VidoraTime.format(value);
}

function timeLabel() { return window.VidoraTime.label(); }
function timeHeading(value: string) {
  return /時間|登入|最後使用|最後更新|最後檢查|操作完成|首次建立|下次嘗試/.test(value) ? value.replace("（UTC）", `（${timeLabel()}）`) : value;
}

window.addEventListener("vidora:timezone-beforechange", (event) => {
  if (adminState.editor || adminState.confirm || adminState.pending.size || adminState.retentionDirty || adminState.retentionBusy) {
    event.preventDefault();
    notifyAdmin("請先完成目前的編輯或操作，再切換顯示時區。");
  }
});
window.addEventListener("vidora:timezone-change", () => {
  if (adminState.authorized) { closeDetail(); loadSection(); }
});

function bytes(value: AdminValue) {
  if (value === null || value === undefined || !Number.isFinite(Number(value))) return "—";
  const amount = Math.max(0, Number(value));
  for (const [size, unit] of ([[1024 ** 4, "TB"], [1024 ** 3, "GB"], [1024 ** 2, "MB"], [1024, "KB"]] as [number, string][])) {
    if (amount >= size) return `${(amount / size).toFixed(1)} ${unit}`;
  }
  return `${number(amount)} B`;
}

function duration(value: AdminValue) {
  if (value === null || value === undefined || !Number.isFinite(Number(value))) return "—";
  return Number(value) >= 1000 ? `${(Number(value) / 1000).toFixed(2)} 秒` : `${number(value)} 毫秒`;
}

function kindLabel(value: string) {
  return ({ chat: "對話", retrieval: "字幕檢索（未呼叫模型）", transcription: "語音轉錄", process: "完整處理", translate: "翻譯", summary: "摘要", transcribe: "語音轉錄", download: "影片下載", embed_captions: "內嵌字幕", export_captions: "字幕輸出", tts: "朗讀合成", search: "網頁搜尋" } as Record<string, string>)[value] || value || "—";
}

function sourceLabel(value: string) {
  return ({ environment: "環境設定", database: "後台設定", ai: "AI 請求", job: "背景工作", http: "HTTP", "reading-tts": "朗讀 TTS", "reading-client": "朗讀前端" } as Record<string, string>)[value] || value || "—";
}

/** Issue #248: the short event code shown to users; mirrors admin.EventCode. */
function eventCode(id: string) {
  const compact = id.replace(/-/g, "");
  return compact.length >= 8 ? `EVT-${compact.slice(0, 8).toUpperCase()}` : id;
}

const PROTOCOL_CHOICES = [["auto", "自動偵測"], ["openai", "OpenAI"], ["gemini", "Gemini"], ["openai_compatible", "OpenAI 相容"]];

function protocolLabel(value: string) {
  return Object.fromEntries(PROTOCOL_CHOICES)[value || "auto"] || value;
}

const LOCAL_ENDPOINT_HOSTS = new Set(["localhost", "host.docker.internal"]);
const DNS_NAME_PATTERN = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*$/;

function localEndpointHost(host: string, normalizedHost: string) {
  if (!/^[\x00-\x7f]+$/.test(host)) return false;
  const lowerHost = host.toLowerCase();
  const ipv4 = /^(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})$/.exec(lowerHost);
  if (ipv4) return Number(ipv4[1]) === 127 && ipv4.slice(1).every((part) => Number(part) <= 255);
  if (normalizedHost === "[::1]") return true;
  const mappedIpv4 = /^\[::ffff:([0-9a-f]{1,4}):([0-9a-f]{1,4})\]$/i.exec(normalizedHost);
  if (mappedIpv4) return (parseInt(mappedIpv4[1], 16) >> 8) === 127;
  if (lowerHost.length > 253 || !DNS_NAME_PATTERN.test(lowerHost) || lowerHost.split(".").some((label) => label.length > 63)) return false;
  return LOCAL_ENDPOINT_HOSTS.has(lowerHost) || (lowerHost.length > 10 && lowerHost.endsWith(".localhost"));
}

function privateEndpointHost(normalizedHost: string) {
  let octets;
  const mappedIpv4 = /^\[::ffff:([0-9a-f]{1,4}):([0-9a-f]{1,4})\]$/i.exec(normalizedHost);
  if (mappedIpv4) {
    const high = parseInt(mappedIpv4[1], 16);
    const low = parseInt(mappedIpv4[2], 16);
    octets = [high >> 8, high & 255, low >> 8, low & 255];
  } else {
    const ipv4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(normalizedHost);
    if (!ipv4) return false;
    octets = ipv4.slice(1).map(Number);
    if (octets.some((octet) => octet > 255)) return false;
  }
  const [first, second] = octets;
  return first === 10 || (first === 172 && second >= 16 && second <= 31)
    || (first === 192 && second === 168) || (first === 100 && second >= 64 && second <= 127);
}

function validateApiEndpoint(value: string) {
  let parsed;
  try { parsed = new URL(value); } catch { throw new Error("請輸入有效的 HTTPS API 端點。"); }
  const match = /^([a-zA-Z][a-zA-Z0-9+.-]*):\/\/([^/?#]*)/.exec(value);
  if (!match) throw new Error("請輸入有效的 HTTPS API 端點。");
  const scheme = match[1].toLowerCase();
  const authority = match[2];
  const unsafeMessage = "端點不可包含帳號密碼、查詢參數或片段，請勿將金鑰放入網址。";
  if (parsed.username || parsed.password || authority.includes("@") || /[%\\\\]/.test(authority)
      || value.includes("?") || value.includes("#")) throw new Error(unsafeMessage);
  let host;
  let port = "";
  if (authority.startsWith("[")) {
    const end = authority.indexOf("]");
    if (end < 0) throw new Error("請輸入有效的 HTTPS API 端點。");
    host = authority.slice(1, end);
    const remainder = authority.slice(end + 1);
    if (remainder && !remainder.startsWith(":")) throw new Error("請輸入有效的 HTTPS API 端點。");
    port = remainder ? remainder.slice(1) : "";
  } else {
    const colon = authority.indexOf(":");
    host = colon < 0 ? authority : authority.slice(0, colon);
    port = colon < 0 ? "" : authority.slice(colon + 1);
    if (port.includes(":") || host.includes("[") || host.includes("]")) throw new Error("請輸入有效的 HTTPS API 端點。");
  }
  if (!host || (port && (!/^[0-9]+$/.test(port) || Number(port) < 1 || Number(port) > 65535))) {
    throw new Error("請輸入有效的 HTTPS API 端點。");
  }
  if (scheme !== "https" && scheme !== "http") throw new Error("端點僅支援 HTTPS。");
  if (scheme === "http" && !localEndpointHost(host, parsed.hostname.toLowerCase()) && !privateEndpointHost(parsed.hostname.toLowerCase())) {
    throw new Error("端點僅支援 HTTPS；HTTP 僅限本機端點或私有 IPv4 位址（10/8、172.16/12、192.168/16、100.64/10）。");
  }
}

function badge(text: AdminValue, tone = "muted") {
  return element("span", `badge ${tone}`, text);
}

function statusBadge(status: string) {
  const labels: Record<string, [string, string]> = {
    running: ["進行中", "teal"], success: ["成功", "ok"], error: ["失敗", "error"], blocked: ["已阻擋", "warning"],
    playing: ["播放中", "teal"], paused: ["已暫停", "muted"], ended: ["已結束", "ok"], retrieval: ["字幕檢索", "ok"],
    queued: ["排隊中", "warning"], completed: ["已完成", "ok"], failed: ["失敗", "error"], cancelled: ["已取消", "muted"],
    ok: ["正常", "ok"], warning: ["需要留意", "warning"],
  };
  return badge(...(((labels as Record<string, [string, string]>)[status] || [status || "未知", "muted"]) as [string, string]));
}

function cellLines(primary: AdminValue, secondary?: AdminValue, mono = false) {
  const node = element("div");
  node.append(element("span", mono ? "cell-mono" : "cell-primary", primary || "—"));
  if (secondary !== null && secondary !== undefined && secondary !== "") node.append(element("span", "cell-secondary", secondary));
  return node;
}

function notifyAdmin(message: string, isError = false) {
  const toast = $admin("#toast");
  toast.textContent = message;
  toast.className = isError ? "toast error" : "toast";
  toast.hidden = false;
  clearTimeout(adminState.toastTimer!);
  adminState.toastTimer = setTimeout(() => { toast.hidden = true; }, 5500);
}

function showNotice(message: string): void;
function showNotice(message: string, tone: string): void;
function showNotice(message: string) {
  $admin("#pageNotice").textContent = message;
  $admin("#pageNotice").hidden = !message;
}

function showDialog(dialog: HTMLDialogElement) {
  adminState.dialogOpeners.set(dialog, document.activeElement as HTMLElement | null);
  if (!dialog.open) dialog.showModal();
}

function closeAdminDialog(dialog: HTMLDialogElement) {
  const opener = adminState.dialogOpeners.get(dialog);
  adminState.dialogOpeners.delete(dialog);
  if (dialog.open) dialog.close();
  if (opener?.isConnected && typeof opener.focus === "function") opener.focus();
}

function settleConfirmation(accepted: boolean) {
  const resolve = adminState.confirm;
  adminState.confirm = null;
  closeAdminDialog($admin<HTMLDialogElement>("#confirmDialog"));
  if (resolve) resolve(accepted);
}

function askConfirm(title: string, message: string, label = "確認", destructive = true) {
  if (adminState.confirm) return Promise.resolve(false);
  $admin("#confirmTitle").textContent = title;
  $admin("#confirmMessage").textContent = message;
  $admin("#confirmProceedButton").textContent = label;
  $admin("#confirmProceedButton").className = destructive ? "button danger" : "button primary";
  return new Promise<boolean>((resolve) => {
    adminState.confirm = resolve;
    showDialog($admin<HTMLDialogElement>("#confirmDialog"));
    $admin("#confirmCancelButton").focus();
  });
}

function closeEditor() {
  if (adminState.editorBusy) return;
  adminState.editor = null;
  ([...$admin<HTMLFormElement>("#editorForm").elements] as AdminFormControl[]).filter((field) => field.type === "password" || field.type === "file").forEach((field) => { field.value = ""; });
  $admin("#editorFields").replaceChildren();
  $admin("#editorError").textContent = "";
  $admin("#editorError").hidden = true;
  $admin<HTMLButtonElement>("#editorSaveButton").textContent = "儲存變更";
  closeAdminDialog($admin<HTMLDialogElement>("#editorDialog"));
}

function formSnapshot(form: HTMLFormElement) {
  return JSON.stringify(([...form.elements] as AdminFormControl[]).filter((field) => field.name && !field.disabled).map((field) => [
    field.name, field.type === "checkbox" ? (field as HTMLInputElement).checked : field.type === "password" ? Boolean(field.value) : field.value,
  ]));
}

function editorDirty() {
  return Boolean(adminState.editor && formSnapshot($admin<HTMLFormElement>("#editorForm")) !== adminState.editor.baseline);
}

async function requestCloseEditor() {
  if (adminState.editorBusy) return false;
  if (editorDirty() && !await askConfirm("放棄尚未儲存的變更？", "這些變更尚未送出，離開後需要重新輸入。新輸入的金鑰也會被清除。", "放棄變更")) return false;
  closeEditor();
  return true;
}

function closeDetail() {
  adminState.detailGeneration += 1;
  closeAdminDialog($admin<HTMLDialogElement>("#detailDialog"));
  $admin("#detailContent").replaceChildren();
}

function setAuthGate(message: string, title = "需要管理員權限") {
  clearTimeout(adminState.backupTimer!);
  adminState.backupTimer = null;
  clearTimeout(adminState.gdriveTimer!);
  adminState.gdriveTimer = null;
  if (adminState.gdriveProgressDialog?.open) closeAdminDialog(adminState.gdriveProgressDialog);
  clearTimeout(adminState.updateTimer!);
  clearTimeout(adminState.autoRefreshTimer!);
  adminState.autoRefreshTimer = null;
  adminState.updateDeadline = 0;
  adminState.authorized = false;
  adminState.generation += 1;
  adminState.controller?.abort();
  adminState.retentionDirty = false;
  adminState.retentionBusy = false;
  adminState.editorBusy = false;
  settleConfirmation(false);
  closeEditor();
  closeDetail();
  closeNavigation();
  $admin("#adminShell").hidden = true;
  $admin("#pageContent").replaceChildren();
  $admin("#authGate").hidden = false;
  $admin("#authGate").setAttribute("aria-busy", "false");
  $admin("#authTitle").textContent = title;
  $admin("#authMessage").textContent = message;
  $admin("#authActions").hidden = false;
  $admin("#authActions").querySelector<HTMLAnchorElement>("a")!.focus();
}

async function api(path: string, options: AdminApiOptions = {}): Promise<AdminApiPayload> {
  const requestOptions: AdminRequestInit = { method: options.method || "GET", credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" } };
  if (options.signal) requestOptions.signal = options.signal;
  if (!["GET", "HEAD"].includes(requestOptions.method)) requestOptions.headers["Content-Type"] = options.contentType || "application/json";
  Object.assign(requestOptions.headers, options.headers || {});
  if (options.body !== undefined) {
    requestOptions.body = (options.rawBody ? options.body : JSON.stringify(options.body)) as BodyInit;
  }
  let response: Response;
  try { response = await fetch(path, requestOptions); }
  catch (error) {
    if ((error as Error).name === "AbortError") throw error;
    throw new Error("無法連線到 Vidora，請檢查網路後重試。");
  }
  let payload: AdminApiPayload | null = null;
  const isJSON = (response.headers.get("content-type") || "").includes("application/json");
  if (isJSON) {
    try { payload = await response.json(); } catch { /* The HTTP status remains authoritative. */ }
  }
  if (response.status === 401 || response.status === 403) {
    setAuthGate(response.status === 401 ? "登入已失效，請重新使用 Google 帳號登入，再進入管理員後台。" : "目前角色無權執行此操作，或部署授權已變更。請重新驗證權限；無法在前台自行提升權限。", response.status === 401 ? "請先登入" : "需要管理員權限");
  }
  if (!response.ok) {
    const message = typeof payload?.error === "string" ? payload.error : `操作失敗（HTTP ${response.status}），請重新整理後重試。`;
    const errorId = typeof payload?.error_id === "string" ? payload.error_id : "";
    const error = new Error(errorId ? `${message}（錯誤代碼：${errorId}）` : message) as AdminRequestError;
    error.status = response.status;
    error.errorId = errorId;
    throw error;
  }
  if (response.status === 204) return {} as AdminApiPayload;
  if (!payload || typeof payload !== "object" || Array.isArray(payload)) throw new Error("伺服器回傳的資料格式不正確，請重新整理後重試。");
  return payload;
}

function currentHash() {
  const name = window.location.hash.replace(/^#/, "");
  return Object.hasOwn(SECTIONS, name) && canView(name) ? name : "overview";
}

function closeNavigation() {
  $admin("#mainContent").inert = false;
  $admin("#adminSidebar").inert = window.matchMedia("(max-width: 760px)").matches;
  document.body.classList.remove("nav-open");
  $admin("#navScrim").hidden = true;
  $admin("#openNavButton").setAttribute("aria-expanded", "false");
}

async function allowDiscardRetention() {
  if (adminState.retentionBusy) return false;
  if (!adminState.retentionDirty) return true;
  const accepted = await askConfirm("放棄尚未儲存的保留政策？", "目前輸入的保留天數尚未儲存，離開或重新整理後將捨棄這些變更。", "放棄變更");
  if (accepted) adminState.retentionDirty = false;
  return accepted;
}

async function navigate(section: string, fromHistory = false) {
  if (!adminState.authorized || !Object.hasOwn(SECTIONS, section) || !canView(section)) return;
  if (section === adminState.active && !fromHistory) { closeNavigation(); return; }
  if (adminState.editor && !await requestCloseEditor() || !await allowDiscardRetention()) {
    if (fromHistory) window.history.replaceState(null, "", `#${adminState.active}`);
    return;
  }
  if (!adminState.authorized) return;
  closeDetail();
  closeNavigation();
  adminState.active = section;
  if (!fromHistory) window.history.pushState(null, "", `#${section}`);
  updateHeading();
  await loadSection();
  if (adminState.active === section && adminState.authorized) $admin("#pageTitle").focus();
}

function updateHeading() {
  const section = SECTIONS[adminState.active];
  document.title = `Vidora — ${section.title} · 管理員後台`;
  $admin("#pageTitle").textContent = section.title;
  $admin("#breadcrumbSection").textContent = section.title;
  $admin("#sectionEyebrow").textContent = section.eyebrow;
  $admin("#pageDescription").textContent = section.description;
  $admin<HTMLButtonElement>("#createButton").hidden = !section.create || !can(`${adminState.active}.write`);
  $admin<HTMLButtonElement>("#createButton").textContent = section.create || "新增";
  $admin<HTMLButtonElement>("#createButton").disabled = adminState.active === "backups" && adminState.backupRunning;
  document.querySelectorAll<HTMLElement>("[data-section]").forEach((link) => {
    if (link.dataset.section === adminState.active) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
  });
}

function loading(message = "正在載入資料…") {
  const node = element("div", "loading-state");
  const spinner = element("span", "spinner");
  spinner.setAttribute("aria-hidden", "true");
  node.append(spinner, element("p", "", message));
  return node;
}

function emptyState(title = "目前沒有符合條件的紀錄", message = "試著調整篩選條件，或稍後重新整理。") {
  const node = element("div", "empty-state");
  const symbol = element("span", "empty-symbol", "◫");
  symbol.setAttribute("aria-hidden", "true");
  node.append(symbol, element("h2", "", title), element("p", "", message));
  return node;
}

function failureState(message: string) {
  const node = element("div", "failure-state panel");
  node.append(element("h2", "", "暫時無法載入"), element("p", "", message), button("再試一次", () => loadSection(), "button secondary"));
  return node;
}

function queryFor(section: string, pagination = true) {
  const params = new URLSearchParams();
  const page = adminState.pages[section];
  for (const { key } of FILTERS[section] || []) {
    const value = String(page.filters[key] ?? "").trim();
    if (value) params.set(key, value);
  }
  // Exports stay one row per request, so the group param is only added for the list.
  if (pagination && section === "usage") params.set("group", "video");
  if (pagination) { params.set("limit", String(page.limit)); params.set("offset", String(page.offset)); }
  return params.toString();
}

function listPayload(payload: AdminApiPayload) {
  if (!Array.isArray(payload.items) || !Number.isInteger(payload.total) || payload.total < 0
    || !Number.isInteger(payload.limit) || payload.limit <= 0 || !Number.isInteger(payload.offset) || payload.offset < 0) {
    throw new Error("清單資料格式不正確，請重新整理後重試。");
  }
  return payload;
}

function scheduleBackupPoll() {
  clearTimeout(adminState.backupTimer!);
  adminState.backupTimer = null;
  if (!adminState.authorized || adminState.active !== "backups" || !adminState.backupRunning) return;
  adminState.backupTimer = setTimeout(() => {
    adminState.backupTimer = null;
    if (!adminState.authorized || adminState.active !== "backups") return;
    if (adminState.editor || adminState.pending.size || adminState.confirm || document.hidden) scheduleBackupPoll();
    else loadSection();
  }, 3000);
}

// 自動重新整理：每 N 秒重載目前區塊。手動「↻ 重新整理」按鈕不受影響，任何時候都可立即重載。
// 編輯視窗、確認對話框、進行中的操作、未送出的表單／篩選輸入與背景分頁都會讓本輪跳過，
// 不會以重新載入覆寫使用者正在輸入的內容。
const inlineFormBaselines = new WeakMap<AdminFormControl, string>();
function formFieldState(field: AdminFormControl): string {
  // Password values are never captured; only whether they carry an entry.
  const value = field instanceof HTMLInputElement && field.type === "password" ? Boolean(field.value) : field.value;
  return JSON.stringify([value, field instanceof HTMLInputElement ? field.checked : null]) ?? "";
}
// 每次成功繪製後記住表單的已提交內容；之後任何差異都代表尚未送出的輸入。
function snapshotInlineForms() {
  for (const field of $admin("#pageContent").querySelectorAll<AdminFormControl>("input, textarea, select")) {
    inlineFormBaselines.set(field, formFieldState(field));
  }
}
function inlineFormsDirty() {
  for (const field of $admin("#pageContent").querySelectorAll<AdminFormControl>("input, textarea, select")) {
    const state = formFieldState(field);
    const baseline = inlineFormBaselines.get(field);
    // A field added after the last render (lazy panels) starts clean at first sight.
    if (baseline === undefined) { inlineFormBaselines.set(field, state); continue; }
    if (baseline !== state) return true;
  }
  return false;
}

function autoRefreshBlocked() {
  if (adminState.editor || adminState.editorBusy || adminState.confirm || adminState.pending.size
    || adminState.retentionDirty || adminState.retentionBusy || document.hidden) return true;
  // A load is already in flight; the next tick after it settles will refresh.
  if ($admin("#pageContent").getAttribute("aria-busy") === "true") return true;
  // Busy updates and running backups already poll on their own and survive restarts.
  if (adminState.updateTimer || adminState.active === "backups" && adminState.backupRunning) return true;
  if (inlineFormsDirty()) return true;
  const active = document.activeElement;
  return Boolean(active && /^(INPUT|TEXTAREA|SELECT)$/.test(active.tagName) && $admin("#pageContent").contains(active));
}

function scheduleAutoRefresh() {
  clearTimeout(adminState.autoRefreshTimer!);
  adminState.autoRefreshTimer = null;
  if (!adminState.authorized || adminState.autoRefreshMs <= 0) return;
  adminState.autoRefreshTimer = setTimeout(() => {
    adminState.autoRefreshTimer = null;
    if (!adminState.authorized || adminState.autoRefreshMs <= 0) return;
    if (autoRefreshBlocked()) scheduleAutoRefresh();
    else loadSection();
  }, adminState.autoRefreshMs);
}

async function loadSection() {
  if (!adminState.authorized) return;
  clearTimeout(adminState.backupTimer!);
  adminState.backupTimer = null;
  clearTimeout(adminState.updateTimer!);
  const section = adminState.active;
  const generation = ++adminState.generation;
  adminState.controller?.abort();
  const controller = new AbortController();
  adminState.controller = controller;
  $admin<HTMLButtonElement>("#refreshButton").disabled = true;
  $admin("#pageContent").setAttribute("aria-busy", "true");
  $admin("#pageContent").replaceChildren(loading());
  $admin("#pageStatus").textContent = "正在載入資料";
  $admin("#updatedAt").textContent = "";
  showNotice("");
  try {
    const query = adminState.pages[section] ? `?${queryFor(section, LIST_SECTIONS.has(section))}` : "";
    let data: AdminApiPayload;
    let membershipSettings: AdminApiPayload | null = null;
    let limitsData: AdminLimitsCatalog | null = null;
    if (section === "roles") data = {} as AdminApiPayload;
    else if (section === "users" && adminState.session?.admin_role === "admin") {
      [data, membershipSettings] = await Promise.all([
        api(`/api/admin/${section}${query}`, { signal: controller.signal }),
        api("/api/admin/membership/settings", { signal: controller.signal }),
      ]);
    } else if (section === "services") {
      [data, limitsData] = await Promise.all([
        api(`/api/admin/${section}${query}`, { signal: controller.signal }),
        api("/api/admin/model-limits", { signal: controller.signal })
          .then((value) => value as unknown as AdminLimitsCatalog)
          .catch(() => null),
      ]);
      limitsCatalog = limitsData;
    } else if (section === "google-drive") {
      // 區塊識別碼是 google-drive，後台路由卻是 gdrive；直接把識別碼當路徑
      // 會打到不存在的 /api/admin/google-drive（後台 404「找不到後台路徑。」）。
      data = await api("/api/admin/gdrive", { signal: controller.signal });
    } else data = await api(`/api/admin/${section}${query}`, { signal: controller.signal });
    if (!adminState.authorized || generation !== adminState.generation || section !== adminState.active) return;
    let content: HTMLElement;
    if (section === "backups") {
      adminState.backupRunning = data.running === true || data.items?.some((item) => item.status === "running");
      const create = $admin<HTMLButtonElement>("#createButton");
      create.disabled = adminState.backupRunning;
      if (data.managed_by === "coolify") create.hidden = true;
    }
    if (LIST_SECTIONS.has(section)) {
      listPayload(data);
      if (data.total > 0 && data.offset >= data.total) {
        adminState.pages[section].offset = Math.floor((data.total - 1) / data.limit) * data.limit;
        return loadSection();
      }
      content = ["alerts", "backups", "pricing"].includes(section) ? renderOperationList(section, data) : renderList(section, data);
      if (section === "users" && membershipSettings) content.prepend(renderMembershipSettings(membershipSettings));
      if (section === "services" && limitsData) content.prepend(renderModelLimitsCatalog(limitsData));
    } else if (["costs", "quality", "budgets"].includes(section)) content = renderOperationReport(section, data);
    else if (section === "overview") content = renderOverview(data);
    else if (section === "roles") content = renderRoles();
    else if (section === "health") content = renderHealth(data);
    else if (section === "updates") content = renderUpdates(data);
    else if (section === "login-rate-limit") content = renderLoginRateLimit(data);
    else if (section === "api-rate-limits") content = renderApiRateLimits(data);
    else if (section === "web-search") content = renderWebSearch(data);
    else if (section === "reading-tts") content = renderReadingTTS(data);
    else if (section === "google-drive") content = renderGoogleDrive(data as unknown as AdminGDriveStatus);
    else content = renderRetention(data);
    $admin("#pageContent").replaceChildren(content);
    snapshotInlineForms();
    $admin("#updatedAt").textContent = `更新於 ${utcDate(new Date().toISOString())} ${timeLabel()}`;
    $admin("#pageStatus").textContent = `${SECTIONS[section].title}已載入${LIST_SECTIONS.has(section) ? `，共 ${section === "usage" && data.grouped_by === "video" ? `${number(data.total)} 個影片、${number(data.events)} 筆請求` : `${number(data.total)} 筆`}` : ""}`;
  } catch (error) {
    if ((error as Error).name === "AbortError" || !adminState.authorized || generation !== adminState.generation) return;
    $admin("#pageContent").replaceChildren(failureState((error as Error).message));
    $admin("#pageStatus").textContent = "載入失敗";
  } finally {
    if (generation === adminState.generation) {
      $admin("#pageContent").setAttribute("aria-busy", "false");
      $admin<HTMLButtonElement>("#refreshButton").disabled = false;
      scheduleBackupPoll();
      scheduleAutoRefresh();
    }
  }
}

function panelHeading(title: AdminValue, description: AdminValue, action?: Node | false | null) {
  const heading = element("div", "panel-heading");
  const copy = element("div");
  copy.append(element("h2", "", title));
  if (description) copy.append(element("p", "", description));
  heading.append(copy);
  if (action) heading.append(action);
  return heading;
}

// A table is a keyboard-focusable, named scroll region only while it really scrolls sideways; as cards (below)
// or when it fits, it is just a table.
function describeScroller(wrap: HTMLDivElement) {
  const scrolls = wrap.scrollWidth > wrap.clientWidth + 1;
  for (const [name, value] of [["tabindex", "0"], ["role", "region"], ["aria-label", `${wrap.dataset.caption}，可水平捲動`]]) {
    if (scrolls) wrap.setAttribute(name, value);
    else wrap.removeAttribute(name);
  }
}
const scrollWatcher = new ResizeObserver((entries) => entries.forEach(({ target }) => describeScroller(target.closest<HTMLDivElement>(".table-scroll")!)));

// Below 900px of table width admin.css reflows the rows into cards. That changes their display type, so the
// table roles are explicit, and each cell carries its column title (data-label) for the card layout.
function table(headers: string[], rows: AdminCell[][], caption: string) {
  headers = headers.map(timeHeading);
  const wrap = element("div", "table-scroll");
  wrap.dataset.caption = caption;
  const node = element("table", "data-table");
  node.setAttribute("role", "table");
  node.dataset.layout = headers.length > 2 ? "list" : "pairs";
  node.append(element("caption", "sr-only", caption));
  const head = element("thead");
  head.setAttribute("role", "rowgroup");
  const headRow = element("tr");
  headRow.setAttribute("role", "row");
  headers.forEach((title) => {
    const th = element("th", "", title);
    th.scope = "col";
    th.setAttribute("role", "columnheader");
    headRow.append(th);
  });
  head.append(headRow);
  const body = element("tbody");
  body.setAttribute("role", "rowgroup");
  rows.forEach((cells: AdminCell[]) => {
    const tr = element("tr");
    tr.setAttribute("role", "row");
    cells.forEach((value: AdminCell, index: number) => {
      const td = element("td");
      td.setAttribute("role", "cell");
      td.dataset.label = headers[index] || "";
      if (value && typeof value === "object") {
        td.append(value);
        // The cell that holds a row's buttons gets a full-width strip of its own in the card layout.
        if (value.matches?.(".row-actions, button, a.button")) td.classList.add("cell-actions");
      } else td.textContent = value === null || value === undefined || value === "" ? "—" : String(value);
      tr.append(td);
    });
    body.append(tr);
  });
  node.append(head, body);
  wrap.append(node);
  scrollWatcher.observe(wrap);
  scrollWatcher.observe(node);
  return wrap;
}

function sectionLink(section: string, label: string, className = "button text small") {
  const link = element("a", className, label);
  link.href = `#${section}`;
  link.addEventListener("click", (event) => { event.preventDefault(); navigate(section); });
  return link;
}

function renderOverview(data: AdminOverviewData) {
  if (!data.stats || !Array.isArray(data.trend) || !Array.isArray(data.services)) throw new Error("總覽資料格式不正確。");
  const root = element("div");
  const stats = data.stats;
  const metrics = element("div", "metrics-grid");
  const period = `${number(data.period_days)} 天`;
  [
    ["AI 請求", number(stats.requests), `近 ${period} · 包含所有請求狀態`, ""],
    ["服務錯誤", number(stats.errors), `近 ${period} · 待追蹤與已處理`, "warning"],
    ["AI 請求成功率", stats.success_rate === null || stats.success_rate === undefined ? "—" : `${number(stats.success_rate)}%`, `近 ${period} · 伺服器彙總`, ""],
    ["進行中的工作", number(stats.active_jobs), "跨使用者 · 排隊與執行中", ""],
  ].forEach(([label, value, caption, tone]) => {
    const card = element("div", `metric ${tone}`);
    const labelNode = element("p", "metric-label");
    labelNode.append(element("span", "metric-dot"), document.createTextNode(label));
    card.append(labelNode, element("strong", "metric-value", value), element("p", "metric-caption", caption));
    metrics.append(card);
  });
  root.append(metrics);
  const grid = element("div", "overview-grid");
  const trend = element("section", "panel");
  trend.append(panelHeading("AI 請求趨勢", `近 ${period} · 每日請求與錯誤數`), renderTrend(data.trend));
  const resources = element("section", "panel");
  resources.append(panelHeading("工作區資源", "真實用量，不推估 API 費用"));
  const meta = element("div", "overview-meta");
  const dl = element("dl");
  [["使用者總數", stats.users], ["啟用中的使用者", stats.enabled_users], ["輸入 Token", stats.input_tokens], ["輸出 Token", stats.output_tokens]].forEach(([label, value]) => {
    const row = element("div");
    row.append(element("dt", "", label), element("dd", "", number(value)));
    dl.append(row);
  });
  meta.append(dl, element("p", "inline-note", "Token 僅計入供應商有回報的數據；未提供以「—」表示。不換算或推估實際帳單金額。"));
  const links = element("div", "quick-links");
  links.append(sectionLink("usage", "查看使用紀錄 →"), sectionLink("errors", "檢查錯誤 →"));
  meta.append(links);
  resources.append(meta);
  grid.append(trend, resources);
  root.append(grid);
  const services = element("section", "panel");
  services.append(panelHeading("AI 服務配置", "有效的預設服務決定目前可使用的能力", sectionLink("services", "管理服務 →")));
  if (!data.services.length) services.append(emptyState("尚未設定 AI 服務", "請前往 AI 服務管理新增服務，或檢查部署環境設定。"));
  else services.append(table(["服務", "類型 / 模型", "設定來源", "目前狀態"], data.services.map((service: AdminServiceRow) => [
    cellLines(service.name, service.base_url), cellLines(kindLabel(service.kind), `${service.model} · ${protocolLabel(service.protocol)}`), sourceLabel(service.source), serviceState(service),
  ]), "AI 服務配置"));
  root.append(services);
  return root;
}

function renderTrend(items: AdminTrendPoint[]) {
  if (!items.length) return emptyState("尚無每日用量數據", "開始使用 AI 服務後，實際的請求趨勢將顯示於此。 ");
  const wrap = element("div", "chart-wrap");
  const legend = element("div", "chart-legend");
  for (const [label, tone] of [["請求", ""], ["錯誤", "error"]]) {
    const labelNode = element("span");
    labelNode.append(element("i", `legend-dot ${tone}`), document.createTextNode(label));
    legend.append(labelNode);
  }
  const maximum = Math.max(1, ...items.flatMap((item) => [Number(item.requests) || 0, Number(item.errors) || 0]));
  const chart = element("div", "trend-chart");
  chart.setAttribute("aria-hidden", "true");
  items.forEach((item) => {
    const column = element("div", "trend-column");
    column.title = `${item.day} UTC：${number(item.requests)} 次請求、${number(item.errors)} 個錯誤`;
    for (const [key, tone] of [["requests", ""], ["errors", "error"]] as [keyof AdminTrendPoint, string][]) {
      const bar = element("span", `trend-bar ${tone}`);
      bar.style.height = `${Math.max(0, Math.min(100, Number(item[key]) / maximum * 100))}%`;
      column.append(bar);
    }
    chart.append(column);
  });
  const axis = element("div", "chart-axis");
  const dates = [items[0].day, items[Math.floor((items.length - 1) / 2)].day, items[items.length - 1].day];
  dates.forEach((day) => axis.append(element("span", "", `${day} UTC`)));
  const details = element("details", "chart-data");
  details.append(element("summary", "", "查看每日數據表"), table(["日期（UTC）", "請求數", "錯誤數"], items.map((item) => [item.day, number(item.requests), number(item.errors)]), "每日 AI 請求與錯誤"));
  wrap.append(legend, chart, axis, element("p", "chart-summary", `每日最高 ${number(Math.max(...items.map((item) => Number(item.requests) || 0)))} 次請求；完整數值可展開下方表格。`), details);
  return wrap;
}

function serviceState(service: AdminServiceRow) {
  const wrap = element("div", "badge-stack");
  if (service.effective) wrap.append(badge("目前生效", "ok"));
  else if (!service.enabled) wrap.append(badge("已停用"));
  else if (!service.key_available) wrap.append(badge("金鑰不可用", "warning"));
  else wrap.append(badge("待命"));
  if (service.is_default) wrap.append(badge("預設", "teal"));
  wrap.append(element("span", "cell-secondary", serviceCallLimits(service)));
  return wrap;
}

// serviceCallLimits summarises one service's retry and pacing knobs beside
// today's dispatch count; the RPD figure is advisory and never refuses calls.
// Pacing figures are the effective ones: the bound 付費等級's catalog values
// wherever the catalog publishes them, the service's own columns otherwise.
function serviceCallLimits(service: AdminServiceRow) {
  const parts: string[] = [];
  const rpm = service.rpm_effective ?? service.rpm ?? 0;
  const tpm = service.tpm_effective ?? service.tpm ?? 0;
  const rpd = service.rpd_effective ?? service.rpd ?? 0;
  if (service.read_only || service.retry_count === undefined) parts.push("內建重試 · 不限速");
  else {
    parts.push(`重試 ${number(service.retry_count)} 次／${number(service.retry_wait_seconds ?? 0)} 秒`);
    const pacing: string[] = [];
    if (rpm) pacing.push(`RPM ${number(rpm)}`);
    if (tpm) pacing.push(`TPM ${number(tpm)}`);
    if (rpd) pacing.push(`RPD ${number(rpd)}`);
    parts.push(pacing.length ? pacing.join(" · ") : "不限速");
    if (service.limits_tier) {
      const label = limitsTierLabel(service.limits_tier);
      parts.push(service.limits_source === "catalog"
        ? `付費等級 ${label}`
        : `付費等級 ${label}（目錄無符合值，暫用自訂）`);
    }
  }
  if (service.backup_id) parts.push(service.backup_name ? `備援 ${service.backup_name}` : "備援（已刪除）");
  let today = `今日 ${number(service.today_requests ?? 0)} 次`;
  if (rpd && (service.today_requests ?? 0) >= rpd) today += "（已達 RPD 額度，僅提醒）";
  parts.push(today);
  return parts.join(" · ");
}

function renderFilters(section: string) {
  if (!FILTERS[section].length) return null;
  const form = element("form", "filter-bar");
  form.setAttribute("aria-label", `${SECTIONS[section].title}篩選`);
  const controls: Record<string, AdminFormControl> = {};
  FILTERS[section].forEach((spec: AdminFilterSpec) => {
    const field = element("label", `filter-field${spec.type === "search" ? " search" : ""}`, spec.label);
    const input = spec.choices ? element("select") : element("input");
    input.name = spec.key;
    if (spec.choices) spec.choices.forEach(([value, label]) => {
      const option = element("option", "", label);
      option.value = value;
      input.append(option);
    });
    else { (input as HTMLInputElement).type = spec.type!; (input as HTMLInputElement).maxLength = 200; (input as HTMLInputElement).placeholder = spec.placeholder || ""; }
    input.value = adminState.pages[section].filters[spec.key] || "";
    controls[spec.key] = input;
    field.append(input);
    form.append(field);
  });
  const error = element("p", "filter-validation");
  error.setAttribute("role", "alert");
  error.hidden = true;
  const actions = element("div", "filter-actions");
  const apply = element("button", "button secondary", "套用篩選");
  apply.type = "submit";
  actions.append(apply, button("重設", () => {
    adminState.pages[section].filters = {};
    adminState.pages[section].offset = 0;
    loadSection();
  }, "button text"));
  form.append(actions, error);
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const values = Object.fromEntries(Object.entries(controls).map(([key, input]) => [key, input.value.trim()] as [string, string]));
    if (values.start && values.end && values.start >= values.end) {
      error.textContent = "品質分析起日須早於不含當日的結束日期，最多 93 天。";
      error.hidden = false;
      controls.start.focus();
      return;
    }
    if (values.from && values.to && values.from > values.to) {
      error.textContent = "起始日期不能晚於結束日期。日期範圍以 UTC 計算，包含起訖兩日。";
      error.hidden = false;
      controls.from.focus();
      return;
    }
    adminState.pages[section].filters = values;
    adminState.pages[section].offset = 0;
    loadSection();
  });
  return form;
}

function renderList(section: string, data: AdminListData) {
  const root = element("div");
  const notes: Record<string, string> = {
    activity: "僅完整管理員可查看，保存最近 90 天並自動清理。觀看詳情含開始、暫停、跳轉、結束與播放回報；以實播時間累計，不計暫停或拖曳。AskAI 詳情包含提問全文與處理結果，清除個人對話不會刪除此紀錄。成功產生的 AI 回答最多保存 20,000 字，不保存原始瀏覽器識別資訊。使用者為實際操作者；匿名／未知無法可靠跨工作階段辨識。依最後更新排序；日期篩選依紀錄開始時間，含起訖兩日（UTC）。升級前未收集的事件與提問無法還原。",
    users: "管理角色由部署環境授權，無法在此授予或移除；營運僅可編輯一般使用者，唯讀角色顯示遮蔽紀錄。額度按 UTC 月份計算；留白代表不限次數，0 代表禁止新 AI 請求。",
    services: "環境服務唯讀，可建立自訂設定覆寫。同類型只允許一個預設服務；已有後台設定卻沒有啟用中的預設服務時，該能力會停用，不會自動改回環境服務。每個服務可設定失敗重試次數、錯誤等待秒數與 RPM／TPM／RPD 呼叫限制：超過 RPM／TPM 的請求會排隊依序送出，RPD 僅提醒不攔截。每個服務可指定同類型的備援服務：主服務無法使用（連線失敗、逾時、金鑰被拒、404、408、429 或 5xx）且自身重試用盡時，自動改用備援服務；內容過長等請求錯誤不會切換，備援亦可再指定備援、依序嘗試。每次實際執行的呼叫以執行服務記入 AI 使用紀錄。連線測試會讀取 models，並為對話服務送出 SAY HI 測試推論以顯示回覆；推論會計入 AI 使用紀錄與配額，但不保存提示詞或回覆。轉錄服務請使用測試轉錄驗證實際推論，音訊與逐字稿不會保存。",
    keys: "新增金鑰需要部署設定 VIDORA_KEY_ENCRYPTION_KEY，後端以 AES-GCM 加密儲存。環境金鑰只能檢視狀態；使用中的金鑰無法刪除，請先解除服務綁定。",
    usage: "僅儲存請求中繼資料，不包含提示詞、模型回答、圖片或音訊。依影片 ID 分組列出；展開影片會載入其 AI 事件，事件可再展開查看完整詳情。Token 未回報時顯示「—」，不推估實際帳單費用。日期為含起訖兩日的 UTC 日期。",
    errors: "顯示經遮蔽的錯誤摘要，不提供原始追蹤堆疊。標記已處理只更新追蹤狀態，不會重新執行原工作。日期範圍包含起訖兩日（UTC）。",
    audit: "此清單唯讀；管理員操作與 CSV 匯出會留下紀錄。日期範圍包含起訖兩日（UTC）。",
    jobs: "這是跨使用者的工作清單，僅提供工作與影片中繼資料，不顯示私人逐字稿。轉錄失敗會依下方管理設定等待後重試，已完成片段會保存供續跑；取消與人工重試仍可能再次使用工作擁有者的 AI 請求額度。",
  };
  root.append(element("p", "inline-note", notes[section]));
  const panel = element("section", "panel");
  const filters = renderFilters(section);
  if (filters) panel.append(filters);
  const toolbar = element("div", "list-toolbar");
  const first = data.total ? data.offset + 1 : 0;
  const last = data.offset + data.items.length;
  const grouped = section === "usage" && data.grouped_by === "video";
  const summaryText = grouped
    ? `共 ${number(data.total)} 個影片 · ${number(data.events)} 筆請求${data.total ? ` · 顯示 ${number(first)}–${number(last)} 個影片` : ""}`
    : `共 ${number(data.total)} 筆${data.total ? ` · 顯示 ${number(first)}–${number(last)} 筆` : ""}`;
  toolbar.append(element("p", "list-summary", summaryText));
  if (section === "jobs" && can("settings.write")) {
    toolbar.append(opsSettingsButton("轉錄重試設定", openTranscriptionRetrySettings));
  }
  if (SECTIONS[section].export && can("exports.read")) {
    const link = element("a", "button secondary small", "↓ 匯出 CSV");
    const query = queryFor(section, false);
    link.href = `/api/admin/export/${section}${query ? `?${query}` : ""}`;
    link.setAttribute("download", "");
    toolbar.append(link);
  }
  panel.append(toolbar);
  if (SECTIONS[section].export && can("exports.read")) panel.append(element("p", "export-note", "匯出已套用的篩選條件，最多 10,000 筆。日期與時間使用 UTC；檔案可能包含個人資料，請妥善保管。"));
  if (!data.items.length) panel.append(emptyState(section === "keys" ? "尚無可管理的金鑰" : "目前沒有符合條件的紀錄", section === "users" ? "使用「新增使用者」授權帳號，或調整搜尋關鍵字。" : "試著調整篩選條件，或稍後重新整理。"));
  else if (grouped) panel.append(renderUsageGroups(data));
  else {
    const { headers, rows } = listRows(section, data.items);
    panel.append(table(headers, rows, SECTIONS[section].title));
  }
  panel.append(renderPagination(section, data));
  root.append(panel);
  return root;
}

function renderPagination(section: string, data: AdminListData) {
  const node = element("div", "pagination");
  const sizeLabel = element("label", "page-size", "每頁");
  const size = element("select");
  size.setAttribute("aria-label", `${SECTIONS[section].title}每頁筆數`);
  [25, 50, 100].forEach((value) => {
    const option = element("option", "", `${value} 筆`);
    option.value = String(value);
    size.append(option);
  });
  size.value = String(adminState.pages[section].limit);
  size.addEventListener("change", () => {
    adminState.pages[section].limit = Number(size.value);
    adminState.pages[section].offset = 0;
    loadSection();
  });
  sizeLabel.append(size);
  const controls = element("div", "pagination-buttons");
  const previous = button("← 上一頁", () => {
    adminState.pages[section].offset = Math.max(0, data.offset - data.limit);
    loadSection();
  }, "button secondary small");
  previous.disabled = data.offset === 0;
  const next = button("下一頁 →", () => {
    adminState.pages[section].offset = data.offset + data.limit;
    loadSection();
  }, "button secondary small");
  next.disabled = data.offset + data.items.length >= data.total;
  controls.append(previous, element("span", "", `${Math.floor(data.offset / data.limit) + 1} / ${Math.max(1, Math.ceil(data.total / data.limit))} 頁`), next);
  node.append(sizeLabel, controls);
  return node;
}

function actionGroup(...actions: (Node | false | null | undefined)[]) {
  const node = element("div", "row-actions");
  node.append(...(actions.filter(Boolean) as Node[]));
  return node;
}

function quotaCell(user: AdminUserRow) {
  const node = element("div");
  const unlimited = user.monthly_limit === null || user.monthly_limit === undefined;
  node.append(element("span", "quota-label", `${number(user.month_used)} / ${unlimited ? "不限" : number(user.monthly_limit)}`));
  if (!unlimited && Number.isFinite(Number(user.month_used))) {
    const track = element("div", "quota-track");
    const exceeded = Number(user.month_used) >= Number(user.monthly_limit);
    const fill = element("div", `quota-fill${exceeded ? " exceeded" : ""}`);
    const percentage = Number(user.monthly_limit) === 0 ? 100 : Math.min(100, Number(user.month_used) / Number(user.monthly_limit) * 100);
    fill.style.width = `${Math.max(0, percentage)}%`;
    track.setAttribute("aria-hidden", "true");
    track.append(fill);
    node.append(track);
  }
  node.append(element("span", "cell-secondary", "UTC 本月 · 請求次數"));
  return node;
}

function activityType(type: string) {
  return ({ watch: "觀看紀錄", login: "登入紀錄", ai: "AI 使用紀錄", web: "網頁操作", api: "AI 工具操作" } as Record<string, string>)[type] || "未知活動";
}

function activityOwner(row: AdminActivityRow) {
  return row.viewer_type === "anonymous" ? "匿名訪客" : row.viewer_type === "unknown" ? "未知使用者" : row.owner || "未知使用者";
}

function activitySeconds(value: number) {
  if (!Number.isFinite(value)) return "—";
  const seconds = Math.max(0, Math.floor(value));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}

function activityFields(row: AdminActivityRow) {
  const fields: AdminDetailField[] = [["紀錄 ID", row.id], ["活動類型", activityType(row.type)], ["使用者", activityOwner(row)],
    ["時間（UTC）", utcDate(row.created_at)], ["最後更新（UTC）", utcDate(row.updated_at)],
    ["影片名稱", row.video_title], ["影片 ID", row.video_id], ["分享 ID", row.share_id]];
  if (row.type === "watch") fields.push(["播放狀態", ({ playing: "播放中", paused: "已暫停", ended: "已結束" } as Record<string, string>)[row.status] || row.status],
    ["累計觀看時間", activitySeconds(row.watch_seconds)], ["播放位置", `${activitySeconds(row.position)} / ${activitySeconds(row.duration)}`],
    ["播放位置百分比", row.progress == null ? "—" : `${number(row.progress)}%`], ["播放工作階段", row.session_id],
    ["已接收事件數", number(row.event_count)], ["回報狀態", watchReporting(row)]);
  else if (row.type === "login") {
    const signals = loginSignals(row);
    const mismatch = loginMismatchReasons(row);
    // Client Hints 是 structured header 的引號字串（`"arm"`；型號未回報時是
    // `""`）。v1.57.4 前的舊紀錄存的就是未清洗值，顯示前一律去引號再判空。
    const model = signalText(signals.model);
    const platform = [signalText(signals.platform), signalText(signals.platform_version)].filter(Boolean).join(" ");
    const arch = signalText(signals.arch);
    const bitness = signalText(signals.bitness);
    fields.push(["登入結果", row.status === "success" ? "成功" : "失敗"], ["IP 位址", row.ip_address],
      ["裝置", row.device_type], ["瀏覽器", [row.device?.browser, row.device?.version].filter(Boolean).join(" ")],
      ["作業系統", row.device?.os],
      ["硬體指紋（HMAC 雜湊）", row.device_fp || "（升級前的舊紀錄未擷取）", true],
      ["硬體型號", model || "瀏覽器未回報"],
      ["平台 / 版本", platform || "—"],
      ["架構 / 記憶體", [[arch, bitness ? `${bitness}-bit` : ""].filter(Boolean).join(" "),
        signals.device_memory ? `${signals.device_memory} GB` : ""].filter(Boolean).join(" · ") || "—"],
      ["TLS 連線指紋", signals.tls
        ? `${signals.tls}${signals.tls_terminated_here ? "（TLS 在本程序終止，伺服器實測）" : ""}`
        : "反向代理終止 TLS，未採集；其餘訊號仍經伺服器加簽"],
      ["JA4 指紋", signals.ja4 || "未採集（僅在 Cloudflare Enterprise Bot Management 轉送 cf-ja4 時有值）"],
      ["訊號一致性", mismatch.length ? `⚠ 訊號矛盾，疑似偽造：${mismatch.join("、")}` : "一致", true],
      ["風險等級", row.risk], ["失敗原因", row.reason, true]);
  }
  else if (row.type === "web" || row.type === "api") {
    fields.push(["結果", row.status === "failed" ? "失敗" : "成功"], ["動作", row.action], ["HTTP 方法", row.method],
      ["對象", row.target], ["HTTP 狀態碼", row.status_code == null ? "—" : String(row.status_code)],
      ["來源", row.source], ["IP 位址", row.ip_address]);
    if (row.type === "api") fields.push(["金鑰 ID", row.token_id], ["AI 工具（OAuth 用戶端）", row.client_id]);
  }
  else fields.push(["請求狀態", ({ success: "成功", error: "失敗", blocked: "已阻擋", running: "進行中", retrieval: "字幕檢索", cancelled: "已取消" } as Record<string, string>)[row.status] || row.status],
    ["操作", row.operation], ["服務", row.service_name], ["服務類型", kindLabel(row.kind)], ["模型", row.model],
    ["耗時", duration(row.duration_ms)], ["輸入 Token", number(row.input_tokens)], ["輸出 Token", number(row.output_tokens)], ["總 Token", number(row.total_tokens)],
    ["提問時影片位置", row.snapshot_time_ms == null ? "—" : activitySeconds(row.snapshot_time_ms / 1000)],
    ["提問全文", row.question ?? "未收集（舊紀錄或非 AskAI 操作）", true]);
  return fields;
}

function watchReporting(row: AdminActivityRow) {
  return row.status === "playing" && Date.now() - Date.parse(row.updated_at) > 60000
    ? "回報中斷（最後回報為播放中，不代表仍在觀看）" : "以最後收到的事件為準";
}

const MISMATCH_LABELS: Record<string, string> = {
  mobile_hint_vs_ua: "宣稱行動裝置但 UA 是桌面系統",
  desktop_hint_vs_ua: "宣稱桌面但 UA 是 iPhone",
  model_vs_platform: "硬體型號與宣稱平台矛盾",
};

function loginSignals(row: AdminActivityRow): AdminLoginSignals {
  if (!row.device_signals) return {};
  if (typeof row.device_signals === "string") {
    try { return JSON.parse(row.device_signals) as AdminLoginSignals; } catch { return {}; }
  }
  return row.device_signals;
}

// signalText 去掉 Client Hint 的 structured header 引號（`"arm"`；型號未回報
// 時是 `""`）；舊紀錄存的是未清洗值，顯示前一律先去引號再判空。
function signalText(value: string | undefined): string {
  return (value || "").trim().replace(/^"(.*)"$/, "$1").trim();
}

function loginMismatchReasons(row: AdminActivityRow): string[] {
  const reasons = loginSignals(row).mismatch || [];
  return reasons.map((reason) => MISMATCH_LABELS[reason] || reason);
}

async function userActivity(owner: string) {
  if (!canView("activity")) return;
  adminState.pages.activity.filters = { owner };
  adminState.pages.activity.offset = 0;
  if (adminState.active === "activity") await loadSection();
  else await navigate("activity");
}

function showActivity(row: AdminActivityRow) {
  showRecord(activityType(row.type), activityFields(row));
  if (row.type !== "watch") return;
  const generation = adminState.detailGeneration;
  const root = element("section");
  $admin("#detailContent").append(root);
  let request = 0;
  async function load(offset = 0) {
    const current = ++request;
    root.replaceChildren(element("p", "inline-note", "正在載入觀看事件…"));
    try {
      const data = await api(`/api/admin/activity/watch/${encodeURIComponent(row.id)}/events?limit=100&offset=${offset}`);
      if (generation !== adminState.detailGeneration || current !== request || !adminState.authorized) return;
      const labels: Record<string, string> = { start: "開始／恢復播放", heartbeat: "播放回報", pause: "暫停／緩衝", seek: "跳轉", ended: "結束／離開", snapshot: "歷史摘要" };
      root.replaceChildren(element("h3", "", "觀看事件時間軸"), element("p", "inline-note",
        `${data.history_complete ? "" : "此紀錄包含升級前摘要，無法還原先前逐次事件。"}僅列出實際接收的事件；瀏覽器強制關閉或離線離頁可能無法回報，不會推測補齊。時間為事件發生時間，接收時間可辨識延遲補送。`));
      root.append(table(["事件時間（UTC）", "接收時間（UTC）", "事件", "播放位置", "累計實播"], data.items.map((event: AdminActivityEvent) => [
        utcDate(event.created_at), utcDate(event.received_at), `${event.sequence == null ? "" : `#${event.sequence + 1} `}${labels[event.event] || event.event}`,
        `${activitySeconds(event.position)} / ${activitySeconds(event.duration)}`, activitySeconds(event.watch_seconds),
      ]), "觀看事件"));
      const previous = button("← 上一頁", () => load(Math.max(0, offset - data.limit)), "button secondary small");
      const next = button("下一頁 →", () => load(offset + data.limit), "button secondary small");
      previous.disabled = offset === 0;
      next.disabled = offset + data.items.length >= data.total;
      root.append(actionGroup(previous, element("span", "", `共 ${number(data.total)} 筆 · 第 ${Math.floor(offset / data.limit) + 1} 頁`), next));
    } catch (error) {
      if (generation === adminState.detailGeneration && current === request && adminState.authorized) root.replaceChildren(
        element("p", "inline-note", (error as Error).message), button("重新載入", () => load(offset)));
    }
  }
  load();
}

function activityRow(row: AdminActivityRow) {
  const activity = cellLines(row.type === "watch" ? "播放影片" : row.type === "login"
    ? `${row.device_type || "登入"} · ${row.device?.browser || "未知瀏覽器"} · ${row.ip_address || "—"}`
    : row.type === "web" || row.type === "api" ? row.action || `${row.method || ""} ${row.target || ""}`.trim() || "—"
    : row.operation || kindLabel(row.kind), row.video_title || row.video_id);
  const result = element("div", "badge-stack");
  result.append(statusBadge(row.status));
  if (row.type === "watch") result.append(element("span", "cell-secondary", `觀看 ${activitySeconds(row.watch_seconds)} · 位置 ${activitySeconds(row.position)} / ${activitySeconds(row.duration)}`));
  else if (row.type === "ai") result.append(element("span", "cell-secondary", row.kind === "retrieval" ? "未呼叫模型 · 不計 AI 用量" : `${row.model || "—"} · ${duration(row.duration_ms)}`));
  else if (row.type === "web" || row.type === "api") result.append(element("span", "cell-secondary", `HTTP ${row.status_code ?? "—"} · ${row.source || "—"}`));
  else if (row.reason) result.append(element("span", "cell-secondary", row.reason));
  if (row.type === "watch" && watchReporting(row).startsWith("回報中斷")) result.append(badge("回報中斷", "muted"));
  if (row.type === "login" && loginMismatchReasons(row).length) result.append(badge("裝置訊號矛盾", "warning"));
  if (row.type === "ai" && row.question) activity.append(element("span", "cell-secondary cell-summary", row.question.slice(0, 120) + (row.question.length > 120 ? "…" : "")));
  return [utcDate(row.updated_at), cellLines(activityOwner(row), activityType(row.type)), activity, result,
    actionGroup(button("詳情", () => showActivity(row)), row.viewer_type === "account" && button("使用者紀錄", () => userActivity(row.owner)))];
}

function listRows(section: string, items: AdminListItem[]) {
  if (section === "activity") return { headers: ["最後更新（UTC）", "使用者 / 類型", "活動 / 影片", "結果 / 進度", "操作"], rows: items.map(activityRow) };
  if (section === "users") return {
    headers: ["使用者", "存取權限", "每月 AI 額度", "影片", "最近登入（UTC）", "操作"],
    rows: items.map((user: AdminUserRow) => {
      const identity = cellLines(user.display_name || user.email, user.email);
      identity.append(element("span", "cell-secondary", sourceLabel(user.source)));
      const access = element("div", "badge-stack");
      access.append(badge(user.enabled ? "已啟用" : "已停用", user.enabled ? "ok" : "muted"));
      if (user.admin_role || user.is_admin) access.append(badge(ROLE_LABELS[user.admin_role] || "完整管理員", "teal"));
      access.append(badge(({ admin: "產品管理員", user: "使用者", guest: "訪客" } as Record<string, string>)[user.membership_role] || "使用者", "muted"));
      const quota = quotaCell(user);
      return [identity, access, quota, number(user.video_count), utcDate(user.last_login_at), canManageUser(user) ? actionGroup(
        button("編輯", () => openUserEditor(user)),
        canView("activity") && button("活動紀錄", () => userActivity(user.email)),
        adminState.session?.admin_role === "admin" && button("管理分享", () => openUserShares(user)),
        button("撤銷登入", (event) => runAction(event.currentTarget as HTMLButtonElement, {
          title: "撤銷此使用者的所有登入？", message: `${user.email} 的所有裝置將需要重新登入。此操作不會刪除帳號、影片或檔案。${user.email === adminState.session?.email ? "\n這也包含你目前的管理員工作階段。" : ""}`,
          path: `/api/admin/users/${encodeURIComponent(user.email)}/revoke-sessions`, success: "已撤銷此帳號的所有登入。",
          after: user.email === adminState.session?.email ? () => setAuthGate("你已撤銷目前帳號的所有登入，請重新登入。") : null,
        }), "button text small subtle-danger"),
      ) : element("span", "cell-secondary", "唯讀")];
    }),
  };
  if (section === "services") return {
    headers: ["服務 / 端點", "類型 / 模型", "金鑰綁定", "目前狀態", "來源", "操作"],
    rows: items.map((service: AdminServiceRow) => [
      cellLines(service.name, service.base_url), cellLines(kindLabel(service.kind), `${service.model} · ${protocolLabel(service.protocol)}`),
      cellLines(service.key_id || "未綁定", service.key_available ? "金鑰可用" : "金鑰未設定或已停用", true),
      serviceState(service), badge(service.read_only ? "環境 · 唯讀" : sourceLabel(service.source), service.read_only ? "muted" : "teal"),
      can("services.write") ? actionGroup(
        button(service.read_only ? "建立自訂設定" : "編輯", () => openServiceEditor(service, Boolean(service.read_only))),
        button("測試連線", (event) => testService(service, event.currentTarget as HTMLButtonElement)),
        service.kind === "transcription" && button("測試轉錄", (event) => chooseTranscriptionSample(service, event.currentTarget as HTMLButtonElement)),
        !service.read_only && button("刪除", (event) => runAction(event.currentTarget as HTMLButtonElement, {
          title: "刪除這個 AI 服務？", message: `將移除「${service.name}」的後台設定，保留既有紀錄及金鑰。若同類型已無後台服務，可恢復使用環境服務；否則須確認仍有啟用中的預設服務。`,
          path: `/api/admin/services/${encodeURIComponent(service.id)}`, method: "DELETE", success: "已刪除 AI 服務，請確認預設服務狀態。",
        }), "button text small subtle-danger"),
      ) : element("span", "cell-secondary", "唯讀"),
    ]),
  };
  if (section === "keys") return {
    headers: ["金鑰名稱", "遮罩 / 指紋", "狀態", "服務綁定", "最後使用（UTC）", "操作"],
    rows: items.map((key: AdminKeyRow) => [
      cellLines(key.name, key.read_only ? "環境設定 · 唯讀" : "AES-GCM 加密儲存"), cellLines(key.masked || "僅顯示狀態", key.fingerprint ? `指紋 ${key.fingerprint}` : "未提供指紋", true),
      badge(key.enabled ? "已啟用" : "已停用 / 未設定", key.enabled ? "ok" : "muted"), number(key.service_count), utcDate(key.last_used_at),
      key.read_only ? element("span", "cell-secondary", "請於部署環境變更") : actionGroup(
        button("編輯 / 輪替", () => openKeyEditor(key)),
        button("刪除", (event) => runAction(event.currentTarget as HTMLButtonElement, {
          title: "永久刪除這把 AI 金鑰？", message: `將刪除「${key.name}」的加密金鑰。刪除後無法還原；使用中的金鑰須先解除服務綁定。`,
          path: `/api/admin/keys/${encodeURIComponent(key.id)}`, method: "DELETE", success: "已刪除 AI 金鑰。",
        }), "button text small subtle-danger"),
      ),
    ]),
  };
  if (section === "usage") return {
    headers: ["使用者 / 時間（UTC）", "服務 / 模型", "操作", "結果", "Token（輸入 / 輸出）", "耗時", "詳情"],
    rows: items.map((row: AdminUsageRow) => [
      cellLines(row.owner, utcDate(row.created_at)), cellLines(row.service_name || row.service_id || "未指定服務", `${kindLabel(row.kind)} · ${row.model || "未提供模型"}`),
      row.operation, statusBadge(row.status), `${number(row.input_tokens)} / ${number(row.output_tokens)}`, duration(row.duration_ms),
      button("檢視", () => showRecord("AI 請求詳情", usageFields(row))),
    ]),
  };
  if (section === "errors") return {
    headers: ["錯誤摘要", "來源 / 操作", "使用者", "處理狀態", "發生時間（UTC）", "操作"],
    rows: items.map((row: AdminErrorRow) => [
      element("span", "cell-summary", row.message || "未提供摘要"), cellLines(sourceLabel(row.source), row.operation), row.owner || "—", badge(row.resolved ? "已處理" : "待處理", row.resolved ? "ok" : "warning"), utcDate(row.created_at),
      actionGroup(button("詳情", () => showRecord("服務錯誤詳情", errorFields(row))), can("errors.write") && button(row.resolved ? "重新開啟" : "標記已處理", (event) => runAction(event.currentTarget as HTMLButtonElement, {
        path: `/api/admin/errors/${encodeURIComponent(row.id)}`, method: "PUT", body: { resolved: !row.resolved }, success: row.resolved ? "已重新開啟此錯誤。" : "已標記為已處理。",
      }))),
    ]),
  };
  if (section === "audit") return {
    headers: ["執行者", "操作", "對象", "摘要", "時間（UTC）", "詳情"],
    rows: items.map((row: AdminAuditRow) => [
      row.actor || "—", row.action, element("span", "cell-mono", row.target || "—"), element("span", "cell-summary", detailText(row.detail)), utcDate(row.created_at),
      button("檢視", () => showRecord("管理操作詳情", [["紀錄 ID", row.id], ["執行者", row.actor], ["操作", row.action], ["對象", row.target], ["時間（UTC）", utcDate(row.created_at)], ["變更摘要", detailText(row.detail), true]])),
    ]),
  };
  return {
    headers: ["影片 / 擁有者", "工作", "狀態 / 進度", "嘗試次數", "更新時間（UTC）", "操作"],
    rows: items.map((job: AdminJobRow) => {
      const progress = element("div");
      progress.append(statusBadge(job.status));
      if (job.progress !== null && job.progress !== undefined && Number.isFinite(Number(job.progress))) {
        const percent = Math.max(0, Math.min(100, Number(job.progress)));
        progress.append(element("span", "cell-secondary", `${number(percent)}%${job.step ? ` · ${job.step}` : ""}`));
        const track = element("div", "job-progress");
        track.setAttribute("aria-hidden", "true");
        const fill = element("div", "job-progress-fill");
        fill.style.width = `${percent}%`;
        track.append(fill);
        progress.append(track);
      }
      return [cellLines(job.video_title || "未提供影片標題", job.owner), cellLines(kindLabel(job.kind), job.id, true), progress, number(job.attempt), utcDate(job.updated_at), actionGroup(
        button("詳情 / 日誌", () => showJob(job)),
        can("jobs.write") && ["queued", "running"].includes(job.status) && button("取消", (event) => runAction(event.currentTarget as HTMLButtonElement, {
          title: "取消這個使用者的工作？", message: `擁有者：${job.owner}\n影片：${job.video_title || job.video_id}\n工作將停止繼續處理；已完成的步驟與既有檔案不會被刪除。已送出的 AI 請求可能仍會完成。`,
          path: `/api/admin/jobs/${encodeURIComponent(job.id)}/cancel`, success: "已送出取消工作要求。",
        }), "button text small subtle-danger"),
        can("jobs.write") && ["failed", "cancelled"].includes(job.status) && button("重試", (event) => runAction(event.currentTarget as HTMLButtonElement, {
          title: "以原擁有者的身分重試工作？", message: `擁有者：${job.owner}\n影片：${job.video_title || job.video_id}\n重試可能再次送出 AI 請求並計入該使用者的每月額度。`,
          path: `/api/admin/jobs/${encodeURIComponent(job.id)}/retry`, success: "已將工作加入重試佇列。",
        })),
      )];
    }),
  };
}

const USAGE_NO_VIDEO = "__none__";

function renderUsageGroups(data: AdminListData) {
  const list = element("div", "usage-groups");
  data.items.forEach((group: AdminUsageGroup) => list.append(usageGroup(group, adminState.generation)));
  return list;
}

function usageGroup(group: AdminUsageGroup, generation: number) {
  const node = element("details", "usage-group");
  const summary = element("summary", "usage-group-summary");
  const identity = element("div", "usage-group-identity");
  identity.append(
    element("span", "usage-group-id", group.video_id || "未指定影片"),
    element("span", "usage-group-title", group.video_title || "尚無影片標題"),
  );
  const stats = element("div", "usage-group-stats");
  stats.append(
    element("span", "usage-group-count", `${number(group.events)} 筆事件`),
    group.errors ? badge(`${number(group.errors)} 失敗`, "error") : badge("全部成功", "ok"),
    element("span", "usage-group-time", `${utcDate(group.first_at)} – ${utcDate(group.last_at)}`),
  );
  summary.append(identity, stats);
  const body = element("div", "usage-group-body");
  node.append(summary, body);
  node.addEventListener("toggle", () => {
    if (!node.open || node.dataset.loaded) return;
    node.dataset.loaded = "1";
    loadUsageGroup(group, body, generation);
  });
  return node;
}

async function loadUsageGroup(group: AdminUsageGroup, body: HTMLDivElement, generation: number) {
  const limit = 25;
  const events = element("div", "usage-events");
  const footer = element("div", "usage-group-footer");
  const status = element("span", "usage-group-status", "正在載入事件…");
  const more = button("載入更多事件", () => void fetchPage());
  footer.append(status, more);
  more.hidden = true;
  body.replaceChildren(events, footer);
  let offset = 0;
  let busy = false;

  async function fetchPage() {
    if (busy || generation !== adminState.generation) return;
    busy = true;
    more.disabled = true;
    const params = new URLSearchParams({
      video_id: group.video_id ? String(group.video_id) : USAGE_NO_VIDEO,
      limit: String(limit), offset: String(offset),
    });
    try {
      const data = listPayload(await api(`/api/admin/usage?${params}`));
      if (generation !== adminState.generation || !adminState.authorized) return;
      data.items.forEach((row: AdminUsageRow) => events.append(usageEvent(row)));
      offset += data.items.length;
      more.hidden = offset >= data.total;
      status.textContent = data.total ? `已載入 ${number(offset)} / ${number(data.total)} 筆事件` : "此影片尚無 AI 事件。";
    } catch (error) {
      if (generation !== adminState.generation || !adminState.authorized) return;
      more.hidden = false;
      status.textContent = `事件載入失敗：${(error as Error).message}`;
    } finally {
      if (generation === adminState.generation) more.disabled = false;
      busy = false;
    }
  }

  await fetchPage();
}

function usageEvent(row: AdminUsageRow) {
  const node = element("details", "usage-event");
  const summary = element("summary", "usage-event-summary");
  summary.append(
    element("span", "usage-event-title", `${kindLabel(row.kind)} · ${row.operation || "未指定操作"}`),
    statusBadge(row.status),
    element("span", "usage-event-metric", `Token ${number(row.input_tokens)} / ${number(row.output_tokens)}`),
    element("span", "usage-event-metric", duration(row.duration_ms)),
    element("time", "usage-event-time", utcDate(row.created_at)),
  );
  const body = element("div", "usage-event-body");
  body.append(fieldDetails(usageFields(row)));
  node.append(summary, body);
  return node;
}

function detailText(value: AdminJsonValue | undefined) {
  if (value === null || value === undefined || value === "") return "—";
  return typeof value === "object" ? JSON.stringify(value, null, 2) : String(value);
}

function usageFields(row: AdminUsageRow): AdminDetailField[] {
  return [["紀錄 ID", row.id], ["事件編號", eventCode(row.id)], ["使用者", row.owner], ["服務", row.service_name || row.service_id], ["服務類型", kindLabel(row.kind)], ["模型", row.model], ["操作", row.operation], ["結果", row.status], ["耗時", duration(row.duration_ms)], ["輸入 Token", number(row.input_tokens)], ["輸出 Token", number(row.output_tokens)], ["供應商回報字元", number(row.reported_chars)], ["估計字元", number(row.estimated_chars)], ["上游 HTTP 狀態", number(row.upstream_status)], ["錯誤代碼", row.error_code], ["朗讀版本", row.generation_id], ["段落", row.segment_ref], ["請求 ID", row.request_id], ["供應商請求 ID", row.provider_request_id], ["影片 ID", row.video_id], ["工作 ID", row.job_id], ["時間（UTC）", utcDate(row.created_at)], ["錯誤摘要", row.error, true]];
}

function errorFields(row: AdminErrorRow): AdminDetailField[] {
  return [["紀錄 ID", row.id], ["事件編號", eventCode(row.id)], ["使用者", row.owner], ["來源", sourceLabel(row.source)], ["操作", row.operation], ["服務 ID", row.service_id], ["工作 ID", row.job_id], ["影片 ID", row.video_id], ["狀態", row.resolved ? "已處理" : "待處理"], ["時間（UTC）", utcDate(row.created_at)], ["錯誤摘要", row.message, true]];
}

function fieldDetails(fields: AdminDetailField[]) {
  const dl = element("dl", "detail-fields");
  fields.forEach(([label, value, wide]) => {
    const row = element("div", wide ? "wide" : "");
    row.append(element("dt", "", timeHeading(label)), element("dd", "", value === null || value === undefined || value === "" ? "—" : String(value)));
    dl.append(row);
  });
  return dl;
}

function showRecord(title: string, fields: AdminDetailField[]) {
  adminState.detailGeneration += 1;
  $admin("#detailTitle").textContent = title;
  $admin("#detailContent").replaceChildren(fieldDetails(fields));
  showDialog($admin<HTMLDialogElement>("#detailDialog"));
}

async function runAction(trigger: HTMLButtonElement, options: AdminActionOptions) {
  const key = options.path;
  if (!adminState.authorized || adminState.pending.has(key)) return;
  const origin = adminState.active;
  adminState.pending.add(key);
  trigger.disabled = true;
  try {
    if (options.title && !await askConfirm(options.title, options.message!, options.method === "DELETE" ? "確認刪除" : "確認執行")) return;
    if (!adminState.authorized) return;
    const result = await api(options.path, { method: options.method || "POST", ...(options.body === undefined ? {} : { body: options.body }) });
    if (!adminState.authorized) return;
    notifyAdmin(typeof options.success === "function" ? options.success(result) : options.success || "操作已完成。");
    if (options.after) options.after(result);
    if (adminState.authorized && adminState.active === origin) await loadSection();
  } catch (error) {
    if (adminState.authorized) {
      if (adminState.active === origin) showNotice((error as Error).message);
      else notifyAdmin((error as Error).message, true);
    }
  } finally {
    adminState.pending.delete(key);
    trigger.disabled = trigger === $admin<HTMLButtonElement>("#createButton") && adminState.active === "backups" && adminState.backupRunning;
  }
}

async function testService(service: AdminServiceRow, trigger: HTMLButtonElement) {
  const key = `test:${service.id}`;
  if (adminState.pending.has(key)) return;
  adminState.pending.add(key);
  trigger.disabled = true;
  const inference = service.kind === "chat";
  showRecord("服務連線測試", [["服務", service.name], ["測試方式", inference ? "GET models，並送出 SAY HI 測試推論。" : "僅 GET models；轉錄推論請使用測試轉錄。"]]);
  const generation = adminState.detailGeneration;
  const output = element("div");
  output.append(loading(inference ? "正在讀取模型清單並送出 SAY HI 測試推論…" : "正在讀取模型清單，檢查端點連線…"));
  $admin("#detailContent").append(output);
  try {
    const result = await api(`/api/admin/services/${encodeURIComponent(service.id)}/test`, { method: "POST" });
    if (generation !== adminState.detailGeneration || !adminState.authorized) return;
    const reply = result.reply ? `\n測試回覆：${result.reply}` : "";
    output.replaceChildren(element("p", `test-result${result.ok ? "" : " error"}`, `${result.ok ? "連線成功" : "連線未成功"}\n${result.message || ""}${reply}\n耗時：${duration(result.latency_ms)}\n這是連線測試，不代表實際推論品質或即時外部服務健康。`));
  } catch (error) {
    if (generation === adminState.detailGeneration && adminState.authorized) output.replaceChildren(element("p", "test-result error", (error as Error).message));
  } finally { adminState.pending.delete(key); trigger.disabled = false; }
}

function chooseTranscriptionSample(service: AdminServiceRow, trigger: HTMLButtonElement) {
  const picker = element("input");
  picker.type = "file";
  picker.accept = ".wav,.mp3,.aiff,.aac,.ogg,.flac,.m4a,.opus,.webm";
  picker.hidden = true;
  picker.addEventListener("change", () => {
    const file = picker.files?.[0];
    picker.remove();
    if (file) testTranscription(service, file, trigger);
  }, { once: true });
  picker.addEventListener("cancel", () => picker.remove(), { once: true });
  document.body.append(picker);
  picker.click();
}

async function testTranscription(service: AdminServiceRow, file: File, trigger: HTMLButtonElement) {
  const key = `transcription-test:${service.id}`;
  if (adminState.pending.has(key)) return;
  const dot = file.name.lastIndexOf(".");
  const extension = dot > 0 ? file.name.slice(dot).toLowerCase() : "";
  adminState.pending.add(key);
  trigger.disabled = true;
  showRecord("轉錄模型測試", [["服務", service.name], ["音訊樣本", file.name], ["資料處理", "使用實際轉錄推論；音訊與逐字稿均不會保存。"]]);
  const generation = adminState.detailGeneration;
  const output = element("div");
  output.append(loading("正在使用所選模型測試音訊轉錄…"));
  $admin("#detailContent").append(output);
  try {
    const result = await api(`/api/admin/services/${encodeURIComponent(service.id)}/test-transcription`, {
      method: "POST", body: file, rawBody: true, contentType: "application/octet-stream",
      headers: { "X-Audio-Extension": extension },
    });
    if (generation !== adminState.detailGeneration || !adminState.authorized) return;
    output.replaceChildren(element("p", `test-result${result.ok ? "" : " error"}`, `${result.ok ? "轉錄測試成功" : "轉錄測試未成功"}\n${result.message || ""}\n耗時：${duration(result.latency_ms)} · 字元：${number(result.character_count)} · 片段：${number(result.segment_count)}`));
  } catch (error) {
    if (generation === adminState.detailGeneration && adminState.authorized) output.replaceChildren(element("p", "test-result error", (error as Error).message));
  } finally { adminState.pending.delete(key); trigger.disabled = false; }
}

async function showJob(job: AdminJobRow) {
  showRecord("背景工作詳情與日誌", [["工作 ID", job.id], ["影片 ID", job.video_id], ["影片標題", job.video_title], ["擁有者", job.owner], ["工作類型", kindLabel(job.kind)], ["狀態", job.status], ["處理步驟", job.step], ["嘗試次數", number(job.attempt)], ["建立時間（UTC）", utcDate(job.created_at)], ["更新時間（UTC）", utcDate(job.updated_at)], ["錯誤摘要", job.error, true]]);
  const generation = adminState.detailGeneration;
  const heading = element("div", "logs-heading");
  heading.append(element("h3", "", "工作日誌"));
  const region = element("div");
  region.setAttribute("aria-live", "polite");
  const items: AdminJobLogRow[] = [];
  let after: string | number = 0;
  let total: number | null = null;
  let busy = false;
  const refresh = button("重新載入日誌", () => { items.length = 0; after = 0; fetchLogs(); }, "button text small");
  heading.append(refresh);
  $admin("#detailContent").append(heading, region);
  async function fetchLogs() {
    if (busy || generation !== adminState.detailGeneration || !adminState.authorized) return;
    busy = true;
    refresh.disabled = true;
    region.replaceChildren(loading("正在載入工作日誌…"));
    try {
      const data = listPayload(await api(`/api/admin/jobs/${encodeURIComponent(job.id)}/logs?after=${encodeURIComponent(after)}&limit=100`));
      if (generation !== adminState.detailGeneration || !adminState.authorized) return;
      items.push(...data.items);
      total = data.total;
      if (data.items.length) after = data.items[data.items.length - 1].id;
      region.replaceChildren();
      if (!items.length) { region.append(element("p", "inline-note", "此工作目前沒有日誌。")); return; }
      const list = element("ol", "log-list");
      items.forEach((row) => {
        const li = element("li");
        li.append(element("span", "log-meta", `${utcDate(row.created_at)} ${timeLabel()} · ${row.level || "info"}${row.stage ? ` · ${row.stage}` : ""}`), document.createTextNode(row.message || "—"));
        list.append(li);
      });
      const pagination = element("div", "logs-pagination");
      const more = button("載入較後的日誌", fetchLogs, "button secondary small");
      more.disabled = data.items.length < data.limit;
      pagination.append(element("span", "", `已載入 ${number(items.length)} 筆 · 伺服器回報 ${number(total)} 筆`), more);
      region.append(list, pagination);
    } catch (error) {
      if (generation === adminState.detailGeneration && adminState.authorized) {
        region.replaceChildren(element("p", "form-error", (error as Error).message), button("重試載入日誌", fetchLogs, "button secondary small"));
      }
    } finally { busy = false; refresh.disabled = false; }
  }
  await fetchLogs();
}

function inputField(name: string, label: string, value: AdminValue = "", options: AdminFieldOptions = {}) {
  const node = element("div", "form-field");
  const id = `editor-${name}`;
  const labelNode = element("label", "", label);
  labelNode.htmlFor = id;
  const input = options.choices ? element("select") : element("input");
  input.id = id;
  input.name = name;
  if (options.choices) options.choices.forEach(([key, text]) => {
    const option = element("option", "", text);
    option.value = key;
    input.append(option);
  });
  else (input as HTMLInputElement).type = options.type || "text";
  input.value = (value ?? "") as string;
  for (const key of ["required", "maxLength", "min", "max", "step", "placeholder", "disabled", "accept"] as const) {
    if (options[key] !== undefined) (input as HTMLInputElement & Record<string, string | number | boolean>)[key as string] = options[key] as string | number | boolean;
  }
  if (options.autoComplete) (input as HTMLInputElement).autocomplete = options.autoComplete as HTMLInputElement["autocomplete"];
  node.append(labelNode, input);
  if (options.help) {
    const help = element("p", "field-help", options.help);
    help.id = `${id}-help`;
    input.setAttribute("aria-describedby", help.id);
    node.append(help);
  }
  return { node, input };
}

function checkboxField(name: string, label: string, checked: AdminValue, disabled = false) {
  const node = element("label", "check-field");
  const input = element("input");
  input.type = "checkbox";
  input.name = name;
  input.checked = Boolean(checked);
  input.disabled = disabled;
  node.append(input, document.createTextNode(label));
  return { node, input };
}

function showEditor(title: string, description: string, fields: Node[], submit: () => Promise<string | boolean>, options: AdminEditorOptions = {}) {
  $admin("#editorTitle").textContent = title;
  $admin("#editorDescription").textContent = description;
  $admin("#editorFields").replaceChildren(...fields);
  $admin("#editorError").hidden = true;
  $admin("#editorError").textContent = "";
  const saveLabel = options.saveLabel || "儲存變更";
  $admin<HTMLButtonElement>("#editorSaveButton").textContent = saveLabel;
  adminState.editor = {
    submit,
    baseline: formSnapshot($admin<HTMLFormElement>("#editorForm")),
    origin: adminState.active,
    saveLabel,
    busyLabel: options.busyLabel || "正在儲存…",
    successMessage: options.successMessage,
  };
  showDialog($admin<HTMLDialogElement>("#editorDialog"));
}

function parseQuota(input: AdminFormControl) {
  if (!input.value.trim()) return null;
  const value = Number(input.value);
  if (!Number.isSafeInteger(value) || value < 0 || value > 1_000_000_000) throw new Error("每月 AI 請求額度須為 0–1,000,000,000 的整數，或留白表示不限次數。");
  return value;
}

function openUserEditor(user: AdminUserRow | null = null) {
  const email = inputField("email", "Google 帳號電子郵件", user?.email || "", { type: "email", required: true, disabled: Boolean(user), maxLength: 254, autoComplete: "off" });
  const name = inputField("display_name", "顯示名稱", user?.display_name || "", { maxLength: 120, autoComplete: "off" });
  const limit = inputField("monthly_limit", "每月 AI 請求額度", user?.monthly_limit ?? "", { type: "number", min: 0, max: 1_000_000_000, step: 1, placeholder: "不限次數", help: "留白＝不限次數；0＝禁止新 AI 請求。依 UTC 月份計算，清理紀錄不會重設用量。" });
  const staff = Boolean(user?.admin_role || user?.is_admin);
  const enabled = checkboxField("enabled", staff ? "部署角色必須維持啟用（唯讀）" : "允許此帳號登入", staff || (user ? user.enabled : true), staff);
  const roleNote = element("p", "inline-note", staff ? `部署角色：${ROLE_LABELS[user!.admin_role] || "完整管理員"}（由部署環境指定，無法在此變更）。` : "部署管理角色只能透過環境設定授予，無法在此提升。");
  const fields = [email.node, name.node, limit.node, enabled.node, roleNote];
  const memberRole = inputField("membership_role", "產品會員身分", user?.membership_role || "user", { choices: [["user", "使用者"], ["guest", "登入訪客"]] });
  const isFullAdmin = adminState.session?.admin_role === "admin";
  if (isFullAdmin && !staff) {
    fields.push(memberRole.node);
  }
  showEditor(user ? "編輯使用者" : "新增使用者", "停用不刪除既有資料。所有成員（含登入訪客）共用同一套「每月 AI 請求額度」。", fields, async () => {
    const body: AdminUserSaveBody = { display_name: name.input.value.trim(), enabled: Boolean(enabled.input.checked), monthly_limit: parseQuota(limit.input) };
    if (isFullAdmin && !staff) {
      body.membership_role = memberRole.input.value;
    }
    if (!user) body.email = email.input.value.trim();
    if (user && !user.is_admin && user.enabled && !body.enabled && !await askConfirm("停用此使用者？", `${user.email} 將無法繼續使用工作區。既有影片與檔案仍會保留，可隨時重新啟用帳號。`, "確認停用")) return false;
    await api(user ? `/api/admin/users/${encodeURIComponent(user.email)}` : "/api/admin/users", { method: user ? "PUT" : "POST", body });
    return true;
  });
}

function renderMembershipSettings(settings: AdminMembershipSettings) {
  const panel = element("section", "panel membership-policy");
  panel.append(panelHeading("註冊設定", "關閉註冊只會阻擋新帳號；既有啟用帳號仍可登入。"));
  const fields = element("div", "form-grid");
  const registration = checkboxField("registration_open", "開放新帳號註冊", settings.registration_open);
  fields.append(registration.node);
  const save = button("儲存會員政策", async (event) => {
    const trigger = event.currentTarget as HTMLButtonElement;
    trigger.disabled = true;
    try {
      await api("/api/admin/membership/settings", { method: "POST", body: {
        registration_open: registration.input.checked,
      } });
      showNotice("已更新註冊政策。", "success");
      loadSection();
    } catch (error) { showNotice((error as Error).message, "error"); }
    finally { trigger.disabled = false; }
  }, "button primary small");
  panel.append(fields, save);
  return panel;
}

async function openUserShares(user: AdminUserRow) {
  if (adminState.session?.admin_role !== "admin") return;
  const generation = ++adminState.detailGeneration;
  $admin("#detailTitle").textContent = `${user.email} · 管理分享`;
  $admin("#detailContent").replaceChildren(loading());
  showDialog($admin<HTMLDialogElement>("#detailDialog"));
  try {
    const payload = await api(`/api/admin/users/${encodeURIComponent(user.email)}/shares`);
    if (generation !== adminState.detailGeneration) return;
    const list = element("div", "detail-fields");
    payload.shares.forEach((share: AdminShareRow) => {
      const row = element("div", "wide");
      const summary = element("p", "", `${share.label || (share.folder ? "資料夾分享" : "影片分享")} · ${share.status}${share.expires_at ? ` · 到期 ${utcDate(share.expires_at)}` : ""}`);
      row.append(summary);
      if (!share.revoked_at) row.append(button("撤銷分享", async (event) => {
        if (!await askConfirm("撤銷這個分享連結？", "目前所有持有此連結的觀看者將立即失去授權。影片與其他資料不會刪除。", "撤銷分享", false)) return;
        (event.currentTarget as HTMLButtonElement).disabled = true;
        try {
          await api(`/api/admin/users/${encodeURIComponent(user.email)}/shares/${encodeURIComponent(share.id)}/revoke`, { method: "POST", body: {} });
          showNotice("已撤銷分享連結。", "success");
          await openUserShares(user);
        } catch (error) { (event.currentTarget as HTMLButtonElement).disabled = false; showNotice((error as Error).message, "error"); }
      }, "button text small subtle-danger"));
      list.append(row);
    });
    if (!payload.shares.length) list.append(element("p", "inline-note", "此帳號沒有分享連結。"));
    $admin("#detailContent").replaceChildren(list);
  } catch (error) {
    if (generation === adminState.detailGeneration) $admin("#detailContent").replaceChildren(element("p", "form-error", (error as Error).message));
  }
}

function openKeyEditor(key: AdminKeyRow | null = null) {
  if (key?.read_only) return;
  const name = inputField("name", "金鑰名稱", key?.name || "", { required: true, maxLength: 120, placeholder: "例如：團隊對話服務", autoComplete: "off" });
  const secret = inputField("secret", key ? "新金鑰（留白則保留原金鑰）" : "API 金鑰", "", { type: "password", required: !key, autoComplete: "new-password", maxLength: 4096, help: "僅用於這次寫入，不會回讀、顯示或儲存於瀏覽器。關閉此視窗即清除輸入。" });
  secret.input.setAttribute("spellcheck", "false");
  secret.input.setAttribute("autocapitalize", "none");
  const enabled = checkboxField("enabled", "啟用金鑰", key ? key.enabled : true);
  const note = element("p", "inline-note", "後端以 AES-GCM 加密儲存；須先設定部署環境 VIDORA_KEY_ENCRYPTION_KEY。輪替或停用金鑰會影響所有綁定此金鑰的服務。");
  showEditor(key ? "編輯 / 輪替 AI 金鑰" : "新增 AI 金鑰", "金鑰內容不會被 API 回傳。請在金鑰供應商管理介面另行妥善備份。", [name.node, secret.node, enabled.node, note], async () => {
    if (key && (secret.input.value.trim() || key.enabled && !enabled.input.checked) && !await askConfirm("變更服務使用中的金鑰？", `「${key.name}」目前綁定 ${number(key.service_count)} 個服務。輪替或停用後，這些服務的後續請求將立即受到影響。`, "確認變更", false)) return false;
    const body: AdminKeySaveBody = { name: name.input.value.trim(), enabled: enabled.input.checked };
    if (secret.input.value.trim()) body.secret = secret.input.value.trim();
    await api(key ? `/api/admin/keys/${encodeURIComponent(key.id)}` : "/api/admin/keys", { method: key ? "PUT" : "POST", body });
    secret.input.value = "";
    return true;
  });
}

async function allKeys() {
  const items: AdminKeyRow[] = [];
  let offset = 0;
  while (true) {
    const data = listPayload(await api(`/api/admin/keys?limit=100&offset=${offset}`));
    items.push(...data.items);
    if (data.offset + data.items.length >= data.total) return items;
    if (!data.items.length || data.offset < offset) throw new Error("金鑰清單分頁資料不正確，請稍後重試。");
    offset = data.offset + data.items.length;
  }
}

async function allServices() {
  const items: AdminServiceRow[] = [];
  let offset = 0;
  while (true) {
    const data = listPayload(await api(`/api/admin/services?limit=100&offset=${offset}`));
    items.push(...data.items);
    if (data.offset + data.items.length >= data.total) return items;
    if (!data.items.length || data.offset < offset) throw new Error("服務清單分頁資料不正確，請稍後重試。");
    offset = data.offset + data.items.length;
  }
}

// limitsMatchPattern mirrors internal/limits matching: case-insensitive, with
// "*" standing for any run of characters. The classic linear wildcard walk
// (star plus backtrack mark) anchors the whole name, matching the Go side.
function limitsMatchPattern(pattern: string, name: string): boolean {
  pattern = pattern.trim().toLowerCase();
  name = name.trim().toLowerCase();
  if (!pattern) return false;
  let star = -1;
  let mark = 0;
  let i = 0;
  let j = 0;
  while (j < name.length) {
    if (i < pattern.length && pattern[i] === name[j]) {
      i += 1; j += 1;
    } else if (i < pattern.length && pattern[i] === "*") {
      star = i; mark = j; i += 1;
    } else if (star >= 0) {
      mark += 1; i = star + 1; j = mark;
    } else return false;
  }
  while (i < pattern.length && pattern[i] === "*") i += 1;
  return i === pattern.length;
}

function limitsPatternScore(pattern: string): number {
  return [...pattern].filter((rune) => rune !== "*").length;
}

// resolveLimitsEntry mirrors internal/limits lookup: exact model ID wins,
// otherwise the most specific matching pattern; a kind-narrowed entry wins
// ties. The entry may exist with all-null figures ("原廠未公布").
function resolveLimitsEntry(document: AdminLimitsDocument | undefined, modelName: string, kind: string, reference: string): { model: AdminLimitsModel; entry: AdminLimitsEntry } | null {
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
    if (model.id.toLowerCase() === modelName.trim().toLowerCase()) { best = model; break; }
    for (const pattern of model.match || []) {
      if (!limitsMatchPattern(pattern, modelName)) continue;
      const score = limitsPatternScore(pattern);
      const kindMatch = Boolean(model.kind) && model.kind === kind;
      if (score > bestScore || (score === bestScore && kindMatch && !bestKindMatch)) {
        best = model; bestScore = score; bestKindMatch = kindMatch;
      }
    }
  }
  if (!best) return null;
  const entry = best.limits[tierID];
  return entry ? { model: best, entry } : null;
}

// limitsTierLabel renders "供應商 — 等級" for a "provider:tier" reference.
function limitsTierLabel(reference: string): string {
  const document = limitsCatalog?.document;
  const separator = reference.indexOf(":");
  if (document && separator > 0) {
    const provider = document.providers.find((item) => item.id === reference.slice(0, separator));
    const tier = provider?.tiers.find((item) => item.id === reference.slice(separator + 1));
    if (provider && tier) return `${provider.name} — ${tier.name}`;
  }
  return reference;
}

function limitsValueLabel(entry: AdminLimitsEntry): string {
  const parts: string[] = [];
  if (entry.rpm != null) parts.push(`RPM ${number(entry.rpm)}`);
  if (entry.tpm != null) parts.push(`TPM ${number(entry.tpm)}`);
  if (entry.rpd != null) parts.push(`RPD ${number(entry.rpd)}`);
  return parts.length ? parts.join(" · ") : "未公布數值";
}

// renderModelLimitsCatalog draws the structured catalog editor above the
// services list: one table per provider, one row per model and tier, numbers
// editable in place. The JSON file stays the durable copy.
function renderModelLimitsCatalog(catalog: AdminLimitsCatalog) {
  const panel = element("section", "panel model-limits-catalog");
  panel.append(panelHeading("AI 限額目錄（RPM／TPM／RPD）",
    "各付費等級的限額數值取自原廠官方文件（每列附來源連結）；資料存於結構化 JSON 檔，可在此修改或直接編輯檔案，儲存後對下一次呼叫生效。留白代表原廠未公布，套用時沿用服務自訂值。"));
  if (catalog.error) {
    panel.append(element("p", "inline-note warning", `目錄檔案讀取失敗：${catalog.error}。目前以最後一次成功讀取的內容運作；請修正檔案後重新整理。`));
  }
  panel.append(element("p", "inline-note",
    `檔案路徑：${catalog.path}。也可直接編輯該 JSON 檔（重新整理或重啟後生效）。https://models.dev/ 沒有 RPM／TPM／RPD 資料，數值來自 OpenAI、Anthropic、Google、Azure 的原廠文件。`));
  const doc = catalog.document;
  if (!doc) return panel;
  const editable = can("services.write");
  for (const provider of doc.providers) {
    const details = element("details", "limits-provider");
    const summary = element("summary", "", `${provider.name} · ${provider.tiers.map((tier) => tier.name).join("／")}`);
    details.append(summary);
    const meta = element("p", "cell-secondary",
      provider.tiers.map((tier) => `${tier.name}${tier.qualify ? `（${tier.qualify}）` : ""}`).join("；"));
    details.append(meta);
    if (provider.docs) {
      const link = element("p", "cell-secondary", "官方限額文件：");
      link.append(limitsAnchor(provider.docs, provider.docs));
      details.append(link);
    }
    const modelsWrap = element("div", "limits-models");
    for (const model of provider.models) {
      const card = element("section", "limits-model");
      card.append(element("h3", "", model.name || model.id));
      card.append(element("p", "cell-secondary",
        `${model.id}${model.kind ? ` · ${model.kind === "chat" ? "對話" : "語音轉錄"}` : ""}${model.match?.length ? ` · 對應 ${model.match.join("、")}` : ""}`));
      if (model.note) card.append(element("p", "cell-secondary", model.note));
      for (const tier of provider.tiers) {
        const tierRow = element("div", "limits-tier-row");
        tierRow.append(element("span", "limits-tier-name", `${tier.name}${tier.note ? `（${tier.note}）` : ""}`));
        const entry = model.limits[tier.id] || { rpm: null, tpm: null, rpd: null };
        for (const field of ["rpm", "tpm", "rpd"] as const) {
          const fieldWrap = element("label", "limits-value-field");
          fieldWrap.append(document.createTextNode(field.toUpperCase()));
          const input = element("input", "limits-value");
          input.type = "number";
          input.min = "0";
          input.step = "1";
          input.placeholder = "未公布";
          input.value = entry[field] == null ? "" : String(entry[field]);
          input.dataset.provider = provider.id;
          input.dataset.model = model.id;
          input.dataset.tier = tier.id;
          input.dataset.field = field;
          input.disabled = !editable;
          input.setAttribute("aria-label", `${model.name || model.id} ${tier.name} ${field.toUpperCase()}`);
          fieldWrap.append(input);
          tierRow.append(fieldWrap);
        }
        card.append(tierRow);
      }
      const foot = element("p", "cell-secondary");
      if (model.source?.url) {
        foot.append(limitsAnchor(model.source.url, "來源"));
        if (model.source.retrieved) foot.append(document.createTextNode(` 取得 ${model.source.retrieved}`));
        if (model.source.note) foot.append(element("span", "", ` · ${model.source.note}`));
      } else foot.append(document.createTextNode("來源未記錄"));
      card.append(foot);
      modelsWrap.append(card);
    }
    details.append(modelsWrap);
    panel.append(details);
  }
  if (editable) {
    const save = button("儲存限額目錄", async (event) => {
      const trigger = event.currentTarget as HTMLButtonElement;
      trigger.disabled = true;
      try {
        for (const input of panel.querySelectorAll<HTMLInputElement>("input[data-field]")) {
          const provider = doc.providers.find((item) => item.id === input.dataset.provider);
          const model = provider?.models.find((item) => item.id === input.dataset.model);
          const tierID = input.dataset.tier || "";
          const field = input.dataset.field as "rpm" | "tpm" | "rpd";
          if (!provider || !model || !field) continue;
          let value: number | null = null;
          if (input.value.trim() !== "") {
            const parsed = Number(input.value);
            if (!Number.isSafeInteger(parsed) || parsed < 0) throw new Error("限額必須是 0 以上的整數，或留白代表未公布。");
            value = parsed;
          }
          const entry = model.limits[tierID] || { rpm: null, tpm: null, rpd: null };
          entry[field] = value;
          model.limits[tierID] = entry;
        }
        doc.updated_at = new Date().toISOString().slice(0, 10);
        await api("/api/admin/model-limits", { method: "PUT", body: { document: doc } });
        showNotice("限額目錄已儲存；新的數值對下一次呼叫生效。", "success");
        loadSection();
      } catch (error) { showNotice((error as Error).message, "error"); }
      finally { trigger.disabled = false; }
    }, "button primary small");
    panel.append(save);
  }
  return panel;
}

// limitsAnchor renders a catalog link. The server validates catalog URLs as
// http(s)-only, but a hand-edited file is data at render time too, so anything
// else degrades to plain text instead of an anchor.
function limitsAnchor(url: string, label: string) {
  if (!/^https?:\/\//i.test(url)) return element("span", "", label);
  const anchor = element("a", "", label);
  anchor.href = url;
  anchor.target = "_blank";
  anchor.rel = "noopener noreferrer";
  return anchor;
}

async function openServiceEditor(service: AdminServiceRow | null = null, clone = false) {
  const origin = adminState.active;
  const generation = adminState.generation;
  $admin<HTMLButtonElement>("#createButton").disabled = true;
  let keys;
  let serviceRows;
  let catalog: AdminLimitsCatalog | null;
  try {
    [keys, serviceRows, catalog] = await Promise.all([
      allKeys(),
      allServices(),
      limitsCatalog ? Promise.resolve(limitsCatalog)
        : api("/api/admin/model-limits").then((value) => value as unknown as AdminLimitsCatalog).catch(() => null),
    ]);
    if (catalog) limitsCatalog = catalog;
  }
  catch (error) { if (adminState.authorized && adminState.active === origin) showNotice((error as Error).message); return; }
  finally { $admin<HTMLButtonElement>("#createButton").disabled = false; }
  if (!adminState.authorized || adminState.active !== origin || generation !== adminState.generation || adminState.editor) return;
  const editing = service && !clone && !service.read_only;
  const name = inputField("name", "服務名稱", service ? `${service.name}${clone ? "（自訂）" : ""}` : "", { required: true, maxLength: 120, placeholder: "例如：主要對話服務" });
  const kind = inputField("kind", "服務類型", service?.kind || "chat", { choices: [["chat", "對話"], ["transcription", "語音轉錄"]], disabled: Boolean(editing), help: editing ? "既有服務無法更改類型；如需不同類型，請新增服務。" : "" });
  const url = inputField("base_url", "API 端點", service?.base_url || "", { type: "url", required: true, maxLength: 1000, placeholder: "https://api.example.com/v1", help: "公開端點僅支援 HTTPS；HTTP 僅限 localhost、127.x.x.x、::1、*.localhost、host.docker.internal 或私有 IPv4 位址（10/8、172.16/12、192.168/16、100.64/10）。HTTP 不加密，請僅在可信任的區域網路或 VPN 使用。Vidora 在 Docker 內執行時，本機位址會自動改走 Docker 主機。不要把金鑰放在網址、帳號密碼或查詢參數內。" });
  const protocol = inputField("protocol", "API 格式", service?.protocol || "auto", { choices: PROTOCOL_CHOICES, help: "自動偵測會依端點網址判斷。若金鑰回應 401 / 403，請改選與供應商相符的格式（OpenAI、Gemini 或 OpenAI 相容）。" });
  const choices = [["", "選擇金鑰（不顯示內容）"], ...keys.map((key) => [key.id, `${key.name} · ${key.read_only ? "環境" : "後台"}${key.enabled ? "" : " · 已停用 / 未設定"}`])];
  if (service?.key_id && !keys.some((key) => key.id === service.key_id)) choices.push([service.key_id, `${service.key_id} · 目前綁定（不可用）`]);
  const key = inputField("key_id", "綁定 API 金鑰", service?.key_id || "", { required: true, choices, help: "下拉清單只包含金鑰名稱與狀態，不會讀取金鑰內容。請先在 AI 金鑰管理新增或設定環境金鑰。" });
  const model = inputField("model", "模型名稱", service?.model || "", { required: true, maxLength: 160, placeholder: "輸入或選擇供應商提供的模型 ID", help: "可直接輸入模型 ID，或按下方「讀取可用模型」從供應商清單選擇；清單會依服務類型過濾，用途未確認的模型會列在「其他模型」。" });
  const modelPicker = element("div", "form-field");
  const modelPickerLabel = element("label", "", "供應商模型清單");
  modelPickerLabel.htmlFor = "editor-model-options";
  const modelSelect = element("select");
  modelSelect.id = "editor-model-options";
  modelSelect.disabled = true;
  const modelPlaceholder = element("option", "", "請先讀取模型清單");
  modelPlaceholder.value = "";
  modelSelect.append(modelPlaceholder);
  const fetchModelsButton = button("讀取可用模型", () => { void loadModels(); }, "button secondary small");
  const modelPickerActions = element("div", "model-picker-actions");
  modelPickerActions.append(modelSelect, fetchModelsButton);
  const temporaryKey = inputField("secret", "臨時 API Key（選填）", "", { type: "password", autoComplete: "new-password", maxLength: 4096, help: "留白時使用上方綁定金鑰。填寫時只隨本次讀取送出，不會儲存或寫入稽核；儲存服務仍需綁定已建立的金鑰。" });
  temporaryKey.input.removeAttribute("name");
  temporaryKey.input.setAttribute("spellcheck", "false");
  temporaryKey.input.setAttribute("autocapitalize", "none");
  const modelStatus = element("p", "field-help model-status", "尚未讀取模型清單。");
  modelStatus.setAttribute("role", "status");
  modelStatus.setAttribute("aria-live", "polite");
  modelPicker.append(modelPickerLabel, modelPickerActions, temporaryKey.node, modelStatus);
  let modelGeneration = 0;

  function setModelStatus(message: string, isError = false) {
    const className = isError ? "field-help model-status error" : "field-help model-status";
    if (modelStatus.textContent !== message) modelStatus.textContent = message;
    if (modelStatus.className !== className) modelStatus.className = className;
  }

  function resetModelOptions(message = "端點或 API 格式已變更，請重新讀取模型清單。") {
    modelGeneration += 1;
    modelSelect.replaceChildren();
    const option = element("option", "", "請先讀取模型清單");
    option.value = "";
    modelSelect.append(option);
    modelSelect.disabled = true;
    fetchModelsButton.disabled = false;
    fetchModelsButton.textContent = "讀取可用模型";
    setModelStatus(message);
  }

  async function loadModels() {
    if (adminState.editorBusy || !adminState.authorized) return;
    const generation = ++modelGeneration;
    const baseUrl = url.input.value.trim();
    try {
      validateApiEndpoint(baseUrl);
    } catch (error) {
      setModelStatus((error as Error).message, true);
      url.input.focus();
      return;
    }
    const secret = temporaryKey.input.value.trim();
    const keyId = key.input.value;
    if (!secret && !keyId) {
      setModelStatus("請先選擇綁定金鑰，或輸入臨時 API Key。", true);
      key.input.focus();
      return;
    }
    fetchModelsButton.disabled = true;
    fetchModelsButton.textContent = "讀取中…";
    modelSelect.disabled = true;
    setModelStatus("正在向供應商讀取模型清單…");
    try {
      const result = await api("/api/admin/services/models", {
        method: "POST",
        body: { base_url: baseUrl, protocol: protocol.input.value, kind: kind.input.value, key_id: keyId, ...(secret ? { secret } : {}) },
      });
      if (generation !== modelGeneration || !adminState.authorized || !model.input.isConnected) return;
      if (!Array.isArray(result.models)) throw new Error("伺服器回傳的模型清單格式不正確。");
      const clean = (items: AdminModelOption[]) => items.filter((item) => item && typeof item.id === "string" && item.id);
      const recommended = clean(result.models);
      const other = Array.isArray(result.other) ? clean(result.other) : [];
      const models = [...recommended, ...other];
      const total = Number.isInteger(result.total) && result.total >= 0 ? result.total : recommended.length;
      const otherTotal = Number.isInteger(result.other_total) && result.other_total >= 0 ? result.other_total : other.length;
      const filtered = Number.isInteger(result.filtered) && result.filtered > 0 ? result.filtered : 0;
      modelSelect.replaceChildren();
      if (!models.length) {
        const empty = element("option", "", "沒有適用於此服務的模型");
        empty.value = "";
        modelSelect.append(empty);
        if (filtered) setModelStatus(`供應商回傳的 ${number(filtered)} 個模型都不適用於${kindLabel(kind.input.value)}（已隱藏）。請確認服務類型，或直接輸入模型 ID。`, true);
        else setModelStatus("供應商未回傳可用模型；請確認 API 格式、端點與金鑰權限。", true);
        return;
      }
      const placeholder = element("option", "", "選擇讀取到的模型");
      placeholder.value = "";
      modelSelect.append(placeholder);
      const appendGroup = (label: string, items: AdminModelOption[]) => {
        if (!items.length) return;
        const group = element("optgroup");
        group.label = label;
        items.forEach((item: AdminModelOption) => {
          const text = typeof item.label === "string" && item.label && item.label !== item.id ? `${item.label}（${item.id}）` : item.id;
          const option = element("option", "", text);
          option.value = item.id;
          group.append(option);
        });
        modelSelect.append(group);
      };
      appendGroup(kind.input.value === "transcription" ? "適用於語音轉錄" : "適用於對話", recommended);
      appendGroup("其他模型（用途未確認，請自行判斷）", other);
      modelSelect.disabled = false;
      const current = model.input.value.trim();
      if (models.some((item) => item.id === current)) modelSelect.value = current;
      else if (!current && recommended.length === 1) {
        model.input.value = recommended[0].id;
        modelSelect.value = recommended[0].id;
      }
      let message = recommended.length
        ? `已讀取 ${number(total)} 個適用於${kindLabel(kind.input.value)}的模型`
        : `未找到明確標示為${kindLabel(kind.input.value)}的模型`;
      if (otherTotal) message += `${recommended.length ? "，" : "；"}另有 ${number(otherTotal)} 個用途未確認的模型，請自行判斷`;
      if (filtered) message += `；已隱藏 ${number(filtered)} 個不相容此服務的模型`;
      if (result.truncated) message += `，僅顯示前 ${number(models.length)} 個`;
      setModelStatus(`${message}。請從選單選擇，或直接編輯模型名稱。`);
    } catch (error) {
      if (generation === modelGeneration && adminState.authorized && model.input.isConnected) setModelStatus((error as Error).message, true);
    } finally {
      if (generation === modelGeneration && model.input.isConnected) {
        fetchModelsButton.disabled = false;
        fetchModelsButton.textContent = "讀取可用模型";
      }
    }
  }

  modelSelect.addEventListener("change", () => {
    if (!modelSelect.value) return;
    model.input.value = modelSelect.value;
    model.input.focus();
  });
  url.input.addEventListener("input", () => resetModelOptions());
  protocol.input.addEventListener("change", () => resetModelOptions());
  kind.input.addEventListener("change", () => { resetModelOptions("服務類型已變更，請重新讀取模型清單。"); rebuildBackupChoices(); });
  key.input.addEventListener("change", () => resetModelOptions("金鑰已變更，請重新讀取模型清單。"));
  const callLimitsNote = element("p", "inline-note", "呼叫限制在下一次呼叫生效；超過 RPM／TPM 的請求會在伺服器排隊依序送出，不會同時大量呼叫。環境預設服務請先「建立自訂設定」再調整。");
  const tierChoices: [string, string][] = [["", "自訂（使用下方 RPM／TPM／RPD）"]];
  if (catalog?.document) {
    for (const provider of catalog.document.providers) {
      for (const item of provider.tiers) tierChoices.push([`${provider.id}:${item.id}`, `${provider.name} — ${item.name}`]);
    }
  }
  const boundTier = service?.limits_tier || "";
  if (boundTier && !tierChoices.some(([value]) => value === boundTier)) {
    tierChoices.push([boundTier, `${boundTier} · 目前綁定（目錄無此等級）`]);
  }
  const tier = inputField("limits_tier", "付費等級", boundTier, {
    choices: tierChoices,
    help: "選擇付費等級後，RPM／TPM／RPD 以「AI 限額目錄」中該等級的原廠數值為準，每次呼叫即時解析、修改目錄立即生效；目錄未公布的項目沿用下方自訂值。選「自訂」則完全使用下方數值。",
  });
  const tierStatus = element("p", "field-help tier-status", "");
  tierStatus.setAttribute("role", "status");
  tierStatus.setAttribute("aria-live", "polite");
  const retryCount = inputField("retry_count", "失敗重試次數", service?.retry_count ?? 3, { type: "number", min: 0, max: 10, step: 1, required: true, help: "呼叫失敗（HTTP 408、429、503 或確認尚未送出的連線失敗）時的額外重試次數；其他 5xx 不重試同一服務以免重送可能已處理的請求；若設定備援，仍會切換並可能另產生費用；即時 WebSocket 僅在握手階段、尚未送出設定或音訊前重試；連線成功後不重放設定或音訊串流；0 代表不重試，最多 10 次。" });
  const retryWait = inputField("retry_wait_seconds", "錯誤等待秒數", service?.retry_wait_seconds ?? 30, { type: "number", min: 1, max: 3600, step: 1, required: true, help: "每次重試前的等待秒數；實際等待會隨機落在一半到該秒數之間，避免同時重試再度觸發限流。供應商回傳 Retry-After 時以該值為準。1–3,600 秒。" });
  const rpm = inputField("rpm", "每分鐘請求數（RPM）", service?.rpm ?? 0, { type: "number", min: 0, max: 10000, step: 1, required: true, help: "1 分鐘內最多呼叫幾次；超過的請求排隊等待、均勻送出。0 代表不限制。" });
  const tpm = inputField("tpm", "每分鐘 Token 數（TPM）", service?.tpm ?? 0, { type: "number", min: 0, max: 1000000000, step: 1, required: true, help: "每分鐘 token 用量上限（依供應商回報的用量計算）；接近上限時新請求排隊等待。0 代表不限制。" });
  const rpd = inputField("rpd", "每日請求數（RPD）", service?.rpd ?? 0, { type: "number", min: 0, max: 1000000000, step: 1, required: true, help: "每日請求額度；今日額度用完時僅在服務清單提醒、不攔截呼叫。0 代表不設額度。" });
  const enabled = checkboxField("enabled", "啟用服務", service ? service.enabled : true);
  const isDefault = checkboxField("is_default", "設為此類型的預設服務", service ? service.is_default : false);

  // applyTier switches the RPM/TPM/RPD fields between 自訂 entry and the bound
  // tier's catalog figures. Switching back to 自訂 keeps the figures the
  // catalog showed, so a small tweak never loses the vendor's numbers.
  function applyTier() {
    const reference = tier.input.value;
    const manual = !reference || reference === "manual";
    rpm.input.disabled = !manual;
    tpm.input.disabled = !manual;
    rpd.input.disabled = !manual;
    if (manual) {
      tierStatus.textContent = "自訂模式：以下方數值排隊節流；0 代表不限制，RPD 達到額度僅提醒、不攔截。";
      return;
    }
    const matched = resolveLimitsEntry(catalog?.document, model.input.value.trim(), kind.input.value, reference);
    const label = limitsTierLabel(reference);
    const published = matched && (matched.entry.rpm != null || matched.entry.tpm != null || matched.entry.rpd != null);
    if (matched && published) {
      const { entry } = matched;
      // The manual columns cap at 10,000 RPM (the ai_services check); a
      // catalog figure above it still paces the call through the tier, so it
      // only shows in the status line and never breaks the form's own range.
      if (entry.rpm != null && entry.rpm <= 10000) rpm.input.value = String(entry.rpm);
      if (entry.tpm != null && entry.tpm <= 1000000000) tpm.input.value = String(entry.tpm);
      if (entry.rpd != null && entry.rpd <= 1000000000) rpd.input.value = String(entry.rpd);
      tierStatus.replaceChildren(document.createTextNode(
        `${label}（${matched.model.name || matched.model.id}）：${limitsValueLabel(entry)}；未公布的項目沿用自訂值。`));
      if (matched.model.source?.url) {
        tierStatus.append(document.createTextNode(" "), limitsAnchor(matched.model.source.url, "原廠文件"));
      }
    } else if (matched) {
      tierStatus.textContent = `${label}（${matched.model.name || matched.model.id}）：原廠未公布數值，全部沿用自訂值。`;
    } else {
      tierStatus.textContent = `${label}：目錄沒有符合模型「${model.input.value.trim() || "（尚未填寫）"}」的項目，將沿用自訂值。`;
    }
  }
  tier.input.addEventListener("change", applyTier);
  model.input.addEventListener("input", applyTier);
  kind.input.addEventListener("change", applyTier);
  const selfID = editing ? service.id : "";
  const boundBackup = editing ? service.backup_id || "" : "";
  const backupChoices = (kindValue: string): [string, string][] => {
    const options: [string, string][] = [["", "不使用備援服務"]];
    for (const item of serviceRows as AdminServiceRow[]) {
      if (item.kind !== kindValue || item.read_only || item.id === selfID) continue;
      options.push([item.id, item.name]);
    }
    if (boundBackup && !options.some(([value]) => value === boundBackup)) options.push([boundBackup, `${boundBackup} · 目前綁定（不可用）`]);
    return options;
  };
  const backup = inputField("backup_id", "備援服務", boundBackup, {
    choices: backupChoices(kind.input.value),
    help: "主服務無法使用（連線失敗、逾時、金鑰被拒、404、408、429 或 5xx）且自身重試用盡時，自動改用備援服務；內容過長等請求錯誤不會切換。備援可再指定自己的備援、依序嘗試，不可形成循環。每次實際執行的呼叫才計入該服務的 AI 使用紀錄。",
  });
  const rebuildBackupChoices = () => {
    const select = backup.input as HTMLSelectElement;
    const wanted = select.value;
    const options = backupChoices(kind.input.value);
    select.replaceChildren();
    options.forEach(([value, text]) => {
      const option = element("option", "", text);
      option.value = value;
      select.append(option);
    });
    select.value = options.some(([value]) => value === wanted) ? wanted : "";
  };
  const note = element("p", "inline-note warning", "同一類型只會保留一個預設服務。已有後台設定、但未啟用預設服務時，該能力會停用，不會自動回退到環境設定。環境服務本身無法編輯或刪除。");
  showEditor(editing ? "編輯 AI 服務" : clone ? "建立自訂服務設定" : "新增 AI 服務", "先綁定金鑰、指定模型並設定重試與呼叫限制，再選擇是否設為預設。儲存後可執行連線測試；對話服務會送出 SAY HI 測試推論。", [name.node, kind.node, url.node, protocol.node, key.node, model.node, modelPicker, callLimitsNote, tier.node, tierStatus, retryCount.node, retryWait.node, rpm.node, tpm.node, rpd.node, enabled.node, isDefault.node, backup.node, note], async () => {
    validateApiEndpoint(url.input.value.trim());
    if ((!editing || isDefault.input.checked || service?.is_default) && !await askConfirm("確認 AI 服務設定？", `類型：${kindLabel(kind.input.value)}\n${isDefault.input.checked && enabled.input.checked ? "此服務將成為該類型的預設服務，取代原本的預設選擇。" : "此變更可能使該類型沒有啟用中的預設服務，並停用對應 AI 能力；不會自動回退到環境服務。"}${backup.input.value ? "\n主服務無法使用時將自動改用備援服務。" : ""}`, "確認儲存", false)) return false;
    await api(editing ? `/api/admin/services/${encodeURIComponent(service.id)}` : "/api/admin/services", {
      method: editing ? "PUT" : "POST", body: {
        name: name.input.value.trim(), kind: kind.input.value, base_url: url.input.value.trim(), protocol: protocol.input.value, model: model.input.value.trim(), key_id: key.input.value, backup_id: backup.input.value, enabled: enabled.input.checked, is_default: isDefault.input.checked,
        retry_count: Number(retryCount.input.value), retry_wait_seconds: Number(retryWait.input.value),
        rpm: Number(rpm.input.value), tpm: Number(tpm.input.value), rpd: Number(rpd.input.value),
        limits_tier: tier.input.value || "manual",
      },
    });
    return true;
  });
  applyTier();
}

async function saveEditor(event: Event) {
  event.preventDefault();
  const editor = adminState.editor;
  if (!editor || adminState.editorBusy || !adminState.authorized || !$admin<HTMLFormElement>("#editorForm").reportValidity()) return;
  adminState.editorBusy = true;
  const editable = ([...$admin<HTMLFormElement>("#editorForm").elements] as AdminFormControl[]).filter((field) => field.name && !field.disabled);
  editable.forEach((field) => { field.disabled = true; });
  $admin("#editorForm").setAttribute("aria-busy", "true");
  $admin("#editorError").hidden = true;
  $admin<HTMLButtonElement>("#editorSaveButton").disabled = true;
  $admin<HTMLButtonElement>("#editorSaveButton").textContent = editor.busyLabel || "正在儲存…";
  $admin<HTMLButtonElement>("#editorCancelButton").disabled = true;
  $admin<HTMLButtonElement>("#editorCloseButton").disabled = true;
  try {
    const saved = await editor.submit();
    if (!saved || !adminState.authorized || adminState.editor !== editor) return;
    adminState.editorBusy = false;
    closeEditor();
    notifyAdmin(typeof saved === "string" ? saved : (editor.successMessage || "變更已儲存。"));
    if (adminState.active === editor.origin) await loadSection();
  } catch (error) {
    if (adminState.authorized && adminState.editor === editor) {
      $admin("#editorError").textContent = (error as Error).message;
      $admin("#editorError").hidden = false;
    }
  } finally {
    adminState.editorBusy = false;
    editable.forEach((field) => { field.disabled = false; });
    $admin("#editorForm").setAttribute("aria-busy", "false");
    $admin<HTMLButtonElement>("#editorSaveButton").disabled = false;
    $admin<HTMLButtonElement>("#editorSaveButton").textContent = editor?.saveLabel || "儲存變更";
    $admin<HTMLButtonElement>("#editorCancelButton").disabled = false;
    $admin<HTMLButtonElement>("#editorCloseButton").disabled = false;
  }
}

function renderHealth(data: AdminHealthData) {
  if (!Array.isArray(data.checks) || !data.storage) throw new Error("系統健康資料格式不正確。");
  const root = element("div");
  const summary = element("section", "panel health-summary");
  summary.append(element("span", `health-orb${data.status === "ok" ? "" : " warning"}`, data.status === "ok" ? "✓" : "!"));
  const copy = element("div");
  copy.append(element("h2", "", data.status === "ok" ? "本機系統檢查正常" : "有設定或資源需要留意"), element("p", "", `檢查時間：${utcDate(data.checked_at)} ${timeLabel()} · 僅檢查本機狀態，不會執行外部推論。`));
  summary.append(copy);
  root.append(summary);
  const storage = element("div", "storage-grid");
  [["儲存空間總計", data.storage.total_bytes, "部署所在磁碟"], ["可用空間", data.storage.free_bytes, "剩餘容量"], ["SQLite 資料庫", data.storage.database_bytes, "目前資料庫檔案大小"]].forEach(([title, value, description]) => {
    const card = element("section", "panel storage-card");
    card.append(element("h3", "", title), element("strong", "", bytes(value)), element("p", "", description));
    storage.append(card);
  });
  root.append(storage);
  const panel = element("section", "panel");
  panel.append(panelHeading("檢查項目", "外部 AI 端點如需驗證，請至 AI 服務執行連線測試", sectionLink("services", "AI 服務 →")));
  const checks = element("div", "health-checks");
  data.checks.forEach((check: AdminHealthCheck) => {
    const row = element("div", "health-check");
    const content = element("div");
    content.append(element("h3", "", check.name), element("p", "", check.detail));
    row.append(content, statusBadge(check.status));
    checks.append(row);
  });
  panel.append(data.checks.length ? checks : emptyState("尚無檢查結果", "請稍後重新整理。"));
  root.append(panel);
  return root;
}

function renderLoginRateLimit(data: AdminLoginRateLimitData) {
  const panel = element("section", "panel");
  panel.append(panelHeading("全站登入限流", "成功與失敗都計數；登入啟動與 callback 各自計算，超限請求不延長冷卻。"));
  panel.append(element("p", "panel-copy", "預設以 TCP 來源 IP 分組，代理訪客共享額度；部署者可依文件明確啟用可信代理來源 IP，依訪客分開計數。政策存於加密資料庫，下一次要求生效；既有冷卻不提前解除。"));
  const form = element("form", "retention-form");
  const fields = element("div", "form-fields");
  const controls: Record<string, AdminFormControl> = {};
  ([["attempts", "時間窗內允許次數", 1, 100], ["window_seconds", "時間窗（秒）", 60, 3600], ["cooldown_seconds", "冷卻（秒）", 30, 86400]] as [keyof AdminLoginRateLimitData, string, number, number][]).forEach(([key, label, min, max]) => {
    const field = inputField(key, label, data[key], { type: "number", min, max, step: 1, required: true, help: `${min}–${max}` });
    field.input.id = `login-limit-${key}`;
    field.node.querySelector<HTMLLabelElement>("label")!.htmlFor = field.input.id;
    controls[key] = field.input;
    fields.append(field.node);
  });
  const save = element("button", "button primary", "儲存登入限流");
  save.type = "submit";
  save.disabled = !can("settings.write");
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (save.disabled || !can("settings.write") || !form.reportValidity()) return;
    save.disabled = true;
    try {
      const body = Object.fromEntries(Object.entries(controls).map(([key, input]) => [key, Number(input.value)] as [string, number]));
      await api("/api/admin/login-rate-limit", { method: "PUT", body });
      notifyAdmin("登入限流政策已儲存，後續要求立即套用。");
    } catch (error) { notifyAdmin((error as Error).message, true); }
    finally { save.disabled = !can("settings.write"); }
  });
  const actions = element("div", "form-actions");
  actions.append(save);
  form.append(fields, actions);
  panel.append(form);
  return panel;
}

const GDRIVE_POLL_INTERVAL_MS = 2000;

function gdriveProgress(status: AdminGDriveStatus): AdminGDriveProgress {
  return status.progress || { total: 0, completed: 0, uploaded: 0, skipped: 0, failed: 0, current_file: "", current_bytes: 0, current_file_bytes: 0 };
}

function gdriveByteLabel(value: number) {
  const bytes = Math.max(0, Number(value) || 0);
  if (bytes < 1024) return `${bytes} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let size = bytes / 1024;
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) { size /= 1024; unit += 1; }
  return `${size.toFixed(1)} ${units[unit]}`;
}

function createGDriveProgressView(withReopen: boolean) {
  const view = element("div", "gdrive-progress-view");
  view.append(element("p", "gdrive-progress-summary"));
  const progress = element("progress", "gdrive-progress-bar");
  progress.max = 100;
  progress.setAttribute("aria-label", "Google Drive 備份進度");
  view.append(progress, element("p", "gdrive-progress-file"), element("p", "gdrive-progress-counts"));
  if (withReopen) view.append(button("查看備份進度", openGDriveProgress, "button secondary"));
  return view;
}

function updateGDriveProgressView(view: HTMLElement, status: AdminGDriveStatus) {
  const progress = gdriveProgress(status);
  const total = Math.max(0, Number(progress.total) || 0);
  const completed = Math.min(total, Math.max(0, Number(progress.completed) || 0));
  const fileSize = Math.max(0, Number(progress.current_file_bytes) || 0);
  const fileBytes = Math.min(fileSize, Math.max(0, Number(progress.current_bytes) || 0));
  const fraction = fileSize > 0 ? fileBytes / fileSize : 0;
  const percent = total > 0 ? Math.min(100, Math.round(((completed + fraction) / total) * 100)) : 0;
  const bar = view.querySelector<HTMLProgressElement>("progress");
  if (bar) {
    if (status.syncing && total === 0) bar.removeAttribute("value");
    else bar.value = percent;
  }
  const summary = view.querySelector<HTMLElement>(".gdrive-progress-summary");
  if (summary) summary.textContent = status.syncing
    ? total > 0 ? `已處理 ${completed} / ${total} 個檔案 · ${percent}%` : "正在準備備份清單…"
    : `備份已完成：共 ${number(progress.total)} 個檔案`;
  const current = view.querySelector<HTMLElement>(".gdrive-progress-file");
  if (current) current.textContent = progress.current_file
    ? `目前檔案：${progress.current_file}${fileSize > 0 ? `（${gdriveByteLabel(fileBytes)} / ${gdriveByteLabel(fileSize)}）` : ""}`
    : status.syncing ? "正在整理檔案…" : status.last_sync || "備份已結束。";
  const counts = view.querySelector<HTMLElement>(".gdrive-progress-counts");
  if (counts) counts.textContent = `新增 ${number(progress.uploaded)} · 略過 ${number(progress.skipped)} · 失敗 ${number(progress.failed)}`;
}

function updateGDriveProgressUI(status: AdminGDriveStatus) {
  adminState.gdriveStatus = status;
  const inline = document.getElementById("gdriveProgressInline");
  if (inline) {
    inline.hidden = !status.syncing;
    const view = inline.querySelector<HTMLElement>(".gdrive-progress-view");
    if (view) updateGDriveProgressView(view, status);
  }
  const dialogView = adminState.gdriveProgressDialog?.querySelector<HTMLElement>(".gdrive-progress-view");
  if (dialogView) updateGDriveProgressView(dialogView, status);
  const sync = document.getElementById("gdriveSync") as HTMLButtonElement | null;
  if (sync) {
    sync.textContent = status.syncing ? "備份進行中…" : "立即備份影片與字幕";
    sync.disabled = !can("settings.write") || status.syncing;
  }
  const disconnect = document.getElementById("gdriveDisconnect") as HTMLButtonElement | null;
  if (disconnect) disconnect.disabled = !can("settings.write") || status.syncing;
}

function ensureGDriveProgressDialog() {
  if (adminState.gdriveProgressDialog) return adminState.gdriveProgressDialog;
  const dialog = element("dialog", "gdrive-progress-dialog");
  dialog.id = "gdriveProgressDialog";
  dialog.setAttribute("aria-labelledby", "gdriveProgressTitle");
  const heading = element("div", "dialog-heading");
  const title = element("h2", "", "Google Drive 備份進度");
  title.id = "gdriveProgressTitle";
  const close = button("×", () => closeAdminDialog(dialog), "icon-button");
  close.setAttribute("aria-label", "關閉備份進度視窗");
  heading.append(title, close);
  const body = element("div", "dialog-body");
  body.append(element("p", "dialog-description", "備份會在背景持續執行；關閉此視窗不會中斷備份。"), createGDriveProgressView(false));
  const footer = element("div", "dialog-footer");
  footer.append(button("關閉視窗", () => closeAdminDialog(dialog), "button secondary"));
  dialog.append(heading, body, footer);
  dialog.addEventListener("close", () => adminState.dialogOpeners.delete(dialog));
  document.body.append(dialog);
  adminState.gdriveProgressDialog = dialog;
  return dialog;
}

function openGDriveProgress() {
  const status = adminState.gdriveStatus;
  if (!status) return;
  const dialog = ensureGDriveProgressDialog();
  updateGDriveProgressView(dialog.querySelector<HTMLElement>(".gdrive-progress-view")!, status);
  showDialog(dialog);
}

function scheduleGDrivePoll() {
  clearTimeout(adminState.gdriveTimer!);
  adminState.gdriveTimer = null;
  if (!adminState.authorized || adminState.gdriveStatus?.syncing !== true) return;
  adminState.gdriveTimer = setTimeout(async () => {
    adminState.gdriveTimer = null;
    if (!adminState.authorized) return;
    const status = await api("/api/admin/gdrive").catch(() => null) as AdminGDriveStatus | null;
    if (!adminState.authorized) return;
    if (!status) { scheduleGDrivePoll(); return; }
    updateGDriveProgressUI(status);
    if (status.syncing) scheduleGDrivePoll();
    else if (adminState.active === "google-drive") void loadSection();
  }, GDRIVE_POLL_INTERVAL_MS);
}

function gdriveConnectButton(label: string, data: AdminGDriveStatus): HTMLButtonElement {
  const connect = element("button", "button primary", label);
  connect.type = "button";
  connect.disabled = !can("settings.write") || data.syncing;
  connect.addEventListener("click", async () => {
    if (connect.disabled) return;
    connect.disabled = true;
    try {
      const result = await api("/api/admin/gdrive/connect", { method: "POST", body: {} }) as { authorize_url?: string };
      const target = String(result.authorize_url || "");
      if (target) window.location.assign(target);
      else notifyAdmin("Google 未回傳授權網址。", true);
    } catch (error) { notifyAdmin((error as Error).message, true); }
    finally { connect.disabled = !can("settings.write") || data.syncing; }
  });
  return connect;
}

function gdriveDisconnectButton(data: AdminGDriveStatus): HTMLButtonElement {
  const disconnect = element("button", "button secondary", "中斷連接");
  disconnect.id = "gdriveDisconnect";
  disconnect.type = "button";
  disconnect.disabled = !can("settings.write") || data.syncing;
  disconnect.addEventListener("click", () => runAction(disconnect, {
    title: "中斷 Google 帳號連接？", message: "會移除授權權杖；已備份到雲端硬碟的檔案不受影響，重新連接後可續傳。",
    path: "/api/admin/gdrive/disconnect", method: "POST", success: "已中斷 Google 帳號連接。",
  }));
  return disconnect;
}

function renderGoogleDrive(data: AdminGDriveStatus) {
  updateGDriveProgressUI(data);
  scheduleGDrivePoll();
  const panel = element("section", "panel");
  panel.append(panelHeading(
    data.reauth_required ? "Google 授權已失效" : data.connected ? `已連接：${data.email || "Google 帳號"}` : "尚未連接 Google 帳號",
    `備份目的地：${data.folder_name}（雲端硬碟資料夾）`));
  panel.append(element("p", "panel-copy",
    "「立即備份影片與字幕」會在 Vidora 備份資料夾下為每部影片建立專屬資料夾，內含影片原檔與字幕檔；字幕沿用影片設定的格式與語言。" +
    "已備份且內容未變的檔案會略過；本機來源移除後，雲端副本保留。新增影片時，直接貼 Google Drive 的「知道連結的人」分享連結即可匯入。"));
  if (data.reauth_required) {
    panel.append(element("p", "panel-copy", "Google 授權已過期或被撤銷；已備份到雲端硬碟的檔案不受影響，重新授權後可續傳。"));
  }
  const fields = element("div", "form-fields");
  const line = (label: string, value: string) => {
    const node = element("p", "panel-copy", `${label}：${value || "—"}`);
    node.style.margin = "0";
    return node;
  };
  fields.append(line("已備份檔案", data.file_count ? `${data.file_count} 個` : "尚無"));
  fields.append(line("上次備份", data.last_sync_at ? `${utcDate(data.last_sync_at)}　${data.last_sync || ""}` : "尚未執行"));
  panel.append(fields);
  const inlineProgress = element("section", "gdrive-progress-inline");
  inlineProgress.id = "gdriveProgressInline";
  const inlineView = createGDriveProgressView(true);
  inlineProgress.append(inlineView);
  inlineProgress.hidden = !data.syncing;
  updateGDriveProgressView(inlineView, data);
  panel.append(inlineProgress);
  const actions = element("div", "form-actions");
  if (data.reauth_required) {
    actions.append(gdriveConnectButton("重新授權 Google 帳號", data), gdriveDisconnectButton(data));
  } else if (data.connected) {
    const sync = element("button", "button primary", data.syncing ? "備份進行中…" : "立即備份影片與字幕");
    sync.id = "gdriveSync";
    sync.type = "button";
    sync.disabled = !can("settings.write") || data.syncing;
    sync.addEventListener("click", () => runAction(sync, {
      title: "備份影片與字幕到 Google Drive？", message: "會在 Vidora 備份資料夾下為每部影片建立專屬資料夾，並複製影片原檔與字幕檔。",
      path: "/api/admin/gdrive/sync", method: "POST", success: "備份已開始，完成後此頁會更新結果。",
      after: (result) => {
        const current = adminState.gdriveStatus || data;
        const progress: AdminGDriveProgress = {
          total: Math.max(0, Number(result.total) || 0), completed: 0, uploaded: 0, skipped: 0, failed: 0,
          current_file: "", current_bytes: 0, current_file_bytes: 0,
        };
        updateGDriveProgressUI({ ...current, syncing: true, progress });
        openGDriveProgress();
        scheduleGDrivePoll();
      },
    }));
    actions.append(sync, gdriveDisconnectButton(data));
  } else {
    actions.append(gdriveConnectButton("連接 Google 帳號", data));
  }
  panel.append(actions);
  panel.append(element("p", "inline-note",
    "首次連接請在 Google Cloud 主控台的 OAuth 用戶端加入重新導向 URI：" +
    `${window.location.origin}/api/admin/gdrive/callback。授權範圍只有 drive.file（本程式建立的檔案）與電子郵件；` +
    "私有檔案請使用「知道連結的人」分享連結匯入。影片存放在 S3 的部署請用「備份與復原」保存內容。"));
  return panel;
}

function renderApiRateLimits(data: AdminApiRateLimitsData) {
  if (!Array.isArray(data.policies) || data.policies.length === 0) throw new Error("API 限流設定格式不正確。");
  const writable = can("settings.write");
  const form = element("form", "retention-form");
  const controls: Record<string, Record<string, AdminFormControl>> = {};
  const root = element("div", "retention-layout");
  const panel = element("section", "panel");
  panel.append(panelHeading("高耗能與機敏 API 限流", "政策存於加密資料庫，下一次要求生效；超限請求不會延長既有冷卻。"));
  data.policies.forEach((policy: AdminApiRatePolicy) => {
    const block = element("div");
    block.append(element("h3", "", policy.title), element("p", "panel-copy", policy.description));
    const fields = element("div", "form-fields");
    const enabled = checkboxField(`enabled-${policy.id}`, "啟用此政策", policy.enabled, !writable);
    fields.append(enabled.node);
    const numeric: [keyof AdminApiRatePolicy, string, number, number][] = [["attempts", "時間窗內允許次數", 1, 10000], ["window_seconds", "時間窗（秒）", 10, 86400], ["cooldown_seconds", "冷卻（秒）", 10, 86400]];
    if (policy.concurrency_supported) numeric.push(["concurrency", "同時進行上限", 0, 5]);
    const policyControls: Record<string, AdminFormControl> = { enabled: enabled.input };
    numeric.forEach(([key, label, min, max]) => {
      const field = inputField(`${policy.id}-${key}`, label, policy[key], { type: "number", min, max, step: 1, required: true, help: `${min}–${max}` });
      field.input.id = `api-limit-${policy.id}-${key}`;
      field.node.querySelector<HTMLLabelElement>("label")!.htmlFor = field.input.id;
      field.input.disabled = !writable;
      policyControls[key] = field.input;
      fields.append(field.node);
    });
    controls[policy.id] = policyControls;
    block.append(fields);
    panel.append(block);
  });
  const save = element("button", "button primary", "儲存 API 限流");
  save.type = "submit";
  save.disabled = !writable;
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (save.disabled || !writable || !form.reportValidity()) return;
    save.disabled = true;
    try {
      const body: Record<string, Record<string, number | boolean>> = {};
      for (const policy of data.policies) {
        const values = controls[policy.id];
        body[policy.id] = { enabled: (values.enabled as HTMLInputElement).checked };
        for (const key of ["attempts", "window_seconds", "cooldown_seconds", "concurrency"]) {
          body[policy.id][key] = policy.concurrency_supported || key !== "concurrency" ? Number(values[key].value) : 0;
        }
      }
      await api("/api/admin/api-rate-limits", { method: "PUT", body });
      notifyAdmin("API 限流政策已儲存，後續要求立即套用。");
    } catch (error) { notifyAdmin((error as Error).message, true); }
    finally { save.disabled = !writable; }
  });
  const actions = element("div", "form-actions");
  actions.append(save);
  form.append(actions);
  panel.append(form);
  const note = element("section", "panel");
  note.append(panelHeading("最近 24 小時", "僅統計被拒絕的請求"),
    element("p", "panel-copy", `冷卻期間共記錄 ${number(data.recent_blocks)} 次超限請求。連續觸發會進入「異常通知」的 API 限流警示。`),
    element("p", "panel-copy", "限流以單一程序內的記憶體計數為準；Vidora 重啟後計數歸零，設定與告警紀錄仍保留。"));
  root.append(panel, note);
  return root;
}

function renderWebSearch(data: AdminWebSearchData) {
  if (!Array.isArray(data.providers) || data.providers.length === 0) throw new Error("網路搜尋設定格式不正確。");
  const writable = can("settings.write");
  const root = element("div", "retention-layout");
  const panel = element("section", "panel");
  panel.append(panelHeading("搜尋供應商與金鑰", "資料庫中的加密金鑰優先於環境變數；儲存後下一次 Ask AI 即生效。"));
  if (data.notice) panel.append(element("p", "form-error", data.notice));
  if (!data.encryption_ready) {
    panel.append(element("p", "form-error", "目前無法加密金鑰，請確認部署已設定 VIDORA_KEY_ENCRYPTION_KEY；仍可調整供應商與備援。"));
  }
  const form = element("form", "retention-form");
  const fields = element("div", "form-fields");
  const provider = inputField("provider", "主要供應商", data.provider, {
    choices: data.providers.map((item: AdminWebSearchProvider) => [item.id, item.label]),
    disabled: !writable,
  });
  provider.input.id = "web-search-provider";
  provider.node.querySelector<HTMLLabelElement>("label")!.htmlFor = provider.input.id;
  const fallback = checkboxField("fallback_enabled", "主要供應商無法使用時，自動改用另一個供應商", data.fallback_enabled, !writable);
  fields.append(provider.node, fallback.node);
  const keyInputs: Record<string, AdminFormControl> = {};
  const clearInputs: Record<string, HTMLInputElement> = {};
  data.providers.forEach((item: AdminWebSearchProvider) => {
    const block = element("div");
    const source = item.source === "database" ? "資料庫（加密）" : item.source === "environment" ? "環境變數" : "未設定";
    block.append(element("h3", "", item.label), element("p", "panel-copy",
      `狀態：${item.configured ? "已設定" : "未設定"}｜來源：${source}${item.fingerprint ? `｜指紋：${item.fingerprint}` : ""}${item.environment_configured ? "｜環境變數亦有設定" : ""}`));
    if (item.error) block.append(element("p", "form-error", item.error));
    const key = inputField(`${item.id}_key`, `${item.label} API 金鑰`, "", {
      type: "password",
      maxLength: 512,
      placeholder: item.configured ? "留空以保留現有金鑰" : "貼上 API 金鑰",
      help: `也可由部署環境的 ${item.env} 提供；留空不會變更目前已儲存的金鑰。`,
      disabled: !writable || !data.encryption_ready,
      autoComplete: "new-password",
    });
    key.input.id = `web-search-${item.id}-key`;
    key.node.querySelector<HTMLLabelElement>("label")!.htmlFor = key.input.id;
    keyInputs[item.id] = key.input;
    block.append(key.node);
    const clear = checkboxField(`clear_${item.id}`, `清除已儲存的 ${item.label} 金鑰`, false, !writable || !item.stored);
    clearInputs[item.id] = clear.input;
    block.append(clear.node);
    fields.append(block);
  });
  const docs = element("p", "panel-copy");
  docs.append(
    element("a", "", "SerpKite 文件"), document.createTextNode("、"),
    element("a", "", "Exa 文件"),
    document.createTextNode("。金鑰僅以加密形式儲存，畫面不會回讀明文。"),
  );
  const links = docs.querySelectorAll<HTMLAnchorElement>("a");
  links[0].href = "https://serpkite.com/docs";
  links[1].href = "https://exa.ai/docs";
  links.forEach((link) => { link.target = "_blank"; link.rel = "noreferrer"; });
  fields.append(docs);
  const save = element("button", "button primary", "儲存網路搜尋設定");
  save.type = "submit";
  save.disabled = !writable;
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (save.disabled || !writable || !form.reportValidity()) return;
    const body: Record<string, string | boolean> = { provider: provider.input.value, fallback_enabled: fallback.input.checked };
    for (const item of data.providers) {
      const value = keyInputs[item.id].value.trim();
      if (value) body[`${item.id}_key`] = value;
      if (clearInputs[item.id].checked) body[`clear_${item.id}`] = true;
    }
    save.disabled = true;
    try {
      await api("/api/admin/web-search", { method: "PUT", body });
      notifyAdmin("網路搜尋設定已儲存，下一次 Ask AI 即會使用。");
      if (adminState.active === "web-search") await loadSection();
    } catch (error) { notifyAdmin((error as Error).message, true); }
    finally { save.disabled = !writable; }
  });
  const actions = element("div", "form-actions");
  actions.append(save);
  form.append(fields, actions);
  panel.append(form);
  root.append(panel);
  return root;
}

function renderReadingTTS(data: AdminReadingTTSData) {
  if (!Array.isArray(data.providers) || !data.providers.length) throw new Error("朗讀語音設定格式不正確。");
  const writable = can("settings.write");
  const panel = element("section", "panel");
  panel.append(panelHeading("朗讀服務與金鑰", "金鑰加密儲存。使用者可在閱讀視窗選擇已設定的服務與音色。"));
  if (!data.encryption_ready) {
    panel.append(element("p", "form-error", "請先在伺服器設定 VIDORA_KEY_ENCRYPTION_KEY，即可由後台儲存金鑰。"));
  }
  const form = element("form", "retention-form");
  const fields = element("div", "form-fields");
  for (const item of data.providers) {
    const block = element("div");
    const source = item.source === "database" ? "資料庫（加密）" : item.source === "environment" ? "環境變數" : "";
    const status = [item.configured ? "已設定" : "未設定", source];
    if (item.fingerprint) status.push(`指紋 ${item.fingerprint}`);
    block.append(element("h3", "", item.label), element("p", "panel-copy", status.filter(Boolean).join("｜")));
    if (item.error) block.append(element("p", "form-error", item.error));
    const key = inputField(`${item.id}_key`, `${item.label} API 金鑰`, "", {
      type: "password", maxLength: 512, autoComplete: "new-password",
      placeholder: item.configured ? "留空以保留現有金鑰" : "貼上 API 金鑰",
      disabled: !writable || !data.encryption_ready,
    });
    block.append(key.node);
    if (item.stored) {
      const label = item.environment_configured ? "清除已儲存的金鑰，改用環境變數" : "清除已儲存的金鑰";
      const clear = checkboxField(`clear_${item.id}`, label, false, !writable);
      clear.input.addEventListener("change", () => {
        key.input.disabled = !writable || !data.encryption_ready || clear.input.checked;
      });
      block.append(clear.node);
    }
    fields.append(block);
  }
  const save = element("button", "button primary", "儲存朗讀語音設定");
  save.type = "submit";
  save.disabled = !writable;
  const actions = element("div", "form-actions");
  actions.append(save);
  form.append(fields, actions);
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (save.disabled || !form.reportValidity()) return;
    const inputs = new FormData(form);
    const body: Record<string, string | boolean> = {};
    for (const item of data.providers) {
      const key = inputs.get(`${item.id}_key`);
      if (inputs.has(`clear_${item.id}`)) body[`clear_${item.id}`] = true;
      else if (typeof key === "string" && key.trim()) body[`${item.id}_key`] = key.trim();
    }
    if (!Object.keys(body).length) return;
    const enabledFields = Array.from(form.querySelectorAll<HTMLInputElement>("input:enabled"));
    for (const field of enabledFields) field.disabled = true;
    try {
      await runAction(save, {
        path: "/api/admin/reading-tts", method: "PUT", body,
        success: "朗讀語音設定已儲存。",
        after: () => form.reset(),
      });
    } finally {
      for (const field of enabledFields) field.disabled = false;
    }
  });
  panel.append(form);
  return panel;
}

function renderRetention(data: AdminRetentionData) {
  for (const key of ["usage_days", "error_days", "audit_days"] as const) if (!Number.isInteger(data[key])) throw new Error("資料保留政策格式不正確。");
  adminState.retentionDirty = false;
  const root = element("div", "retention-layout");
  const panel = element("section", "panel");
  panel.append(panelHeading("紀錄保留期限", "期限以天計算；超過期限的紀錄會在維護時清理"));
  const form = element("form", "retention-form");
  const fields = element("div", "form-fields");
  const controls: Record<string, AdminFormControl> = {};
  const minAudit = Math.max(30, Number(data.minimum_audit_days) || 30);
  ([["usage_days", "AI 使用紀錄", 7, "7–3,650 天；不會清除每月請求額度計數器。"], ["error_days", "服務錯誤紀錄", 7, "7–3,650 天，包含已處理與未處理的錯誤。"], ["audit_days", "管理稽核紀錄", minAudit, `至少保留 ${number(minAudit)} 天，最多 3,650 天。`]] as [keyof AdminRetentionData, string, number, string][]).forEach(([key, label, minimum, help]) => {
    const field = inputField(key, `${label}（天）`, data[key], { type: "number", min: minimum, max: 3650, step: 1, required: true, help });
    field.input.id = `retention-${key}`;
    field.node.querySelector<HTMLLabelElement>("label")!.htmlFor = field.input.id;
    controls[key] = field.input;
    fields.append(field.node);
  });
  const error = element("p", "form-error");
  error.hidden = true;
  error.setAttribute("role", "alert");
  const actions = element("div", "form-actions");
  const dirty = element("span", "dirty-label", "有尚未儲存的變更");
  dirty.hidden = true;
  const save = element("button", "button primary", "儲存政策");
  save.type = "submit";
  save.disabled = true;
  actions.append(dirty, save);
  form.append(fields, error, actions);
  const baseline = () => Object.entries(controls).some(([key, input]) => input.value !== String(data[key as keyof AdminRetentionData]));
  form.addEventListener("input", () => {
    adminState.retentionDirty = baseline();
    dirty.hidden = !adminState.retentionDirty;
    save.disabled = !adminState.retentionDirty;
    error.hidden = true;
  });
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (adminState.retentionBusy || !form.reportValidity()) return;
    const body = Object.fromEntries(Object.entries(controls).map(([key, input]) => [key, Number(input.value)] as [string, number]));
    if (Object.values(body).some((value) => !Number.isInteger(value))) return;
    adminState.retentionBusy = true;
    Object.values(controls).forEach((input) => { input.disabled = true; });
    form.setAttribute("aria-busy", "true");
    save.disabled = true;
    try {
      if (!await askConfirm("套用新的紀錄保留政策？", "縮短保留期限後，超過期限的紀錄可能在下一次自動維護被永久刪除。這不影響使用者影片、檔案與每月 AI 額度計數。", "確認套用", false)) return;
      if (!adminState.authorized) return;
      await api("/api/admin/retention", { method: "PUT", body });
      adminState.retentionDirty = false;
      notifyAdmin("資料保留政策已儲存。");
      if (adminState.active === "retention") await loadSection();
    } catch (failure) {
      if (adminState.authorized) { error.textContent = (failure as Error).message; error.hidden = false; }
    } finally {
      adminState.retentionBusy = false;
      Object.values(controls).forEach((input) => { input.disabled = false; });
      form.setAttribute("aria-busy", "false");
      save.disabled = !adminState.retentionDirty;
    }
  });
  panel.append(form);
  const note = element("section", "panel");
  note.append(panelHeading("維護與清理", "自動維護會定期套用已儲存的政策"));
  const content = element("div", "retention-note");
  content.append(element("p", "", `上次清理：${data.last_cleanup_at ? `${utcDate(data.last_cleanup_at)} ${timeLabel()}` : "尚未執行或未提供"}`));
  const list = element("ul");
  ["手動清理使用伺服器上已儲存的期限，不使用未儲存的欄位值。", "清理後無法還原紀錄，請先依需求匯出 CSV。", "保留使用者、影片、檔案與每月 AI 額度計數，不會因清理而重新取得額度。"].forEach((text) => list.append(element("li", "", text)));
  const cleanup = button("立即清理過期紀錄", async (event) => {
    if (adminState.retentionBusy) return;
    if (adminState.retentionDirty) { notifyAdmin("請先儲存政策，或重新整理並放棄變更後再執行清理。", true); return; }
    adminState.retentionBusy = true;
    Object.values(controls).forEach((input) => { input.disabled = true; });
    try {
      await runAction(event.currentTarget as HTMLButtonElement, {
        title: "永久清理過期紀錄？", message: `將依已儲存的政策刪除：\nAI 使用紀錄：${number(data.usage_days)} 天以前\n服務錯誤紀錄：${number(data.error_days)} 天以前\n管理稽核紀錄：${number(data.audit_days)} 天以前\n\n此操作無法還原，不影響影片、檔案或每月 AI 額度。`,
        path: "/api/admin/retention/cleanup", success: (result) => `清理完成：使用 ${number(result.deleted?.usage)} 筆、錯誤 ${number(result.deleted?.errors)} 筆、稽核 ${number(result.deleted?.audit)} 筆。`,
      });
    } finally {
      adminState.retentionBusy = false;
      Object.values(controls).forEach((input) => { input.disabled = false; });
    }
  }, "button danger");
  content.append(list, cleanup);
  note.append(content);
  root.append(panel, note);
  return root;
}

function renderRoles() {
  const root = element("section", "panel");
  root.append(panelHeading("部署授權與權限範圍", "目前角色：" + (ROLE_LABELS[adminState.session?.admin_role!] || "未授權")));
  root.append(table(["角色", "環境變數", "權限範圍"], [
    ["完整管理員", "VIDORA_ADMIN_EMAILS", "全部功能，包括金鑰、系統設定、備份、單價、預算與 CSV 匯出。"],
    ["營運管理", "VIDORA_OPERATOR_EMAILS", "檢視報表；管理一般使用者、工作、錯誤及確認告警。不得修改部署角色、金鑰或系統設定，不能匯出 CSV。"],
    ["唯讀檢視", "VIDORA_VIEWER_EMAILS", "檢視報表與遮蔽紀錄；不得修改資料、確認告警、取得金鑰或匯出 CSV。"],
  ], "管理角色權限矩陣"));
  root.append(element("p", "inline-note", "使用逗號分隔 Google 電子郵件；重複授權依完整管理員 → 營運 → 唯讀優先。修改部署環境並重啟後，每個 API 即時重新判斷角色。角色移除不等於刪除帳號；一般使用者授權仍依允許清單與帳號狀態判斷。"));
  return root;
}

// @ts-expect-error 與 app.ts 的同名函式共存（admin.html 不載入 app.js）
async function bootstrap() {
  $admin<HTMLButtonElement>("#retryAuthButton").disabled = true;
  $admin("#authGate").setAttribute("aria-busy", "true");
  try {
    const session = await api("/api/session");
    adminState.session = session;
    if (!session.authenticated || !session.admin_role || !Array.isArray(session.admin_capabilities)) {
      setAuthGate(session.authenticated ? "目前帳號未獲部署者授予管理角色，請返回工作區或聯絡部署者。" : "請使用部署者授權的 Google 帳號登入。此後台需要管理角色。", session.authenticated ? "需要管理員權限" : "請先登入");
      return;
    }
    adminState.authorized = true;
    adminState.active = currentHash();
    $admin("#adminEmail").textContent = `${ROLE_LABELS[session.admin_role] || "管理角色"} · ${session.email || "已驗證"}`;
    document.querySelectorAll<HTMLElement>("[data-section]").forEach((link) => { link.hidden = !canView(link.dataset.section!); });
    $admin("#authGate").hidden = true;
    $admin("#authGate").setAttribute("aria-busy", "false");
    $admin("#adminShell").hidden = false;
    closeNavigation();
    updateHeading();
    await loadSection();
    const connectParams = new URLSearchParams(window.location.search);
    if (connectParams.get("gdrive") === "connected") notifyAdmin("Google Drive 已連接，可開始備份影片與字幕。");
    const connectError = connectParams.get("gdrive_error");
    if (connectError) notifyAdmin(connectError, true);
  } catch (error) {
    if ((error as AdminRequestError).status !== 401 && (error as AdminRequestError).status !== 403) setAuthGate((error as AdminRequestError).message, "無法驗證管理員權限");
  } finally { $admin<HTMLButtonElement>("#retryAuthButton").disabled = false; }
}

document.querySelectorAll<HTMLElement>("[data-section]").forEach((link) => link.addEventListener("click", (event) => {
  event.preventDefault();
  navigate(link.dataset.section!);
}));
$admin<HTMLButtonElement>("#refreshButton").addEventListener("click", async () => { if (await allowDiscardRetention()) await loadSection(); });
const autoRefreshSelect = $admin<HTMLSelectElement>("#autoRefreshSelect");
autoRefreshSelect.value = String(storedAutoRefreshSeconds());
autoRefreshSelect.addEventListener("change", () => {
  const seconds = Number(autoRefreshSelect.value);
  const chosen = AUTO_REFRESH_SECONDS.includes(seconds) ? seconds : DEFAULT_AUTO_REFRESH_SECONDS;
  autoRefreshSelect.value = String(chosen);
  adminState.autoRefreshMs = chosen * 1000;
  try { window.localStorage.setItem(AUTO_REFRESH_KEY, String(chosen)); } catch (_) { /* The timer still runs without browser storage. */ }
  scheduleAutoRefresh();
});
$admin<HTMLButtonElement>("#createButton").addEventListener("click", () => {
  if (!adminState.authorized || adminState.editor) return;
  if (adminState.active === "users") openUserEditor();
  else if (adminState.active === "keys") openKeyEditor();
  else if (adminState.active === "services") openServiceEditor();
  else if (adminState.active === "pricing" && can("pricing.write")) openPricingEditor();
  else if (adminState.active === "backups" && can("backups.write")) createBackup();
});
$admin<HTMLButtonElement>("#retryAuthButton").addEventListener("click", bootstrap);
$admin("#openNavButton").addEventListener("click", () => {
  $admin("#adminSidebar").inert = false;
  $admin("#mainContent").inert = true;
  document.body.classList.add("nav-open");
  $admin("#navScrim").hidden = false;
  $admin("#openNavButton").setAttribute("aria-expanded", "true");
  $admin("#closeNavButton").focus();
});
$admin("#closeNavButton").addEventListener("click", () => { closeNavigation(); $admin("#openNavButton").focus(); });
$admin("#navScrim").addEventListener("click", closeNavigation);
$admin("#editorForm").addEventListener("submit", saveEditor);
$admin<HTMLButtonElement>("#editorCloseButton").addEventListener("click", requestCloseEditor);
$admin<HTMLButtonElement>("#editorCancelButton").addEventListener("click", requestCloseEditor);
$admin("#editorDialog").addEventListener("cancel", (event) => { event.preventDefault(); requestCloseEditor(); });
$admin("#confirmCancelButton").addEventListener("click", () => settleConfirmation(false));
$admin("#confirmProceedButton").addEventListener("click", () => settleConfirmation(true));
$admin("#confirmDialog").addEventListener("cancel", (event) => { event.preventDefault(); settleConfirmation(false); });
$admin("#detailCloseButton").addEventListener("click", closeDetail);
$admin("#detailDoneButton").addEventListener("click", closeDetail);
$admin("#detailDialog").addEventListener("cancel", (event) => { event.preventDefault(); closeDetail(); });
document.addEventListener("keydown", (event) => {
  if (!document.body.classList.contains("nav-open")) return;
  if (event.key === "Escape") { closeNavigation(); $admin("#openNavButton").focus(); }
  if (event.key === "Tab") {
    const links = [...$admin("#adminSidebar").querySelectorAll<HTMLElement>("a[href], button:not(:disabled)")];
    const first = links[0];
    const last = links[links.length - 1];
    if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
    else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
  }
});
window.matchMedia("(max-width: 760px)").addEventListener("change", closeNavigation);
window.addEventListener("hashchange", () => navigate(currentHash(), true));
window.addEventListener("beforeunload", (event) => {
  if (adminState.retentionDirty || adminState.retentionBusy || adminState.editorBusy || editorDirty()) { event.preventDefault(); event.returnValue = ""; }
});
bootstrap();
