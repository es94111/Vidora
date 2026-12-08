<script setup lang="ts">
/**
 * AdminShell — the admin page host (§5.1 AdminShell + per-feature tabs).
 *
 * Cross-cutting rules wired here:
 * - capability-lazy tabs (X24/M01): the navigation lists only `canView`
 *   sections and `loadSection` never fetches the others;
 * - refresh protection (M09/X23): the auto-refresh poller consults the
 *   shared skip rules, and manual 重新整理 / tab changes ask the active
 *   panel's `discardGuard` first (dirty editors/forms survive);
 * - timezone switching is blocked while editing (U03, admin.ts:1001-1008)
 *   with the legacy notice copy, and a completed switch reloads the section;
 * - beforeunload warns while an editor/save holds unsaved input
 *   (admin.ts:3512-3515).
 */
import { computed, nextTick, onBeforeUnmount, onMounted, provide, ref, type Component, type ComputedRef, type Ref } from "vue";
import { useAdminStore } from "../../../stores/admin";
import { decodeAppVersionInfo } from "../../../core/dto";
import { isRecord } from "../../../core/validate";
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
import AskPromptsPanel from "./panels/AskPromptsPanel.vue";
import RolesPanel from "./panels/RolesPanel.vue";
import JobsPanel from "./panels/JobsPanel.vue";
import ActivityPanel from "./panels/ActivityPanel.vue";
import ServicesPanel from "./panels/ServicesPanel.vue";
import KeysPanel from "./panels/KeysPanel.vue";
import WebSearchPanel from "./panels/WebSearchPanel.vue";
import ReadingTTSPanel from "./panels/ReadingTTSPanel.vue";
import UsagePanel from "./panels/UsagePanel.vue";
import PricingPanel from "./panels/PricingPanel.vue";
import ReportsPanel from "./panels/ReportsPanel.vue";
import AlertsPanel from "./panels/AlertsPanel.vue";
import BackupsPanel from "./panels/BackupsPanel.vue";
import ResticPanel from "./panels/ResticPanel.vue";
import GoogleDrivePanel from "./panels/GoogleDrivePanel.vue";
import MegaS4Panel from "./panels/MegaS4Panel.vue";
import TunnelPanel from "./panels/TunnelPanel.vue";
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
  navigate: (section) => { void navigate(section); },
};

store.useDeps({
  api: uiBundle.api,
  readSession: createAdminSessionReader(client),
});

// Panels receive the shared UI bundle by injection (never per-instance
// `<script setup>` singletons — Vue 陷阱: top-level state is per-instance).
provide(ADMIN_UI_KEY, uiBundle);

const panelRef: Ref<AdminPanelExpose | null> = ref(null);
const headingRef = ref<HTMLHeadingElement | null>(null);

const PANELS: Record<AdminSectionId, Component> = {
  overview: OverviewPanel,
  users: UsersPanel,
  roles: RolesPanel,
  "ask-prompts": AskPromptsPanel,
  jobs: JobsPanel,
  activity: ActivityPanel,
  services: ServicesPanel,
  keys: KeysPanel,
  "web-search": WebSearchPanel,
  "reading-tts": ReadingTTSPanel,
  usage: UsagePanel,
  pricing: PricingPanel,
  costs: ReportsPanel,
  quality: ReportsPanel,
  budgets: ReportsPanel,
  alerts: AlertsPanel,
  backups: BackupsPanel,
  restic: ResticPanel,
  "google-drive": GoogleDrivePanel,
  "mega-s4": MegaS4Panel,
  "cloudflare-tunnel": TunnelPanel,
  errors: ErrorsPanel,
  feedback: FeedbackPanel,
  audit: AuditPanel,
  health: HealthPanel,
  updates: UpdatesPanel,
  "login-rate-limit": LoginRateLimitPanel,
  "api-rate-limits": ApiRateLimitsPanel,
  retention: RetentionPanel,
};

const activePanel = computed(() => PANELS[store.activeSection]);
const groups = computed(() => {
  const visible = store.visibleSections;
  return NAV_GROUPS.map(({ label, topics }) => ({
    label,
    topics: topics.map((topic) => ({
      ...topic,
      sections: topic.sections.filter((section) => visible.includes(section)),
    })).filter((topic) => topic.sections.length > 0),
  })).filter((group) => group.topics.length > 0);
});
const activeGroup = computed(() => groups.value.find((group) =>
  group.topics.some((topic) => topic.sections.includes(store.activeSection))));
const activeTopic = computed(() => activeGroup.value?.topics.find((topic) =>
  topic.sections.includes(store.activeSection)));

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

const coolifyBackups = computed(() => store.sectionResult?.kind === "backups" && store.sectionResult.data.managedBy === "coolify");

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
  if (store.guards.formBusy || store.guards.editorBusy || confirmController.request.value !== null) return false;
  const guard = panelRef.value?.discardGuard;
  if (!guard) return true;
  return guard();
}

// History entries carry their position so cancelling a Back/Forward during
// an edit can return to the current entry without rewriting the destination.
const HISTORY_POSITION = "vidoraAdminPosition";
let historyPosition = 0;
let navigationRequest = 0;
let leaveRequest: Promise<boolean> | null = null;

function readHistoryPosition(): number | null {
  const state: unknown = window.history.state;
  const position = isRecord(state) ? state[HISTORY_POSITION] : null;
  return typeof position === "number" && Number.isSafeInteger(position) ? position : null;
}

function rememberHistoryPosition(): void {
  const state: unknown = window.history.state;
  window.history.replaceState({ ...(isRecord(state) ? state : {}), [HISTORY_POSITION]: historyPosition }, "");
}

async function navigate(section: AdminSectionId, fromHistory = false): Promise<void> {
  if (!store.authorized || !canView(store.session, section)) return;
  const position = fromHistory ? readHistoryPosition() : null;
  if (section === store.activeSection) {
    if (fromHistory) {
      navigationRequest += 1;
      historyPosition = position ?? historyPosition + 1;
      if (position === null) rememberHistoryPosition();
      if (leaveRequest) confirmController.settle(false);
    }
    return;
  }
  const request = ++navigationRequest;
  const guard = leaveRequest ??= allowedToLeave();
  const allowed = await guard;
  if (leaveRequest === guard) leaveRequest = null;
  if (request !== navigationRequest || appShellDisposed || !store.authorized) return;
  if (!allowed) {
    const offset = position === null ? -1 : historyPosition - position;
    if (fromHistory && offset !== 0) window.history.go(offset);
    return;
  }
  detailController.close();
  store.setActiveSection(section);
  historyPosition = position ?? historyPosition + 1;
  if (!fromHistory) window.history.pushState({ [HISTORY_POSITION]: historyPosition }, "", `#${section}`);
  else if (position === null) rememberHistoryPosition();
  const loading = store.loadSection(section);
  await nextTick();
  if (request === navigationRequest) headingRef.value?.focus();
  await loading;
}

async function manualRefresh(): Promise<void> {
  if (!(await allowedToLeave())) return;
  detailController.close();
  await store.refresh();
}

function onCreate(): void {
  if (!store.authorized || store.guards.editorOpen) return;
  panelRef.value?.create?.();
}

function onHashChange(): void {
  const section = resolveSectionId(window.location.hash, store.session);
  if (section) void navigate(section, true);
}

/* ── lifecycle ───────────────────────────────────────────────────────── */

let unregisterTimezoneGuard: (() => void) | null = null;

function onBeforeUnload(event: BeforeUnloadEvent): void {
  if (store.guards.formDirty || store.guards.formBusy || store.guards.editorBusy) {
    event.preventDefault();
    event.returnValue = "";
  }
}

async function bootAdmin(): Promise<void> {
  if (!(await store.boot()) || appShellDisposed) return;
  historyPosition = readHistoryPosition() ?? 0;
  rememberHistoryPosition();
  void loadAppVersion();
  await store.loadSection();
  if (appShellDisposed || !store.authorized || store.activeSection !== "google-drive") return;
  const connectParams = new URLSearchParams(window.location.search);
  if (connectParams.get("gdrive") === "connected") {
    store.showNotice("Google Drive 已連接，可開始備份影片與字幕。");
  }
  const connectError = connectParams.get("gdrive_error");
  if (connectError) store.showNotice(connectError, true);
}

onMounted(() => {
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
  void bootAdmin();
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
          <button type="button" class="button text" :disabled="store.booting" @click="bootAdmin">重新驗證</button>
        </div>
        <ThemeToggle />
        <noscript><p>管理員後台需要 JavaScript。請啟用後重新整理，或<a href="/workspace">返回工作區</a>。</p></noscript>
      </div>
    </section>

    <!-- 管理介面 -->
    <div v-else class="admin-shell">
      <header class="topbar">
        <a class="brand" href="/" aria-label="Vidora 首頁"><span class="brand-mark" aria-hidden="true">v</span><span class="brand-name">Vidora</span></a>
        <div class="topbar-actions">
          <TimezoneToggle />
          <ThemeToggle />
          <a class="back-link" href="/workspace">返回工作區</a>
        </div>
      </header>

      <main class="main-content page-wrap" tabindex="-1">
        <p class="admin-title">管理控制台</p>
        <nav class="admin-main-nav" aria-label="管理員功能">
          <a
            v-for="group in groups"
            :key="group.label"
            :href="`#${group.topics[0].sections[0]}`"
            :aria-current="activeGroup === group ? 'location' : undefined"
            @click.prevent="activeGroup !== group && navigate(group.topics[0].sections[0])"
          >{{ group.label }}</a>
        </nav>
        <div v-if="activeGroup && activeTopic" class="admin-subnavigation">
          <nav class="admin-topic-nav" :aria-label="activeGroup.label">
            <a
              v-for="topic in activeGroup.topics"
              :key="topic.label"
              :href="`#${topic.sections[0]}`"
              :aria-current="activeTopic === topic ? 'location' : undefined"
              @click.prevent="activeTopic !== topic && navigate(topic.sections[0])"
            >{{ topic.label }}</a>
          </nav>
          <nav v-if="activeTopic.sections.length > 1" class="admin-view-nav" :aria-label="activeTopic.label">
            <a
              v-for="section in activeTopic.sections"
              :key="section"
              :href="`#${section}`"
              :aria-current="store.activeSection === section ? 'page' : undefined"
              @click.prevent="navigate(section)"
            >{{ SECTIONS[section].title }}</a>
          </nav>
        </div>
        <div class="page-heading">
          <div>
            <h1 ref="headingRef" tabindex="-1">{{ activeSpec.title }}</h1>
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
              v-if="activeSpec.create && !coolifyBackups && can(store.session, `${store.activeSection}.write`)"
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
        <footer class="page-footer">
          <span>{{ identity }}</span>
          <span>日期篩選、每日統計與帳務月份以 UTC 計算</span>
          <span class="app-version" aria-label="應用程式版本">版本 {{ appVersion }}</span>
          <span v-if="updatedAtText">{{ updatedAtText }}</span>
        </footer>
        <p class="sr-only" role="status" aria-live="polite">{{ store.loadStatus === 'loading' ? '正在載入資料' : store.loadStatus === 'ready' ? `${activeTitle}已載入` : store.loadStatus === 'error' ? '載入失敗' : '' }}</p>
      </main>
    </div>

    <AdminConfirmHost :controller="confirmController" />
    <AdminDetailHost :request="detailController.request.value" :clock="clock" @close="detailController.close()" />
    <BaseToast />
  </div>
</template>
