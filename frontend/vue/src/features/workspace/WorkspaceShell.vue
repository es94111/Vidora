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
import UiIcon from "../../components/UiIcon.vue";
import { loadDialogOnDemand } from "../../components/loadDialogOnDemand";
import { loadOnDemand, mountOnFirstUse } from "../../components/loadOnDemand";
import { runLibraryAction, useLibraryNotifier } from "../library/notify";
import { collapseSpaces, videoTitleText } from "../library/labels";
import LibraryHome from "../library/LibraryHome.vue";
import AddVideoEntry from "../upload-placeholder/AddVideoEntry.vue";
import UploadProgress from "../upload/UploadProgress.vue";
import { createAudioExportClient } from "../audio/audioExport";
import StudyNotesShelf from "../notes/StudyNotesShelf.vue";
import { isStackedLayout, type StudyTab } from "../study/dock";
import StudyDock from "../study/StudyDock.vue";
import AccountSecurityPanel from "../account/components/AccountSecurityPanel.vue";
import CorrectionPasses from "../jobs/CorrectionPasses.vue";
import ReviewRounds from "../jobs/ReviewRounds.vue";
import { useCorrectionPasses } from "../jobs/quality";
import { videoDownloadPath } from "../jobs/download";
import { REPROCESS_COPY, runVideoProcessing } from "../captions/reprocess";
import {
  libraryErrorMessage,
  useLibraryStore,
} from "../../stores/library";
import { useCaptionsStore } from "../../stores/captions";
import { useJobsStore } from "../../stores/jobs";
import { useProofreadingStore } from "../../stores/proofreading";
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
import IconSprite from "./IconSprite.vue";
import {
  ASSISTANT_WIDTH_MAX,
  ASSISTANT_WIDTH_MIN,
  clampAssistantWidth,
  clampSidebarWidth,
  readAssistantWidth,
  readDockCollapsed,
  readDockTab,
  readSidebarCollapsed,
  readSidebarWidth,
  SIDEBAR_RAIL_WIDTH,
  SIDEBAR_WIDTH_MAX,
  SIDEBAR_WIDTH_MIN,
  writeAssistantWidth,
  writeDockCollapsed,
  writeDockTab,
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
const proofreading = useProofreadingStore();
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
const videoTools = new Set(["subtitles", "subtitle-layout", "glossary", "chapters"]);
const captionTools = new Set(["subtitles", "subtitle-layout", "glossary", "personal-dictionaries"]);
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

/* ── 學習面板：分頁、收合與排列方式 ──────────────────────────────────── */

const workspaceStorage = windowStorage("local");
const chosenStudyTab = ref<StudyTab>(readDockTab(workspaceStorage));
const dockCollapsed = ref(readDockCollapsed(workspaceStorage));

function selectStudyTab(tab: StudyTab): void {
  chosenStudyTab.value = tab;
  writeDockTab(workspaceStorage, tab);
  // 焦點已經在剛按下的分頁上，不必還給開啟 Ask AI 的按鈕。
  askPanelOpener.value = null;
  askPanelOpen.value = false;
}

const dockShown = computed(() => stacked.value || askPanelOpen.value || !dockCollapsed.value);

function toggleDock(): void {
  const hide = dockShown.value;
  if (hide && askPanelOpen.value) {
    askPanelOpener.value = null;
    askPanelOpen.value = false;
  }
  dockCollapsed.value = hide;
  writeDockCollapsed(workspaceStorage, hide);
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
 * (app.ts:6831-6833 `setVisibleInterval(refreshJobBadge, 10000)`), or every 4s
 * while something is running so its progress on the home page keeps moving and
 * the result shows up soon after it is ready. Hidden tabs skip the fetch and
 * flush once on return (app.ts:3096-3110); unmount stops the loop for good
 * (J03). The job-center panel keeps its own 3s list poller.
 */
const jobsBadgePoller = usePoller(async () => {
  if (document.hidden) return;
  await jobs.refreshActive();
}, { intervalMs: () => (jobs.activeCount > 0 ? 4_000 : 10_000), immediate: true });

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

function openAddVideo(tab: "url" | "file" = "url"): void {
  addVideoTab.value = tab;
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
  if (!(target instanceof Element && target.closest(".account-menu"))) closeAccountMenu();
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
const { passes: audioCorrectionPasses, resetPasses: resetAudioPasses } = useCorrectionPasses();
watch(() => currentVideo.value?.id, () => {
  audioReviewRounds.value = DEFAULT_REVIEW_ROUNDS;
  resetAudioPasses();
});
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
      start: async (selection) => {
        await captions.startVideoProcessing(selection, audioReviewRounds.value, audioCorrectionPasses.value);
      },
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

const notesShelf = ref<InstanceType<typeof StudyNotesShelf> | null>(null);

/** 在目前的播放位置加筆記；上下排時筆記是學習面板的一頁，要先切過去。 */
async function addNote(): Promise<void> {
  if (stacked.value) {
    selectStudyTab("notes");
    await nextTick();
  }
  await notesShelf.value?.addNote();
}

function onWorkspaceShortcutKeydown(event: KeyboardEvent): void {
  const isHelp = event.key === "?";
  const isLibrarySearch = event.key === "/";
  const isNote = event.key.toLowerCase() === "n" && currentVideo.value !== null;
  if ((!isHelp && !isLibrarySearch && !isNote) || event.isComposing || event.defaultPrevented
    || event.metaKey || event.ctrlKey || event.altKey
    || document.fullscreenElement
    || (mobileViewport.value && askPanelOpen.value)
    || (mobileViewport.value && mobileLibraryOpen.value && !isLibrarySearch)
    || document.querySelector(".vidora-dialog-backdrop")) return;
  const target = event.target instanceof HTMLElement ? event.target : null;
  if (target && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName))) return;
  event.preventDefault();
  if (isLibrarySearch) focusLibrarySearch();
  else if (isNote) void addNote();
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

const sidebarWidth = ref(readSidebarWidth(workspaceStorage, 280));
const assistantWidth = ref(readAssistantWidth(workspaceStorage, 400));
const sidebarCollapsed = ref(readSidebarCollapsed(workspaceStorage));
const mobileLibraryOpen = ref(false);
const mobileViewport = ref(isMobileWorkspace());
const viewport = ref({ width: window.innerWidth, height: window.innerHeight });
/** 畫面不夠寬時，學習面板排到播放器下方。 */
const stacked = computed(() => {
  const library = mobileViewport.value ? 0 : sidebarCollapsed.value ? SIDEBAR_RAIL_WIDTH : sidebarWidth.value;
  return isStackedLayout(viewport.value.width - library, viewport.value.height);
});
/** 並排時筆記在播放器下方，不佔分頁。 */
const studyTab = computed<StudyTab>(() =>
  chosenStudyTab.value === "notes" && !stacked.value ? "transcript" : chosenStudyTab.value);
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
  viewport.value = { width: window.innerWidth, height: window.innerHeight };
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

/* ── 首頁與處理工作 ─────────────────────────────────────────────────── */

const atHome = computed(() =>
  currentVideo.value === null && !store.archived && !store.browsedFolderId && !store.libraryFilterActive);

function goHome(): void {
  closeMobileLibrary();
  void runLibraryAction(() => store.goHome());
}

/** 手機的影片庫是蓋在畫面上的抽屜：先收起來，關掉面板後焦點才回得去。 */
async function openJobs(): Promise<void> {
  if (mobileViewport.value && mobileLibraryOpen.value) {
    closeMobileLibrary(true);
    await nextTick();
    await nextTick();
  }
  openPanelById("jobs");
}

/** 首頁的「確認」：開影片、切到逐字稿，報告讀到後直接進入逐一確認。 */
async function startReview(videoId: string): Promise<void> {
  await runLibraryAction(() => store.openVideo(videoId));
  if (currentVideo.value?.id !== videoId) return;
  selectStudyTab("transcript");
  dockCollapsed.value = false;
  writeDockCollapsed(workspaceStorage, false);
  proofreading.requestReview(videoId);
}

/* ── 帳號選單 ───────────────────────────────────────────────────────── */

const accountMenu = ref<HTMLDetailsElement | null>(null);

function closeAccountMenu(restoreFocus = false): void {
  const menu = accountMenu.value;
  if (!menu?.open) return;
  menu.open = false;
  if (restoreFocus) menu.querySelector("summary")?.focus();
}

function onAccountMenuKeydown(event: KeyboardEvent): void {
  if (event.key !== "Escape" || !accountMenu.value?.open) return;
  event.preventDefault();
  event.stopPropagation();
  closeAccountMenu(true);
}

function openReadingVoiceSettings(): void {
  closeAccountMenu(true);
  readingVoiceSettingsOpen.value = true;
}

function openAccountAppearance(): void {
  closeAccountMenu(true);
  appearanceOpen.value = true;
}

/* ── session block (app.ts:796-804 renderSession) ─────────────────────── */

const sessionName = computed(() => session.info?.displayName ?? "");
const sessionEmail = computed(() => session.info?.email ?? "");
const sessionInitial = computed(() => Array.from((sessionName.value || sessionEmail.value).trim())[0]?.toLocaleUpperCase() ?? "");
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
    <IconSprite />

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
      <AddVideoEntry id="newVideoButton" label="新增影片" variant="new-video" icon="plus" @activate="openAddVideo()" />
      <UploadProgress />
      <nav class="sidebar-nav" aria-label="主要頁面">
        <button
          id="homeNavButton"
          class="sidebar-nav-item"
          type="button"
          title="首頁"
          :aria-current="atHome ? 'page' : undefined"
          @click="goHome"
        ><UiIcon name="home" /><span class="sidebar-nav-label">首頁</span></button>
        <button id="jobsNavButton" class="sidebar-nav-item" type="button" title="處理工作" @click="openJobs">
          <UiIcon name="activity" /><span class="sidebar-nav-label">處理工作</span>
          <span v-if="activeJobCount" class="sidebar-nav-count">{{ activeJobCount }}<span class="sr-only"> 個進行中</span></span>
        </button>
      </nav>

      <component
        :is="resolveWorkspacePanelComponent(panel)"
        v-for="panel in sidebarPanels"
        :key="panel.id"
        :data-panel-id="panel.id"
        @manage-folder="openFolderDialog"
        @add-video="openAddVideo()"
      />

      <div class="sidebar-bottom" :hidden="!adminVisible && !sessionVisible">
        <a id="adminNavLink" class="admin-link" href="/admin" :hidden="!adminVisible">
          <UiIcon name="shield" /><span>管理員後台</span>
        </a>
        <div id="globalSession" class="global-session" :hidden="!sessionVisible">
          <details ref="accountMenu" class="account-menu" @keydown="onAccountMenuKeydown">
            <summary :title="sessionEmail ? `已登入：${sessionEmail}` : '帳號'">
              <span class="account-avatar" aria-hidden="true">{{ sessionInitial }}</span>
              <span class="session-identity">
                <span id="sessionName" class="session-name" :hidden="!sessionName">{{ sessionName }}</span>
                <span id="sessionEmail" class="session-email">{{ sessionEmail }}</span>
              </span>
              <UiIcon name="chevron-down" />
            </summary>
            <nav class="session-actions" aria-label="帳號選項">
              <a class="session-action" href="/history" title="查看觀看紀錄">
                <UiIcon name="clock" /><span>觀看紀錄</span>
              </a>
              <button v-if="session.isAuthenticated" id="readingVoiceSettingsButton" class="session-action" type="button" @click="openReadingVoiceSettings">
                <UiIcon name="volume" /><span>朗讀語音設定</span>
              </button>
              <button id="accountAppearanceButton" class="session-action" type="button" @click="openAccountAppearance">
                <UiIcon name="sun" /><span>外觀設定</span>
              </button>
              <AccountSecurityPanel :after-logout="props.afterLogout" :has-workspace-draft="store.guardActive" />
              <AskPromptReviewEntry v-if="sessionVisible && libraryLoaded" />
              <button id="logoutButton" class="session-action session-action-logout" type="button" title="登出帳號" @click="logout">
                <UiIcon name="log-out" /><span>登出</span>
              </button>
            </nav>
          </details>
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
        :class="{ 'has-video': currentVideo }"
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
          <UiIcon name="menu" />
        </button>
        <span class="workspace-mobile-title" :title="currentVideo ? titleShown : undefined">{{ currentVideo ? titleShown : "影片庫" }}</span>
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
        ><UiIcon name="star" /></button>
        <button id="mobileAddVideoButton" class="workspace-mobile-add" type="button" @click="openAddVideo()">
          <UiIcon name="plus" />
          <span>新增</span>
        </button>
      </header>
      <BaseLoading v-if="store.pendingVideoId" class="workspace-action-status" :label="openingLabel" />
      <div id="emptyState" class="home-area" :hidden="currentVideo !== null" :inert="mobileViewport && askPanelOpen ? true : undefined">
        <LibraryHome @add-video="openAddVideo" @open-jobs="openPanelById('jobs')" @start-review="startReview">
          <template #tools>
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
                    <button id="workspaceAppearanceButton" class="tool-button" type="button" @click="openAppearanceDialog"><UiIcon name="sun" /><span>外觀設定</span></button>
                    <button id="workspaceShortcutsButton" class="tool-button" type="button" @click="openShortcutsDialog"><UiIcon name="keyboard" /><span>鍵盤快捷鍵</span></button>
                    <button id="reportProblemButton" class="tool-button" type="button" @click="openReportProblem"><UiIcon name="flag" /><span>回報問題</span></button>
                  </div>
                </section>
              </div>
            </div>
          </template>
        </LibraryHome>
      </div>

      <section
        id="studyView"
        class="study-view"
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
              ><UiIcon name="star" /></button>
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
              title="放大閱讀摘要與逐字稿，也可以朗讀與匯出"
              @click="openPanelById('reading')"
            ><UiIcon name="book-open" /><span class="tool-label">閱讀模式</span></button>
            <button
              v-if="currentVideo"
              id="shareVideoButton"
              class="tool-button workspace-share-button"
              type="button"
              title="建立或管理分享連結"
              :disabled="store.mutating"
              @click="openShareManager"
            ><UiIcon name="share" /><span class="tool-label">分享</span></button>
            <div v-if="currentVideo" class="workspace-more-wrap" @keydown="onMoreMenuKeydown">
              <button
                id="moreMenuButton"
                class="tool-button workspace-more-button"
                type="button"
                aria-controls="workspaceMoreMenu"
                :aria-expanded="moreMenuOpen ? 'true' : 'false'"
                @click.stop="toggleMoreMenu($event)"
              ><UiIcon name="more" /><span class="tool-label">更多</span></button>
              <div id="workspaceMoreMenu" class="workspace-more-panel" :hidden="!moreMenuOpen" @click.stop>
                <section class="workspace-more-group" aria-label="影片管理">
                  <h2>影片管理</h2>
                  <div class="workspace-more-items">
                    <button id="renameVideoButton" class="tool-button" type="button" @click="openRenameDialog"><UiIcon name="pencil" /><span>重新命名</span></button>
                    <button id="editVideoTagsButton" class="tool-button" type="button" @click="openTagsDialog"><UiIcon name="tag" /><span>編輯標籤</span></button>
                    <button id="shareCurrentVideoButton" class="tool-button" type="button" @click="openShareManager"><UiIcon name="share" /><span>分享影片</span></button>
                    <a
                      v-if="safeSourceHref"
                      class="tool-button"
                      :href="safeSourceHref"
                      target="_blank"
                      rel="noopener noreferrer"
                    ><UiIcon name="link" /><span>開啟原始網址</span></a>
                    <button
                      id="refetchVideoButton"
                      class="tool-button"
                      type="button"
                      :disabled="!currentVideo.sourceUrl"
                      :title="currentVideo.sourceUrl ? '重新下載原始網址影片' : '只有網址匯入的影片可以重新取得'"
                      @click="refetchVideo"
                    ><UiIcon name="refresh" /><span>重新取得影片</span></button>
                    <button
                      id="manageCurrentFolderButton"
                      class="tool-button"
                      type="button"
                      :disabled="!currentFolder"
                      @click="openCurrentFolderDialog"
                    ><UiIcon name="folder" /><span>管理目前資料夾</span></button>
                    <label class="move-video-action" :hidden="store.archived || store.activeFolders.length === 0">
                      <UiIcon name="arrow-right" /><span>移至資料夾</span>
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
                    ><UiIcon name="file-text" /><span>字幕與資料包</span></button>
                    <button id="audioExportButton" class="tool-button" type="button" @click="openAudioExportDialog"><UiIcon name="music" /><span>音訊匯出（MP3/M4A）</span></button>
                    <a id="downloadVideoLink" class="tool-button" :href="videoDownloadHref()" :hidden="!currentVideo?.hasMedia"><UiIcon name="download" /><span>下載目前影片</span></a>
                  </div>
                  <div id="exportMenu" :hidden="!exportMenuOpen">
                    <VideoDownloadOptions v-if="exportMenuOpen" :video-id="currentVideo.id" :default-language="exportLanguageDefault" :chinese-only="captions.chineseOnly" />
                  </div>
                </section>
                <section class="workspace-more-group" aria-label="顯示與支援">
                  <h2>顯示與支援</h2>
                  <div class="workspace-more-items">
                    <button id="workspaceAppearanceButton" class="tool-button" type="button" @click="openAppearanceDialog"><UiIcon name="sun" /><span>外觀設定</span></button>
                    <button id="workspaceShortcutsButton" class="tool-button" type="button" @click="openShortcutsDialog"><UiIcon name="keyboard" /><span>鍵盤快捷鍵</span></button>
                    <button id="reportProblemButton" class="tool-button" type="button" @click="openReportProblem"><UiIcon name="flag" /><span>回報問題</span></button>
                  </div>
                </section>
                <button id="deleteVideoButton" class="tool-button menu-danger" type="button" @click="deleteVideo"><UiIcon name="trash" /><span>刪除影片</span></button>
              </div>
            </div>
            <button
              v-if="!stacked"
              id="studyDockToggle"
              class="icon-button study-dock-toggle"
              type="button"
              aria-controls="studyDock"
              :aria-expanded="dockShown ? 'true' : 'false'"
              :aria-label="dockShown ? '收合學習面板' : '展開學習面板'"
              :title="dockShown ? '收合學習面板' : '展開學習面板'"
              @click="toggleDock"
            ><UiIcon name="panel-right" /></button>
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
          <div class="study-grid" :class="{ 'is-stacked': stacked, 'is-dock-hidden': !dockShown }">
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
              <div v-if="audioNeedsProcessing" class="processing-settings" role="group" aria-label="處理設定">
                <CorrectionPasses v-model="audioCorrectionPasses" :disabled="startingAudio" />
                <ReviewRounds v-model="audioReviewRounds" subject="翻譯與摘要" :disabled="startingAudio" />
                <button
                  type="button"
                  class="small-primary"
                  :disabled="startingAudio || session.capabilitiesPending || captions.videoId !== currentVideo?.id"
                  :title="REPROCESS_COPY.readyTitle"
                  @click="startAudioProcessing"
                >開始處理</button>
              </div>
              <!-- 同一個筆記元件：並排時在播放器下方，上下排時移進學習面板的分頁。 -->
              <Teleport defer to="#studyPane-notes" :disabled="!stacked">
                <StudyNotesShelf ref="notesShelf" class="workspace-notes-shelf" />
              </Teleport>
            </div>
            <StudyDock
              :tab="studyTab"
              :ask-open="askPanelOpen"
              :collapsed="!dockShown"
              :stacked="stacked"
              :mobile="mobileViewport"
              :width="assistantWidth"
              :min-width="ASSISTANT_WIDTH_MIN"
              :max-width="ASSISTANT_WIDTH_MAX"
              @select="selectStudyTab"
              @toggle-ask="toggleAskPanel"
              @open-panel="openPanelById"
              @resize-start="onAssistantResizePointerDown"
              @resize-key="onAssistantResizeKeydown"
            >
              <template #ask>
                <aside
                  v-if="askPanelMounted"
                  id="workspaceAskDock"
                  class="workspace-ask-column"
                  :class="{ 'workspace-ask-mobile': mobileViewport, 'is-open': askPanelOpen }"
                  :role="mobileViewport ? 'dialog' : 'complementary'"
                  :aria-label="mobileViewport ? 'Ask AI' : 'Ask AI 面板'"
                  :aria-modal="mobileViewport ? 'true' : undefined"
                  :aria-hidden="askPanelOpen ? 'false' : 'true'"
                  :inert="!askPanelOpen ? true : undefined"
                  tabindex="-1"
                  @keydown="onAskPanelKeydown"
                >
                  <component
                    :is="askPanelComponent"
                    v-if="askPanelComponent"
                    v-show="askPanelOpen"
                    :data-panel-id="askPanel?.id ?? 'ask'"
                    @request-close="closeAskPanel"
                  />
                </aside>
              </template>
            </StudyDock>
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

    <BaseDialog
      :open="activeTool !== null"
      :label="activeTool?.title ?? ''"
      :panel-class="activeTool?.wide ? 'vidora-dialog--wide' : undefined"
      @request-close="closeTool"
    >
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
