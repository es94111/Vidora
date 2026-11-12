/**
 * Admin API client (計畫 5.3).
 *
 * Authorization context: admin/operator sessions (`/api/admin/*`). Admin
 * operations are never blindly resent (X29: "送出請求成功" is not "整個工作
 * 完成"): every call here is single-shot (`runOnce`), and a 401 reports once
 * without starting any resend loop ("admin 不無限重送"). Destructive actions
 * stay the caller's explicit decision.
 */
import { createInvalidResponseError, isApiError } from "../errors";
import { runOnce } from "../retry";
import { createTransport, type Transport } from "../transport";

export interface AdminClientOptions {
  transport?: Transport;
  /** Called at most once per client on 401; default reports nothing and stays put. */
  onUnauthorized?: () => void;
}

export interface AdminMutateInit {
  method: "POST" | "PUT" | "DELETE";
  body?: unknown;
  /** Raw body upload (backup .vdb, transcription sample) — sent verbatim. */
  rawBody?: BodyInit;
  contentType?: string;
  headers?: Record<string, string>;
  signal?: AbortSignal;
}

export interface AdminClient {
  /** Single-shot typed read. `decode` rejects unexpected payloads (invalid-response). */
  read<T>(path: string, decode: (value: unknown) => T | null, signal?: AbortSignal): Promise<T>;
  /** Single-shot mutation; never retried (X29). */
  mutate<T>(path: string, init: AdminMutateInit, decode: (value: unknown) => T | null): Promise<T>;
}

export function createAdminClient(options: AdminClientOptions = {}): AdminClient {
  const transport = options.transport ?? createTransport();
  let unauthorizedHandled = false;

  function notifyUnauthorized(cause: unknown): void {
    if (!isApiError(cause) || cause.kind !== "http" || cause.status !== 401) return;
    if (unauthorizedHandled) return;
    unauthorizedHandled = true;
    options.onUnauthorized?.();
  }

  async function send<T>(
    path: string,
    init: { method?: string; body?: unknown; rawBody?: BodyInit; contentType?: string; headers?: Record<string, string>; signal?: AbortSignal },
    decode: (value: unknown) => T | null,
  ): Promise<T> {
    try {
      return await runOnce(async (inner) => {
        const method = init.method ?? "GET";
        const headers: Record<string, string> = { ...init.headers };
        // The admin API rejects every non-GET request without a JSON
        // Content-Type (HTTP 415), so bodyless mutations still send "{}".
        const sendsJson = init.rawBody === undefined && (init.body !== undefined || method !== "GET");
        if (sendsJson && headers["Content-Type"] === undefined) headers["Content-Type"] = "application/json";
        if (init.rawBody !== undefined && headers["Content-Type"] === undefined) headers["Content-Type"] = init.contentType ?? "application/octet-stream";
        const result = await transport.send(path, {
          method,
          headers: Object.keys(headers).length ? headers : undefined,
          body: init.rawBody ?? (sendsJson ? JSON.stringify(init.body ?? {}) : null),
          signal: inner,
          responseKind: "json",
        });
        const decoded = decode(result.body);
        if (decoded === null) {
          // Preserve the invalid-response classification (G21) instead of
          // pretending the payload decoded.
          throw createInvalidResponseError(
            result.body === null ? "empty" : "unexpected-content-type",
            "",
            result.status,
          );
        }
        return decoded;
      }, { signal: init.signal });
    } catch (cause) {
      notifyUnauthorized(cause);
      throw cause;
    }
  }

  return {
    read: (path, decode, signal) => send(path, { signal }, decode),
    mutate: (path, init, decode) => send(path, init, decode),
  };
}
