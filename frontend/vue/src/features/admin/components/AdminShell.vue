<script setup lang="ts">
/**
 * AdminShell — the admin page host (§5.1 AdminShell + per-feature tabs).
 *
 * Structure mirrors static/admin.html: auth gate → sidebar + topbar + page
 * heading (重新整理 / 自動重新整理 / 新增) + section host + footer, with the
 * confirm/detail dialogs and one toast region.
 *
 * Cross-cutting rules wired here:
 * - capability-lazy tabs (X24/M01): the sidebar lists only `canView`
 *   sections and `loadSection` never fetches the others;
 * - refresh protection (M09/X23): the auto-refresh poller consults the
 *   shared skip rules, and manual 重新整理 / tab changes ask the active
 *   panel's `discardGuard` first (dirty editors/forms survive);
 * - timezone switching is blocked while editing (U03, admin.ts:1001-1008)
 *   with the legacy notice copy, and a completed switch reloads the section;
 * - beforeunload warns while an editor/save holds unsaved input
 *   (admin.ts:3512-3515).
 */
import { computed, onBeforeUnmount, onMounted, provide, ref, shallowRef, type ComputedRef, type Ref, type ShallowRef } from "vue";
import { useAdminStore } from "../../../stores/admin";
import { decodeAppVersionInfo } from "../../../core/dto";
import { useTimezone } from "../../../composables/useTimezone";
import { useToast } from "../../../composables/useToast";
import ThemeToggle from "../../../components/ThemeToggle.vue";
import TimezoneToggle from "../../../components/TimezoneToggle.vue";
import BaseToast from "../../../components/BaseToast.vue";
import AdminConfirmHost from "./AdminConfirmHost.vue";
import AdminDetailHost from "./AdminDetailHost.vue";
import {
  createConfirmController,
  createDetailController,
  ADMIN_UI_KEY,
  type AdminUiBundle,
} from "../ui";
import type { AdminPanelExpose } from "../panel";
import { createAdminApi, createAdminSessionReader } from "../api";
import { createAdminClient } from "../../../api/clients/admin";
import {
  NAV_GROUPS,
  NAV_ICONS,
  ROLE_LABELS,
  SECTIONS,
  can,
  canView,
  resolveSectionId,
  type AdminSectionId,
} from "../sections";
import { readAutoRefreshSeconds, writeAutoRefreshSeconds } from "../refresh";
import { useAdminAutoRefresh } from "../useAdminAutoRefresh";
import OverviewPanel from "./panels/OverviewPanel.vue";
import UsersPanel from "./panels/UsersPanel.vue";
import RolesPanel from "./panels/RolesPanel.vue";
import JobsPanel from "./panels/JobsPanel.vue";
import ActivityPanel from "./panels/ActivityPanel.vue";
import ServicesPanel from "./panels/ServicesPanel.vue";
import KeysPanel from "./panels/KeysPanel.vue";
import WebSearchPanel from "./panels/WebSearchPanel.vue";
import UsagePanel from "./panels/UsagePanel.vue";
import PricingPanel from "./panels/PricingPanel.vue";
import ReportsPanel from "./panels/ReportsPanel.vue";
import AlertsPanel from "./panels/AlertsPanel.vue";
import BackupsPanel from "./panels/BackupsPanel.vue";
import GoogleDrivePanel from "./panels/GoogleDrivePanel.vue";
import ErrorsPanel from "./panels/ErrorsPanel.vue";
import FeedbackPanel from "./panels/FeedbackPanel.vue";
import AuditPanel from "./panels/AuditPanel.vue";
import HealthPanel from "./panels/HealthPanel.vue";
import UpdatesPanel from "./panels/UpdatesPanel.vue";
import LoginRateLimitPanel from "./panels/LoginRateLimitPanel.vue";
import ApiRateLimitsPanel from "./panels/ApiRateLimitsPanel.vue";
import RetentionPanel from "./panels/RetentionPanel.vue";

const store = useAdminStore();
const time = useTimezone();
const toast = useToast();

const clock = {
  format: (value: unknown) => time.format(value),
  label: () => time.label.value,
};

const confirmController = createConfirmController();
const detailController = createDetailController();

const client = createAdminClient({
  onUnauthorized: () => store.markUnauthorized(401),
});

const uiBundle: AdminUiBundle = {
  api: createAdminApi({ client }),
  clock,
  confirm: confirmController,
  detail: detailController,
};

store.useDeps({
  api: uiBundle.api,
  readSession: createAdminSessionReader(client),
});

// Panels receive the shared UI bundle by injection (never per-instance
// `<script setup>` singletons — Vue 陷阱: top-level state is per-instance).
provide(ADMIN_UI_KEY, uiBundle);

const panelRef: Ref<AdminPanelExpose | null> = ref(null);
const activePanel: ShallowRef<Record<string, unknown>> = shallowRef(OverviewPanel);

const PANELS: Record<AdminSectionId, Record<string, unknown>> = {
  overview: OverviewPanel,
  users: UsersPanel,
  roles: RolesPanel,
  jobs: JobsPanel,
  activity: ActivityPanel,
  services: ServicesPanel,
  keys: KeysPanel,
  "web-search": WebSearchPanel,
  usage: UsagePanel,
  pricing: PricingPanel,
  costs: ReportsPanel,
  quality: ReportsPanel,
  budgets: ReportsPanel,
  alerts: AlertsPanel,
  backups: BackupsPanel,
  "google-drive": GoogleDrivePanel,
  errors: ErrorsPanel,
  feedback: FeedbackPanel,
  audit: AuditPanel,
  health: HealthPanel,
  updates: UpdatesPanel,
  "login-rate-limit": LoginRateLimitPanel,
  "api-rate-limits": ApiRateLimitsPanel,
  retention: RetentionPanel,
};

const reportProps: ComputedRef<Record<string, unknown>> = computed(() =>
  (store.activeSection === "costs" || store.activeSection === "quality" || store.activeSection === "budgets")
    ? { kind: store.activeSection }
    : {});

const activeTitle: ComputedRef<string> = computed(() => SECTIONS[store.activeSection]?.title ?? "管理控制台");
const activeSpec = computed(() => SECTIONS[store.activeSection]);

const identity: ComputedRef<string> = computed(() => {
  const session = store.session;
  return `${ROLE_LABELS[session?.adminRole ?? ""] || "管理角色"} · ${session?.email || "已驗證"}`;
});

const appVersion = ref("載入中…");
let appVersionController: AbortController | null = null;
let appShellDisposed = false;

async function loadAppVersion(): Promise<void> {
  const controller = new AbortController();
  appVersionController = controller;
  const timeout = window.setTimeout(() => controller.abort(), 5_000);
  try {
    const response = await fetch("/api/app-version", {
      credentials: "same-origin",
      cache: "no-store",
      redirect: "error",
      headers: { Accept: "application/json" },
      signal: controller.signal,
    });
    if (!response.ok) throw new Error("Version unavailable");
    const build = decodeAppVersionInfo(await response.json());
    if (!build) throw new Error("Invalid version");
    if (!appShellDisposed) appVersion.value = build.version;
  } catch {
    if (!appShellDisposed) appVersion.value = "無法取得";
  } finally {
    window.clearTimeout(timeout);
    if (appVersionController === controller) appVersionController = null;
  }
}

/* ── auto refresh (M09/X23) ──────────────────────────────────────────── */

const autoRefreshSeconds = ref(readAutoRefreshSeconds());

const blockState = computed(() => ({
  editorOpen: store.guards.editorOpen,
  editorBusy: store.guards.editorBusy,
  confirmOpen: store.guards.confirmOpen || confirmController.request.value !== null,
  pendingCount: store.pendingKeys.length,
  formDirty: store.guards.formDirty,
  formBusy: store.guards.formBusy,
  hidden: typeof document !== "undefined" ? document.hidden : false,
  loadInFlight: store.loadStatus === "loading",
  updatePolling: store.updatePolling,
  backupRunning: store.backupRunning && store.activeSection === "backups",
  inlineFormsDirty: store.guards.inlineFormsDirty,
  focusInFormControl: store.guards.focusInFormControl,
}));

const autoRefresh = useAdminAutoRefresh({
  blockState,
  seconds: computed(() => autoRefreshSeconds.value),
  refresh: () => store.refresh(),
  onError: (error: unknown) => {
    store.showNotice(error instanceof Error ? error.message : "自動重新整理失敗。", true);
  },
});

function onAutoRefreshChange(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLSelectElement)) return;
  const seconds = Number(target.value);
  autoRefreshSeconds.value = writeAutoRefreshSeconds(seconds) ? seconds : autoRefreshSeconds.value;
  autoRefresh.rearm();
}

/* ── navigation + refresh with dirty guards ───────────────────────────── */

async function allowedToLeave(): Promise<boolean> {
  const guard = panelRef.value?.discardGuard;
  if (!guard) return true;
  return guard();
}

async function navigate(section: AdminSectionId, fromHistory = false): Promise<void> {
  if (!store.authorized) return;
  if (!canView(store.session, section)) return;
  if (section === store.activeSection && !fromHistory) return;
  if (!(await allowedToLeave())) {
    if (fromHistory) window.history.replaceState(null, "", `#${store.activeSection}`);
    return;
  }
  detailController.close();
  store.setActiveSection(section);
  if (!fromHistory) window.history.pushState(null, "", `#${section}`);
  activePanel.value = PANELS[section] ?? OverviewPanel;
  await store.loadSection(section);
}

async function manualRefresh(): Promise<void> {
  if (store.guards.formDirty || store.guards.formBusy) {
    const accepted = await confirmController.confirm(
      "放棄尚未儲存的保留政策？",
      "目前輸入的保留天數尚未儲存，離開或重新整理後將捨棄這些變更。",
      "放棄變更",
    );
    if (!accepted) return;
    store.guards.formDirty = false;
  } else if (!(await allowedToLeave())) {
    return;
  }
  detailController.close();
  await store.refresh();
}

function onCreate(): void {
  if (!store.authorized || store.guards.editorOpen) return;
  panelRef.value?.create?.();
}

function onHashChange(): void {
  void navigate(resolveSectionId(window.location.hash, store.session), true);
}

/* ── lifecycle ───────────────────────────────────────────────────────── */

let unregisterTimezoneGuard: (() => void) | null = null;

function onBeforeUnload(event: BeforeUnloadEvent): void {
  if (store.guards.formDirty || store.guards.formBusy || store.guards.editorBusy) {
    event.preventDefault();
    event.returnValue = "";
  }
}

onMounted(async () => {
  window.addEventListener("hashchange", onHashChange);
  window.addEventListener("beforeunload", onBeforeUnload);
  unregisterTimezoneGuard = time.registerChangeGuard(() => {
    // U03 / admin.ts:1001-1008: editing blocks the display-zone switch.
    if (store.guards.editorOpen || store.guards.editorBusy
      || confirmController.request.value !== null || store.pendingKeys.length > 0
      || store.guards.formDirty || store.guards.formBusy) {
      toast.show("error", "請先完成目前的編輯或操作，再切換顯示時區。");
      return false;
    }
    return true;
  });
  const ok = await store.boot();
  if (!ok) return;
  void loadAppVersion();
  activePanel.value = PANELS[store.activeSection] ?? OverviewPanel;
  await store.loadSection();
  // Legacy bootstrap notices for the Google OAuth return (admin.ts:3454-3457).
  const connectParams = new URLSearchParams(window.location.search);
  if (connectParams.get("gdrive") === "connected") {
    store.showNotice("Google Drive 已連接，可開始備份影片與字幕。");
  }
  const connectError = connectParams.get("gdrive_error");
  if (connectError) store.showNotice(connectError, true);
});

onBeforeUnmount(() => {
  appShellDisposed = true;
  appVersionController?.abort();
  appVersionController = null;
  window.removeEventListener("hashchange", onHashChange);
  window.removeEventListener("beforeunload", onBeforeUnload);
  unregisterTimezoneGuard?.();
  unregisterTimezoneGuard = null;
  // M12: nothing sensitive survives the admin surface.
  store.clearSensitiveState();
  detailController.close();
  confirmController.settle(false);
});

const updatedAtText: ComputedRef<string> = computed(() =>
  store.updatedAt ? `更新於 ${clock.format(store.updatedAt)} ${clock.label()}` : "");
</script>

<template>
  <div>
    <!-- 認證閘 (static/admin.html auth-gate) -->
    <section v-if="!store.authorized" class="auth-gate" :aria-busy="store.booting ? 'true' : 'false'">
      <div class="auth-card">
        <span class="brand-mark" aria-hidden="true">v</span>
        <p class="eyebrow">VIDORA ADMINISTRATION</p>
        <h1>{{ store.gate?.title ?? '正在驗證管理員權限' }}</h1>
        <p role="status">{{ store.gate?.message ?? '正在確認登入狀態，請稍候。' }}</p>
        <div v-if="store.gate" class="auth-actions">
          <a class="button primary" href="/login">使用 Google 登入</a>
          <a class="button secondary" href="/workspace">返回影片工作區</a>
          <button type="button" class="button text" :disabled="store.booting" @click="store.boot()">重新驗證</button>
        </div>
        <ThemeToggle />
        <noscript><p>管理員後台需要 JavaScript。請啟用後重新整理，或<a href="/workspace">返回工作區</a>。</p></noscript>
      </div>
    </section>

    <!-- 管理介面 -->
    <div v-else class="admin-shell">
      <aside class="sidebar">
        <div class="brand-row">
          <a class="brand" href="/" aria-label="Vidora 首頁"><span class="brand-mark" aria-hidden="true">v</span><span>vidora<span class="brand-admin">ADMIN</span></span></a>
        </div>
        <p class="workspace-label">管理控制台</p>
        <nav aria-label="管理員功能">
          <template v-for="group in NAV_GROUPS" :key="group.label">
            <p class="nav-group">{{ group.label }}</p>
            <a
              v-for="section in group.sections"
              v-show="store.visibleSections.includes(section)"
              :key="section"
              class="nav-item"
              :href="`#${section}`"
              :aria-current="store.activeSection === section ? 'page' : undefined"
              @click.prevent="navigate(section)"
            >
              <span class="nav-icon" aria-hidden="true">{{ NAV_ICONS[section] }}</span>{{ SECTIONS[section].title }}
            </a>
          </template>
        </nav>
        <div class="sidebar-footer">
          <div class="admin-identity"><span class="identity-dot" aria-hidden="true"></span><div><strong>管理員工作階段</strong><span>{{ identity }}</span></div></div>
          <a class="back-link" href="/workspace">← 返回影片工作區</a>
          <p>權限由環境設定授予<br>所有管理操作均由伺服器驗證</p>
          <p class="app-version" aria-label="應用程式版本">版本 {{ appVersion }}</p>
        </div>
      </aside>

      <main class="main-content" tabindex="-1">
        <header class="topbar">
          <div class="breadcrumb"><span>VIDORA</span><span class="breadcrumb-divider" aria-hidden="true">/</span><span>{{ activeTitle }}</span></div>
          <TimezoneToggle />
          <ThemeToggle />
          <span class="admin-badge"><span aria-hidden="true">◆</span> 管理員專用</span>
        </header>
        <div class="page-wrap">
          <div class="page-heading">
            <div>
              <p class="eyebrow">{{ activeSpec.eyebrow }}</p>
              <h1 tabindex="-1">{{ activeSpec.title }}</h1>
              <p class="page-description">{{ activeSpec.description }}</p>
            </div>
            <div class="page-actions">
              <button type="button" class="button secondary" :disabled="store.loadStatus === 'loading'" @click="manualRefresh"><span aria-hidden="true">↻</span> 重新整理</button>
              <label class="auto-refresh" for="autoRefreshSelect">自動重新整理
                <select id="autoRefreshSelect" :value="String(autoRefreshSeconds)" @change="onAutoRefreshChange">
                  <option value="0">關閉</option>
                  <option value="15">每 15 秒</option>
                  <option value="30">每 30 秒</option>
                  <option value="60">每 1 分鐘</option>
                  <option value="300">每 5 分鐘</option>
                </select>
              </label>
              <button
                v-if="activeSpec.create && can(store.session, `${store.activeSection}.write`)"
                type="button"
                class="button primary"
                :disabled="store.activeSection === 'backups' && store.backupRunning"
                @click="onCreate"
              >{{ activeSpec.create }}</button>
            </div>
          </div>
          <p v-if="store.pageNotice" class="page-notice" role="alert">{{ store.pageNotice }}</p>
          <section class="page-content" :aria-busy="store.loadStatus === 'loading' ? 'true' : 'false'">
            <div v-if="store.loadStatus === 'error'" class="failure-state panel">
              <h2>暫時無法載入</h2>
              <p>{{ store.loadError?.message ?? '未知錯誤' }}</p>
              <button type="button" class="button secondary" @click="store.refresh()">再試一次</button>
            </div>
            <component
              :is="activePanel"
              v-else
              :key="store.activeSection"
              ref="panelRef"
              v-bind="reportProps"
            />
          </section>
          <footer class="page-footer"><span>Vidora 管理控制台 · 日期篩選、每日統計與帳務月份仍以 UTC 計算</span><span>{{ updatedAtText }}</span></footer>
        </div>
        <p class="sr-only" role="status" aria-live="polite">{{ store.loadStatus === 'loading' ? '正在載入資料' : store.loadStatus === 'ready' ? `${activeTitle}已載入` : store.loadStatus === 'error' ? '載入失敗' : '' }}</p>
      </main>
    </div>

    <AdminConfirmHost :controller="confirmController" />
    <AdminDetailHost :request="detailController.request.value" :clock="clock" @close="detailController.close()" />
    <BaseToast />
  </div>
</template>
