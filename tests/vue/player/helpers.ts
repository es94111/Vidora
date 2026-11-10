/**
 * Shared jsdom test helpers for the player migration tests (計畫 G25).
 *
 * jsdom cannot decode media, so `play`/`pause`/`load` and the media state
 * getters are stubbed — but the event flow and the full lifecycle logic under
 * test always run for real: tests dispatch genuine media events and assert on
 * real listener/timer/observer/object-URL bookkeeping.
 */
import type { ResponseLike } from "@/api/transport";

export interface MediaState {
  duration: number;
  readyState: number;
  paused: boolean;
  ended: boolean;
  seeking: boolean;
  muted: boolean;
  volume: number;
  playbackRate: number;
  currentTime: number;
  hidden: boolean;
  error: { code: number } | null;
  canPlayTypes: Record<string, CanPlayTypeResult>;
}

export interface MediaCounters {
  play: number;
  pause: number;
  load: number;
}

export interface MediaStubEnv {
  /** Per-element stub state (lazily created with playable defaults). */
  state(element: HTMLVideoElement): MediaState;
  counters(element: HTMLVideoElement): MediaCounters;
  /** "reject" makes play() reject like an autoplay-policy refusal (G23). */
  setPlayBehavior(element: HTMLVideoElement, behavior: "resolve" | "reject"): void;
  configure(element: HTMLVideoElement, patch: Partial<MediaState>): void;
  restore(): void;
}

/**
 * Stub the media capability surface on `HTMLMediaElement.prototype` so even
 * elements created internally by components are covered. Only `play`/`pause`/
 * `load` and unreadable jsdom getters are faked — event dispatch, listener
 * bookkeeping and all lifecycle logic run for real (G25).
 */
export function installMediaStubEnv(): MediaStubEnv {
  const states = new WeakMap<HTMLVideoElement, MediaState>();
  const counters = new WeakMap<HTMLVideoElement, MediaCounters>();
  const behaviors = new WeakMap<HTMLVideoElement, "resolve" | "reject">();
  const prototype = HTMLMediaElement.prototype;
  const original = {
    play: prototype.play,
    pause: prototype.pause,
    load: prototype.load,
    canPlayType: prototype.canPlayType,
    descriptors: {} as Record<string, PropertyDescriptor | undefined>,
  };
  for (const key of ["duration", "readyState", "paused", "ended", "seeking", "currentTime", "playbackRate", "muted", "volume", "error"] as const) {
    original.descriptors[key] = Object.getOwnPropertyDescriptor(prototype, key);
    Object.defineProperty(prototype, key, {
      configurable: true,
      get(this: HTMLVideoElement): unknown {
        const state = envState(this);
        return key === "error" ? state.error : state[key];
      },
      set(this: HTMLVideoElement, value: unknown): void {
        const state = envState(this);
        if (key === "currentTime") state.currentTime = Number(value);
        else if (key === "playbackRate") state.playbackRate = Number(value);
        else if (key === "muted") state.muted = Boolean(value);
        else if (key === "volume") state.volume = Number(value);
        else if (key === "paused") state.paused = Boolean(value);
      },
    });
  }
  function envState(element: HTMLVideoElement): MediaState {
    let state = states.get(element);
    if (!state) {
      state = {
        duration: Number.NaN,
        readyState: 0,
        paused: true,
        ended: false,
        seeking: false,
        muted: false,
        volume: 1,
        playbackRate: 1,
        currentTime: 0,
        hidden: false,
        error: null,
        canPlayTypes: { 'video/webm; codecs="vp9, opus"': "probably", "video/mp4": "probably" },
      };
      states.set(element, state);
    }
    return state;
  }
  function envCounters(element: HTMLVideoElement): MediaCounters {
    let count = counters.get(element);
    if (!count) {
      count = { play: 0, pause: 0, load: 0 };
      counters.set(element, count);
    }
    return count;
  }
  prototype.play = function (this: HTMLVideoElement): Promise<void> {
    envCounters(this).play += 1;
    if (behaviors.get(this) === "reject") {
      return Promise.reject(new DOMException("play refused", "NotAllowedError"));
    }
    envState(this).paused = false;
    return Promise.resolve();
  };
  prototype.pause = function (this: HTMLVideoElement): void {
    envCounters(this).pause += 1;
    envState(this).paused = true;
  };
  prototype.load = function (this: HTMLVideoElement): void {
    envCounters(this).load += 1;
  };
  prototype.canPlayType = function (this: HTMLVideoElement, type: string): CanPlayTypeResult {
    return envState(this).canPlayTypes[type] ?? "";
  };
  return {
    state: envState,
    counters: envCounters,
    setPlayBehavior(element, behavior): void {
      behaviors.set(element, behavior);
    },
    configure(element, patch): void {
      Object.assign(envState(element), patch);
    },
    restore(): void {
      prototype.play = original.play;
      prototype.pause = original.pause;
      prototype.load = original.load;
      prototype.canPlayType = original.canPlayType;
      for (const key of Object.keys(original.descriptors)) {
        const descriptor = original.descriptors[key];
        if (descriptor) Object.defineProperty(prototype, key, descriptor);
        else Reflect.deleteProperty(prototype, key);
      }
    },
  };
}

export function createStubVideo(doc: Document = document): HTMLVideoElement {
  return doc.createElement("video");
}

/** Minimal TextTrack stand-in for jsdom's unimplemented track API (X20). */
export function installTrackStub(track: HTMLTrackElement): { mode: string } {
  const textTrack = { mode: "disabled" };
  Object.defineProperty(track, "track", { configurable: true, value: textTrack });
  return textTrack;
}

export interface TrackStubEnv {
  track(element: HTMLTrackElement): { mode: string };
  restore(): void;
}

/** Prototype-level TextTrack stub so internally created <track> elements work. */
export function installTrackStubEnv(): TrackStubEnv {
  const tracks = new WeakMap<HTMLTrackElement, { mode: string }>();
  const prototype = HTMLTrackElement.prototype;
  const original = Object.getOwnPropertyDescriptor(prototype, "track");
  function textTrack(element: HTMLTrackElement): { mode: string } {
    let track = tracks.get(element);
    if (!track) {
      track = { mode: "disabled" };
      tracks.set(element, track);
    }
    return track;
  }
  Object.defineProperty(prototype, "track", {
    configurable: true,
    get(this: HTMLTrackElement) {
      return textTrack(this);
    },
  });
  return {
    track: textTrack,
    restore(): void {
      if (original) Object.defineProperty(prototype, "track", original);
      else Reflect.deleteProperty(prototype, "track");
    },
  };
}

export interface ObjectUrlLedger {
  created: string[];
  revoked: string[];
  pending(): string[];
  restore(): void;
}

/** Count object URLs so lifecycle tests can assert full revocation (5.4.6). */
export function installObjectUrlLedger(): ObjectUrlLedger {
  const created: string[] = [];
  const revoked: string[] = [];
  const originalCreate = URL.createObjectURL;
  const originalRevoke = URL.revokeObjectURL;
  let counter = 0;
  URL.createObjectURL = (): string => {
    counter += 1;
    const url = `blob:vidora-test-${counter}`;
    created.push(url);
    return url;
  };
  URL.revokeObjectURL = (url: string): void => {
    revoked.push(url);
  };
  return {
    created,
    revoked,
    pending: () => created.filter((url) => !revoked.includes(url)),
    restore(): void {
      if (originalCreate) URL.createObjectURL = originalCreate;
      else Reflect.deleteProperty(URL, "createObjectURL");
      if (originalRevoke) URL.revokeObjectURL = originalRevoke;
      else Reflect.deleteProperty(URL, "revokeObjectURL");
    },
  };
}

export interface ListenerLedger {
  active: Set<string>;
  added: number;
  removed: number;
  restore(): void;
}

/**
 * Track live addEventListener/removeEventListener balance on the given
 * targets (P13: 100 mount/unmount cycles must not accumulate listeners).
 *
 * Counting wraps each target's own methods; delegation prefers the *current*
 * prototype method (so adapter capture wrappers stay in the loop) and falls
 * back to the target's original binding. The fallback covers test hosts whose
 * `window` proxy binds methods to an inner window that only accepts its own
 * receiver — there, prototype capture cannot see the registration (browsers
 * are unaffected) and removal symmetry relies on the engine's own destroy().
 */
export function installListenerLedger(targets: readonly EventTarget[]): ListenerLedger {
  const active = new Set<string>();
  const originals = targets.map((target) => ({
    target,
    add: target.addEventListener,
    remove: target.removeEventListener,
  }));
  const ledger: ListenerLedger = { active, added: 0, removed: 0, restore: () => undefined };
  let counter = 0;
  const keys = new WeakMap<EventListenerOrEventListenerObject, string>();
  for (const entry of originals) {
    entry.target.addEventListener = function (
      this: EventTarget,
      type: string,
      listener: EventListenerOrEventListenerObject,
      options?: boolean | AddEventListenerOptions,
    ): void {
      ledger.added += 1;
      if (!keys.has(listener)) {
        counter += 1;
        keys.set(listener, `listener-${counter}`);
      }
      active.add(`${type}:${String(keys.get(listener))}`);
      try {
        EventTarget.prototype.addEventListener.call(this, type, listener, options);
      } catch {
        entry.add.call(this, type, listener, options);
      }
    };
    entry.target.removeEventListener = function (
      this: EventTarget,
      type: string,
      listener: EventListenerOrEventListenerObject,
      options?: boolean | AddEventListenerOptions,
    ): void {
      ledger.removed += 1;
      const key = keys.get(listener);
      if (key) active.delete(`${type}:${key}`);
      try {
        EventTarget.prototype.removeEventListener.call(this, type, listener, options);
      } catch {
        entry.remove.call(this, type, listener, options);
      }
    };
  }
  ledger.restore = (): void => {
    for (const entry of originals) {
      entry.target.addEventListener = entry.add;
      entry.target.removeEventListener = entry.remove;
    }
  };
  return ledger;
}

export interface ObserverLedger {
  observed: number;
  disconnected: number;
  restore(): void;
}

/** Install a counting ResizeObserver (captions engine observes the player). */
export function installObserverLedger(): ObserverLedger {
  const ledger: ObserverLedger = { observed: 0, disconnected: 0, restore: () => undefined };
  class CountingObserver {
    observe(): void {
      ledger.observed += 1;
    }
    unobserve(): void {
      ledger.disconnected += 1;
    }
    disconnect(): void {
      ledger.disconnected += 1;
    }
  }
  const hadObserver = "ResizeObserver" in globalThis;
  const original = Reflect.get(globalThis, "ResizeObserver");
  Reflect.set(globalThis, "ResizeObserver", CountingObserver);
  ledger.restore = (): void => {
    if (hadObserver) Reflect.set(globalThis, "ResizeObserver", original);
    else Reflect.deleteProperty(globalThis, "ResizeObserver");
  };
  return ledger;
}

export function flushMicrotasks(): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, 0);
  });
}

/** Dispatch a real media event on the element. */
export function fire(element: EventTarget, type: string): void {
  element.dispatchEvent(new Event(type));
}

/** Simple deferred promise for async seams (resume lookups, polls, fetches). */
export interface Deferred<T> {
  promise: Promise<T>;
  resolve(value: T): void;
  reject(reason: unknown): void;
}

export function deferred<T>(): Deferred<T> {
  let resolve: (value: T) => void = () => undefined;
  let reject: (reason: unknown) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

/** ResponseLike double for api/transport: JSON body, real ok/status/text. */
export function jsonResponse(payload: unknown, status = 200): ResponseLike {
  const text = JSON.stringify(payload);
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: new Headers({ "content-type": "application/json" }),
    text: () => Promise.resolve(text),
    blob: () => Promise.resolve(new Blob([text])),
    json: () => Promise.resolve(payload),
  };
}
