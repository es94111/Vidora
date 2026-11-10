/**
 * Classic-engine script loader (計畫 5.4, X30).
 *
 * The legacy engines (captions / player-controls / chapters / watch-activity)
 * publish `Vidora*` globals from classic scripts. Timing must not depend on the
 * accidental interplay of `defer` and module evaluation: every load resolves an
 * explicit promise that completes only after the script's `load` event *and* an
 * API-readiness check on the expected global. Loads are deduplicated per
 * document, failures are diagnosable (script-error / timeout / api-missing) and
 * a failed load may be retried while a successful one never re-executes.
 */

export interface EngineSpec {
  /** Same-origin classic script URL, e.g. `/static/captions.js`. */
  url: string;
  /** Global the script must publish, e.g. `VidoraCaptions`. */
  globalName: string;
}

export type EngineLoadFailure = "script-error" | "timeout" | "api-missing" | "cancelled";

export interface EngineLoadError {
  kind: "engine-load";
  reason: EngineLoadFailure;
  url: string;
  globalName: string;
  message: string;
}

export function isEngineLoadError(value: unknown): value is EngineLoadError {
  return typeof value === "object" && value !== null && (value as { kind?: unknown }).kind === "engine-load";
}

export interface EngineLoaderDeps {
  doc?: Document;
  win?: Window & typeof globalThis;
  timeoutMs?: number;
}

export interface EngineLoader {
  /** Loads every spec (deduplicated) and resolves once all APIs are ready. */
  load(specs: readonly EngineSpec[]): Promise<void>;
  /** Cancels pending loads (their scripts are removed); loaded engines stay. */
  dispose(): void;
}

const DEFAULT_ENGINE_TIMEOUT_MS = 10_000;

/** Per-document registry: two loaders on one page share one script per engine. */
const registries = new WeakMap<Document, Map<string, Promise<void>>>();

// In-flight bookkeeping per document: who is interested in a pending shared
// load, and how to cancel it. A load is cancelled only when its last
// interested loader lets go — one component unmounting must not tear down a
// peer's engine (5.4.6).
interface PendingLoad {
  interested: Set<object>;
  cancel: () => void;
}
const pendingLoadsByDocument = new WeakMap<Document, Map<string, PendingLoad>>();

function loadError(reason: EngineLoadFailure, spec: EngineSpec): EngineLoadError {
  const message = reason === "script-error"
    ? `引擎腳本載入失敗：${spec.url}`
    : reason === "timeout"
      ? `引擎腳本載入逾時：${spec.url}`
      : reason === "cancelled"
        ? `引擎腳本載入已取消：${spec.url}`
        : `引擎腳本載入後缺少 ${spec.globalName} 全域介面（${spec.url}）`;
  return { kind: "engine-load", reason, url: spec.url, globalName: spec.globalName, message };
}

function apiReady(win: Window & typeof globalThis, globalName: string): boolean {
  const value: unknown = Reflect.get(win, globalName);
  return value !== undefined && value !== null;
}

export function createEngineLoader(deps: EngineLoaderDeps = {}): EngineLoader {
  const doc = deps.doc ?? document;
  const win = deps.win ?? window;
  const timeoutMs = deps.timeoutMs ?? DEFAULT_ENGINE_TIMEOUT_MS;
  const loaderToken = {};

  let registry = registries.get(doc);
  if (!registry) {
    registry = new Map<string, Promise<void>>();
    registries.set(doc, registry);
  }
  const documentRegistry = registry;
  const existingLoads = pendingLoadsByDocument.get(doc);
  const pendingLoads = existingLoads ?? new Map<string, PendingLoad>();
  if (!existingLoads) {
    pendingLoadsByDocument.set(doc, pendingLoads);
  }
  // Release hooks for the in-flight loads this loader is interested in (own
  // or joined); settled loads drop out (loaded engines stay shared).
  const ownLoads = new Map<string, () => void>();
  let disposed = false;

  function loadOne(spec: EngineSpec): Promise<void> {
    const key = `${spec.url}|${spec.globalName}`;
    const existing = documentRegistry.get(key);
    if (existing) {
      // Join the shared in-flight load instead of starting a second script.
      const pending = pendingLoads.get(key);
      if (pending) {
        pending.interested.add(loaderToken);
        ownLoads.set(key, () => releaseInterest(key));
      }
      return existing;
    }
    let cancelLoad: () => void = () => undefined;
    const work = new Promise<void>((resolve, reject) => {
      const script = doc.createElement("script");
      script.src = spec.url;
      script.async = false;
      const timer = setTimeout(() => {
        cleanup();
        script.remove();
        documentRegistry.delete(key);
        reject(loadError("timeout", spec));
      }, timeoutMs);
      const finishTimer = (): void => {
        clearTimeout(timer);
      };
      function cleanup(): void {
        script.removeEventListener("load", onLoad);
        script.removeEventListener("error", onError);
        finishTimer();
        // Settled loads are no longer in-flight work (5.4.6).
        pendingLoads.delete(key);
        ownLoads.delete(key);
      }
      function onLoad(): void {
        cleanup();
        if (apiReady(win, spec.globalName)) {
          resolve();
        } else {
          // X30: a script that loaded without its API is a diagnosable failure,
          // not a race to be papered over with setTimeout.
          documentRegistry.delete(key);
          reject(loadError("api-missing", spec));
        }
      }
      function onError(): void {
        cleanup();
        script.remove();
        documentRegistry.delete(key);
        reject(loadError("script-error", spec));
      }
      function cancel(): void {
        // Last-interest release (5.4.6): remove the script, free the registry
        // so a later load may retry, and fail loudly — never hang.
        cleanup();
        script.remove();
        documentRegistry.delete(key);
        reject(loadError("cancelled", spec));
      }
      cancelLoad = cancel;
      script.addEventListener("load", onLoad, { once: true });
      script.addEventListener("error", onError, { once: true });
      (doc.head ?? doc.documentElement).append(script);
    });
    // Keep the registry consistent even if nobody awaits this shared promise.
    const guarded = work.catch((error: unknown) => {
      if (documentRegistry.get(key) === guarded) documentRegistry.delete(key);
      throw error;
    });
    documentRegistry.set(key, guarded);
    pendingLoads.set(key, {
      interested: new Set<object>([loaderToken]),
      cancel: () => cancelLoad(),
    });
    ownLoads.set(key, () => releaseInterest(key));
    return guarded;
  }

  // Releases this loader's interest in a shared in-flight load; the load is
  // cancelled only once no interested loader remains.
  function releaseInterest(key: string): void {
    const pending = pendingLoads.get(key);
    if (!pending) return;
    pending.interested.delete(loaderToken);
    if (pending.interested.size === 0) {
      pendingLoads.delete(key);
      pending.cancel();
    }
  }

  return {
    async load(specs: readonly EngineSpec[]): Promise<void> {
      if (disposed) throw loadError("script-error", { url: "", globalName: "" });
      await Promise.all(specs.map((spec) => loadOne(spec)));
    },
    dispose(): void {
      disposed = true;
      // Release this loader's interest in every still-pending load. A shared
      // load keeps running (and keeps its timeout) for its remaining owners;
      // cancelled loads clear their own timer in cleanup().
      for (const release of [...ownLoads.values()]) release();
      ownLoads.clear();
    },
  };
}
