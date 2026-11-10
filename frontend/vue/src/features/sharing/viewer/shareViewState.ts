/**
 * SharePage view state (S03-S13 — frontend/src/share.ts control flow).
 *
 * One share-scoped model per page (§5.2/X07/X16): every request goes through
 * the share client under `/s/<token>/`, nothing touches the workspace stores,
 * and the share token lives only inside the client closure — never in
 * storage, URLs beyond the page path, or logs.
 *
 * Control flow is the legacy guest controller one-for-one:
 * - `initialize` (share.ts:2213-2258): info → unlock form / auto unlock;
 *   `?google=` outcomes keep their three legacy notices (S04);
 * - `unlock` (share.ts:2155-2205): password/google gating, POST `open` spends
 *   exactly one view per successful unlock (S04/1.4);
 * - `renderFolder` / `renderView` (share.ts:1198-1500): list, selection,
 *   capability wiring, watermark + status pollers — with every stale response
 *   discarded by generation/scope checks (S07/S13, X10);
 * - `checkStatus` (share.ts:1089-1122) every 15 s: strict grant validation
 *   (S05), transient failures keep the screen and reconnect copy (S06/X15),
 *   permanent ones stop access + polling without leaking old content;
 * - `selectFolderVideo` / `refreshFolder` (share.ts:1247-1300): per-video
 *   isolation — switching clears the previous captions, snapshot, chapters
 *   and conversation before the next view renders (S13/X10).
 */
import { computed, reactive, ref, type ComputedRef, type Ref } from "vue";
import type { CaptionsData, CaptionsGlobalApi, ChapterPayload } from "../../../adapters/classicEngines";
import type { ShareClient } from "../../../api/clients/share";
import { isApiError } from "../../../api/errors";
import type { KeyValueStore } from "../../../core/storage";
import type { PlayerMedia } from "../../player/playback";
import type { WatchTarget } from "../../watch/useWatchReporter";
import type { ShareCapabilities } from "../../../core/dto";
import type {
  ShareViewerCaptions,
  ShareViewerFolder,
  ShareViewerVideoItem,
  ShareViewerView,
  ShareViewerWatermark,
} from "../types";
import { decodeShareStatusValid, shareCaptionsEngineData } from "../types";
import { createCaptionPreferenceStore, type CaptionPreferenceStore } from "./captionPreferences";
import type { ShareAskFrameControl, ShareAskModel, ShareAskScope } from "./shareAskState";
import {
  playbackCompleted,
  createShareProgressTracker,
  type ResumeEnvelopeSeam,
  type ShareProgressContext,
  type ShareProgressTracker,
} from "./shareProgress";
import { isTransientShareFailure, shareFailureMessage } from "./shareErrors";
import { parseShareBase, protectedShareUrl, readGoogleOutcome, readResumeVideoId } from "./sharePath";
import {
  listDurationLabel,
  googleOutcomeNotice,
  SHARE_PAGE_TITLE,
  SHARE_VIEWER_COPY,
  shareDocumentTitle,
} from "./viewerCopy";
import { watermarkCorner, watermarkText, type WatermarkCorner } from "./watermark";

/** share.ts:234-238 ShareRequirements. */
export interface ShareRequirements {
  passwordRequired: boolean;
  googleRequired: boolean;
  googleAuthorized: boolean;
}

/** List-row view model (share.ts:1126-1131, :1185-1224). */
export interface ShareVideoRowView {
  id: string;
  title: string;
  durationLabel: string;
  durationMs: number | null;
  progressLabel: string;
  progressState: "none" | "partial" | "completed";
  selected: boolean;
}

export interface ShareViewerStateDeps {
  client: ShareClient;
  ask: ShareAskModel;
  /** The pinned-frame seam (X22): `clearMedia` clears it with the media so a
   * stale frame can never ride into the next video's question (Q06/S13). */
  frame: ShareAskFrameControl;
  /** share.ts:405-406 + clearCaptions():792 — the page-owned player message
   * and caption note die with the media, like `shareOriginalTitle`. */
  clearNotices(): void;
  /** Update-notice seams (X15 transient classification, X27 resume envelope). */
  isTransientError(error: unknown): boolean;
  noteUnavailable(): void;
  resume: ResumeEnvelopeSeam | null;
  /** The page's single media element (progress + snapshot read it). */
  playerEl(): HTMLVideoElement | null;
  /** `window.location` seams (kept injectable for tests). */
  locationPathname(): string;
  locationSearch(): string;
  origin(): string;
  navigate(url: string): void;
  setTitle(title: string): void;
  /** Timezone-aware `now` for the watermark line (share.ts:1072). */
  formatNow(): string;
  now(): number;
  /** Captions engine helpers for the preference store (X19/X26). */
  captionsApi: Pick<CaptionsGlobalApi, "normaliseValues" | "playbackMode">;
  storage: KeyValueStore | null;
}

export interface ShareViewerState {
  /* ── access / status block ───────────────────────────────────────────── */
  statusText: Ref<string>;
  errorText: Ref<string>;
  retryVisible: Ref<boolean>;
  unlockVisible: Ref<boolean>;
  unlockBusy: Ref<boolean>;
  unlockDisabled: ComputedRef<boolean>;
  unlockButtonLabel: ComputedRef<string>;
  requirements: Ref<ShareRequirements | null>;
  passwordRequired: ComputedRef<boolean>;
  googleRequired: ComputedRef<boolean>;
  googleStatusText: Ref<string>;
  googleStatusState: Ref<"idle" | "ok" | "denied">;
  googleButtonLabel: ComputedRef<string>;
  passwordValue: Ref<string>;
  active: Ref<boolean>;

  /* ── folder list ─────────────────────────────────────────────────────── */
  folderMode: Ref<boolean>;
  folderTitle: Ref<string>;
  videos: Ref<ShareViewerVideoItem[]>;
  rows: ComputedRef<ShareVideoRowView[]>;
  listCountLabel: ComputedRef<string>;
  listRefreshBusy: Ref<boolean>;
  listVisible: ComputedRef<boolean>;
  selectionHintText: ComputedRef<string>;
  selectionHintVisible: ComputedRef<boolean>;

  /* ── current view ────────────────────────────────────────────────────── */
  view: Ref<ShareViewerView | null>;
  viewTitle: Ref<string>;
  originalTitle: Ref<string>;
  playbackVisible: Ref<boolean>;
  playerMedia: ComputedRef<PlayerMedia | null>;
  watchTarget: ComputedRef<WatchTarget | null>;
  chapters: Ref<ChapterPayload | null>;
  chaptersEnabled: Ref<boolean>;
  captions: Ref<ShareViewerCaptions | null>;
  captionPrefs: CaptionPreferenceStore;
  captionsProvider: () => CaptionsData | null;
  captionsSchemaProvider: () => ShareViewerCaptions["schema"];
  watermark: Ref<ShareViewerWatermark | null>;
  watermarkLine: Ref<string>;
  watermarkCornerName: Ref<WatermarkCorner>;
  watermarkVisible: Ref<boolean>;
  viewerEmail: Ref<string>;
  viewerAuthenticated: Ref<boolean>;
  historyLinkVisible: ComputedRef<boolean>;
  historyLinkLabel: ComputedRef<string>;
  generation: ComputedRef<number>;
  progress: ShareProgressTracker;
  askScope: () => ShareAskScope;

  /* ── actions ─────────────────────────────────────────────────────────── */
  initialize(): Promise<void>;
  submitUnlock(): Promise<void>;
  startGoogle(): void;
  checkStatus(): Promise<void>;
  selectFolderVideo(id: string): Promise<boolean>;
  refreshFolder(): Promise<void>;
  stopPlayback(reason: string): void;
  reset(): number;
  /** share.ts:1043-1047 `checkExpiry` — also stops an expired grant. */
  ensureActive(): boolean;
  renderWatermark(): void;
  onVisibilityChange(): void;
  onPageHide(): void;
  onPageShow(persisted: boolean): void;
  refreshViewer(): Promise<void>;
  dispose(): void;
}

export function createShareViewerState(deps: ShareViewerStateDeps): ShareViewerState {
  const base = parseShareBase(deps.locationPathname());

  /* ── module state (share.ts:232-285) ─────────────────────────────────── */
  let generation = 0;
  let requirements: ShareRequirements | null = null;
  let busy = false;
  let polling = false;
  let connectionInterrupted = false;
  let pollTimer: ReturnType<typeof setInterval> | null = null;
  let expiryTimer: ReturnType<typeof setTimeout> | null = null;
  let watermarkTimer: ReturnType<typeof setInterval> | null = null;
  let expiresAt: number | null = null;
  let watermarkPosition = 0;
  let suspended = false;
  let folderMode = false;
  let selectedVideo: string | null = null;
  let currentViewId = "";
  let choosingVideo = false;
  let refreshingFolder = false;
  let requestedResumeOnce = readResumeVideoId(deps.locationSearch());

  /* ── reactive surface ────────────────────────────────────────────────── */
  const statusText = ref<string>(SHARE_VIEWER_COPY.checking);
  const errorText = ref("");
  const retryVisible = ref(false);
  const unlockVisible = ref(false);
  const unlockBusy = ref(false);
  const requirementsRef = ref<ShareRequirements | null>(null);
  const googleStatusText = ref("");
  const googleStatusState = ref<"idle" | "ok" | "denied">("idle");
  const googleEmail = ref("");
  const passwordValue = ref("");
  const active = ref(false);
  const folderModeRef = ref(false);
  const folderTitle = ref<string>(SHARE_VIEWER_COPY.listTitle);
  const videos = ref<ShareViewerVideoItem[]>([]);
  const listRefreshBusy = ref(false);
  const view = ref<ShareViewerView | null>(null);
  const viewTitle = ref(SHARE_PAGE_TITLE);
  const originalTitle = ref("");
  const playbackVisible = ref(false);
  const chapters = ref<ChapterPayload | null>(null);
  const chaptersEnabled = ref(false);
  const captions = ref<ShareViewerCaptions | null>(null);
  const watermark = ref<ShareViewerWatermark | null>(null);
  const watermarkLine = ref("");
  const watermarkCornerName = ref<WatermarkCorner>("top-left");
  const watermarkVisible = ref(false);
  const viewerEmail = ref("");
  const viewerAuthenticated = ref(false);
  const videoProgress = reactive(new Map<string, number>());

  const captionPrefs = createCaptionPreferenceStore({
    api: deps.captionsApi,
    storage: deps.storage,
  });

  /* ── error copy (share.ts:455-460 + thrown legacy messages) ──────────── */
  function stopMessage(error: unknown): string {
    if (!isApiError(error) && error instanceof Error) return error.message;
    return shareFailureMessage(error, "request");
  }

  function clearTimers(): void {
    if (pollTimer !== null) clearInterval(pollTimer);
    if (expiryTimer !== null) clearTimeout(expiryTimer);
    if (watermarkTimer !== null) clearInterval(watermarkTimer);
    pollTimer = expiryTimer = watermarkTimer = null;
  }

  function clearSecrets(): void {
    passwordValue.value = "";
  }

  /* ── expiry (share.ts:1043-1065) ─────────────────────────────────────── */
  function ensureActive(): boolean {
    if (!active.value) return false;
    if (expiresAt !== null && deps.now() >= expiresAt) {
      stopPlayback(SHARE_VIEWER_COPY.expired);
      return false;
    }
    return true;
  }

  function scheduleExpiry(): void {
    if (expiryTimer !== null) clearTimeout(expiryTimer);
    expiryTimer = null;
    if (!ensureActive() || expiresAt === null) return;
    expiryTimer = setTimeout(scheduleExpiry, Math.min(expiresAt - deps.now(), 2147483647));
  }

  function setExpiry(value: string | null | undefined): boolean {
    expiresAt = value == null ? null : new Date(value).getTime();
    if (expiresAt !== null && !Number.isFinite(expiresAt)) {
      throw new Error(SHARE_VIEWER_COPY.invalidExpiry);
    }
    scheduleExpiry();
    return active.value;
  }

  /* ── media teardown (share.ts:371-398 `clearMedia`) ──────────────────── */
  function clearMedia(): void {
    progress.reset();
    captionPrefs.detach();
    captions.value = null;
    chaptersEnabled.value = false;
    chapters.value = null;
    watermark.value = null;
    watermarkVisible.value = false;
    watermarkLine.value = "";
    // share.ts:394-395 (`clearSnapshot(); clearAsk();`) — the pinned frame,
    // its figure/download URL and the ask attachment die with the media
    // (X22/S13); the trailing preview sync keeps removeFrame's cleanup order
    // so the previous video's canvas/time never reach the next question.
    deps.frame.clearPinned();
    deps.ask.clear();
    deps.frame.syncPreview(true);
    deps.clearNotices();
    playbackVisible.value = false;
    originalTitle.value = "";
    currentViewId = "";
  }

  /* ── generation-scoped polling (share.ts:1089-1122 `checkStatus`) ────── */
  function statusAction(): string {
    return folderMode && selectedVideo
      ? `videos/${encodeURIComponent(selectedVideo)}/status`
      : "status";
  }

  function progressAction(): string {
    return folderMode && selectedVideo
      ? `videos/${encodeURIComponent(selectedVideo)}/progress`
      : "progress";
  }

  function progressVideoKey(): string {
    return folderMode && selectedVideo ? String(selectedVideo) : currentViewId;
  }

  function mediaIdentity(): string {
    const current = view.value;
    if (!current) return "";
    try {
      const descriptor = current.playback;
      return protectedShareUrl(
        base,
        descriptor?.webmUrl || current.mediaUrl,
        deps.origin(),
      );
    } catch {
      return "";
    }
  }

  function progressContext(): ShareProgressContext | null {
    if (!active.value) return null;
    return {
      generation,
      action: progressAction(),
      videoKey: progressVideoKey(),
      mediaIdentity: mediaIdentity(),
    };
  }

  function retainDuringReconnect(error: unknown): boolean {
    if (!isTransientShareFailure(error, deps.isTransientError)) return false;
    connectionInterrupted = true;
    deps.noteUnavailable();
    statusText.value = SHARE_VIEWER_COPY.reconnecting;
    return true;
  }

  async function checkStatus(): Promise<void> {
    if (!ensureActive() || polling) return;
    const scope = generation;
    let received = false;
    polling = true;
    try {
      // share.ts:1093-1100: a well-formed refusal is an HTTP error, but a
      // *shape* violation (missing active/expires_at) reads as authorization
      // loss — so the decoder never refuses and the model raises the legacy
      // message itself.
      const decoded = await deps.client.call(statusAction(), (value) => ({ grant: decodeShareStatusValid(value) }));
      received = true;
      if (scope !== generation || !active.value) return;
      if (decoded.grant === null) throw new Error(SHARE_VIEWER_COPY.authorizationLost);
      setExpiry(decoded.grant.expiresAt);
      if (active.value && connectionInterrupted) {
        connectionInterrupted = false;
        statusText.value = SHARE_VIEWER_COPY.reconnected;
      }
    } catch (error) {
      if (scope !== generation || !active.value) return;
      if (!received && retainDuringReconnect(error)) return;
      stopPlayback(stopMessage(error));
    } finally {
      if (scope === generation) polling = false;
    }
  }

  function pollStatus(): void {
    if (typeof document !== "undefined" && document.hidden) return;
    void checkStatus();
  }

  /* ── list rendering (share.ts:1126-1235) ─────────────────────────────── */
  function rowProgress(id: string, durationMs: number | null): { label: string; state: "none" | "partial" | "completed" } {
    const positionMs = Number(videoProgress.get(id)) || 0;
    const done = playbackCompleted(positionMs, Number(durationMs) || 0);
    if (done) return { label: SHARE_VIEWER_COPY.videoCompleted, state: "completed" };
    if (positionMs > 0) {
      return { label: SHARE_VIEWER_COPY.videoLastPosition(listDurationLabel(positionMs)), state: "partial" };
    }
    return { label: "", state: "none" };
  }

  const rows = computed<ShareVideoRowView[]>(() =>
    videos.value.map((item) => {
      const selected = !folderModeRef.value || item.id === selectedVideo;
      const progress = rowProgress(item.id, item.durationMs);
      return {
        id: item.id,
        title: String(item.translatedTitle || item.title || SHARE_PAGE_TITLE),
        durationLabel: listDurationLabel(item.durationMs),
        durationMs: item.durationMs,
        progressLabel: progress.label,
        progressState: progress.state,
        selected,
      };
    }));

  const completedCount = computed(() =>
    videos.value.filter((item) => rowProgress(item.id, item.durationMs).state === "completed").length);

  const listCountLabel = computed(() =>
    SHARE_VIEWER_COPY.listCountLabel(videos.value.length, completedCount.value));

  function renderVideoList(items: ShareViewerVideoItem[], isFolder: boolean): void {
    videos.value = isFolder
      ? items.filter((item) => /^[A-Za-z0-9-]+$/.test(item.id))
      : [...items];
    for (const item of videos.value) {
      const position = Number(item.positionMs);
      if (Number.isSafeInteger(position) && position > 0) videoProgress.set(String(item.id), position);
    }
  }

  /* ── watermark (share.ts:1067-1077) ──────────────────────────────────── */
  function renderWatermark(): void {
    if (!ensureActive() || !watermark.value?.enabled) return;
    // share.ts:1072 — the overlay identity is the grant's verified viewer,
    // separate from the signed-in account behind the history link (S11).
    watermarkLine.value = watermarkText(watermark.value, watermark.value.viewer || null, deps.formatNow());
    watermarkCornerName.value = watermarkCorner(watermarkPosition);
    watermarkPosition += 1;
    watermarkVisible.value = true;
  }

  /* ── view rendering (share.ts:1198-1500) ─────────────────────────────── */
  function renderFolder(folder: ShareViewerFolder | null): void {
    if (!folder) throw new Error(SHARE_VIEWER_COPY.invalidFolder);
    folderMode = true;
    folderModeRef.value = true;
    active.value = true;
    if (!setExpiry(folder.expiresAt)) return;
    const title = String(folder.title || "分享資料夾");
    folderTitle.value = title;
    renderVideoList(folder.videos, true);
    deps.ask.applyAi(folder.ai);
    if (!selectedVideo) {
      viewTitle.value = title;
      deps.setTitle(shareDocumentTitle(title));
    }
    unlockVisible.value = false;
    retryVisible.value = false;
    selectionHintVisibleHint();
    clearSecrets();
    statusText.value = "";
    if (pollTimer !== null) clearInterval(pollTimer);
    pollTimer = setInterval(pollStatus, 15000);
    const resumeVideo = requestedResumeOnce;
    requestedResumeOnce = null;
    if (resumeVideo && videos.value.some((item) => item.id === resumeVideo)) {
      queueMicrotask(() => void selectFolderVideo(resumeVideo));
    }
  }

  function selectionHintVisibleHint(): void {
    // share.ts:1222-1224 — hint only while no video is on screen.
    selectionHintActive.value = true;
  }
  const selectionHintActive = ref(false);
  const selectionHintText = computed(() =>
    videos.value.length ? SHARE_VIEWER_COPY.selectionHint : SHARE_VIEWER_COPY.selectionEmpty);
  const selectionHintVisible = computed(() =>
    selectionHintActive.value && !playbackVisible.value);

  function renderView(next: ShareViewerView | null): void {
    if (!next) throw new Error(SHARE_VIEWER_COPY.invalidView);
    // share.ts:1457 — media URL validation first (throws the legacy message).
    protectedShareUrl(base, next.mediaUrl, deps.origin());
    if (next.playback) {
      protectedShareUrl(base, next.playback.webmUrl, deps.origin());
      if (next.playback.state !== "ready") {
        protectedShareUrl(base, next.playback.statusUrl, deps.origin());
      }
    }
    active.value = true;
    currentViewId = String(next.id || "");
    if (!setExpiry(next.expiresAt)) return;
    const title = String(next.translatedTitle || next.title || SHARE_PAGE_TITLE);
    viewTitle.value = title;
    originalTitle.value = next.translatedTitle && next.title !== title ? String(next.title) : "";
    deps.setTitle(shareDocumentTitle(title));
    if (!folderMode) {
      folderTitle.value = SHARE_VIEWER_COPY.listTitle;
      renderVideoList([{
        id: next.id,
        title: next.title,
        translatedTitle: next.translatedTitle,
        durationMs: next.durationMs,
        positionMs: next.positionMs,
      }], false);
    }
    view.value = next;
    watermark.value = next.watermark || { enabled: false, text: null, viewer: null };
    captions.value = next.captions;
    captionPrefs.attach(next.captions);
    deps.ask.applyAi(next.ai);
    chaptersEnabled.value = next.chapters?.enabled === true;
    chapters.value = next.chapters ?? null;
    progress.beginRestore();
    renderWatermark();
    if (watermarkTimer !== null) clearInterval(watermarkTimer);
    watermarkTimer = watermark.value.enabled ? setInterval(renderWatermark, 10000) : null;
    if (pollTimer !== null) clearInterval(pollTimer);
    pollTimer = setInterval(pollStatus, 15000);
    unlockVisible.value = false;
    playbackVisible.value = true;
    selectionHintActive.value = false;
    retryVisible.value = false;
    statusText.value = "";
    errorText.value = "";
    clearSecrets();
  }

  /* ── player wiring ───────────────────────────────────────────────────── */
  const playerMedia = computed<PlayerMedia | null>(() => {
    const current = view.value;
    if (!current || !current.mediaUrl) return null;
    try {
      const mediaUrl = protectedShareUrl(base, current.mediaUrl, deps.origin());
      const descriptor = current.playback;
      // share.ts:1404-1406: without a playback block the original plays
      // directly. The synthetic "ready" descriptor keeps the player on the
      // share media URL — `/media/...` is never constructed here (X05).
      const playback = {
        state: descriptor?.state || "ready",
        webmUrl: descriptor?.webmUrl
          ? protectedShareUrl(base, descriptor.webmUrl, deps.origin())
          : mediaUrl,
        originalUrl: mediaUrl,
        mimeType: descriptor?.mimeType ?? null,
        sourceId: descriptor?.sourceId ?? null,
        statusUrl: descriptor?.statusUrl
          ? new URL(protectedShareUrl(base, descriptor.statusUrl, deps.origin())).pathname
          : "",
        retryAfterSeconds: descriptor?.retryAfterSeconds ?? null,
        storyboard: descriptor?.storyboard ?? null,
      };
      return { videoId: current.id, mediaKey: current.mediaUrl, playback };
    } catch {
      return null;
    }
  });

  const watchTarget = computed<WatchTarget | null>(() => {
    const current = view.value;
    if (!current || !active.value || !base) return null;
    const url = folderMode && selectedVideo
      ? `${base}videos/${encodeURIComponent(selectedVideo)}/watch`
      : `${base}watch`;
    return { videoId: String(current.id), url };
  });

  function captionsProvider(): CaptionsData | null {
    const current = captions.value;
    if (!current || !current.enabled) return null;
    return shareCaptionsEngineData(current, captionPrefs.settings());
  }

  function captionsSchemaProvider(): ShareViewerCaptions["schema"] {
    return captions.value?.schema ?? null;
  }

  /* ── progress (share.ts:507-607) ─────────────────────────────────────── */
  const progress = createShareProgressTracker({
    loadPosition: () =>
      deps.client.getProgress(folderMode && selectedVideo ? String(selectedVideo) : undefined),
    savePosition: (positionMs, keepalive) => {
      void deps.client.saveProgress(
        positionMs,
        folderMode && selectedVideo ? String(selectedVideo) : undefined,
        { keepalive },
      ).catch(() => undefined);
    },
    resume: deps.resume,
    playerId: "sharedVideo",
    player: () => deps.playerEl(),
    context: progressContext,
    onPosition: (videoKey, positionMs) => {
      videoProgress.set(videoKey, positionMs);
    },
  });

  function askScope(): ShareAskScope {
    return {
      generation,
      active: active.value,
      folderMode,
      selectedVideo,
      videoId: folderMode && selectedVideo ? String(selectedVideo) : undefined,
    };
  }



  /* ── access flow (share.ts:2155-2258) ────────────────────────────────── */
  function setBusy(value: boolean): void {
    busy = value;
    unlockBusy.value = value;
  }

  const unlockDisabled = computed(() =>
    unlockBusy.value || Boolean(requirementsRef.value?.googleRequired && !requirementsRef.value.googleAuthorized));
  const unlockButtonLabel = computed(() => (unlockBusy.value ? SHARE_VIEWER_COPY.unlockBusy : SHARE_VIEWER_COPY.unlockSubmit));
  /** share.ts:2246 — the label follows the identity Google reported (S04). */
  const googleButtonLabel = computed(() =>
    googleEmail.value ? SHARE_VIEWER_COPY.googleRelogin : SHARE_VIEWER_COPY.googleLogin);

  function credentials(): { password?: string } {
    const result: { password?: string } = {};
    if (requirements?.passwordRequired) {
      const password = passwordValue.value;
      if (!password) throw new Error(SHARE_VIEWER_COPY.passwordRequired);
      result.password = password;
    }
    if (requirements?.googleRequired && !requirements.googleAuthorized) {
      throw new Error(SHARE_VIEWER_COPY.googleRequiredFirst);
    }
    return result;
  }

  async function submitUnlock(): Promise<void> {
    if (!requirements || busy || active.value) return;
    const scope = generation;
    errorText.value = "";
    let identity: { password?: string };
    try {
      identity = credentials();
    } catch (error) {
      errorText.value = error instanceof Error ? error.message : String(error);
      return;
    }
    setBusy(true);
    try {
      const result = await deps.client.openShare(identity);
      if (scope !== generation) return;
      if (result.folderSelected) renderFolder(result.folder);
      else renderView(result.view);
    } catch (error) {
      if (scope !== generation) return;
      if (active.value) stopPlayback(stopMessage(error));
      else {
        errorText.value = stopMessage(error);
        statusText.value = SHARE_VIEWER_COPY.notUnlocked;
        retryVisible.value = true;
      }
    } finally {
      if (scope === generation) setBusy(false);
    }
  }

  /** share.ts:573-580 `startGoogle` — the share authorization entry (A06). */
  function startGoogle(): void {
    if (!requirements?.googleRequired || busy || active.value) return;
    clearSecrets();
    setBusy(true);
    deps.navigate(`${base}login`);
  }

  async function initialize(): Promise<void> {
    const scope = reset();
    suspended = false;
    retryVisible.value = false;
    errorText.value = "";
    statusText.value = SHARE_VIEWER_COPY.checking;
    if (!base) {
      stopPlayback(SHARE_VIEWER_COPY.invalidLink);
      return;
    }
    try {
      const info: ShareCapabilities = await deps.client.getInfo();
      if (scope !== generation) return;
      requirements = {
        passwordRequired: info.passwordRequired,
        googleRequired: info.googleRequired,
        googleAuthorized: info.googleAuthorized,
      };
      requirementsRef.value = requirements;
      const email = info.googleEmail ?? "";
      googleEmail.value = email;
      googleStatusText.value = requirements.googleRequired
        ? email
          ? requirements.googleAuthorized
            ? SHARE_VIEWER_COPY.googleAuthorized(email)
            : SHARE_VIEWER_COPY.googleDenied(email)
          : SHARE_VIEWER_COPY.googleIdle
        : "";
      googleStatusState.value = !email ? "idle" : requirements.googleAuthorized ? "ok" : "denied";
      setBusy(false);
      if (!requirements.passwordRequired && (!requirements.googleRequired || requirements.googleAuthorized)) {
        await submitUnlock();
      } else {
        unlockVisible.value = true;
        statusText.value = "請完成驗證以觀看影片。";
        const outcome = googleOutcomeNotice(readGoogleOutcome(deps.locationSearch()));
        if (outcome) errorText.value = outcome;
      }
    } catch (error) {
      if (scope === generation) stopPlayback(stopMessage(error));
    }
    void refreshViewer();
  }

  /** share.ts:493-500 `showViewerAccount` (S11 — never invents a session). */
  async function refreshViewer(): Promise<void> {
    try {
      const session = await deps.client.getViewer();
      viewerAuthenticated.value = session.authenticated === true;
      viewerEmail.value = session.authenticated === true ? String(session.email ?? "") : "";
    } catch {
      viewerAuthenticated.value = false;
      viewerEmail.value = "";
    }
  }

  /* ── folder interactions (share.ts:1247-1300) ────────────────────────── */
  async function selectFolderVideo(id: string): Promise<boolean> {
    if (!folderMode || !ensureActive() || choosingVideo) return false;
    if (!videos.value.some((item) => item.id === id)) return false;
    if (id === selectedVideo && playbackVisible.value) return true;
    choosingVideo = true;
    const scope = generation;
    let received = false;
    try {
      const next = await deps.client.getView(id);
      received = true;
      if (scope !== generation || !active.value || !videos.value.some((item) => item.id === id)) return false;
      clearTimers();
      clearMedia();
      selectedVideo = id;
      renderView(next);
      return true;
    } catch (error) {
      if (scope !== generation) return false;
      if (!received && retainDuringReconnect(error)) return false;
      stopPlayback(stopMessage(error));
      return false;
    } finally {
      if (scope === generation) choosingVideo = false;
    }
  }

  async function refreshFolder(): Promise<void> {
    if (!folderMode || !ensureActive() || refreshingFolder) return;
    refreshingFolder = true;
    listRefreshBusy.value = true;
    const scope = generation;
    let received = false;
    try {
      const folder = await deps.client.getFolder();
      received = true;
      if (scope !== generation || !active.value) return;
      if (selectedVideo && !(folder?.videos ?? []).some((item) => item.id === selectedVideo)) {
        clearTimers();
        clearMedia();
        selectedVideo = null;
      }
      renderFolder(folder);
    } catch (error) {
      if (scope !== generation) return;
      if (!received && retainDuringReconnect(error)) return;
      stopPlayback(stopMessage(error));
    } finally {
      if (scope === generation) {
        refreshingFolder = false;
        listRefreshBusy.value = false;
      }
    }
  }

  /* ── stop/reset (share.ts:399-438) ────────────────────────────────────── */
  function reset(): number {
    generation += 1;
    active.value = false;
    busy = false;
    unlockBusy.value = false;
    polling = false;
    connectionInterrupted = false;
    requirements = null;
    requirementsRef.value = null;
    googleStatusText.value = "";
    googleStatusState.value = "idle";
    googleEmail.value = "";
    folderMode = false;
    folderModeRef.value = false;
    choosingVideo = false;
    refreshingFolder = false;
    listRefreshBusy.value = false;
    selectedVideo = null;
    videos.value = [];
    videoProgress.clear();
    currentViewId = "";
    expiresAt = null;
    clearTimers();
    clearMedia();
    clearSecrets();
    view.value = null;
    unlockVisible.value = false;
    viewTitle.value = SHARE_PAGE_TITLE;
    deps.setTitle(`${SHARE_PAGE_TITLE} · Vidora`);
    folderTitle.value = SHARE_VIEWER_COPY.listTitle;
    selectionHintActive.value = false;
    watermarkPosition = 0;
    return generation;
  }

  function stopPlayback(reason: string): void {
    reset();
    statusText.value = SHARE_VIEWER_COPY.stopped;
    errorText.value = reason || SHARE_VIEWER_COPY.fallbackError;
    retryVisible.value = true;
  }

  /* ── page lifecycle (share.ts:2294-2297) ─────────────────────────────── */
  function onVisibilityChange(): void {
    if (typeof document === "undefined" || !document.hidden) {
      if (ensureActive()) void checkStatus();
    }
  }

  function onPageHide(): void {
    progress.flushKeepalive();
    suspended = true;
    reset();
  }

  function onPageShow(persisted: boolean): void {
    if (persisted || suspended) void initialize();
  }

  /** share.ts:2283-2294 — native fullscreen guard lives in watermark.ts;
   * the page performs the exit and shows the legacy limitation message. */

  const generationView = computed(() => generation);
  const historyLinkVisible = computed(() => viewerAuthenticated.value && viewerEmail.value !== "");
  const historyLinkLabel = computed(() => SHARE_VIEWER_COPY.historyLinkLabel(viewerEmail.value));
  const listVisible = computed(() => folderModeRef.value || playbackVisible.value);

  return {
    statusText,
    errorText,
    retryVisible,
    unlockVisible,
    unlockBusy,
    unlockDisabled,
    unlockButtonLabel,
    requirements: requirementsRef,
    passwordRequired: computed(() => requirementsRef.value?.passwordRequired === true),
    googleRequired: computed(() => requirementsRef.value?.googleRequired === true),
    googleStatusText,
    googleStatusState,
    googleButtonLabel,
    passwordValue,
    active,
    folderMode: folderModeRef,
    folderTitle,
    videos,
    rows,
    listCountLabel,
    listRefreshBusy,
    listVisible,
    selectionHintText,
    selectionHintVisible,
    view,
    viewTitle,
    originalTitle,
    playbackVisible,
    playerMedia,
    watchTarget,
    chapters,
    chaptersEnabled,
    captions,
    captionPrefs,
    captionsProvider,
    captionsSchemaProvider,
    watermark,
    watermarkLine,
    watermarkCornerName,
    watermarkVisible,
    viewerEmail,
    viewerAuthenticated,
    historyLinkVisible,
    historyLinkLabel,
    generation: generationView,
    progress,
    askScope,
    initialize,
    submitUnlock,
    startGoogle,
    checkStatus,
    selectFolderVideo,
    refreshFolder,
    stopPlayback,
    reset,
    ensureActive,
    renderWatermark,
    onVisibilityChange,
    onPageHide,
    onPageShow,
    refreshViewer,
    dispose: () => {
      clearTimers();
    },
  };
}
