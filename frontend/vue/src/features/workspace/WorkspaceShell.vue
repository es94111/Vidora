<script setup lang="ts">
/**
 * WorkspaceShell — /workspace 的工作區骨架（W07, 計畫 P5-1、§5.1、§5.2）.
 *
 * DOM structure, copy and a11y mirror static/index.html (the icon sprite,
 * sidebar, empty state and study view stay verbatim). Panels come from the
 * registry in features/workspace/panels.ts: this batch mounts 影片庫 in the
 * sidebar, 播放器 on the fixed stage node and the 處理工作 entry as a tool
 * tile; later batches register their own descriptors without touching this
 * file's feature siblings.
 *
 * Hard rules kept here:
 * - The stage panel is a fixed node: toggling panels, re-rendering lists or
 *   switching theme/timezone never re-creates the `<video>` (P03/X09); the
 *   delete/replace flows call the stage's `releaseMedia()` cleanup (L09).
 * - Background processing is reachable ONLY through the 處理工作 entry —
 *   never rendered above the player (§1.4.10).
 * - W08 entry wiring only (上傳／匯入入口 + 下載／匯出入口, F09): the entries
 *   open the app-level flows — UploadDialog (legacy `#videoUrlDialog`) and the
 *   legacy download triggers — and never own transfer state themselves (§5.1).
 * - 最終整合接線：P8 的 <AccountSecurityPanel /> 掛入帳號區（app.ts:6552-6743）；
 *   W08 留白① 的 activeJobBadge + 10s `?active=1` 輪詢（badge 不影響面板）；
 *   W08 留白② 的 placeholderUploadButton → UploadDialog(targetVideoId)（X21）；
 *   P6 留白③ 的 translationPreviewOpener seam → JobCenterPanel；W08 留白⑤ 的
 *   downloadExport 版面語言選單（C11：預設沿 exportLanguageDefault）。
 * - No legacy app.js / whole-page controller is loaded (X14); the single watch
 *   reporter lives behind PlayerShell.
 */
import { computed, onBeforeUnmount, onMounted, ref, watch, type PropType } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import ThemeToggle from "../../components/ThemeToggle.vue";
import TimezoneToggle from "../../components/TimezoneToggle.vue";
import FolderDialog from "../library/FolderDialog.vue";
import { runLibraryAction, useLibraryNotifier } from "../library/notify";
import { collapseSpaces, videoTitleText } from "../library/labels";
import AddVideoEntry from "../upload-placeholder/AddVideoEntry.vue";
import UploadDialog from "../upload/UploadDialog.vue";
import UploadProgress from "../upload/UploadProgress.vue";
import AccountSecurityPanel from "../account/components/AccountSecurityPanel.vue";
import TranslationPreviewDialog from "../captions/TranslationPreviewDialog.vue";
import {
  CAPTION_EXPORT_LANGUAGE_OPTIONS,
  captionExportLanguage,
  captionsExportFilename,
  captionsExportPath,
  triggerDownload,
  videoBundlePath,
  videoDownloadPath,
  type BundleKind,
  type CaptionExportLanguage,
} from "../jobs/download";
import {
  libraryErrorMessage,
  useLibraryStore,
} from "../../stores/library";
import { useCaptionsStore } from "../../stores/captions";
import { useJobsStore } from "../../stores/jobs";
import { useSessionStore } from "../../stores/session";
import { useUploadStore } from "../../stores/upload";
import { useToast } from "../../composables/useToast";
import { usePoller } from "../../composables/usePoller";
import { createWorkspaceClient } from "../../api/clients/workspace";
import type { FolderListItem } from "../../api/types";
import "./panelCatalog";
// W09 panel registrations (self-registering modules; see captionPanels.ts).
import "../captions/captionPanels";
import "../chapters/chapterPanels";
import "../reading/readingPanels";
// W10 Ask AI registration (askPanels.ts — same self-registering pattern).
import "../ask/askPanels";
import {
  getWorkspacePanel,
  resolveWorkspacePanelComponent,
  useWorkspacePanels,
  type WorkspacePanelDescriptor,
} from "./panels";

const props = defineProps({
  /** Engine-loader seam forwarded to the stage panel (P4 contract). */
  loadEngine: { type: Function as PropType<(() => Promise<void>) | null>, default: null },
});

const store = useLibraryStore();
const session = useSessionStore();
const captions = useCaptionsStore();
const jobs = useJobsStore();
const upload = useUploadStore();
const toast = useToast();
useLibraryNotifier();

/* ── panel hosts (features/workspace/panels.ts) ───────────────────────── */

const panels = useWorkspacePanels();
const sidebarPanels = computed(() => panels.value.filter((panel) => panel.placement === "sidebar"));
const stagePanels = computed(() => panels.value.filter((panel) => panel.placement === "stage"));
const toolPanels = computed(() => panels.value.filter((panel) => panel.placement === "tool"));

const stageComponent = computed(() => {
  const panel = stagePanels.value[0] ?? null;
  return panel ? resolveWorkspacePanelComponent(panel) : null;
});

const activeTool = ref<WorkspacePanelDescriptor | null>(null);
const toolComponent = computed(() =>
  activeTool.value ? resolveWorkspacePanelComponent(activeTool.value) : null);

/** Dirty-guard contract every W09 editor panel exposes (E05). */
interface DraftGuardedPanel {
  isDirty(): boolean;
  discardDraft(): void;
}

function isDraftGuarded(value: unknown): value is DraftGuardedPanel {
  return typeof value === "object" && value !== null
    && typeof (value as { isDirty?: unknown }).isDirty === "function"
    && typeof (value as { discardDraft?: unknown }).discardDraft === "function";
}

const toolPanelRef = ref<unknown>(null);

function openTool(panel: WorkspacePanelDescriptor): void {
  if (activeTool.value === panel) return;
  // E05/X12: switching tools replaces the mounted editor — a dirty inline
  // draft would die with the unmount, so the same guard as closeTool applies.
  const instance: unknown = toolPanelRef.value;
  if (isDraftGuarded(instance) && instance.isDirty()) {
    if (!window.confirm("編輯內容尚未儲存，要放棄變更嗎？")) return;
    instance.discardDraft();
  }
  activeTool.value = panel;
}

/** W09 openers (字幕／小節／閱讀) — legacy buttons call the same registry. */
function openPanelById(id: string): void {
  const panel = getWorkspacePanel(id);
  if (panel) openTool(panel);
}

/** E05: closing a dirty editor asks first and clears only on confirmation. */
function closeTool(): void {
  const instance: unknown = toolPanelRef.value;
  if (isDraftGuarded(instance) && instance.isDirty()) {
    if (!window.confirm("編輯內容尚未儲存，要放棄變更嗎？")) return;
    instance.discardDraft();
  }
  activeTool.value = null;
}

/* ── L09 cleanup seam: the stage panel releases the old media source ──── */

interface MediaReleaser {
  releaseMedia(): void;
}

function isMediaReleaser(value: unknown): value is MediaReleaser {
  return typeof value === "object" && value !== null
    && typeof (value as { releaseMedia?: unknown }).releaseMedia === "function";
}

const stageRef = ref<unknown>(null);

function releasePlayerMedia(): void {
  const instance: unknown = stageRef.value;
  if (isMediaReleaser(instance)) instance.releaseMedia();
}

/* ── P6 留白③: 候選翻譯比較／套用 (translationPreviewOpener seam) ──────── */

const translationPreviewTarget = ref<{ videoId: string; previewId: string } | null>(null);
const translationPreviewOpen = ref(false);

/**
 * app.ts:5455-5461 (檢視候選譯文): close the center, open the video, then the
 * compare dialog — passed to JobCenterPanel through its existing
 * `translationPreviewOpener` seam so that action goes from hidden to usable.
 */
async function openTranslationPreviewFromJob(videoId: string, previewId: string): Promise<void> {
  try {
    await store.openVideo(videoId);
  } catch (cause) {
    toast.show("error", libraryErrorMessage(cause));
    return;
  }
  translationPreviewTarget.value = { videoId, previewId };
  translationPreviewOpen.value = true;
}

function closeTranslationPreview(): void {
  translationPreviewOpen.value = false;
}

/** Only the job-center panel receives the opener (no stray fallthrough attrs). */
const toolPanelBindings = computed<Record<string, unknown>>(() =>
  activeTool.value?.id === "jobs"
    ? { translationPreviewOpener: openTranslationPreviewFromJob }
    : {});

/* ── W08 留白①: 處理工作 tile activeJobBadge (app.ts:5364-5377, 6831-6833) ── */

const activeJobCount = computed(() => jobs.activeCount);

/** Legacy `${n} 進行中` badge text (app.ts:5376). */
const activeJobBadgeText = computed(() =>
  activeJobCount.value > 0 ? `${activeJobCount.value} 進行中` : "");

/**
 * The badge's single polling owner: `GET /api/jobs?active=1` every 10s
 * (app.ts:6831-6833 `setVisibleInterval(refreshJobBadge, 10000)`). Hidden tabs
 * skip the fetch and flush once on return (app.ts:3096-3110); unmount stops
 * the loop for good (J03). The job-center panel keeps its own 3s list poller —
 * the badge never drives or disturbs the panel.
 */
const jobsBadgePoller = usePoller(async () => {
  if (document.hidden) return;
  await jobs.refreshActive();
}, { intervalMs: 10_000, immediate: true });

function onBadgeVisibilityChange(): void {
  if (!document.hidden) void jobs.refreshActive();
}

onMounted(() => {
  document.addEventListener("visibilitychange", onBadgeVisibilityChange);
  jobsBadgePoller.start();
});

onBeforeUnmount(() => {
  document.removeEventListener("visibilitychange", onBadgeVisibilityChange);
  jobsBadgePoller.stop();
});

/* ── folder dialog (legacy #folderDialog, app.ts:1462-1489) ───────────── */

const managedFolder = ref<FolderListItem | null>(null);
const folderDialogOpen = ref(false);

function openFolderDialog(folder: FolderListItem): void {
  managedFolder.value = folder;
  folderDialogOpen.value = true;
}

function closeFolderDialog(): void {
  folderDialogOpen.value = false;
  managedFolder.value = null;
}

/* ── W08 entries: 新增影片 dialog (app.ts:5973-5975 showUrlImportDialog) ── */

const addVideoOpen = ref(false);
const addVideoTab = ref<"url" | "file">("url");
/** Legacy `state.uploadTargetId` (app.ts:2711) — the media-replace target. */
const addVideoTargetId = ref("");

function openAddVideo(): void {
  // Every legacy entry opens the shared dialog on the URL tab.
  addVideoTab.value = "url";
  addVideoTargetId.value = "";
  addVideoOpen.value = true;
}

function closeAddVideo(): void {
  addVideoOpen.value = false;
}

/* ── W08 留白②: 媒體替換入口 (app.ts:6071 placeholderUploadButton) ─────── */

/**
 * app.ts:6071 verbatim: the player placeholder's 「選擇影片」 opens the shared
 * dialog on the FILE tab with the open video as the replace target. The
 * dialog already owns 換檔／續傳／舊 session DELETE; this seam only wires the
 * entry (X21: it never downloads or re-plays anything itself).
 */
function openUploadReplace(): void {
  addVideoTab.value = "file";
  addVideoTargetId.value = currentVideo.value?.id ?? "";
  addVideoOpen.value = true;
}

/* L09/X10: a finished upload for the open video releases the OLD media
 * source first (stage `releaseMedia()`), so the refreshed detail attaches its
 * new media identity cleanly; the identity watcher then re-arms the stage. */
const finishedUploadIds = new Set<string>();
watch(
  () => upload.tasks.filter((task) => task.phase === "done").map((task) => task.id).join("|"),
  () => {
    // store.currentVideo (not the later `currentVideo` computed): this
    // watcher registers eagerly during setup.
    const currentId = store.currentVideo?.id ?? "";
    for (const task of upload.tasks) {
      if (task.phase !== "done" || finishedUploadIds.has(task.id)) continue;
      finishedUploadIds.add(task.id);
      const targetId = task.videoId ?? task.requestedTargetId ?? "";
      if (currentId && targetId === currentId) releasePlayerMedia();
    }
  },
  // Sync: the service refreshes the library right after "done"; the release
  // must run before that refresh attaches the new media key.
  { flush: "sync" },
);

/* ── W08 entries: 下載／匯出 (app.ts:2088-2092, 3915-3923, 6522-6536) ──── */

const exportMenuOpen = ref(false);
const exportMenuWrap = ref<HTMLElement | null>(null);

/**
 * app.ts:3915-3923 `downloadExport`: the download language is the *layout*
 * language (`activeCaptionLanguageDefault() || "bilingual"`) — a playback
 * preference never changes the output default (C11). The legacy menu labels
 * stay verbatim (index.html:197).
 */
const CAPTION_EXPORT_FORMATS: ReadonlyArray<{ value: string; label: string }> = [
  { value: "vtt", label: "雙語 WebVTT" },
  { value: "srt", label: "雙語 SRT" },
  { value: "ass", label: "雙語 ASS" },
  { value: "json", label: "字幕 JSON" },
];

/** W08 留白⑤: the 版面語言選單 (W09 CaptionOutputDialog options, C11). */
const exportLanguageChoice = ref<CaptionExportLanguage>("bilingual");

function toggleExportMenu(): void {
  exportMenuOpen.value = !exportMenuOpen.value;
  if (exportMenuOpen.value) {
    // app.ts:1105-1107: opening the menu lands on the layout-language default
    // (`exportLanguageDefault`); the playback preference never feeds it (C11).
    exportLanguageChoice.value = captions.exportLanguageDefault();
  }
}

function onExportLanguageChange(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLSelectElement)) return;
  exportLanguageChoice.value = captionExportLanguage(target.value, captions.exportLanguageDefault());
}

/** app.ts:3915-3923 downloadExport: temporary anchor GET, then clean up (F09). */
function downloadCaptionExport(format: string): void {
  const video = currentVideo.value;
  if (!video) return;
  exportMenuOpen.value = false;
  const language = exportLanguageChoice.value;
  triggerDownload(
    captionsExportPath(video.id, format, language),
    captionsExportFilename(language, format),
  );
}

function videoBundleHref(kind: BundleKind): string {
  return currentVideo.value ? videoBundlePath(currentVideo.value.id, kind) : "#";
}

function videoDownloadHref(): string {
  return currentVideo.value ? videoDownloadPath(currentVideo.value.id) : "#";
}

/** app.ts:6533-6536 — a click outside the menu closes it. */
function onDocumentClick(event: MouseEvent): void {
  if (!exportMenuOpen.value) return;
  const target = event.target;
  if (target instanceof Node && exportMenuWrap.value?.contains(target)) return;
  exportMenuOpen.value = false;
}

document.addEventListener("click", onDocumentClick);

onBeforeUnmount(() => {
  document.removeEventListener("click", onDocumentClick);
});

/* ── study topbar (app.ts:1013-1028 renderVideoTitle, :2085-2087) ────── */

const currentVideo = computed(() => store.currentVideo);
const titleShown = computed(() => videoTitleText(currentVideo.value));
const titleOriginal = computed(() => collapseSpaces(currentVideo.value?.title ?? ""));
const titleDiffers = computed(() => Boolean(titleOriginal.value) && titleOriginal.value !== titleShown.value);
const breadcrumbText = computed(() =>
  titleDiffers.value ? `${titleShown.value}（原文：${titleOriginal.value}）` : titleShown.value);

function toggleFavorite(): void {
  void runLibraryAction(() => store.toggleFavorite());
}

/** app.ts:6240-6248 — single-video move; failures restore the old value. */
const localMoveTarget = ref<string | null>(null);
const moveTarget = computed(() => localMoveTarget.value ?? currentVideo.value?.folderId ?? "");

function onMoveTargetChange(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLSelectElement)) return;
  const folderId = target.value;
  const video = currentVideo.value;
  if (!video || !folderId || folderId === video.folderId) return;
  localMoveTarget.value = folderId;
  void runLibraryAction(async () => {
    try {
      await store.moveCurrentVideoToFolder(folderId);
    } finally {
      localMoveTarget.value = null;
    }
  });
}

function refetchVideo(): void {
  void runLibraryAction(() => store.refetchCurrentVideo({ beforeReload: releasePlayerMedia }));
}

function deleteVideo(): void {
  void runLibraryAction(() => store.deleteCurrentVideo({ beforeReload: releasePlayerMedia }));
}

/* ── sidebar chrome (app.ts:5765-5773 toggleSidebar, :6183-6186) ─────── */

const sidebarCollapsed = ref(false);
const mobileLibraryOpen = ref(false);

function toggleSidebar(): void {
  if (window.matchMedia("(max-width: 860px)").matches) {
    mobileLibraryOpen.value = document.body.classList.toggle("library-open");
    return;
  }
  sidebarCollapsed.value = document.body.classList.toggle("sidebar-collapsed");
}

const sidebarToggleLabel = computed(() => (sidebarCollapsed.value ? "展開媒體庫" : "收合媒體庫"));

/** app.ts:2047 — opening a video closes the mobile library drawer. */
watch(
  () => currentVideo.value?.id ?? "",
  () => {
    document.body.classList.remove("library-open");
    mobileLibraryOpen.value = false;
  },
);

onBeforeUnmount(() => {
  document.body.classList.remove("library-open");
  document.body.classList.remove("sidebar-collapsed");
});

/* ── session block (app.ts:796-804 renderSession) ─────────────────────── */

const sessionName = computed(() => session.info?.displayName ?? "");
const sessionEmail = computed(() => session.info?.email ?? "");
const sessionVisible = computed(() => session.info?.authEnabled === true);
const adminVisible = computed(() => session.isAuthenticated && session.info?.adminRole === true);

async function logout(): Promise<void> {
  // E05: logout with editor drafts asks first; only confirmation discards.
  if (store.guardActive() && !window.confirm("編修草稿尚未儲存，要放棄草稿並登出嗎？")) return;
  try {
    await createWorkspaceClient().logout(false);
    window.location.reload();
  } catch (cause) {
    toast.show("error", libraryErrorMessage(cause));
  }
}
</script>

<template>
  <div id="appShell" class="app-shell" :class="{ authenticated: sessionVisible }" data-testid="workspace-shell">
    <svg class="icon-sprite" aria-hidden="true" focusable="false">
      <symbol id="i-menu" viewBox="0 0 24 24"><path d="M4 6h16M4 12h16M4 18h16"/></symbol>
      <symbol id="i-panel-left" viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="16" rx="3"/><path d="M9 4v16"/></symbol>
      <symbol id="i-plus" viewBox="0 0 24 24"><path d="M12 5v14M5 12h14"/></symbol>
      <symbol id="i-search" viewBox="0 0 24 24"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.6-3.6"/></symbol>
      <symbol id="i-refresh" viewBox="0 0 24 24"><path d="M20 11a8 8 0 0 0-14.3-4.6L4 8.5"/><path d="M4 4v4.5h4.5"/><path d="M4 13a8 8 0 0 0 14.3 4.6l1.7-2.1"/><path d="M20 20v-4.5h-4.5"/></symbol>
      <symbol id="i-x" viewBox="0 0 24 24"><path d="M6 6l12 12M18 6 6 18"/></symbol>
      <symbol id="i-play" viewBox="0 0 24 24"><path d="M7 5.500v13a.8.8 0 0 0 1.200.7l10.500-6.500a.8.8 0 0 0 0-1.400L8.200 4.800A.8.8 0 0 0 7 5.500z"/></symbol>
      <symbol id="i-upload" viewBox="0 0 24 24"><path d="M12 16V4M7.500 8.500 12 4l4.500 4.500"/><path d="M5 15v3.500A1.500 1.500 0 0 0 6.500 20h11a1.500 1.500 0 0 0 1.500-1.500V15"/></symbol>
      <symbol id="i-share" viewBox="0 0 24 24"><path d="M12 15V3"/><path d="m7.5 7.5 4.5-4.5 4.5 4.5"/><path d="M5 12v6.5A1.5 1.5 0 0 0 6.5 20h11a1.5 1.5 0 0 0 1.5-1.5V12"/></symbol>
      <symbol id="i-activity" viewBox="0 0 24 24"><path d="M3 12h4l2.5-6.5 4 13L16 12h5"/></symbol>
      <symbol id="i-shield" viewBox="0 0 24 24"><path d="M12 3 5 6v5.500c0 4.200 2.800 7.600 7 9 4.200-1.400 7-4.800 7-9V6z"/><path d="m9 12 2 2 4-4"/></symbol>
      <symbol id="i-log-out" viewBox="0 0 24 24"><path d="M10 4H6.500A1.500 1.500 0 0 0 5 5.500v13A1.500 1.500 0 0 0 6.500 20H10"/><path d="M15 8l4 4-4 4M19 12H9"/></symbol>
      <symbol id="i-arrow-right" viewBox="0 0 24 24"><path d="M5 12h14M13 6l6 6-6 6"/></symbol>
      <symbol id="i-book-open" viewBox="0 0 24 24"><path d="M12 7v13"/><path d="M3 5.5A1.5 1.5 0 0 1 4.5 4H9a3 3 0 0 1 3 3v13a3 3 0 0 0-3-3H4.5A1.5 1.5 0 0 1 3 15.5z"/><path d="M21 5.5A1.5 1.5 0 0 0 19.5 4H15a3 3 0 0 0-3 3v13a3 3 0 0 1 3-3h4.5a1.5 1.5 0 0 0 1.5-1.5z"/></symbol>
      <symbol id="i-languages" viewBox="0 0 24 24"><path d="M4 6h9M8.5 4v2"/><path d="M6 6c.4 3.2 2.600 5.700 6 7.500"/><path d="M11.500 6c-.6 3.400-3 6.200-7 8"/><path d="m13 20 4-9 4 9M14.500 17h5"/></symbol>
      <symbol id="i-sliders" viewBox="0 0 24 24"><path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/></symbol>
      <symbol id="i-sparkles" viewBox="0 0 24 24"><path d="M10 4.5 11.8 9.2 16.5 11l-4.7 1.8L10 17.5l-1.8-4.7L3.5 11l4.7-1.8z"/><path d="M18 3.5v4M16 5.5h4"/><path d="M18 16.5v4M16 18.5h4"/></symbol>
      <symbol id="i-camera" viewBox="0 0 24 24"><path d="M4.500 8H7l1.500-2h7L17 8h2.500A1.500 1.500 0 0 1 21 9.500v8A1.500 1.500 0 0 1 19.500 19h-15A1.500 1.500 0 0 1 3 17.500v-8A1.500 1.500 0 0 1 4.500 8z"/><circle cx="12" cy="13" r="3.200"/></symbol>
      <symbol id="i-globe" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3c2.500 2.600 3.800 5.600 3.800 9s-1.300 6.400-3.800 9c-2.500-2.600-3.800-5.600-3.800-9S9.500 5.600 12 3z"/></symbol>
      <symbol id="i-arrow-up" viewBox="0 0 24 24"><path d="M12 19V5M6 11l6-6 6 6"/></symbol>
    </svg>

    <button
      id="mobileLibraryButton"
      class="mobile-library-button"
      type="button"
      aria-label="開啟影片庫"
      :aria-expanded="mobileLibraryOpen ? 'true' : 'false'"
      @click="toggleSidebar"
    >
      <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-menu"/></svg>
    </button>

    <aside class="sidebar">
      <div class="sidebar-brand-row">
        <a class="brand" href="/" aria-label="Vidora 首頁">
          <span class="brand-mark">v</span>
          <span class="brand-word">vidora</span>
        </a>
        <button
          id="sidebarToggleButton"
          class="icon-button sidebar-toggle"
          type="button"
          :aria-label="sidebarToggleLabel"
          :aria-expanded="!sidebarCollapsed ? 'true' : 'false'"
          :title="sidebarToggleLabel"
          @click="toggleSidebar"
        >
          <svg class="icon icon-desktop" aria-hidden="true" focusable="false"><use href="#i-panel-left"/></svg>
          <svg class="icon icon-mobile" aria-hidden="true" focusable="false"><use href="#i-x"/></svg>
        </button>
      </div>
      <AddVideoEntry id="newVideoButton" label="新增學習影片" variant="new-video" icon="plus" @activate="openAddVideo" />
      <UploadProgress />

      <component
        :is="resolveWorkspacePanelComponent(panel)"
        v-for="panel in sidebarPanels"
        :key="panel.id"
        :data-panel-id="panel.id"
        @manage-folder="openFolderDialog"
      />

      <div class="sidebar-bottom">
        <TimezoneToggle />
        <div class="sidebar-tools" role="group" aria-label="工具">
          <button
            v-for="panel in toolPanels"
            :key="panel.id"
            class="tool-tile"
            type="button"
            :data-panel-id="panel.id"
            :title="panel.title"
            @click="openTool(panel)"
          >
            <svg class="icon" aria-hidden="true" focusable="false"><use :href="`#${panel.icon}`"/></svg>
            <span class="tile-label">{{ panel.label }}</span>
            <!-- W08 留白①: legacy #activeJobBadge (index.html:114, app.ts:5371-5377). -->
            <span
              v-if="panel.id === 'jobs'"
              id="activeJobBadge"
              class="job-center-badge"
              data-testid="active-job-badge"
              :hidden="activeJobCount === 0"
            >{{ activeJobBadgeText }}</span>
          </button>
        </div>
        <a id="adminNavLink" class="admin-link" href="/admin" :hidden="!adminVisible">
          <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-shield"/></svg><span>管理員後台</span>
        </a>
        <div id="globalSession" class="global-session" :hidden="!sessionVisible" :title="sessionEmail ? `已登入：${sessionEmail}` : ''">
          <span class="session-identity">
            <span id="sessionName" class="session-name" :hidden="!sessionName">{{ sessionName }}</span>
            <span id="sessionEmail" class="session-email">{{ sessionEmail }}</span>
          </span>
          <span class="session-actions">
            <!-- P8 掛入: 帳號安全入口 (app.ts:6552-6743, index.html:123)。 -->
            <AccountSecurityPanel />
            <a class="text-button" href="/history">觀看紀錄</a>
            <button id="logoutButton" class="text-button" type="button" @click="logout">
              <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-log-out"/></svg><span>登出</span>
            </button>
          </span>
        </div>
      </div>
    </aside>

    <main class="main-area">
      <div id="emptyState" class="empty-state" :hidden="currentVideo !== null">
        <h1>今天，想學點什麼？<br><em>從你選擇的影片開始。</em></h1>
        <p class="empty-copy">從影片庫選擇一部影片，或加入新的學習素材。<br class="desktop-only">不會自動開啟影片，學習步調由你決定。</p>
        <div class="empty-actions-row">
          <AddVideoEntry label="新增學習影片" variant="primary" icon="arrow-right" @activate="openAddVideo" />
          <AddVideoEntry label="或貼上影片網址匯入" variant="text" @activate="openAddVideo" />
        </div>
      </div>

      <section id="studyView" class="study-view assistant-collapsed" :hidden="currentVideo === null">
        <header class="topbar">
          <div class="workspace-info">
            <div class="title-row">
              <h1 id="videoTitle" :title="titleDiffers ? `原文：${titleOriginal}` : ''">{{ titleShown }}</h1>
              <button
                id="favoriteButton"
                class="icon-button favorite-button"
                type="button"
                aria-label="加入我的最愛"
                :aria-pressed="currentVideo?.favorite ? 'true' : 'false'"
                :title="currentVideo?.favorite ? '移除我的最愛' : '加入我的最愛'"
                @click="toggleFavorite"
              >{{ currentVideo?.favorite ? '★' : '☆' }}</button>
            </div>
            <p id="videoOriginalTitle" class="video-original-title" :hidden="!titleDiffers">{{ titleDiffers ? `原文：${titleOriginal}` : '' }}</p>
            <span id="breadcrumbTitle" class="sr-only">{{ breadcrumbText }}</span>
            <div v-if="currentVideo && currentVideo.tags.length" class="tag-editor">
              <span class="tag-chips">
                <button
                  v-for="tag in currentVideo.tags"
                  :key="tag"
                  class="tag-label"
                  type="button"
                  title="以此標籤篩選媒體庫"
                  @click="store.toggleTagFilter(tag)"
                >{{ tag }}</button>
              </span>
            </div>
          </div>
          <ThemeToggle />
          <nav class="workspace-toolbar" aria-label="影片工具">
            <!-- W10 opener (legacy #askAiToggleButton copy, index.html:157). -->
            <button
              id="askAiToggleButton"
              class="tool-button tool-primary"
              type="button"
              title="開啟 Ask AI"
              @click="openPanelById('ask')"
            >
              <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-sparkles"/></svg><span class="tool-label">Ask AI</span>
            </button>
            <!-- W09 openers (legacy #subtitleEditorButton/#chaptersButton/#readingButton copy). -->
            <button id="subtitleEditorButton" class="tool-button" type="button" title="字幕編輯" @click="openPanelById('subtitles')">字幕編輯</button>
            <button id="chaptersButton" class="tool-button" type="button" title="小節" @click="openPanelById('chapters')">小節</button>
            <button id="readingButton" class="tool-button" type="button" title="閱讀摘要與逐字稿" @click="openPanelById('reading')">閱讀</button>
            <div ref="exportMenuWrap" class="export-menu-wrap">
              <button
                id="exportMenuButton"
                class="tool-button"
                type="button"
                aria-haspopup="true"
                :aria-expanded="exportMenuOpen ? 'true' : 'false'"
                @click.stop="toggleExportMenu"
              >匯出字幕</button>
              <div id="exportMenu" class="export-menu" :hidden="!exportMenuOpen">
                <!-- W08 留白⑤: 版面語言選單 (W09 options; default = exportLanguageDefault, C11). -->
                <label class="export-language-label" for="exportLanguageSelect">
                  <span>輸出語言</span>
                  <select
                    id="exportLanguageSelect"
                    data-testid="export-language-select"
                    :value="exportLanguageChoice"
                    @change="onExportLanguageChange"
                  >
                    <option
                      v-for="option in CAPTION_EXPORT_LANGUAGE_OPTIONS"
                      :key="option.value"
                      :value="option.value"
                    >{{ option.label }}</option>
                  </select>
                </label>
                <a
                  v-for="format in CAPTION_EXPORT_FORMATS"
                  :key="format.value"
                  href="#"
                  :data-format="format.value"
                  @click.prevent="downloadCaptionExport(format.value)"
                >{{ format.label }}</a>
              </div>
            </div>
            <a
              id="downloadVideoLink"
              class="tool-button"
              :href="videoDownloadHref()"
              :hidden="!currentVideo?.hasMedia"
            >下載目前影片</a>
            <a id="downloadBundleLink" class="tool-button" :href="videoBundleHref('all')">下載摘要、簡介與逐字稿（含字幕）</a>
            <a id="downloadTextBundleLink" class="tool-button" :href="videoBundleHref('text')">只下載文字 ZIP</a>
            <a id="downloadCaptionsBundleLink" class="tool-button" :href="videoBundleHref('captions')">只下載字幕 ZIP</a>
            <label class="move-video-action" :hidden="store.archived || store.activeFolders.length === 0">
              <span>移至資料夾</span>
              <select
                id="moveVideoFolderSelect"
                aria-label="將影片移至資料夾"
                :value="moveTarget"
                :disabled="store.mutating"
                @change="onMoveTargetChange"
              >
                <option
                  v-for="folder in store.activeFolders.filter((item) => !item.archived)"
                  :key="folder.id"
                  :value="folder.id"
                >{{ folder.name }}</option>
              </select>
            </label>
            <button
              id="refetchVideoButton"
              class="tool-button"
              type="button"
              :disabled="!currentVideo?.sourceUrl"
              :title="currentVideo?.sourceUrl ? '重新下載原始網址影片' : '只有網址匯入的影片可以重新取得'"
              @click="refetchVideo"
            >重新取得影片</button>
            <button id="deleteVideoButton" class="tool-button menu-danger" type="button" @click="deleteVideo">刪除影片</button>
          </nav>
        </header>

        <div class="study-content">
          <div class="study-grid">
            <div class="study-column">
              <!-- Fixed stage node (X09/P03): only data swaps; the <video> persists. -->
              <component
                :is="stageComponent"
                v-if="stageComponent"
                ref="stageRef"
                :data-panel-id="stagePanels[0].id"
                :load-engine="props.loadEngine"
                @upload-media="openUploadReplace"
              />
            </div>
          </div>
        </div>
      </section>
    </main>

    <FolderDialog :open="folderDialogOpen" :folder="managedFolder" @close="closeFolderDialog" />
    <UploadDialog
      :open="addVideoOpen"
      :tab="addVideoTab"
      :target-video-id="addVideoTargetId"
      @close="closeAddVideo"
    />
    <!-- P6 留白③: 候選字幕翻譯比較／套用 (translationPreviewOpener seam). -->
    <TranslationPreviewDialog
      :open="translationPreviewOpen"
      :video-id="translationPreviewTarget?.videoId ?? ''"
      :preview-id="translationPreviewTarget?.previewId ?? ''"
      @close="closeTranslationPreview"
    />

    <BaseDialog :open="activeTool !== null" :label="activeTool?.title ?? ''" @request-close="closeTool">
      <component
        :is="toolComponent"
        v-if="toolComponent"
        ref="toolPanelRef"
        :data-panel-id="activeTool?.id"
        v-bind="toolPanelBindings"
        @close="closeTool"
      />
    </BaseDialog>
  </div>
</template>
