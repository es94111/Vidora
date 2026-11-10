/**
 * Shared jsdom helpers for the SharePage viewer tests (S03-S13, Q01-Q12,
 * X10/X15/X26/X27).
 *
 * The fake share client records every call (path + body) so tests can assert
 * the exact legacy wire contract — the `open` view-spend (S04), per-video
 * endpoint scoping (S07), the progress envelope (X27) and the Ask
 * `request_id`/history/cancel contract (Q03/Q08).
 */
import type {
  ShareAskPrompt,
  ShareAskResult,
  ShareViewerFolder,
  ShareViewerOpenResult,
  ShareViewerView,
} from "@/features/sharing/types";
import type { ShareCapabilities } from "@/core/dto";
import type { ShareAskClient, ShareAskFrameControl, ShareAskModel, ShareAskScope } from "@/features/sharing/viewer/shareAskState";
import { createShareAskModel } from "@/features/sharing/viewer/shareAskState";
import type { ShareViewerState, ShareViewerStateDeps } from "@/features/sharing/viewer/shareViewState";
import { createShareViewerState } from "@/features/sharing/viewer/shareViewState";
import type { ShareClient } from "@/api/clients/share";
import { createHttpError, createNetworkError, createTimeoutError, type ApiError } from "@/api/errors";
import type { ResumeEnvelopeSeam } from "@/features/sharing/viewer/shareProgress";
import type { KeyValueStore } from "@/core/storage";

export interface RecordedShareCall {
  method: string;
  action: string;
  body: unknown;
}

export interface FakeShareHandlers {
  info?: () => Promise<ShareCapabilities>;
  viewer?: () => Promise<{ email: string | null; authenticated: boolean }>;
  open?: (input: { password?: string } | undefined) => Promise<ShareViewerOpenResult>;
  folder?: () => Promise<ShareViewerFolder | null>;
  view?: (videoId: string) => Promise<ShareViewerView | null>;
  progressGet?: (videoId: string | undefined) => Promise<number | null>;
  progressSave?: (positionMs: number, videoId: string | undefined, keepalive: boolean) => Promise<void>;
  /** Wire body for the strict status poll (decodeShareStatusValid input). */
  status?: (videoAction: string) => Promise<unknown>;
  ask?: (videoId: string | undefined, prompt: ShareAskPrompt) => Promise<ShareAskResult>;
  stopAsk?: (videoId: string | undefined, requestId: string, keepalive: boolean) => Promise<{ cancelled: boolean }>;
  clearConversation?: (videoId: string | undefined) => Promise<void>;
}

export interface FakeShareClient extends ShareClient {
  calls: RecordedShareCall[];
}

export function fakeShareClient(handlers: FakeShareHandlers = {}): FakeShareClient {
  const calls: RecordedShareCall[] = [];
  const record = (method: string, action: string, body: unknown = null): void => {
    calls.push({ method, action, body });
  };
  const fail = (): Promise<never> => Promise.reject(new Error("unexpected call"));
  const client: FakeShareClient = {
    calls,
    basePath: "/s/tok-test/",
    loginPath: () => "/s/tok-test/login",
    getInfo: () => {
      record("GET", "info");
      return handlers.info
        ? handlers.info()
        : Promise.resolve({ passwordRequired: false, googleRequired: false, googleAuthorized: true, googleEmail: "" });
    },
    getViewer: () => {
      record("GET", "viewer");
      return handlers.viewer ? handlers.viewer() : Promise.resolve({ email: null, authenticated: false });
    },
    getStatus: (videoId) => {
      const action = videoId ? `videos/${videoId}/status` : "status";
      record("GET", action);
      return Promise.resolve({ active: true, expiresAt: null });
    },
    openShare: (input) => {
      record("POST", "open", input ?? {});
      return handlers.open
        ? handlers.open(input)
        : Promise.resolve({ folderSelected: false, folder: null, view: viewFixture("video-a") });
    },
    getFolder: () => {
      record("GET", "videos");
      return handlers.folder ? handlers.folder() : Promise.resolve(folderFixture());
    },
    getView: (videoId) => {
      record("GET", `videos/${videoId}`);
      return handlers.view ? handlers.view(videoId) : Promise.resolve(viewFixture(videoId));
    },
    getProgress: (videoId) => {
      record("GET", videoId ? `videos/${videoId}/progress` : "progress");
      return handlers.progressGet ? handlers.progressGet(videoId) : Promise.resolve(null);
    },
    saveProgress: (positionMs, videoId, options) => {
      record("POST", videoId ? `videos/${videoId}/progress` : "progress", {
        position_ms: positionMs,
        keepalive: options?.keepalive === true,
      });
      return handlers.progressSave
        ? handlers.progressSave(positionMs, videoId, options?.keepalive === true)
        : Promise.resolve();
    },
    ask: (videoId, prompt) => {
      record("POST", videoId ? `videos/${videoId}/ai` : "ai", prompt);
      return handlers.ask ? handlers.ask(videoId, prompt) : Promise.resolve(askResultFixture({ answer: "回答" }));
    },
    stopAsk: (videoId, requestId, options) => {
      record("POST", `${videoId ? `videos/${videoId}/ai` : "ai"}/stop`, {
        request_id: requestId,
        keepalive: options?.keepalive === true,
      });
      return handlers.stopAsk
        ? handlers.stopAsk(videoId, requestId, options?.keepalive === true)
        : Promise.resolve({ cancelled: true });
    },
    clearConversation: (videoId) => {
      record("DELETE", videoId ? `videos/${videoId}/ai` : "ai");
      return handlers.clearConversation ? handlers.clearConversation(videoId) : Promise.resolve();
    },
    call: <T>(action: string, decode: (value: unknown) => T | null): Promise<T> => {
      record("GET", action);
      if (action !== "status" && !action.endsWith("/status")) return fail();
      const body = handlers.status ? handlers.status(action) : Promise.resolve({ active: true, expires_at: null });
      return body.then((value) => {
        const decoded = decode(value);
        if (decoded === null) throw new Error("invalid status payload");
        return decoded;
      });
    },
  };
  return client;
}

/* ── decoded payload fixtures (share.ts wire shapes via the DTOs) ─────── */

export function viewFixture(id: string, overrides: Partial<ShareViewerView> = {}): ShareViewerView {
  return {
    id,
    title: "原文標題",
    translatedTitle: "翻譯標題",
    durationMs: 600_000,
    positionMs: null,
    mediaUrl: `/s/tok-test/${id === "video-a" ? "" : `videos/${id}/`}media`,
    playback: {
      webmUrl: `/s/tok-test/${id === "video-a" ? "" : `videos/${id}/`}playback/src.webm`,
      mimeType: 'video/webm; codecs="vp9, opus"',
      state: "ready",
      sourceId: "src",
      statusUrl: `/s/tok-test/${id === "video-a" ? "" : `videos/${id}/`}playback`,
      retryAfterSeconds: null,
      storyboard: null,
    },
    captions: null,
    chapters: null,
    reading: null,
    watermark: { enabled: false, text: null, viewer: null },
    ai: null,
    expiresAt: null,
    ...overrides,
  };
}

export function folderFixture(overrides: Partial<ShareViewerFolder> = {}): ShareViewerFolder {
  return {
    title: "課程資料夾",
    videos: [
      { id: "video-a", title: "A", translatedTitle: "影片 A", durationMs: 60_000, positionMs: null },
      { id: "video-b", title: "B", translatedTitle: null, durationMs: 120_000, positionMs: 20_000 },
    ],
    expiresAt: null,
    ai: null,
    ...overrides,
  };
}

export function askResultFixture(overrides: Partial<ShareAskResult> = {}): ShareAskResult {
  return {
    answer: "回答內容。",
    notice: null,
    cancelled: false,
    sources: [],
    webSources: [],
    context: {},
    metadata: { model: { modelId: "model-x", provider: null } },
    ai: null,
    memory: null,
    messages: [],
    ...overrides,
  };
}

export function memoryFixture(scope: "anonymous" | "guest" | "viewer" = "guest"): {
  enabled: boolean;
  authenticated: boolean;
  scope: string;
} {
  return { enabled: scope !== "anonymous", authenticated: scope === "viewer", scope };
}

/** HTTP error with a JSON `error` string like shareFailure maps (share.ts:455). */
export function httpFailure(status: number, message: string): ApiError {
  return createHttpError(status, { error: message });
}

export { createNetworkError, createTimeoutError };

/* ── ask frame seam double ─────────────────────────────────────────────── */

export interface FakeFrameControl extends ShareAskFrameControl {
  pinned: number | null;
  captures: number;
  failCapture: boolean;
  preview: string | null;
  /** How often the preview was re-synced (removeFrame-style cleanup marker). */
  syncs: number;
}

export function fakeFrameControl(): FakeFrameControl {
  const control: FakeFrameControl = {
    pinned: null,
    captures: 0,
    failCapture: false,
    preview: null,
    syncs: 0,
    pinnedTimeMs: () => control.pinned,
    pinFrame: () => {
      control.pinned = 12_000;
      return true;
    },
    captureFrame: () => {
      control.captures += 1;
      if (control.failCapture) throw new Error("frame unavailable");
      if (control.pinned !== null) return { dataUrl: "data:image/jpeg;base64,pinned", timeMs: control.pinned };
      return { dataUrl: "data:image/jpeg;base64,live", timeMs: 34_000 };
    },
    clearPinned: () => {
      control.pinned = null;
    },
    previewDataUrl: () => control.preview,
    syncPreview: () => {
      control.syncs += 1;
    },
  };
  return control;
}

/* ── full harness (state + ask models) ─────────────────────────────────── */

export interface HarnessOptions {
  handlers?: FakeShareHandlers;
  pathname?: string;
  search?: string;
  storage?: KeyValueStore | null;
  resume?: ResumeEnvelopeSeam | null;
  now?: () => number;
}

export interface Harness {
  state: ShareViewerState;
  ask: ShareAskModel;
  frame: FakeFrameControl;
  client: FakeShareClient;
  calls: RecordedShareCall[];
  titles: string[];
  navigations: string[];
  unavailable: number;
  stopShareReasons: string[];
  askScopes: ShareAskScope[];
  /** Times clearMedia cleared the page-owned player/caption notices. */
  noticesCleared: number;
  storage: KeyValueStore | null;
  setNow(value: number): void;
}

export function memoryStorage(): KeyValueStore & { data: Map<string, string> } {
  const data = new Map<string, string>();
  return {
    data,
    getItem: (key) => data.get(key) ?? null,
    setItem: (key, value) => {
      data.set(key, value);
    },
    removeItem: (key) => {
      data.delete(key);
    },
  };
}

export function createHarness(options: HarnessOptions = {}): Harness {
  const client = fakeShareClient(options.handlers ?? {});
  const frame = fakeFrameControl();
  const titles: string[] = [];
  const navigations: string[] = [];
  const stopShareReasons: string[] = [];
  const askScopes: ShareAskScope[] = [];
  const storage = options.storage === undefined ? memoryStorage() : options.storage;
  let now = options.now ? options.now() : 1_000_000;
  const harness: Partial<Harness> & { setNow(value: number): void } = {
    setNow: (value) => {
      now = value;
    },
  };
  // Late-bound state: the ask model's scope seam reads it at call time.
  const bound: { state: ShareViewerState | null } = { state: null };
  const initialScope: ShareAskScope = {
    generation: 0,
    active: false,
    folderMode: false,
    selectedVideo: null,
    videoId: undefined,
  };
  const askModel = createShareAskModel({
    client: {
      ask: (videoId, prompt, signal) => client.ask(videoId, prompt, signal),
      stopAsk: (videoId, requestId, stopOptions) => client.stopAsk(videoId, requestId, stopOptions),
      clearConversation: (videoId) => client.clearConversation(videoId),
    } satisfies ShareAskClient,
    scope: () => {
      const scope = bound.state?.askScope() ?? initialScope;
      askScopes.push(scope);
      return scope;
    },
    frame,
    playheadMs: () => 34_000,
    frameReady: () => true,
    stopShare: (reason) => {
      stopShareReasons.push(reason);
      bound.state?.stopPlayback(reason);
    },
    newRequestId: () => "req-fixed",
  });
  const deps: ShareViewerStateDeps = {
    client,
    ask: askModel,
    frame,
    clearNotices: () => {
      harness.noticesCleared = (harness.noticesCleared ?? 0) + 1;
    },
    isTransientError: (error) => {
      const record: unknown = error;
      const status = record !== null && typeof record === "object" && "status" in record
        ? Number((record as { status?: unknown }).status) || 0
        : 0;
      return status >= 500 || status === 408 || status === 429 || (!status && !isCancelledLike(error));
    },
    noteUnavailable: () => {
      harness.unavailable = (harness.unavailable ?? 0) + 1;
    },
    resume: options.resume ?? null,
    playerEl: () => null,
    locationPathname: () => options.pathname ?? "/s/tok-test/",
    locationSearch: () => options.search ?? "",
    origin: () => "http://localhost",
    navigate: (url) => navigations.push(url),
    setTitle: (title) => titles.push(title),
    formatNow: () => "2026/01/02 03:04:05 UTC+8",
    now: () => now,
    captionsApi: {
      normaliseValues: (values) => {
        const plain: Record<string, string | number | boolean> = {};
        for (const [key, value] of Object.entries(values)) {
          if (typeof value === "string" || typeof value === "number" || typeof value === "boolean") plain[key] = value;
        }
        return plain;
      },
      playbackMode: (settings) => {
        const mode = settings?.caption_mode;
        return typeof mode === "string" && (mode === "none" || mode === "translated") ? mode : "bilingual";
      },
    },
    storage,
  };
  const stateModel = createShareViewerState(deps);
  bound.state = stateModel;
  harness.state = stateModel;
  harness.ask = askModel;
  harness.frame = frame;
  harness.client = client;
  harness.calls = client.calls;
  harness.titles = titles;
  harness.navigations = navigations;
  harness.unavailable = 0;
  harness.stopShareReasons = stopShareReasons;
  harness.askScopes = askScopes;
  harness.noticesCleared = 0;
  harness.storage = storage;
  return harness as Harness;
}

function isCancelledLike(error: unknown): boolean {
  return error !== null && typeof error === "object" && "kind" in error
    && (error as { kind?: unknown }).kind === "cancelled";
}
