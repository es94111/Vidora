/**
 * History-page API call points (history.ts:61-98), kept byte-compatible with
 * the legacy request shapes while narrowing responses through the guard
 * vocabulary.
 *
 * - GET /api/user/history — one single-shot read (the legacy page never
 *   retried); `result.error` becomes the thrown message exactly like
 *   history.ts:85-86.
 * - POST /auth/logout with `{}` — delegated to the workspace client's logout
 *   (api/clients/workspace.ts:106-112 documents the history.ts contract); the
 *   page maps its HTTP envelope back to the legacy "登出失敗，請重試。"
 *   fallback copy.
 */
import { isApiError } from "../../api/errors";
import type { FetchLike } from "../../api/transport";
import { decodeHistoryResult, type HistoryResultInfo } from "./dto";

export const HISTORY_FETCH_ERROR = "無法載入個人觀看紀錄。";
export const LOGOUT_FALLBACK_ERROR = "登出失敗，請重試。";

export interface HistoryApi {
  list(signal?: AbortSignal): Promise<HistoryResultInfo>;
}

export function createHistoryApi(fetchImpl: FetchLike): HistoryApi {
  return {
    async list(signal?: AbortSignal): Promise<HistoryResultInfo> {
      const response = await fetchImpl("/api/user/history", {
        credentials: "same-origin",
        cache: "no-store",
        headers: { Accept: "application/json" },
        ...(signal ? { signal } : {}),
      });
      const result = decodeHistoryResult(await response.json());
      if (!response.ok) throw new Error(result.error || HISTORY_FETCH_ERROR);
      return result;
    },
  };
}

/** Legacy logout error copy (history.ts:92-96) over the shared error model. */
export function logoutErrorMessage(cause: unknown): string {
  if (isApiError(cause) && cause.kind === "http") {
    return cause.envelope.error || cause.envelope.message || LOGOUT_FALLBACK_ERROR;
  }
  return cause instanceof Error && cause.message ? cause.message : LOGOUT_FALLBACK_ERROR;
}
