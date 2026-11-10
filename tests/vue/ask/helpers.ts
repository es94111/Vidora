/**
 * Shared jsdom helpers for the W10 Ask AI tests (Q01–Q12, V02/V03, X11/X22).
 *
 * The fake ask client records every request (path + body) so the tests can
 * assert the exact legacy wire contract — `generation_id` dedupe (Q08),
 * `snapshot_time_ms` + `frame_data_url` (Q06/X22), the `history` round-trip
 * (Q05/Q09) and the server-side generation cancel endpoint (X11: aborting a
 * fetch is never a stop).
 */
import type {
  AskChatMessageInfo,
  AskHistoryInfo,
  AskResponseInfo,
  AppConfigInfo,
  VideoDetailInfo,
} from "@/api/types";
import { decodeAskChatMessage, decodeAskResponse, decodeVideoDetail } from "@/api/types";
import type { AskQuestionInput, WorkspaceAskApi } from "@/api/clients/workspace";
import type { AskFrameSnapshot, AskPlayerFrameSource } from "@/features/ask/types";

export interface RecordedAskRequest {
  path: string;
  method: string;
  body: unknown;
}

export type AskRequest = RecordedAskRequest & { body: AskQuestionInput };

export interface FakeAskOptions {
  /** Resolves the ask POST. Default: a plain answer turn. */
  answer?: (videoId: string, input: AskQuestionInput) => Promise<AskResponseInfo>;
  /** Resolves GET …/chat. Default: an empty conversation. */
  history?: (videoId: string) => Promise<AskHistoryInfo>;
  /** Resolves DELETE …/chat. Default: success. */
  deleteChat?: (videoId: string) => Promise<void>;
  /** Resolves the generation cancel POST. Default: success. */
  cancel?: (generationId: string) => Promise<void>;
}

/** A typed ask double: every method records its request, behavior is injectable. */
export function fakeAskClient(options: FakeAskOptions = {}): {
  client: WorkspaceAskApi;
  requests: RecordedAskRequest[];
} {
  const requests: RecordedAskRequest[] = [];
  const record = (path: string, method: string, body: unknown): void => {
    requests.push({ path, method, body });
  };
  const client: WorkspaceAskApi = {
    getChat: (videoId) => {
      record(`/api/videos/${videoId}/chat`, "GET", null);
      return options.history ? options.history(videoId) : Promise.resolve({ messages: [] });
    },
    deleteChat: (videoId) => {
      record(`/api/videos/${videoId}/chat`, "DELETE", null);
      return options.deleteChat ? options.deleteChat(videoId) : Promise.resolve();
    },
    askVideo: (videoId, input) => {
      record(`/api/videos/${videoId}/ask`, "POST", input);
      return options.answer
        ? options.answer(videoId, input)
        : Promise.resolve(answerResponse({ answer: "回答內容。", messages: [] }));
    },
    cancelGeneration: (generationId) => {
      record(`/api/chat/generations/${generationId}/cancel`, "POST", null);
      return options.cancel ? options.cancel(generationId) : Promise.resolve();
    },
  };
  return { client, requests };
}

/** Ask POSTs as the tests see them (the body keeps the legacy snake keys). */
export function askRequests(requests: readonly RecordedAskRequest[]): AskRequest[] {
  return requests.filter((entry) => entry.path.endsWith("/ask") && entry.method === "POST") as AskRequest[];
}

export function cancelRequests(requests: readonly RecordedAskRequest[]): RecordedAskRequest[] {
  return requests.filter((entry) => entry.path.includes("/chat/generations/") && entry.path.endsWith("/cancel"));
}

/** Build the decoded response exactly as the API client would (wire → view). */
export function answerResponse(raw: Record<string, unknown>): AskResponseInfo {
  const decoded = decodeAskResponse(raw);
  if (!decoded) throw new Error("answer fixture must decode");
  return decoded;
}

/** A saved conversation turn as the client decodes it (wire round-trip kept). */
export function savedTurn(raw: Record<string, unknown>): AskChatMessageInfo {
  const decoded = decodeAskChatMessage(raw);
  if (!decoded) throw new Error("turn fixture must decode");
  return decoded;
}

export function historyOf(raws: ReadonlyArray<Record<string, unknown>>): AskHistoryInfo {
  return { messages: raws.map(savedTurn) };
}

export interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (cause: unknown) => void;
}

export function deferred<T>(): Deferred<T> {
  let resolve: (value: T) => void = () => undefined;
  let reject: (cause: unknown) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

/** A captured frame data URL distinct per moment (jpeg base64 like legacy). */
export function frameDataUrl(timeMs: number): string {
  return `data:image/jpeg;base64,${btoa(`frame:${timeMs}`)}`;
}

export interface FakeFrameControl extends AskPlayerFrameSource {
  captures: number;
  waits: number;
  setTimeMs(milliseconds: number): void;
  setReady(ready: boolean): void;
}

/**
 * The player seam double. `capture()` reads the moment at capture time and
 * freezes it into the returned triple — exactly like the real source (X22).
 */
export function fakeFrameSource(videoId = "A"): FakeFrameControl {
  let timeMs = 0;
  let ready = true;
  let wake: (() => void) | null = null;
  const control: FakeFrameControl = {
    captures: 0,
    waits: 0,
    playheadMs: () => timeMs,
    isReady: () => ready,
    waitForFrame: () => {
      control.waits += 1;
      if (ready) return Promise.resolve();
      return new Promise<void>((resolve) => {
        wake = resolve;
      });
    },
    capture: () => {
      control.captures += 1;
      const snapshot: AskFrameSnapshot = { videoId, timeMs, dataUrl: frameDataUrl(timeMs) };
      return snapshot;
    },
    setTimeMs: (milliseconds) => {
      timeMs = milliseconds;
    },
    setReady: (next) => {
      ready = next;
      if (next && wake) {
        wake();
        wake = null;
      }
    },
  };
  return control;
}

/** appConfig with the legacy capability defaults (app.ts:56-68). */
export function appConfig(overrides: Partial<AppConfigInfo> = {}): AppConfigInfo {
  return {
    searchLabel: null,
    webSearchAvailable: false,
    googleSearchAvailable: false,
    visionAvailable: false,
    aiAvailable: true,
    transcriptionAvailable: true,
    maxUploadBytes: null,
    uploadChunkBytes: null,
    version: null,
    buildCommit: null,
    ...overrides,
  };
}

/** A minimal playable video detail (legacy GET /api/videos/{id} shape). */
export function videoDetail(id: string, overrides: Record<string, unknown> = {}): VideoDetailInfo {
  const decoded = decodeVideoDetail({
    id,
    title: "測試影片",
    translated_title: null,
    filename: "clip.mkv",
    folder_id: null,
    has_media: true,
    duration_ms: 600_000,
    media_size_bytes: 1,
    media_key: `key-${id}`,
    last_played_ms: 0,
    favorite: false,
    source_url: null,
    tags: [],
    current_subtitle_revision: 1,
    segment_count: 1,
    folder_archived: false,
    playback: null,
    segments: [{ id: 1, start_ms: 0, end_ms: 500, source_text: "hello", translated_text: "你好" }],
    translation_cues: [],
    settings: {},
    language: { mode: "auto", ids: [] },
    ...overrides,
  });
  if (!decoded) throw new Error("video fixture must decode");
  return decoded;
}

/** Dispatch a keydown with IME fields jsdom's constructor cannot take (G20). */
export function keydown(
  element: Element,
  init: { key: string; keyCode?: number; shiftKey?: boolean; isComposing?: boolean },
): KeyboardEvent {
  const event = new KeyboardEvent("keydown", {
    key: init.key,
    bubbles: true,
    cancelable: true,
    shiftKey: init.shiftKey ?? false,
    isComposing: init.isComposing ?? false,
  });
  if (init.keyCode !== undefined) {
    Object.defineProperty(event, "keyCode", { value: init.keyCode });
  }
  element.dispatchEvent(event);
  return event;
}
