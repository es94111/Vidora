/**
 * Admin session / section-data store (計畫 5.1/5.2, M01/M06/M09/M12/X24).
 *
 * Ownership boundary (§5.1「不用一個萬用 store 混合金鑰表單、報表與還原操作」):
 * this store owns ONLY
 *   - the admin session + capability list (server-issued; UI presentation
 *     only — the Go handlers remain the authorization boundary, 1.4.2),
 *   - nav state + per-section filter/pagination queries,
 *   - the *single* loading owner for the active section's read-only payload.
 *
 * Key/secret forms, restore confirmations and update operations live in
 * their own components' short-lived memory (§5.2 管理員敏感表單, X16) and are
 * never mirrored here.
 *
 * Lazy loading (X24): `loadSection` refuses to fetch anything the role
 * cannot view — sensitive reports are never downloaded and then hidden.
 * Leaving the admin surface, a 401/403, logout or a role downgrade clears
 * every cached payload and bumps the generation so late responses cannot
 * repopulate it (M12).
 *
 * Query races (M06): every load takes a generation token and aborts its
 * predecessor; results are applied only when their token is still current
 * for the requested section — an old query never overwrites a newer one.
 */
import { computed, ref, type ComputedRef, type Ref } from "vue";
import { defineStore } from "pinia";
import { createAdminClient, type AdminClient } from "../api/clients/admin";
import { isApiError, type ApiError } from "../api/errors";
import { createAdminApi, createAdminSessionReader, type AdminApi, type AdminSectionExtra, type AdminSectionResult } from "../features/admin/api";
import {
  can,
  canView,
  isPagedSection,
  resolveSectionId,
  SECTIONS,
  type AdminSectionId,
} from "../features/admin/sections";
import type { AdminSessionInfo } from "../features/admin/types";

export interface AdminPageState {
  filters: Record<string, string>;
  limit: number;
  offset: number;
}

export type AdminLoadStatus = "idle" | "loading" | "ready" | "error";

export interface AdminGate {
  title: string;
  message: string;
  /** Legacy setAuthGate copy (admin.ts:1095-1099). */
  retryable: boolean;
}

export const GATE_UNAUTHENTICATED: AdminGate = {
  title: "請先登入",
  message: "請使用部署者授權的 Google 帳號登入。此後台需要管理角色。",
  retryable: true,
};

export function gateAuthenticatedWithoutRole(): AdminGate {
  return {
    title: "需要管理員權限",
    message: "目前帳號未獲部署者授予管理角色，請返回工作區或聯絡部署者。",
    retryable: true,
  };
}

export function gateUnauthorized(): AdminGate {
  return {
    title: "請先登入",
    message: "登入已失效，請重新使用 Google 帳號登入，再進入管理員後台。",
    retryable: true,
  };
}

export function gateForbidden(): AdminGate {
  return {
    title: "需要管理員權限",
    message: "目前角色無權執行此操作，或部署授權已變更。請重新驗證權限；無法在前台自行提升權限。",
    retryable: true,
  };
}

const DEFAULT_PAGE: AdminPageState = { filters: {}, limit: 25, offset: 0 };

function initialPageState(): Record<string, AdminPageState> {
  const pages: Record<string, AdminPageState> = {};
  for (const section of Object.keys(SECTIONS)) {
    // admin.ts:853-854: paged sections + costs + quality keep filter state.
    if (isPagedSection(section) || section === "costs" || section === "quality") {
      pages[section] = { filters: {}, limit: 25, offset: 0 };
    }
  }
  return pages;
}

/** UI guard flags consumed by the auto-refresh skip rules (M09/X23). */
export interface AdminGuardFlags {
  editorOpen: boolean;
  editorBusy: boolean;
  confirmOpen: boolean;
  formDirty: boolean;
  formBusy: boolean;
  inlineFormsDirty: boolean;
  focusInFormControl: boolean;
}

export interface AdminStoreDeps {
  api: AdminApi;
  readSession: (signal?: AbortSignal) => Promise<AdminSessionInfo>;
  now?: () => number;
}

export const useAdminStore = defineStore("admin", () => {
  let injected: AdminStoreDeps | null = null;

  function deps(): AdminStoreDeps {
    if (!injected) {
      const client: AdminClient = createAdminClient({
        onUnauthorized: () => markUnauthorized(401),
      });
      injected = {
        api: createAdminApi({ client }),
        readSession: createAdminSessionReader(client),
      };
    }
    return injected;
  }

  /** Tests inject a client double before first use (no fetch stubbing needed). */
  function useDeps(next: AdminStoreDeps): void {
    injected = next;
  }

  const session: Ref<AdminSessionInfo | null> = ref(null);
  const gate: Ref<AdminGate | null> = ref(null);
  const authorized = ref(false);
  const booting = ref(false);
  const activeSection: Ref<AdminSectionId> = ref("overview");
  const pages: Ref<Record<string, AdminPageState>> = ref(initialPageState());
  const loadStatus: Ref<AdminLoadStatus> = ref("idle");
  /** Incremented per load start; sub-list fetches drop writes from older epochs (M06). */
  const loadEpoch = ref(0);
  const loadError: Ref<ApiError | null> = ref(null);
  const sectionResult: Ref<AdminSectionResult | null> = ref(null);
  const sectionExtra: Ref<AdminSectionExtra | null> = ref(null);
  const updatedAt: Ref<string | null> = ref(null);
  const pageNotice: Ref<string> = ref("");
  const pageNoticeIsError = ref(false);
  const pendingKeys: Ref<string[]> = ref([]);
  const guards: Ref<AdminGuardFlags> = ref({
    editorOpen: false,
    editorBusy: false,
    confirmOpen: false,
    formDirty: false,
    formBusy: false,
    inlineFormsDirty: false,
    focusInFormControl: false,
  });

  /** Backup polling flag (skips the shared auto-refresh like the legacy). */
  const backupRunning = ref(false);
  /** An update poll loop is active (also skips the shared auto-refresh). */
  const updatePolling = ref(false);

  let generation = 0;
  let controller: AbortController | null = null;
  let detailGeneration = 0;

  const roleLabel = computed(() => {
    const role = session.value?.adminRole ?? "";
    return role === "admin" ? "完整管理員" : role === "operator" ? "營運管理" : role === "viewer" ? "唯讀檢視" : "管理角色";
  });

  const canWrite = computed(() => (capability: string) => can(session.value, capability));
  /** Sidebar visibility follows the capability matrix exactly (admin.ts:3440). */
  const visibleSections: ComputedRef<AdminSectionId[]> = computed(() =>
    (Object.keys(SECTIONS) as AdminSectionId[]).filter((section) => canView(session.value, section)),
  );

  function pageState(section: string): AdminPageState {
    return pages.value[section] ?? DEFAULT_PAGE;
  }

  function nextDetailGeneration(): number {
    detailGeneration += 1;
    return detailGeneration;
  }

  function currentDetailGeneration(): number {
    return detailGeneration;
  }

  function showNotice(message: string, isError = false): void {
    pageNotice.value = message;
    pageNoticeIsError.value = isError;
  }

  function beginAction(key: string): boolean {
    if (!authorized.value || pendingKeys.value.includes(key)) return false;
    pendingKeys.value = [...pendingKeys.value, key];
    return true;
  }

  function endAction(key: string): void {
    pendingKeys.value = pendingKeys.value.filter((item) => item !== key);
  }

  function isPending(key: string): boolean {
    return pendingKeys.value.includes(key);
  }

  /** M12: drop cached payloads and invalidate every in-flight write-back. */
  function clearSensitiveState(): void {
    generation += 1;
    controller?.abort();
    controller = null;
    detailGeneration += 1;
    sectionResult.value = null;
    sectionExtra.value = null;
    loadError.value = null;
    updatedAt.value = null;
    pageNotice.value = "";
    pendingKeys.value = [];
    backupRunning.value = false;
    updatePolling.value = false;
  }

  /** admin.ts:1082-1099 setAuthGate — auth loss clears everything visible. */
  function setGate(next: AdminGate): void {
    authorized.value = false;
    clearSensitiveState();
    gate.value = next;
    loadStatus.value = "idle";
  }

  /** A07/A10: 401 clears; 403 reports once; neither ever resends (X29). */
  function markUnauthorized(status: number): void {
    if (status === 401) {
      session.value = null;
      setGate(gateUnauthorized());
    } else if (status === 403) {
      setGate(gateForbidden());
    }
  }

  function logoutLocal(): void {
    session.value = null;
    setGate(GATE_UNAUTHENTICATED);
  }

  /** admin.ts:3421-3453 bootstrap — /api/session is the verdict. */
  async function boot(): Promise<boolean> {
    booting.value = true;
    try {
      const info = await deps().readSession();
      session.value = info;
      if (!info.authenticated || !info.adminRole || info.adminCapabilities.length === 0) {
        setGate(info.authenticated ? gateAuthenticatedWithoutRole() : GATE_UNAUTHENTICATED);
        return false;
      }
      authorized.value = true;
      gate.value = null;
      activeSection.value = resolveSectionId(window.location.hash, info);
      return true;
    } catch (cause) {
      if (isApiError(cause) && cause.kind === "http" && (cause.status === 401 || cause.status === 403)) {
        markUnauthorized(cause.status);
      } else if (!isApiError(cause) || cause.kind !== "cancelled") {
        setGate({
          title: "無法驗證管理員權限",
          message: isApiError(cause) ? cause.message : "無法連線到 Vidora，請檢查網路後重試。",
          retryable: true,
        });
      }
      return false;
    } finally {
      booting.value = false;
    }
  }

  function setActiveSection(section: AdminSectionId): void {
    activeSection.value = section;
  }

  function setFilters(section: string, filters: Record<string, string>): void {
    const page = pages.value[section];
    if (!page) return;
    pages.value = {
      ...pages.value,
      [section]: { ...page, filters: { ...filters }, offset: 0 },
    };
  }

  function resetFilters(section: string): void {
    const page = pages.value[section];
    if (!page) return;
    pages.value = {
      ...pages.value,
      [section]: { ...page, filters: {}, offset: 0 },
    };
  }

  function setPageSize(section: string, limit: number): void {
    const page = pages.value[section];
    if (!page) return;
    pages.value = { ...pages.value, [section]: { ...page, limit, offset: 0 } };
  }

  function setOffset(section: string, offset: number): void {
    const page = pages.value[section];
    if (!page) return;
    pages.value = { ...pages.value, [section]: { ...page, offset: Math.max(0, offset) } };
  }

  /**
   * The single data owner for section reads (G13): one generation token per
   * load, the previous request aborted, and results compared before write
   * back (M06). Never fetches a section the role cannot view (X24).
   */
  async function loadSection(section: AdminSectionId = activeSection.value): Promise<void> {
    if (!authorized.value) return;
    if (!canView(session.value, section)) return;
    const run = ++generation;
    loadEpoch.value += 1;
    controller?.abort();
    const current = new AbortController();
    controller = current;
    loadStatus.value = "loading";
    loadError.value = null;
    showNotice("");
    try {
      const api = deps().api;
      const page = pages.value[section];
      const query = page
        ? { filters: page.filters, ...(isPagedSection(section) ? { limit: page.limit, offset: page.offset } : {}) }
        : {};
      const usageGrouped = section === "usage" && page ? { ...query, group: "video" } : query;
      const requestQuery = section === "usage" ? usageGrouped : query;
      const result = await api.readSection(section, requestQuery, current.signal);
      let extra: AdminSectionExtra | null = null;
      if (section === "users" && session.value?.adminRole === "admin") {
        extra = await api.readSectionExtra("users", current.signal);
      } else if (section === "services") {
        extra = await api.readSectionExtra("services", current.signal);
      }
      if (run !== generation || section !== activeSection.value || !authorized.value) return;
      // Overflow page (admin.ts:1350-1354): clamp to the last real page and reload.
      if ("data" in result && result.data && "offset" in result.data && "items" in result.data) {
        const list = result.data;
        if (list.total > 0 && list.offset >= list.total && page) {
          const clamped = Math.floor((list.total - 1) / list.limit) * list.limit;
          pages.value = { ...pages.value, [section]: { ...page, offset: clamped } };
          return loadSection(section);
        }
      }
      sectionResult.value = result;
      sectionExtra.value = extra;
      if (section === "backups" && "data" in result && result.data && "items" in result.data) {
        backupRunning.value = result.data.running === true
          || result.data.items.some((item: { status: string }) => item.status === "running");
      }
      loadStatus.value = "ready";
      updatedAt.value = new Date().toISOString();
    } catch (cause) {
      if (isApiError(cause) && cause.kind === "cancelled") return;
      if (run !== generation || !authorized.value) return;
      loadStatus.value = "error";
      loadError.value = isApiError(cause) ? cause : null;
    }
  }

  /** Manual 重新整理 — same single owner, same generation rules. */
  async function refresh(): Promise<void> {
    await loadSection(activeSection.value);
  }

  return {
    session,
    gate,
    authorized,
    booting,
    activeSection,
    pages,
    loadStatus,
    loadError,
    loadEpoch,
    sectionResult,
    sectionExtra,
    updatedAt,
    pageNotice,
    pageNoticeIsError,
    pendingKeys,
    guards,
    backupRunning,
    updatePolling,
    roleLabel,
    canWrite,
    visibleSections,
    pageState,
    nextDetailGeneration,
    currentDetailGeneration,
    showNotice,
    beginAction,
    endAction,
    isPending,
    clearSensitiveState,
    setGate,
    markUnauthorized,
    logoutLocal,
    boot,
    setActiveSection,
    setFilters,
    resetFilters,
    setPageSize,
    setOffset,
    loadSection,
    refresh,
    useDeps,
  };
});
