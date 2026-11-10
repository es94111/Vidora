/**
 * Chapters engine adapter (計畫 P4 item 2, 5.4.1-5.4.7, P09/P10, C12-C14).
 *
 * Wraps the classic `/static/chapters.js` engine (`VidoraChapters`) without
 * re-implementing its chapter list, 上一節/下一節 navigation, jump-button
 * boundaries, split/merge draft editor or generation-job polling
 * (chapters.ts:65-370). The timeline segment data flows onward to the controls
 * engine through `onChange` exactly as legacy `onChange: playerControls.setChapters`
 * did (app.ts:3303).
 *
 * DOM ownership (5.4.1/5.4.7): the engine fully owns the `root` subtree
 * (`root.replaceChildren()` on every render, chapters.ts:158) — Vue hands over
 * one empty leaf host and never diffs it. `onSeek` is a command the page wires
 * to the player (legacy `seekTo`, app.ts:3255-3265); `onChange` is readback.
 *
 * Symmetric lifecycle (5.4.6): the classic engine has no `destroy()`; dispose
 * runs its own `clear()` (drops its poll timer and invalidates in-flight work
 * via scope tokens, chapters.ts:307-313), removes its captured player
 * listeners, aborts adapter-owned requests and empties the hand-over root.
 */
import {
  EngineContractError,
  isChaptersGlobalApi,
  isChaptersHandle,
  readClassicEngine,
  type ChapterEntry,
  type ChapterPayload,
  type ChapterRequestFn,
  type ChapterRequestResult,
  type ChapterVideo,
  type ChaptersHandle,
} from "../../adapters/classicEngines";
import { captureEventRegistrations, createDisposalScope } from "../../adapters/engineHost";

export interface ChaptersEngineOptions {
  /** Leaf host the engine renders into (legacy `#chaptersContent`). */
  root: HTMLElement;
  player: HTMLVideoElement;
  /** Loads `/static/chapters.js` (engineLoader); injected for tests. */
  loadEngine: () => Promise<void>;
  /** Global scope to read `VidoraChapters` from (default `window`). */
  scope?: object;
  /** Page-supplied API caller (workspace/share client) for engine requests. */
  request?: ChapterRequestFn;
  canGenerate?: () => boolean;
  readOnly?: boolean;
  /** Engine → host jump command (legacy `onSeek: seekTo`, P09). */
  onSeek?: (milliseconds: number) => void;
  /** Engine → host readback (legacy `onChange: playerControls.setChapters`). */
  onChange?: (chapters: ChapterEntry[]) => void;
}

export interface ChaptersEngineInstance {
  readonly handle: ChaptersHandle;
  setVideo(video: ChapterVideo | null): void;
  load(resume?: boolean): Promise<void>;
  show(payload: ChapterPayload | null): void;
  clear(): void;
  hasDraft(): boolean;
  updateCurrent(): void;
  dispose(): void;
}

export async function mountChaptersEngine(options: ChaptersEngineOptions): Promise<ChaptersEngineInstance> {
  const scope = options.scope ?? window;
  const disposal = createDisposalScope();
  let disposed = false;

  await options.loadEngine();
  const api = readClassicEngine("chapters", scope, isChaptersGlobalApi);
  if (!api) throw new EngineContractError("chapters", "global missing after load");

  // Adapter-owned requests (load/generate/poll/save): abortable on unmount and
  // refused after dispose so no late response can repaint a dead host (5.4.6).
  const request: ChapterRequestFn | undefined = options.request
    ? async (url: string, init?: RequestInit): Promise<ChapterRequestResult> => {
        if (disposed) throw new Error("章節引擎已卸載");
        const controller = disposal.createAbortController();
        const merged: RequestInit = { ...init, signal: controller.signal };
        return options.request!(url, merged);
      }
    : undefined;

  const captured = captureEventRegistrations(() => api.create({
    root: options.root,
    player: options.player,
    ...(request ? { request } : {}),
    canGenerate: options.canGenerate ?? ((): boolean => true),
    onSeek: options.onSeek,
    onChange: options.onChange ?? ((): void => undefined),
    readOnly: options.readOnly ?? false,
  }));
  const handle = captured.value;
  if (!isChaptersHandle(handle)) throw new EngineContractError("chapters", "create() handle");

  return {
    handle,
    setVideo: (video) => {
      if (!disposed) handle.setVideo(video);
    },
    load: (resume = true) => (disposed ? Promise.resolve() : handle.load(resume)),
    show: (payload) => {
      if (!disposed) handle.show(payload);
    },
    clear: () => {
      if (!disposed) handle.clear();
    },
    hasDraft: () => (!disposed && handle.hasDraft()),
    updateCurrent: () => {
      if (!disposed) handle.updateCurrent();
    },
    dispose(): void {
      if (disposed) return;
      disposed = true;
      // clear() bumps the engine's scope tokens and drops its poll timer
      // (chapters.ts:307-313); captured listeners cover its four player
      // bindings (chapters.ts:370). Then hand the root back empty.
      try {
        handle.clear();
      } finally {
        captured.removeListeners();
        disposal.dispose();
        options.root.replaceChildren();
      }
    },
  };
}
