/**
 * Backoff retry for safe reads only (計畫 5.3).
 *
 * ┌─ 不可使用本重試器的入口（必須走 runOnce）──────────────────────┐
 * │ · 上傳 chunk／complete（5.7、X13）：重試前必須先查 server offset；    │
 * │ · Ask AI 推論（5.3 末段、X11）：依原 request／generation 契約去重，   │
 * │   只取消 fetch 不代表伺服器已取消；                                  │
 * │ · 管理操作（X29）：送出成功 ≠ 工作完成，禁止盲目重送危險操作。        │
 * └──────────────────────────────────────────────────────────────────┘
 *
 * - 退避曲線沿用 legacy retryDelay（app.ts:878-883）：1s, 2s, 4s, 8s 封頂。
 * - 429 尊重 payload `retry_after`（秒）或 Retry-After header，夾在 1–60s
 *   （app.ts:879-881）；RetryGate 讓同一入口的併發呼叫共用伺服器冷卻並
 *   錯開再試時機，避免 UI 倒數歸零時同時發多個請求。
 * - 取消不重試（G22）。
 */
import {
  createCancelledError,
  isAbortLike,
  isApiError,
  isCancelled,
  isRetryable,
  type ApiError,
  type ApiHttpError,
} from "./errors";

export type SleepFn = (ms: number, signal?: AbortSignal) => Promise<void>;

/** Abortable sleep that resolves early on abort (callers re-check the signal). */
export const defaultSleep: SleepFn = (ms, signal) =>
  new Promise((resolve) => {
    if (signal?.aborted) {
      resolve();
      return;
    }
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    function onAbort(): void {
      clearTimeout(timer);
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }
    signal?.addEventListener("abort", onAbort, { once: true });
  });

export interface RetryGate {
  /** Waits for earlier contenders and any shared cooldown, then takes a spaced turn. */
  acquire(signal?: AbortSignal): Promise<void>;
  /** Extends the shared cooldown (server-mandated, e.g. 429 Retry-After). */
  postponeUntil(epochMs: number): void;
}

/**
 * Serializes retries through one API family: attempts are spaced by
 * `spacingMs` and a 429 cooldown applies to every waiting caller, so a
 * countdown reaching zero cannot trigger a request burst. Do not nest
 * runSafeRead calls sharing one gate (the queue would deadlock with itself).
 */
export function createRetryGate(options: { spacingMs?: number; now?: () => number; sleep?: SleepFn } = {}): RetryGate {
  const spacingMs = options.spacingMs ?? 200;
  const now = options.now ?? Date.now;
  const sleep = options.sleep ?? defaultSleep;
  let nextAt = 0;
  let queue: Promise<void> = Promise.resolve();
  return {
    acquire(signal?: AbortSignal): Promise<void> {
      const turn = queue.then(async () => {
        const wait = nextAt - now();
        if (wait > 0) await sleep(wait, signal);
        nextAt = Math.max(nextAt, now()) + spacingMs;
      });
      queue = turn.then(() => undefined, () => undefined);
      return turn;
    },
    postponeUntil(epochMs: number): void {
      nextAt = Math.max(nextAt, epochMs);
    },
  };
}

export interface SafeReadOptions {
  /** Total attempts including the first (default 3). */
  attempts?: number;
  signal?: AbortSignal;
  baseDelayMs?: number;
  maxDelayMs?: number;
  maxRateLimitDelayMs?: number;
  gate?: RetryGate;
  onRetry?: (error: ApiError, nextAttempt: number, delayMs: number) => void;
  sleep?: SleepFn;
  random?: () => number;
}

/** 429 delay: clamp(retry_after seconds × 1000, 1s, 60s), default 5s (app.ts:878-881). */
export function rateLimitDelayMs(error: ApiHttpError, maxRateLimitDelayMs = 60_000): number {
  const raw = error.retryAfterMs ?? 5000;
  return Math.min(maxRateLimitDelayMs, Math.max(1000, raw));
}

/** Exponential backoff: 1s, 2s, 4s … capped (app.ts:882-883, seconds there). */
export function backoffDelayMs(attempt: number, baseDelayMs = 1000, maxDelayMs = 8000): number {
  return Math.min(maxDelayMs, baseDelayMs * 2 ** Math.max(0, attempt - 1));
}

function toApiError(cause: unknown): ApiError | null {
  if (isApiError(cause)) return cause;
  if (isAbortLike(cause)) return createCancelledError();
  return null; // programming errors propagate as-is; they are never retried
}

/**
 * Run a *safe read* (idempotent GET-class operation) with bounded backoff.
 * See the banner above before reusing this for anything else.
 */
export async function runSafeRead<T>(
  operation: (signal: AbortSignal) => Promise<T>,
  options: SafeReadOptions = {},
): Promise<T> {
  const attempts = Math.max(1, options.attempts ?? 3);
  const sleep = options.sleep ?? defaultSleep;
  const random = options.random ?? Math.random;
  const signal = options.signal;
  const gate = options.gate;
  for (let attempt = 1; ; attempt += 1) {
    if (signal?.aborted) throw createCancelledError();
    if (gate) await gate.acquire(signal);
    if (signal?.aborted) throw createCancelledError();
    try {
      return await operation(signal ?? new AbortController().signal);
    } catch (cause) {
      const error = toApiError(cause);
      if (error === null) throw cause;
      if (isCancelled(error) || attempt >= attempts || !isRetryable(error)) throw error;
      const delayMs = error.kind === "http" && error.status === 429
        ? rateLimitDelayMs(error, options.maxRateLimitDelayMs)
        : backoffDelayMs(attempt, options.baseDelayMs, options.maxDelayMs);
      if (error.kind === "http" && error.status === 429) {
        gate?.postponeUntil(Date.now() + delayMs);
      }
      options.onRetry?.(error, attempt + 1, delayMs);
      // ±20% jitter keeps concurrent callers from re-colliding; injectable for tests.
      const jitter = Math.round(delayMs * (0.8 + 0.4 * random()));
      await sleep(jitter, signal);
      if (signal?.aborted) throw createCancelledError();
    }
  }
}

/**
 * Single-attempt entry for uploads, Ask AI and admin operations: never
 * blind-resends (X11/X13/X29). Cancellation is normalized like the transport.
 */
export async function runOnce<T>(
  operation: (signal: AbortSignal) => Promise<T>,
  options: { signal?: AbortSignal } = {},
): Promise<T> {
  const signal = options.signal;
  if (signal?.aborted) throw createCancelledError();
  try {
    return await operation(signal ?? new AbortController().signal);
  } catch (cause) {
    if (isCancelled(cause)) throw createCancelledError();
    throw cause;
  }
}
