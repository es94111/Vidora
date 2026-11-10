/**
 * Upload chunk transport (計畫 5.7, X13) — the one place that must NOT move
 * to `fetch`: upload progress comes from `XMLHttpRequest.upload` progress
 * events exactly like app.ts:807-841 `uploadChunk`.
 *
 * Protocol kept verbatim:
 * - `PUT /api/videos/{id}/uploads/{upload_id}?offset=N` with the raw slice as
 *   `application/octet-stream`;
 * - one XHR is bounded by the legacy 300,000 ms timeout (app.ts:813) so a
 *   stalled chunk can be resynced through the server offset instead of
 *   hanging;
 * - failures are classified into the shared error model (5.3) while keeping
 *   the legacy copy: 413 explains the chunk-size limit
 *   (`上傳區塊超過伺服器或代理限制，請降低 VIDORA_UPLOAD_CHUNK_BYTES 後重試。`),
 *   network drops and timeouts stay distinguishable, and abort is the quiet
 *   cancellation path (F04);
 * - the response envelope keeps `offset` / `retry_after` for the engine's
 *   409 resync and 429 cooldown (F02/F03).
 *
 * Cancellation is explicit: an AbortSignal aborts the in-flight XHR, which is
 * one half of "真正取消" — the engine sends the legacy DELETE for the other
 * half (§5.2).
 */
import {
  createHttpError,
  createInvalidResponseError,
  type ApiError,
  type ApiHttpError,
} from "../../api/errors";
import { decodeUploadStatus } from "../../api/types";
import type { UploadInfo } from "../../api/types";

/** Legacy per-chunk XHR timeout (app.ts:813). */
export const UPLOAD_CHUNK_TIMEOUT_MS = 300_000;

export type ChunkProgressFn = (loaded: number) => void;

export type ChunkSender = (
  path: string,
  blob: Blob,
  onProgress: ChunkProgressFn,
  signal?: AbortSignal,
) => Promise<UploadInfo>;

export type XhrFactory = () => XMLHttpRequest;

/** 413 keeps its legacy guidance copy (app.ts:816-818). */
export const CHUNK_TOO_LARGE_MESSAGE =
  "上傳區塊超過伺服器或代理限制，請降低 VIDORA_UPLOAD_CHUNK_BYTES 後重試。";
export const CHUNK_NETWORK_MESSAGE = "上傳連線中斷，請確認網路後重試。";
export const CHUNK_TIMEOUT_MESSAGE = "上傳區塊逾時，正在重試。";
export const CHUNK_CANCELLED_MESSAGE = "上傳已取消。";

function parseEnvelope(xhr: XMLHttpRequest): unknown {
  try {
    return JSON.parse(xhr.responseText || "{}") as unknown;
  } catch {
    // Keep the HTTP fallback message (app.ts:819).
    return {};
  }
}

/**
 * Legacy error-message rule (app.ts:820-823): `payload.error` wins, then the
 * status-specific fallback. Unlike the shared transport this path never reads
 * `payload.message`, so the copy stays byte-identical to app.ts.
 */
function chunkHttpError(status: number, raw: unknown): ApiHttpError {
  const base = createHttpError(status, raw);
  const fallback = status === 413 ? CHUNK_TOO_LARGE_MESSAGE : `Request failed (${status})`;
  return { ...base, message: base.envelope.error || fallback };
}

function networkError(): ApiError {
  return { kind: "network", message: CHUNK_NETWORK_MESSAGE };
}

function timeoutError(): ApiError {
  // Legacy marks timeouts as network (app.ts:833-836) and retries them the
  // same way; the model keeps the distinction (5.3) with the legacy copy.
  return { kind: "timeout", message: CHUNK_TIMEOUT_MESSAGE, timeoutMs: UPLOAD_CHUNK_TIMEOUT_MS };
}

function cancelledError(): ApiError {
  return { kind: "cancelled", message: CHUNK_CANCELLED_MESSAGE };
}

/**
 * The production chunk sender. `xhrFactory` is injectable for tests; the
 * default resolves `XMLHttpRequest` per call so a stub installed after import
 * still applies.
 */
export function createXhrChunkSender(xhrFactory?: XhrFactory): ChunkSender {
  return (path, blob, onProgress, signal) =>
    new Promise<UploadInfo>((resolve, reject) => {
      if (signal?.aborted) {
        reject(cancelledError());
        return;
      }
      const xhr = (xhrFactory ?? (() => new XMLHttpRequest()))();
      let settled = false;
      const settle = (action: () => void): void => {
        if (settled) return;
        settled = true;
        signal?.removeEventListener("abort", onAbort);
        action();
      };
      const onAbort = (): void => {
        xhr.abort();
        settle(() => reject(cancelledError()));
      };
      signal?.addEventListener("abort", onAbort, { once: true });

      xhr.open("PUT", path);
      xhr.setRequestHeader("Content-Type", "application/octet-stream");
      // Bound a stalled chunk so the retry loop can resync instead of hanging forever.
      xhr.timeout = UPLOAD_CHUNK_TIMEOUT_MS;
      xhr.upload.addEventListener("progress", (event) => {
        if (event.lengthComputable) onProgress(event.loaded);
      });
      xhr.addEventListener("load", () => {
        const raw = parseEnvelope(xhr);
        if (xhr.status < 200 || xhr.status >= 300) {
          settle(() => reject(chunkHttpError(xhr.status, raw)));
          return;
        }
        const upload = decodeUploadStatus(raw);
        if (!upload) {
          settle(() => reject(createInvalidResponseError("malformed-json", "", xhr.status)));
          return;
        }
        settle(() => resolve(upload));
      });
      xhr.addEventListener("error", () => {
        settle(() => reject(networkError()));
      });
      xhr.addEventListener("timeout", () => {
        settle(() => reject(timeoutError()));
      });
      xhr.addEventListener("abort", () => {
        settle(() => reject(cancelledError()));
      });
      xhr.send(blob);
    });
}
