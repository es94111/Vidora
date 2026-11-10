/**
 * Watch-activity reporter singleton (計畫 P4 item 2, 5.5 last bullet, N01-N06,
 * S12, X14).
 *
 * The classic `/static/watch-activity.js` engine (`VidoraWatch`) keeps the
 * reporting semantics verbatim — recording starts only on the `playing`
 * transition (so merely opening a page or loading metadata is not a watch,
 * S12), the ~15 s heartbeat, session/sequence de-duplication, bounded queue,
 * retry backoff and per-source queue isolation on source switches (N01-N03,
 * watch-activity.ts:37-200). This adapter only wraps its lifetime:
 *
 * - X14/N04: exactly one tracker may exist per page. Acquiring is
 *   single-flight per document and refcounted; a second player on the same
 *   page is rejected with a diagnosable error instead of silently double-
 *   reporting (which would double reported seconds and attribution).
 * - Disposal symmetry (5.4.6/P13): release drops the reference; at zero the
 *   tracker's source is detached (which isolates/clears any undelivered queue
 *   for a source whose duration never resolved, watch-activity.ts:165-167)
 *   and `destroy()` removes its listeners and timers — after dispose no new
 *   request is ever scheduled (N04). Sends already in flight at that moment
 *   are the legacy keepalive flush of already-recorded entries — bounded by
 *   the queue and never fed by new measurements.
 * - Reporting failures never block playback (N05): the engine retries with its
 *   own backoff and disables itself on permanent auth failures; the player is
 *   not involved at all.
 *
 * The engine reads the media element directly; nothing here persists tokens
 * or target data (N06).
 */
import {
  EngineContractError,
  isWatchGlobalApi,
  isWatchTracker,
  readClassicEngine,
  type WatchTracker,
} from "../../adapters/classicEngines";
import { captureEventRegistrations, type CapturedRun } from "../../adapters/engineHost";

export interface WatchReporterOptions {
  player: HTMLVideoElement;
  /** Loads `/static/watch-activity.js` (engineLoader); injected for tests. */
  loadEngine: () => Promise<void>;
  /** Global scope to read `VidoraWatch` from (default `window`). */
  scope?: object;
}

export interface WatchReporter {
  /** Legacy setSource: null videoId disables reporting (e.g. signed-out). */
  setSource(videoId: string | null, url?: string): void;
  release(): void;
  readonly active: boolean;
}

interface ReporterState {
  player: HTMLVideoElement;
  tracker: WatchTracker;
  captured: Pick<CapturedRun<WatchTracker>, "removeListeners">;
  refs: number;
}

const reporters = new WeakMap<Document, Promise<ReporterState>>();

/** Test/introspection seam: whether a tracker is currently acquired. */
export function hasWatchReporter(doc: Document): boolean {
  return reporters.has(doc);
}

export async function acquireWatchReporter(options: WatchReporterOptions): Promise<WatchReporter> {
  const doc = options.player.ownerDocument;
  const inflight = reporters.get(doc);
  let state: ReporterState;
  if (inflight) {
    state = await inflight;
    if (state.player !== options.player) {
      // X14/N04: one tracker per page. Binding a second player would duplicate
      // every heartbeat; fail loudly instead.
      throw new EngineContractError("watch", "每頁只綁定一個播放元素（N04）");
    }
    state.refs += 1;
  } else {
    const work = (async (): Promise<ReporterState> => {
      await options.loadEngine();
      const api = readClassicEngine("watch", options.scope ?? window, isWatchGlobalApi);
      if (!api) throw new EngineContractError("watch", "global missing after load");
      const captured = captureEventRegistrations(() => api.create({ player: options.player }));
      const tracker = captured.value;
      if (!isWatchTracker(tracker)) throw new EngineContractError("watch", "create() handle");
      return { player: options.player, tracker, captured, refs: 1 };
    })();
    reporters.set(doc, work);
    try {
      state = await work;
    } catch (error) {
      reporters.delete(doc);
      throw error;
    }
  }

  let released = false;
  return {
    setSource(videoId, url): void {
      if (released) return;
      state.tracker.setSource(videoId, url);
    },
    get active(): boolean {
      return !released;
    },
    release(): void {
      if (released) return;
      released = true;
      state.refs -= 1;
      if (state.refs > 0) return;
      reporters.delete(doc);
      // N03/N04 teardown: detach the target (isolating its undelivered queue)
      // then destroy — no listener, timer or request survives this.
      state.tracker.setSource(null);
      state.tracker.destroy();
      state.captured.removeListeners();
    },
  };
}
