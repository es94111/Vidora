/**
 * Vue binding for the singleton watch-activity reporter (N01-N06, X14).
 *
 * Keeps at most one acquired reporter per component scope, applies the latest
 * target once the tracker exists (target changes before the engine finished
 * loading are not lost), and releases on scope dispose. Whether reporting is
 * enabled at all is the page's decision (legacy workspace only reports for
 * signed-in sessions — app.ts:1898: `setSource(authenticated ? id : null, url)`),
 * so the caller passes `null` target to disable.
 *
 * No target text or tokens are stored anywhere (N06), and the reporter never
 * influences playback (N05).
 */
import { getCurrentScope, onScopeDispose, ref, type Ref } from "vue";
import { acquireWatchReporter, type WatchReporter } from "./watchReporter";

export interface WatchTarget {
  videoId: string;
  /** Reporting endpoint, e.g. `/api/videos/{id}/watch`. */
  url: string;
}

export interface WatchReporterBinding {
  /** Bind (or rebind) the page's single media element. */
  attach(player: HTMLVideoElement | null): Promise<void>;
  /** Enable reporting for a target, or pass null to disable (N06/S12). */
  setTarget(target: WatchTarget | null): void;
  status: Ref<"idle" | "loading" | "active" | "failed">;
}

export interface WatchReporterBindingOptions {
  loadEngine: () => Promise<void>;
  scope?: object;
}

export function useWatchReporter(options: WatchReporterBindingOptions): WatchReporterBinding {
  const status = ref<"idle" | "loading" | "active" | "failed">("idle");
  let reporter: WatchReporter | null = null;
  let boundPlayer: HTMLVideoElement | null = null;
  let target: WatchTarget | null = null;
  let generation = 0;
  let disposed = false;

  function applyTarget(): void {
    if (!reporter) return;
    reporter.setSource(target ? target.videoId : null, target ? target.url : undefined);
  }

  async function attach(player: HTMLVideoElement | null): Promise<void> {
    if (disposed) return;
    if (player === boundPlayer && (player === null || reporter)) return;
    const captured = ++generation;
    reporter?.release();
    reporter = null;
    boundPlayer = player;
    if (!player) {
      status.value = "idle";
      return;
    }
    status.value = "loading";
    try {
      const acquired = await acquireWatchReporter({
        player,
        loadEngine: options.loadEngine,
        ...(options.scope ? { scope: options.scope } : {}),
      });
      if (disposed || captured !== generation) {
        acquired.release();
        return;
      }
      reporter = acquired;
      applyTarget();
      status.value = "active";
    } catch {
      if (captured === generation) status.value = "failed";
    }
  }

  function setTarget(next: WatchTarget | null): void {
    target = next;
    applyTarget();
  }

  if (getCurrentScope()) {
    onScopeDispose(() => {
      disposed = true;
      generation += 1;
      reporter?.release();
      reporter = null;
    });
  }

  return { attach, setTarget, status };
}
