/**
 * Share viewer API client (計畫 5.3, §2.3, X07, X16).
 *
 * Authorization context: one share link (`/s/<token>/…`). All paths are
 * relative to the share base so a request can never fall under the general
 * `/api` client's login handling. A 401 re-enters the *original share
 * authorization* (`<base>login`, share.ts:620) — never the member `/login`.
 *
 * The share token lives only in this closure: it is never written to
 * localStorage/sessionStorage and never included in error messages or logs
 * (X16).
 */
import {
  decodeShareCapabilities,
  decodeShareStatusInfo,
  decodeShareViewerInfo,
  type ShareCapabilities,
  type ShareStatusInfo,
  type ShareViewerInfo,
} from "../types";
import {
  decodeShareAskResult,
  decodeShareProgressResult,
  decodeShareViewerFolder,
  decodeShareViewerOpenResult,
  decodeShareViewerVideoResult,
  type ShareAskPrompt,
  type ShareAskResult,
  type ShareViewerFolder,
  type ShareViewerOpenResult,
  type ShareViewerView,
} from "../../features/sharing/types";
import { createInvalidResponseError, isApiError } from "../errors";
import { createRetryGate, runOnce, runSafeRead, type RetryGate } from "../retry";
import { createTransport, type Transport } from "../transport";
import { isRecord } from "../../core/validate";

/** Same shape share.ts:277 accepts for a share page path. */
const SHARE_TOKEN_PATTERN = /^[A-Za-z0-9_-]+$/;

export interface ShareClientOptions {
  token: string;
  /** Defaults to `/s/<token>/`; must stay under that prefix (share.ts:277). */
  basePath?: string;
  /** Defaults to assigning `<base>login` (share.ts:620). */
  onUnauthorized?: () => void;
  transport?: Transport;
  gate?: RetryGate;
  /** Fetch used for the fire-and-forget keepalive flushes (share.ts:601, :1900). */
  keepaliveFetch?: (input: string, init?: RequestInit) => Promise<unknown>;
}

export interface ShareClient {
  /** Relative share API base (`/s/<token>/`). Contains the token — never log it (X16). */
  readonly basePath: string;
  /** Share authorization entry (`/s/<token>/login`). */
  loginPath(): string;
  getInfo(signal?: AbortSignal): Promise<ShareCapabilities>;
  getViewer(signal?: AbortSignal): Promise<ShareViewerInfo>;
  getStatus(videoId?: string, signal?: AbortSignal): Promise<ShareStatusInfo>;
  /** POST `open` — spends one view and issues the viewer cookie (share.ts:455). */
  openShare(input: { password?: string } | undefined, signal?: AbortSignal): Promise<ShareViewerOpenResult>;
  /** GET `videos` — folder link list (share.ts:1325); null = 「資料夾內容無效。」 at the model. */
  getFolder(signal?: AbortSignal): Promise<ShareViewerFolder | null>;
  /** GET `videos/<id>` — one folder video's player payload (share.ts:1258); null = 「分享內容無效。」. */
  getView(videoId: string, signal?: AbortSignal): Promise<ShareViewerView | null>;
  /** GET progress (`progress` or `videos/<id>/progress`); null = no saved spot. */
  getProgress(videoId?: string, signal?: AbortSignal): Promise<number | null>;
  /**
   * POST progress `{position_ms}` (share.ts:593-605). `keepalive` is the
   * pagehide flush path (legacy `fetch(..., { keepalive: true })`).
   */
  saveProgress(positionMs: number, videoId?: string, options?: { keepalive?: boolean }): Promise<void>;
  /** POST `ai` — one question; single-shot with the legacy 120s budget (share.ts:1962). */
  ask(videoId: string | undefined, prompt: ShareAskPrompt, signal?: AbortSignal): Promise<ShareAskResult>;
  /** POST `ai/stop` — the server-side generation cancel (X11, share.ts:2130). */
  stopAsk(videoId: string | undefined, requestId: string, options?: { keepalive?: boolean }): Promise<{ cancelled: boolean }>;
  /** DELETE `ai` — clear this visitor's saved conversation (share.ts:1921). */
  clearConversation(videoId: string | undefined): Promise<void>;
  /** Escape hatch for feature tasks: single share-scoped call with a typed decoder. */
  call<T>(action: string, decode: (value: unknown) => T | null, init?: { method?: string; body?: unknown; signal?: AbortSignal; timeoutMs?: number }): Promise<T>;
}

export function createShareClient(options: ShareClientOptions): ShareClient {
  const { token } = options;
  if (!SHARE_TOKEN_PATTERN.test(token)) {
    // Deliberately excludes the token value from the message (X16).
    throw new Error("分享連結格式不正確。");
  }
  const basePath = options.basePath ?? `/s/${token}/`;
  if (!/^\/s\/[A-Za-z0-9_-]+\/$/.test(basePath)) {
    throw new Error("分享連結格式不正確。");
  }
  const transport = options.transport ?? createTransport();
  const gate = options.gate ?? createRetryGate();
  let unauthorizedHandled = false;

  function notifyUnauthorized(cause: unknown): void {
    if (!isApiError(cause) || cause.kind !== "http" || cause.status !== 401) return;
    if (unauthorizedHandled) return;
    unauthorizedHandled = true;
    if (options.onUnauthorized) options.onUnauthorized();
    else window.location.assign(`${basePath}login`);
  }

  async function read<T>(
    action: string,
    decode: (value: unknown) => T | null,
    init: { method?: string; body?: unknown; signal?: AbortSignal; timeoutMs?: number } = {},
  ): Promise<T> {
    const mutation = init.method !== undefined && init.method !== "GET";
    const call = async (inner: AbortSignal): Promise<T> => {
      const result = await transport.send(basePath + action, {
        method: init.method ?? "GET",
        headers: init.body === undefined ? undefined : { "Content-Type": "application/json" },
        body: init.body === undefined ? null : JSON.stringify(init.body),
        signal: inner,
        responseKind: "json",
        ...(init.timeoutMs === undefined ? {} : { timeoutMs: init.timeoutMs }),
      });
      const decoded = decode(result.body);
      if (decoded === null) {
        // Preserve the invalid-response classification (G21) instead of
        // pretending an HTTP error happened.
        throw createInvalidResponseError(
          result.body === null ? "empty" : "unexpected-content-type",
          "",
          result.status,
        );
      }
      return decoded;
    };
    try {
      // Reads retry with backoff; mutations are single-shot (5.3 末段).
      return mutation
        ? await runOnce(call, { signal: init.signal })
        : await runSafeRead(call, { signal: init.signal, gate });
    } catch (cause) {
      notifyUnauthorized(cause);
      throw cause;
    }
  }

  /** share.ts:593-605 keepalive flush: fire-and-forget, never surfaced (N06). */
  function keepaliveSend(action: string, method: string, body: unknown): void {
    const send = options.keepaliveFetch ?? ((input: string, init?: RequestInit) => globalThis.fetch(input, init));
    void Promise.resolve(
      send(basePath + action, {
        method,
        credentials: "same-origin",
        cache: "no-store",
        keepalive: true,
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify(body),
      }),
    ).catch(() => undefined);
  }

  const progressAction = (videoId?: string): string =>
    videoId ? `videos/${encodeURIComponent(videoId)}/progress` : "progress";
  const aiAction = (videoId?: string): string =>
    videoId ? `videos/${encodeURIComponent(videoId)}/ai` : "ai";

  return {
    basePath,
    loginPath: () => `${basePath}login`,
    getInfo: (signal) => read("info", decodeShareCapabilities, { signal }),
    getViewer: (signal) => read("viewer", decodeShareViewerInfo, { signal }),
    getStatus: (videoId, signal) =>
      read(videoId ? `videos/${encodeURIComponent(videoId)}/status` : "status", decodeShareStatusInfo, { signal }),
    openShare: (input, signal) =>
      read("open", (value) => decodeShareViewerOpenResult(value) ?? {
        // share.ts:455-464: a body that is not even an object behaves like the
        // legacy `.catch(() => ({}))` — the model then raises 分享內容無效。
        folderSelected: false,
        folder: null,
        view: null,
      }, {
        method: "POST",
        body: input ?? {},
        signal,
        timeoutMs: 10_000,
      }),
    getFolder: (signal) =>
      read("videos", (value) => ({
        folder: isRecord(value) ? decodeShareViewerFolder(value.folder) : null,
      }), { signal, timeoutMs: 10_000 }).then((result) => result.folder),
    getView: (videoId, signal) =>
      read(`videos/${encodeURIComponent(videoId)}`, (value) => ({
        view: decodeShareViewerVideoResult(value),
      }), { signal, timeoutMs: 10_000 }).then((result) => result.view),
    getProgress: (videoId, signal) =>
      read(progressAction(videoId), (value) => ({ position: decodeShareProgressResult(value) }), {
        signal,
        timeoutMs: 10_000,
      }).then((result) => result.position),
    saveProgress: async (positionMs, videoId, saveOptions) => {
      const payload = { position_ms: Math.max(0, Math.floor(positionMs)) };
      if (saveOptions?.keepalive === true) {
        keepaliveSend(progressAction(videoId), "POST", payload);
        return;
      }
      await read(progressAction(videoId), (value) => (value === null ? {} : value), {
        method: "POST",
        body: payload,
        timeoutMs: 10_000,
      });
    },
    ask: (videoId, prompt, signal) => {
      const body: Record<string, unknown> = {
        question: prompt.question,
        request_id: prompt.requestId,
        history: prompt.history,
        snapshot_time_ms: prompt.snapshotTimeMs,
      };
      if (prompt.frameDataUrl !== undefined) body.frame_data_url = prompt.frameDataUrl;
      if (prompt.googleSearch === true) body.google_search = true;
      return read(aiAction(videoId), (value) => decodeShareAskResult(value) ?? {
        // share.ts:1973 `.catch(() => ({}))` — an unreadable success body reads
        // as "no answer" rather than a crash.
        answer: null,
        notice: null,
        cancelled: false,
        sources: [],
        webSources: [],
        context: {},
        metadata: { model: null },
        ai: null,
        memory: null,
        messages: [],
      }, {
        method: "POST",
        body,
        signal,
        timeoutMs: 120_000,
      });
    },
    stopAsk: async (videoId, requestId, stopOptions) => {
      if (stopOptions?.keepalive === true) {
        // share.ts:1900 — clearing conversation fires the cancel and does not
        // wait for it; the generation is already invalidated server-side.
        keepaliveSend(`${aiAction(videoId)}/stop`, "POST", { request_id: requestId });
        return { cancelled: false };
      }
      const result = await read(`${aiAction(videoId)}/stop`, (value) => (value === null ? {} : value), {
        method: "POST",
        body: { request_id: requestId },
        timeoutMs: 120_000,
      });
      const record: unknown = result;
      const cancelled = record !== null && typeof record === "object"
        ? (record as { cancelled?: unknown }).cancelled === true
        : false;
      return { cancelled };
    },
    clearConversation: async (videoId) => {
      await read(aiAction(videoId), (value) => (value === null ? {} : value), {
        method: "DELETE",
        timeoutMs: 10_000,
      });
    },
    call: (action, decode, init) => read(action, decode, init ?? {}),
  };
}
