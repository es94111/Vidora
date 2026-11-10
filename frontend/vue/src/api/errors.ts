/**
 * API error model (計畫 5.3): a discriminated union that separates HTTP,
 * network, timeout, cancelled and invalid-response causes (G21/G22).
 *
 * Cancellation is first-class: an AbortError must never be presented as a
 * service failure and is never retried (G22). HTTP errors keep status, the
 * `retry_after` / `offset` / `revision` payload fields and the publicly
 * shareable `error_id` (13.1 step 1). The legacy fallback message
 * `Request failed (<status>)` is preserved (app.ts:787).
 */
import { decodeErrorEnvelope, type ErrorEnvelope } from "../core/dto";
import { isRecord } from "../core/validate";

export type InvalidResponseDetail =
  | "empty"
  | "malformed-json"
  | "html"
  | "unexpected-content-type";

export interface ApiHttpError {
  kind: "http";
  status: number;
  message: string;
  envelope: ErrorEnvelope;
  /** Server-mandated wait in ms (payload `retry_after` seconds preferred, then the Retry-After header); null when absent. */
  retryAfterMs: number | null;
  errorId: string | null;
}

export interface ApiNetworkError {
  kind: "network";
  message: string;
  cause?: unknown;
}

export interface ApiTimeoutError {
  kind: "timeout";
  message: string;
  timeoutMs: number;
}

export interface ApiCancelledError {
  kind: "cancelled";
  message: string;
}

export interface ApiInvalidResponseError {
  kind: "invalid-response";
  message: string;
  detail: InvalidResponseDetail;
  contentType: string;
  status: number;
}

export type ApiError =
  | ApiHttpError
  | ApiNetworkError
  | ApiTimeoutError
  | ApiCancelledError
  | ApiInvalidResponseError;

export function httpErrorMessage(status: number, envelope: ErrorEnvelope): string {
  return envelope.error || envelope.message || `Request failed (${status})`;
}

/** Retry-After header: integer seconds or HTTP-date (RFC 9110). */
function retryAfterHeaderMs(headerValue: string | null, now: number): number | null {
  if (!headerValue) return null;
  const seconds = Number(headerValue);
  if (Number.isFinite(seconds) && seconds >= 0) return seconds * 1000;
  const at = Date.parse(headerValue);
  if (Number.isNaN(at)) return null;
  return Math.max(0, at - now);
}

export function createHttpError(
  status: number,
  body: unknown,
  retryAfterHeader: string | null = null,
  now: number = Date.now(),
): ApiHttpError {
  const envelope = decodeErrorEnvelope(body);
  const payloadMs = envelope.retryAfterSeconds !== null ? envelope.retryAfterSeconds * 1000 : null;
  return {
    kind: "http",
    status,
    message: httpErrorMessage(status, envelope),
    envelope,
    retryAfterMs: payloadMs ?? retryAfterHeaderMs(retryAfterHeader, now),
    errorId: envelope.errorId,
  };
}

export function createNetworkError(cause?: unknown): ApiNetworkError {
  return { kind: "network", message: "目前無法連線或回應逾時，請稍後重試。", cause };
}

export function createTimeoutError(timeoutMs: number): ApiTimeoutError {
  return { kind: "timeout", message: "目前無法連線或回應逾時，請稍後重試。", timeoutMs };
}

export function createCancelledError(): ApiCancelledError {
  return { kind: "cancelled", message: "已取消。" };
}

export function createInvalidResponseError(
  detail: InvalidResponseDetail,
  contentType: string,
  status: number,
): ApiInvalidResponseError {
  return {
    kind: "invalid-response",
    message: "伺服器回應格式不正確，請稍後再試。",
    detail,
    contentType,
    status,
  };
}

const API_ERROR_KINDS: ReadonlySet<string> = new Set(["http", "network", "timeout", "cancelled", "invalid-response"]);

export function isApiError(value: unknown): value is ApiError {
  return isRecord(value) && typeof value.kind === "string" && API_ERROR_KINDS.has(value.kind);
}

/** AbortError duck-typing for values escaping an un-normalized call site. */
export function isAbortLike(value: unknown): boolean {
  return isRecord(value) && value.name === "AbortError";
}

/** G22: cancellation is not a service failure — never alarm, never retry. */
export function isCancelled(value: unknown): boolean {
  return (isApiError(value) && value.kind === "cancelled") || isAbortLike(value);
}

export function isTimeout(value: unknown): value is ApiTimeoutError {
  return isApiError(value) && value.kind === "timeout";
}

/**
 * Retryable *error causes* for safe reads. Callers must additionally ensure
 * the operation itself is safe to repeat (計畫 5.3): uploads consult the
 * server offset first, Ask AI follows its request/generation dedup contract,
 * and admin operations are never blindly resent.
 */
export function isRetryable(value: unknown): boolean {
  if (!isApiError(value) || isCancelled(value)) return false;
  switch (value.kind) {
    case "http":
      return value.status === 408 || value.status === 429 || value.status >= 500;
    case "network":
    case "timeout":
      return true;
    case "invalid-response":
      return false;
    case "cancelled":
      // Unreachable (isCancelled above); kept for switch exhaustiveness.
      return false;
  }
}

export interface ErrorPresentation {
  message: string;
  /** Understandable failure class for the UI (5.3: 403/404/409/410/413/429/5xx differ). */
  categoryLabel: string;
  retryable: boolean;
  /** Quiet causes (cancellation) render no alarm at all (U05). */
  quiet: boolean;
}

function httpCategoryLabel(error: ApiHttpError): string {
  switch (error.status) {
    case 401: return "需要登入";
    case 403: return "沒有權限";
    case 404: return "找不到內容";
    case 409: return "內容已被變更";
    case 410: return "內容已失效";
    case 413: return "檔案過大";
    case 429: return "操作過於頻繁";
    default: return error.status >= 500 ? "服務暫時不可用" : "請求失敗";
  }
}

export function errorPresentation(value: unknown): ErrorPresentation {
  if (isCancelled(value)) {
    return { message: createCancelledError().message, categoryLabel: "已取消", retryable: false, quiet: true };
  }
  if (isApiError(value)) {
    const categoryLabel = value.kind === "http"
      ? httpCategoryLabel(value)
      : value.kind === "invalid-response" ? "回應格式問題" : "連線問題";
    return { message: value.message, categoryLabel, retryable: isRetryable(value), quiet: false };
  }
  return { message: "發生未預期的錯誤，請稍後再試。", categoryLabel: "請求失敗", retryable: false, quiet: false };
}
