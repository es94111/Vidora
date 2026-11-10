import { describe, expect, it } from "vitest";
import {
  createCancelledError,
  createHttpError,
  createInvalidResponseError,
  createNetworkError,
  createTimeoutError,
  errorPresentation,
  httpErrorMessage,
  isAbortLike,
  isApiError,
  isCancelled,
  isRetryable,
  isTimeout,
} from "@/api/errors";
import { decodeErrorEnvelope } from "@/core/dto";

// 計畫 G22/5.3/U05: the discriminated error model keeps causes apart and the
// presentation layer shows understandable classes — cancellation stays quiet.

describe("api/errors model", () => {
  it("normalizes every cause into its own kind", () => {
    expect(createCancelledError().kind).toBe("cancelled");
    expect(createTimeoutError(5000).kind).toBe("timeout");
    expect(isTimeout(createTimeoutError(1))).toBe(true);
    expect(createNetworkError(new TypeError("x")).kind).toBe("network");
    const invalid = createInvalidResponseError("malformed-json", "application/json", 200);
    expect(invalid.kind).toBe("invalid-response");
    expect(invalid.detail).toBe("malformed-json");
    expect(isApiError({ kind: "http" })).toBe(true);
    expect(isApiError({ kind: "other" })).toBe(false);
    expect(isApiError(null)).toBe(false);
    expect(isAbortLike(Object.assign(new Error("x"), { name: "AbortError" }))).toBe(true);
  });

  it("keeps cancellation out of retry and alarm paths (G22/U05)", () => {
    expect(isCancelled(createCancelledError())).toBe(true);
    expect(isCancelled(Object.assign(new Error("x"), { name: "AbortError" }))).toBe(true);
    expect(isRetryable(createCancelledError())).toBe(false);
    const quiet = errorPresentation(createCancelledError());
    expect(quiet.quiet).toBe(true);
    expect(quiet.retryable).toBe(false);
  });

  it("classifies retryable HTTP causes per 5.3", () => {
    expect(isRetryable(createHttpError(500, {}))).toBe(true);
    expect(isRetryable(createHttpError(429, {}))).toBe(true);
    expect(isRetryable(createHttpError(408, {}))).toBe(true);
    expect(isRetryable(createHttpError(404, {}))).toBe(false);
    expect(isRetryable(createHttpError(409, {}))).toBe(false);
    expect(isRetryable(createNetworkError())).toBe(true);
    expect(isRetryable(createTimeoutError(1))).toBe(true);
    expect(isRetryable(createInvalidResponseError("empty", "", 200))).toBe(false);
  });

  it("gives each HTTP class its own presentation label (U05)", () => {
    expect(errorPresentation(createHttpError(401, {})).categoryLabel).toBe("需要登入");
    expect(errorPresentation(createHttpError(403, {})).categoryLabel).toBe("沒有權限");
    expect(errorPresentation(createHttpError(410, {})).categoryLabel).toBe("內容已失效");
    expect(errorPresentation(createHttpError(413, {})).categoryLabel).toBe("檔案過大");
    expect(errorPresentation(createInvalidResponseError("html", "text/html", 200)).categoryLabel)
      .toBe("回應格式問題");
    expect(errorPresentation("junk").categoryLabel).toBe("請求失敗");
  });

  it("keeps the legacy message fallback and Retry-After forms", () => {
    expect(httpErrorMessage(500, decodeErrorEnvelope({}))).toBe("Request failed (500)");
    expect(httpErrorMessage(500, decodeErrorEnvelope({ message: "m" }))).toBe("m");
    // HTTP-date Retry-After (RFC 9110) resolves relative to `now`.
    const at = Date.parse("2026-01-01T00:00:10Z");
    const error = createHttpError(503, {}, "Sat, 01 Jan 2026 00:00:05 GMT", Date.parse("2026-01-01T00:00:00Z"));
    expect(error.retryAfterMs).toBe(5000);
    expect(createHttpError(503, { retry_after: 2 }, "9", at).retryAfterMs).toBe(2000); // payload wins
    expect(createHttpError(503, {}, "garbage", at).retryAfterMs).toBeNull();
  });
});
