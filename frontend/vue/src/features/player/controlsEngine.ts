/**
 * Controls engine adapter (計畫 P4 item 2, 5.4.1-5.4.7, P06/P07/P10).
 *
 * Wraps the classic `/static/player-controls.js` engine (`VidoraPlayerControls`)
 * without re-implementing its control bar, timeline, fade in/out or storyboard
 * hover logic. Boundary rules:
 *
 * - DOM ownership: the engine receives the player element and the player
 *   *wrap* container and, on create, appends exactly one `.player-controls`
 *   subtree plus the `has-player-controls` / `controls-hidden` classes to the
 *   container (player-controls.ts:68-76, :232-235, :244-255). Everything under
 *   that subtree is engine-owned — Vue never diffs it — and the container must
 *   not carry Vue class/style bindings. Dispose removes the subtree and the
 *   two classes.
 * - Event readback vs. control commands stay separate: `onError`/state flows
 *   one way (engine → host), `setChapters`/`sync`/`toggleFullscreen` the other
 *   (host → engine).
 * - Storyboard polling stays inside the engine (its legacy `fetchStoryboard`
 *   contract, player-controls.ts:330-350) but every fetch is adapter-owned:
 *   abortable on unmount and answering `null` after disposal so the engine's
 *   poll chain terminates instead of leaking timers (5.4.6, P10/P13).
 * - The engine predates `destroy()`; its listeners (including the two
 *   `document` fullscreenchange registrations, player-controls.ts:368-369)
 *   and its pending storyboard timer are reclaimed by captureEventRegistrations
 *   + the `storyboards() → null` adoption trick (see dispose below).
 */
import {
  EngineContractError,
  isPlayerControlsGlobalApi,
  isPlayerControlsHandle,
  readClassicEngine,
  type ControlsChapter,
  type ControlsStoryboard,
  type ControlsStoryboardResponse,
  type PlayerControlsHandle,
} from "../../adapters/classicEngines";
import { captureEventRegistrations, createDisposalScope, type DisposalScope } from "../../adapters/engineHost";
import type { FetchLike } from "../../api/transport";
import { isRecord } from "../../core/validate";
import { decodeStoryboardInfo, toControlsStoryboard } from "./playback";

export interface ControlsEngineOptions {
  player: HTMLVideoElement;
  /** Player wrap element (legacy `container`): fullscreen/fade class host. */
  container: HTMLElement;
  /** Loads `/static/player-controls.js` (engineLoader); injected for tests. */
  loadEngine: () => Promise<void>;
  /** Global scope to read `VidoraPlayerControls` from (default `window`). */
  scope?: object;
  fetchImpl?: FetchLike;
  enabled?: () => boolean;
  canInteract?: () => boolean;
  canFullscreen?: () => boolean;
  onFullscreen?: () => Promise<void> | void;
  /** Engine → host error readback (legacy `onError: notify`). */
  onError?: (message: string) => void;
}

export interface ControlsEngineInstance {
  readonly handle: PlayerControlsHandle;
  /** Host → engine: chapter segments for the timeline (engine sorts/filters). */
  setChapters(chapters: readonly ControlsChapter[]): void;
  /** Host → engine: storyboard descriptor for hover frames (P10). */
  setStoryboard(board: ControlsStoryboard | null): void;
  sync(): void;
  toggleFullscreen(): Promise<void>;
  dispose(): void;
}

/**
 * Structural decode of the storyboard status payload the engine expects
 * (`{storyboard?} | storyboard | null`, player-controls.ts:338-340). Unknown
 * shapes collapse to null → the hover preview falls back to text (P10).
 */
function decodeStoryboardResponse(body: unknown): ControlsStoryboardResponse {
  if (!isRecord(body)) return null;
  const wrapped = isRecord(body.storyboard) ? body.storyboard : null;
  const info = decodeStoryboardInfo(wrapped ?? body);
  if (!info) return null;
  const board = toControlsStoryboard(info);
  return wrapped ? { storyboard: board } : board;
}

export async function mountControlsEngine(options: ControlsEngineOptions): Promise<ControlsEngineInstance> {
  const scope = options.scope ?? window;
  const fetchImpl: FetchLike = options.fetchImpl
    ?? ((input, init) => globalThis.fetch(input, init).then((response) => response));
  const disposal: DisposalScope = createDisposalScope();
  let board: ControlsStoryboard | null = null;
  let disposed = false;

  await options.loadEngine();
  const api = readClassicEngine("controls", scope, isPlayerControlsGlobalApi);
  if (!api) throw new EngineContractError("controls", "global missing after load");

  // Engine-owned fetch (storyboard status polling): abortable, and resolving
  // `null` after dispose so pollBoard stops its chain (player-controls.ts:341).
  const fetchStoryboard = async (url: string): Promise<ControlsStoryboardResponse> => {
    const controller = disposal.createAbortController();
    try {
      const response = await fetchImpl(url, { cache: "no-store", signal: controller.signal });
      return decodeStoryboardResponse(await response.json());
    } catch (error) {
      if (disposed) return null;
      throw error;
    }
  };

  const captured = captureEventRegistrations(() => api.create({
    player: options.player,
    container: options.container,
    groupedControls: true,
    ...(options.enabled ? { enabled: options.enabled } : {}),
    ...(options.canInteract ? { canInteract: options.canInteract } : {}),
    ...(options.onFullscreen ? { onFullscreen: options.onFullscreen } : {}),
    canFullscreen: options.canFullscreen ?? ((): boolean => true),
    onError: options.onError ?? ((): void => undefined),
    storyboards: () => board,
    fetchStoryboard,
  }));
  const handle = captured.value;
  if (!isPlayerControlsHandle(handle)) throw new EngineContractError("controls", "create() handle");

  return {
    handle,
    setChapters(chapters): void {
      if (disposed) return;
      handle.setChapters([...chapters]);
    },
    setStoryboard(next): void {
      if (disposed) return;
      board = next;
      // sync() adopts descriptor changes (player-controls.ts:232-234).
      handle.sync();
    },
    sync(): void {
      if (disposed) return;
      handle.sync();
    },
    toggleFullscreen(): Promise<void> {
      return disposed ? Promise.resolve() : handle.toggleFullscreen();
    },
    dispose(): void {
      if (disposed) return;
      disposed = true;
      // Withdraw the descriptor and sync: adoptStoryboard(null) clears the
      // engine's pending storyboard poll timer (player-controls.ts:146-152).
      board = null;
      try {
        handle.sync();
      } catch {
        // Teardown continues even if the engine refuses a final sync.
      }
      captured.removeListeners();
      disposal.dispose();
      // Hand back the container exactly as received (5.4.1).
      options.container.classList.remove("has-player-controls", "controls-hidden");
      options.container.querySelectorAll(".player-controls").forEach((node) => node.remove());
    },
  };
}
