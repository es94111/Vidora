/**
 * SharePage Ask AI state (S08/S11/S13, Q01-Q12 — share.ts:1573-2141).
 *
 * The viewer conversation model, ported from the legacy guest panel with its
 * exact turn/isolation semantics:
 * - the four generic starters never call the AI; a chip sends its question
 *   directly, exactly once (Q01, share.ts:2263-2268);
 * - every request carries a client-generated `request_id` and the last ten
 *   saved turns as `history` (share.ts:2037-2044); duplicates (409) keep the
 *   server's dedup contract (Q08) and are never auto-retried;
 * - stop = the server-side cancel endpoint plus a sequence bump, so a late
 *   response can never repaint the conversation (X11/Q03); clearing mid-
 *   generation fires the same cancel (share.ts:1896-1903);
 * - results are written back only while the page generation, the request
 *   sequence and the selected video are still live (X10/Q04/Q05/Q12: a stale
 *   answer never lands in another video's, another share's, or a cleared
 *   conversation — share.ts:2052, :2113);
 * - waiting is animation-only (V03), answers keep the model name and never
 *   show usage counts (V03), quota copy is the legacy line verbatim (Q07).
 */
import { computed, ref, type ComputedRef, type Ref } from "vue";
import type {
  ShareAskPrompt,
  ShareAskPromptTurn,
  ShareAskResult,
  ShareViewerAiInfo,
  ShareViewerAskMemory,
  ShareViewerAskMessage,
  ShareViewerAskMetadata,
  ShareViewerAskSource,
  ShareViewerAskWebSource,
} from "../types";
import { caretCanMove } from "../../ask/askKeyboard";
import {
  askBlockingMessage,
  askDuplicateNotice,
  shareFailureMessage,
  shareFailureStatus,
} from "./shareErrors";
import { askTimeLabel, SHARE_VIEWER_COPY } from "./viewerCopy";

/** One rendered chat row (share.ts:1688-1693 ShareAskTurn). */
export interface ShareAskTurnView {
  role: "user" | "assistant";
  content: string;
  frameDataUrl: string | null;
  sources: ShareViewerAskSource[];
  webSources: ShareViewerAskWebSource[];
  metadata: ShareViewerAskMetadata;
  pending: boolean;
  /** A staged turn the server has not confirmed yet (share.ts:2035 `local`). */
  local: boolean;
}

/** The pinned-frame seam (snapshot.ts implements it; X22 atomic captures). */
export interface ShareAskFrameControl {
  /** share.ts:1725 — the pinned moment (null = live mode). */
  pinnedTimeMs(): number | null;
  /** share.ts:1845-1852 `pinAskFrame` — pin the current frame for the form. */
  pinFrame(): boolean;
  /** share.ts:1876-1893 `askFrame` — the frame this question would carry. */
  captureFrame(): { dataUrl: string; timeMs: number } | null;
  /** share.ts:1854-1857 `clearSnapshot`. */
  clearPinned(): void;
  /** share.ts:2003-2024 `syncAskFramePreview` result for the attachment. */
  previewDataUrl(): string | null;
  syncPreview(force?: boolean): void;
}

export interface ShareAskClient {
  ask(videoId: string | undefined, prompt: ShareAskPrompt, signal?: AbortSignal): Promise<ShareAskResult>;
  stopAsk(videoId: string | undefined, requestId: string, options?: { keepalive?: boolean }): Promise<{ cancelled: boolean }>;
  clearConversation(videoId: string | undefined): Promise<void>;
}

export interface ShareAskScope {
  generation: number;
  active: boolean;
  folderMode: boolean;
  /** Folder-mode selection; null while the viewer picked nothing yet. */
  selectedVideo: string | null;
  /** Endpoint scoping: folder selection, else undefined for single links. */
  videoId: string | undefined;
}

export interface ShareAskDeps {
  client: ShareAskClient;
  /** Live share scope; a change invalidates every in-flight request (X10/Q12). */
  scope(): ShareAskScope;
  frame: ShareAskFrameControl;
  /** Live playhead in ms (share.ts:2026). */
  playheadMs(): number;
  /** share.ts:2011 — frame capture availability (decoded frame, has size). */
  frameReady(): boolean;
  /** S05/Q12 — a dead share stops the whole page (share.ts:2125). */
  stopShare(reason: string): void;
  newRequestId(): string;
  clipboardWrite?(text: string): Promise<void>;
}

export interface ShareAskModel {
  turns: Ref<ShareAskTurnView[]>;
  compose: Ref<string>;
  includeFrame: Ref<boolean>;
  webSearch: Ref<boolean>;
  busy: ComputedRef<boolean>;
  blocked: Ref<string>;
  memory: Ref<ShareViewerAskMemory>;
  ai: ComputedRef<ShareViewerAiInfo | null>;
  noticeText: Ref<string>;
  framePreview: ComputedRef<string | null>;
  timeBadge: ComputedRef<{ text: string; title: string; pinned: boolean }>;
  quotaLine: ComputedRef<string>;
  webSearchAvailable: ComputedRef<boolean>;
  webSearchLabel: ComputedRef<string>;
  webSearchTitle: ComputedRef<string>;
  visionAvailable: ComputedRef<boolean>;
  includeFrameDisabled: ComputedRef<boolean>;
  includeFrameTitle: ComputedRef<string>;
  captureDisabled: ComputedRef<boolean>;
  clearDisabled: ComputedRef<boolean>;
  submitDisabled: ComputedRef<boolean>;
  hasExchange: ComputedRef<boolean>;
  applyAi(ai: ShareViewerAiInfo | null, syncHistory?: boolean): void;
  submit(question: string): Promise<void>;
  stop(): Promise<void>;
  clearHistory(): Promise<void>;
  clear(options?: { preserveFrameChoice?: boolean }): void;
  toggleIncludeFrame(): void;
  removeFrame(): void;
  capturePinnedFrame(): void;
  recallPrompt(direction: number, input: HTMLTextAreaElement | null): void;
  resetPromptWalk(input: HTMLTextAreaElement | null): void;
  canMoveCaret(input: HTMLTextAreaElement | null): boolean;
  copyTurn(turn: ShareAskTurnView): Promise<void>;
  /** Playhead-driven badge/preview refresh (share.ts:2298-2303). */
  tickTime(): void;
  tickPreview(force?: boolean): void;
}

/** share.ts:1664-1675 `normalizeAskMessages` on decoded turns. */
function turnsFromMessages(messages: ShareViewerAskMessage[]): ShareAskTurnView[] {
  return messages.map((entry) => ({
    role: entry.role,
    content: entry.content,
    frameDataUrl: null,
    sources: entry.sources,
    webSources: entry.webSources,
    metadata: entry.metadata,
    pending: false,
    local: false,
  }));
}

function turnsFromResponse(
  messages: ShareViewerAskMessage[],
  question: string,
  frameDataUrl: string | null,
): ShareAskTurnView[] {
  const result = turnsFromMessages(messages);
  for (let index = result.length - 1; index >= 0; index -= 1) {
    const turn = result[index];
    if (turn?.role === "user" && turn.content === question) {
      turn.frameDataUrl = frameDataUrl;
      return result;
    }
  }

  let insertionIndex = result.length;
  while (insertionIndex > 0 && result[insertionIndex - 1]?.role === "assistant") insertionIndex -= 1;
  result.splice(insertionIndex, 0, {
    role: "user",
    content: question,
    frameDataUrl,
    sources: [],
    webSources: [],
    metadata: { model: null },
    pending: false,
    local: false,
  });
  return result;
}

/** share.ts:1676-1679 `askPromptHistory`. */
function promptHistory(turns: readonly ShareAskTurnView[]): string[] {
  return turns
    .filter((entry) => entry.role === "user" && !entry.pending && entry.content)
    .map((entry) => entry.content);
}

/** share.ts:1632-1638 `normalizeAskMemory`. */
function normalizeMemory(memory: ShareViewerAskMemory | null | undefined): ShareViewerAskMemory {
  return {
    enabled: memory?.enabled === true,
    authenticated: memory?.authenticated === true,
    scope: String(memory?.scope || (memory?.enabled ? "viewer" : "anonymous")),
  };
}

/** share.ts:1620-1629 `askAnonymous` — legacy clamps unknown to 0 for display. */
function anonymousQuota(ai: ShareViewerAiInfo | null): { configured: boolean; remaining: number; limit: number } {
  const anonymous = ai?.anonymous;
  return {
    configured: anonymous?.configured === true,
    limit: Math.max(0, Number(anonymous?.limit) || 0),
    remaining: Math.max(0, Number(anonymous?.remaining) || 0),
  };
}

export function createShareAskModel(deps: ShareAskDeps): ShareAskModel {
  const turns = ref<ShareAskTurnView[]>([]);
  const compose = ref("");
  const includeFrame = ref(false);
  const webSearch = ref(false);
  const busy = ref(false);
  const blocked = ref("");
  const memory = ref<ShareViewerAskMemory>(normalizeMemory(null));
  const ai = ref<ShareViewerAiInfo | null>(null);
  const noticeText = ref("");
  const previewTick = ref(0);
  const timeTick = ref(0);
  let askSeq = 0;
  let requestId = "";
  let promptIndex = -1;
  let promptDraft = "";
  let controller: AbortController | null = null;

  function setNotice(text: string): void {
    noticeText.value = text;
  }

  function trimTurns(): void {
    if (turns.value.length > 200) turns.value = turns.value.slice(-200);
  }

  function dropPending(): void {
    turns.value = turns.value.filter((entry) => !entry.pending);
  }

  function stillLive(captured: ShareAskScope, sequence: number): boolean {
    const now = deps.scope();
    return captured.generation === now.generation
      && captured.videoId === now.videoId
      && sequence === askSeq;
  }

  /** share.ts:2071-2077 `updateAskTime` — the pinned/live moment badge. */
  const timeBadge = computed(() => {
    void timeTick.value;
    const pinnedMs = deps.frame.pinnedTimeMs();
    const pinned = includeFrame.value && pinnedMs !== null;
    return {
      text: pinned ? `固定 ${askTimeLabel(pinnedMs)}` : askTimeLabel(deps.playheadMs()),
      title: pinned ? SHARE_VIEWER_COPY.askPinnedTimeTitle : SHARE_VIEWER_COPY.askFollowTime,
      pinned,
    };
  });

  /** share.ts:1803-1811 `updateAskControls` quota line (Q07). */
  const quotaLine = computed(() => {
    const current = ai.value;
    if (!current?.enabled) return "";
    const anonymous = anonymousQuota(current);
    const quota = memory.value.authenticated
      ? ""
      : anonymous.configured
        ? SHARE_VIEWER_COPY.askQuotaAnonymous(anonymous.remaining, anonymous.limit)
        : SHARE_VIEWER_COPY.askQuotaClosed;
    return [quota, current.notice].filter(Boolean).join(" ");
  });

  const webSearchAvailable = computed(() => ai.value?.webSearch?.available === true);
  const webSearchLabel = computed(() => String(ai.value?.webSearch?.label || "").trim());
  const webSearchTitle = computed(() =>
    webSearchAvailable.value && webSearchLabel.value
      ? SHARE_VIEWER_COPY.askWebSearchTitle(webSearchLabel.value)
      : "");
  const visionAvailable = computed(() => ai.value?.visionAvailable === true);
  const includeFrameDisabled = computed(() => !visionAvailable.value);
  const includeFrameTitle = computed(() =>
    visionAvailable.value ? SHARE_VIEWER_COPY.askFrameEnabled : SHARE_VIEWER_COPY.askFrameDisabled);
  const captureDisabled = computed(() => !visionAvailable.value || !deps.frameReady());
  const clearDisabled = computed(() => busy.value || turns.value.length === 0);
  const submitDisabled = computed(() => busy.value || blocked.value !== "");
  const hasExchange = computed(() => turns.value.length > 0);
  const framePreview = computed(() => {
    void previewTick.value;
    return deps.frame.previewDataUrl();
  });

  /** share.ts:1981-2001 `applyShareAi`. */
  function applyAi(next: ShareViewerAiInfo | null, syncHistory = true): void {
    const hadVision = Boolean(ai.value?.enabled && ai.value?.visionAvailable);
    ai.value = next;
    if (!hadVision && next?.enabled && next.visionAvailable) {
      includeFrame.value = true;
      tickPreview(true);
    }
    if (!next?.enabled) {
      memory.value = normalizeMemory(null);
      clear();
      return;
    }
    memory.value = normalizeMemory(next.memory);
    const scope = deps.scope();
    if (scope.folderMode && !scope.selectedVideo) {
      // share.ts:1991-1994 — a folder link with nothing selected keeps the
      // conversation empty until a video is chosen.
      return;
    }
    blocked.value = "";
    if (syncHistory && Array.isArray(next.messages)) {
      turns.value = turnsFromMessages(next.messages);
    }
  }

  /** share.ts:2009-2098 `submitAsk`. */
  async function submit(question: string): Promise<void> {
    const scope = deps.scope();
    const current = ai.value;
    if (!scope.active || !current?.enabled || busy.value) return;
    if (blocked.value) {
      setNotice(blocked.value);
      return;
    }
    const text = question.trim();
    if (!text) return;
    if (text.length > 2000) {
      setNotice(SHARE_VIEWER_COPY.askTooLong);
      return;
    }
    let frame = "";
    const pinnedMs = deps.frame.pinnedTimeMs();
    let contextTimeMs = includeFrame.value && pinnedMs !== null
      ? pinnedMs
      : Math.max(0, Math.round(deps.playheadMs()));
    let frameNotice = "";
    try {
      const snapshot = deps.frame.captureFrame();
      if (snapshot) {
        frame = snapshot.dataUrl;
        contextTimeMs = snapshot.timeMs;
      }
    } catch {
      frameNotice = SHARE_VIEWER_COPY.askFrameFailedNotice;
    }
    const prior: ShareAskPromptTurn[] = turns.value
      .filter((entry) => !entry.pending)
      .slice(-10)
      .map((entry) => ({ role: entry.role, content: entry.content }));
    const captured = deps.scope();
    askSeq += 1;
    const sequence = askSeq;
    busy.value = true;
    blocked.value = "";
    promptIndex = -1;
    promptDraft = "";
    requestId = deps.newRequestId();
    turns.value.push({
      role: "user", content: text, frameDataUrl: frame || null, sources: [], webSources: [],
      metadata: { model: null }, pending: false, local: true,
    });
    turns.value.push({
      role: "assistant", content: "", frameDataUrl: null, sources: [], webSources: [],
      metadata: { model: null }, pending: true, local: true,
    });
    trimTurns();
    compose.value = "";
    setNotice(frameNotice);
    controller = new AbortController();
    const prompt: ShareAskPrompt = {
      question: text,
      requestId,
      history: prior,
      snapshotTimeMs: contextTimeMs,
      ...(frame ? { frameDataUrl: frame } : {}),
      ...(webSearch.value && current.webSearch?.available === true ? { googleSearch: true } : {}),
    };
    try {
      const result = await deps.client.ask(captured.videoId, prompt, controller.signal);
      if (!stillLive(captured, sequence)) return;
      if (result.ai) applyAi(result.ai, false);
      if (result.memory) memory.value = normalizeMemory(result.memory);
      dropPending();
      if (result.cancelled) {
        setNotice(result.notice || SHARE_VIEWER_COPY.askStopped);
        return;
      }
      if (result.messages.length) {
        turns.value = turns.value.filter((entry) => !entry.local);
        turns.value.push(...turnsFromResponse(result.messages, text, frame || null));
      } else {
        turns.value = turns.value.filter((entry) => !entry.local);
        turns.value.push({
          role: "user", content: text, frameDataUrl: frame || null, sources: [], webSources: [],
          metadata: { model: null }, pending: false, local: false,
        });
        turns.value.push({
          role: "assistant",
          content: result.answer || SHARE_VIEWER_COPY.askEmptyAnswer,
          frameDataUrl: null,
          sources: result.sources,
          webSources: result.webSources,
          metadata: result.metadata,
          pending: false,
          local: false,
        });
      }
      trimTurns();
      setNotice([frameNotice, result.notice].filter(Boolean).join(" "));
    } catch (error) {
      if (!stillLive(captured, sequence)) return;
      const status = shareFailureStatus(error);
      if (status === 403 || status === 429) blocked.value = shareFailureMessage(error, "ask");
      dropPending();
      if (status === 410) {
        deps.stopShare(shareFailureMessage(error, "ask"));
        return;
      }
      const duplicate = askDuplicateNotice(status);
      setNotice(
        duplicate
          ?? (status === 429 || status === 403
            ? shareFailureMessage(error, "ask")
            : SHARE_VIEWER_COPY.askIncomplete(shareFailureMessage(error, "ask"))),
      );
      // share.ts:2128-2129 — 401/400 block further questions (Q07).
      const blocking = askBlockingMessage(error);
      if (status === 401 || status === 400) blocked.value = blocking ?? shareFailureMessage(error, "ask");
    } finally {
      if (stillLive(captured, sequence)) {
        busy.value = false;
        requestId = "";
        controller = null;
      }
    }
  }

  /** share.ts:2132-2153 `stopAsk` — server cancel + sequence bump (X11/Q03). */
  async function stop(): Promise<void> {
    if (!busy.value || !requestId) return;
    const stopping = requestId;
    const scope = deps.scope();
    askSeq += 1;
    busy.value = false;
    controller?.abort();
    controller = null;
    dropPending();
    requestId = "";
    setNotice(SHARE_VIEWER_COPY.askStopRequested);
    try {
      const result = await deps.client.stopAsk(scope.videoId, stopping);
      setNotice(result.cancelled ? SHARE_VIEWER_COPY.askStopRequested : SHARE_VIEWER_COPY.askStopMissed);
    } catch (error) {
      setNotice(SHARE_VIEWER_COPY.askStopFailed(shareFailureMessage(error, "ask")));
    }
  }

  /** share.ts:1884-1912 `clearAsk` — cancels a live generation server-side. */
  function clear(options: { preserveFrameChoice?: boolean } = {}): void {
    askSeq += 1;
    const scope = deps.scope();
    if (busy.value && requestId) {
      void deps.client.stopAsk(scope.videoId, requestId, { keepalive: true }).catch(() => undefined);
    }
    controller?.abort();
    controller = null;
    turns.value = [];
    busy.value = false;
    requestId = "";
    blocked.value = "";
    promptIndex = -1;
    promptDraft = "";
    compose.value = "";
    if (options.preserveFrameChoice !== true) {
      includeFrame.value = Boolean(ai.value?.enabled && ai.value?.visionAvailable);
    }
    webSearch.value = false;
    setNotice("");
  }

  /** share.ts:1913-1927 `clearAskHistory` (Q05/Q09). */
  async function clearHistory(): Promise<void> {
    const scope = deps.scope();
    if (busy.value) await stop();
    if (memory.value.enabled) {
      try {
        await deps.client.clearConversation(scope.videoId);
      } catch (error) {
        setNotice(SHARE_VIEWER_COPY.askClearFailed(shareFailureMessage(error, "delete")));
        return;
      }
    }
    clear({ preserveFrameChoice: true });
    setNotice(memory.value.enabled ? SHARE_VIEWER_COPY.askClearedScoped : SHARE_VIEWER_COPY.askCleared);
  }

  /** share.ts:2270-2273 — pin the frame for the next question (Q06). */
  function capturePinnedFrame(): void {
    const scope = deps.scope();
    if (!ai.value?.visionAvailable || !scope.active) return;
    if (!deps.frame.pinFrame()) {
      setNotice(SHARE_VIEWER_COPY.askPinFailed);
      return;
    }
    includeFrame.value = true;
    timeTick.value += 1;
    tickPreview(true);
    setNotice(SHARE_VIEWER_COPY.askPinned);
  }

  /** share.ts:2274-2280 — drop the attachment, keep live-mode timing (Q06). */
  function removeFrame(): void {
    includeFrame.value = false;
    deps.frame.clearPinned();
    timeTick.value += 1;
    tickPreview(true);
    setNotice(SHARE_VIEWER_COPY.askFrameRemoved);
  }

  /** share.html:182 — the checkbox only switches the mode (share.ts:2281-2287). */
  function toggleIncludeFrame(): void {
    timeTick.value += 1;
    tickPreview(true);
    setNotice(includeFrame.value ? SHARE_VIEWER_COPY.askFrameAttached : SHARE_VIEWER_COPY.askFrameSkipped);
  }

  /** share.ts:1680-1708 `recallPrompt` + `caretCanMove`. */
  function recallPrompt(direction: number, input: HTMLTextAreaElement | null): void {
    if (!input) return;
    const history = promptHistory(turns.value);
    if (!history.length) return;
    if (promptIndex === -1) promptDraft = input.value;
    let index = promptIndex === -1
      ? (direction < 0 ? history.length - 1 : history.length)
      : promptIndex + direction;
    if (index < 0) index = 0;
    if (index >= history.length) {
      promptIndex = -1;
      input.value = promptDraft;
      compose.value = promptDraft;
      return;
    }
    promptIndex = index;
    input.value = history[index];
    compose.value = history[index];
    if (input.setSelectionRange) input.setSelectionRange(input.value.length, input.value.length);
  }

  function resetPromptWalk(input: HTMLTextAreaElement | null): void {
    promptIndex = -1;
    if (input) compose.value = input.value;
  }

  function canMoveCaret(input: HTMLTextAreaElement | null): boolean {
    return input ? caretCanMove(input) : true;
  }

  /** share.ts:1785-1791 `copyAskAnswer` (plain text, legacy notices). */
  async function copyTurn(turn: ShareAskTurnView): Promise<void> {
    try {
      const write = deps.clipboardWrite ?? ((text: string) => navigator.clipboard.writeText(text));
      await write(String(turn.content ?? ""));
      setNotice(SHARE_VIEWER_COPY.askCopied);
    } catch {
      setNotice(SHARE_VIEWER_COPY.askCopyDenied);
    }
  }

  function tickTime(): void {
    timeTick.value += 1;
  }

  function tickPreview(force = false): void {
    deps.frame.syncPreview(force);
    previewTick.value += 1;
  }

  return {
    turns, compose, includeFrame, webSearch,
    busy: computed(() => busy.value),
    blocked, memory,
    ai: computed(() => ai.value),
    noticeText,
    framePreview,
    timeBadge, quotaLine,
    webSearchAvailable, webSearchLabel, webSearchTitle,
    visionAvailable, includeFrameDisabled, includeFrameTitle,
    captureDisabled, clearDisabled, submitDisabled, hasExchange,
    applyAi, submit, stop, clearHistory, clear,
    toggleIncludeFrame, removeFrame, capturePinnedFrame,
    recallPrompt, resetPromptWalk, canMoveCaret, copyTurn,
    tickTime, tickPreview,
  };
}
