/**
 * Share viewer error classification (S05/S06, X15, Q07 — share.ts:451-461,
 * :1078-1089 `retainDuringReconnect`, :444-449 request fallbacks).
 *
 * X15 is the core rule: a *temporary* failure (5xx, 408, 429, timeout,
 * offline) must never be treated as a revoked share — the playable content
 * and the play head stay, retries are bounded, and the player is never
 * cleared. Only a definite refusal (401/403/404/405/410/409 on open,
 * invalid payloads) stops access and polling without leaking old content.
 */
import { isApiError, type ApiError } from "../../../api/errors";

/** share.ts:444-446 / :481-483 / :1978 — the three legacy fallback texts. */
export type ShareFailureFallback = "request" | "delete" | "ask";

/** share.ts:455-458 mapping: a JSON `error` string wins, else the caller's fallback. */
export function shareFailureMessage(error: unknown, fallback: ShareFailureFallback): string {
  const fallbackText =
    fallback === "delete"
      ? "無法清除對話，請稍後重試。"
      : fallback === "ask"
        ? "提問失敗，請稍後再試。"
        : "此分享目前無法觀看，請聯絡影片擁有者。";
  if (isApiError(error)) {
    if (error.kind === "http") return error.envelope.error || fallbackText;
    // share.ts:458-460 — anything without a status reads as the network copy.
    if (error.kind === "network" || error.kind === "timeout") return "目前無法連線或回應逾時，請稍後重試。";
  }
  return fallbackText;
}

/** HTTP status of a classified error, 0 when there is none (share.ts:1080). */
export function shareFailureStatus(error: unknown): number {
  return isApiError(error) && error.kind === "http" ? error.status : 0;
}

/**
 * share.ts:1081-1088 `retainDuringReconnect` decision: transient causes keep
 * the current screen and schedule a bounded retry; anything else stops.
 * `isTransient` is the update-notice classifier (update-notice.ts:202-208),
 * with the legacy fallback ladder preserved for callers without the service.
 */
export function isTransientShareFailure(
  error: unknown,
  isTransient?: (error: unknown) => boolean,
): boolean {
  if (isApiError(error) && error.kind === "cancelled") return false;
  const status = shareFailureStatus(error);
  const classified = isTransient ? isTransient(error) : undefined;
  const transient = classified ?? (status >= 500 || status === 408 || status === 429 || status === 0);
  return transient === true;
}

/**
 * share.ts:2123-2130 — Ask failures that *block* further questions until the
 * conversation is cleared (401/400 after the message, 403/429 immediately).
 * 410 is not blocking: it stops the whole share (handled by the caller).
 */
export function askBlockingMessage(error: unknown, fallback: ShareFailureFallback = "ask"): string | null {
  const status = shareFailureStatus(error);
  if (status === 403 || status === 429 || status === 401 || status === 400) {
    return shareFailureMessage(error, fallback);
  }
  return null;
}

/** share.ts:2123 — the notice for a duplicate request id (409). */
export function askDuplicateNotice(status: number): string | null {
  return status === 409 ? "這個提問已送出過，請按「清除對話」後重新提問。" : null;
}

/** Permanent refusals that stop playback when they arrive on active access. */
export function isPermanentShareFailure(error: unknown): boolean {
  if (!isApiError(error)) return true;
  const typed: ApiError = error;
  if (typed.kind === "cancelled") return false;
  if (typed.kind === "http") {
    return typed.status === 401 || typed.status === 403 || typed.status === 404
      || typed.status === 405 || typed.status === 409 || typed.status === 410
      || (typed.status >= 400 && typed.status < 500 && typed.status !== 408 && typed.status !== 429);
  }
  return typed.kind === "invalid-response";
}
