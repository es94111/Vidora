/**
 * Player-side frame capture — X22 (the video/moment/image triple is fixed at
 * capture time and never drifts) plus the legacy readiness/wait semantics
 * (app.ts:4276-4340).
 *
 * jsdom has no 2D canvas, so `getContext`/`toDataURL` are stubbed; everything
 * else (readiness rules, event wiring, timers, aborts) runs for real.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  askFrameReady,
  captureAskFrame,
  createVideoFrameSource,
  waitForAskFrame,
} from "@/features/ask/frameCapture";
import { ASK_MESSAGES } from "@/features/ask/askCopy";

type Listener = () => void;

class FakeVideo {
  hidden = false;
  error: { code: number } | null = null;
  seeking = false;
  videoWidth = 640;
  videoHeight = 360;
  readyState = 4;
  currentTime = 0;
  preload = "metadata";
  listeners = new Map<string, Set<Listener>>();

  addEventListener(type: string, listener: Listener): void {
    const set = this.listeners.get(type) ?? new Set<Listener>();
    set.add(listener);
    this.listeners.set(type, set);
  }

  removeEventListener(type: string, listener: Listener): void {
    this.listeners.get(type)?.delete(listener);
  }

  dispatch(type: string): void {
    for (const listener of [...(this.listeners.get(type) ?? [])]) listener();
  }

  listenerCount(type: string): number {
    return this.listeners.get(type)?.size ?? 0;
  }

  asVideo(): HTMLVideoElement {
    return this as unknown as HTMLVideoElement;
  }
}

let drawn: unknown[] = [];
let dataUrl: string;

beforeEach(() => {
  drawn = [];
  dataUrl = "data:image/jpeg;base64,AAAA";
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({
    drawImage: (...args: unknown[]) => {
      drawn.push(args);
    },
  } as unknown as CanvasRenderingContext2D);
  vi.spyOn(HTMLCanvasElement.prototype, "toDataURL").mockImplementation(() => dataUrl);
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe("X22 — capture freezes the video/moment/image triple", () => {
  it("reads the moment at capture time; playback cannot move a taken triple", () => {
    const player = new FakeVideo();
    player.currentTime = 30;
    const first = captureAskFrame(player.asVideo(), "A");
    expect(first).toEqual({ videoId: "A", timeMs: 30_000, dataUrl: "data:image/jpeg;base64,AAAA" });

    // Continuing playback must not move the taken context (X22).
    player.currentTime = 45;
    expect(first.timeMs).toBe(30_000);
    const second = captureAskFrame(player.asVideo(), "A");
    expect(second.timeMs).toBe(45_000);
    expect(drawn).toHaveLength(2);
  });

  it("the seam captures atomically against the player's current video id", () => {
    const player = new FakeVideo();
    player.currentTime = 12.34;
    let id = "A";
    const source = createVideoFrameSource(() => player.asVideo(), () => id);
    const snapshot = source.capture();
    expect(snapshot).toEqual({ videoId: "A", timeMs: 12_340, dataUrl: "data:image/jpeg;base64,AAAA" });
    id = "B";
    expect(source.capture().videoId).toBe("B");
    expect(source.playheadMs()).toBe(12_340);
    expect(source.isReady()).toBe(true);
    player.readyState = 1;
    expect(source.isReady()).toBe(false);
  });
});

describe("capture readiness and failures (app.ts:4276-4279, :4312-4323)", () => {
  it("needs a decoded, dimensioned frame that is not seeking", () => {
    const player = new FakeVideo();
    expect(askFrameReady(player.asVideo())).toBe(true);
    player.seeking = true;
    expect(askFrameReady(player.asVideo())).toBe(false);
    player.seeking = false;
    player.videoWidth = 0;
    expect(askFrameReady(player.asVideo())).toBe(false);
    player.videoWidth = 640;
    player.readyState = 1;
    expect(askFrameReady(player.asVideo())).toBe(false);
  });

  it("keeps the legacy capture error copy", () => {
    const player = new FakeVideo();
    player.readyState = 0;
    expect(() => captureAskFrame(player.asVideo(), "A")).toThrow(ASK_MESSAGES.frameNotReady);
    expect(() => captureAskFrame(null, "A")).toThrow(ASK_MESSAGES.frameNotReady);
    player.readyState = 4;
    dataUrl = "";
    expect(() => captureAskFrame(player.asVideo(), "A")).toThrow(ASK_MESSAGES.frameInvalid);
  });
});

describe("waitForAskFrame (app.ts:4281-4310)", () => {
  it("promotes preload, resolves on the first usable frame and cleans up", async () => {
    const player = new FakeVideo();
    player.readyState = 1;
    player.videoWidth = 0;
    const wait = waitForAskFrame(player.asVideo(), new AbortController().signal);
    expect(player.preload).toBe("auto");
    player.dispatch("loadeddata"); // still not usable
    player.videoWidth = 640;
    player.readyState = 2;
    player.dispatch("canplay");
    await expect(wait).resolves.toBeUndefined();
    expect(player.preload).toBe("metadata"); // the original policy is restored
    expect(player.listenerCount("canplay")).toBe(0);
    expect(player.listenerCount("error")).toBe(0);
  });

  it("an abort rejects with the cancel copy (the store turns it into a notice)", async () => {
    const player = new FakeVideo();
    player.readyState = 1;
    const controller = new AbortController();
    const wait = waitForAskFrame(player.asVideo(), controller.signal);
    controller.abort();
    await expect(wait).rejects.toThrow(ASK_MESSAGES.frameWaitCancelled);
  });

  it("a media failure or a five-second wait gives up with the legacy copy", async () => {
    vi.useFakeTimers();
    const failing = new FakeVideo();
    failing.readyState = 1;
    const wait = waitForAskFrame(failing.asVideo(), new AbortController().signal);
    failing.error = { code: 4 };
    failing.dispatch("error");
    await expect(wait).rejects.toThrow(ASK_MESSAGES.frameLoadFailed);

    const stuck = new FakeVideo();
    stuck.readyState = 1;
    const timeoutWait = waitForAskFrame(stuck.asVideo(), new AbortController().signal);
    vi.advanceTimersByTime(5000);
    await expect(timeoutWait).rejects.toThrow(ASK_MESSAGES.frameWaitTimeout);
  });
});
