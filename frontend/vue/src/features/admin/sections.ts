/**
 * Admin section registry + role capability matrix (M01, X24).
 *
 * Copy and structure follow static/admin.html + admin.ts:753-831 verbatim:
 * section titles/eyebrows/descriptions, the sidebar's group order, filter
 * specs, and the `can` / `canView` / `canManageUser` predicates. UI
 * visibility is presentation only — every API call is still authorized by
 * the Go handlers (1.4.2); these predicates decide what is *shown* and,
 * just as importantly, what is *loaded* (X24: sensitive data is never
 * fetched up-front and hidden afterwards).
 */
import type { AdminSessionInfo, AdminUserRow } from "./types";

export type AdminSectionId =
  | "overview"
  | "users"
  | "roles"
  | "jobs"
  | "activity"
  | "services"
  | "keys"
  | "web-search"
  | "usage"
  | "costs"
  | "quality"
  | "pricing"
  | "budgets"
  | "alerts"
  | "backups"
  | "google-drive"
  | "errors"
  | "feedback"
  | "audit"
  | "health"
  | "updates"
  | "login-rate-limit"
  | "api-rate-limits"
  | "retention";

export interface AdminSectionSpec {
  title: string;
  eyebrow: string;
  description: string;
  create?: string;
  export?: boolean;
}

/** admin.ts:753-782 SECTIONS. */
export const SECTIONS: Record<AdminSectionId, AdminSectionSpec> = {
  overview: { title: "總覽", eyebrow: "WORKSPACE AT A GLANCE", description: "掌握使用者、AI 請求與背景工作的實際狀態。所有數據來自此工作區。" },
  users: { title: "使用者管理", eyebrow: "PEOPLE & ACCESS", description: "管理登入授權與每月 AI 請求額度。停用帳號不會刪除既有影片與檔案。", create: "新增使用者" },
  services: { title: "AI 服務管理", eyebrow: "YOUR AI INFRASTRUCTURE", description: "管理對話與語音轉錄服務，為每種類型選擇一個預設服務，並設定各自的重試與 RPM／TPM／RPD 呼叫限制；可指定備援服務，主服務無法使用時自動切換。", create: "新增 AI 服務" },
  keys: { title: "AI 金鑰管理", eyebrow: "SECRETS, KEPT SECRET", description: "集中管理加密金鑰與服務綁定。只顯示遮罩與指紋，不提供金鑰回讀。", create: "新增 AI 金鑰" },
  activity: { title: "使用者活動紀錄", eyebrow: "WATCH, SIGN IN & ASK", description: "查看最近 90 天的觀看、登入與 AI 使用紀錄；僅完整管理員可存取。", export: true },
  usage: { title: "AI 使用紀錄", eyebrow: "REQUESTS & UTILIZATION", description: "追蹤請求結果、模型、耗時與可取得的 Token 數量，不記錄提示詞或模型回答。", export: true },
  errors: { title: "服務錯誤紀錄", eyebrow: "ISSUES TO INVESTIGATE", description: "集中檢查 AI、背景工作與 HTTP 錯誤；確認排除後可標記為已處理。", export: true },
  feedback: { title: "問題回報", eyebrow: "USER-REPORTED PROBLEMS", description: "檢視使用者主動提交的問題描述與選擇附上的影片內容。" },
  audit: { title: "管理稽核紀錄", eyebrow: "AN ACCOUNTABLE WORKSPACE", description: "檢視管理員操作的執行者、時間與變更摘要。稽核紀錄唯讀，匯出操作亦會被記錄。", export: true },
  jobs: { title: "處理工作", eyebrow: "CROSS-WORKSPACE OPERATIONS", description: "檢視所有使用者的背景工作與處理日誌，可取消進行中的工作或重試失敗的工作。" },
  health: { title: "系統健康", eyebrow: "LOCAL SYSTEM READINESS", description: "檢查本機設定、儲存空間與必要相依項目。此處不是外部 AI 服務的即時健康探測。" },
  updates: { title: "系統更新", eyebrow: "UPDATE WITHOUT A SERVER LOGIN", description: "由完整管理員檢查並更新 Vidora Docker 映像，保留資料卷與設定，並追蹤重啟結果。" },
  retention: { title: "資料保留政策", eyebrow: "KEEP ONLY WHAT YOU NEED", description: "設定紀錄保留期限，讓系統定期維護；必要時也可手動執行清理。" },
  "login-rate-limit": { title: "登入限流", eyebrow: "LOGIN ADMISSION CONTROL", description: "全站登入與 OAuth callback 保護；僅完整管理員可設定，不影響訪客分享的獨立限流。" },
  "api-rate-limits": { title: "API 限流", eyebrow: "EXPENSIVE ENDPOINTS, BOUNDED", description: "限制 Ask AI、影片上傳、網址匯入與管理端點的請求頻率與並行數；超限回傳 429 與 Retry-After。" },
  "web-search": { title: "網路搜尋", eyebrow: "LIVE SOURCES, YOUR KEYS", description: "設定 Ask AI 使用的搜尋供應商與加密金鑰；資料庫金鑰優先於環境變數，只顯示指紋不回讀。" },
  roles: { title: "管理角色", eyebrow: "LEAST PRIVILEGE BY DESIGN", description: "管理角色僅能由部署環境授予。每次 API 都重新驗證權限，無法在網頁自行升級。" },
  alerts: { title: "異常通知", eyebrow: "KNOW BEFORE IT ESCALATES", description: "集中追蹤失敗率、卡住工作、請求配額及預算警示；可啟用自訂 HTTPS Webhook。" },
  backups: { title: "備份與復原", eyebrow: "RECOVERY WITH CONFIDENCE", description: "排程資料庫與本機媒體備份，支援備份檔上傳、驗證、下載與安全還原。", create: "立即備份" },
  "google-drive": { title: "Google Drive 備份", eyebrow: "VIDEOS, OFF-SITE", description: "連接 Google 帳號，每部影片各自備份到一個資料夾，內含影片原檔與字幕檔。" },
  costs: { title: "AI 成本報表", eyebrow: "ESTIMATES, NOT INVOICES", description: "依請求當下單價與供應商回報 Token 估算 USD。未知成本不當作零，預算只告警、不阻擋。" },
  quality: { title: "服務品質分析", eyebrow: "MEASURE WHAT MATTERS", description: "比較各服務／模型的成功率、平均與 P95 延遲。排除尚未完成及被配額阻擋的請求。" },
  pricing: { title: "模型單價", eyebrow: "TRANSPARENT TOKEN PRICING", description: "手動單價優先；未匹配時使用自動同步的 models.dev 價格目錄。變更不會追溯重算歷史請求。", create: "新增模型單價" },
  budgets: { title: "月預算", eyebrow: "WARN, NEVER BLOCK", description: "設定全站與每使用者的 UTC 月預算及警示比例；僅供估算警示，不取代原有請求次數配額。" },
};

/** admin.ts:785 SECTION_CAPABILITIES. */
export const SECTION_CAPABILITIES: Record<string, string> = {
  "login-rate-limit": "settings.read",
  feedback: "feedback.read",
  "api-rate-limits": "settings.read",
  "web-search": "settings.read",
  retention: "settings.read",
  "google-drive": "settings.read",
  pricing: "pricing.read",
  budgets: "budgets.read",
  roles: "users.read",
};

/** admin.ts:784 ROLE_LABELS. */
export const ROLE_LABELS: Record<string, string> = {
  admin: "完整管理員",
  operator: "營運管理",
  viewer: "唯讀檢視",
};

/** admin.ts:787 — capability check against the server-issued list. */
export function can(session: AdminSessionInfo | null, capability: string): boolean {
  return session?.adminCapabilities.includes(capability) === true;
}

/** admin.ts:788-791 — activity is full-admin + exports.read only (M07). */
export function canView(session: AdminSessionInfo | null, section: string): boolean {
  if (session?.authenticated !== true) return false;
  if (section === "activity") {
    return session?.authenticated === true && session?.adminRole === "admin" && can(session, "exports.read");
  }
  return can(session, SECTION_CAPABILITIES[section] || `${section}.read`);
}

/** admin.ts:792 — operators manage non-staff users only; staff rows stay read-only. */
export function canManageUser(session: AdminSessionInfo | null, user: Pick<AdminUserRow, "adminRole" | "isAdmin">): boolean {
  return can(session, "users.write") && (session?.adminRole === "admin" || (!user.adminRole && !user.isAdmin));
}

/** admin.ts:793. */
export const LIST_SECTIONS: ReadonlySet<string> = new Set([
  "users", "services", "keys", "usage", "activity", "errors", "feedback", "audit", "jobs", "alerts", "backups", "pricing",
]);

/** Sections whose list is paged with limit/offset + the legacy query params. */
export function isPagedSection(section: string): boolean {
  return LIST_SECTIONS.has(section);
}

export interface AdminFilterSpec {
  key: string;
  label: string;
  placeholder?: string;
  type?: string;
  choices?: [string, string][];
}

/** admin.ts:794-831 FILTERS (verbatim labels/placeholders). */
export const FILTERS: Record<string, AdminFilterSpec[]> = {
  users: [
    { key: "q", label: "搜尋使用者", placeholder: "電子郵件或顯示名稱", type: "search" },
    { key: "membership_role", label: "會員身分", choices: [["", "所有會員身分"], ["admin", "管理員"], ["user", "使用者"], ["guest", "訪客"]] },
    { key: "enabled", label: "帳號狀態", choices: [["", "所有狀態"], ["1", "已啟用"], ["0", "已停用"]] },
  ],
  services: [], keys: [], backups: [], pricing: [],
  activity: [
    { key: "type", label: "活動類型", choices: [["", "全部活動"], ["watch", "觀看紀錄"], ["login", "登入紀錄"], ["ai", "AI 使用紀錄"]] },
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
    { key: "owner", label: "使用者", placeholder: "電子郵件", type: "text" },
    { key: "video_id", label: "影片 ID", placeholder: "完整影片 ID", type: "text" },
    { key: "kind", label: "服務類型", choices: [["", "所有類型"], ["chat", "對話"], ["transcription", "語音轉錄"]] },
    { key: "status", label: "請求狀態", choices: [["", "所有狀態"], ["running", "進行中"], ["success", "成功"], ["error", "失敗"], ["blocked", "已阻擋"]] },
    { key: "from", label: "起始日期（UTC）", type: "date" }, { key: "to", label: "結束日期（UTC）", type: "date" },
  ],
  errors: [
    { key: "q", label: "搜尋錯誤", placeholder: "錯誤摘要或操作關鍵字", type: "search" },
    { key: "owner", label: "使用者", placeholder: "電子郵件", type: "text" },
    { key: "source", label: "錯誤來源", choices: [["", "所有來源"], ["ai", "AI 請求"], ["job", "背景工作"], ["http", "HTTP"]] },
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

/** static/admin.html sidebar: group headers + items in display order. */
export interface AdminNavGroup {
  label: string;
  sections: AdminSectionId[];
}

export const NAV_GROUPS: AdminNavGroup[] = [
  {
    label: "工作區",
    sections: ["overview", "users", "roles", "jobs", "activity"],
  },
  {
    label: "AI 平台",
    sections: ["services", "keys", "web-search", "usage", "costs", "quality", "pricing", "budgets"],
  },
  {
    label: "營運與治理",
    sections: ["alerts", "backups", "google-drive", "errors", "feedback", "audit", "health", "updates", "login-rate-limit", "api-rate-limits", "retention"],
  },
];

/** Sidebar icon glyphs (static/admin.html nav-icon, aria-hidden). */
export const NAV_ICONS: Record<AdminSectionId, string> = {
  overview: "◫",
  users: "◎",
  roles: "◇",
  jobs: "↻",
  activity: "◷",
  services: "✳",
  keys: "⚿",
  "web-search": "⌕",
  usage: "▥",
  costs: "＄",
  quality: "∿",
  pricing: "≍",
  budgets: "◴",
  alerts: "♧",
  backups: "▣",
  "google-drive": "☁",
  errors: "!",
  feedback: "✉",
  audit: "≡",
  health: "♡",
  updates: "↑",
  "login-rate-limit": "◷",
  "api-rate-limits": "⏱",
  retention: "◷",
};

const SECTION_IDS: ReadonlySet<string> = new Set(Object.keys(SECTIONS));

export function isSectionId(value: string): value is AdminSectionId {
  return SECTION_IDS.has(value);
}

/** admin.ts:1195-1198 currentHash — unknown/hidden hashes fall back to overview. */
export function resolveSectionId(hash: string, session: AdminSessionInfo | null): AdminSectionId {
  const name = hash.replace(/^#/, "");
  return isSectionId(name) && canView(session, name) ? name : "overview";
}

/** Legacy per-section query builder (admin.ts:1280-1292 queryFor). */
export function buildSectionQuery(
  section: string,
  filters: Record<string, string>,
  pagination: { limit: number; offset: number } | null,
): string {
  const params = new URLSearchParams();
  for (const { key } of FILTERS[section] || []) {
    const value = String(filters[key] ?? "").trim();
    if (value) params.set(key, value);
  }
  // Exports stay one row per request, so the group param is only added for the list.
  if (pagination && section === "usage") params.set("group", "video");
  if (pagination) {
    params.set("limit", String(pagination.limit));
    params.set("offset", String(pagination.offset));
  }
  return params.toString();
}

/** admin.ts:1655-1659 — CSV links carry the applied filters but no pagination. */
export function exportCsvUrl(section: string, filters: Record<string, string>): string {
  const query = buildSectionQuery(section, filters, null);
  return `/api/admin/export/${section}${query ? `?${query}` : ""}`;
}

/** admin.ts:1523-1525 / :1531-1534 filter validation copy. */
export function validateFilterRange(section: string, values: Record<string, string>): string | null {
  const start = String(values.start ?? "").trim();
  const end = String(values.end ?? "").trim();
  if (section === "quality" && start && end && start >= end) {
    return "品質分析起日須早於不含當日的結束日期，最多 93 天。";
  }
  const from = String(values.from ?? "").trim();
  const to = String(values.to ?? "").trim();
  if (from && to && from > to) {
    return "起始日期不能晚於結束日期。日期範圍以 UTC 計算，包含起訖兩日。";
  }
  return null;
}
