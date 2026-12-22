/**
 * Scoped poller (計畫 P2 step 5, G13/G24, N04).
 *
 * One owner per polling loop: the next tick is scheduled only after the
 * previous one settles (no overlap, no request bursts), every cycle runs under
 * its own AbortController, and `stop()` (also wired to onScopeDispose) clears
 * the timer and aborts in-flight work. Repeated mount/unmount cycles never
 * accumulate timers and never issue a request after unmount.
 */
import { getCurrentScope, onScopeDispose, ref, type Ref } from "vue";
import { isCancelled } from "../api/errors";

export interface PollerOptions {
  /** A function is read again after every tick, so a loop can speed up while there is something to watch. */
  intervalMs: number | (() => number);
  /** Run the first tick immediately (default true). */
  immediate?: boolean;
  onError?: (error: unknown) => void;
}

export interface Poller {
  start(): void;
  stop(): void;
  running: Ref<boolean>;
}

export function usePoller(
  task: (signal: AbortSignal) => Promise<void>,
  options: PollerOptions,
): Poller {
  const { intervalMs: interval } = options;
  const intervalMs = (): number => Math.max(0, typeof interval === "function" ? interval() : interval);
  const immediate = options.immediate ?? true;
  const running = ref(false);
  let timer: ReturnType<typeof setTimeout> | null = null;
  let controller: AbortController | null = null;
  let stopped = true;
  let inFlight = false;
  // Generation token: a stop()/start() cycle must not leave the superseded
  // chain's settling tick re-scheduling itself alongside the new chain (G13).
  let generation = 0;
  let deferredRestart = false;

  function schedule(delayMs: number): void {
    if (stopped) return;
    timer = setTimeout(() => {
      timer = null;
      void tick();
    }, delayMs);
  }

  async function tick(): Promise<void> {
    if (stopped) return;
    const run = generation;
    controller = new AbortController();
    const current = controller;
    inFlight = true;
    try {
      await task(current.signal);
    } catch (error) {
      // Cancellation from stop()/unmount is expected — never an error (G22).
      if (!current.signal.aborted && !isCancelled(error) && options.onError) options.onError(error);
    } finally {
      if (controller === current) controller = null;
      inFlight = false;
    }
    if (run !== generation) {
      // Superseded while settling: hand the schedule to the restarted chain,
      // and only once this tick has settled, so two chains never overlap.
      if (!stopped && deferredRestart) {
        deferredRestart = false;
        schedule(0);
      }
      return;
    }
    schedule(intervalMs());
  }

  function start(): void {
    if (!stopped) return;
    stopped = false;
    generation += 1;
    running.value = true;
    if (inFlight) deferredRestart = true;
    else schedule(immediate ? 0 : intervalMs());
  }

  function stop(): void {
    stopped = true;
    generation += 1;
    deferredRestart = false;
    running.value = false;
    if (timer !== null) {
      clearTimeout(timer);
      timer = null;
    }
    controller?.abort();
    controller = null;
  }

  if (getCurrentScope()) {
    onScopeDispose(() => {
      // A poller stopped by unmount must not surface its in-flight cancellation
      // as an error (G22); the tick loop already filters aborted signals.
      stop();
    });
  }

  return { start, stop, running };
}
