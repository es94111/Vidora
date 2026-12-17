<script setup lang="ts">
/**
 * WorkspaceShell — /workspace 的工作區骨架（W07, 計畫 P5-1、§5.1、§5.2）.
 *
 * Panels come from the registry in features/workspace/panels.ts. The shell
 * mounts the library, stable player stage, Ask panel and grouped tools.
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
import { DEFAULT_REVIEW_ROUNDS } from "../../core/review";
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch, type PropType } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import BaseLoading from "../../components/BaseLoading.vue";
import { loadDialogOnDemand } from "../../components/loadDialogOnDemand";
import { loadOnDemand, mountOnFirstUse } from "../../components/loadOnDemand";
import { runLibraryAction, useLibraryNotifier } from "../library/notify";
import { collapseSpaces, videoTitleText } from "../library/labels";
import AddVideoEntry from "../upload-placeholder/AddVideoEntry.vue";
import UploadProgress from "../upload/UploadProgress.vue";
import { createAudioExportClient } from "../audio/audioExport";
import StudyNotesShelf from "../notes/StudyNotesShelf.vue";
import AccountSecurityPanel from "../account/components/AccountSecurityPanel.vue";
import ReviewRounds from "../jobs/ReviewRounds.vue";
import { videoDownloadPath } from "../jobs/download";
import { REPROCESS_COPY, runVideoProcessing } from "../captions/reprocess";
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
import { windowStorage } from "../../core/storage";
import { createWorkspaceClient } from "../../api/clients/workspace";
import type { FolderListItem } from "../../api/types";
import "./panelCatalog";
// W09 panel registrations (self-registering modules; see captionPanels.ts).
import "../captions/captionPanels";
import "../chapters/chapterPanels";
import "../reading/readingPanels";
// W10 Ask AI registration (askPanels.ts — same self-registering pattern).
import "../ask/askPanels";
import { WORKSPACE_LOGOUT_DRAFT_WARNING, useWorkspaceConfirm } from "./confirmation";
import {
  ASSISTANT_WIDTH_MAX,
  ASSISTANT_WIDTH_MIN,
  clampAssistantWidth,
  clampSidebarWidth,
  readAssistantWidth,
  readSidebarCollapsed,
  readSidebarWidth,
  SIDEBAR_WIDTH_MAX,
  SIDEBAR_WIDTH_MIN,
  writeAssistantWidth,
  writeSidebarCollapsed,
  writeSidebarWidth,
} from "./layoutPreferences";
import {
  getWorkspacePanel,
  resolveWorkspacePanelComponent,
  useWorkspacePanels,
  type WorkspacePanelDescriptor,
} from "./panels";
import type { UnavailableNoticer } from "../player/playback";
import type { ShareManagerTarget } from "../sharing/shareState";

const FolderDialog = loadDialogOnDemand(() => import("../library/FolderDialog.vue"));
const VideoTagsDialog = loadDialogOnDemand(() => import("../library/VideoTagsDialog.vue"));
const UploadDialog = loadDialogOnDemand(() => import("../upload/UploadDialog.vue"));
const AudioExportDialog = loadDialogOnDemand(() => import("../audio/AudioExportDialog.vue"));
const ReportProblemDialog = loadDialogOnDemand(() => import("../feedback/ReportProblemDialog.vue"));
const TranslationPreviewDialog = loadDialogOnDemand(() => import("../captions/TranslationPreviewDialog.vue"));
const ShareManagerDialog = loadDialogOnDemand(() => import("../sharing/ShareManagerDialog.vue"));
const RenameVideoDialog = loadDialogOnDemand(() => import("./RenameVideoDialog.vue"));
const ReadingVoiceSettingsDialog = loadDialogOnDemand(() => import("../reading/ReadingVoiceSettingsDialog.vue"));
const WorkspaceAppearanceDialog = loadDialogOnDemand(() => import("./WorkspaceAppearanceDialog.vue"));
const WorkspaceShortcutsDialog = loadDialogOnDemand(() => import("./WorkspaceShortcutsDialog.vue"));
const VideoDownloadOptions = loadOnDemand(() => import("../jobs/VideoDownloadOptions.vue"));
const AskPromptReviewEntry = loadOnDemand(() => import("../ask/AskPromptReviewEntry.vue"));

const props = defineProps({
  /** Engine-loader seam forwarded to the stage panel (P4 contract). */
  loadEngine: { type: Function as PropType<(() => Promise<void>) | null>, default: null },
  /** Update-notice seam forwarded to the stage panel's PlayerShell (X15). */
  updateNotice: { type: Object as PropType<UnavailableNoticer | null>, default: null },
  afterLogout: { type: Function as PropType<() => void>, default: () => window.location.reload() },
});

const store = useLibraryStore();
const session = useSessionStore();
const captions = useCaptionsStore();
const jobs = useJobsStore();
const upload = useUploadStore();
const toast = useToast();
const confirmAction = useWorkspaceConfirm();
useLibraryNotifier();

/* ── panel hosts (features/workspace/panels.ts) ───────────────────────── */

const panels = useWorkspacePanels();
const sidebarPanels = computed(() => panels.value.filter((panel) => panel.placement === "sidebar"));
const stagePanels = computed(() => panels.value.filter((panel) => panel.placement === "stage"));
const askPanel = computed(() => panels.value.find((panel) => panel.id === "ask") ?? null);
const askPanelComponent = computed(() =>
  askPanel.value ? resolveWorkspacePanelComponent(askPanel.value) : null);
const toolPanels = computed(() => panels.value.filter(
  (panel) => panel.placement === "tool" && !["ask", "caption-settings", "reading"].includes(panel.id),
));
const captionTools = new Set(["subtitles", "subtitle-layout", "glossary"]);
const videoTools = new Set([...captionTools, "chapters"]);
const emptyToolPanels = computed(() => toolPanels.value.filter((panel) => !videoTools.has(panel.id)));
const moreToolGroups = computed(() => [
  { label: "字幕工具", panels: toolPanels.value.filter((panel) => captionTools.has(panel.id)) },
  { label: "學習與處理", panels: toolPanels.value.filter((panel) => !captionTools.has(panel.id)) },
]);
const toolMenuButtonIds: Readonly<Record<string, string>> = {
  jobs: "jobCenterButton",
  subtitles: "subtitleEditorButton",
  "subtitle-layout": "subtitleLayoutButton",
  glossary: "glossaryButton",
  chapters: "chaptersButton",
};
function toolMenuButtonId(id: string): string {
  return toolMenuButtonIds[id] ?? `workspaceTool-${id}`;
}
const askPanelOpen = ref(false);
const askPanelMounted = ref(false);
const askPanelOpener = ref<HTMLElement | null>(null);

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

async function changeTool(panel: WorkspacePanelDescriptor | null): Promise<void> {
  if (activeTool.value === panel) return;
  // E05/X12: switching tools replaces the mounted editor — a dirty inline
  // draft would die with the unmount, so the same guard as closeTool applies.
  const instance: unknown = toolPanelRef.value;
  if (isDraftGuarded(instance) && instance.isDirty()) {
    if (!await confirmAction("編輯內容尚未儲存。", {
      title: "放棄編輯變更？", label: "放棄變更", destructive: true,
    }) || toolPanelRef.value !== instance) return;
    instance.discardDraft();
  }
  activeTool.value = panel;
}

/** W09 openers (字幕／小節／閱讀) — legacy buttons call the same registry. */
function openPanelById(id: string, fromMoreMenu = false): void {
  closeMoreMenu(fromMoreMenu);
  if (id === "ask") {
    closeMobileLibrary();
    if (!askPanelOpen.value) {
      askPanelOpener.value = fromMoreMenu
        ? moreMenuButton.value
        : document.activeElement instanceof HTMLElement ? document.activeElement : null;
    }
    const wasMounted = askPanelMounted.value;
    askPanelMounted.value = true;
    askPanelOpen.value = true;
    if (wasMounted) {
      void nextTick(() => document.querySelector<HTMLElement>('[data-testid="ask-input"]')?.focus({ preventScroll: true }));
    }
    return;
  }
  const panel = getWorkspacePanel(id);
  if (panel) void changeTool(panel);
}

function closeAskPanel(): void {
  askPanelOpen.value = false;
  const opener = askPanelOpener.value;
  askPanelOpener.value = null;
  void nextTick(() => {
    if (opener?.isConnected) opener.focus();
  });
}

function toggleAskPanel(): void {
  if (askPanelOpen.value) {
    closeAskPanel();
    return;
  }
  openPanelById("ask");
}

function onAskPanelKeydown(event: KeyboardEvent): void {
  if (!mobileViewport.value || !askPanelOpen.value) return;
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    closeAskPanel();
    return;
  }
  if (event.key !== "Tab") return;
  const panel = event.currentTarget instanceof HTMLElement ? event.currentTarget : null;
  if (!panel) return;
  const focusable = Array.from(panel.querySelectorAll<HTMLElement>(
    "a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex='-1'])",
  )).filter((element) => !element.closest("[hidden]") && element.getAttribute("aria-hidden") !== "true");
  if (focusable.length === 0) {
    event.preventDefault();
    panel.focus();
    return;
  }
  const first = focusable[0];
  const last = focusable[focusable.length - 1];
  if (event.shiftKey && (document.activeElement === first || !panel.contains(document.activeElement))) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && (document.activeElement === last || !panel.contains(document.activeElement))) {
    event.preventDefault();
    first.focus();
  }
}

/** E05: closing a dirty editor asks first and clears only on confirmation. */
function closeTool(): Promise<void> {
  return changeTool(null);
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

const moreMenuOpen = ref(false);
const moreMenuButton = ref<HTMLButtonElement | null>(null);
const exportMenuOpen = ref(false);
const exportLanguageDefault = computed(() => captions.exportLanguageDefault());

function videoDownloadHref(): string {
  return currentVideo.value ? videoDownloadPath(currentVideo.value.id) : "#";
}

function toggleMoreMenu(event: MouseEvent): void {
  if (event.currentTarget instanceof HTMLButtonElement) {
    moreMenuButton.value = event.currentTarget;
  }
  moreMenuOpen.value = !moreMenuOpen.value;
  if (!moreMenuOpen.value) exportMenuOpen.value = false;
}

function closeMoreMenu(restoreFocus = false): void {
  moreMenuOpen.value = false;
  exportMenuOpen.value = false;
  if (restoreFocus) moreMenuButton.value?.focus();
}

function onMoreMenuKeydown(event: KeyboardEvent): void {
  if (!moreMenuOpen.value) return;
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    closeMoreMenu(true);
    return;
  }
  if (event.target instanceof HTMLSelectElement || !["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
  const wrap = event.currentTarget instanceof HTMLElement ? event.currentTarget : null;
  const items = Array.from(wrap?.querySelectorAll<HTMLElement>(
    "button:not([disabled]):not([hidden]), a[href]:not([hidden]), select:not([disabled]):not([hidden])",
  ) ?? []).filter((item) => !item.closest("[hidden]"));
  if (items.length === 0) return;
  const activeIndex = items.indexOf(document.activeElement as HTMLElement);
  let nextIndex: number;
  if (event.key === "Home") nextIndex = 0;
  else if (event.key === "End") nextIndex = items.length - 1;
  else if (event.key === "ArrowDown") nextIndex = activeIndex < 0 ? 0 : (activeIndex + 1) % items.length;
  else nextIndex = activeIndex < 0 ? items.length - 1 : (activeIndex - 1 + items.length) % items.length;
  event.preventDefault();
  items[nextIndex]?.focus();
}

function onDocumentClick(event: MouseEvent): void {
  const target = event.target;
  if (target instanceof Element && target.closest(".workspace-more-wrap")) return;
  closeMoreMenu();
}

document.addEventListener("click", onDocumentClick);

document.addEventListener("keydown", onWorkspaceShortcutKeydown);

onBeforeUnmount(() => {
  document.removeEventListener("click", onDocumentClick);
  document.removeEventListener("keydown", onWorkspaceShortcutKeydown);
});

/* ── study topbar (app.ts:1013-1028 renderVideoTitle, :2085-2087) ────── */

const currentVideo = computed(() => store.currentVideo);
const startingAudio = ref(false);
const audioReviewRounds = ref(DEFAULT_REVIEW_ROUNDS);
watch(() => currentVideo.value?.id, () => { audioReviewRounds.value = DEFAULT_REVIEW_ROUNDS; });
const audioNeedsProcessing = computed(() =>
  Boolean(currentVideo.value?.playerMedia?.playback?.background && currentVideo.value.segmentCount === 0
    && !jobs.activeJobs.some((job) => job.videoId === currentVideo.value?.id)));

async function startAudioProcessing(): Promise<void> {
  const video = currentVideo.value;
  if (!video || captions.videoId !== video.id || !audioNeedsProcessing.value || startingAudio.value) return;
  startingAudio.value = true;
  try {
    const queued = await runVideoProcessing({
      hasMedia: video.hasMedia,
      transcriptionAvailable: Boolean(session.capabilities?.transcriptionAvailable),
      aiAvailable: Boolean(session.capabilities?.aiAvailable),
      hasSegments: captions.segments.length > 0,
      language: captions.language,
      confirm: () => false, // A revision appeared. The subtitle editor can confirm a rerun.
      isCurrent: () => currentVideo.value?.id === video.id && currentVideo.value.mediaKey === video.mediaKey,
      notify: (message, isError) => toast.show(isError ? "error" : "success", message),
      start: async (selection) => { await captions.startVideoProcessing(selection, audioReviewRounds.value); },
    });
    if (queued) await jobs.refreshActive();
  } finally {
    startingAudio.value = false;
  }
}

const audioExportClient = createAudioExportClient(createWorkspaceClient());
const audioExportTargetId = ref("");
const audioExportOpen = ref(false);
const titleShown = computed(() => videoTitleText(store.displayedVideo));
const titleOriginal = computed(() => collapseSpaces(store.displayedVideo?.title ?? ""));
const openingLabel = computed(() => store.pendingVideo
  ? `正在開啟「${videoTitleText(store.pendingVideo)}」…`
  : "正在開啟影片…");
const updatingVideo = computed(() => Boolean(currentVideo.value && store.videoEdits.has(currentVideo.value.id)));
const favorite = computed(() => store.displayedVideo?.favorite === true);
const favoriteLabel = computed(() => favorite.value ? "移除我的最愛" : "加入我的最愛");
const titleDiffers = computed(() => Boolean(titleOriginal.value) && titleOriginal.value !== titleShown.value);
const breadcrumbText = computed(() =>
  titleDiffers.value ? `${titleShown.value}（原文：${titleOriginal.value}）` : titleShown.value);
const safeSourceHref = computed(() => {
  const source = currentVideo.value?.sourceUrl?.trim();
  if (!source) return "";
  try {
    const parsed = new URL(source);
    return parsed.protocol === "http:" || parsed.protocol === "https:" ? parsed.href : "";
  } catch {
    return "";
  }
});
const currentFolder = computed(() => {
  const folderId = currentVideo.value?.folderId;
  return folderId ? store.folders.find((folder) => folder.id === folderId) ?? null : null;
});
const reportProblemOpen = ref(false);
const shareTarget = ref<ShareManagerTarget | null>(null);
const renameTarget = ref<{ id: string; title: string } | null>(null);
const tagsTargetId = ref("");
const tagsDialogOpen = ref(false);
const appearanceOpen = ref(false);
const readingVoiceSettingsOpen = ref(false);
const shortcutsOpen = ref(false);

function openRenameDialog(): void {
  const video = currentVideo.value;
  if (!video) return;
  closeMoreMenu(true);
  renameTarget.value = { id: video.id, title: video.title };
}

function closeRenameDialog(): void {
  renameTarget.value = null;
}

function openTagsDialog(): void {
  const video = currentVideo.value;
  if (!video) return;
  closeMoreMenu(true);
  tagsTargetId.value = video.id;
  tagsDialogOpen.value = true;
}

function closeTagsDialog(): void {
  tagsDialogOpen.value = false;
  tagsTargetId.value = "";
}

function openAudioExportDialog(): void {
  const video = currentVideo.value;
  if (!video) return;
  closeMoreMenu(true);
  audioExportTargetId.value = video.id;
  audioExportOpen.value = true;
}

function closeAudioExportDialog(): void {
  audioExportOpen.value = false;
  audioExportTargetId.value = "";
}

function openReportProblem(): void {
  closeMoreMenu(true);
  reportProblemOpen.value = true;
}

function openCurrentFolderDialog(): void {
  if (!currentFolder.value) return;
  closeMoreMenu(true);
  openFolderDialog(currentFolder.value);
}

function openShareManager(): void {
  const video = currentVideo.value;
  if (!video) return;
  closeMoreMenu(true);
  shareTarget.value = { id: video.id, name: titleShown.value };
}

function openAppearanceDialog(): void {
  closeMoreMenu(true);
  appearanceOpen.value = true;
}

function openShortcutsDialog(): void {
  if (moreMenuOpen.value) closeMoreMenu(true);
  shortcutsOpen.value = true;
}

function focusLibrarySearch(): void {
  if (mobileViewport.value) {
    mobileLibraryOpen.value = true;
  } else if (sidebarCollapsed.value) {
    sidebarCollapsed.value = false;
    writeSidebarCollapsed(workspaceStorage, false);
  }
  void nextTick(() => document.getElementById("librarySearch")?.focus({ preventScroll: true }));
}

function onWorkspaceShortcutKeydown(event: KeyboardEvent): void {
  const isHelp = event.key === "?";
  const isLibrarySearch = event.key === "/";
  if ((!isHelp && !isLibrarySearch) || event.isComposing || event.defaultPrevented
    || event.metaKey || event.ctrlKey || event.altKey
    || document.fullscreenElement
    || (mobileViewport.value && askPanelOpen.value)
    || (mobileViewport.value && mobileLibraryOpen.value && isHelp)
    || document.querySelector(".vidora-dialog-backdrop")) return;
  const target = event.target instanceof HTMLElement ? event.target : null;
  if (target && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName))) return;
  event.preventDefault();
  if (isLibrarySearch) focusLibrarySearch();
  else openShortcutsDialog();
}

watch(() => currentVideo.value?.id ?? "", (id) => {
  closeMoreMenu();
  if (shareTarget.value && shareTarget.value.id !== id) shareTarget.value = null;
});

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
  if (!video || localMoveTarget.value || updatingVideo.value || !folderId || folderId === video.folderId) return;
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

/* ── sidebar chrome and resize controller ─────────────────────────────── */

const workspaceStorage = windowStorage("local");
const sidebarWidth = ref(readSidebarWidth(workspaceStorage, 320));
const assistantWidth = ref(readAssistantWidth(workspaceStorage, 400));
const sidebarCollapsed = ref(readSidebarCollapsed(workspaceStorage));
const mobileLibraryOpen = ref(false);
const mobileViewport = ref(isMobileWorkspace());
watch([mobileViewport, askPanelOpen], ([isMobile, isOpen]) => {
  if (!isMobile || !isOpen) return;
  void nextTick(() => {
    const panel = document.getElementById("workspaceAskDock");
    if (panel && !panel.contains(document.activeElement)) {
      panel.querySelector<HTMLElement>('[data-testid="ask-input"]')?.focus({ preventScroll: true });
    }
  });
});
const sidebarResizing = ref(false);
const assistantResizing = ref(false);
let pointerStartX = 0;
let pointerStartWidth = 0;

function isMobileWorkspace(): boolean {
  return typeof window.matchMedia === "function"
    ? window.matchMedia("(max-width: 980px)").matches
    : window.innerWidth <= 980;
}

function toggleSidebar(): void {
  if (isMobileWorkspace()) {
    if (mobileLibraryOpen.value) {
      closeMobileLibrary(true);
      return;
    }
    mobileLibraryOpen.value = true;
    void nextTick(() => {
      document.getElementById("librarySearch")?.focus({ preventScroll: true });
    });
    return;
  }
  sidebarCollapsed.value = !sidebarCollapsed.value;
  writeSidebarCollapsed(workspaceStorage, sidebarCollapsed.value);
}

function closeMobileLibrary(restoreFocus = false): void {
  mobileLibraryOpen.value = false;
  if (restoreFocus) {
    void nextTick(() => document.getElementById("mobileLibraryButton")?.focus({ preventScroll: true }));
  }
}

function onSidebarKeydown(event: KeyboardEvent): void {
  if (!mobileViewport.value || !mobileLibraryOpen.value || event.key !== "Tab") return;
  const sidebar = event.currentTarget instanceof HTMLElement ? event.currentTarget : null;
  if (!sidebar) return;
  const focusable = Array.from(sidebar.querySelectorAll<HTMLElement>(
    "a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex='-1'])",
  )).filter((element) => !element.closest("[hidden]") && element.getAttribute("aria-hidden") !== "true");
  if (focusable.length === 0) {
    event.preventDefault();
    sidebar.focus();
    return;
  }
  const first = focusable[0];
  const last = focusable[focusable.length - 1];
  if (event.shiftKey && (document.activeElement === first || !sidebar.contains(document.activeElement))) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && (document.activeElement === last || !sidebar.contains(document.activeElement))) {
    event.preventDefault();
    first.focus();
  }
}

function onSidebarPointerMove(event: PointerEvent): void {
  if (!sidebarResizing.value) return;
  sidebarWidth.value = clampSidebarWidth(pointerStartWidth + event.clientX - pointerStartX);
}

function stopSidebarResize(): void {
  if (!sidebarResizing.value) return;
  sidebarResizing.value = false;
  window.removeEventListener("pointermove", onSidebarPointerMove);
  window.removeEventListener("pointerup", stopSidebarResize);
  window.removeEventListener("pointercancel", stopSidebarResize);
  writeSidebarWidth(workspaceStorage, sidebarWidth.value);
}

function onSidebarPointerDown(event: PointerEvent): void {
  if (isMobileWorkspace() || event.button !== 0) return;
  event.preventDefault();
  pointerStartX = event.clientX;
  pointerStartWidth = sidebarWidth.value;
  sidebarResizing.value = true;
  window.addEventListener("pointermove", onSidebarPointerMove);
  window.addEventListener("pointerup", stopSidebarResize);
  window.addEventListener("pointercancel", stopSidebarResize);
}

function onSidebarResizeKeydown(event: KeyboardEvent): void {
  const step = event.shiftKey ? 32 : 10;
  if (event.key === "ArrowLeft") sidebarWidth.value = clampSidebarWidth(sidebarWidth.value - step);
  else if (event.key === "ArrowRight") sidebarWidth.value = clampSidebarWidth(sidebarWidth.value + step);
  else if (event.key === "Home") sidebarWidth.value = SIDEBAR_WIDTH_MIN;
  else if (event.key === "End") sidebarWidth.value = SIDEBAR_WIDTH_MAX;
  else return;
  event.preventDefault();
  writeSidebarWidth(workspaceStorage, sidebarWidth.value);
}

function onAssistantResizePointerMove(event: PointerEvent): void {
  if (!assistantResizing.value) return;
  assistantWidth.value = clampAssistantWidth(pointerStartWidth + pointerStartX - event.clientX);
}

function stopAssistantResize(): void {
  if (!assistantResizing.value) return;
  assistantResizing.value = false;
  window.removeEventListener("pointermove", onAssistantResizePointerMove);
  window.removeEventListener("pointerup", stopAssistantResize);
  window.removeEventListener("pointercancel", stopAssistantResize);
  writeAssistantWidth(workspaceStorage, assistantWidth.value);
}

function onAssistantResizePointerDown(event: PointerEvent): void {
  if (isMobileWorkspace() || event.button !== 0) return;
  event.preventDefault();
  pointerStartX = event.clientX;
  pointerStartWidth = assistantWidth.value;
  assistantResizing.value = true;
  window.addEventListener("pointermove", onAssistantResizePointerMove);
  window.addEventListener("pointerup", stopAssistantResize);
  window.addEventListener("pointercancel", stopAssistantResize);
}

function onAssistantResizeKeydown(event: KeyboardEvent): void {
  const step = event.shiftKey ? 32 : 10;
  if (event.key === "ArrowLeft") assistantWidth.value = clampAssistantWidth(assistantWidth.value + step);
  else if (event.key === "ArrowRight") assistantWidth.value = clampAssistantWidth(assistantWidth.value - step);
  else if (event.key === "Home") assistantWidth.value = ASSISTANT_WIDTH_MIN;
  else if (event.key === "End") assistantWidth.value = ASSISTANT_WIDTH_MAX;
  else return;
  event.preventDefault();
  writeAssistantWidth(workspaceStorage, assistantWidth.value);
}

function onShellKeydown(event: KeyboardEvent): void {
  if (event.key === "Escape" && mobileLibraryOpen.value) closeMobileLibrary(true);
}

function onViewportResize(): void {
  mobileViewport.value = isMobileWorkspace();
  if (!mobileViewport.value) mobileLibraryOpen.value = false;
}

document.addEventListener("keydown", onShellKeydown);
window.addEventListener("resize", onViewportResize);

const sidebarToggleLabel = computed(() => mobileViewport.value
  ? (mobileLibraryOpen.value ? "關閉影片庫" : "開啟影片庫")
  : (sidebarCollapsed.value ? "展開媒體庫" : "收合媒體庫"));
const sidebarExpanded = computed(() => mobileViewport.value ? mobileLibraryOpen.value : !sidebarCollapsed.value);
const sidebarStyle = computed(() => ({
  "--sidebar-width": `${sidebarWidth.value}px`,
  "--assistant-width": `${assistantWidth.value}px`,
}));

watch(
  () => currentVideo.value?.id ?? "",
  (id) => {
    if (id) closeMobileLibrary(mobileViewport.value && mobileLibraryOpen.value);
  },
);

onBeforeUnmount(() => {
  stopSidebarResize();
  stopAssistantResize();
  document.removeEventListener("keydown", onShellKeydown);
  window.removeEventListener("resize", onViewportResize);
});

/* ── session block (app.ts:796-804 renderSession) ─────────────────────── */

const sessionName = computed(() => session.info?.displayName ?? "");
const sessionEmail = computed(() => session.info?.email ?? "");
const sessionVisible = computed(() => session.info?.authEnabled === true);
const adminVisible = computed(() => session.isAuthenticated && session.info?.adminRole === true);
const libraryLoaded = mountOnFirstUse(() => store.status === "ready" || store.status === "error");

const folderDialogMounted = mountOnFirstUse(() => folderDialogOpen.value);
const tagsDialogMounted = mountOnFirstUse(() => tagsDialogOpen.value);
const audioExportMounted = mountOnFirstUse(() => audioExportOpen.value);
const reportProblemMounted = mountOnFirstUse(() => reportProblemOpen.value);
const renameDialogMounted = mountOnFirstUse(() => renameTarget.value !== null);
const shareManagerMounted = mountOnFirstUse(() => shareTarget.value !== null);
const readingVoiceSettingsMounted = mountOnFirstUse(() => readingVoiceSettingsOpen.value);
const appearanceMounted = mountOnFirstUse(() => appearanceOpen.value);
const shortcutsMounted = mountOnFirstUse(() => shortcutsOpen.value);
const uploadDialogMounted = mountOnFirstUse(() => addVideoOpen.value);
const translationPreviewMounted = mountOnFirstUse(() => translationPreviewOpen.value);

let signingOut = false;

async function logout(): Promise<void> {
  if (signingOut) return;
  signingOut = true;
  try {
    if (store.guardActive() && !await confirmAction(
      WORKSPACE_LOGOUT_DRAFT_WARNING,
      { title: "離開工作區並登出？", label: "登出", destructive: true },
    )) return;
    await createWorkspaceClient().logout(false);
    props.afterLogout();
  } catch (cause) {
    toast.show("error", libraryErrorMessage(cause));
  } finally {
    signingOut = false;
  }
}
</script>

<template>
  <div
    id="appShell"
    class="app-shell"
    :class="{
      authenticated: sessionVisible,
      'sidebar-collapsed': sidebarCollapsed,
      'mobile-library-open': mobileLibraryOpen,
      'sidebar-resizing': sidebarResizing,
      'assistant-resizing': assistantResizing,
    }"
    :style="sidebarStyle"
    data-testid="workspace-shell"
  >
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
      <symbol id="i-clock" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></symbol>
      <symbol id="i-log-out" viewBox="0 0 24 24"><path d="M10 4H6.500A1.500 1.500 0 0 0 5 5.500v13A1.500 1.500 0 0 0 6.500 20H10"/><path d="M15 8l4 4-4 4M19 12H9"/></symbol>
      <symbol id="i-arrow-right" viewBox="0 0 24 24"><path d="M5 12h14M13 6l6 6-6 6"/></symbol>
      <symbol id="i-book-open" viewBox="0 0 24 24"><path d="M12 7v13"/><path d="M3 5.5A1.5 1.5 0 0 1 4.5 4H9a3 3 0 0 1 3 3v13a3 3 0 0 0-3-3H4.5A1.5 1.5 0 0 1 3 15.5z"/><path d="M21 5.5A1.5 1.5 0 0 0 19.5 4H15a3 3 0 0 0-3 3v13a3 3 0 0 1 3-3h4.5a1.5 1.5 0 0 0 1.5-1.5z"/></symbol>
      <symbol id="i-languages" viewBox="0 0 24 24"><path d="M4 6h9M8.5 4v2"/><path d="M6 6c.4 3.2 2.600 5.700 6 7.500"/><path d="M11.500 6c-.6 3.400-3 6.200-7 8"/><path d="m13 20 4-9 4 9M14.500 17h5"/></symbol>
      <symbol id="i-sliders" viewBox="0 0 24 24"><path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/></symbol>
      <symbol id="i-sparkles" viewBox="0 0 24 24"><path d="M10 4.5 11.8 9.2 16.5 11l-4.7 1.8L10 17.5l-1.8-4.7L3.5 11l4.7-1.8z"/><path d="M18 3.5v4M16 5.5h4"/><path d="M18 16.5v4M16 18.5h4"/></symbol>
      <symbol id="i-camera" viewBox="0 0 24 24"><path d="M4.500 8H7l1.500-2h7L17 8h2.500A1.500 1.500 0 0 1 21 9.500v8A1.500 1.500 0 0 1 19.500 19h-15A1.500 1.500 0 0 1 3 17.500v-8A1.500 1.500 0 0 1 4.500 8z"/><circle cx="12" cy="13" r="3.200"/></symbol>
      <symbol id="i-globe" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3c2.500 2.600 3.800 5.600 3.800 9s-1.300 6.400-3.800 9c-2.500-2.600-3.800-5.600-3.800-9S9.500 5.600 12 3z"/></symbol>
      <symbol id="i-arrow-up" viewBox="0 0 24 24"><path d="M12 19V5M6 11l6-6 6 6"/></symbol>
      <symbol id="i-chevron-down" viewBox="0 0 24 24"><path d="m6 9 6 6 6-6"/></symbol>
      <symbol id="i-more" viewBox="0 0 24 24"><circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/></symbol>
    </svg>

    <button
      v-if="mobileLibraryOpen"
      class="mobile-library-scrim"
      type="button"
      tabindex="-1"
      aria-hidden="true"
      aria-label="關閉影片庫"
      @click="closeMobileLibrary(true)"
    />

    <aside
      id="workspaceSidebar"
      class="sidebar"
      :role="mobileViewport && mobileLibraryOpen ? 'dialog' : 'complementary'"
      :aria-modal="mobileViewport && mobileLibraryOpen ? 'true' : undefined"
      aria-label="影片庫"
      :inert="mobileViewport && !mobileLibraryOpen ? true : undefined"
      @keydown="onSidebarKeydown"
    >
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
          :aria-expanded="sidebarExpanded ? 'true' : 'false'"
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
        @add-video="openAddVideo"
      />

      <div class="sidebar-bottom">
        <a id="adminNavLink" class="admin-link" href="/admin" :hidden="!adminVisible">
          <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-shield"/></svg><span>管理員後台</span>
        </a>
        <div id="globalSession" class="global-session" :hidden="!sessionVisible" :title="sessionEmail ? `已登入：${sessionEmail}` : ''">
          <span class="session-identity">
            <span id="sessionName" class="session-name" :hidden="!sessionName">{{ sessionName }}</span>
            <span id="sessionEmail" class="session-email">{{ sessionEmail }}</span>
          </span>
          <nav class="session-actions" aria-label="帳號選項">
            <button v-if="session.isAuthenticated" id="readingVoiceSettingsButton" class="session-action" type="button" @click="readingVoiceSettingsOpen = true">設定</button>
            <AccountSecurityPanel :after-logout="props.afterLogout" :has-workspace-draft="store.guardActive" />
            <AskPromptReviewEntry v-if="sessionVisible && libraryLoaded" />
            <a class="session-action" href="/history" title="查看觀看紀錄">
              <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-clock"/></svg><span>觀看紀錄</span>
            </a>
            <button id="logoutButton" class="session-action session-action-logout" type="button" title="登出帳號" @click="logout">
              <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-log-out"/></svg><span>登出</span>
            </button>
          </nav>
        </div>
      </div>
      <div
        class="sidebar-resize-handle"
        role="separator"
        aria-orientation="vertical"
        aria-label="調整影片庫寬度"
        :aria-valuemin="SIDEBAR_WIDTH_MIN"
        :aria-valuemax="SIDEBAR_WIDTH_MAX"
        :aria-valuenow="sidebarWidth"
        :hidden="mobileViewport || sidebarCollapsed"
        tabindex="0"
        data-testid="sidebar-resize-handle"
        @pointerdown="onSidebarPointerDown"
        @keydown="onSidebarResizeKeydown"
      />
    </aside>

    <main class="main-area" :inert="mobileViewport && mobileLibraryOpen ? true : undefined">
      <header
        v-if="mobileViewport"
        class="workspace-mobile-header"
        :inert="mobileLibraryOpen || askPanelOpen ? true : undefined"
      >
        <button
          id="mobileLibraryButton"
          class="mobile-library-button"
          type="button"
          :aria-label="sidebarToggleLabel"
          aria-controls="workspaceSidebar"
          :aria-expanded="mobileLibraryOpen ? 'true' : 'false'"
          @click="toggleSidebar"
        >
          <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-menu"/></svg>
        </button>
        <span class="workspace-mobile-title" :title="currentVideo ? titleShown : '選擇影片'">
          {{ currentVideo ? titleShown : "選擇影片" }}
        </span>
        <button
          v-if="mobileViewport && currentVideo"
          id="mobileFavoriteButton"
          class="icon-button favorite-button workspace-mobile-favorite"
          type="button"
          :aria-label="favoriteLabel"
          :aria-pressed="favorite"
          :aria-busy="updatingVideo ? 'true' : undefined"
          :disabled="updatingVideo"
          @click="toggleFavorite"
        >{{ favorite ? '★' : '☆' }}</button>
        <button id="mobileAddVideoButton" class="workspace-mobile-add" type="button" @click="openAddVideo">
          <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-plus"/></svg>
          <span>新增</span>
        </button>
      </header>
      <BaseLoading v-if="store.pendingVideoId" class="workspace-action-status" :label="openingLabel" />
      <div id="emptyState" class="empty-state" :hidden="currentVideo !== null" :inert="mobileViewport && askPanelOpen ? true : undefined">
        <h1>今天，想學點什麼？<br><em>從你選擇的影片開始。</em></h1>
        <p class="empty-copy">從影片庫選擇一部影片，或加入新的學習素材。<br class="desktop-only">不會自動開啟影片，學習步調由你決定。</p>
        <div class="empty-actions-row">
          <AddVideoEntry label="新增學習影片" variant="primary" icon="arrow-right" @activate="openAddVideo" />
          <AddVideoEntry label="或貼上影片網址匯入" variant="text" @activate="openAddVideo" />
          <div v-if="currentVideo === null" class="workspace-more-wrap workspace-empty-more-wrap" @keydown="onMoreMenuKeydown">
            <button
              id="workspaceEmptyMoreButton"
              class="tool-button workspace-more-button workspace-empty-more-button"
              type="button"
              aria-controls="workspaceEmptyMoreMenu"
              :aria-expanded="moreMenuOpen ? 'true' : 'false'"
              @click.stop="toggleMoreMenu($event)"
            >更多工具</button>
            <div id="workspaceEmptyMoreMenu" class="workspace-more-panel workspace-empty-more-panel" :hidden="!moreMenuOpen" @click.stop>
              <section class="workspace-more-group" aria-label="學習與處理">
                <h2>學習與處理</h2>
                <div class="workspace-more-items">
                  <button
                    v-for="panel in emptyToolPanels"
                    :id="toolMenuButtonId(panel.id)"
                    :key="panel.id"
                    class="tool-button"
                    type="button"
                    :data-panel-id="panel.id"
                    :title="panel.title"
                    @click="openPanelById(panel.id, true)"
                  >
                    <svg class="icon" aria-hidden="true" focusable="false"><use :href="`#${panel.icon}`"/></svg>
                    <span>{{ panel.label }}</span>
                    <span
                      v-if="panel.id === 'jobs'"
                      id="activeJobBadge"
                      class="job-center-badge"
                      data-testid="active-job-badge"
                      :hidden="activeJobCount === 0"
                    >{{ activeJobBadgeText }}</span>
                  </button>
                </div>
              </section>
              <section class="workspace-more-group" aria-label="顯示與支援">
                <h2>顯示與支援</h2>
                <div class="workspace-more-items">
                  <button id="workspaceAppearanceButton" class="tool-button" type="button" @click="openAppearanceDialog">外觀設定</button>
                  <button id="workspaceShortcutsButton" class="tool-button" type="button" @click="openShortcutsDialog">鍵盤快捷鍵</button>
                  <button id="reportProblemButton" class="tool-button" type="button" @click="openReportProblem">回報問題</button>
                </div>
              </section>
            </div>
          </div>
        </div>
      </div>

      <section
        id="studyView"
        class="study-view"
        :class="{ 'assistant-collapsed': !askPanelOpen }"
        :hidden="currentVideo === null"
        :inert="store.pendingVideoId ? true : undefined"
      >
        <header class="topbar" :inert="mobileViewport && askPanelOpen ? true : undefined">
          <div class="workspace-info">
            <div class="title-row">
              <h1 id="videoTitle" :title="titleDiffers ? `原文：${titleOriginal}` : ''">{{ titleShown }}</h1>
              <button
                id="favoriteButton"
                class="icon-button favorite-button"
                type="button"
                :aria-label="favoriteLabel"
                :aria-pressed="favorite"
                :aria-busy="updatingVideo ? 'true' : undefined"
                :title="favoriteLabel"
                :disabled="updatingVideo"
                @click="toggleFavorite"
              >{{ favorite ? '★' : '☆' }}</button>
            </div>
            <p id="videoOriginalTitle" class="video-original-title" :hidden="!titleDiffers">{{ titleDiffers ? `原文：${titleOriginal}` : '' }}</p>
            <span id="breadcrumbTitle" class="sr-only">{{ breadcrumbText }}</span>
            <div v-if="store.displayedVideo?.tags.length" class="tag-editor">
              <span class="tag-chips">
                <button
                  v-for="tag in store.displayedVideo.tags"
                  :key="tag"
                  class="tag-label"
                  type="button"
                  title="以此標籤篩選媒體庫"
                  @click="store.toggleTagFilter(tag)"
                >{{ tag }}</button>
              </span>
            </div>
          </div>
          <nav class="workspace-toolbar" aria-label="影片工具">
            <button
              v-if="currentVideo"
              id="readingButton"
              class="tool-button workspace-reading-button"
              type="button"
              @click="openPanelById('reading')"
            ><svg class="icon" aria-hidden="true" focusable="false"><use href="#i-book-open"/></svg><span class="tool-label">閱讀摘要與逐字稿</span></button>
            <button
              id="askAiToggleButton"
              class="tool-button tool-primary"
              type="button"
              title="開啟 Ask AI"
              :aria-expanded="askPanelOpen ? 'true' : 'false'"
              @click="toggleAskPanel"
            >
              <svg class="icon" aria-hidden="true" focusable="false"><use href="#i-sparkles"/></svg><span class="tool-label">Ask AI</span>
            </button>
            <div v-if="currentVideo" class="workspace-more-wrap" @keydown="onMoreMenuKeydown">
              <button
                id="moreMenuButton"
                class="tool-button workspace-more-button"
                type="button"
                aria-controls="workspaceMoreMenu"
                :aria-expanded="moreMenuOpen ? 'true' : 'false'"
                @click.stop="toggleMoreMenu($event)"
              ><svg class="icon" aria-hidden="true" focusable="false"><use href="#i-more"/></svg><span class="tool-label">更多</span></button>
              <div id="workspaceMoreMenu" class="workspace-more-panel" :hidden="!moreMenuOpen" @click.stop>
                <section class="workspace-more-group" aria-label="影片管理">
                  <h2>影片管理</h2>
                  <div class="workspace-more-items">
                    <button id="renameVideoButton" class="tool-button" type="button" @click="openRenameDialog">重新命名</button>
                    <button id="editVideoTagsButton" class="tool-button" type="button" @click="openTagsDialog">編輯標籤</button>
                    <button id="shareCurrentVideoButton" class="tool-button" type="button" @click="openShareManager">分享影片</button>
                    <a
                      v-if="safeSourceHref"
                      class="tool-button"
                      :href="safeSourceHref"
                      target="_blank"
                      rel="noopener noreferrer"
                    >開啟原始網址</a>
                    <button
                      id="refetchVideoButton"
                      class="tool-button"
                      type="button"
                      :disabled="!currentVideo.sourceUrl"
                      :title="currentVideo.sourceUrl ? '重新下載原始網址影片' : '只有網址匯入的影片可以重新取得'"
                      @click="refetchVideo"
                    >重新取得影片</button>
                    <button
                      id="manageCurrentFolderButton"
                      class="tool-button"
                      type="button"
                      :disabled="!currentFolder"
                      @click="openCurrentFolderDialog"
                    >管理目前資料夾</button>
                    <label class="move-video-action" :hidden="store.archived || store.activeFolders.length === 0">
                      <span>移至資料夾</span>
                      <select
                        id="moveVideoFolderSelect"
                        aria-label="將影片移至資料夾"
                        :value="moveTarget"
                        :disabled="updatingVideo || store.mutating"
                        :aria-busy="localMoveTarget ? 'true' : undefined"
                        @change="onMoveTargetChange"
                      >
                        <option
                          v-for="folder in store.activeFolders.filter((item) => !item.archived)"
                          :key="folder.id"
                          :value="folder.id"
                        >{{ folder.name }}</option>
                      </select>
                      <span v-if="localMoveTarget" class="library-hint" role="status">正在移動影片…</span>
                    </label>
                  </div>
                </section>
                <section v-for="group in moreToolGroups" :key="group.label" class="workspace-more-group" :aria-label="group.label">
                  <h2>{{ group.label }}</h2>
                  <div class="workspace-more-items">
                    <button
                      v-for="panel in group.panels"
                      :id="toolMenuButtonId(panel.id)"
                      :key="panel.id"
                      class="tool-button"
                      type="button"
                      :data-panel-id="panel.id"
                      :title="panel.title"
                      @click="openPanelById(panel.id, true)"
                    >
                      <svg class="icon" aria-hidden="true" focusable="false"><use :href="`#${panel.icon}`"/></svg>
                      <span>{{ panel.label }}</span>
                      <span
                        v-if="panel.id === 'jobs'"
                        id="activeJobBadge"
                        class="job-center-badge"
                        data-testid="active-job-badge"
                        :hidden="activeJobCount === 0"
                      >{{ activeJobBadgeText }}</span>
                    </button>
                  </div>
                </section>
                <section class="workspace-more-group" aria-label="匯出與下載">
                  <h2>匯出與下載</h2>
                  <div class="workspace-more-items">
                    <button
                      id="exportMenuButton"
                      class="tool-button"
                      type="button"
                      aria-controls="exportMenu"
                      :aria-expanded="exportMenuOpen ? 'true' : 'false'"
                      @click="exportMenuOpen = !exportMenuOpen"
                    >字幕與資料包</button>
                    <button id="audioExportButton" class="tool-button" type="button" @click="openAudioExportDialog">音訊匯出（MP3/M4A）</button>
                    <a id="downloadVideoLink" class="tool-button" :href="videoDownloadHref()" :hidden="!currentVideo?.hasMedia">下載目前影片</a>
                  </div>
                  <div id="exportMenu" :hidden="!exportMenuOpen">
                    <VideoDownloadOptions v-if="exportMenuOpen" :video-id="currentVideo.id" :default-language="exportLanguageDefault" />
                  </div>
                </section>
                <section class="workspace-more-group" aria-label="顯示與支援">
                  <h2>顯示與支援</h2>
                  <div class="workspace-more-items">
                    <button id="workspaceAppearanceButton" class="tool-button" type="button" @click="openAppearanceDialog">外觀設定</button>
                    <button id="workspaceShortcutsButton" class="tool-button" type="button" @click="openShortcutsDialog">鍵盤快捷鍵</button>
                    <button id="reportProblemButton" class="tool-button" type="button" @click="openReportProblem">回報問題</button>
                  </div>
                </section>
                <button id="deleteVideoButton" class="tool-button menu-danger" type="button" @click="deleteVideo">刪除影片</button>
              </div>
            </div>
          </nav>
        </header>

        <div class="study-content">
          <button
            v-if="mobileViewport && askPanelOpen"
            class="workspace-ask-scrim"
            type="button"
            tabindex="-1"
            aria-hidden="true"
            aria-label="關閉 Ask AI"
            @click="closeAskPanel"
          />
          <div class="study-grid">
            <div class="study-column" :inert="mobileViewport && askPanelOpen ? true : undefined">
              <!-- Fixed stage node (X09/P03): only data swaps; the <video> persists. -->
              <component
                :is="stageComponent"
                v-if="stageComponent"
                ref="stageRef"
                :data-panel-id="stagePanels[0].id"
                :load-engine="props.loadEngine"
                :update-notice="props.updateNotice"
                @upload-media="openUploadReplace"
                @open-caption-style="openPanelById('caption-settings')"
              />
              <ReviewRounds v-if="audioNeedsProcessing" v-model="audioReviewRounds" subject="翻譯與摘要" :disabled="startingAudio" />
              <button
                v-if="audioNeedsProcessing"
                type="button"
                class="tool-button"
                :disabled="startingAudio || session.capabilitiesPending || captions.videoId !== currentVideo?.id"
                :title="REPROCESS_COPY.readyTitle"
                @click="startAudioProcessing"
              >開始處理</button>
              <StudyNotesShelf class="workspace-notes-shelf" />
            </div>
            <aside
              v-if="askPanelMounted"
              id="workspaceAskDock"
              class="assistant-column workspace-ask-column"
              :class="{ 'workspace-ask-mobile': mobileViewport }"
              :role="mobileViewport ? 'dialog' : 'complementary'"
              :aria-label="mobileViewport ? 'Ask AI' : 'Ask AI 面板'"
              :aria-modal="mobileViewport ? 'true' : undefined"
              :aria-hidden="askPanelOpen ? 'false' : 'true'"
              :inert="!askPanelOpen ? true : undefined"
              tabindex="-1"
              @keydown="onAskPanelKeydown"
            >
              <div
                v-if="!mobileViewport"
                class="assistant-resize-handle"
                role="separator"
                aria-orientation="vertical"
                aria-label="調整 Ask AI 面板寬度"
                :aria-valuemin="ASSISTANT_WIDTH_MIN"
                :aria-valuemax="ASSISTANT_WIDTH_MAX"
                :aria-valuenow="assistantWidth"
                tabindex="0"
                data-testid="assistant-resize-handle"
                @pointerdown="onAssistantResizePointerDown"
                @keydown="onAssistantResizeKeydown"
              />
              <component
                :is="askPanelComponent"
                v-if="askPanelComponent"
                v-show="askPanelOpen"
                :data-panel-id="askPanel?.id ?? 'ask'"
                @request-close="closeAskPanel"
              />
            </aside>
          </div>
        </div>
      </section>
    </main>

    <FolderDialog v-if="folderDialogMounted" :open="folderDialogOpen" :folder="managedFolder" @close="closeFolderDialog" />
    <VideoTagsDialog
      v-if="tagsDialogMounted"
      :open="tagsDialogOpen"
      :video-id="tagsTargetId"
      @request-close="closeTagsDialog"
    />
    <AudioExportDialog
      v-if="audioExportMounted"
      :open="audioExportOpen"
      :video-id="audioExportTargetId"
      :client="audioExportClient"
      @request-close="closeAudioExportDialog"
    />
    <ReportProblemDialog
      v-if="reportProblemMounted"
      :open="reportProblemOpen"
      @request-close="reportProblemOpen = false"
      @submitted="toast.show('success', '已收到回報，謝謝你提供資訊。')"
    />
    <RenameVideoDialog
      v-if="renameDialogMounted"
      :open="renameTarget !== null"
      :video-id="renameTarget?.id ?? ''"
      :video-title="renameTarget?.title ?? ''"
      @request-close="closeRenameDialog"
      @saved="closeRenameDialog"
    />
    <ShareManagerDialog
      v-if="shareManagerMounted"
      :open="shareTarget !== null"
      mode="video"
      :target="shareTarget"
      @close="shareTarget = null"
    />
    <ReadingVoiceSettingsDialog
      v-if="readingVoiceSettingsMounted"
      :open="readingVoiceSettingsOpen && session.isAuthenticated"
      @request-close="readingVoiceSettingsOpen = false"
    />
    <WorkspaceAppearanceDialog v-if="appearanceMounted" :open="appearanceOpen" @request-close="appearanceOpen = false" />
    <WorkspaceShortcutsDialog v-if="shortcutsMounted" :open="shortcutsOpen" @request-close="shortcutsOpen = false" />
    <UploadDialog
      v-if="uploadDialogMounted"
      :open="addVideoOpen"
      :tab="addVideoTab"
      :target-video-id="addVideoTargetId"
      @close="closeAddVideo"
    />
    <!-- P6 留白③: 候選字幕翻譯比較／套用 (translationPreviewOpener seam). -->
    <TranslationPreviewDialog
      v-if="translationPreviewMounted"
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
