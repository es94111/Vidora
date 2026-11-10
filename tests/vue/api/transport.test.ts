import { describe, expect, it } from "vitest";
import { createTransport, type FetchLike, type ResponseLike } from "@/api/transport";
import { isApiError, isCancelled, type ApiError } from "@/api/errors";

// 計畫 G21/G22 + §5.3: response handling order is status → content-type →
// body; 204, downloads, HTML error pages and invalid JSON must never fall into
// a blind `response.json()`; aborts are cancellations, not service failures.

function response(overrides: {
  status?: number;
  contentType?: string | null;
  body?: string | null;
  blob?: Blob | null;
  headers?: Record<string, string>;
} = {}): ResponseLike {
  const status = overrides.status ?? 200;
  const headerMap: Record<string, string> = { ...(overrides.contentType === null || overrides.contentType === undefined
    ? {}
    : { "content-type": overrides.contentType }), ...overrides.headers };
  const body = overrides.body ?? "";
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: (name: string) => headerMap[name.toLowerCase()] ?? null },
    async text() { return body; },
    async json() { return JSON.parse(body) as unknown; },
    async blob() { return overrides.blob ?? new Blob([body]); },
  };
}

function abortError(): Error {
  return Object.assign(new Error("The operation was aborted."), { name: "AbortError" });
}

async function expectApiError(promise: Promise<unknown>): Promise<ApiError> {
  try {
    await promise;
  } catch (cause) {
    if (isApiError(cause)) return cause;
    throw cause;
  }
  throw new Error("expected a rejected ApiError");
}

describe("api/transport content handling (G21)", () => {
  it("parses JSON success bodies after checking status and content-type", async () => {
    const transport = createTransport({
      fetchImpl: async () => response({ contentType: "application/json", body: '{"ok":true}' }),
    });
    const result = await transport.send("/api/x", { responseKind: "json" });
    expect(result.status).toBe(200);
    expect(result.body).toEqual({ ok: true });
  });

  it("treats 204 as no content instead of parsing a body", async () => {
    // 204 responses must never have JSON/text parsed out of them (G21).
    const guarded: FetchLike = async () => ({
      ...response({ status: 204 }),
      json: async () => { throw new Error("204 must not parse JSON"); },
      text: async () => { throw new Error("204 must not read a body"); },
    });
    const result = await createTransport({ fetchImpl: guarded }).send("/api/x", { responseKind: "json" });
    expect(result.status).toBe(204);
    expect(result.body).toBeNull();
  });

  it("decodes an empty JSON body as null, not a parse crash", async () => {
    const transport = createTransport({
      fetchImpl: async () => response({ contentType: "application/json", body: "" }),
    });
    const result = await transport.send("/api/x", { responseKind: "json" });
    expect(result.body).toBeNull();
  });

  it("classifies malformed JSON as invalid-response", async () => {
    const transport = createTransport({
      fetchImpl: async () => response({ contentType: "application/json", body: '{"broken":' }),
    });
    const error = await expectApiError(transport.send("/api/x", { responseKind: "json" }));
    expect(error.kind).toBe("invalid-response");
    if (error.kind === "invalid-response") expect(error.detail).toBe("malformed-json");
  });

  it("turns an HTML error page into a classified HTTP error (G21)", async () => {
    const transport = createTransport({
      fetchImpl: async () => response({ status: 502, contentType: "text/html", body: "<html>bad gateway</html>" }),
    });
    const error = await expectApiError(transport.send("/api/x", { responseKind: "json" }));
    expect(error.kind).toBe("http");
    if (error.kind === "http") {
      expect(error.status).toBe(502);
      expect(error.message).toBe("Request failed (502)"); // legacy fallback message
    }
  });

  it("rejects a 200 HTML page where JSON was expected", async () => {
    const transport = createTransport({
      fetchImpl: async () => response({ contentType: "text/html", body: "<html>login</html>" }),
    });
    const error = await expectApiError(transport.send("/api/x", { responseKind: "json" }));
    expect(error.kind).toBe("invalid-response");
    if (error.kind === "invalid-response") expect(error.detail).toBe("html");
  });

  it("returns raw text and blobs for non-JSON responses (downloads)", async () => {
    const blob = new Blob(["video-bytes"]);
    const transport = createTransport({
      fetchImpl: async () => response({ contentType: "video/webm", blob, body: "" }),
    });
    const downloaded = await transport.send("/api/videos/1/download", { responseKind: "blob" });
    expect(downloaded.body).toBe(blob);

    const textTransport = createTransport({
      fetchImpl: async () => response({ contentType: "text/plain", body: "hello" }),
    });
    const text = await textTransport.send("/api/export", { responseKind: "text" });
    expect(text.body).toBe("hello");
  });
});

describe("api/transport failure classification (G22)", () => {
  it("distinguishes timeout from caller cancellation", async () => {
    const hanging: FetchLike = (_input, init) =>
      new Promise((_resolve, reject) => {
        init?.signal?.addEventListener("abort", () => reject(abortError()), { once: true });
      });
    const transport = createTransport({ fetchImpl: hanging });
    const timeoutError = await expectApiError(transport.send("/api/x", { timeoutMs: 5 }));
    expect(timeoutError.kind).toBe("timeout");

    const controller = new AbortController();
    const pending = transport.send("/api/x", { timeoutMs: 60_000, signal: controller.signal });
    controller.abort();
    const cancelled = await expectApiError(pending);
    expect(cancelled.kind).toBe("cancelled");
    expect(isCancelled(cancelled)).toBe(true);
  });

  it("maps network failures to the network kind", async () => {
    const transport = createTransport({
      fetchImpl: async () => { throw new TypeError("Failed to fetch"); },
    });
    const error = await expectApiError(transport.send("/api/x"));
    expect(error.kind).toBe("network");
  });

  it("keeps status, retry_after, offset, revision and error_id on HTTP errors", async () => {
    const transport = createTransport({
      fetchImpl: async () => response({
        status: 429,
        contentType: "application/json",
        body: '{"error":"busy","retry_after":7,"offset":123,"revision":4,"error_id":"err-pub-1"}',
      }),
    });
    const error = await expectApiError(transport.send("/api/x"));
    expect(error.kind).toBe("http");
    if (error.kind === "http") {
      expect(error.status).toBe(429);
      expect(error.message).toBe("busy");
      expect(error.envelope.retryAfterSeconds).toBe(7);
      expect(error.envelope.offset).toBe(123);
      expect(error.envelope.revision).toBe(4);
      expect(error.errorId).toBe("err-pub-1");
      expect(error.retryAfterMs).toBe(7000);
    }
  });

  it("honours the Retry-After header when the payload has no retry_after", async () => {
    const transport = createTransport({
      fetchImpl: async () => response({
        status: 503,
        contentType: "application/json",
        body: "{}",
        headers: { "retry-after": "3" },
      }),
    });
    const error = await expectApiError(transport.send("/api/x"));
    if (error.kind === "http") expect(error.retryAfterMs).toBe(3000);
  });
});

describe("api/transport same-origin contract (§5.3)", () => {
  it("always sends credentials: same-origin and refuses redirects", async () => {
    let captured: RequestInit | undefined;
    const transport = createTransport({
      fetchImpl: async (_input, init) => {
        captured = init;
        return response({ contentType: "application/json", body: "{}" });
      },
    });
    await transport.send("/api/session", { responseKind: "json" });
    expect(captured?.credentials).toBe("same-origin");
    expect(captured?.redirect).toBe("error");
  });
});
