/**
 * Shared low-level transport (計畫 5.3, G21/G22).
 *
 * Response handling order is status → content-type → body:
 * - 204/205 never parse a body (no `response.json()` on empty replies),
 * - downloads return a Blob (`responseKind: "blob"`),
 * - an HTML error page or unexpected content type becomes a classified
 *   invalid-response/http error instead of a JSON parse crash,
 * - malformed JSON is reported as invalid-response ("malformed-json").
 *
 * External payloads stay `unknown`; clients narrow them with the core
 * decoders. Cookie/same-origin behaviour is preserved with
 * `credentials: "same-origin"` and redirects are refused (`redirect: "error"`,
 * matching update-notice.ts:132 and share.ts:451) so an auth bounce can never
 * masquerade as a successful response.
 */
import {
  createCancelledError,
  createHttpError,
  createInvalidResponseError,
  createNetworkError,
  createTimeoutError,
  isApiError,
  isAbortLike,
} from "./errors";

export type ResponseKind = "json" | "text" | "blob" | "none" | "auto";

export interface TransportRequest {
  method?: string;
  headers?: Record<string, string>;
  body?: BodyInit | null;
  signal?: AbortSignal;
  timeoutMs?: number;
  responseKind?: ResponseKind;
  cache?: RequestCache;
}

export interface TransportResult {
  status: number;
  body: unknown;
}

/** Structural fetch/response signatures (tests inject controlled doubles without casts). */
export interface ResponseLike {
  readonly ok: boolean;
  readonly status: number;
  headers: { get(name: string): string | null };
  text(): Promise<string>;
  blob(): Promise<Blob>;
  json(): Promise<unknown>;
}

export type FetchLike = (input: string, init?: RequestInit) => Promise<ResponseLike>;

export interface Transport {
  send(path: string, request?: TransportRequest): Promise<TransportResult>;
}

export interface TransportDeps {
  fetchImpl?: FetchLike;
  /** Default per-request timeout (ms). Legacy fetches had none; the shared transport bounds every call. */
  timeoutMs?: number;
}

export const DEFAULT_TRANSPORT_TIMEOUT_MS = 30_000;

function isJsonContentType(contentType: string): boolean {
  return contentType.includes("application/json") || contentType.includes("+json");
}

async function readErrorBody(response: ResponseLike, contentType: string): Promise<unknown> {
  // Error classification follows content-type; legacy read JSON envelopes only.
  if (!isJsonContentType(contentType)) return {};
  try {
    const text = await response.text();
    return text.trim() === "" ? {} : (JSON.parse(text) as unknown);
  } catch {
    return {};
  }
}

async function readSuccessBody(response: ResponseLike, contentType: string, kind: ResponseKind): Promise<unknown> {
  if (kind === "none" || response.status === 204 || response.status === 205) return null;
  if (kind === "blob") return response.blob();
  if (kind === "text") return response.text();

  const expectsJson = kind === "json" || (kind === "auto" && isJsonContentType(contentType));
  if (kind === "json" && !isJsonContentType(contentType)) {
    throw createInvalidResponseError(
      contentType.includes("text/html") ? "html" : "unexpected-content-type",
      contentType,
      response.status,
    );
  }
  if (!expectsJson) return response.text();

  const text = await response.text();
  if (text.trim() === "") return null; // G21: empty body is "no content", not a JSON crash.
  try {
    return JSON.parse(text) as unknown;
  } catch {
    throw createInvalidResponseError("malformed-json", contentType, response.status);
  }
}

export function createTransport(deps: TransportDeps = {}): Transport {
  const timeoutMsDefault = deps.timeoutMs ?? DEFAULT_TRANSPORT_TIMEOUT_MS;
  return {
    async send(path: string, request: TransportRequest = {}): Promise<TransportResult> {
      const fetchImpl: FetchLike = deps.fetchImpl ?? ((input, init) => globalThis.fetch(input, init));
      const timeoutMs = request.timeoutMs ?? timeoutMsDefault;
      const controller = new AbortController();
      let timedOut = false;
      const timer = setTimeout(() => {
        timedOut = true;
        controller.abort();
      }, timeoutMs);
      const external = request.signal;
      const onExternalAbort = (): void => controller.abort();
      if (external) {
        if (external.aborted) controller.abort();
        else external.addEventListener("abort", onExternalAbort, { once: true });
      }
      try {
        const response = await fetchImpl(path, {
          method: request.method ?? "GET",
          credentials: "same-origin",
          cache: request.cache ?? "no-store",
          redirect: "error",
          headers: { Accept: "application/json", ...request.headers },
          body: request.body ?? null,
          signal: controller.signal,
        });
        const contentType = response.headers.get("content-type") || "";
        // 1) status first: failures build the classified HTTP error…
        if (!response.ok) {
          throw createHttpError(response.status, await readErrorBody(response, contentType), response.headers.get("retry-after"));
        }
        // 2) …successes parse the body only per content-type (G21).
        const body = await readSuccessBody(response, contentType, request.responseKind ?? "auto");
        return { status: response.status, body };
      } catch (cause) {
        if (isApiError(cause)) throw cause;
        // 3) fetch-level failures: cancel ≠ timeout ≠ network (G22).
        if (isAbortLike(cause) || controller.signal.aborted) {
          throw timedOut ? createTimeoutError(timeoutMs) : createCancelledError();
        }
        throw createNetworkError(cause);
      } finally {
        clearTimeout(timer);
        external?.removeEventListener("abort", onExternalAbort);
      }
    },
  };
}
