import { afterEach, describe, expect, it, vi } from "vitest";
import { effectScope } from "vue";
import { usePoller } from "@/composables/usePoller";
import { createCancelledError } from "@/api/errors";

// 計畫 G13/G24/N04: one polling owner per loop, timers cleared on unmount,
// no request ever fires after unmount, mount/unmount cycles don't accumulate
// timers, and a stop/unmount cancellation is not an error.

afterEach(() => {
  vi.useRealTimers();
});

describe("composables/usePoller loop behaviour", () => {
  it("polls at the interval, one tick at a time (G13)", async () => {
    vi.useFakeTimers();
    let active = 0;
    let maxActive = 0;
    let calls = 0;
    const scope = effectScope();
    scope.run(() => {
      usePoller(async () => {
        calls += 1;
        active += 1;
        maxActive = Math.max(maxActive, active);
        await new Promise((resolve) => setTimeout(resolve, 1500)); // slower than the interval
        active -= 1;
      }, { intervalMs: 1000 }).start();
    });
    await vi.advanceTimersByTimeAsync(0);
    expect(calls).toBe(1);
    await vi.advanceTimersByTimeAsync(4000);
    expect(calls).toBe(2); // next tick only after the previous settles
    expect(maxActive).toBe(1); // never overlapping
    scope.stop();
    await vi.advanceTimersByTimeAsync(5000);
    expect(calls).toBe(2);
  });

  it("fires no request after unmount and leaves no timers behind (N04/G24)", async () => {
    vi.useFakeTimers();
    let calls = 0;
    for (let cycle = 0; cycle < 5; cycle += 1) {
      const scope = effectScope();
      scope.run(() => {
        usePoller(async () => { calls += 1; }, { intervalMs: 1000 }).start();
      });
      await vi.advanceTimersByTimeAsync(0);
      scope.stop(); // mount → unmount loop
      await vi.advanceTimersByTimeAsync(10_000);
    }
    expect(calls).toBe(5); // exactly one call per mount, none after unmount
    expect(vi.getTimerCount()).toBe(0); // cycles do not accumulate timers
  });

  it("aborts in-flight work on stop and treats it as a non-error (G22)", async () => {
    vi.useFakeTimers();
    const errors: unknown[] = [];
    let aborted = false;
    const scope = effectScope();
    const poller = scope.run(() => usePoller(async (signal) => {
      await new Promise((_resolve, reject) => {
        signal.addEventListener("abort", () => {
          aborted = true;
          reject(createCancelledError());
        });
      });
    }, { intervalMs: 1000, onError: (error) => errors.push(error) }))!;
    poller.start();
    await vi.advanceTimersByTimeAsync(0);
    poller.stop();
    await vi.advanceTimersByTimeAsync(0);
    expect(aborted).toBe(true);
    expect(errors).toEqual([]); // cancellation is not a failure (U05/G22)
    expect(poller.running.value).toBe(false);
    scope.stop();
  });

  it("reports task failures through onError without stopping the loop", async () => {
    vi.useFakeTimers();
    const errors: unknown[] = [];
    let calls = 0;
    const scope = effectScope();
    scope.run(() => {
      usePoller(async () => {
        calls += 1;
        if (calls === 1) throw new Error("boom");
      }, { intervalMs: 1000, onError: (error) => errors.push(error) }).start();
    });
    await vi.advanceTimersByTimeAsync(1500);
    expect(calls).toBe(2);
    expect(errors.length).toBe(1);
    scope.stop();
  });
});

describe("composables/usePoller restart during in-flight work (G13)", () => {
  it("stop()→start() while a tick settles keeps exactly one chain", async () => {
    vi.useFakeTimers();
    let calls = 0;
    let active = 0;
    let maxActive = 0;
    let release: (() => void) | null = null;
    const poller = usePoller(async () => {
      calls += 1;
      active += 1;
      maxActive = Math.max(maxActive, active);
      if (calls === 1) {
        // First tick stays in flight across the stop()/start() cycle below.
        await new Promise<void>((resolve) => { release = resolve; });
      }
      active -= 1;
    }, { intervalMs: 1000 });
    poller.start();
    await vi.advanceTimersByTimeAsync(0); // tick #1 in flight
    expect(calls).toBe(1);
    poller.stop();
    poller.start(); // restart before tick #1 settles
    await vi.advanceTimersByTimeAsync(5000);
    expect(maxActive).toBe(1); // the new chain must wait for the stale tick
    expect(calls).toBe(1);
    release?.();
    release = null;
    await vi.advanceTimersByTimeAsync(0);
    expect(calls).toBe(2); // exactly one continuation after the stale tick
    await vi.advanceTimersByTimeAsync(3000);
    expect(calls).toBe(5); // one tick per interval — not two chains
    expect(maxActive).toBe(1);
    poller.stop();
  });
});
