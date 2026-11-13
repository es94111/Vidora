import { describe, expect, it } from "vitest";
import { createHistoryApi, HISTORY_FETCH_ERROR, LOGOUT_FALLBACK_ERROR, logoutErrorMessage } from "@/features/history/api";
import { decodeHistoryEntry, decodeHistoryResult } from "@/features/history/dto";
import { safeSharePath } from "@/features/history/sharePath";
import { createHttpError, createNetworkError } from "@/api/errors";
import type { ResponseLike } from "@/api/transport";

// history.ts 的資料守衛與呼叫點證據：safeSharePath（42-52）、HistoryResult
// 解碼、GET /api/user/history 單次載入（61-84）、登出錯誤文案（92-96）。

const ORIGIN = "https://vidora.example";

function jsonResponse(status: number, body: unknown, headers: Record<string, string> = {}): ResponseLike {
  const lowered: Record<string, string> = { "content-type": "application/json" };
  for (const [key, value] of Object.entries(headers)) lowered[key.toLowerCase()] = value;
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: (name: string) => lowered[name.toLowerCase()] ?? null },
    text: async () => JSON.stringify(body),
    blob: async () => new Blob(),
    json: async () => body,
  };
}

describe("features/history/sharePath（history.ts safeSharePath:42-52）", () => {
  it("accepts a strictly shaped same-origin share link and re-encodes resume", () => {
    expect(safeSharePath(ORIGIN, "/s/tok_1/?resume=abc-123")).toBe("/s/tok_1/?resume=abc-123");
    expect(safeSharePath(ORIGIN, `${ORIGIN}/s/Az09_-x/?resume=7`)).toBe("/s/Az09_-x/?resume=7");
    expect(safeSharePath(ORIGIN, "/s/tok/?resume=ABC")).toBe("/s/tok/?resume=ABC");
  });

  it("rejects anything outside the legacy shape", () => {
    const inert: unknown[] = [
      null,
      undefined,
      42,
      {},
      "",
      "https://evil.example/s/tok/?resume=1",
      `${ORIGIN}/s/tok/?resume=1#frag`,
      `${ORIGIN}/s/tok/`,
      `${ORIGIN}/s/tok/?resume=1&x=2`,
      `${ORIGIN}/s/tok/?other=1`,
      `${ORIGIN}/s/tok/?resume=has.dot`,
      `${ORIGIN}/s/tok/?resume=`,
      `${ORIGIN}/workspace?resume=1`,
      `${ORIGIN}/s/tok/sub/?resume=1`,
      "http://[",
    ];
    for (const value of inert) {
      expect(safeSharePath(ORIGIN, value)).toBe("");
    }
  });
});

describe("features/history/dto（HistoryResult 守衛）", () => {
  it("keeps raw path/updated_at values and filters non-record rows", () => {
    const result = decodeHistoryResult({
      items: [{ path: "/s/tok/?resume=1", label: "單部影片名稱", updated_at: "2024-01-01T00:00:00Z" }, "junk", null, {}],
      error: null,
    });
    expect(result?.error).toBeNull();
    expect(result?.items).toEqual([
      { path: "/s/tok/?resume=1", label: "單部影片名稱", updatedAt: "2024-01-01T00:00:00Z" },
      { path: undefined, label: undefined, updatedAt: undefined },
    ]);
    expect(decodeHistoryEntry("x")).toBeNull();
  });

  it("degrades a non-object payload to an empty result", () => {
    expect(decodeHistoryResult(null)).toEqual({ items: [], error: null });
    expect(decodeHistoryResult({ items: "junk" })).toEqual({ items: [], error: null });
  });
});

describe("features/history/api（history.ts 呼叫點與錯誤文案）", () => {
  it("GETs /api/user/history exactly like history.ts:78-81", async () => {
    const calls: Array<{ url: string; init: RequestInit | undefined }> = [];
    const api = createHistoryApi(async (url, init) => {
      calls.push({ url, init });
      return jsonResponse(200, { items: [] });
    });
    const controller = new AbortController();
    await api.list(controller.signal);
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/user/history");
    const init = calls[0].init;
    expect(init?.method ?? "GET").toBe("GET");
    expect(init?.credentials).toBe("same-origin");
    expect(init?.cache).toBe("no-store");
    expect((init?.headers ?? {}) as Record<string, string>).toEqual({ Accept: "application/json" });
    expect(init?.signal).toBe(controller.signal);
  });

  it("throws the legacy result.error copy, else 無法載入個人觀看紀錄。 (history.ts:85-86)", async () => {
    const withError = createHistoryApi(async () => jsonResponse(500, { error: "伺服器忙碌。" }));
    await expect(withError.list()).rejects.toThrow("伺服器忙碌。");
    const withoutError = createHistoryApi(async () => jsonResponse(500, {}));
    await expect(withoutError.list()).rejects.toThrow(HISTORY_FETCH_ERROR);
  });

  it("maps logout failures to the legacy copy (history.ts:92-96)", () => {
    expect(logoutErrorMessage(createHttpError(400, { error: "裝置驗證失敗。" }))).toBe("裝置驗證失敗。");
    expect(logoutErrorMessage(createHttpError(500, {}))).toBe(LOGOUT_FALLBACK_ERROR);
    expect(logoutErrorMessage(new Error("炸裂"))).toBe("炸裂");
    expect(logoutErrorMessage(createNetworkError())).toBe(LOGOUT_FALLBACK_ERROR);
  });
});
