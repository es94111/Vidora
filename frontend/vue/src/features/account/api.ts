/**
 * Account security API (A07–A10) — endpoints and bodies match app.ts
 * verbatim: GET /api/user/sessions (:6700), GET /api/user/login-activity
 * (:6671), POST /api/user/sessions/revoke-others (:6720),
 * DELETE /api/user/sessions/{jti} (:6732) and POST /auth/logout(?all=1)
 * (:6738). Reads are idempotent and use the bounded safe-read retry; the
 * revocations and logout are single-shot (never blindly resent).
 *
 * 401 handling is contextual (A07): `onUnauthorized` fires at most once and
 * the caller clears its sensitive state — nothing is resent and no old data
 * is repainted from a late response (M12).
 */
import { createTransport, type Transport } from "../../api/transport";
import { createInvalidResponseError, isApiError } from "../../api/errors";
import { runOnce, runSafeRead } from "../../api/retry";
import {
  decodeLoginActivityList,
  decodeRevokeResult,
  decodeUserSessionList,
  type AccountLoginActivity,
  type AccountRevokeResult,
  type AccountUserSession,
} from "./types";

export interface AccountApi {
  listSessions(signal?: AbortSignal): Promise<AccountUserSession[]>;
  listLoginActivity(signal?: AbortSignal): Promise<AccountLoginActivity[]>;
  revokeOtherSessions(signal?: AbortSignal): Promise<AccountRevokeResult>;
  revokeSession(jti: string, signal?: AbortSignal): Promise<void>;
  logout(everywhere: boolean, signal?: AbortSignal): Promise<void>;
}

export interface AccountApiOptions {
  transport?: Transport;
  /** Called at most once per client when the session stops being valid. */
  onUnauthorized?: () => void;
}

export function createAccountApi(options: AccountApiOptions = {}): AccountApi {
  const transport = options.transport ?? createTransport();
  let unauthorizedHandled = false;

  function notifyUnauthorized(cause: unknown): void {
    if (!isApiError(cause) || cause.kind !== "http" || cause.status !== 401) return;
    if (unauthorizedHandled) return;
    unauthorizedHandled = true;
    options.onUnauthorized?.();
  }

  async function guarded<T>(operation: () => Promise<T>): Promise<T> {
    try {
      return await operation();
    } catch (cause) {
      notifyUnauthorized(cause);
      throw cause;
    }
  }

  async function readJson<T>(
    path: string,
    decode: (value: unknown) => T | null,
    signal?: AbortSignal,
  ): Promise<T> {
    return guarded(() => runSafeRead(async (inner) => {
      const result = await transport.send(path, { method: "GET", signal: inner, responseKind: "json" });
      const decoded = decode(result.body);
      if (decoded === null) {
        throw createInvalidResponseError(result.body === null ? "empty" : "unexpected-content-type", "", result.status);
      }
      return decoded;
    }, { signal }));
  }

  async function sendMutation(path: string, method: "POST" | "DELETE"): Promise<unknown> {
    return guarded(() => runOnce(async (inner) => {
      const result = await transport.send(path, { method, signal: inner, responseKind: "json" });
      return result.body;
    }));
  }

  return {
    listSessions: (signal) => readJson("/api/user/sessions", decodeUserSessionList, signal),
    listLoginActivity: (signal) => readJson("/api/user/login-activity", decodeLoginActivityList, signal),
    revokeOtherSessions: (signal) =>
      guarded(() => runOnce(async (inner) => {
        const result = await transport.send("/api/user/sessions/revoke-others", { method: "POST", signal: inner, responseKind: "json" });
        return decodeRevokeResult(result.body);
      }, { signal })),
    revokeSession: (jti, signal) =>
      guarded(() => runOnce(async (inner) => {
        await transport.send(`/api/user/sessions/${encodeURIComponent(jti)}`, { method: "DELETE", signal: inner, responseKind: "none" });
      }, { signal })),
    logout: (everywhere) =>
      sendMutation(`/auth/logout${everywhere ? "?all=1" : ""}`, "POST").then(() => undefined),
  };
}
