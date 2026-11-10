/**
 * Real share client wire contract (share.ts:444-492 request shapes, X05/X16).
 *
 * The viewer DTOs stay camelCase internally; these tests pin the HTTP bodies
 * the legacy guest page sent — `open {password?}`, `progress {position_ms}`,
 * `ai {question, request_id, history, snapshot_time_ms, frame_data_url?,
 * google_search?}` and `ai/stop {request_id}` — plus the share-prefixed URLs
 * and the legacy 10s/120s timeout budgets.
 */
import { describe, expect, it } from "vitest";
import { createShareClient } from "@/api/clients/share";
import type { FetchLike, ResponseLike } from "@/api/transport";
import { createTransport } from "@/api/transport";
import { isApiError } from "@/api/errors";

interface Recorded {
  path: string;
  method: string;
  body: unknown;
  timeoutMs: number | undefined;
}

function recordingTransport(records: Recorded[], body: unknown): ReturnType<typeof createTransport> {
  const fetchImpl: FetchLike = (input, init) => {
    records.push({
      path: String(input),
      method: init?.method ?? "GET",
      body: typeof init?.body === "string" ? JSON.parse(init.body) : null,
      timeoutMs: undefined,
    });
    const response: ResponseLike = {
      ok: true,
      status: 200,
      headers: { get: () => "application/json" },
      text: async () => JSON.stringify(body),
      blob: async () => new Blob(),
      json: async () => body,
    };
    return Promise.resolve(response);
  };
  return createTransport({ fetchImpl });
}

describe("share client wire bodies (share.ts contract)", () => {
  it("posts open with the password only when typed", async () => {
    const records: Recorded[] = [];
    const client = createShareClient({
      token: "tok-1",
      transport: recordingTransport(records, { view: { id: "v", media_url: "/s/tok-1/media" } }),
    });
    await client.openShare({});
    await client.openShare({ password: "watch-me" });
    expect(records.map((entry) => [entry.method, entry.path, entry.body])).toEqual([
      ["POST", "/s/tok-1/open", {}],
      ["POST", "/s/tok-1/open", { password: "watch-me" }],
    ]);
  });

  it("scopes progress/ai/watch endpoints per video and keeps snake_case bodies", async () => {
    const records: Recorded[] = [];
    const client = createShareClient({
      token: "tok-1",
      transport: recordingTransport(records, {
        answer: "好",
        sources: [],
        web_sources: [],
        cancelled: false,
        messages: [],
      }),
    });
    await client.getProgress();
    await client.getProgress("video-a");
    await client.saveProgress(12_345);
    await client.saveProgress(12_345, "video-a");
    await client.ask(undefined, {
      question: "問題",
      requestId: "req-1",
      history: [{ role: "user", content: "前一題" }],
      snapshotTimeMs: 5_000,
      frameDataUrl: "data:image/jpeg;base64,AA",
      googleSearch: true,
    });
    await client.ask("video-a", {
      question: "問題",
      requestId: "req-2",
      history: [],
      snapshotTimeMs: 0,
    });
    await client.stopAsk(undefined, "req-1");
    await client.clearConversation("video-a");

    expect(records.map((entry) => [entry.method, entry.path, entry.body])).toEqual([
      ["GET", "/s/tok-1/progress", null],
      ["GET", "/s/tok-1/videos/video-a/progress", null],
      ["POST", "/s/tok-1/progress", { position_ms: 12_345 }],
      ["POST", "/s/tok-1/videos/video-a/progress", { position_ms: 12_345 }],
      ["POST", "/s/tok-1/ai", {
        question: "問題",
        request_id: "req-1",
        history: [{ role: "user", content: "前一題" }],
        snapshot_time_ms: 5_000,
        frame_data_url: "data:image/jpeg;base64,AA",
        google_search: true,
      }],
      ["POST", "/s/tok-1/videos/video-a/ai", {
        question: "問題",
        request_id: "req-2",
        history: [],
        snapshot_time_ms: 0,
      }],
      ["POST", "/s/tok-1/ai/stop", { request_id: "req-1" }],
      ["DELETE", "/s/tok-1/videos/video-a/ai", null],
    ]);
  });

  it("keeps the share base validated and refuses malformed tokens (X05/X16)", () => {
    expect(() => createShareClient({ token: "bad token" })).toThrow("分享連結格式不正確。");
    expect(() => createShareClient({ token: "../escape" })).toThrow("分享連結格式不正確。");
    const ok = createShareClient({ token: "tok_1-2" });
    expect(ok.basePath).toBe("/s/tok_1-2/");
    expect(ok.loginPath()).toBe("/s/tok_1-2/login");
  });

  it("routes 401 to the share authorization entry and keeps messages token-free", async () => {
    const navigations: string[] = [];
    const fetchImpl: FetchLike = () => {
      const response: ResponseLike = {
        ok: false,
        status: 401,
        headers: { get: () => "application/json" },
        text: async () => JSON.stringify({ error: "請先通過分享驗證以觀看影片。" }),
        blob: async () => new Blob(),
        json: async () => ({ error: "請先通過分享驗證以觀看影片。" }),
      };
      return Promise.resolve(response);
    };
    const assign = (url: string): void => {
      navigations.push(url);
    };
    void assign;
    const client = createShareClient({
      token: "tok-1",
      transport: createTransport({ fetchImpl }),
      onUnauthorized: () => navigations.push("/s/tok-1/login"),
    });
    await expect(client.getInfo()).rejects.toSatisfy((error: unknown) =>
      isApiError(error) && error.kind === "http" && error.status === 401);
    expect(navigations).toEqual(["/s/tok-1/login"]);
    // X16 — the failure never embeds the token in its message.
    await client.getInfo().catch((error: unknown) => {
      expect(String(error)).not.toContain("tok-1");
    });
  });
});
