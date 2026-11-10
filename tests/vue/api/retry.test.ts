import { describe, expect, it } from "vitest";
import {
  backoffDelayMs,
  createRetryGate,
  rateLimitDelayMs,
  runOnce,
  runSafeRead,
} from "@/api/retry";
import { createCancelledError, createHttpError, createNetworkError, type ApiError, type ApiHttpError } from "@/api/errors";

// 計畫 5.3: only safe reads retry with backoff; 429 honours Retry-After; a
// cancellation is never retried; upload / Ask AI / admin operations use the
// runOnce entry and are never blindly resent (X11/X13/X29).

function httpError(status: number, retryAfterSeconds?: number): ApiHttpError {
  return createHttpError(status, retryAfterSeconds === undefined ? {} : { retry_after: retryAfterSeconds });
}

interface Recorder {
  sleeps: number[];
  sleep: (ms: number) => Promise<void>;
  random: () => number;
}

function recorder(): Recorder {
  const sleeps: number[] = [];
  return {
    sleeps,
    sleep: async (ms: number) => { sleeps.push(ms); },
    random: () => 0.5, // jitter factor 1.0 (0.8 + 0.4 × 0.5)
  };
}

describe("api/retry backoff (legacy retryDelay parity, app.ts:878-883)", () => {
  it("computes the 1s/2s/4s/8s-capped curve and 429 clamps", () => {
    expect(backoffDelayMs(1)).toBe(1000);
    expect(backoffDelayMs(2)).toBe(2000);
    expect(backoffDelayMs(3)).toBe(4000);
    expect(backoffDelayMs(4)).toBe(8000);
    expect(backoffDelayMs(9)).toBe(8000);
    expect(rateLimitDelayMs(httpError(429, 0.01))).toBe(1000); // below 1s clamps up
    expect(rateLimitDelayMs(httpError(429, 5))).toBe(5000);
    expect(rateLimitDelayMs(httpError(429, 600))).toBe(60_000); // above 60s clamps down
    expect(rateLimitDelayMs(httpError(429))).toBe(5000); // legacy default 5s
  });

  it("retries transient failures with backoff and succeeds", async () => {
    const record = recorder();
    let attempts = 0;
    const result = await runSafeRead(async () => {
      attempts += 1;
      if (attempts < 3) throw createNetworkError();
      return "ok";
    }, { sleep: record.sleep, random: record.random });
    expect(result).toBe("ok");
    expect(attempts).toBe(3);
    expect(record.sleeps).toEqual([1000, 2000]);
  });

  it("gives up after the attempt budget", async () => {
    const record = recorder();
    let attempts = 0;
    const error = await runSafeRead(async () => {
      attempts += 1;
      throw createNetworkError();
    }, { attempts: 2, sleep: record.sleep, random: record.random }).catch((cause: unknown) => cause);
    expect((error as ApiError).kind).toBe("network");
    expect(attempts).toBe(2);
    expect(record.sleeps).toEqual([1000]);
  });
});

describe("api/retry 429 handling (Retry-After respected)", () => {
  it("waits the server-mandated delay instead of hammering", async () => {
    const record = recorder();
    let attempts = 0;
    await runSafeRead(async () => {
      attempts += 1;
      if (attempts === 1) throw httpError(429, 7);
      return "ok";
    }, { sleep: record.sleep, random: record.random });
    expect(attempts).toBe(2);
    expect(record.sleeps).toEqual([7000]);
  });

  it("does not retry non-retryable HTTP causes (404)", async () => {
    const record = recorder();
    let attempts = 0;
    const error = await runSafeRead(async () => {
      attempts += 1;
      throw httpError(404);
    }, { sleep: record.sleep, random: record.random }).catch((cause: unknown) => cause);
    expect((error as ApiError).kind).toBe("http");
    expect(attempts).toBe(1);
    expect(record.sleeps).toEqual([]);
  });
});

describe("api/retry cancellation (G22)", () => {
  it("never retries a cancelled operation", async () => {
    const record = recorder();
    let attempts = 0;
    const error = await runSafeRead(async () => {
      attempts += 1;
      throw createCancelledError();
    }, { sleep: record.sleep, random: record.random }).catch((cause: unknown) => cause);
    expect((error as ApiError).kind).toBe("cancelled");
    expect(attempts).toBe(1);
  });

  it("stops before starting when the caller already aborted", async () => {
    const controller = new AbortController();
    controller.abort();
    let attempts = 0;
    const error = await runSafeRead(async () => {
      attempts += 1;
      return "unreachable";
    }, { signal: controller.signal }).catch((cause: unknown) => cause);
    expect((error as ApiError).kind).toBe("cancelled");
    expect(attempts).toBe(0);
  });
});

describe("api/retry gate (no burst when a countdown reaches zero)", () => {
  it("spaces concurrent attempts sharing one gate", async () => {
    let clock = 0;
    const now = () => clock;
    const sleep = async (ms: number) => { clock += ms; };
    const gate = createRetryGate({ spacingMs: 200, now, sleep });
    const starts: number[] = [];
    const one = runSafeRead(async () => {
      starts.push(now());
      return 1;
    }, { gate, sleep, random: () => 0.5 });
    const two = runSafeRead(async () => {
      starts.push(now());
      return 2;
    }, { gate, sleep, random: () => 0.5 });
    await Promise.all([one, two]);
    starts.sort((left, right) => left - right);
    expect(starts[1] - starts[0]).toBeGreaterThanOrEqual(200);
  });

  it("postpones every waiting caller for the server cooldown", async () => {
    let clock = 0;
    const now = () => clock;
    const sleep = async (ms: number) => { clock += ms; };
    const gate = createRetryGate({ spacingMs: 0, now, sleep });
    gate.postponeUntil(clock + 5000); // e.g. 429 Retry-After: 5
    const starts: number[] = [];
    await runSafeRead(async () => { starts.push(now()); return 1; }, { gate, sleep, random: () => 0.5 });
    expect(starts[0]).toBeGreaterThanOrEqual(5000);
  });
});

describe("api/retry runOnce entry (uploads / Ask AI / admin, X11/X13/X29)", () => {
  it("never re-sends, even for transient failures", async () => {
    let attempts = 0;
    const error = await runOnce(async () => {
      attempts += 1;
      throw createNetworkError();
    }).catch((cause: unknown) => cause);
    expect((error as ApiError).kind).toBe("network");
    expect(attempts).toBe(1);
  });

  it("normalizes aborts to the cancelled kind", async () => {
    const error = await runOnce(async () => {
      throw Object.assign(new Error("aborted"), { name: "AbortError" });
    }).catch((cause: unknown) => cause);
    expect((error as ApiError).kind).toBe("cancelled");
  });
});
