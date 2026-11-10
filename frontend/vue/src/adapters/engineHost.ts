/**
 * Symmetric engine-host lifecycle helpers (計畫 5.4.5-5.4.6, P13, G12/G13).
 *
 * Two classic engines (`VidoraPlayerControls`, `VidoraChapters`) predate the
 * migration and expose no `destroy()`. The plan (5.4.6) requires the adapter
 * layer to supply the missing half of their lifecycle before Vue hosts may
 * mount them repeatedly — 100 mount/unmount cycles must not accumulate a
 * single listener, timer, observer or object URL (P13).
 *
 * - captureEventRegistrations: runs the synchronous engine `create()` with
 *   `EventTarget.prototype.addEventListener` instrumented, so *every*
 *   registration the engine performs — on our elements, engine-internal nodes,
 *   `document` or `window` — is recorded and can be removed symmetrically on
 *   unmount. The prototype is restored in `finally`; only the synchronous
 *   `create()` call is ever wrapped.
 * - createDisposalScope: one unmount ledger for adapter-owned work — DOM
 *   listeners, timers, object URLs, observers, AbortControllers and arbitrary
 *   cleanups — disposed exactly once.
 */

export interface ListenerRegistration {
  target: EventTarget;
  type: string;
  listener: EventListenerOrEventListenerObject;
  capture: boolean;
}

export interface CapturedRun<T> {
  value: T;
  removeListeners: () => void;
  registrations: readonly ListenerRegistration[];
}

type AddEventListener = (
  type: string,
  listener: EventListenerOrEventListenerObject,
  options?: boolean | AddEventListenerOptions,
) => void;

/**
 * Record every `addEventListener` performed while `run` executes, and return
 * a remover that detaches them all (idempotent). Used to give destroy-less
 * engines a symmetric teardown without editing the classic sources.
 *
 * Delegation happens before recording: a receiver the underlying platform
 * refuses (some test hosts proxy `window`) throws without leaving a record,
 * and the call is then retried through the target's own binding — exactly one
 * registration is recorded per accepted listener either way.
 */
export function captureEventRegistrations<T>(run: () => T): CapturedRun<T> {
  const prototype = EventTarget.prototype as { addEventListener: AddEventListener };
  const original = prototype.addEventListener;
  const registrations: ListenerRegistration[] = [];
  prototype.addEventListener = function capturedAdd(
    this: EventTarget,
    type: string,
    listener: EventListenerOrEventListenerObject,
    options?: boolean | AddEventListenerOptions,
  ): void {
    const capture = typeof options === "boolean" ? options : options?.capture === true;
    original.call(this, type, listener, options);
    registrations.push({ target: this, type, listener, capture });
  };
  let value: T;
  try {
    value = run();
  } finally {
    prototype.addEventListener = original;
  }
  return {
    value,
    registrations,
    removeListeners(): void {
      for (const entry of registrations) {
        entry.target.removeEventListener(entry.type, entry.listener, entry.capture);
      }
      registrations.length = 0;
    },
  };
}

export interface TrackedObserver {
  disconnect(): void;
}

export interface DisposalScope {
  readonly disposed: boolean;
  addEventListener(
    target: EventTarget,
    type: string,
    listener: EventListenerOrEventListenerObject,
    options?: boolean | AddEventListenerOptions,
  ): void;
  /** Timer that is cleared automatically on dispose and forgotten once run. */
  setTimer(handler: () => void, timeoutMs: number): void;
  /** Object URL revoked automatically on dispose (5.4.6). */
  trackObjectUrl(url: string): void;
  /** ResizeObserver/MutationObserver disconnected automatically on dispose. */
  trackObserver(observer: TrackedObserver): void;
  /** AbortController aborted automatically on dispose (adapter-owned fetches). */
  createAbortController(): AbortController;
  onDispose(cleanup: () => void): void;
  dispose(): void;
}

export interface DisposalScopeDeps {
  win?: Window & typeof globalThis;
}

export function createDisposalScope(deps: DisposalScopeDeps = {}): DisposalScope {
  const win = (): (Window & typeof globalThis) => deps.win ?? window;
  const cleanups: Array<() => void> = [];
  let disposed = false;

  function guard(cleanup: () => void): void {
    if (disposed) {
      cleanup();
      return;
    }
    cleanups.push(cleanup);
  }

  return {
    get disposed(): boolean {
      return disposed;
    },
    addEventListener(target, type, listener, options): void {
      const capture = typeof options === "boolean" ? options : options?.capture === true;
      target.addEventListener(type, listener, options);
      guard(() => target.removeEventListener(type, listener, capture));
    },
    setTimer(handler, timeoutMs): void {
      const host = win();
      let id: ReturnType<typeof setTimeout> | null = host.setTimeout(() => {
        id = null;
        handler();
      }, timeoutMs);
      guard(() => {
        if (id !== null) host.clearTimeout(id);
      });
    },
    trackObjectUrl(url): void {
      guard(() => globalThis.URL?.revokeObjectURL?.(url));
    },
    trackObserver(observer): void {
      guard(() => observer.disconnect());
    },
    createAbortController(): AbortController {
      const controller = new AbortController();
      guard(() => controller.abort());
      return controller;
    },
    onDispose(cleanup): void {
      guard(cleanup);
    },
    dispose(): void {
      if (disposed) return;
      disposed = true;
      // LIFO: later registrations unwind first, mirroring mount order.
      while (cleanups.length > 0) {
        const cleanup = cleanups.pop();
        try {
          cleanup?.();
        } catch {
          // One failing teardown must not strand the rest (5.4.6).
        }
      }
    },
  };
}
