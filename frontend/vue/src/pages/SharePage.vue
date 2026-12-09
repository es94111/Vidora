<script setup lang="ts">
/**
 * SharePage — the share viewer page (`/s/<token>/`, W11 viewer half).
 *
 * The data path is the share-scoped model in
 * features/sharing/viewer (X07/X16: never a workspace store, never a token in
 * storage or logs). The P4 PlayerShell embeds one fixed `<video>` node (X09)
 * with the classic controls/captions/chapters engine hosts; panels toggle
 * around it and never rebuild it.
 *
 * AGENTS.md/§1.4.8 (X33): viewer-facing copy is transcribed in viewerCopy.ts
 * and carries no watch-event/question-retention/management wording — the
 * mounted page is scanned by tests/vue/sharing-viewer/viewer-copy.test.ts.
 */
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import PlayerShell from "../features/player/PlayerShell.vue";
import ThemeToggle from "../components/ThemeToggle.vue";
import BaseLoading from "../components/BaseLoading.vue";
import { loadOnDemand, mountOnFirstUse } from "../components/loadOnDemand";
import { createShareClient, type ShareClient } from "../api/clients/share";
import { readClassicEngine, isCaptionsGlobalApi, type ChapterEntry } from "../adapters/classicEngines";
import { createUpdateNoticeService, type UpdateNoticeService } from "../composables/useUpdateNotice";
import type { ResumePosition } from "../core/updateResume";
import { windowStorage } from "../core/storage";
import ChaptersHost from "../features/chapters/ChaptersHost.vue";
import { createShareAskModel, type ShareAskModel } from "../features/sharing/viewer/shareAskState";
import { createShareSnapshotState, type ShareSnapshotModel, type SnapshotCaptionSource } from "../features/sharing/viewer/snapshot";
import { createShareViewerState, type ShareViewerState } from "../features/sharing/viewer/shareViewState";
import { listDurationLabel, SHARE_VIEWER_COPY, SHARE_PAGE_TITLE } from "../features/sharing/viewer/viewerCopy";
import { parseShareBase, shareResumeHref } from "../features/sharing/viewer/sharePath";
import ShareAccessBlock from "../features/sharing/viewer/ShareAccessBlock.vue";
import ShareFolderSidebar from "../features/sharing/viewer/ShareFolderSidebar.vue";
import ShareSnapshotPanel from "../features/sharing/viewer/ShareSnapshotPanel.vue";
import ShareCaptionBar from "../features/sharing/viewer/ShareCaptionBar.vue";
import ShareCaptionStylePanel from "../features/sharing/viewer/ShareCaptionStylePanel.vue";
import ShareUpdateNotice from "../features/sharing/viewer/ShareUpdateNotice.vue";

const TimezoneToggle = loadOnDemand(() => import("../components/TimezoneToggle.vue"));
const ShareAskPanel = loadOnDemand(() => import("../features/sharing/viewer/ShareAskPanel.vue"), { loading: BaseLoading });
const ShareReadingPanel = loadOnDemand(() => import("../features/sharing/viewer/ShareReadingPanel.vue"), { loading: BaseLoading });

/* ── page seams (one page instance = one share scope) ─────────────────── */

const base = parseShareBase(window.location.pathname);
const token = base ? base.slice("/s/".length, -1) : "";
const updates: UpdateNoticeService | null =
  typeof globalThis.fetch === "function" ? createUpdateNoticeService() : null;
const shellRef = ref<InstanceType<typeof PlayerShell> | null>(null);
const stylePanelRef = ref<InstanceType<typeof ShareCaptionStylePanel> | null>(null);
const snapshotPanelRef = ref<InstanceType<typeof ShareSnapshotPanel> | null>(null);
const chaptersHostRef = ref<InstanceType<typeof ChaptersHost> | null>(null);
const snapshotReady = ref(false);

function playerEl(): HTMLVideoElement | null {
  return shellRef.value?.playerEl ?? null;
}

/** Vendor-prefixed fullscreen members (share.ts ShareWebkitVideo) via Reflect. */
function readVendor(target: object, key: string): unknown {
  return Reflect.get(target, key);
}
type VoidAction = () => void;
function isVoidAction(value: unknown): value is VoidAction {
  return typeof value === "function";
}

/* ── model wiring (snapshot ← ask ← state, late-bound seams) ──────────── */

let askModel: ShareAskModel;
let stateModel: ShareViewerState;

const snapshot: ShareSnapshotModel = createShareSnapshotState({
  player: playerEl,
  canvas: () => snapshotPanelRef.value?.canvasEl ?? null,
  captionSource: snapshotCaptions,
  active: () => stateModel.active.value,
  guardExpiry: () => stateModel.ensureActive(),
  generation: () => stateModel.generation.value,
  inFullscreen: () => document.fullscreenElement === (shellRef.value?.wrapEl ?? null),
  notice: (text) => {
    playerMessage.value = text;
  },
  onMomentChange: () => askModel.tickTime(),
  previewEnabled: () => Boolean(
    askModel.ai.value?.enabled && askModel.visionAvailable.value
      && !askModel.includeFrameDisabled.value && askModel.includeFrame.value,
  ),
  playheadMs: () => Math.max(0, Math.round((playerEl()?.currentTime ?? 0) * 1000)),
});

askModel = createShareAskModel({
  client: {
    ask: (videoId, prompt, signal) => shareClient.ask(videoId, prompt, signal),
    stopAsk: (videoId, requestId, options) => shareClient.stopAsk(videoId, requestId, options),
    clearConversation: (videoId) => shareClient.clearConversation(videoId),
  },
  scope: () => stateModel.askScope(),
  frame: snapshot,
  playheadMs: () => Math.max(0, Math.round((playerEl()?.currentTime ?? 0) * 1000)),
  frameReady: () => snapshotReady.value,
  stopShare: (reason) => stateModel.stopPlayback(reason),
  newRequestId: () => window.crypto?.randomUUID?.() ?? `ask-${Date.now()}-${Math.random().toString(36).slice(2, 12)}`,
});

const shareClient: ShareClient = createShareClientOrStub(token, () => {
  // X07/S05: before anything is open the 401 re-enters the *share*
  // authorization entry (never the member login); while content is on
  // screen the legacy stop/retry flow handles it without leaking content.
  if (!stateModel.active.value) window.location.assign(`${base}login`);
});

function createShareClientOrStub(value: string, onUnauthorized: () => void): ShareClient {
  try {
    return createShareClient({ token: value, onUnauthorized });
  } catch {
    // Malformed token: initialize() stops with the legacy invalid-link copy
    // before any call can run (S03); this stub never fires.
    const reject = (): Promise<never> => Promise.reject(new Error(SHARE_VIEWER_COPY.invalidLink));
    return {
      basePath: "",
      loginPath: () => "",
      getInfo: reject,
      getViewer: reject,
      getStatus: reject,
      openShare: reject,
      getFolder: reject,
      getView: reject,
      getProgress: reject,
      saveProgress: reject,
      ask: reject,
      stopAsk: reject,
      clearConversation: reject,
      call: reject,
    };
  }
}

stateModel = createShareViewerState({
  client: shareClient,
  ask: askModel,
  frame: snapshot,
  clearNotices: () => {
    playerMessage.value = "";
    captionNote.value = "";
  },
  isTransientError: (error) => updates?.isTransientError(error) ?? false,
  noteUnavailable: () => updates?.noteUnavailable(),
  resume: updates
    ? {
        restorePosition: (playerId, sourceHash) => updates.restorePosition(playerId, sourceHash),
        consumeResume: (playerId, sourceHash) => updates.consumeResume(playerId, sourceHash),
      }
    : null,
  playerEl,
  locationPathname: () => window.location.pathname,
  locationSearch: () => window.location.search,
  origin: () => window.location.origin,
  navigate: (url) => window.location.assign(url),
  setTitle: (title) => {
    document.title = title;
  },
  now: () => Date.now(),
  captionsApi: {
    // The classic engine normalises (X19); before it loads, primitive values
    // pass through and the mode keeps its legacy mapping (share.ts:713-719).
    normaliseValues: (values, schema) => {
      const global = readClassicEngine("captions", window, isCaptionsGlobalApi);
      if (global) return global.normaliseValues(values, schema);
      const plain: Record<string, string | number | boolean> = {};
      for (const [key, value] of Object.entries(values)) {
        if (typeof value === "string" || typeof value === "number" || typeof value === "boolean") plain[key] = value;
      }
      return plain;
    },
    playbackMode: (settings, layout) => {
      const global = readClassicEngine("captions", window, isCaptionsGlobalApi);
      if (global) return global.playbackMode(settings, layout);
      const mode = settings?.caption_mode;
      return typeof mode === "string" && (mode === "none" || mode === "translated") ? mode : "bilingual";
    },
  },
  storage: windowStorage("local"),
});

const state = stateModel;

/* ── pre-reload resume capture (update-notice.ts:292-322, D04/X27) ────── */

/** The page's one player as the notice's envelope entry (shareProgress mirror). */
async function collectResumePositions(): Promise<ResumePosition[]> {
  const position = await state.progress.captureResumePosition();
  return position ? [position] : [];
}

/** Folder selection only — the `?resume=<id>` selector of refresh(). */
function resumeVideoId(): string | null {
  return state.folderMode.value ? state.askScope().selectedVideo : null;
}

/* ── caption engine seam for the snapshot burn-in (share.ts:852-907) ──── */

function snapshotCaptions(): SnapshotCaptionSource | null {
  const host = shellRef.value?.captionsHost;
  const instance = host?.instance ?? null;
  if (!instance) return null;
  const global = readClassicEngine("captions", window, isCaptionsGlobalApi);
  const wrap = shellRef.value?.wrapEl ?? null;
  const translationEl = wrap?.querySelector<HTMLElement>('[data-testid="player-caption-translation"]') ?? null;
  const sourceEl = wrap?.querySelector<HTMLElement>('[data-testid="player-caption-source"]') ?? null;
  const overlayEl = wrap?.querySelector<HTMLElement>('[data-testid="player-caption-overlay"]') ?? null;
  return {
    render: () => instance.commands.render(),
    snapshot: (milliseconds?: number) =>
      milliseconds === undefined ? instance.readback.snapshot() : instance.readback.snapshot(milliseconds),
    style: () => instance.readback.style(),
    pages: (text, element) => instance.engine.pages(text, element),
    sourceFontScale: global?.SOURCE_FONT_SCALE ?? 1,
    overlayVisible: () => Boolean(overlayEl && !overlayEl.hidden),
    translationEl: () => translationEl,
    sourceEl: () => sourceEl,
  };
}

/* ── view/UI state (share.html toolbar/dock/menu) ─────────────────────── */

const playerMessage = ref("");
const captionNote = ref("");
type DockTab = "ask" | "chapters" | "style" | "reading";
const dockOpen = ref(false);
const dockTab = ref<DockTab>("ask");
const dockRef = ref<HTMLElement | null>(null);
let dockOpener: HTMLElement | null = null;
const theater = ref(false);
const actionsOpen = ref(false);
const timezoneMounted = mountOnFirstUse(() => actionsOpen.value);
const askMounted = mountOnFirstUse(() => dockOpen.value && dockTab.value === "ask");
const readingMounted = mountOnFirstUse(() => dockOpen.value && dockTab.value === "reading");
const actionsButton = ref<HTMLButtonElement | null>(null);
const actionsWrap = ref<HTMLElement | null>(null);
const listButton = ref<HTMLButtonElement | null>(null);
const listExpanded = ref(false);
const sidebarCollapsed = ref(false);
const lastCaption = ref("bilingual");

const loopEnabled = ref(false);

const listViewport = typeof window.matchMedia === "function" ? window.matchMedia("(max-width: 860px)") : null;
const narrow = ref(listViewport?.matches === true);

const captionsConfigured = computed(() => state.captions.value?.enabled === true);
const askAvailable = computed(() => Boolean(askModel.ai.value?.enabled));
const readingAvailable = computed(() => Boolean(state.view.value?.reading));
const viewing = computed(() => state.active.value && state.playbackVisible.value);

// On a phone, start with the video whenever the link is ready to play.
watch([narrow, viewing, state.folderMode], ([isNarrow, playing, isFolder]) => {
  if (isNarrow) listExpanded.value = isFolder && !playing;
}, { immediate: true });

const dockTools = computed(() => {
  const tools: { id: DockTab; label: string; icon: string | null }[] = [];
  if (viewing.value && askAvailable.value) tools.push({ id: "ask", label: SHARE_VIEWER_COPY.askTool, icon: "#i-spark" });
  if (viewing.value && state.chaptersEnabled.value) tools.push({ id: "chapters", label: SHARE_VIEWER_COPY.chaptersTool, icon: "#i-sliders" });
  if (viewing.value && captionsConfigured.value) tools.push({ id: "style", label: SHARE_VIEWER_COPY.captionsTool, icon: "#i-sliders" });
  if (viewing.value && readingAvailable.value) tools.push({ id: "reading", label: "閱讀", icon: null });
  return tools;
});

const dockVisible = computed(() => dockOpen.value && dockTools.value.length > 0);
const learningTools = computed(() => dockTools.value.filter((tool) => tool.id === "chapters" || tool.id === "reading"));

function syncDock(): void {
  const tools = dockTools.value;
  if (!tools.some((tool) => tool.id === dockTab.value)) {
    dockOpen.value = false;
    dockTab.value = tools[0]?.id ?? "ask";
  }
}

watch(dockTools, syncDock, { flush: "post" });
watch(viewing, (active) => {
  if (!active) closeActions();
  syncSnapshotAvailability();
});

function setDock(open: boolean, tab: DockTab = dockTab.value): void {
  const tool = dockTools.value.find((entry) => entry.id === tab);
  if (!tool) return;
  if (open && !state.ensureActive()) return;
  dockTab.value = tab;
  dockOpen.value = open;
  if (open) {
    theater.value = false;
    closeActions();
    if (narrow.value) listExpanded.value = false;
  }
}

function toggleDockTool(tab: DockTab, event: MouseEvent): void {
  if (dockOpen.value && dockTab.value === tab) {
    closeDock(true);
    return;
  }
  const button = event.currentTarget;
  if (button instanceof HTMLElement) {
    dockOpener = actionsWrap.value?.contains(button) ? actionsButton.value : button;
  }
  setDock(true, tab);
  if (dockOpen.value) void nextTick(() => dockRef.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus());
}

function closeDock(restoreFocus = false): void {
  dockOpen.value = false;
  if (restoreFocus) dockOpener?.focus();
  dockOpener = null;
}

function toggleTheater(): void {
  theater.value = !theater.value;
  if (theater.value) closeDock();
  closeActions(actionsOpen.value);
}

function closeActions(restoreFocus = false): void {
  actionsOpen.value = false;
  if (restoreFocus) actionsButton.value?.focus();
}

function captureSnapshot(): void {
  if (snapshot.capture()) closeActions(true);
}

/** share.ts:1029-1041 `viewingAction` — expiry guard + error copy + resync. */
function viewingAction(action: () => void): void {
  if (!state.ensureActive()) return;
  const scope = state.generation.value;
  try {
    action();
  } catch {
    playerMessage.value = SHARE_VIEWER_COPY.operationUnavailable;
  }
  if (scope === state.generation.value) syncSnapshotAvailability();
}

function syncSnapshotAvailability(): void {
  const video = playerEl();
  snapshotReady.value = Boolean(viewing.value && video && !video.hidden && !video.error && !video.seeking
    && video.readyState >= 2 && video.videoWidth > 0 && video.videoHeight > 0);
}

/* ── playback actions (share.html:70-88) ──────────────────────────────── */

function seekBy(seconds: number): void {
  const video = playerEl();
  if (!video || !Number.isFinite(video.duration)) return;
  video.currentTime = Math.min(video.duration, Math.max(0, video.currentTime + seconds));
}

function onLoopChange(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLInputElement)) return;
  viewingAction(() => {
    const video = playerEl();
    if (!video) return;
    video.loop = target.checked;
    loopEnabled.value = video.loop;
  });
}

/**
 * Player-notice mapping: the shared P4 pipeline speaks workspace copy for two
 * terminal cases where the legacy guest page used share copy and (for a stale
 * playback descriptor) stopped the share — share.ts:1355-1358, :1423.
 */
const PLAYER_NOTICE_MAP: Readonly<Record<string, string>> = {
  "影片來源已變更，請重新開啟影片。": SHARE_VIEWER_COPY.sourceChanged,
  "影片無法播放，請下載影片或使用其他瀏覽器。": SHARE_VIEWER_COPY.playbackFailed,
  "此瀏覽器不支援全螢幕播放。": SHARE_VIEWER_COPY.fullscreenFallback,
};

function onPlayerNotice(text: string): void {
  const mapped = PLAYER_NOTICE_MAP[text];
  if (mapped === SHARE_VIEWER_COPY.sourceChanged) {
    state.stopPlayback(mapped);
    return;
  }
  playerMessage.value = mapped ?? text;
}

/* ── ask / chapter / caption actions ───────────────────────────────────── */

/** share.ts:1563-1572 `seekSharedVideo` (answer moments/sources). */
function seekShared(milliseconds: number): void {
  if (!state.ensureActive()) return;
  const video = playerEl();
  if (!video) return;
  video.currentTime = milliseconds / 1000;
  video.play().catch(() => undefined);
  playerMessage.value = SHARE_VIEWER_COPY.jumpedTo(listDurationLabel(milliseconds));
}

/** share.ts:246-251 — chapter jumps play silently (no notice). */
function seekChapter(milliseconds: number): void {
  if (!state.chaptersEnabled.value || !state.ensureActive()) return;
  const video = playerEl();
  if (!video) return;
  video.currentTime = milliseconds / 1000;
  video.play().catch(() => undefined);
}

function onChapterChange(chapters: ChapterEntry[]): void {
  // share.ts:243 — the controls timeline gets its rows from the engine.
  shellRef.value?.setChapters(chapters);
}

watch(
  () => [state.chapters.value, state.chaptersEnabled.value] as const,
  ([payload]) => {
    chaptersHostRef.value?.show(payload ?? null);
  },
  { flush: "post" },
);

function applyCaptionSettings(): void {
  const commands = shellRef.value?.captionsHost?.commands() ?? null;
  commands?.apply();
}

function setCaptionMode(mode: string): void {
  if (!shellRef.value?.captionsHost || !state.ensureActive()) return;
  state.captionPrefs.update({ caption_mode: mode });
  if (mode !== "none") lastCaption.value = mode;
  applyCaptionSettings();
}

function setCaptionFormat(format: string): void {
  if (!shellRef.value?.captionsHost || !state.ensureActive()) return;
  state.captionPrefs.update({ caption_format: format });
  applyCaptionSettings();
}

/** share.ts:833-837 `onStyleInput` — engine edits land in the X26 scope. */
function onStyleInput(values: Record<string, string | number | boolean>, event: Event): void {
  if (!state.ensureActive()) return;
  const target = event.target;
  const id = target !== null && target instanceof HTMLElement ? target.id : "";
  const key = id.slice("captionStyle_".length);
  if (!key || !(key in values)) return;
  state.captionPrefs.update({ [key]: values[key] });
  applyCaptionSettings();
}

function resetCaptionSettings(): void {
  if (!shellRef.value?.captionsHost || !state.ensureActive()) return;
  state.captionPrefs.reset();
  applyCaptionSettings();
  playerMessage.value = SHARE_VIEWER_COPY.captionStyleResetDone;
}

watch(
  () => state.captions.value,
  (payload) => {
    if (!payload?.enabled) return;
    // Engine controls render once the engine exists (share.ts:828-831).
    void shellRef.value?.captionsHost?.ensureEngine().then(() => {
      shellRef.value?.captionsHost?.commands()?.renderControls();
      applyCaptionSettings();
    });
  },
  { flush: "post" },
);

function onPresentationChange(info: { note: string }): void {
  captionNote.value = info.note;
}

/* ── media listeners (share.ts:2294-2303) ─────────────────────────────── */

let mediaSource: HTMLVideoElement | null = null;
let pendingResumeVideo: string | null = null;

function syncFolderVideoUrl(): void {
  const id = pendingResumeVideo;
  const video = mediaSource;
  if (!id || id !== resumeVideoId() || !video || video.error || video.readyState < HTMLMediaElement.HAVE_CURRENT_DATA || !state.ensureActive()) return;
  const prefix = `${window.location.origin}${base}videos/${encodeURIComponent(id)}/`;
  if (!video.currentSrc.startsWith(prefix)) return;
  pendingResumeVideo = null;
  const target = shareResumeHref(base, id);
  if (target && target !== window.location.pathname + window.location.search) {
    window.history.replaceState(window.history.state, "", target);
  }
}

const mediaHandlers: [string, EventListener][] = [
  ["play", () => {
    if (!state.ensureActive()) playerEl()?.pause();
  }],
  ["timeupdate", () => {
    state.ensureActive();
    state.progress.queue();
    askModel.tickTime();
    askModel.tickPreview(false);
  }],
  ["pause", () => state.progress.queue(true)],
  ["seeked", () => {
    state.progress.queue(true);
    askModel.tickTime();
    askModel.tickPreview(true);
    syncSnapshotAvailability();
  }],
  ["ended", () => state.progress.queue(true)],
  ["loadedmetadata", () => {
    askModel.tickTime();
    askModel.tickPreview(true);
    syncSnapshotAvailability();
  }],
  ["loadeddata", () => {
    syncFolderVideoUrl();
    askModel.tickPreview(true);
    syncSnapshotAvailability();
  }],
  ["canplay", syncFolderVideoUrl],
  ["seeking", syncSnapshotAvailability],
  ["error", syncSnapshotAvailability],
  ["emptied", () => {
    askModel.tickTime();
    askModel.tickPreview(true);
    syncSnapshotAvailability();
  }],
  ["enterpictureinpicture", () => {
    const exit = readVendor(document, "exitPictureInPicture");
    if (isVoidAction(exit)) exit.call(document);
  }],
];

watch(
  () => shellRef.value?.playerEl ?? null,
  (video) => {
    if (mediaSource) {
      for (const [type, handler] of mediaHandlers) mediaSource.removeEventListener(type, handler);
    }
    mediaSource = video;
    if (video) {
      for (const [type, handler] of mediaHandlers) video.addEventListener(type, handler);
    }
    syncSnapshotAvailability();
  },
  { flush: "post" },
);

const documentHandlers: [string, EventListener][] = [
  ["visibilitychange", () => state.onVisibilityChange()],
  ["pagehide", () => state.onPageHide()],
  ["pageshow", (event) => state.onPageShow((event as PageTransitionEvent).persisted === true)],
  ["keydown", onDocumentKeydown],
  ["click", onDocumentClick],
];

/* ── keyboard + outside-click (share.ts:2298-2335) ────────────────────── */

/** PlayerShell owns the player key subset; only page keys C/T are handled here. */
function onDocumentKeydown(event: Event): void {
  const keyEvent = event as KeyboardEvent;
  if (keyEvent.defaultPrevented || keyEvent.isComposing || keyEvent.altKey || keyEvent.ctrlKey || keyEvent.metaKey) return;
  const target = keyEvent.target instanceof HTMLElement ? keyEvent.target : null;
  if (keyEvent.key === "Escape") {
    if (actionsOpen.value) closeActions(true);
    else if (dockOpen.value) closeDock(true);
    else if (narrow.value && listExpanded.value && state.listVisible.value) {
      listExpanded.value = false;
      listButton.value?.focus();
    }
    else return;
    keyEvent.preventDefault();
    return;
  }
  if (target && (target.isContentEditable || target.closest("input, textarea, select, button, summary, [contenteditable]"))) return;
  const key = keyEvent.key.toLowerCase();
  if (key === "c" && captionsConfigured.value) {
    keyEvent.preventDefault();
    const current = state.captionPrefs.mode();
    setCaptionMode(current === "none" ? lastCaption.value : "none");
    return;
  }
  if (key === "t") {
    keyEvent.preventDefault();
    viewingAction(toggleTheater);
  }
}

function onDocumentClick(event: Event): void {
  const target = event.target instanceof Node ? event.target : null;
  if (actionsOpen.value && target && !actionsWrap.value?.contains(target)) {
    closeActions();
  }
  if (narrow.value && listExpanded.value && target
    && !document.getElementById("shareFolder")?.contains(target)
    && !document.getElementById("shareListToggle")?.contains(target)) {
    listExpanded.value = false;
  }
  // share.ts:2303-2305 — the dock tool buttons toggle it, so their clicks
  // are excluded from the "clicked outside" close (≤ 1180px float behavior).
  const dockToggle = target instanceof Element ? target.closest("[data-tool], .caption-style-button") : null;
  if (dockOpen.value && window.innerWidth <= 1180 && target
    && !dockRef.value?.contains(target)
    && !dockToggle) {
    closeDock();
  }
}

function onListViewportChange(): void {
  narrow.value = listViewport?.matches === true;
}

/* ── body-class mirrors (app.css `body.library-open/sidebar-collapsed/
   ask-ai-open` selectors, share.ts:1322-1344 + :678) ───────────────────── */

watch(
  [state.listVisible, narrow, listExpanded, sidebarCollapsed, dockVisible],
  () => {
    const body = document.body;
    body.classList.toggle("library-open", state.listVisible.value && narrow.value && listExpanded.value);
    body.classList.toggle("sidebar-collapsed", state.listVisible.value && !narrow.value && sidebarCollapsed.value);
    body.classList.toggle("ask-ai-open", dockVisible.value);
    body.classList.toggle("share-viewer", true);
  },
  { immediate: true, flush: "post" },
);

const expanded = computed(() => state.listVisible.value && (narrow.value ? listExpanded.value : !sidebarCollapsed.value));

function toggleList(): void {
  if (!narrow.value) {
    sidebarCollapsed.value = !sidebarCollapsed.value;
    return;
  }
  listExpanded.value = !listExpanded.value;
  if (!listExpanded.value) listButton.value?.focus({ preventScroll: true });
}

async function selectListVideo(id: string): Promise<void> {
  if (!(await state.selectFolderVideo(id))) return;
  pendingResumeVideo = id;
  syncFolderVideoUrl();
  if (narrow.value) {
    listExpanded.value = false;
    listButton.value?.focus({ preventScroll: true });
  }
}

/* ── lifecycle ────────────────────────────────────────────────────────── */

onMounted(() => {
  for (const [type, handler] of documentHandlers) document.addEventListener(type, handler);
  listViewport?.addEventListener?.("change", onListViewportChange);
  void state.initialize().finally(() => { void updates?.checkNow(); });
});

onBeforeUnmount(() => {
  for (const [type, handler] of documentHandlers) document.removeEventListener(type, handler);
  listViewport?.removeEventListener?.("change", onListViewportChange);
  document.body.classList.remove("library-open", "sidebar-collapsed", "ask-ai-open", "share-viewer");
  state.dispose();
  updates?.dispose();
});

const durationMs = computed(() => state.view.value?.durationMs ?? 0);
const viewLabel = computed(() => state.viewTitle.value || SHARE_PAGE_TITLE);
</script>

<template>
  <div class="share-viewer">
    <svg class="icon-sprite" xmlns="http://www.w3.org/2000/svg" aria-hidden="true" focusable="false">
      <symbol id="i-panel" viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16M6 9h.01M6 12h.01M6 15h.01"/></symbol>
      <symbol id="i-close" viewBox="0 0 24 24"><path d="m6 6 12 12M18 6 6 18"/></symbol>
      <symbol id="i-menu" viewBox="0 0 24 24"><path d="M4 6h16M4 12h16M4 18h16"/></symbol>
      <symbol id="i-spark" viewBox="0 0 24 24"><path d="m12 3 2.5 6.5L21 12l-6.5 2.5L12 21l-2.5-6.5L3 12l6.5-2.5Z"/></symbol>
      <symbol id="i-sliders" viewBox="0 0 24 24"><path d="M4 7h5m4 0h7M4 17h9m4 0h3"/><circle cx="11" cy="7" r="2"/><circle cx="15" cy="17" r="2"/></symbol>
      <symbol id="i-more" viewBox="0 0 24 24"><circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/></symbol>
      <symbol id="i-send" viewBox="0 0 24 24"><path d="m5 12 7-7 7 7M12 5v14"/></symbol>
      <symbol id="i-shield" viewBox="0 0 24 24"><path d="M12 3 4.5 6v5.5c0 4.4 3 8.4 7.5 9.5 4.5-1.1 7.5-5.1 7.5-9.5V6L12 3Z"/><path d="m9 12 2 2 4-4"/></symbol>
      <symbol id="i-book" viewBox="0 0 24 24"><path d="M12 6v15M3 4h5a4 4 0 0 1 4 4v13a4 4 0 0 0-4-4H3Z"/><path d="M21 4h-5a4 4 0 0 0-4 4v13a4 4 0 0 1 4-4h5Z"/></symbol>
    </svg>
    <div
      class="app-shell share-page"
      :data-view="state.folderMode.value ? 'folder' : (state.playbackVisible.value ? 'video' : undefined)"
      :data-playing="String(viewing)"
      :data-theater="String(theater)"
    >
      <button
        id="shareListToggle"
        ref="listButton"
        class="mobile-library-button"
        type="button"
        :aria-label="SHARE_VIEWER_COPY.listToggleOpen"
        aria-controls="shareFolder"
        :aria-expanded="expanded ? 'true' : 'false'"
        :hidden="!state.listVisible.value || !narrow"
        data-testid="share-list-toggle"
        @click="toggleList()"
      ><svg class="icon" aria-hidden="true"><use href="#i-menu"/></svg></button>
      <ShareFolderSidebar
        id="shareFolder"
        :state="state"
        :expanded="expanded"
        :narrow="narrow"
        @select="selectListVideo"
        @refresh="state.refreshFolder()"
        @toggle="toggleList()"
      />
      <main class="main-area" aria-labelledby="shareTitle">
        <BaseLoading v-if="state.pendingVideoId.value" label="正在開啟影片…" />
        <section class="study-view" :class="{ 'assistant-collapsed': !dockVisible }" data-testid="share-study-view">
          <header class="topbar">
            <div class="workspace-info">
              <div class="title-row"><h1 id="shareTitle" tabindex="-1">{{ viewLabel }}</h1></div>
              <p class="video-original-title" :hidden="!state.originalTitle.value" data-testid="share-original-title">{{ state.originalTitle.value }}</p>
            </div>
            <nav id="shareWorkspaceToolbar" class="workspace-toolbar" :class="{ 'share-toolbar-idle': !viewing }" :aria-label="SHARE_VIEWER_COPY.toolbarAria">
              <button
                v-if="viewing && askAvailable"
                class="tool-button tool-primary"
                type="button"
                aria-controls="shareDock"
                :aria-expanded="dockOpen && dockTab === 'ask'"
                data-tool="ask"
                data-testid="share-tool-ask"
                @click="toggleDockTool('ask', $event)"
              ><svg class="icon" aria-hidden="true"><use href="#i-spark"/></svg><span class="tool-label">{{ SHARE_VIEWER_COPY.askTool }}</span></button>
              <div id="shareActionsWrap" ref="actionsWrap" class="actions-menu-wrap">
                <button
                  id="shareMoreActionsButton"
                  ref="actionsButton"
                  class="tool-button tool-more"
                  type="button"
                  :aria-label="SHARE_VIEWER_COPY.moreActions"
                  aria-controls="shareActionsMenu"
                  :aria-expanded="actionsOpen ? 'true' : 'false'"
                  data-testid="share-more-actions"
                  @click="actionsOpen = !actionsOpen"
                ><svg class="icon" aria-hidden="true"><use href="#i-more"/></svg><span class="tool-label">{{ SHARE_VIEWER_COPY.moreLabel }}</span></button>
                <div id="shareActionsMenu" class="video-actions-menu share-actions-menu" :hidden="!actionsOpen" data-testid="share-actions-menu">
                  <div class="share-controls">
                    <section v-if="viewing" class="menu-group" :aria-label="SHARE_VIEWER_COPY.playGroup">
                      <h2 class="menu-heading">{{ SHARE_VIEWER_COPY.playGroup }}</h2>
                      <div class="share-action-row">
                        <button type="button" title="倒退 10 秒（←）" data-testid="share-seek-back" @click="viewingAction(() => seekBy(-10))">{{ SHARE_VIEWER_COPY.seekBack }}</button>
                        <button type="button" title="前進 10 秒（→）" data-testid="share-seek-forward" @click="viewingAction(() => seekBy(10))">{{ SHARE_VIEWER_COPY.seekForward }}</button>
                      </div>
                      <label class="share-check"><input type="checkbox" :checked="loopEnabled" data-testid="share-loop" @change="onLoopChange">{{ SHARE_VIEWER_COPY.loop }}</label>
                    </section>
                    <section v-if="viewing" class="menu-group" :aria-label="SHARE_VIEWER_COPY.watchGroup">
                      <h2 class="menu-heading">{{ SHARE_VIEWER_COPY.watchGroup }}</h2>
                      <div class="share-action-row">
                        <button type="button" :aria-pressed="theater" title="劇院模式（T）" data-testid="share-theater" @click="viewingAction(toggleTheater)">{{ SHARE_VIEWER_COPY.theater }}</button>
                        <button type="button" :disabled="!snapshotReady" data-testid="share-snapshot-button" @click="captureSnapshot">{{ SHARE_VIEWER_COPY.snapshot }}</button>
                      </div>
                    </section>
                    <section v-if="learningTools.length" class="menu-group" :aria-label="SHARE_VIEWER_COPY.learningGroup">
                      <h2 class="menu-heading">{{ SHARE_VIEWER_COPY.learningGroup }}</h2>
                      <div class="share-action-row">
                        <button
                          v-for="tool in learningTools"
                          :key="tool.id"
                          type="button"
                          aria-controls="shareDock"
                          :aria-expanded="dockOpen && dockTab === tool.id"
                          :data-tool="tool.id"
                          :data-testid="`share-tool-${tool.id}`"
                          @click="toggleDockTool(tool.id, $event)"
                        >{{ tool.label }}</button>
                      </div>
                    </section>
                    <section class="menu-group share-page-settings" :aria-label="SHARE_VIEWER_COPY.displayGroup">
                      <h2 class="menu-heading">{{ SHARE_VIEWER_COPY.displayGroup }}</h2>
                      <div class="share-action-row share-preference-row">
                        <div class="share-theme-setting"><span>主題</span><ThemeToggle /></div>
                        <TimezoneToggle v-if="timezoneMounted" />
                      </div>
                    </section>
                    <details v-if="viewing" class="share-shortcuts"><summary>{{ SHARE_VIEWER_COPY.shortcutsSummary }}</summary><p>{{ SHARE_VIEWER_COPY.shortcuts }}</p></details>
                  </div>
                </div>
              </div>
            </nav>
          </header>
          <ShareUpdateNotice
            :service="updates"
            :collect-positions="collectResumePositions"
            :resume-video-id="resumeVideoId"
          />
          <ShareAccessBlock :state="state" />
          <section class="study-content" :hidden="!state.playbackVisible.value" aria-label="分享影片播放器" data-testid="share-playback">
            <div class="study-grid">
              <div class="study-column">
                <section class="player-card card share-player">
                  <PlayerShell
                    ref="shellRef"
                    player-id="sharedVideo"
                    class="share-stage"
                    :media="state.playerMedia.value"
                    :watch-target="state.watchTarget.value"
                    :captions-data="state.captionsProvider"
                    :captions-schema="state.captionsSchemaProvider"
                    :captions-panel="stylePanelRef?.panelHost ?? null"
                    :chapters-read-only="true"
                    :chapters-request="null"
                    :show-chapters-host="false"
                    :can-interact="state.ensureActive"
                    :update-notice="updates ? { noteUnavailable: updates.noteUnavailable } : null"
                    @notice="onPlayerNotice"
                    @style-input="onStyleInput($event.values, $event.event)"
                    @presentation-change="onPresentationChange"
                    @chapter-change="onChapterChange"
                  />
                  <ShareCaptionBar
                    :prefs="state.captionPrefs"
                    :visible="viewing && captionsConfigured"
                    :style-expanded="dockOpen && dockTab === 'style'"
                    @mode-change="setCaptionMode"
                    @format-change="setCaptionFormat"
                    @open-style="toggleDockTool('style', $event)"
                  />
                </section>
                <p class="share-player-message" role="status" :hidden="!captionNote" data-testid="share-caption-note">{{ captionNote }}</p>
                <p class="share-player-message" role="status" aria-live="polite" :hidden="!playerMessage" data-testid="share-player-message">{{ playerMessage }}</p>
                <ShareSnapshotPanel ref="snapshotPanelRef" :snapshot="snapshot" canvas-id="shareSnapshotCanvas" />
                <div class="video-info">
                  <a
                    v-if="state.historyLinkVisible.value"
                    class="source-link-header"
                    :href="'/history'"
                    :title="SHARE_VIEWER_COPY.historyLinkTitle"
                    data-testid="share-history-link"
                  >{{ state.historyLinkLabel.value }}</a>
                </div>
              </div>
              <aside id="shareDock" ref="dockRef" class="assistant-column" :aria-label="SHARE_VIEWER_COPY.dockAria" :hidden="!dockVisible" data-testid="share-dock">
                <div class="dock-tabs" role="tablist" :aria-label="SHARE_VIEWER_COPY.dockTabsAria">
                  <button
                    v-for="tool in dockTools"
                    :key="tool.id"
                    class="dock-tab"
                    type="button"
                    role="tab"
                    :aria-selected="dockTab === tool.id ? 'true' : 'false'"
                    :data-testid="`share-dock-tab-${tool.id}`"
                    @click="setDock(true, tool.id)"
                  ><svg v-if="tool.icon" class="icon" aria-hidden="true"><use :href="tool.icon"/></svg>{{ tool.label }}</button>
                  <button class="icon-button assistant-close" type="button" :aria-label="SHARE_VIEWER_COPY.dockClose" data-testid="share-dock-close" @click="closeDock(true)">
                    <svg class="icon" aria-hidden="true"><use href="#i-close"/></svg>
                  </button>
                </div>
                <!-- Deferred panels stay mounted after first use. The chapter
                     host also serves the player timeline, so it mounts eagerly. -->
                <ShareAskPanel
                  v-if="askMounted"
                  :model="askModel"
                  :duration-ms="durationMs"
                  v-show="dockTab === 'ask'"
                  :visible="dockTab === 'ask'"
                  @seek="seekShared"
                />
                <section
                  class="assistant-card chapters-card card"
                  role="tabpanel"
                  :hidden="dockTab !== 'chapters'"
                  data-testid="share-chapters-panel"
                >
                  <ChaptersHost
                    ref="chaptersHostRef"
                    :player="playerEl()"
                    :request="null"
                    :read-only="true"
                    @seek="seekChapter"
                    @change="onChapterChange"
                  />
                </section>
                <ShareCaptionStylePanel
                  ref="stylePanelRef"
                  :visible="dockTab === 'style'"
                  :enabled="captionsConfigured"
                  @reset="resetCaptionSettings"
                />
                <ShareReadingPanel
                  v-if="readingMounted"
                  v-show="dockTab === 'reading'"
                  :visible="dockTab === 'reading'"
                  :reading="state.view.value?.reading ?? null"
                />
              </aside>
            </div>
          </section>
        </section>
      </main>
    </div>
  </div>
</template>

<style src="../components/page-base.css"></style>
<style src="../features/sharing/viewer/share-viewer.css"></style>
