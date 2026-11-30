/**
 * Ask AI domain store (W10, 計畫 P6-8/P6-9, §5.2).
 *
 * Owns the workspace member's Ask conversation. Isolation (Q04/X10) works on
 * three axes exactly like legacy state (app.ts:710-718): the video id, a
 * generation counter (`chatToken`) bumped on every deliberate invalidation,
 * and the conversation generation itself. Every async write-back re-checks its
 * token + video before touching state, so a late answer can never land in
 * another video's panel — or resurrect a cleared conversation (Q05).
 *
 * Cancellation is server-side (X11): stopping marks the generation invalid
 * *and* POSTs the legacy cancel endpoint; aborting the fetch alone is never
 * treated as a stop. Questions/history/token counts are never persisted
 * (X16) and an identity boundary (logout/401/share hand-off) wipes everything
 * in flight (Q12).
 */
import { computed, ref, watch, type ComputedRef, type Ref } from "vue";
import { defineStore } from "pinia";
import { createWorkspaceClient, type WorkspaceAskApi, type AskQuestionInput } from "../api/clients/workspace";
import { isApiError } from "../api/errors";
import type {
  AskChatContextInfo,
  AskChatMessageInfo,
  AskResponseInfo,
} from "../api/types";
import { copyAnswerContent } from "../features/ask/askClipboard";
import { ASK_MESSAGES, timeBadgeText, timeBadgeTitle } from "../features/ask/askCopy";
import type {
  AskFrameSnapshot,
  AskMessageView,
  AskPlayerFrameSource,
  AskVideoScope,
} from "../features/ask/types";
import { useCaptionsStore } from "./captions";
import { useSessionStore } from "./session";
import { useToast } from "../composables/useToast";

export type AskNotifier = (kind: "success" | "error", message: string) => void;

/** app.ts:3534-3537 `chatModelLine` — model name only, never usage counts. */
export function chatModelLine(modelId: string | null | undefined): string {
  return String(modelId ?? "").trim();
}

function emptyContext(): AskChatContextInfo {
  return { snapshotTimeMs: null, frameStatus: "", frameAttachment: false, frameThumbnail: "" };
}

/** app.ts:3856-3862 `newGenerationId` — the request/generation dedupe id (Q08). */
export function newGenerationId(): string {
  try {
    if (window.crypto?.randomUUID) return window.crypto.randomUUID();
  } catch { /* fall through to a manual identifier */ }
  const hex = (): string => Math.floor(Math.random() * 0x10000).toString(16).padStart(4, "0");
  return `${hex()}${hex()}-${hex()}-4${hex().slice(1)}-a${hex().slice(1)}-${hex()}${hex()}${hex()}`;
}

/** The saved user turn, wire keys verbatim (app.ts:3790). */
function userWire(content: string, context: AskChatContextInfo): Record<string, unknown> {
  return {
    role: "user",
    content,
    sources: [],
    web_sources: [],
    context: {
      snapshot_time_ms: context.snapshotTimeMs ?? 0,
      frame_attachment: context.frameAttachment,
      frame_thumbnail: context.frameThumbnail,
      frame_status: context.frameStatus,
    },
  };
}

/** The saved assistant turn, wire keys verbatim (app.ts:3791-3794). */
function assistantWire(content: string, result: AskResponseInfo): Record<string, unknown> {
  const metadata: Record<string, unknown> = {};
  if (result.raw.model !== null) metadata.model = result.raw.model;
  if (result.raw.usage !== null) metadata.usage = result.raw.usage;
  return {
    role: "assistant",
    content,
    sources: [...result.raw.sources],
    web_sources: [...result.raw.webSources],
    context: result.raw.context ?? undefined,
    metadata,
  };
}

/**
 * The frozen 8 MiB request cap (contract.md §1.1) bounds how much history one
 * question may carry; when the conversation plus a captured frame would not
 * fit, the OLDEST turns drop whole — the newest context always travels.
 */
export function askHistoryWithinBodyLimit(
  turns: readonly Record<string, unknown>[],
  budgetChars: number,
): Record<string, unknown>[] {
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

/** A saved turn rendered like `addChatMessage` (app.ts:3593-3688). */
function historyView(message: AskChatMessageInfo, id: string): AskMessageView {
  return {
    id,
    role: message.role === "assistant" ? "assistant" : "user",
    content: message.content,
    context: message.context,
    notice: "",
    retryQuestion: "",
    sources: message.sources,
    webSources: message.webSources,
    modelId: chatModelLine(message.metadata.model?.modelId),
    pending: false,
  };
}

export const useAskStore = defineStore("ask", () => {
  let client: WorkspaceAskApi | null = null;
  let notifier: AskNotifier | null = null;
  let nextMessageId = 1;

  function api(): WorkspaceAskApi {
    return (client ??= createWorkspaceClient());
  }

  function setClient(next: WorkspaceAskApi | null): void {
    client = next;
  }

  function setNotifier(next: AskNotifier | null): void {
    notifier = next;
  }

  function notify(kind: "success" | "error", message: string): void {
    if (notifier) notifier(kind, message);
    else useToast().show(kind, message);
  }

  function failureMessage(cause: unknown): string {
    if (isApiError(cause)) return cause.message;
    return cause instanceof Error && cause.message ? cause.message : String(cause);
  }

  /* ── scope (L07/X10/Q04) ──────────────────────────────────────────────── */

  const videoId = ref("");
  const durationMs = ref(0);
  const videoHasMedia = ref(false);
  /** Bumped on every switch/stop/clear/identity change — legacy `chatToken`. */
  let generation = 0;

  function isCurrent(token: number, forVideoId: string): boolean {
    return token === generation && videoId.value === forVideoId;
  }

  /* ── conversation ─────────────────────────────────────────────────────── */

  const messages: Ref<AskMessageView[]> = ref([]);
  /** Saved turns only — the `history` payload and prompt recall source. */
  const history: Ref<AskChatMessageInfo[]> = ref([]);
  /** "idle" until the first load resolves: a failed load is never "empty". */
  const historyState: Ref<"idle" | "loaded" | "failed"> = ref("idle");
  const activeGenerationId: Ref<string | null> = ref(null);
  const generating: ComputedRef<boolean> = computed(() => activeGenerationId.value !== null);
  const hasExchange: ComputedRef<boolean> = computed(() => messages.value.length > 0);

  const captions = useCaptionsStore();
  const session = useSessionStore();
  const hasTranscript: ComputedRef<boolean> = computed(() => captions.segments.length > 0);

  /** Legacy `promptHistory()` (app.ts:3817-3822): saved questions, oldest first. */
  const promptHistory: ComputedRef<string[]> = computed(() =>
    history.value
      .filter((message) => message.role === "user" && message.content)
      .map((message) => message.content));

  const promptIndex = ref(-1);
  const promptDraft = ref("");
  /** The unsent question text — survives closing the panel (legacy textarea). */
  const compose = ref("");

  function appendView(view: AskMessageView): void {
    messages.value = [...messages.value, view];
  }

  function replaceView(viewId: string, patch: Partial<AskMessageView>): void {
    messages.value = messages.value.map((item) => (item.id === viewId ? { ...item, ...patch } : item));
  }

  function removeView(viewId: string): void {
    messages.value = messages.value.filter((item) => item.id !== viewId);
  }

  function viewContext(viewId: string): AskChatContextInfo {
    return messages.value.find((item) => item.id === viewId)?.context ?? emptyContext();
  }

  function newViewId(): string {
    return `ask-message-${nextMessageId++}`;
  }

  /* ── frame / moment state (X22/Q06, app.ts:4312-4395) ─────────────────── */

  const snapshot: Ref<AskFrameSnapshot | null> = ref(null);
  const fixedTimeMs: Ref<number | null> = ref(null);
  const fixedTimeVideoId = ref("");
  const includeFrameChoice = ref<boolean | null>(null);
  const webSearch = ref(false);
  /** timeupdate mirror for the badge; capture reads the player directly. */
  const playheadMs = ref(0);

  let frameSource: AskPlayerFrameSource | null = null;
  let seekHandler: ((milliseconds: number) => void) | null = null;

  interface ActiveFramePreview {
    viewId: string;
    frameStatus: string;
    controller: AbortController | null;
  }

  let activeFramePreview: ActiveFramePreview | null = null;
  let pendingViewId: string | null = null;

  function setFrameSource(next: AskPlayerFrameSource | null): void {
    frameSource = next;
  }

  function setSeekHandler(next: ((milliseconds: number) => void) | null): void {
    seekHandler = next;
  }

  /** Source links/timestamp buttons jump through PlayerShell (app.ts:3256). */
  function seekToMs(milliseconds: number): void {
    seekHandler?.(milliseconds);
  }

  function setPlayheadMs(milliseconds: number): void {
    playheadMs.value = milliseconds;
  }

  /** app.ts:4351-4354 — a snapshot belongs to the video it was taken on. */
  function currentSnapshot(): AskFrameSnapshot | null {
    const taken = snapshot.value;
    return taken && taken.videoId === videoId.value ? taken : null;
  }

  /** app.ts:4357-4363 — the moment the question refers to, when pinned. */
  function fixedTime(): number | null {
    const forVideoId = fixedTimeVideoId.value;
    if (!forVideoId || forVideoId !== videoId.value) return null;
    const timeMs = Number(fixedTimeMs.value);
    return Number.isFinite(timeMs) && timeMs >= 0 ? timeMs : null;
  }

  function livePlayheadMs(): number {
    return frameSource ? frameSource.playheadMs() : playheadMs.value;
  }

  /** app.ts:4373-4377 — fixed moment, else the live playhead at submit time. */
  function snapshotTimeMs(): number {
    const fixed = fixedTime();
    return fixed !== null ? fixed : livePlayheadMs();
  }

  const timeBadge = computed(() => {
    const fixed = fixedTime();
    const timeMs = fixed !== null ? fixed : playheadMs.value;
    return {
      text: timeBadgeText(fixed !== null, timeMs),
      title: timeBadgeTitle(fixed !== null),
      fixed: fixed !== null,
      fixedTimeMs: fixed,
    };
  });

  /**
   * app.ts:4312-4340 `captureFrame({ pin: true })` + the button notice
   * (app.ts:6431-6433): capture atomically, then pin moment and image.
   */
  function capturePinnedFrame(): void {
    const source = frameSource;
    if (!source) throw new Error(ASK_MESSAGES.frameNotReady);
    const taken = source.capture();
    snapshot.value = taken;
    // The moment is fixed on its own: removing the picture later does not
    // move the time (app.ts:4331-4335).
    fixedTimeMs.value = taken.timeMs;
    fixedTimeVideoId.value = taken.videoId;
    includeFrame.value = true;
    notify("success", ASK_MESSAGES.captured(timeBadgeText(true, taken.timeMs)));
  }

  /** app.ts:4343-4348 — drop the picture; the fixed moment survives. */
  function clearSnapshot(): void {
    snapshot.value = null;
    includeFrame.value = false;
  }

  /** app.ts:4365-4371 — release the moment; the context follows playback. */
  function clearFixedTime(): void {
    fixedTimeMs.value = null;
    fixedTimeVideoId.value = "";
    snapshot.value = null;
  }

  /* ── capabilities (app.ts:2109-2123) ──────────────────────────────────── */

  const visionAvailable: ComputedRef<boolean> = computed(() =>
    Boolean(session.capabilities?.visionAvailable));
  const frameControlDisabled: ComputedRef<boolean> = computed(() =>
    !visionAvailable.value || !videoHasMedia.value);
  // Configuration can arrive after the video. An explicit choice lasts until
  // the next video opens.
  const includeFrame = computed({
    get: () => includeFrameChoice.value ?? !frameControlDisabled.value,
    set: (value: boolean) => { includeFrameChoice.value = value; },
  });
  /** app.ts:2109 `web_search_available ?? google_search_available` (both keys
   * ship together from /api/config, so the decoded form reads as OR). */
  const webSearchAvailable: ComputedRef<boolean> = computed(() =>
    Boolean(session.capabilities?.webSearchAvailable || session.capabilities?.googleSearchAvailable));
  const webSearchLabel: ComputedRef<string | null> = computed(() => session.capabilities?.searchLabel ?? null);

  /* ── history load / clear (app.ts:5799-5847) ──────────────────────────── */

  async function loadHistory(): Promise<void> {
    const forVideoId = videoId.value;
    if (!forVideoId) return;
    const token = generation;
    try {
      const result = await api().getChat(forVideoId);
      if (!isCurrent(token, forVideoId)) return;
      history.value = result.messages;
      messages.value = result.messages.map((message) => historyView(message, newViewId()));
      historyState.value = "loaded";
    } catch {
      if (!isCurrent(token, forVideoId)) return;
      // A failed load is not an empty conversation, and it must not look like
      // one (app.ts:5812-5817).
      history.value = [];
      messages.value = [];
      historyState.value = "failed";
    }
  }

  /** app.ts:5831-5847 `clearChatHistory` — server first, panel second (Q05). */
  async function clearConversation(): Promise<boolean> {
    const forVideoId = videoId.value;
    if (activeGenerationId.value) await stopGeneration();
    if (!forVideoId) return false;
    try {
      await api().deleteChat(forVideoId);
    } catch (cause) {
      // A failed delete never looks like a conversation that is really gone.
      notify("error", ASK_MESSAGES.clearFailed(failureMessage(cause)));
      return false;
    }
    history.value = [];
    generation += 1; // a late answer must not bring the cleared turns back
    messages.value = [];
    historyState.value = "loaded";
    promptIndex.value = -1;
    promptDraft.value = "";
    compose.value = "";
    return true;
  }

  /* ── prompt recall (app.ts:3817-3854) ─────────────────────────────────── */

  /**
   * Walk saved questions through `compose` (app.ts:3840-3855 `recallPrompt`).
   * The caller restores the caret after applying the new text.
   */
  function recallPrompt(direction: number): void {
    const list = promptHistory.value;
    if (!list.length) return;
    if (promptIndex.value === -1) promptDraft.value = compose.value;
    let index = promptIndex.value === -1
      ? (direction < 0 ? list.length - 1 : list.length)
      : promptIndex.value + direction;
    if (index < 0) index = 0;
    if (index >= list.length) {
      promptIndex.value = -1;
      compose.value = promptDraft.value;
      return;
    }
    promptIndex.value = index;
    compose.value = list[index];
  }

  /** app.ts:6465-6467 — typing resets the walk. */
  function resetPromptWalk(): void {
    promptIndex.value = -1;
  }

  /* ── stop (X11, app.ts:3894-3941) ─────────────────────────────────────── */

  async function stopGeneration(): Promise<void> {
    const generationId = activeGenerationId.value;
    if (!generationId) return;
    const preview = activeFramePreview;
    const capturing = preview?.frameStatus === "capturing";
    if (preview) {
      preview.controller?.abort();
      replaceView(preview.viewId, {
        context: {
          ...viewContext(preview.viewId),
          frameStatus: capturing ? "capture_cancelled" : "unconfirmed",
        },
      });
      activeFramePreview = null;
    }
    activeGenerationId.value = null;
    generation += 1; // the running answer must not be rendered any more
    if (pendingViewId) {
      removeView(pendingViewId);
      pendingViewId = null;
    }
    if (capturing) {
      // Nothing was sent yet, so there is no provider run to cancel.
      notify("success", ASK_MESSAGES.captureCancelled);
      return;
    }
    try {
      // X11: the server-side cancel endpoint — an aborted fetch is not a stop.
      await api().cancelGeneration(generationId);
      notify("success", ASK_MESSAGES.stopped);
    } catch (cause) {
      notify("error", failureMessage(cause));
    }
  }

  /* ── ask (app.ts:3704-3815 `askQuestion`) ─────────────────────────────── */

  async function ask(rawQuestion: string): Promise<boolean> {
    const normalized = String(rawQuestion ?? "").trim();
    if (!normalized || !videoId.value) return false;
    // One generation per video at a time. A second question waits instead of
    // overwriting the running one (app.ts:3707-3711), so 送出只一次 (Q08).
    if (activeGenerationId.value) {
      notify("error", ASK_MESSAGES.generating);
      return false;
    }
    const includeFrameNow = includeFrame.value && !frameControlDisabled.value;
    const googleSearchNow = webSearch.value && webSearchAvailable.value;
    if (!hasTranscript.value && !includeFrameNow && !googleSearchNow) {
      notify("error", ASK_MESSAGES.needTranscript);
      return false;
    }
    const forVideoId = videoId.value;
    const token = ++generation;
    const generationId = newGenerationId();
    activeGenerationId.value = generationId;
    const questionView: AskMessageView = {
      id: newViewId(),
      role: "user",
      content: normalized,
      context: { ...emptyContext(), snapshotTimeMs: snapshotTimeMs(), frameStatus: includeFrameNow ? "capturing" : "" },
      notice: "",
      retryQuestion: "",
      sources: [],
      webSources: [],
      modelId: "",
      pending: false,
    };
    appendView(questionView);
    const pendingView: AskMessageView = {
      id: newViewId(),
      role: "assistant",
      content: "",
      context: emptyContext(),
      notice: "",
      retryQuestion: "",
      sources: [],
      webSources: [],
      modelId: "",
      // V03/§1.4.9: waiting renders the animation only — never text.
      pending: true,
    };
    appendView(pendingView);
    pendingViewId = pendingView.id;
    let frameDataUrl = "";
    let snapshotTimeValue = snapshotTimeMs();
    const frameController = includeFrameNow ? new AbortController() : null;
    let questionContext: AskChatContextInfo = {
      ...emptyContext(),
      snapshotTimeMs: snapshotTimeValue,
      frameStatus: includeFrameNow ? "capturing" : "",
    };
    replaceView(questionView.id, { context: questionContext });
    activeFramePreview = includeFrameNow
      ? { viewId: questionView.id, frameStatus: questionContext.frameStatus, controller: frameController }
      : null;
    try {
      if (includeFrameNow) {
        try {
          let taken = currentSnapshot();
          if (!taken) {
            const source = frameSource;
            if (!source) throw new Error(ASK_MESSAGES.frameNotReady);
            if (!source.isReady()) await source.waitForFrame(frameController!.signal);
            if (!isCurrent(token, forVideoId)) return false;
            taken = source.capture();
          }
          frameDataUrl = taken.dataUrl;
          snapshotTimeValue = taken.timeMs;
        } catch {
          if (!isCurrent(token, forVideoId)) return false;
          questionContext = { ...questionContext, frameStatus: "capture_failed" };
          replaceView(questionView.id, { context: questionContext });
          throw new Error(ASK_MESSAGES.captureFailed);
        }
      }
      questionContext = {
        ...emptyContext(),
        snapshotTimeMs: snapshotTimeValue,
        frameAttachment: Boolean(frameDataUrl),
        frameThumbnail: frameDataUrl,
        frameStatus: frameDataUrl ? "pending" : "",
      };
      replaceView(questionView.id, { context: questionContext });
      activeFramePreview = frameDataUrl
        ? { viewId: questionView.id, frameStatus: questionContext.frameStatus, controller: frameController }
        : null;
      const request: AskQuestionInput = {
        question: normalized,
        frameDataUrl,
        googleSearch: googleSearchNow,
        // The moment the context belongs to, not wherever playback reached.
        snapshotTimeMs: snapshotTimeValue,
        // The whole saved conversation is context for follow-ups; the frozen
        // request cap trims oldest-first only when the frame leaves no room.
        history: askHistoryWithinBodyLimit(
          history.value.map((message) => message.wire),
          frameDataUrl ? 300_000 : 1_200_000,
        ),
        generationId,
      };
      const result = await api().askVideo(forVideoId, request);
      if (pendingViewId === pendingView.id) pendingViewId = null;
      removeView(pendingView.id);
      if (!isCurrent(token, forVideoId) || result.cancelled) return false;
      const saved = result.messages;
      const confirmedUser = saved.find((message) => message.role === "user") ?? null;
      // Legacy reads the saved user turn's context first, then the response's
      // (app.ts:3776): only an actually-present context counts.
      const confirmedContext: AskChatContextInfo =
        (confirmedUser && confirmedUser.wire.context ? confirmedUser.context : null)
        ?? (result.raw.context ? result.context : null)
        ?? emptyContext();
      questionContext = {
        ...questionContext,
        ...confirmedContext,
        frameThumbnail: confirmedContext.frameThumbnail || frameDataUrl,
        frameStatus: confirmedContext.frameStatus || (frameDataUrl ? "unconfirmed" : questionContext.frameStatus),
      };
      replaceView(questionView.id, { context: questionContext });
      appendView({
        id: newViewId(),
        role: "assistant",
        content: result.answer || ASK_MESSAGES.noContent,
        context: result.context,
        notice: result.notice,
        retryQuestion: "",
        sources: result.sources,
        webSources: result.webSources,
        modelId: chatModelLine(result.model?.modelId),
        pending: false,
      });
      if (saved.length) {
        history.value = [...history.value, ...saved];
      } else {
        history.value = [
          ...history.value,
          decodeSynthesisedTurn(userWire(normalized, questionContext)),
          decodeSynthesisedTurn(assistantWire(result.answer, result)),
        ];
      }
      return true;
    } catch (cause) {
      if (pendingViewId === pendingView.id) pendingViewId = null;
      removeView(pendingView.id);
      if (!isCurrent(token, forVideoId)) return false;
      // The question stays on screen, so a failure can be tried again without
      // typing it a second time (app.ts:3797-3805).
      appendView({
        id: newViewId(),
        role: "assistant",
        content: failureMessage(cause),
        context: emptyContext(),
        notice: ASK_MESSAGES.failedNotice,
        retryQuestion: normalized,
        sources: [],
        webSources: [],
        modelId: "",
        pending: false,
      });
      return false;
    } finally {
      frameController?.abort();
      if (questionContext.frameStatus === "pending") {
        questionContext = { ...questionContext, frameStatus: "unconfirmed" };
        if (isCurrent(token, forVideoId)) {
          replaceView(questionView.id, { context: questionContext });
        }
      }
      if (activeGenerationId.value === generationId) {
        activeGenerationId.value = null;
        activeFramePreview = null;
      }
    }
  }

  /* ── answer copy (app.ts:3539-3572 `copyChatMessage`) ─────────────────── */

  /** Returns true when the caller may flip the button to 已複製 (app.ts:3552). */
  async function copyMessage(message: AskMessageView): Promise<boolean> {
    const outcome = await copyAnswerContent(message.content);
    if (outcome === "copied") {
      notify("success", ASK_MESSAGES.copied);
      return true;
    }
    if (outcome === "copied-plain") {
      notify("success", ASK_MESSAGES.copiedPlain);
      return false;
    }
    notify("error", ASK_MESSAGES.copyDenied);
    return false;
  }

  /* ── video scope (app.ts:2010-2076 `openVideo`) ───────────────────────── */

  function attach(detail: AskVideoScope | null): void {
    const previousVideoId = videoId.value;
    const nextVideoId = detail?.id ?? "";
    if (nextVideoId === previousVideoId) {
      // Re-selecting the same video keeps its conversation (app.ts:2008-2012).
      if (detail) {
        durationMs.value = detail.durationMs;
        videoHasMedia.value = detail.hasMedia;
      }
      return;
    }
    // Stopping generation clears the panel first; the cancel call must not
    // delay the switch itself (app.ts:2018-2020).
    if (activeGenerationId.value && previousVideoId && previousVideoId !== nextVideoId) {
      void stopGeneration();
    }
    generation += 1; // a late answer must never land in another video's panel
    videoId.value = nextVideoId;
    durationMs.value = detail?.durationMs ?? 0;
    videoHasMedia.value = detail?.hasMedia ?? false;
    messages.value = [];
    history.value = [];
    historyState.value = "idle";
    pendingViewId = null;
    activeFramePreview = null;
    // A snapshot belongs to the video it was taken on (app.ts:2074-2076).
    snapshot.value = null;
    fixedTimeMs.value = null;
    fixedTimeVideoId.value = "";
    promptIndex.value = -1;
    promptDraft.value = "";
    compose.value = "";
    // app.ts:2121 — the auto-frame toggle re-arms per video from capability.
    includeFrameChoice.value = null;
  }

  function detach(): void {
    attach(null);
  }

  /* ── identity boundary (Q12) ──────────────────────────────────────────── */

  function resetIdentity(): void {
    generation += 1;
    activeGenerationId.value = null;
    activeFramePreview = null;
    pendingViewId = null;
    messages.value = [];
    history.value = [];
    historyState.value = "idle";
    snapshot.value = null;
    fixedTimeMs.value = null;
    fixedTimeVideoId.value = "";
    promptIndex.value = -1;
    promptDraft.value = "";
    compose.value = "";
    videoId.value = "";
    durationMs.value = 0;
    videoHasMedia.value = false;
    includeFrameChoice.value = null;
    webSearch.value = false;
  }

  // Q12: logout/401 clears the identity — in-flight turns must not leak into
  // the next identity (5.2 "登出／401 清除").
  watch(
    () => session.info,
    (info) => {
      if (!info || info.authenticated !== true) resetIdentity();
    },
  );

  return {
    setClient,
    setNotifier,
    videoId,
    durationMs,
    messages,
    history,
    historyState,
    activeGenerationId,
    generating,
    hasExchange,
    hasTranscript,
    promptIndex,
    compose,
    snapshot,
    includeFrame,
    webSearch,
    playheadMs,
    timeBadge,
    visionAvailable,
    frameControlDisabled,
    webSearchAvailable,
    webSearchLabel,
    setFrameSource,
    setSeekHandler,
    seekToMs,
    setPlayheadMs,
    currentSnapshot,
    fixedTime,
    snapshotTimeMs,
    capturePinnedFrame,
    clearSnapshot,
    clearFixedTime,
    loadHistory,
    clearConversation,
    recallPrompt,
    resetPromptWalk,
    copyMessage,
    stopGeneration,
    ask,
    attach,
    detach,
    resetIdentity,
  };
});

/** Wrap a synthesised wire turn back into the saved model (app.ts:3788-3794). */
function decodeSynthesisedTurn(wire: Record<string, unknown>): AskChatMessageInfo {
  return {
    role: String(wire.role ?? ""),
    content: String(wire.content ?? ""),
    sources: [],
    webSources: [],
    context: emptyContext(),
    metadata: { model: null, usage: null },
    wire,
  };
}
