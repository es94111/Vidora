/**
 * Share playback-position tracker — S12/X27/share.ts:507-607.
 *
 * - 「看完」 keeps the legacy 1.5 s completion window (never a restore target);
 * - restore order is the update-resume envelope first (X27: page/source/validity
 *   re-verified via core/playerResume before any seek, consume-after-apply),
 *   then this share's saved position — a stale or foreign entry never moves
 *   the play head and a late response never lands on another source (X10);
 * - saves are gated on a completed restore (S12: loading metadata is not a
 *   watch and cannot overwrite the stored spot).
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  createShareProgressTracker,
  playbackCompleted,
  type ResumeEnvelopeSeam,
  type ShareProgressContext,
} from "@/features/sharing/viewer/shareProgress";
import { fingerprintSource, type ResumePosition, type SourceHasher } from "@/core/updateResume";

/** Deterministic SHA stand-in: every identity hashes to `1a` × 32. */
const fakeSubtle: SourceHasher = {
  digest: () => {
    const buffer = new ArrayBuffer(32);
    new Uint8Array(buffer).fill(0x1a);
    return Promise.resolve(buffer);
  },
};

function fakePlayer(duration = 120): HTMLVideoElement & {
  currentTime: number;
  readyState: number;
  seeking: boolean;
  listeners: Map<string, () => void>;
} {
  const player = {
    currentTime: 0,
    readyState: 1,
    seeking: false,
    duration,
    paused: true,
    playbackRate: 1,
    listeners: new Map<string, () => void>(),
    addEventListener(type: string, handler: () => void) {
      this.listeners.set(type, handler);
    },
    removeEventListener(type: string) {
      this.listeners.delete(type);
    },
    play: () => Promise.resolve(),
    pause: () => undefined,
  };
  return player as unknown as HTMLVideoElement & {
    currentTime: number;
    readyState: number;
    seeking: boolean;
    listeners: Map<string, () => void>;
  };
}

const CONTEXT_A: ShareProgressContext = {
  generation: 1,
  action: "progress",
  videoKey: "video-a",
  mediaIdentity: "http://localhost/s/tok-test/media",
};
const CONTEXT_B: ShareProgressContext = {
  generation: 1,
  action: "videos/video-b/progress",
  videoKey: "video-b",
  mediaIdentity: "http://localhost/s/tok-test/videos/video-b/media",
};

interface TrackerHarness {
  player: ReturnType<typeof fakePlayer>;
  context: ShareProgressContext | null;
  saved: { positionMs: number; keepalive: boolean }[];
  positions: { videoKey: string; positionMs: number }[];
  restored: ResumePosition | null;
  consumed: string[];
  loaded: number | null;
  failLoad: boolean;
  loadGate: Promise<void> | null;
  tracker: ReturnType<typeof createShareProgressTracker>;
}

function trackerHarness(options: {
  context?: ShareProgressContext | null;
  loaded?: number | null;
  restored?: ResumePosition | null;
  duration?: number;
} = {}): TrackerHarness {
  const harness: TrackerHarness = {
    player: fakePlayer(options.duration ?? 120),
    context: options.context === undefined ? CONTEXT_A : options.context,
    saved: [],
    positions: [],
    restored: options.restored ?? null,
    consumed: [],
    loaded: options.loaded === undefined ? null : options.loaded,
    failLoad: false,
    loadGate: null,
    tracker: null as unknown as ReturnType<typeof createShareProgressTracker>,
  };
  const seam: ResumeEnvelopeSeam = {
    restorePosition: () => Promise.resolve(harness.restored),
    consumeResume: (_playerId, sourceHash) => {
      harness.consumed.push(sourceHash);
      return Promise.resolve();
    },
  };
  harness.tracker = createShareProgressTracker({
    loadPosition: async () => {
      if (harness.loadGate) await harness.loadGate;
      if (harness.failLoad) throw new Error("offline");
      return harness.loaded;
    },
    savePosition: (positionMs, keepalive) => {
      harness.saved.push({ positionMs, keepalive });
    },
    resume: seam,
    playerId: "sharedVideo",
    player: () => harness.player,
    context: () => harness.context,
    onPosition: (videoKey, positionMs) => {
      harness.positions.push({ videoKey, positionMs });
    },
    subtle: fakeSubtle,
  });
  return harness;
}

async function flushRestore(): Promise<void> {
  for (let index = 0; index < 6; index += 1) await Promise.resolve();
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("playbackCompleted — the legacy 1.5 s completion window (share.ts:511-515)", () => {
  it("keeps the boundary semantics", () => {
    expect(playbackCompleted(58_500, 60_000)).toBe(true);
    expect(playbackCompleted(58_499, 60_000)).toBe(false);
    expect(playbackCompleted(0, 60_000)).toBe(false);
    expect(playbackCompleted(59_000, 0)).toBe(false);
    expect(playbackCompleted(59_000, Number.NaN)).toBe(false);
  });
});

describe("X27 resume envelope verification", () => {
  const expectedHash = "1a".repeat(32);

  it("computes the legacy source fingerprint (64-hex, URL-free)", async () => {
    expect(await fingerprintSource(CONTEXT_A.mediaIdentity, fakeSubtle)).toBe(expectedHash);
  });

  it("captures the live {time, rate, paused} for the pre-reload envelope (update-notice.ts:312-318)", async () => {
    const harness = trackerHarness();
    harness.player.currentTime = 91.5;
    harness.player.playbackRate = 1.5;
    // `paused` stays true from the fake player.
    await expect(harness.tracker.captureResumePosition()).resolves.toEqual({
      id: "sharedVideo",
      source: expectedHash,
      time: 91.5,
      rate: 1.5,
      paused: true,
    });
  });

  it("captures nothing without a live media identity (D04)", async () => {
    const harness = trackerHarness({ context: null });
    await expect(harness.tracker.captureResumePosition()).resolves.toBeNull();
  });

  it("applies an envelope entry only after id+source re-verification and consumes it", async () => {
    const position: ResumePosition = {
      id: "sharedVideo",
      source: expectedHash,
      time: 30,
      rate: 1.5,
      paused: true,
    };
    const harness = trackerHarness({ restored: position, loaded: 90_000 });
    harness.tracker.beginRestore();
    await flushRestore();
    expect(harness.player.currentTime).toBe(30);
    expect(harness.consumed).toEqual([expectedHash]);
  });

  it("never seeks on a foreign source fingerprint and never consumes (X27)", async () => {
    const position: ResumePosition = {
      id: "sharedVideo",
      source: "f".repeat(64),
      time: 30,
      rate: 1,
      paused: false,
    };
    const harness = trackerHarness({ restored: position, loaded: 90_000 });
    harness.tracker.beginRestore();
    await flushRestore();
    // The envelope entry is foreign → the saved share position takes over
    // (legacy clamp: min(position, duration - 0.25s)).
    expect(harness.player.currentTime).toBe(90);
    expect(harness.consumed).toEqual([]);
  });

  it("keeps the 1.5 s completion rule for the saved share position", async () => {
    const inWindow = trackerHarness({ loaded: 88_600, duration: 90 });
    inWindow.tracker.beginRestore();
    await flushRestore();
    // 88.6 s of 90 s is within the final 1.5 s → completion, not a restore.
    expect(inWindow.player.currentTime).toBe(0);

    const partial = trackerHarness({ loaded: 20_000, duration: 90 });
    partial.tracker.beginRestore();
    await flushRestore();
    expect(partial.player.currentTime).toBe(20);
    expect(partial.positions).toEqual([{ videoKey: "video-a", positionMs: 20_000 }]);
    expect(partial.tracker.ready()).toBe(true);
  });
});

describe("save gating and debounce (share.ts:575-623)", () => {
  it("keeps saves gated until the restore chain completed (S12)", async () => {
    const harness = trackerHarness({ loaded: 20_000 });
    harness.tracker.queue(true);
    expect(harness.saved).toEqual([]);
    harness.tracker.beginRestore();
    await flushRestore();
    harness.player.currentTime = 42.5;
    harness.tracker.queue(true);
    expect(harness.saved).toEqual([{ positionMs: 42_500, keepalive: false }]);
  });

  it("debounces timeupdate saves into one 4s timer and flushes keepalive on pagehide", async () => {
    const harness = trackerHarness({ loaded: 1_000 });
    harness.tracker.beginRestore();
    await flushRestore();
    harness.player.currentTime = 10;
    harness.tracker.queue();
    harness.player.currentTime = 11;
    harness.tracker.queue();
    expect(harness.saved).toEqual([]);
    await vi.advanceTimersByTimeAsync(4_000);
    expect(harness.saved).toEqual([{ positionMs: 11_000, keepalive: false }]);
    harness.tracker.flushKeepalive();
    expect(harness.saved[1]).toEqual({ positionMs: 11_000, keepalive: true });
    harness.tracker.reset();
    await vi.advanceTimersByTimeAsync(40_000);
    expect(harness.saved).toHaveLength(2);
  });

  it("never saves while seeking or without metadata (share.ts:583)", async () => {
    const harness = trackerHarness({ loaded: 20_000 });
    harness.tracker.beginRestore();
    await flushRestore();
    harness.player.seeking = true;
    harness.tracker.queue(true);
    expect(harness.saved).toEqual([]);
    harness.player.seeking = false;
    harness.player.readyState = 0;
    harness.tracker.queue(true);
    expect(harness.saved).toEqual([]);
  });
});

describe("X10 late responses never land on another source", () => {
  it("drops a late restore after the viewer switched videos", async () => {
    let release: (() => void) | null = null;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const harness = trackerHarness({ loaded: 20_000 });
    harness.loadGate = gate;
    harness.tracker.beginRestore();
    // The viewer selects video B while video A's progress GET is in flight.
    harness.context = CONTEXT_B;
    (release as unknown as () => void)();
    await flushRestore();
    // A's restore neither seeks on B's source nor writes A's position into
    // B's list state (S07 per-video isolation).
    expect(harness.player.currentTime).toBe(0);
    expect(harness.positions).toEqual([]);
  });

  it("drops a restore whose generation was reset (share restart)", async () => {
    let release: (() => void) | null = null;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const harness = trackerHarness({ loaded: 20_000 });
    harness.loadGate = gate;
    harness.tracker.beginRestore();
    harness.context = null; // reset()/stopPlayback cleared the scope
    (release as unknown as () => void)();
    await flushRestore();
    expect(harness.player.currentTime).toBe(0);
    expect(harness.positions).toEqual([]);
    expect(harness.tracker.ready()).toBe(false);
  });
});
