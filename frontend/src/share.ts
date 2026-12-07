// 由 frontend/src/share.ts 編譯產生 static/share.js；請勿手動編輯 static/share.js。

interface ShareRequestError extends Error {
  status: number;
}
interface ShareRequestPayload {
  password?: string;
  position_ms?: number;
}
interface ShareApiResponse {
  error?: string;
}
interface ShareInfoResponse extends ShareApiResponse {
  password_required?: boolean;
  google_required?: boolean;
  google_authorized?: boolean;
  google_email?: string | null;
}
interface ShareOpenResponse extends ShareApiResponse {
  folder?: ShareFolder;
  view?: ShareView;
}
interface ShareStatusResponse extends ShareApiResponse {
  active?: boolean;
  expires_at?: string | null;
}
interface ShareViewerResponse extends ShareApiResponse {
  email?: string;
  authenticated?: boolean;
}
interface ShareProgressResponse extends ShareApiResponse {
  position_ms?: number | null;
}
interface ShareFolderListResponse extends ShareApiResponse {
  folder: ShareFolder;
}
interface ShareVideoResponse extends ShareApiResponse {
  view: ShareView;
}
interface SharePlaybackStatusResponse extends ShareApiResponse {
  playback?: SharePlayback;
}
interface ShareStoryboardResponse extends ShareApiResponse {
  storyboard?: PlayerStoryboard;
}
interface ShareRequirements {
  password_required: boolean;
  google_required: boolean;
  google_authorized: boolean;
}
interface ShareVideoItem {
  id: string;
  title?: string | null;
  translated_title?: string | null;
  duration_ms?: number | null;
  position_ms?: number | null;
}
interface ShareFolder {
  title?: string | null;
  videos: ShareVideoItem[];
  expires_at?: string | null;
  ai?: ShareAiInfo;
}
interface SharePlayback {
  webm_url?: string;
  mime_type?: string;
  state?: string;
  source_id?: string;
  status_url?: string;
  retry_after?: number | null;
  storyboard?: PlayerStoryboard;
  /** Origin the share media route redirects to for direct (presigned) playback; empty when the server proxies. */
  stream_origin?: string;
  background?: { image_url: string };
}
interface ShareView {
  id: string;
  title: string | null;
  translated_title: string | null;
  duration_ms: number | null;
  position_ms: number | null;
  media_url: string;
  playback: SharePlayback;
  captions: ShareCaptionPayload;
  chapters: ChapterPayload | null;
  ai: ShareAiInfo;
  expires_at: string | null;
}
interface ShareProgressContext {
  scope: number;
  action: string;
  media: string;
}
interface SharePlaybackContext {
  sourceId?: string;
  timer: ReturnType<typeof setTimeout> | null;
  restore: (() => void) | null;
  webm: boolean;
  disabled: boolean;
  /** True while the original is loading cross-origin (presigned direct) with crossOrigin="anonymous" for canvas capture. */
  corsDirect: boolean;
  /** Set once the CORS load fell back to the same-origin proxy path. */
  corsProxyFallback: boolean;
  onError?: (event: Event) => void;
  onCanPlay?: (event: Event) => void;
}
interface ShareSnapshotPaint {
  fontColor: string;
  background: string;
  borderStyle: string;
  outline: number;
  outlineColor: string;
  shadow: number;
  horizontal: number;
  position: "top" | "middle" | "bottom";
  marginLeft: number;
  marginRight: number;
  marginVertical: number;
}
interface ShareSnapshotRow {
  line: string;
  font: string;
  height: number;
  x: number;
  y: number;
  align: CanvasTextAlign;
  paint: ShareSnapshotPaint;
}
interface ShareAskModel {
  model_id?: string;
  provider?: string;
}
interface ShareAskMetadata {
  model?: ShareAskModel;
}
interface ShareAskSource {
  start_ms?: number | null;
  translated_text?: string | null;
  source_text?: string | null;
}
interface ShareAskWebSource {
  url?: string | null;
  title?: string | null;
}
interface ShareAskMemory {
  enabled?: boolean;
  authenticated?: boolean;
  scope?: string;
}
interface ShareAskMessageRecord {
  role?: string;
  content?: string;
  sources?: ShareAskSource[];
  web_sources?: ShareAskWebSource[];
  context?: object;
  metadata?: ShareAskMetadata;
  pending?: boolean;
  local?: boolean;
}
interface ShareAskSavedMessage extends ShareAskMessageRecord {
  role: "user" | "assistant";
  content: string;
}
interface ShareAskTurn {
  role: "user" | "assistant";
  content: string;
  sources?: ShareAskSource[];
  web_sources?: ShareAskWebSource[];
  context?: object;
  metadata?: ShareAskMetadata;
  pending?: boolean;
  local?: boolean;
}
interface ShareAskHistoryItem {
  role: "user" | "assistant";
  content: string;
}
interface ShareAskRequestPayload {
  question?: string;
  request_id?: string;
  history?: ShareAskHistoryItem[];
  snapshot_time_ms?: number;
  frame_data_url?: string;
  google_search?: boolean;
}
interface ShareAskResponse {
  error?: string;
  answer?: string | null;
  notice?: string | null;
  cancelled?: boolean;
  sources?: ShareAskSource[];
  web_sources?: ShareAskWebSource[];
  context?: object;
  metadata?: ShareAskMetadata;
  ai?: ShareAiInfo;
  memory?: ShareAskMemory;
  messages?: ShareAskMessageRecord[];
}
interface ShareAiAnonymous {
  configured?: boolean;
  used?: number | null;
  limit?: number | null;
  remaining?: number | null;
}
interface ShareAiWebSearch {
  available?: boolean;
  label?: string | null;
}
interface ShareAiInfo {
  enabled?: boolean;
  vision_available?: boolean;
  notice?: string | null;
  web_search?: ShareAiWebSearch;
  anonymous?: ShareAiAnonymous;
  memory?: ShareAskMemory;
  messages?: ShareAskMessageRecord[];
}
type ShareCaptionValue = string | number | boolean;
type ShareCaptionSchemaInput = Parameters<CaptionsGlobalApi["styleSchema"]>[0];
type ShareCaptionSchema = ReturnType<CaptionsGlobalApi["styleSchema"]>;
type ShareCaptionLayout = Parameters<CaptionsGlobalApi["playbackMode"]>[1];
type ShareCaptionValues = ReturnType<CaptionsGlobalApi["normaliseValues"]>;
type ShareCaptionEngine = ReturnType<CaptionsGlobalApi["create"]>;
interface ShareCaptionPreferenceScope {
  share_id?: string;
  video_id?: string;
}
interface ShareCaptionSegment {
  id?: string | number | null;
  ordinal?: string | number | null;
  start_ms: number;
  end_ms: number;
  source_text?: string | null;
  translated_text?: string | null;
}
interface ShareCaptionCue {
  id?: string | number | null;
  ordinal?: string | number | null;
  start_ms: number;
  end_ms: number;
  text?: string | null;
  source_text?: string | null;
}
interface ShareCaptionSettings {
  [key: string]: ShareCaptionValue | null | undefined;
  caption_mode?: string;
  caption_format?: string;
  caption_language_override?: string | null;
}
interface ShareCaptionOverrides {
  [key: string]: ShareCaptionValue | undefined;
  caption_mode?: string;
  caption_format?: string;
}
interface ShareCaptionPayload {
  enabled?: boolean;
  id?: string;
  revision?: number;
  preference_scope?: ShareCaptionPreferenceScope;
  schema?: ShareCaptionSchemaInput;
  duration_ms?: number;
  settings?: ShareCaptionSettings;
  segments?: ShareCaptionSegment[];
  translation_cues?: ShareCaptionCue[];
  layout?: ShareCaptionLayout | null;
}
interface ShareCaptionData {
  enabled?: boolean;
  id?: string;
  revision?: number;
  preference_scope?: ShareCaptionPreferenceScope;
  schema: ShareCaptionSchema;
  duration_ms?: number;
  settings?: ShareCaptionSettings;
  segments?: ShareCaptionSegment[];
  translation_cues?: ShareCaptionCue[];
  layout?: ShareCaptionLayout | null;
}
interface ShareCaptionPresentation {
  note: string;
}
interface ShareWebkitVideo {
  webkitEnterFullscreen?: () => void;
  webkitExitFullscreen?: () => void;
  webkitDisplayingFullscreen?: boolean;
  webkitPresentationMode?: string;
}
(() => {
  "use strict";
  const $ = <T extends Element = HTMLElement>(id: string): T => (document.getElementById(id) as Element | null) as T;
  const video = $<HTMLVideoElement & ShareWebkitVideo>("sharedVideo");
  const wrapper = $<HTMLDivElement>("sharePlayerWrap");
  const watchActivity = window.VidoraWatch.create({ player: video });
  const match = /^\/s\/([A-Za-z0-9_-]+)\/?$/.exec(window.location.pathname);
  const base = match ? `/s/${match[1]}/` : "";
  const pending = new Map<AbortController, ReturnType<typeof setTimeout>>();
  let generation = 0;
  let requirements: ShareRequirements | null = null;
  let active = false;
  let busy = false;
  let pollTimer: ReturnType<typeof setInterval> | null = null;
  let expiryTimer: ReturnType<typeof setTimeout> | null = null;
  let expiresAt: number | null = null;
  let polling = false;
  let connectionInterrupted = false;
  let suspended = false;
  let lastCaption = "bilingual";
  let captionEngine: ShareCaptionEngine | null = null;
  let captionData: ShareCaptionData | null = null;
  let captionOverrides: ShareCaptionOverrides = {};
  let captionPreferenceKey = "";
  let captionLastUsedKey = "";
  const captionPreferences = new Map<string, ShareCaptionOverrides>();
  const CAPTION_MODES = ["none", "translated", "bilingual"];
  const CAPTION_PREFIX = "shareCaption_";
  let snapshotRevision = 0;
  let snapshotTimeMs: number | null = null;
  let downloadUrl: string | null = null;
  let downloadTimer: ReturnType<typeof setTimeout> | null = null;
  let folderMode = false;
  let selectedVideo: string | null = null;
  let currentViewId = "";
  let pendingResumeVideo: string | null = null;
  let choosingVideo = false;
  let refreshingFolder = false;
  let sharedVideos: ShareVideoItem[] = [];
  let listExpanded = true;
  let sidebarCollapsed = false;
  let dockOpen = false;
  let dockTab = "ask";
  const listViewport = window.matchMedia?.("(max-width: 860px)");
  let progressReady = false;
  // restoreProgress 掛在 loadedmetadata 上的 once 監聽器；換片/重置時必須拔除，
  // 否則舊的 restore 會永久殘留在 video 上（review 低風險 #13）。
  let progressRestore: (() => Promise<void>) | null = null;
  let progressSaveTimer: ReturnType<typeof setTimeout> | null = null;
  let videoProgress = new Map<string, number>();
  let askFramePlayhead: number | null = null;
  let requestedResumeVideo = new URLSearchParams(window.location.search).get("resume");
  let shareAi: ShareAiInfo | null = null;
  let askHistory: ShareAskTurn[] = [];
  let askMemory = { enabled: false, authenticated: false, scope: "anonymous" };
  let askBusy = false;
  let askSeq = 0;
  let askRequestId = "";
  let askController: AbortController | null = null;
  let askBlocked = "";
  let askPromptIndex = -1;
  let askPromptDraft = "";
  let chaptersEnabled = false;
  let shareStoryboard: PlayerStoryboard | null = null;
  const playerControls = window.VidoraPlayerControls.create({
    player: video, container: wrapper, enabled: () => active, canInteract: checkExpiry,
    onFullscreen: toggleFullscreen,
    canFullscreen: () => true,
    onError: (text) => message("sharePlayerMessage", text),
    storyboards: () => shareStoryboard,
    fetchStoryboard: (url) => request<ShareStoryboardResponse>(new URL(protectedUrl(url)).pathname.slice(base.length)),
  });
  const chapterController = window.VidoraChapters.create({
    root: $("shareChaptersContent"), player: video, readOnly: true,
    onChange: (chapters) => playerControls.setChapters(chapters),
    onSeek: (milliseconds) => {
      if (!chaptersEnabled || !checkExpiry()) return;
      video.currentTime = milliseconds / 1000;
      video.play().catch(() => {});
    },
  });

  function message(id: string, text: string | null) {
    $(id).textContent = text;
    $(id).hidden = !text;
  }
  // The visibilitychange handler near the end of this module refreshes status on return.
  function pollStatus() {
    if (!document.hidden) checkStatus();
  }
  function clearTimers() {
    clearInterval(pollTimer!);
    clearTimeout(expiryTimer!);
    pollTimer = expiryTimer = null;
  }
  function clearSecrets() {
    $<HTMLInputElement>("shareGuestPassword").value = "";
  }
  function clearMedia() {
    pendingResumeVideo = null;
    watchActivity.setSource(null);
    clearSharePlayback();
    clearTimeout(progressSaveTimer!);
    progressSaveTimer = null;
    progressReady = false;
    clearProgressRestore();
    clearCaptions();
    if ([wrapper, video].includes(document.fullscreenElement as HTMLDivElement | HTMLVideoElement) && document.exitFullscreen) document.exitFullscreen().catch(() => {});
    if ([wrapper, video].includes(document.webkitFullscreenElement as HTMLDivElement | HTMLVideoElement) && document.webkitExitFullscreen) document.webkitExitFullscreen();
    if (video.webkitDisplayingFullscreen && video.webkitExitFullscreen) video.webkitExitFullscreen();
    if (document.pictureInPictureElement === video && document.exitPictureInPicture) document.exitPictureInPicture().catch(() => {});
    video.pause();
    Array.from(video.textTracks || []).forEach((track) => { track.mode = "disabled"; });
    video.querySelectorAll("track, source").forEach((track) => { track.removeAttribute("src"); track.remove(); });
    video.removeAttribute("src");
    video.load();
    $("sharePlayback").hidden = true;
    $<HTMLFieldSetElement>("shareViewingFields").disabled = true;
    clearSnapshot();
    clearAsk();
    chaptersEnabled = false;
    chapterController.clear();
    dockOpen = false;
    dockTab = "ask";
    $("shareStudyView").classList.remove("theater-mode");
    $("sharePage").dataset.theater = "false";
    $("shareTheater").setAttribute("aria-pressed", "false");
    toggleShareActions(false, false);
    syncShareTools();
    message("shareOriginalTitle", "");
    message("sharePlayerMessage", "");
  }
  function reset() {
    generation += 1;
    active = busy = polling = connectionInterrupted = false;
    requirements = null;
    folderMode = choosingVideo = refreshingFolder = false;
    selectedVideo = null;
    sharedVideos = [];
    listExpanded = true;
    delete $("sharePage").dataset.view;
    $("shareFolder").hidden = true;
    $("shareFolderTitle").textContent = "影片清單";
    $<HTMLButtonElement>("shareFolderRefresh").disabled = false;
    $("shareFolderRefresh").removeAttribute("aria-busy");
    $("shareSelectionHint").hidden = true;
    $("shareFolderVideos").replaceChildren();
    $("shareListToggleLabel").textContent = "影片清單";
    syncListDisclosure();
    videoProgress.clear();
    currentViewId = "";
    expiresAt = null;
    clearTimers();
    pending.forEach((timeout, controller) => { clearTimeout(timeout); controller.abort(); });
    pending.clear();
    clearMedia();
    clearSecrets();
    $("shareUnlockForm").hidden = true;
    $("shareTitle").textContent = "分享影片";
    document.title = "分享影片 · Vidora";
    return generation;
  }
  function stopPlayback(reason: string) {
    reset();
    message("shareStatus", "觀看已停止。");
    message("shareError", reason || "此分享目前無法觀看，請聯絡影片擁有者。");
    $("shareRetry").hidden = false;
  }
  async function request<T extends ShareApiResponse = ShareApiResponse>(action: string, payload?: ShareRequestPayload): Promise<T> {
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 10000);
    pending.set(controller, timeout);
    try {
      const response = await fetch(base + action, {
        method: payload === undefined ? "GET" : "POST",
        credentials: "same-origin", cache: "no-store", redirect: "error", signal: controller.signal,
        headers: { Accept: "application/json", ...(payload === undefined ? {} : { "Content-Type": "application/json" }) },
        ...(payload === undefined ? {} : { body: JSON.stringify(payload) }),
      });
      const result: T = await response.json().catch(() => ({}));
      if (!response.ok) {
        const error = new Error(result?.error || "此分享目前無法觀看，請聯絡影片擁有者。") as ShareRequestError;
        error.status = response.status;
        throw error;
      }
      return result;
    } catch (error: unknown) {
      if ((error as ShareRequestError).status) throw error;
      throw new Error("目前無法連線或回應逾時，請稍後重試。");
    } finally {
      clearTimeout(timeout);
      pending.delete(controller);
    }
  }
  async function requestDelete(action: string) {
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 10000);
    pending.set(controller, timeout);
    try {
      const response = await fetch(base + action, {
        method: "DELETE", credentials: "same-origin", cache: "no-store", redirect: "error",
        signal: controller.signal, headers: { Accept: "application/json" },
      });
      const result: ShareApiResponse = await response.json().catch(() => ({}));
      if (!response.ok) {
        const error = new Error(result?.error || "無法清除對話，請稍後重試。") as ShareRequestError;
        error.status = response.status;
        throw error;
      }
      return result;
    } catch (error: unknown) {
      if ((error as ShareRequestError).status) throw error;
      throw new Error("目前無法連線或回應逾時，請稍後重試。");
    } finally {
      clearTimeout(timeout);
      pending.delete(controller);
    }
  }
  async function sessionInfo() {
    try {
      return await request<ShareViewerResponse>("viewer");
    } catch { return null; }
  }
  async function showViewerAccount() {
    const link = $("shareHistoryLink");
    const session = await sessionInfo();
    const email = typeof session?.email === "string" ? session.email : "";
    link.hidden = !session?.authenticated || !email;
    if (link.hidden) return;
    link.textContent = `${email}：個人觀看紀錄`;
    link.title = "已登入 Vidora";
  }
  function progressAction() {
    return folderMode && selectedVideo ? `videos/${selectedVideo}/progress` : "progress";
  }
  function progressVideoId() {
    return folderMode && selectedVideo ? String(selectedVideo) : currentViewId;
  }
  // "看完" reuses the resume rule: a position inside the final 1.5 seconds is
  // the end of the video, not a place playback will be restored to.
  function playbackCompleted(positionMs: number, durationMs: number) {
    return Number.isSafeInteger(positionMs) && positionMs > 0 && Number.isSafeInteger(durationMs) &&
      durationMs > 0 && positionMs >= durationMs - 1500;
  }
  function noteProgress(positionMs: number) {
    const id = progressVideoId();
    if (!id || !Number.isSafeInteger(positionMs)) return;
    videoProgress.set(id, positionMs);
    syncListProgress();
  }
  function progressContextCurrent(scope: number, action: string, media: string) {
    return scope === generation && active && action === progressAction() && media === video.src;
  }
  function clearProgressRestore(): void {
    if (progressRestore) {
      video.removeEventListener("loadedmetadata", progressRestore);
      progressRestore = null;
    }
  }
  async function restoreProgress(scope: number) {
    progressReady = false;
    const action = progressAction();
    const media = video.src;
    try {
      const result = await request<ShareProgressResponse>(action);
      if (!progressContextCurrent(scope, action, media)) return;
      const position = result.position_ms!;
      if (Number.isSafeInteger(position) && position > 0) noteProgress(position);
      const restore = async () => {
        if (progressRestore === restore) progressRestore = null;
        if (!progressContextCurrent(scope, action, media)) return;
        const updateRestored = await window.VidoraUpdates?.restorePlayer?.(video);
        if (!progressContextCurrent(scope, action, media)) return;
        if (!updateRestored && Number.isSafeInteger(position) && position > 0 && Number.isFinite(video.duration) &&
            video.duration > 0 && position < Math.max(0, video.duration * 1000 - 1500)) {
          video.currentTime = Math.min(position / 1000, Math.max(0, video.duration - 0.25));
        }
        progressReady = true;
      };
      if (video.readyState >= 1) await restore();
      else {
        if (progressRestore) video.removeEventListener("loadedmetadata", progressRestore);
        progressRestore = restore;
        video.addEventListener("loadedmetadata", restore, { once: true });
      }
    } catch (_) {
      if (progressContextCurrent(scope, action, media)) progressReady = true;
    }
  }
  function saveProgress(keepalive: boolean = false, context: ShareProgressContext | null = null) {
    if (context && !progressContextCurrent(context.scope, context.action, context.media)) return;
    if (!progressReady || !active || video.seeking || video.readyState < 1 || !Number.isFinite(video.currentTime)) return;
    const payload = { position_ms: Math.max(0, Math.floor(video.currentTime * 1000)) };
    noteProgress(payload.position_ms);
    const action = context?.action || progressAction();
    if (keepalive) {
      fetch(base + action, {
        method: "POST", credentials: "same-origin", cache: "no-store", keepalive: true,
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      }).catch(() => {});
      return;
    }
    request(action, payload).catch(() => {});
  }
  function queueProgress(immediate = false) {
    if (!progressReady || !active || video.seeking) return;
    const context: ShareProgressContext = { scope: generation, action: progressAction(), media: video.src };
    if (immediate) {
      clearTimeout(progressSaveTimer!);
      progressSaveTimer = null;
      saveProgress(false, context);
      return;
    }
    if (progressSaveTimer !== null) return;
    let timer: ReturnType<typeof setTimeout>;
    timer = setTimeout(() => {
      if (progressSaveTimer !== timer) return;
      progressSaveTimer = null;
      saveProgress(false, context);
    }, 4000);
    progressSaveTimer = timer;
  }
  function setBusy(value: boolean) {
    busy = value;
    $<HTMLFieldSetElement>("shareUnlockFields").disabled = value;
    $<HTMLButtonElement>("shareGoogleLogin").disabled = value;
    $<HTMLButtonElement>("shareUnlockButton").disabled = value || Boolean(requirements?.google_required && !requirements.google_authorized);
    $("shareUnlockButton").textContent = value ? "驗證中…" : "驗證並觀看";
  }
  function credentials() {
    const result: ShareRequestPayload = {};
    if (requirements?.password_required) {
      const password = $<HTMLInputElement>("shareGuestPassword").value;
      if (!password) throw new Error("請輸入觀看密碼。");
      result.password = password;
    }
    if (requirements?.google_required && !requirements.google_authorized) throw new Error("請先使用獲准的 Google 帳號驗證。");
    return result;
  }
  function startGoogle() {
    if (!requirements?.google_required || busy || active) return;
    clearSecrets();
    setBusy(true);
    window.location.assign(base + "login");
  }
  function protectedUrl(value: string | null | undefined) {
    if (typeof value !== "string" || !value) throw new Error("分享媒體網址無效。");
    const url = new URL(value, window.location.origin);
    if (url.origin !== window.location.origin || !url.pathname.startsWith(base) || url.search || url.hash) throw new Error("分享媒體網址無效。");
    return url.href;
  }
  function checkExpiry() {
    if (!active) return false;
    if (expiresAt !== null && Date.now() >= expiresAt) {
      stopPlayback("觀看期限已到，請聯絡影片擁有者。");
      return false;
    }
    return true;
  }
  const dockTools = [
    ["ask", "shareDockTabAsk", "shareAskToggleButton", "shareAsk"],
    ["chapters", "shareDockTabChapters", "shareChaptersButton", "shareChapters"],
    ["style", "shareDockTabStyle", "shareCaptionSettingsButton", "shareCaptionSettings"],
  ];
  function syncShareTools() {
    const viewing = active && !$("sharePlayback").hidden;
    const available: Record<string, boolean> = { ask: viewing && shareAi?.enabled === true && (!folderMode || Boolean(selectedVideo)),
      chapters: viewing && chaptersEnabled, style: viewing && Boolean(captionEngine) };
    $("sharePage").dataset.playing = String(viewing);
    $("shareWorkspaceToolbar").hidden = !viewing;
    if (!available[dockTab]) {
      dockOpen = false;
      dockTab = dockTools.find(([name]) => available[name])?.[0] || "ask";
    }
    const dock = $("shareDock");
    const lostFocus = (!viewing && ($("sharePlayback").contains(document.activeElement)
      || $("shareWorkspaceToolbar").contains(document.activeElement)))
      || (dock.contains(document.activeElement) && (!dockOpen || dockTools.some(([name, , , panel]) => name !== dockTab && $(panel).contains(document.activeElement))));
    dock.hidden = !dockOpen;
    $("shareStudyView").classList.toggle("assistant-collapsed", !dockOpen);
    document.body.classList.toggle("ask-ai-open", dockOpen);
    for (const [name, tab, button, panel] of dockTools) {
      const selected = dockTab === name;
      $(button).hidden = $(tab).hidden = !available[name];
      $(panel).hidden = !available[name] || !selected;
      $(tab).setAttribute("aria-selected", String(selected));
      $(tab).tabIndex = selected ? 0 : -1;
      $(button).setAttribute("aria-expanded", String(dockOpen && selected));
    }
    if (lostFocus) {
      const target = viewing ? $("shareMoreActionsButton") : $("shareTitle");
      target.tabIndex = viewing ? 0 : -1;
      target.focus({ preventScroll: true });
    }
  }
  function setShareDock(open: boolean, tab = dockTab, focus = true) {
    const tool = dockTools.find(([name]) => name === tab);
    if (!tool || (open && (!checkExpiry() || $("sharePlayback").hidden
      || (tab === "ask" ? !shareAi?.enabled : tab === "chapters" ? !chaptersEnabled : !captionEngine)))) return;
    dockTab = tab;
    dockOpen = open;
    if (open) {
      $("shareStudyView").classList.remove("theater-mode");
      $("sharePage").dataset.theater = "false";
      $("shareTheater").setAttribute("aria-pressed", "false");
      toggleShareActions(false, false);
      if (listViewport?.matches) setListExpanded(false);
    }
    syncShareTools();
    if (focus) $(open ? (tab === "ask" ? "shareAskQuestion" : tool[1]) : tool[2]).focus({ preventScroll: true });
  }
  function toggleShareActions(open: boolean, focus = true) {
    const menu = $("shareActionsMenu");
    open = Boolean(open) && !$("sharePlayback").hidden;
    const restoreFocus = !open && menu.contains(document.activeElement);
    menu.hidden = !open;
    $("shareMoreActionsButton").setAttribute("aria-expanded", String(open));
    if (focus && open) $("sharePlayPause").focus({ preventScroll: true });
    else if (restoreFocus && (focus || $("sharePlayback").hidden)) {
      $($("sharePlayback").hidden ? "shareTitle" : "shareMoreActionsButton").focus({ preventScroll: true });
    }
  }
  function syncPlaybackControls() {
    playerControls.sync();
    $<HTMLFieldSetElement>("shareViewingFields").disabled = !active || $("sharePlayback").hidden as boolean;
    $("sharePlayPause").textContent = video.paused ? "播放" : "暫停";
    $<HTMLSelectElement>("shareSpeed").value = String(video.playbackRate);
    $("shareMute").textContent = video.muted ? "取消靜音" : "靜音";
    $("shareMute").setAttribute("aria-pressed", String(video.muted));
    $<HTMLInputElement>("shareVolume").value = String(Math.round((video.muted ? 0 : video.volume) * 100));
    $<HTMLButtonElement>("shareSnapshot").disabled = !active || video.seeking || video.readyState < 2 || !video.videoWidth || !video.videoHeight;
    $<HTMLButtonElement>("shareAskCapture").disabled = $<HTMLButtonElement>("shareSnapshot").disabled || !shareAi?.enabled || !shareAi.vision_available;
    const fullscreenPossible = Boolean(wrapper.requestFullscreen || wrapper.webkitRequestFullscreen || video.webkitEnterFullscreen);
    const full = document.fullscreenElement === wrapper || document.webkitFullscreenElement === wrapper;
    $("shareFullscreen").textContent = full ? "離開全螢幕" : "全螢幕";
    $("shareFullscreen").title = fullscreenPossible ? "全螢幕（F）" : "此瀏覽器不支援全螢幕播放。";
  }
  function normaliseCaptionOverrides(value: ShareCaptionOverrides | null | undefined) {
    if (!value || typeof value !== "object" || Array.isArray(value)) return {};
    const normalised = (globalThis as typeof globalThis & { VidoraCaptions: CaptionsGlobalApi }).VidoraCaptions.normaliseValues(value, captionData?.schema);
    const result: ShareCaptionOverrides = {};
    for (const field of captionData?.schema.fields || []) {
      if (Object.hasOwn(value, field.key)) result[field.key] = normalised[field.key] as ShareCaptionValue;
    }
    if (CAPTION_MODES.includes(value.caption_mode as string)) result.caption_mode = value.caption_mode;
    else if (value.caption_mode === "original") result.caption_mode = "bilingual";
    else if (value.caption_mode === "auto") result.caption_mode = (globalThis as typeof globalThis & { VidoraCaptions: CaptionsGlobalApi }).VidoraCaptions.playbackMode({}, captionData?.layout);
    if (["vtt", "ass"].includes(value.caption_format as string)) result.caption_format = value.caption_format;
    return result;
  }
  function readStoredOverrides(key: string): ShareCaptionOverrides | null {
    if (!key) return null;
    if (captionPreferences.has(key)) return normaliseCaptionOverrides(captionPreferences.get(key)!);
    try {
      const raw = window.localStorage.getItem(key);
      return raw && raw.length <= 16384 ? normaliseCaptionOverrides(JSON.parse(raw) as ShareCaptionOverrides) : null;
    } catch (_) { return null; }
  }
  function readCaptionPreferences() {
    // A video's own adjustments win; a video that never had any opens with the
    // last values this guest used, so a new video does not start from scratch.
    return readStoredOverrides(captionPreferenceKey) ?? readStoredOverrides(captionLastUsedKey) ?? {};
  }
  function saveCaptionPreferences(clear = false) {
    if (!captionPreferenceKey) return;
    const write = (key: string) => {
      captionPreferences.set(key, { ...captionOverrides });
      try {
        if (clear) window.localStorage.removeItem(key);
        else window.localStorage.setItem(key, JSON.stringify(captionOverrides));
      } catch (_) { /* Caption adjustments still work in memory when storage is blocked. */ }
    };
    write(captionPreferenceKey);
    write(captionLastUsedKey);
  }
  function captionSettings() {
    const defaults: ShareCaptionSettings = captionData?.settings || {};
    const values = { ...defaults, ...captionOverrides };
    const mode = captionOverrides.caption_mode || (globalThis as typeof globalThis & { VidoraCaptions: CaptionsGlobalApi }).VidoraCaptions.playbackMode(defaults, captionData?.layout);
    return { ...(globalThis as typeof globalThis & { VidoraCaptions: CaptionsGlobalApi }).VidoraCaptions.normaliseValues(values, captionData?.schema),
      caption_format: values.caption_format === "ass" ? "ass" : "vtt",
      caption_mode: mode, caption_language_override: mode === "none" ? null : mode };
  }
  function applyCaptionSettings() {
    if (!captionEngine) return;
    const settings = captionSettings();
    $<HTMLSelectElement>("shareCaptions").value = settings.caption_mode;
    $<HTMLSelectElement>("shareCaptionFormat").value = settings.caption_format;
    $("shareCaptionFormatButton").textContent = settings.caption_format.toUpperCase();
    document.querySelectorAll<HTMLButtonElement>("[data-share-caption-mode]").forEach((button) => {
      button.setAttribute("aria-pressed", String(button.dataset.shareCaptionMode === settings.caption_mode));
    });
    if (settings.caption_mode !== "none") lastCaption = settings.caption_mode;
    captionEngine.apply();
  }
  function updateCaptionOverrides(values: ShareCaptionOverrides) {
    if (!captionEngine || !checkExpiry()) return;
    captionOverrides = normaliseCaptionOverrides({ ...captionOverrides, ...values });
    saveCaptionPreferences();
    applyCaptionSettings();
  }
  function clearCaptions() {
    captionEngine?.setData(null);
    captionEngine?.clear();
    captionEngine?.destroy();
    captionEngine = captionData = null;
    captionOverrides = {};
    captionPreferenceKey = "";
    captionLastUsedKey = "";
    lastCaption = "bilingual";
    $<HTMLSelectElement>("shareCaptions").value = "none";
    $<HTMLSelectElement>("shareCaptionFormat").value = "vtt";
    ["shareCaptions", "shareCaptionFormat", "shareCaptionFields", "shareResetSettings"].forEach((id) => { $<HTMLFieldSetElement | HTMLButtonElement | HTMLSelectElement>(id).disabled = true; });
    ["shareCaptionBar", "shareCaptionModeLabel", "shareCaptionFormatLabel", "shareCaptionFields", "shareCaptionOverlay"].forEach((id) => { $(id).hidden = true; });
    $("shareCaptionStylePanel").replaceChildren();
    message("shareCaptionNote", "");
  }
  function configureCaptions(payload: ShareCaptionPayload | null | undefined) {
    if (payload?.enabled !== true) return;
    captionData = { ...payload, schema: (globalThis as typeof globalThis & { VidoraCaptions: CaptionsGlobalApi }).VidoraCaptions.styleSchema(payload.schema) };
    const scope = payload.preference_scope;
    if (/^[A-Za-z0-9-]{1,80}$/.test(scope?.share_id || "") && /^[A-Za-z0-9-]{1,80}$/.test(scope?.video_id || "") && scope!.video_id === payload.id) {
      captionPreferenceKey = `vidora:share-captions:v1:${scope!.share_id}:${scope!.video_id}`;
      captionLastUsedKey = `vidora:share-caption-last:v1:${scope!.share_id}`;
    }
    captionOverrides = readCaptionPreferences();
    const track = document.createElement("track");
    track.kind = "subtitles";
    track.label = "目前字幕";
    track.srclang = "und";
    video.append(track);
    captionEngine = (globalThis as typeof globalThis & { VidoraCaptions: CaptionsGlobalApi }).VidoraCaptions.create({
      player: video, container: wrapper, overlay: $<HTMLDivElement>("shareCaptionOverlay"),
      source: $<HTMLSpanElement>("shareCaptionSource"), translation: $<HTMLSpanElement>("shareCaptionTranslation"),
      track, panel: $<HTMLDivElement>("shareCaptionStylePanel"), controlPrefix: CAPTION_PREFIX,
      schema: () => captionData?.schema,
      data: () => captionData ? { ...captionData, settings: captionSettings() } : null,
      onStyleInput: (values: ShareCaptionValues, event: Event) => {
        const key = (event.target as HTMLElement).id.slice(CAPTION_PREFIX.length);
        updateCaptionOverrides({ [key]: values[key] as ShareCaptionValue } as ShareCaptionOverrides);
      },
      onPresentationChange: ({ note }: ShareCaptionPresentation) => message("shareCaptionNote", note),
    });
    ["shareCaptions", "shareCaptionFormat", "shareCaptionFields", "shareResetSettings"].forEach((id) => { $<HTMLFieldSetElement | HTMLButtonElement | HTMLSelectElement>(id).disabled = false; });
    ["shareCaptionBar", "shareCaptionModeLabel", "shareCaptionFormatLabel", "shareCaptionFields"].forEach((id) => { $(id).hidden = false; });
    captionEngine.renderControls();
    applyCaptionSettings();
  }
  function chooseCaptions() {
    updateCaptionOverrides({ caption_mode: $<HTMLSelectElement>("shareCaptions").value });
  }
  function resetCaptionSettings() {
    if (!captionEngine) return;
    captionOverrides = {};
    saveCaptionPreferences(true);
    applyCaptionSettings();
    message("sharePlayerMessage", "已清除我的字幕調整與記住的設定值，恢復目前分享者的預設；播放設定未變更。");
  }
  function seekBy(seconds: number) {
    if (Number.isFinite(video.duration)) video.currentTime = Math.min(video.duration, Math.max(0, video.currentTime + seconds));
  }
  function togglePlayback() {
    if (video.paused) return video.play();
    video.pause();
  }
  function toggleTheater() {
    const enabled = $("sharePage").dataset.theater !== "true";
    $("sharePage").dataset.theater = String(enabled);
    $("shareTheater").setAttribute("aria-pressed", String(enabled));
    $("shareStudyView").classList.toggle("theater-mode", enabled);
    if (enabled) setShareDock(false, dockTab, false);
    toggleShareActions(false);
  }
  async function toggleFullscreen() {
    if (!checkExpiry()) return;
    try {
      if (document.fullscreenElement === wrapper) await document.exitFullscreen();
      else if (document.webkitFullscreenElement === wrapper && document.webkitExitFullscreen) document.webkitExitFullscreen();
      else if (wrapper.requestFullscreen) await wrapper.requestFullscreen();
      else if (wrapper.webkitRequestFullscreen) wrapper.webkitRequestFullscreen();
      else if (video.webkitEnterFullscreen) video.webkitEnterFullscreen();
      else message("sharePlayerMessage", "此瀏覽器不支援全螢幕播放，請使用劇院模式。");
    } catch (_) { message("sharePlayerMessage", "無法開啟全螢幕，請繼續使用頁內播放器。"); }
  }
  function clearSnapshot() {
    snapshotRevision += 1;
    snapshotTimeMs = null;
    clearTimeout(downloadTimer!);
    downloadTimer = null;
    if (downloadUrl) URL.revokeObjectURL(downloadUrl);
    downloadUrl = null;
    const canvas = $<HTMLCanvasElement>("shareSnapshotCanvas");
    canvas.width = canvas.height = 0;
    $("shareSnapshotPreview").hidden = true;
    $("shareSnapshotTime").textContent = "";
    updateAskTime();
  }
  function wrappedLines(context: CanvasRenderingContext2D, text: string | null, width: number) {
    return String(text).split("\n").flatMap((paragraph) => {
      const lines: string[] = [];
      let line = "";
      for (const character of paragraph) {
        if (line && context.measureText(line + character).width > width) { lines.push(line); line = ""; }
        line += character;
      }
      lines.push(line);
      return lines;
    });
  }
  function drawSnapshotCaptions(context: CanvasRenderingContext2D, canvas: HTMLCanvasElement) {
    if (!captionEngine || !captionData?.enabled) return;
    captionEngine.render();
    const selected = captionEngine.snapshot();
    if (selected.mode === "none") return;
    const overlayVisible = !$("shareCaptionOverlay").hidden;
    const renderedLines = (element: HTMLElement): string[] => element.hidden ? [] : element.classList.contains("approved-layout-lines")
      ? Array.from(element.children, (line) => line.textContent!) : element.textContent!.split("\n");
    // ASS captures the engine's actual current page, including approved whitespace.
    // Native tracks use the same selection as the common WebVTT generator.
    const groups = overlayVisible ? [
      { lines: renderedLines($<HTMLSpanElement>("shareCaptionTranslation")), secondary: false },
      { lines: renderedLines($<HTMLSpanElement>("shareCaptionSource")), secondary: selected.mode !== "translated" },
    ] : [
      { lines: selected.translatedLines, secondary: false },
      { lines: selected.sourceLines, secondary: true },
    ];
    const scale = canvas.width / video.videoWidth;
    const blocks: { rows: ShareSnapshotRow[]; paint: ShareSnapshotPaint; height: number; secondary: boolean }[] = [];
    for (const group of groups) {
      const style = captionEngine.style(undefined, group.secondary);
      const values = style.values;
      const size = style.fontSize * 1.9 * scale;
      const font = `${values.italic ? "italic " : ""}${values.bold ? "bold " : ""}${size}px ${values.font_family}`;
      const paint: ShareSnapshotPaint = {
        fontColor: style.fontColor, background: style.background, borderStyle: style.borderStyle,
        outline: style.outline, outlineColor: typeof values.outline_color === "string" ? values.outline_color : "#000000",
        shadow: style.shadow, horizontal: style.horizontal, position: style.position,
        marginLeft: style.marginLeft, marginRight: style.marginRight, marginVertical: style.marginVertical,
      };
      context.font = font;
      const groupRows: ShareSnapshotRow[] = [];
      for (const text of group.lines || []) {
        const plain = !overlayVisible && style.format === "ass" && values.inline_font_scale
          ? text.replace(/\{\\fs\d+(?:\.\d+)?\}/g, "") : text;
        const lines = overlayVisible ? [plain] : wrappedLines(context, plain, canvas.width * 0.9);
        lines.forEach((line) => { if (line) groupRows.push({ line, font, height: size * 1.45, x: 0, y: 0, align: "center", paint }); });
      }
      if (!groupRows.length) continue;
      const align = (["left", "center", "right"][paint.horizontal] || "center") as CanvasTextAlign;
      const x = align === "left" ? paint.marginLeft * scale : align === "right" ? canvas.width - paint.marginRight * scale : canvas.width / 2;
      groupRows.forEach((row) => { row.x = x; row.align = align; });
      blocks.push({ rows: groupRows, paint, height: groupRows.reduce((sum, row) => sum + row.height, 0), secondary: group.secondary });
    }
    if (!blocks.length) return;
    const stacks = new Map<string, typeof blocks>();
    blocks.forEach((block) => stacks.set(block.paint.position, [...(stacks.get(block.paint.position) || []), block]));
    const rows: ShareSnapshotRow[] = [];
    const place = (block: typeof blocks[number], y: number) => {
      block.rows.forEach((row) => { row.y = y; y += row.height; rows.push(row); });
    };
    stacks.forEach((stack) => {
      const primary = stack.find((block) => !block.secondary);
      const secondary = stack.find((block) => block.secondary);
      if (selected.mode === "bilingual" && primary && secondary) {
        const gap = Math.min(4 * scale, canvas.height * 0.02);
        const totalHeight = primary.height + gap + secondary.height;
        let primaryY: number;
        let secondaryY: number;
        if (primary.paint.position === "top") {
          primaryY = Math.max(0, Math.min(primary.paint.marginVertical * scale, canvas.height - totalHeight));
          secondaryY = Math.max(secondary.paint.marginVertical * scale, primaryY + primary.height + gap);
        } else if (primary.paint.position === "middle") {
          primaryY = (canvas.height - totalHeight) / 2;
          secondaryY = primaryY + primary.height + gap;
        } else {
          primaryY = Math.min(canvas.height - secondary.paint.marginVertical * scale - totalHeight,
            canvas.height - primary.paint.marginVertical * scale - primary.height);
          primaryY = Math.max(0, Math.min(primaryY, canvas.height - totalHeight));
          secondaryY = primaryY + primary.height + gap;
        }
        place(primary, primaryY);
        place(secondary, secondaryY);
        return;
      }
      const height = stack.reduce((sum, block) => sum + block.height, 0);
      const paint = stack[0].paint;
      const margin = paint.marginVertical * scale;
      let y = paint.position === "top" ? margin : paint.position === "middle" ? (canvas.height - height) / 2 : canvas.height - height - margin;
      y = Math.max(0, Math.min(y, canvas.height - height));
      stack.forEach((block) => { place(block, y); y += block.height; });
    });
    context.save();
    context.textBaseline = "top";
    rows.forEach(({ line, font, height: lineHeight, x, y, align, paint }) => {
      context.font = font;
      context.textAlign = align;
      context.fillStyle = paint.background;
      context.strokeStyle = paint.outlineColor;
      context.lineWidth = paint.outline * scale;
      context.shadowColor = paint.outlineColor;
      context.shadowBlur = paint.shadow * scale;
      const width = context.measureText(line).width;
      if (paint.borderStyle === "box") {
        context.fillRect(x - (align === "center" ? width / 2 : align === "right" ? width : 0) - 5, y, width + 10, lineHeight);
      }
      context.fillStyle = paint.fontColor;
      if (paint.borderStyle === "outline" && paint.outline > 0) context.strokeText(line, x, y);
      context.fillText(line, x, y);
    });
    context.restore();
  }
  function drawSnapshot(canvas: HTMLCanvasElement, maxWidth = 1920) {
    if (video.seeking || video.readyState < 2 || !video.videoWidth || !video.videoHeight) {
      throw new Error("影片畫面尚未載入");
    }
    canvas.width = Math.min(maxWidth, video.videoWidth);
    canvas.height = Math.round(canvas.width * video.videoHeight / video.videoWidth);
    const context = canvas.getContext("2d");
    if (!context) throw new Error("Canvas unavailable");
    const timeMs = Math.max(0, Math.round((Number(video.currentTime) || 0) * 1000));
    context.drawImage(video, 0, 0, canvas.width, canvas.height);
    drawSnapshotCaptions(context, canvas);
    return timeMs;
  }
  function captureSnapshot() {
    if (!checkExpiry() || video.seeking || video.readyState < 2 || !video.videoWidth || !video.videoHeight) return false;
    clearSnapshot();
    try {
      snapshotTimeMs = drawSnapshot($<HTMLCanvasElement>("shareSnapshotCanvas"));
      $("shareSnapshotTime").textContent = `影片截圖 · ${askTime(snapshotTimeMs)}（保留目前字幕）`;
      $("shareSnapshotPreview").hidden = false;
      updateAskTime();
      syncAskFramePreview(true);
      message("sharePlayerMessage", document.fullscreenElement === wrapper ? "已擷取截圖，離開全螢幕後可預覽與儲存。" : "已擷取截圖，可於播放器下方預覽與儲存 PNG。");
      return true;
    } catch (_) { clearSnapshot(); syncAskFramePreview(true); message("sharePlayerMessage", "此瀏覽器目前無法截圖，請確認影片已載入後重試。"); return false; }
  }
  // The Ask AI capture pins the frame for the next question but never opens the
  // screenshot figure below the player: the frame stays with the question form.
  function pinAskFrame() {
    if (!checkExpiry() || video.seeking || video.readyState < 2 || !video.videoWidth || !video.videoHeight) return false;
    clearSnapshot();
    try {
      snapshotTimeMs = drawSnapshot($<HTMLCanvasElement>("shareSnapshotCanvas"));
      updateAskTime();
      syncAskFramePreview(true);
      return true;
    } catch (_) { clearSnapshot(); syncAskFramePreview(true); return false; }
  }
  function drawAskFrameCopy(source: HTMLCanvasElement, canvas: HTMLCanvasElement) {
    const scale = Math.min(1, 320 / source.width);
    canvas.width = Math.max(1, Math.round(source.width * scale));
    canvas.height = Math.max(1, Math.round(source.height * scale));
    const context = canvas.getContext("2d");
    if (!context) throw new Error("Canvas unavailable");
    context.drawImage(source, 0, 0, canvas.width, canvas.height);
  }
  function syncAskFramePreview(force = false) {
    const attachment = $("shareAskFrameAttachment");
    const include = $<HTMLInputElement>("shareAskIncludeFrame");
    const canvas = $<HTMLCanvasElement>("shareAskFramePreview");
    const source = $<HTMLCanvasElement>("shareSnapshotCanvas");
    const pinned = snapshotTimeMs !== null && source.width > 0 && source.height > 0;
    const wanted = Boolean(active && shareAi?.enabled && shareAi.vision_available && !include.disabled && include.checked);
    if (!wanted) {
      attachment.hidden = true;
      askFramePlayhead = null;
      return;
    }
    const playhead = Math.round((Number(video.currentTime) || 0) * 1000);
    if (!force) {
      if (pinned) return;
      if (Math.abs(playhead - (askFramePlayhead ?? -1000000)) < 250) return;
    }
    try {
      if (pinned) drawAskFrameCopy(source, canvas);
      else drawSnapshot(canvas, 320);
      attachment.hidden = false;
    } catch (_) {
      if (!pinned) attachment.hidden = true;
    }
    askFramePlayhead = playhead;
  }
  function saveSnapshot() {
    if (!checkExpiry() || $("shareSnapshotPreview").hidden) return;
    const scope = generation;
    const snapshot = snapshotRevision;
    try {
      $<HTMLCanvasElement>("shareSnapshotCanvas").toBlob((blob) => {
        if (!blob || scope !== generation || snapshot !== snapshotRevision || !checkExpiry()) return;
        clearTimeout(downloadTimer!);
        if (downloadUrl) URL.revokeObjectURL(downloadUrl);
        downloadUrl = URL.createObjectURL(blob);
        const link = document.createElement("a");
        link.href = downloadUrl;
        link.download = "vidora-screenshot.png";
        document.body.append(link);
        link.click();
        link.remove();
        downloadTimer = setTimeout(() => { URL.revokeObjectURL(downloadUrl!); downloadUrl = null; downloadTimer = null; }, 10000);
      }, "image/png");
    } catch (_) { message("sharePlayerMessage", "無法儲存截圖，請重新擷取後再試。"); }
  }
  function viewingAction<E extends Event>(action: (event: E) => unknown) {
    return async (event: E) => {
      if (!checkExpiry()) return;
      const scope = generation;
      try { await action(event); } catch (_) {
        if (scope === generation) message("sharePlayerMessage", "此操作暫時無法使用，請確認影片已載入後再試。");
      }
      if (scope === generation) syncPlaybackControls();
    };
  }
  function scheduleExpiry() {
    clearTimeout(expiryTimer!);
    expiryTimer = null;
    if (!checkExpiry() || expiresAt === null) return;
    expiryTimer = setTimeout(scheduleExpiry, Math.min(expiresAt - Date.now(), 2147483647));
  }
  function setExpiry(value: string | null | undefined) {
    expiresAt = value == null ? null : new Date(value).getTime();
    if (expiresAt !== null && !Number.isFinite(expiresAt)) throw new Error("觀看期限無效，請重新確認分享。");
    scheduleExpiry();
    return active;
  }
  function retainDuringReconnect(error: unknown) {
    const status = Number((error as ShareRequestError)?.status || 0);
    const transient = window.VidoraUpdates?.isTransientError?.(error)
      ?? (status >= 500 || status === 408 || status === 429 || !status);
    if (!transient) return false;
    connectionInterrupted = true;
    window.VidoraUpdates?.noteUnavailable?.();
    message("shareStatus", "服務暫時無法連線，正在等待重新連線；目前畫面、影片與播放位置會保留。");
    return true;
  }
  async function checkStatus() {
    if (!checkExpiry() || polling) return;
    const scope = generation;
    let received = false;
    polling = true;
    try {
      const result = await request<ShareStatusResponse>(folderMode && selectedVideo ? `videos/${selectedVideo}/status` : "status");
      received = true;
      if (scope !== generation || !active) return;
      if (result.active !== true || !Object.hasOwn(result, "expires_at")
        || (result.expires_at !== null && typeof result.expires_at !== "string")) {
        throw new Error("此分享的觀看授權已失效。");
      }
      setExpiry(result.expires_at);
      if (active && connectionInterrupted) {
        connectionInterrupted = false;
        message("shareStatus", "服務已重新連線，目前畫面與播放位置已保留。");
      }
    } catch (error: unknown) {
      if (scope !== generation || !active) return;
      if (!received && retainDuringReconnect(error)) return;
      stopPlayback((error as Error).message);
    } finally {
      if (scope === generation) polling = false;
    }
  }
  function syncListDisclosure() {
    const available = !$("shareFolder").hidden;
    const narrow = listViewport?.matches === true;
    const expanded = available && (narrow ? listExpanded : !sidebarCollapsed);
    const content = $("shareListContent");
    $("shareListToggle").hidden = !available || !narrow;
    if (!expanded && $("shareFolder").contains(document.activeElement)) {
      $(available ? narrow ? "shareListToggle" : "shareSidebarToggle" : "shareTitle").focus({ preventScroll: true });
    }
    document.body.classList.toggle("library-open", available && narrow && expanded);
    document.body.classList.toggle("sidebar-collapsed", available && !narrow && !expanded);
    $("shareFolder").inert = narrow && !expanded;
    $("shareListToggle").setAttribute("aria-expanded", String(expanded));
    $("shareSidebarToggle").setAttribute("aria-expanded", String(expanded));
    $("shareSidebarToggle").setAttribute("aria-label", expanded ? "收合影片清單" : "展開影片清單");
    content.hidden = !expanded;
  }
  function setListExpanded(expanded: boolean) {
    listExpanded = expanded;
    syncListDisclosure();
  }
  function listTitle(item: ShareVideoItem) {
    return String(item.translated_title || item.title || "分享影片");
  }
  function listDuration(milliseconds: number | null | undefined) {
    if (!Number.isFinite(milliseconds) || milliseconds! <= 0) return "時長未提供";
    const seconds = Math.floor(milliseconds! / 1000);
    const minutes = Math.floor(seconds / 60);
    return minutes >= 60 ? `${Math.floor(minutes / 60)}:${String(minutes % 60).padStart(2, "0")}:${String(seconds % 60).padStart(2, "0")}`
      : `${minutes}:${String(seconds % 60).padStart(2, "0")}`;
  }
  function syncListSelection() {
    $("shareFolderVideos").querySelectorAll<HTMLElement>(".share-video-row").forEach((row) => {
      const current = !folderMode || row.dataset.sharedVideo === selectedVideo;
      row.setAttribute("aria-current", String(current));
      row.classList.toggle("active", current);
      row.querySelector(".share-video-state")!.textContent = current ? "已選取" : "選取播放";
    });
  }
  function syncListProgress() {
    let completed = 0;
    $("shareFolderVideos").querySelectorAll<HTMLElement>(".share-video-row").forEach((row) => {
      const id = String(row.dataset.sharedVideo || "");
      const item = sharedVideos.find((entry) => String(entry.id) === id);
      const durationMs = Number(item?.duration_ms) || 0;
      const positionMs = Number(videoProgress.get(id)) || 0;
      const watch = row.querySelector<HTMLElement>(".share-video-progress");
      if (!watch) return;
      const done = playbackCompleted(positionMs, durationMs);
      if (done) completed += 1;
      watch.textContent = done ? "✓ 已看完" : positionMs > 0 ? `上次 ${listDuration(positionMs)}` : "";
      watch.dataset.state = done ? "completed" : positionMs > 0 ? "partial" : "none";
    });
    $("shareListToggleLabel").textContent = sharedVideos.length
      ? `影片清單（${sharedVideos.length}）${completed ? `· 已看完 ${completed}` : ""}`
      : "影片清單";
  }
  function syncFolderVideoUrl() {
    const id = pendingResumeVideo;
    if (!id || id !== selectedVideo || !/^[A-Za-z0-9-]{1,80}$/.test(id) || video.error || video.readyState < 2 || !checkExpiry()) return;
    const encoded = encodeURIComponent(id);
    const prefix = `${window.location.origin}${base}videos/${encoded}/`;
    if (!video.currentSrc.startsWith(prefix)) return;
    pendingResumeVideo = null;
    const target = `${base}?resume=${encoded}`;
    if (target !== window.location.pathname + window.location.search) {
      window.history.replaceState(window.history.state, "", target);
    }
  }

  function renderVideoList(items: ShareVideoItem[]) {
    sharedVideos = folderMode ? items.filter((item) => item && /^[A-Za-z0-9-]+$/.test(item.id)) : items;
    sharedVideos.forEach((item) => {
      const position = Number(item.position_ms);
      if (Number.isSafeInteger(position) && position > 0) videoProgress.set(String(item.id), position);
    });
    $("shareFolderVideos").replaceChildren();
    sharedVideos.forEach((item) => {
      const row = document.createElement(folderMode ? "button" : "div") as HTMLButtonElement | HTMLDivElement;
      row.className = "nav-video share-video-row";
      row.dataset.sharedVideo = item.id;
      if (folderMode) {
        (row as HTMLButtonElement).type = "button";
        row.addEventListener("click", async () => {
          if (!(await selectFolderVideo(item.id))) return;
          pendingResumeVideo = item.id;
          syncFolderVideoUrl();
        });
      }
      const title = document.createElement("span");
      title.className = "share-video-title";
      title.textContent = listTitle(item);
      const meta = document.createElement("span");
      meta.className = "share-video-meta";
      const duration = document.createElement("span");
      duration.className = "share-video-duration";
      duration.textContent = listDuration(item.duration_ms);
      const watch = document.createElement("span");
      watch.className = "share-video-progress";
      const state = document.createElement("span");
      state.className = "share-video-state";
      meta.append(duration, watch, state);
      const thumbnail = document.createElement("span");
      thumbnail.className = "nav-thumb";
      thumbnail.setAttribute("aria-hidden", "true");
      thumbnail.textContent = "▶";
      title.classList.add("nav-video-title");
      meta.classList.add("nav-video-details");
      row.append(thumbnail, title, meta);
      const entry = document.createElement("li");
      entry.append(row);
      $("shareFolderVideos").append(entry);
    });
    if (!sharedVideos.length) {
      const entry = document.createElement("li");
      entry.className = "share-list-empty";
      entry.textContent = "目前沒有開放觀看的影片。";
      $("shareFolderVideos").append(entry);
    }
    $("shareListToggleLabel").textContent = `影片清單（${sharedVideos.length}）`;
    syncListProgress();
    syncListSelection();
  }
  function renderFolder(folder: ShareFolder | null | undefined) {
    if (!folder || !Array.isArray(folder.videos)) throw new Error("資料夾內容無效。");
    folderMode = active = true;
    if (!setExpiry(folder.expires_at)) return;
    const title = String(folder.title || "分享資料夾");
    $("shareFolderTitle").textContent = title;
    renderVideoList(folder.videos);
    applyShareAi(folder.ai);
    if (!selectedVideo) {
      $("shareTitle").textContent = title;
      document.title = `${title} · Vidora 分享`;
      listExpanded = true;
    }
    $("sharePage").dataset.view = "folder";
    $("shareFolder").hidden = false;
    $("shareFolderRefresh").hidden = false;
    $("shareSelectionHint").textContent = sharedVideos.length ? "選擇影片後，即可在這裡觀看。" : "目前沒有開放觀看的影片，請稍後重新整理清單。";
    $("shareSelectionHint").hidden = !$("sharePlayback").hidden;
    $("shareUnlockForm").hidden = true;
    $("shareRetry").hidden = true;
    syncListDisclosure();
    clearSecrets();
    message("shareStatus", "");
    clearInterval(pollTimer!);
    pollTimer = setInterval(pollStatus, 15000);
    const resumeVideo = requestedResumeVideo;
    requestedResumeVideo = null;
    if (resumeVideo && sharedVideos.some((item) => item.id === resumeVideo)) {
      queueMicrotask(() => selectFolderVideo(resumeVideo, { fromResumeLink: true }));
    }
  }
  async function selectFolderVideo(id: string, options?: { fromResumeLink: boolean }): Promise<boolean> {
    if (!folderMode || !checkExpiry() || choosingVideo || !sharedVideos.some((item) => item.id === id)) return false;
    if (id === selectedVideo && !$("sharePlayback").hidden) {
      setListExpanded(false);
      return true;
    }
    choosingVideo = true;
    const scope = generation;
    let received = false;
    try {
      const result = await request<ShareVideoResponse>(`videos/${id}`);
      received = true;
      if (scope !== generation || !active || !sharedVideos.some((item) => item.id === id)) return false;
      clearTimers();
      clearMedia();
      selectedVideo = id;
      renderView(result.view);
      if (scope !== generation) return false;
      syncListSelection();
      setListExpanded(false);
      if (listViewport?.matches) $("sharePlayback").scrollIntoView?.({ block: "start" });
      else Array.from($("shareFolderVideos").querySelectorAll<HTMLButtonElement>("button")).find((button) => button.dataset.sharedVideo === id)?.scrollIntoView?.({ block: "nearest" });
      return true;
    } catch (error: unknown) {
      if (scope !== generation) return false;
      if (!received && retainDuringReconnect(error)) return false;
      if (options?.fromResumeLink && !received && (error as ShareRequestError)?.status === 410) {
        await refreshFolder();
        return false;
      }
      stopPlayback((error as Error).message);
      return false;
    } finally {
      if (scope === generation) choosingVideo = false;
    }
  }
  async function refreshFolder() {
    if (!folderMode || !checkExpiry() || refreshingFolder) return;
    refreshingFolder = true;
    $<HTMLButtonElement>("shareFolderRefresh").disabled = true;
    $("shareFolderRefresh").setAttribute("aria-busy", "true");
    const scope = generation;
    let received = false;
    try {
      const result = await request<ShareFolderListResponse>("videos");
      received = true;
      if (scope !== generation || !active) return;
      if (selectedVideo && !result.folder.videos.some((item) => item.id === selectedVideo)) {
        clearTimers();
        clearMedia();
        selectedVideo = null;
      }
      renderFolder(result.folder);
    } catch (error: unknown) {
      if (scope !== generation) return;
      if (!received && retainDuringReconnect(error)) return;
      stopPlayback((error as Error).message);
    } finally {
      if (scope === generation) {
        refreshingFolder = false;
        $<HTMLButtonElement>("shareFolderRefresh").disabled = false;
        $("shareFolderRefresh").removeAttribute("aria-busy");
      }
    }
  }
  let sharePlayback: SharePlaybackContext | null = null;

  function sharePlaybackNotice(text: string | null) {
    let notice = document.getElementById("shareWebmStatus");
    if (!notice) {
      if (!text) return;
      notice = document.createElement("p");
      notice.id = "shareWebmStatus";
      notice.className = "video-meta";
      notice.setAttribute("role", "status");
      notice.setAttribute("aria-live", "polite");
      $("sharePlayback").append(notice);
    }
    notice.textContent = text;
    notice.hidden = !text;
  }

  function clearSharePlayback() {
    const art = document.querySelector<HTMLImageElement>("#shareAudioArtwork");
    if (art) {
      art.hidden = true;
      art.removeAttribute("src");
    }
    delete video.dataset.mediaKind;
    if (!sharePlayback) return;
    clearTimeout(sharePlayback.timer!);
    delete video.dataset.playbackSource;
    video.removeEventListener("error", sharePlayback.onError!);
    video.removeEventListener("canplay", sharePlayback.onCanPlay!);
    if (sharePlayback.restore) video.removeEventListener("loadedmetadata", sharePlayback.restore);
    sharePlayback = null;
    shareStoryboard = null;
    sharePlaybackNotice("");
  }

  let preconnectedOrigin = "";

  // preconnectStreamOrigin warms DNS/TCP/TLS to the object-store origin
  // the share media route redirects to for direct playback, mirroring
  // the workspace player's helper in app.ts (the two bundles share no
  // code, so the small helper lives in both).
  function preconnectStreamOrigin(origin?: string) {
    if (!origin || origin === preconnectedOrigin) return;
    preconnectedOrigin = origin;
    let link = document.querySelector<HTMLLinkElement>("link[data-stream-preconnect]");
    if (!link) {
      link = document.createElement("link");
      link.rel = "preconnect";
      link.dataset.streamPreconnect = "";
      document.head.append(link);
    }
    link.href = origin;
  }

  function configureSharePlayback(view: ShareView, original: string) {
    watchActivity.setSource(view.id, folderMode ? `${base}videos/${encodeURIComponent(view.id)}/watch` : `${base}watch`);
    clearSharePlayback();
    sharePlaybackNotice("");
    const info = view.playback;
    const art = document.querySelector<HTMLImageElement>("#shareAudioArtwork");
    const background = info?.background?.image_url;
    if (background) video.dataset.mediaKind = "audio";
    if (art && background) {
      art.src = background.startsWith("/static/audio-backgrounds/") ? background : protectedUrl(background);
      art.hidden = false;
    }
    preconnectStreamOrigin(info?.stream_origin);
    // The guest selected this video: load eagerly instead of the
    // element's metadata-only default.
    video.preload = "auto";
    if (!info) { video.crossOrigin = null; video.src = original; return; }
    video.dataset.playbackSource = protectedUrl(info.webm_url);
    const supported = Boolean(video.canPlayType?.(info.mime_type || 'video/webm; codecs="vp9, opus"'));
    const scope = generation;
    const selection = selectedVideo;
    const context: SharePlaybackContext = {
      sourceId: info.source_id, timer: null, restore: null, webm: false, disabled: false,
      corsDirect: Boolean(info.stream_origin), corsProxyFallback: false,
    };
    sharePlayback = context;
    // Direct (presigned) playback loads cross-origin: anonymous CORS
    // keeps the screenshot/Ask canvases usable when the bucket allows
    // this origin, and onError falls back to the proxy path when it
    // does not. Must be set before the source is assigned below.
    video.crossOrigin = context.corsDirect ? "anonymous" : null;
    const withProxyMarker = (url: string) => /[?&]proxy=1(?:&|$)/.test(url)
      ? url
      : url + (url.includes("?") ? "&" : "?") + "proxy=1";
    shareStoryboard = info.storyboard || null;
    const current = () => sharePlayback === context && active && generation === scope && selectedVideo === selection;
    context.onCanPlay = () => { if (current()) sharePlaybackNotice(""); };
    const switchSource = (url: string, webm: boolean) => {
      if (!current()) return;
      // Once the CORS fallback has fired, a copy switched to later (the
      // poll reporting it ready) must keep the proxy marker, exactly
      // like the original: the bare copy URL would redirect cross-origin
      // again without CORS, and the spent one-shot fallback could not
      // recover it.
      if (webm && context.corsProxyFallback) url = withProxyMarker(url);
      if (context.restore) video.removeEventListener("loadedmetadata", context.restore);
      const position = Number(video.currentTime) || 0;
      const paused = video.paused;
      const rate = video.playbackRate;
      const preserve = (progressReady && video.readyState >= 1) || position > 0;
      progressReady = false;
      clearTimeout(progressSaveTimer!);
      progressSaveTimer = null;
      context.webm = webm;
      if (preserve) {
        context.restore = () => {
          if (!current() || video.src !== url) return;
          video.currentTime = Number.isFinite(video.duration) ? Math.min(position, Math.max(0, video.duration - 0.1)) : position;
          video.playbackRate = rate;
          progressReady = true;
          if (!paused) video.play().catch(() => {});
          context.restore = null;
        };
        video.addEventListener("loadedmetadata", context.restore!, { once: true });
      }
      video.src = url;
      video.load();
      if (!preserve) void restoreProgress(scope);
    };
    context.onError = () => {
      if (!current()) return;
      if (context.corsDirect && !context.corsProxyFallback && video.crossOrigin) {
        // The bucket refused the anonymous-CORS load: drop CORS and
        // reload the active source — original or copy — through the
        // same-origin proxy path (?proxy=1 skips the redirect), where
        // playback and canvas capture both work. A failed copy retries
        // as the copy: the original may be a file no browser can play.
        context.corsProxyFallback = true;
        video.crossOrigin = null;
        sharePlaybackNotice("正在重試播放…");
        const activeURL = context.webm ? video.getAttribute("src") || protectedUrl(info.webm_url) : null;
        if (activeURL) {
          switchSource(activeURL, true);
        } else {
          switchSource(withProxyMarker(original), false);
        }
        return;
      }
      if (video.error?.code === 2 && window.VidoraUpdates?.noteUnavailable) {
        window.VidoraUpdates.noteUnavailable();
        sharePlaybackNotice("影片連線暫時中斷，正在重試；播放位置會保留。");
        return;
      }
      if (context.webm) {
        context.disabled = true;
        clearTimeout(context.timer!);
        sharePlaybackNotice("正在重試播放…");
        // Resolve through the fallback flag at switch time: the CORS
        // fallback may have fired while the original played during
        // preparation, before the poll switched to this copy.
        switchSource(context.corsProxyFallback
          ? withProxyMarker(original)
          : original, false);
      } else {
        sharePlaybackNotice(supported && !context.disabled
          ? "影片暫時無法播放，準備完成後會自動重試。"
          : "影片無法播放，請嘗試其他瀏覽器。");
      }
    };
    video.addEventListener("error", context.onError);
    video.addEventListener("canplay", context.onCanPlay);
    context.webm = supported && info.state === "ready";
    video.src = context.webm ? protectedUrl(info.webm_url) : original;
    if (!supported || context.webm) return;
    const action = new URL(protectedUrl(info.status_url)).pathname.slice(base.length);
    const poll = async () => {
      if (!current() || context.disabled) return;
      let delay = 5;
      try {
        const result = await request<SharePlaybackStatusResponse>(action);
        if (!current() || context.disabled) return;
        const playback = result.playback;
        if (!playback || playback.source_id !== context.sourceId) {
          stopPlayback("影片來源已變更，請重新開啟分享連結。");
          return;
        }
        if (playback.state === "ready") {
          switchSource(protectedUrl(playback.webm_url), true);
          return;
        }
        if (playback.storyboard && playback.storyboard.state !== shareStoryboard?.state) shareStoryboard = playback.storyboard;
        delay = Math.max(2, Math.min(300, Number(playback.retry_after) || 5));
      } catch (error: unknown) {
        if (!current()) return;
        if ([401, 403, 404, 410].includes((error as ShareRequestError).status)) { stopPlayback((error as Error).message); return; }
        delay = 30;
      }
      if (current() && !context.disabled) context.timer = setTimeout(poll, delay * 1000);
    };
    void poll();
  }

  function renderView(view: ShareView | null | undefined) {
    if (!view || typeof view !== "object") throw new Error("分享內容無效，請重新確認連結。");
    const media = protectedUrl(view.media_url);
    active = true;
    currentViewId = String(view.id || "");
    if (!setExpiry(view.expires_at)) return;
    const title = String(view.translated_title || view.title || "分享影片");
    $("shareTitle").textContent = title;
    message("shareOriginalTitle", view.translated_title && view.title !== title ? view.title : "");
    document.title = `${title} · Vidora 分享`;
    if (!folderMode) {
      $("sharePage").dataset.view = "video";
      $("shareFolderTitle").textContent = "影片清單";
      $("shareFolder").hidden = false;
      $("shareFolderRefresh").hidden = true;
      renderVideoList([view]);
      setListExpanded(false);
    }
    configureSharePlayback(view, media);
    const scope = generation;
    configureCaptions(view.captions);
    applyShareAi(view.ai);
    chaptersEnabled = view.chapters?.enabled === true;
    chapterController.show(view.chapters);
    video.load();
    restoreProgress(scope);
    pollTimer = setInterval(pollStatus, 15000);
    $("shareUnlockForm").hidden = true;
    $("sharePlayback").hidden = false;
    $("shareSelectionHint").hidden = true;
    $("shareRetry").hidden = true;
    message("shareStatus", "");
    message("shareError", "");
    clearSecrets();
    applyCaptionSettings();
    syncShareTools();
    syncPlaybackControls();
  }
  function askAnonymous() {
    const anonymous: ShareAiAnonymous = shareAi?.anonymous || {};
    return {
      configured: Boolean(anonymous.configured),
      used: Math.max(0, Number(anonymous.used) || 0),
      limit: Math.max(0, Number(anonymous.limit) || 0),
      remaining: Math.max(0, Number(anonymous.remaining) || 0),
    };
  }
  function askPath() {
    return folderMode && selectedVideo ? `videos/${encodeURIComponent(selectedVideo)}/ai` : "ai";
  }
  /* --- answer rendering ---------------------------------------------------
     The answer is written straight into DOM nodes: nothing the model wrote is
     ever read back as markup, so a reply can never turn into a script. Only an
     absolute http(s) address becomes a link, and the moments in the text become
     seek buttons, the same way the signed-in reader offers them. */
  const SAFE_LINK = /^https?:\/\/[^\s]+$/i;
  const INLINE_TIMESTAMP = /(?<![\d:.])((?:\d{1,2}:)?\d{1,2}:\d{2})(?![\d:])/g;
  const INLINE_MARKDOWN = /(\*\*[^*\n]+\*\*|__[^_\n]+__|`[^`\n]+`|\*[^*\n]+\*|_[^_\n]+_|\[[^\]\n]+\]\([^)\s]+\))/g;
  const LIST_ITEM = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
  const HEADING = /^(#{1,6})\s+(.*)$/;
  const RULE = /^\s*((?:-\s*){3,}|(?:\*\s*){3,}|(?:_\s*){3,})$/;
  const FENCE = /^\s*```\s*([A-Za-z0-9_+-]*)\s*$/;
  function askLinkTarget(value: string | null | undefined) {
    const text = String(value ?? "").trim();
    return SAFE_LINK.test(text) ? text : null;
  }
  function parseTimestamp(text: string) {
    const parts = String(text ?? "").split(":").map(Number);
    if (parts.some((part) => !Number.isInteger(part) || part < 0)) return null;
    if (parts.length === 2) return (parts[0] * 60 + parts[1]) * 1000;
    if (parts.length === 3) return (parts[0] * 3600 + parts[1] * 60 + parts[2]) * 1000;
    return null;
  }
  function seekSharedVideo(milliseconds: number) {
    if (!checkExpiry()) return;
    video.currentTime = milliseconds / 1000;
    video.play?.()?.catch?.(() => {});
    message("sharePlayerMessage", `已跳到 ${listDuration(milliseconds)}。`);
  }
  /* A moment is only a button while it is inside the shared video. */
  function timestampWithinVideo(milliseconds: number) {
    const seconds = Number(video.duration);
    if (!Number.isFinite(seconds) || seconds <= 0) return true;
    return milliseconds >= 0 && milliseconds <= seconds * 1000;
  }
  function appendTimestampNode(parent: HTMLElement, text: string) {
    const milliseconds = parseTimestamp(text);
    if (milliseconds === null || !timestampWithinVideo(milliseconds)) {
      parent.append(document.createTextNode(text));
      return;
    }
    const button = document.createElement("button");
    button.type = "button";
    button.className = "share-ask-timestamp";
    button.textContent = text;
    button.title = `跳到 ${listDuration(milliseconds)}`;
    button.setAttribute("aria-label", `跳到影片的 ${text}`);
    button.addEventListener("click", () => seekSharedVideo(milliseconds));
    parent.append(button);
  }
  function appendTextWithMoments(parent: HTMLElement, text: string) {
    const source = String(text ?? "");
    let index = 0;
    INLINE_TIMESTAMP.lastIndex = 0;
    let found = INLINE_TIMESTAMP.exec(source);
    while (found) {
      if (found.index > index) parent.append(document.createTextNode(source.slice(index, found.index)));
      appendTimestampNode(parent, found[1]);
      index = found.index + found[1].length;
      found = INLINE_TIMESTAMP.exec(source);
    }
    if (index < source.length) parent.append(document.createTextNode(source.slice(index)));
  }
  function appendInlineMarkdown(parent: HTMLElement, text: string) {
    String(text ?? "").split(INLINE_MARKDOWN).forEach((piece) => {
      if (!piece) return;
      const link = /^\[([^\]\n]+)\]\(([^)\s]+)\)$/.exec(piece);
      if (link) {
        const target = askLinkTarget(link[2]);
        if (!target) {
          appendTextWithMoments(parent, piece);
          return;
        }
        const anchor = document.createElement("a");
        anchor.href = target;
        anchor.target = "_blank";
        anchor.rel = "noopener noreferrer";
        anchor.textContent = link[1];
        parent.append(anchor);
        return;
      }
      const wrapped = /^(\*\*|__|`|\*|_)([\s\S]+)\1$/.exec(piece);
      if (wrapped) {
        const marker = wrapped[1];
        // Code and emphasis keep their text as it is: a moment inside code is
        // not a moment, so it stays plain text instead of becoming a button.
        const element = document.createElement(marker === "`" ? "code" : marker.length === 2 ? "strong" : "em");
        element.textContent = wrapped[2];
        parent.append(element);
        return;
      }
      String(piece).split("\n").forEach((line, position) => {
        if (position) parent.append(document.createElement("br"));
        if (line) appendTextWithMoments(parent, line);
      });
    });
  }
  function renderAnswerBlocks(parent: HTMLElement, text: string) {
    const lines = String(text ?? "").replace(/\r\n?/g, "\n").split("\n");
    let index = 0;
    while (index < lines.length) {
      const line = lines[index];
      if (!line.trim()) { index += 1; continue; }
      const fence = FENCE.exec(line);
      if (fence) {
        const body: string[] = [];
        index += 1;
        while (index < lines.length && !/^\s*```\s*$/.test(lines[index])) body.push(lines[index++]);
        index += 1;
        const pre = document.createElement("pre");
        const code = document.createElement("code");
        if (fence[1]) code.className = `language-${fence[1]}`;
        code.textContent = body.join("\n");
        pre.append(code);
        parent.append(pre);
        continue;
      }
      const heading = HEADING.exec(line);
      if (heading) {
        // The panel owns the h2, so a level-1 title renders as h3 and below.
        const element = document.createElement(`h${Math.min(6, heading[1].length + 2)}`);
        appendInlineMarkdown(element, heading[2]);
        parent.append(element);
        index += 1;
        continue;
      }
      if (RULE.test(line)) { parent.append(document.createElement("hr")); index += 1; continue; }
      if (/^\s*>/.test(line)) {
        const body: string[] = [];
        while (index < lines.length && /^\s*>/.test(lines[index])) {
          body.push(lines[index++].replace(/^\s*>\s?/, ""));
        }
        const quote = document.createElement("blockquote");
        appendInlineMarkdown(quote, body.join("\n"));
        parent.append(quote);
        continue;
      }
      const item = LIST_ITEM.exec(line);
      if (item) {
        const ordered = item[2].endsWith(".") || item[2].endsWith(")");
        const list = document.createElement(ordered ? "ol" : "ul");
        while (index < lines.length) {
          const next = LIST_ITEM.exec(lines[index]);
          if (!next || (next[2].endsWith(".") || next[2].endsWith(")")) !== ordered) break;
          const entry = document.createElement("li");
          appendInlineMarkdown(entry, next[3]);
          list.append(entry);
          index += 1;
        }
        parent.append(list);
        continue;
      }
      const paragraph: string[] = [];
      while (index < lines.length && lines[index].trim()) {
        const candidate = lines[index];
        if (HEADING.test(candidate) || RULE.test(candidate) || FENCE.test(candidate)
          || /^\s*>/.test(candidate) || LIST_ITEM.test(candidate)) break;
        paragraph.push(candidate);
        index += 1;
      }
      if (!paragraph.length) { paragraph.push(lines[index]); index += 1; }
      const element = document.createElement("p");
      appendInlineMarkdown(element, paragraph.join("\n"));
      parent.append(element);
    }
    if (!parent.children.length) parent.append(document.createTextNode("目前沒有可用的回答。"));
  }
  function askTime(milliseconds: number | null | undefined) {
    const total = Math.max(0, Math.floor((Number(milliseconds) || 0) / 1000));
    const hours = Math.floor(total / 3600);
    const minutes = Math.floor((total % 3600) / 60);
    const seconds = total % 60;
    const two = (value: number) => String(value).padStart(2, "0");
    return hours ? `${hours}:${two(minutes)}:${two(seconds)}` : `${minutes}:${two(seconds)}`;
  }
  function normalizeAskMemory(memory: ShareAskMemory | null | undefined) {
    return {
      enabled: Boolean(memory?.enabled),
      authenticated: Boolean(memory?.authenticated),
      scope: String(memory?.scope || (memory?.enabled ? "viewer" : "anonymous")),
    };
  }
  function normalizeAskMessages(messages: ShareAskMessageRecord[] | null | undefined) {
    return (Array.isArray(messages) ? messages : [])
      .filter((entry): entry is ShareAskSavedMessage => entry && (entry.role === "user" || entry.role === "assistant")
        && typeof entry.content === "string")
      .map((entry) => ({
        role: entry.role,
        content: entry.content,
        sources: Array.isArray(entry.sources) ? entry.sources : [],
        web_sources: Array.isArray(entry.web_sources) ? entry.web_sources : [],
        context: entry.context && typeof entry.context === "object" ? entry.context : {},
        metadata: entry.metadata && typeof entry.metadata === "object" ? entry.metadata : {},
      }))
      .slice(-200);
  }
  // The frozen request cap (contract.md §1.1) bounds how much history one
  // question may carry; when the conversation plus a captured frame would not
  // fit, the OLDEST turns drop whole — the newest context always travels.
  function askHistoryWithinBodyLimit<T>(turns: T[], budgetChars: number): T[] {
    let total = 0;
    let start = turns.length;
    while (start > 0) {
      const size = JSON.stringify(turns[start - 1]).length;
      if (total + size > budgetChars && start < turns.length) break;
      total += size;
      start -= 1;
    }
    return turns.slice(start);
  }
  function askPromptHistory() {
    return askHistory
      .filter((entry) => entry.role === "user" && !entry.pending && entry.content)
      .map((entry) => entry.content);
  }
  function caretCanMove(input: HTMLTextAreaElement) {
    const text = String(input?.value ?? "");
    if (!text.includes("\n")) return true;
    const caret = Number.isInteger(input.selectionStart) ? input.selectionStart! : text.length;
    return !text.slice(0, caret).split("\n").slice(1).length;
  }
  function recallPrompt(direction: number) {
    const input = $<HTMLTextAreaElement>("shareAskQuestion");
    const history = askPromptHistory();
    if (!history.length) return;
    if (askPromptIndex === -1) askPromptDraft = input.value;
    let index = askPromptIndex === -1
      ? (direction < 0 ? history.length - 1 : history.length)
      : askPromptIndex + direction;
    if (index < 0) index = 0;
    if (index >= history.length) {
      askPromptIndex = -1;
      input.value = askPromptDraft;
      return;
    }
    askPromptIndex = index;
    input.value = history[index];
    if (input.setSelectionRange) input.setSelectionRange(input.value.length, input.value.length);
  }
  function updateAskTime() {
    const pinned = $<HTMLInputElement>("shareAskIncludeFrame").checked && snapshotTimeMs !== null;
    $("shareAskTime").textContent = pinned
      ? `固定 ${askTime(snapshotTimeMs)}` : askTime((Number(video.currentTime) || 0) * 1000);
    $("shareAskTime").title = pinned ? "清除截圖後回到目前播放時間" : "跟著目前播放時間";
  }
  function chatModelLine(metadata: ShareAskMetadata | null | undefined) {
    return String(metadata?.model?.model_id || metadata?.model?.provider || "").trim();
  }
  function appendAskSources(parent: HTMLElement, sources: ShareAskSource[] | null | undefined) {
    const items = (Array.isArray(sources) ? sources : []).slice(0, 8);
    if (!items.length) return;
    const list = document.createElement("div");
    list.className = "source-list";
    const label = document.createElement("span");
    label.className = "source-list-label";
    label.textContent = "參考片段";
    list.append(label);
    items.forEach((source) => {
      const start = Math.max(0, Number(source.start_ms) || 0);
      const button = document.createElement("button");
      button.type = "button";
      button.className = "source-link";
      const text = String(source.translated_text || source.source_text || "").replace(/\s+/g, " ").trim().slice(0, 110);
      button.textContent = `${listDuration(start)} · ${text || "字幕片段"}`;
      button.addEventListener("click", () => seekSharedVideo(start));
      list.append(button);
    });
    parent.append(list);
  }
  function appendAskWebSources(parent: HTMLElement, sources: ShareAskWebSource[] | null | undefined) {
    const items = (Array.isArray(sources) ? sources : []).slice(0, 8);
    if (!items.length) return;
    const list = document.createElement("div");
    list.className = "source-list web-source-list";
    const label = document.createElement("span");
    label.className = "source-list-label";
    label.textContent = "外部搜尋資料";
    list.append(label);
    items.forEach((source) => {
      const target = askLinkTarget(source?.url);
      if (!target) return;
      const anchor = document.createElement("a");
      anchor.href = target;
      anchor.target = "_blank";
      anchor.rel = "noopener noreferrer";
      anchor.className = "source-link";
      anchor.textContent = String(source.title || target).replace(/\s+/g, " ").trim().slice(0, 120);
      list.append(anchor);
    });
    if (list.children.length > 1) parent.append(list);
  }
  async function copyAskAnswer(text: string) {
    try {
      await navigator.clipboard.writeText(String(text ?? ""));
      message("shareAskNotice", "已複製這則回答。");
    } catch (_) {
      message("shareAskNotice", "瀏覽器未授權剪貼簿存取，請手動選取文字複製。");
    }
  }
  function appendAskMessage(turn: ShareAskTurn) {
    const bubble = document.createElement("div");
    bubble.className = `chat-message ${turn.role}`;
    if (turn.pending) bubble.classList.add("pending");
    const role = document.createElement("span");
    role.className = "sr-only";
    role.textContent = turn.role === "user" ? "你的問題" : turn.pending ? "AI 正在回答" : "AI 回答";
    bubble.append(role);
    if (turn.role === "user") {
      const body = document.createElement("div");
      body.className = "chat-bubble share-ask-text";
      body.textContent = turn.content;
      bubble.append(body);
    } else {
      const answer = document.createElement("div");
      answer.className = "chat-answer share-ask-rich";
      if (turn.pending) {
        const typing = document.createElement("span");
        typing.className = "ask-typing";
        typing.setAttribute("aria-hidden", "true");
        typing.append(...Array.from({ length: 3 }, () => document.createElement("span")));
        answer.append(typing);
      } else {
        renderAnswerBlocks(answer, turn.content);
        const copy = document.createElement("button");
        copy.type = "button";
        copy.className = "chat-copy-button";
        copy.textContent = "複製";
        copy.setAttribute("aria-label", "複製這則回答");
        copy.addEventListener("click", () => copyAskAnswer(turn.content));
        bubble.append(answer, copy);
        appendAskSources(bubble, turn.sources);
        appendAskWebSources(bubble, turn.web_sources);
        const modelText = chatModelLine(turn.metadata);
        if (modelText) {
          const model = document.createElement("div");
          model.className = "chat-usage";
          model.textContent = modelText;
          bubble.append(model);
        }
        return bubble;
      }
      bubble.append(answer);
    }
    return bubble;
  }
  function updateAskControls() {
    const section = $("shareAsk");
    syncShareTools();
    if (!shareAi?.enabled) { syncAskFramePreview(true); return; }
    section.classList.toggle("has-conversation", askHistory.length > 0);
    const anonymous = askAnonymous();
    const quota = askMemory.authenticated
      ? ""
      : anonymous.configured
        ? `匿名提問剩餘 ${anonymous.remaining} 次（累計上限 ${anonymous.limit} 次，用過不重置）。若你已登入 Vidora，會優先使用自己的每月額度。`
        : "分享者未開放匿名提問；已登入且具 AI 權限的觀看者仍可使用自己的額度。";
    $("shareAskQuota").textContent = [quota, shareAi.notice].filter(Boolean).join(" ");
    const search: ShareAiWebSearch = shareAi.web_search || {};
    const searchLabel = String(search.label || "").trim();
    $("shareAskWebSearchToggle").hidden = !search.available;
    $("shareAskWebSearchToggle").title = searchLabel ? `使用 ${searchLabel} 搜尋網路` : "";
    if (!search.available) $<HTMLInputElement>("shareAskWebSearch").checked = false;
    $("shareAskForm").hidden = false;
    $<HTMLButtonElement>("shareAskSubmit").disabled = askBusy || Boolean(askBlocked);
    $("shareAskStop").hidden = !askBusy;
    $<HTMLButtonElement>("shareAskStop").disabled = !askBusy;
    $<HTMLButtonElement>("shareAskClear").disabled = askBusy || !askHistory.length;
    const vision = Boolean(shareAi.vision_available);
    $<HTMLInputElement>("shareAskIncludeFrame").disabled = !vision;
    $("shareAskIncludeFrame").title = vision ? "每次提問自動擷取目前畫面；手動擷取可固定畫面" : "目前設定的模型不支援畫面";
    if (!vision) $<HTMLInputElement>("shareAskIncludeFrame").checked = false;
    $<HTMLButtonElement>("shareAskCapture").disabled = !vision || !active || video.seeking || video.readyState < 2 || !video.videoWidth || !video.videoHeight;
    section.querySelectorAll<HTMLButtonElement>("[data-question]").forEach((button) => {
      button.disabled = askBusy || Boolean(askBlocked);
    });
    updateAskTime();
    syncAskFramePreview(true);
  }
  function renderAskHistory() {
    const list = $("shareAskHistory");
    list.replaceChildren();
    askHistory.forEach((turn) => list.append(appendAskMessage(turn)));
    list.scrollTop = list.scrollHeight;
    updateAskControls();
  }
  function renderAskSources(sources: ShareAskSource[] | null | undefined) {
    const list = $("shareAskSources");
    list.replaceChildren();
    (Array.isArray(sources) ? sources : []).slice(0, 8).forEach((source) => {
      const start = Math.max(0, Number(source.start_ms) || 0);
      const button = document.createElement("button");
      button.type = "button";
      button.className = "share-ask-source";
      const label = String(source.translated_text || source.source_text || "").replace(/\s+/g, " ").trim().slice(0, 110);
      button.textContent = `${listDuration(start)} · ${label || "字幕片段"}`;
      button.addEventListener("click", () => {
        if (!checkExpiry()) return;
        video.currentTime = start / 1000;
        video.play?.()?.catch?.(() => {});
        message("sharePlayerMessage", `已跳到 ${listDuration(start)}。`);
      });
      const item = document.createElement("li");
      item.append(button);
      list.append(item);
    });
  }
  function renderAskWebSources(sources: ShareAskWebSource[] | null | undefined) {
    const list = $("shareAskWebSources");
    list.replaceChildren();
    (Array.isArray(sources) ? sources : []).slice(0, 8).forEach((source) => {
      // Only an absolute http(s) address becomes a link, so a crafted source
      // can never turn into a javascript: target.
      const target = askLinkTarget(source?.url);
      if (!target) return;
      const anchor = document.createElement("a");
      anchor.href = target;
      anchor.target = "_blank";
      anchor.rel = "noopener noreferrer";
      anchor.className = "share-ask-web-source";
      anchor.textContent = String(source.title || target).replace(/\s+/g, " ").trim().slice(0, 120);
      const item = document.createElement("li");
      item.append(anchor);
      list.append(item);
    });
    list.hidden = !list.children.length;
  }
  function clearAsk({ preserveFrameChoice = false }: { preserveFrameChoice?: boolean } = {}) {
    askSeq += 1;
    if (askBusy && askRequestId) {
      fetch(base + askPath() + "/stop", {
        method: "POST", credentials: "same-origin", cache: "no-store", keepalive: true,
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify({ request_id: askRequestId }),
      }).catch(() => {});
    }
    if (askController) askController.abort();
    askController = null;
    askHistory = [];
    askBusy = false;
    askRequestId = "";
    askBlocked = "";
    askPromptIndex = -1;
    askPromptDraft = "";
    $("shareAskHistory").replaceChildren();
    $("shareAskSources").replaceChildren();
    renderAskWebSources([]);
    $<HTMLTextAreaElement>("shareAskQuestion").value = "";
    if (!preserveFrameChoice) $<HTMLInputElement>("shareAskIncludeFrame").checked = Boolean(shareAi?.enabled && shareAi.vision_available);
    $<HTMLInputElement>("shareAskWebSearch").checked = false;
    $("shareAsk").classList.remove("has-conversation");
    message("shareAskNotice", "");
    updateAskControls();
  }
  async function clearAskHistory() {
    if (askBusy) await stopAsk();
    if (askMemory.enabled) {
      try {
        await requestDelete(askPath());
      } catch (error: unknown) {
        message("shareAskNotice", `清除失敗，這些對話仍然存在：${(error as Error).message}`);
        return;
      }
    }
    clearAsk({ preserveFrameChoice: true });
    message("shareAskNotice", askMemory.enabled
      ? "對話已清除；這個分享連結與影片不再保留你的提問。"
      : "對話已清除。");
  }
  function applyShareAi(payload: ShareAiInfo | null | undefined, syncHistory = true) {
    const hadVision = Boolean(shareAi?.enabled && shareAi.vision_available);
    shareAi = payload && typeof payload === "object" ? payload : null;
    if (!hadVision && shareAi?.enabled && shareAi.vision_available) $<HTMLInputElement>("shareAskIncludeFrame").checked = true;
    if (!shareAi?.enabled) {
      askMemory = normalizeAskMemory(null);
      clearAsk();
      $("shareAsk").hidden = true;
      return;
    }
    askMemory = normalizeAskMemory(shareAi.memory);
    if (folderMode && !selectedVideo) {
      syncShareTools();
      return;
    }
    askBlocked = "";
    if (syncHistory && Array.isArray(shareAi.messages)) {
      askHistory = normalizeAskMessages(shareAi.messages);
      renderAskHistory();
      return;
    }
    updateAskControls();
  }
  function askFrame() {
    if (!$<HTMLInputElement>("shareAskIncludeFrame").checked || $<HTMLInputElement>("shareAskIncludeFrame").disabled) return null;
    const source = $<HTMLCanvasElement>("shareSnapshotCanvas");
    const copy = document.createElement("canvas");
    let timeMs: number;
    if (snapshotTimeMs !== null && source.width && source.height) {
      const scale = Math.min(1, 960 / source.width);
      copy.width = Math.max(1, Math.round(source.width * scale));
      copy.height = Math.max(1, Math.round(source.height * scale));
      const context = copy.getContext("2d");
      if (!context) throw new Error("Canvas unavailable");
      context.drawImage(source, 0, 0, copy.width, copy.height);
      timeMs = snapshotTimeMs;
    } else {
      timeMs = drawSnapshot(copy, 960);
    }
    return { dataUrl: copy.toDataURL("image/jpeg", 0.72), timeMs };
  }
  async function askRequest(action: string, payload: ShareAskRequestPayload) {
    const controller = new AbortController();
    askController = controller;
    const timeout = setTimeout(() => controller.abort(), 120000);
    try {
      const response = await fetch(base + action, {
        method: "POST", credentials: "same-origin", cache: "no-store", redirect: "error", signal: controller.signal,
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      const result: ShareAskResponse = await response.json().catch(() => ({}));
      if (!response.ok) {
        const error = new Error(result.error || "提問失敗，請稍後再試。") as ShareRequestError;
        error.status = response.status;
        throw error;
      }
      return result;
    } finally {
      clearTimeout(timeout);
      if (askController === controller) askController = null;
    }
  }
  function requestAskSubmit() {
    const form = $<HTMLFormElement>("shareAskForm");
    if (typeof form.requestSubmit === "function") form.requestSubmit();
    else submitAsk({ preventDefault() {} });
  }
  async function submitAsk(event: { preventDefault(): void }) {
    event.preventDefault();
    if (!active || !shareAi?.enabled || askBusy || !checkExpiry()) return;
    if (askBlocked) { message("shareAskNotice", askBlocked); return; }
    const question = $<HTMLTextAreaElement>("shareAskQuestion").value.trim();
    if (!question) { $("shareAskQuestion").focus(); return; }
    if (question.length > 2000) { message("shareAskNotice", "問題最多 2000 字，請縮短後再送出。"); return; }
    let frame = "";
    let contextTimeMs = $<HTMLInputElement>("shareAskIncludeFrame").checked && snapshotTimeMs !== null
      ? snapshotTimeMs : Math.max(0, Math.round((Number(video.currentTime) || 0) * 1000));
    let frameNotice = "";
    try {
      const snapshot = askFrame();
      if (snapshot) {
        frame = snapshot.dataUrl;
        contextTimeMs = snapshot.timeMs;
      }
    } catch (_) { frameNotice = "無法擷取目前畫面，這次提問會略過影格，仍使用逐字稿與時間。"; }
    const webSearch = Boolean($<HTMLInputElement>("shareAskWebSearch").checked && shareAi?.web_search?.available);
    // The whole conversation is context for follow-ups; the frozen request
    // cap trims oldest-first only when the frame leaves no room.
    const prior = askHistoryWithinBodyLimit(
      askHistory.filter((turn) => !turn.pending).map((turn) => ({ role: turn.role, content: turn.content })),
      frame ? 300_000 : 1_200_000,
    );
    const scope = generation;
    askSeq += 1;
    const sequence = askSeq;
    askBusy = true;
    askBlocked = "";
    askPromptIndex = -1;
    askPromptDraft = "";
    askRequestId = window.crypto?.randomUUID?.() || `ask-${Date.now()}-${Math.random().toString(36).slice(2, 12)}`;
    askHistory.push({ role: "user", content: question, local: true });
    askHistory.push({ role: "assistant", content: "", pending: true });
    if (askHistory.length > 200) askHistory = askHistory.slice(-200);
    $<HTMLTextAreaElement>("shareAskQuestion").value = "";
    message("shareAskNotice", frameNotice);
    $("shareAskSources").replaceChildren();
    renderAskWebSources([]);
    renderAskHistory();
    try {
      const result = await askRequest(askPath(), {
        question,
        request_id: askRequestId,
        history: prior,
        snapshot_time_ms: contextTimeMs,
        ...(frame ? { frame_data_url: frame } : {}),
        ...(webSearch ? { google_search: true } : {}),
      });
      if (scope !== generation || sequence !== askSeq) return;
      if (result.ai) applyShareAi(result.ai, false);
      if (result.memory) askMemory = normalizeAskMemory(result.memory);
      askHistory = askHistory.filter((turn) => !turn.pending);
      if (result.cancelled) {
        renderAskHistory();
        message("shareAskNotice", result.notice || "已停止生成，這次的內容不會保存。");
        return;
      }
      const saved = normalizeAskMessages(result.messages);
      if (saved.length) {
        askHistory = askHistory.filter((turn) => !turn.local);
        askHistory.push(...saved);
      } else {
        askHistory = askHistory.filter((turn) => !turn.local);
        askHistory.push({
          role: "user",
          content: question,
          sources: [],
          web_sources: [],
          context: {},
          metadata: {},
        });
        askHistory.push({
          role: "assistant",
          content: String(result.answer || "目前沒有可用的回答。"),
          sources: Array.isArray(result.sources) ? result.sources : [],
          web_sources: Array.isArray(result.web_sources) ? result.web_sources : [],
          context: result.context && typeof result.context === "object" ? result.context : {},
          metadata: result.metadata && typeof result.metadata === "object" ? result.metadata : {},
        });
      }
      if (askHistory.length > 200) askHistory = askHistory.slice(-200);
      renderAskHistory();
      renderAskSources(result.sources);
      renderAskWebSources(result.web_sources);
      message("shareAskNotice", [frameNotice, result.notice].filter(Boolean).join(" "));
    } catch (error: unknown) {
      if (scope !== generation || sequence !== askSeq) return;
      const status = Number((error as ShareRequestError).status) || 0;
      if (status === 403 || status === 429) askBlocked = (error as Error).message;
      askHistory = askHistory.filter((turn) => !turn.pending);
      renderAskHistory();
      if (status === 410) { stopPlayback((error as Error).message); return; }
      message("shareAskNotice", status === 409
        ? "這個提問已送出過，請按「清除對話」後重新提問。"
        : status === 429 || status === 403 ? (error as Error).message : `提問未完成：${(error as Error).message}`);
      if (status === 401 || status === 400) askBlocked = (error as Error).message;
    } finally {
      if (scope === generation && sequence === askSeq) {
        askBusy = false;
        askRequestId = "";
        updateAskControls();
      }
    }
  }
  async function stopAsk() {
    if (!askBusy || !askRequestId) return;
    const requestId = askRequestId;
    const action = askPath() + "/stop";
    askSeq += 1;
    askBusy = false;
    askController?.abort?.();
    askHistory = askHistory.filter((turn) => !turn.pending);
    askRequestId = "";
    renderAskHistory();
    message("shareAskNotice", "已停止生成；這次的內容不會保存。");
    try {
      const result = await askRequest(action, { request_id: requestId });
      message("shareAskNotice", result.cancelled
        ? "已停止生成；這次的內容不會保存。"
        : "這則回答已完成或已離開，停止要求未變更任何內容。");
    } catch (error: unknown) {
      message("shareAskNotice", `停止要求未完成：${(error as Error).message}`);
    }
  }
  async function unlock(event?: Event) {
    event?.preventDefault();
    if (!requirements || busy || active) return;
    const scope = generation;
    message("shareError", "");
    let identity: ShareRequestPayload;
    try {
      identity = credentials();
    } catch (error: unknown) { message("shareError", (error as Error).message); return; }
    setBusy(true);
    try {
      const result = await request<ShareOpenResponse>("open", identity);
      if (scope !== generation) return;
      if (result.folder) renderFolder(result.folder);
      else renderView(result.view);
    } catch (error: unknown) {
      if (scope !== generation) return;
      if (active) stopPlayback((error as Error).message);
      else {
        message("shareError", (error as Error).message);
        message("shareStatus", "尚未解鎖影片。");
        $("shareRetry").hidden = false;
      }
    } finally {
      if (scope === generation) setBusy(false);
    }
  }
  async function initialize() {
    const scope = reset();
    suspended = false;
    $("shareRetry").hidden = true;
    message("shareError", "");
    message("shareStatus", "正在確認分享連結…");
    if (!base) { stopPlayback("分享連結無效，請確認完整網址。"); return; }
    try {
      const result = await request<ShareInfoResponse>("info");
      if (scope !== generation) return;
      requirements = { password_required: Boolean(result.password_required), google_required: Boolean(result.google_required),
        google_authorized: Boolean(result.google_authorized) };
      $("sharePasswordRow").hidden = !requirements.password_required;
      $<HTMLInputElement>("shareGuestPassword").required = requirements.password_required;
      $("shareGoogleRow").hidden = !requirements.google_required;
      const email = typeof result.google_email === "string" ? result.google_email : "";
      message("shareGoogleStatus", requirements.google_required
        ? email ? `${email}：${requirements.google_authorized ? "已獲准觀看" : "未在獲准名單，請切換帳號"}` : "尚未使用 Google 驗證。" : "");
      $("shareGoogleStatus").dataset.state = !email ? "idle" : requirements.google_authorized ? "ok" : "denied";
      $("shareGoogleLogin").textContent = email ? "切換 Google 帳號" : "使用 Google 驗證";
      setBusy(false);
      if (!requirements.password_required && (!requirements.google_required || requirements.google_authorized)) await unlock();
      else {
        $("shareUnlockForm").hidden = false;
        message("shareStatus", "請完成驗證以觀看影片。");
        const outcome = new URLSearchParams(window.location.search).get("google");
        const notices = { cancelled: "已取消 Google 驗證，可再試一次。", denied: "這個 Google 帳號未獲准觀看，請切換獲准的帳號。", failed: "Google 驗證未完成，請稍後再試。" };
        if (notices[outcome as keyof typeof notices]) message("shareError", notices[outcome as keyof typeof notices]);
        $(requirements.google_required && !requirements.google_authorized ? "shareGoogleLogin" : "shareGuestPassword").focus();
      }
    } catch (error: unknown) {
      if (scope === generation) stopPlayback((error as Error).message);
    }
  }
  video.disablePictureInPicture = true;
  video.disableRemotePlayback = true;
  $("shareUnlockForm").addEventListener("submit", unlock);
  $("shareGoogleLogin").addEventListener("click", startGoogle);
  $("shareRetry").addEventListener("click", initialize);
  $("shareFolderRefresh").addEventListener("click", refreshFolder);
  $("shareListToggle").addEventListener("click", () => {
    setListExpanded(!listExpanded);
    if (listExpanded) {
      setShareDock(false, dockTab, false);
      toggleShareActions(false, false);
      $("shareSidebarToggle").focus({ preventScroll: true });
    }
  });
  $("shareSidebarToggle").addEventListener("click", () => {
    if (listViewport?.matches) setListExpanded(false);
    else { sidebarCollapsed = !sidebarCollapsed; syncListDisclosure(); }
  });
  $("shareAskToggleButton").addEventListener("click", () => setShareDock(!dockOpen || dockTab !== "ask", "ask"));
  $("shareCaptionSettingsButton").addEventListener("click", () => setShareDock(!dockOpen || dockTab !== "style", "style"));
  $("shareChaptersButton").addEventListener("click", () => setShareDock(!dockOpen || dockTab !== "chapters", "chapters"));
  $("shareDockClose").addEventListener("click", () => setShareDock(false));
  for (const [tab, id] of dockTools) {
    $(id).addEventListener("click", () => setShareDock(true, tab, false));
    $(id).addEventListener("keydown", (event) => {
      if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
      const tabs = dockTools.map(([, id]) => $(id)).filter((button) => !button.hidden);
      if (!tabs.length) return;
      const index = event.key === "Home" ? 0 : event.key === "End" ? tabs.length - 1
        : (tabs.indexOf($(id)) + (event.key === "ArrowRight" ? 1 : -1) + tabs.length) % tabs.length;
      event.preventDefault();
      setShareDock(true, dockTools.find(([, id]) => id === tabs[index]!.id)![0], false);
      tabs[index].focus({ preventScroll: true });
    });
  }
  $("shareMoreActionsButton").addEventListener("click", () => toggleShareActions($("shareActionsMenu").hidden as boolean));
  document.addEventListener("click", (event) => {
    if (!$("shareActionsWrap").contains(event.target as Node)) toggleShareActions(false, false);
    if (listViewport?.matches && listExpanded && !$("shareFolder").contains(event.target as Node)
      && !$("shareListToggle").contains(event.target as Node)) setListExpanded(false);
    if (dockOpen && window.innerWidth <= 1180 && !$("shareDock").contains(event.target as Node)
      && !$("shareAskToggleButton").contains(event.target as Node) && !$("shareCaptionSettingsButton").contains(event.target as Node)
      && !$("shareChaptersButton").contains(event.target as Node)) setShareDock(false, dockTab, false);
  });
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || event.defaultPrevented || event.isComposing) return;
    if (!$("shareActionsMenu").hidden) toggleShareActions(false);
    else if (dockOpen) setShareDock(false);
    else if (listViewport?.matches && listExpanded) setListExpanded(false);
    else return;
    event.preventDefault();
  });
  if (listViewport?.addEventListener) listViewport.addEventListener("change", syncListDisclosure);
  else window.addEventListener("resize", syncListDisclosure);
  $("shareFullscreen").addEventListener("click", toggleFullscreen);
  $("sharePlayPause").addEventListener("click", viewingAction(togglePlayback));
  $("shareSeekBack").addEventListener("click", viewingAction(() => seekBy(-10)));
  $("shareSeekForward").addEventListener("click", viewingAction(() => seekBy(10)));
  $("shareSpeed").addEventListener("change", viewingAction(() => { video.playbackRate = Math.max(0.25, Math.min(3, Number($<HTMLSelectElement>("shareSpeed").value) || 1)); }));
  $("shareMute").addEventListener("click", viewingAction(() => { video.muted = !video.muted; }));
  $("shareVolume").addEventListener("input", viewingAction(() => { video.volume = Math.max(0, Math.min(1, Number($<HTMLInputElement>("shareVolume").value) / 100 || 0)); video.muted = video.volume === 0; }));
  $("shareLoop").addEventListener("change", viewingAction(() => { video.loop = $<HTMLInputElement>("shareLoop").checked; }));
  $("shareTheater").addEventListener("click", viewingAction(toggleTheater));
  $("shareCaptions").addEventListener("change", viewingAction(chooseCaptions));
  document.querySelectorAll<HTMLElement>("[data-share-caption-mode]").forEach((button) => {
    button.addEventListener("click", viewingAction(() => updateCaptionOverrides({ caption_mode: button.dataset.shareCaptionMode })));
  });
  $("shareCaptionFormatButton").addEventListener("click", viewingAction(() => {
    updateCaptionOverrides({ caption_format: $<HTMLSelectElement>("shareCaptionFormat").value === "ass" ? "vtt" : "ass" });
  }));
  $("shareCaptionFormat").addEventListener("change", viewingAction(() => updateCaptionOverrides({ caption_format: $<HTMLSelectElement>("shareCaptionFormat").value })));
  $("shareResetSettings").addEventListener("click", viewingAction(resetCaptionSettings));
  $("shareSnapshot").addEventListener("click", captureSnapshot);
  $("shareAskForm").addEventListener("submit", submitAsk);
  $("shareAskStop").addEventListener("click", () => { stopAsk(); });
  $("shareAskClear").addEventListener("click", () => { clearAskHistory(); });
  $("shareAskCapture").addEventListener("click", () => {
    if (!shareAi?.vision_available || !active) return;
    if (!pinAskFrame()) {
      message("shareAskNotice", "目前無法擷取畫面，請確認影片已載入後再試。");
      return;
    }
    $<HTMLInputElement>("shareAskIncludeFrame").checked = true;
    updateAskTime();
    syncAskFramePreview(true);
    message("shareAskNotice", "已固定目前畫面與時間，送出提問時會附上這張畫面。");
  });
  $("shareAskFrameRemove").addEventListener("click", () => {
    $<HTMLInputElement>("shareAskIncludeFrame").checked = false;
    clearSnapshot();
    updateAskTime();
    syncAskFramePreview(true);
    message("shareAskNotice", "已移除畫面附件，這次提問只使用逐字稿與時間。");
  });
  $("shareAskSuggestions").addEventListener("click", (event) => {
    const button = (event.target as HTMLElement).closest<HTMLButtonElement>("button[data-question]");
    if (!button || button.disabled || askBusy || askBlocked) return;
    $<HTMLTextAreaElement>("shareAskQuestion").value = button.dataset.question!;
    requestAskSubmit();
  });
  $("shareAskQuestion").addEventListener("keydown", (event) => {
    if (event.isComposing || event.keyCode === 229) return;
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault();
      requestAskSubmit();
      return;
    }
    if (event.key === "Escape") {
      event.preventDefault();
      if (askBusy) stopAsk();
      else {
        $<HTMLTextAreaElement>("shareAskQuestion").value = "";
        askPromptIndex = -1;
      }
      return;
    }
    if (event.key === "ArrowUp" && !event.shiftKey && !event.altKey && !event.ctrlKey
      && !event.metaKey && caretCanMove($<HTMLTextAreaElement>("shareAskQuestion"))) {
      event.preventDefault();
      recallPrompt(-1);
      return;
    }
    if (event.key === "ArrowDown" && !event.shiftKey && !event.altKey && !event.ctrlKey
      && !event.metaKey && caretCanMove($<HTMLTextAreaElement>("shareAskQuestion"))) {
      event.preventDefault();
      recallPrompt(1);
    }
  });
  $("shareAskQuestion").addEventListener("input", () => { askPromptIndex = -1; });
  video.addEventListener("loadeddata", syncFolderVideoUrl);
  video.addEventListener("canplay", syncFolderVideoUrl);
  ["loadedmetadata", "timeupdate", "seeking", "seeked", "emptied"].forEach((event) => {
    video.addEventListener(event, updateAskTime);
  });
  video.addEventListener("timeupdate", () => syncAskFramePreview(false));
  ["loadedmetadata", "loadeddata", "seeked", "emptied"].forEach((event) => {
    video.addEventListener(event, () => syncAskFramePreview(true));
  });
  $("shareAskIncludeFrame").addEventListener("change", () => {
    updateAskTime();
    syncAskFramePreview(true);
    message("shareAskNotice", $<HTMLInputElement>("shareAskIncludeFrame").checked
      ? "送出時會附上固定截圖，或自動擷取目前畫面與時間。"
      : "這次只使用逐字稿與時間，不附上畫面。");
  });
  $("shareSaveSnapshot").addEventListener("click", saveSnapshot);
  $("shareClearSnapshot").addEventListener("click", () => { clearSnapshot(); syncAskFramePreview(true); message("sharePlayerMessage", "截圖已清除。"); });
  ["play", "pause", "ratechange", "volumechange", "loadedmetadata", "loadeddata", "seeking", "seeked", "emptied", "ended"].forEach((event) => video.addEventListener(event, syncPlaybackControls));
  document.addEventListener("fullscreenchange", syncPlaybackControls);
  document.addEventListener("keydown", viewingAction((event: KeyboardEvent) => {
    if (event.defaultPrevented || event.isComposing || event.altKey || event.ctrlKey || event.metaKey || (event.target as HTMLElement)?.isContentEditable || (event.target as HTMLElement)?.closest?.("input, textarea, select, button, summary, [contenteditable]")) return;
    const key = event.key.toLowerCase();
    if (![" ", "arrowleft", "arrowright", "j", "k", "l", "m", "c", "f", "t", ",", "."].includes(key) && !/^[0-9]$/.test(key)) return;
    event.preventDefault();
    if (key === " " || key === "k") return togglePlayback();
    if (key === "arrowleft" || key === "arrowright" || key === "j" || key === "l") seekBy(key === "arrowleft" || key === "j" ? -10 : 10);
    else if (/^[0-9]$/.test(key) && Number.isFinite(video.duration)) video.currentTime = video.duration * Number(key) / 10;
    else if (key === "m") video.muted = !video.muted;
    else if (key === "c" && captionEngine) { $<HTMLSelectElement>("shareCaptions").value = $<HTMLSelectElement>("shareCaptions").value === "none" ? lastCaption : "none"; chooseCaptions(); }
    else if (key === "f") return toggleFullscreen();
    else if (key === "t") toggleTheater();
    else if (key === "," || key === ".") video.playbackRate = Math.max(0.25, Math.min(3, video.playbackRate + (key === "." ? 0.25 : -0.25)));
  }));
  video.addEventListener("play", () => { if (!checkExpiry()) video.pause(); });
  video.addEventListener("timeupdate", () => { checkExpiry(); queueProgress(); });
  video.addEventListener("pause", () => queueProgress(true));
  video.addEventListener("seeked", () => queueProgress(true));
  video.addEventListener("ended", () => queueProgress(true));
  video.addEventListener("enterpictureinpicture", () => { if (document.exitPictureInPicture) document.exitPictureInPicture().catch(() => {}); });
  document.addEventListener("visibilitychange", () => { if (!document.hidden && checkExpiry()) checkStatus(); });
  window.addEventListener("pagehide", () => { saveProgress(true); suspended = true; reset(); });
  window.addEventListener("pageshow", (event) => { if (event.persisted || suspended) initialize(); });
  syncPlaybackControls();
  initialize();
  showViewerAccount();
})();
