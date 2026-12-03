/**
 * Owner sharing client contract (share-manager.ts fetch calls are the API
 * contract): endpoint paths, verbs and JSON bodies must match the legacy
 * calls byte-for-byte, mutations must never be blindly resent (計畫 5.3), and
 * 429 cooldowns are honoured on reads. X16: passwords/tokens never reach
 * storage and never leak into messages.
 *
 * 留待真實瀏覽器／Go E2E：真實 401 導向、Cookie 同源行為與 Go 端參數驗證矩陣。
 */
import { describe, expect, it, vi } from "vitest";
import { createTransport, type FetchLike, type ResponseLike } from "@/api/transport";
import { createRetryGate, type SleepFn } from "@/api/retry";
import { createSharingClient, shareCollectionPath, shareItemPath } from "@/api/clients/sharing";
import { isApiError } from "@/api/errors";

function response(overrides: { status?: number; contentType?: string; body?: string; headers?: Record<string, string> } = {}): ResponseLike {
  const status = overrides.status ?? 200;
  const headerMap: Record<string, string> = {
    ...(overrides.contentType ? { "content-type": overrides.contentType } : {}),
    ...overrides.headers,
  };
  const body = overrides.body ?? "";
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: (name: string) => headerMap[name.toLowerCase()] ?? null },
    async text() { return body; },
    async json() { return JSON.parse(body) as unknown; },
    async blob() { return new Blob([body]); },
  };
}

function json(body: unknown, status = 200): ResponseLike {
  return response({ status, contentType: "application/json", body: JSON.stringify(body) });
}

interface RecordedRequest {
  path: string;
  method: string;
  body: string | null;
}

function recorder(routes: (request: RecordedRequest) => ResponseLike): {
  requests: RecordedRequest[];
  fetchImpl: FetchLike;
} {
  const requests: RecordedRequest[] = [];
  return {
    requests,
    fetchImpl: async (input, init) => {
      const request: RecordedRequest = {
        path: input,
        method: init?.method ?? "GET",
        body: typeof init?.body === "string" ? init.body : null,
      };
      requests.push(request);
      return routes(request);
    },
  };
}

function bodyOf(request: RecordedRequest): Record<string, unknown> {
  return request.body === null ? {} : (JSON.parse(request.body) as Record<string, unknown>);
}

const noopSleep: SleepFn = async () => undefined;

describe("api/clients/sharing endpoint contract (share-manager.ts fetch calls)", () => {
  it("uses the legacy collection and item URLs verbatim", () => {
    // endpoint() share-manager.ts:269-270 + item URLs :417/:982/:1000.
    expect(shareCollectionPath("video", "v 1")).toBe("/api/videos/v%201/shares");
    expect(shareCollectionPath("folder", "f/1")).toBe("/api/folders/f%2F1/shares");
    expect(shareItemPath("video", "v1", "s:1")).toBe("/api/videos/v1/shares/s%3A1");
    expect(shareItemPath("folder", "f1", "s1", true)).toBe("/api/folders/f1/shares/s1?permanent=1");
  });

  it("lists shares on GET and decodes the lenient envelope", async () => {
    const log = recorder(() => json({
      shares: [{ id: "s1", status: "active" }],
      sharing_enabled: true,
      email_available: false,
    }));
    const client = createSharingClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      gate: createRetryGate({ sleep: noopSleep }),
      sleep: noopSleep,
    });
    const result = await client.listShares("folder", "f1");
    expect(log.requests).toEqual([{ path: "/api/folders/f1/shares", method: "GET", body: null }]);
    expect(result.sharingEnabled).toBe(true);
    expect(result.emailAvailable).toBe(false);
    expect(result.shares[0]?.id).toBe("s1");
  });

  it("treats absent flags/shares as false/empty like share-manager.ts:856-858", async () => {
    const log = recorder(() => json({}));
    const client = createSharingClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      gate: createRetryGate({ sleep: noopSleep }),
      sleep: noopSleep,
    });
    const result = await client.listShares("video", "v1");
    expect(result).toEqual({ shares: [], sharingEnabled: false, emailAvailable: false });
  });

  it("POSTs the create body with the legacy key set (capability flags serialized)", async () => {
    const log = recorder(() => json({ share: { id: "s9", status: "active" } }));
    const client = createSharingClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      gate: createRetryGate({ sleep: noopSleep }),
      sleep: noopSleep,
    });
    await client.createShare("video", "v1", {
      label: "客戶審閱",
      password: "hunter2hunter2",
      expires_at: "2026-01-01T00:00:00.000Z",
      max_views: null,
      allowed_emails: ["a@example.com"],
      watermark_enabled: true,
      watermark_text: "僅供授權觀看",
      subtitles_enabled: true,
      allow_chapters: false,
    });
    const request = log.requests[0];
    expect(request.path).toBe("/api/videos/v1/shares"); // share-manager.ts:961
    expect(request.method).toBe("POST");
    expect(bodyOf(request)).toEqual({
      label: "客戶審閱",
      password: "hunter2hunter2",
      expires_at: "2026-01-01T00:00:00.000Z",
      max_views: null,
      allowed_emails: ["a@example.com"],
      watermark_enabled: true,
      watermark_text: "僅供授權觀看",
      subtitles_enabled: true,
      allow_chapters: false,
    });
  });

  it("PUTs settings/AI/selection/notification bodies with their legacy keys", async () => {
    const log = recorder(() => json({ share: { id: "s1", status: "active" } }));
    const client = createSharingClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      gate: createRetryGate({ sleep: noopSleep }),
      sleep: noopSleep,
    });
    await client.updateSettings("video", "v1", "s1", {
      expected_settings_revision: 5,
      label: "新名稱",
      max_views: 20,
      allowed_emails: [],
      watermark_enabled: false,
      watermark_text: "僅供授權觀看",
      subtitles_enabled: true,
      allow_chapters: true,
      expires_at: null,
      password: "",
    });
    await client.updateAi("video", "v1", "s1", {
      allow_ai: true,
      ai_anonymous_limit: 2,
      expected_revision: 3,
    });
    await client.updateSelection("folder", "f1", "s1", {
      video_ids: ["v1", "v2"],
      expected_revision: 6,
    });
    await client.sendNotification("folder", "f1", "s1", {
      notification: { change_ids: ["chg-1"], recipients: ["viewer@example.com"] },
    });

    expect(log.requests.map((request) => [request.path, request.method])).toEqual([
      ["/api/videos/v1/shares/s1", "PUT"], // share-manager.ts:416-417
      ["/api/videos/v1/shares/s1", "PUT"], // :579-581
      ["/api/folders/f1/shares/s1", "PUT"], // :783
      ["/api/folders/f1/shares/s1", "PUT"], // :839-840
    ]);
    expect(bodyOf(log.requests[0])).toEqual({
      expected_settings_revision: 5,
      label: "新名稱",
      max_views: 20,
      allowed_emails: [],
      watermark_enabled: false,
      watermark_text: "僅供授權觀看",
      subtitles_enabled: true,
      allow_chapters: true,
      expires_at: null,
      password: "",
    });
    expect(bodyOf(log.requests[1])).toEqual({
      allow_ai: true,
      ai_anonymous_limit: 2,
      expected_revision: 3,
    });
    expect(bodyOf(log.requests[2])).toEqual({ video_ids: ["v1", "v2"], expected_revision: 6 });
    expect(bodyOf(log.requests[3])).toEqual({
      notification: { change_ids: ["chg-1"], recipients: ["viewer@example.com"] },
    });
  });

  it("omits expected_revision when the share has no ai_revision (legacy :581 verbatim)", async () => {
    const log = recorder(() => json({ share: { id: "s1", status: "active" } }));
    const client = createSharingClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      gate: createRetryGate({ sleep: noopSleep }),
      sleep: noopSleep,
    });
    await client.updateAi("video", "v1", "s1", { allow_ai: false, ai_anonymous_limit: null });
    expect(bodyOf(log.requests[0])).toEqual({ allow_ai: false, ai_anonymous_limit: null });
  });

  it("DELETEs revoke without ?permanent=1 and delete with it (:982/:1000)", async () => {
    const log = recorder(() => response({ status: 204 }));
    const client = createSharingClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      gate: createRetryGate({ sleep: noopSleep }),
      sleep: noopSleep,
    });
    await client.revokeShare("video", "v1", "s1");
    await client.deleteShare("video", "v1", "s1");
    expect(log.requests.map((request) => [request.path, request.method])).toEqual([
      ["/api/videos/v1/shares/s1", "DELETE"],
      ["/api/videos/v1/shares/s1?permanent=1", "DELETE"],
    ]);
  });

  it("pages folder videos exactly like :864 and filters to playable videos", async () => {
    const videos = Array.from({ length: 200 }, (_, index) => ({
      id: `v${index}`, title: "T", has_media: true, archived: false, folder_archived: false,
    }));
    const log = recorder((request) => (request.path.includes("offset=0")
      ? json({ videos, total: 203 })
      : json({
        videos: [
          { id: "v200", has_media: true },
          { id: "v201", has_media: false }, // no media → dropped (:848)
          { id: "v202", has_media: true, archived: true }, // archived → dropped
          { id: "v203", has_media: true, folder_archived: true }, // dropped
        ],
        total: 203,
      })));
    const client = createSharingClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      gate: createRetryGate({ sleep: noopSleep }),
      sleep: noopSleep,
    });
    const playable = await client.listFolderVideos("f1");
    expect(log.requests.map((request) => request.path)).toEqual([
      "/api/videos?folder_id=f1&limit=200&offset=0",
      "/api/videos?folder_id=f1&limit=200&offset=200",
    ]);
    expect(playable).toHaveLength(201);
    expect(playable[200]?.id).toBe("v200");
  });

  it("fails folder paging when a page is short before the total (:867-868)", async () => {
    const log = recorder(() => json({ videos: [], total: 5 }));
    const client = createSharingClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      gate: createRetryGate({ sleep: noopSleep }),
      sleep: noopSleep,
    });
    await expect(client.listFolderVideos("f1")).rejects.toThrow("資料夾影片載入不完整。");
  });
});

describe("api/clients/sharing retry + error policy (計畫 5.3, X16)", () => {
  it("never resends mutations but retries safe reads", async () => {
    let attempts = 0;
    const log = recorder(() => {
      attempts += 1;
      return json({ error: "boom" }, 500);
    });
    const client = createSharingClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      gate: createRetryGate({ sleep: noopSleep }),
      sleep: noopSleep,
      random: () => 0.5,
    });
    await expect(client.createShare("video", "v1", {
      label: "", expires_at: null, max_views: null, allowed_emails: [],
      watermark_enabled: true, watermark_text: "僅供授權觀看",
      subtitles_enabled: true, allow_chapters: false,
    })).rejects.toBeTruthy();
    expect(attempts).toBe(1); // mutations are single-shot (runOnce)

    await expect(client.listShares("video", "v1")).rejects.toBeTruthy();
    expect(attempts).toBe(1 + 3); // reads back off (runSafeRead, 3 attempts)
  });

  it("honours the 429 cooldown delay on reads", async () => {
    // One deterministic virtual clock drives everything: the gate reads
    // it through its injected now/sleep, and Date.now — which runSafeRead
    // uses to set the shared cooldown deadline — is stubbed to the same
    // clock. The fake sleep advances virtual time synchronously, so the
    // recorded waits are exact. On a wall clock this flaked on CI: 1ms of
    // real time between the 429 and the next gate.acquire shaved the
    // shared-cooldown wait to 999ms.
    let virtualNow = 1_700_000_000_000;
    const delays: number[] = [];
    const sleep: SleepFn = async (ms) => {
      delays.push(ms);
      virtualNow += ms;
    };
    const dateNow = vi.spyOn(Date, "now").mockImplementation(() => virtualNow);
    try {
      let attempts = 0;
      const log = recorder(() => {
        attempts += 1;
        return attempts === 1
          ? json({ error: "操作過於頻繁。", retry_after: 1 }, 429)
          : json({ shares: [] });
      });
      const client = createSharingClient({
        transport: createTransport({ fetchImpl: log.fetchImpl }),
        gate: createRetryGate({ now: () => virtualNow, sleep }),
        sleep,
        random: () => 0.5,
      });
      await client.listShares("video", "v1");
    } finally {
      dateNow.mockRestore();
    }
    // rateLimitDelayMs: clamp(1s, 1s, 60s) = 1s with zero jitter at
    // random=0.5. The backoff sleep lands virtual time exactly on the
    // gate's cooldown deadline, so the second attempt waits no longer:
    // the only recorded delay is the 1s the server demanded.
    expect(delays).toEqual([1000]);
  });

  it("classifies 409/410 with their status intact and reports 401 once", async () => {
    let unauthorized = 0;
    let request = 0;
    const log = recorder(() => {
      request += 1;
      if (request === 1) return json({ error: "衝突" }, 409);
      if (request === 2) return json({ error: "已取消" }, 410);
      return json({ error: "unauthorized" }, 401);
    });
    const client = createSharingClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      gate: createRetryGate({ sleep: noopSleep }),
      sleep: noopSleep,
      onUnauthorized: () => { unauthorized += 1; },
    });
    const conflict = await client.updateSettings("video", "v1", "s1", {
      expected_settings_revision: 1,
      label: "",
      max_views: null,
      allowed_emails: [],
      watermark_enabled: false,
      watermark_text: "",
      subtitles_enabled: false,
      allow_chapters: false,
    }).catch((cause: unknown) => cause);
    expect(isApiError(conflict) && conflict.kind === "http" && conflict.status === 409).toBe(true);
    expect(unauthorized).toBe(0);

    const gone = await client.updateAi("video", "v1", "s1", { allow_ai: true, ai_anonymous_limit: null })
      .catch((cause: unknown) => cause);
    expect(isApiError(gone) && gone.kind === "http" && gone.status === 410).toBe(true);

    const denied = await client.listShares("video", "v1").catch((cause: unknown) => cause);
    expect(isApiError(denied) && denied.kind === "http" && denied.status === 401).toBe(true);
    await client.listShares("video", "v1").catch(() => undefined);
    expect(unauthorized).toBe(1); // one login hand-off, never a resend loop (X07 family)
  });

  it("keeps passwords out of storage and error messages (X16)", async () => {
    const secret = "hunter2hunter2";
    const log = recorder(() => json({ error: "伺服器拒絕" }, 500));
    const client = createSharingClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      gate: createRetryGate({ sleep: noopSleep }),
      sleep: noopSleep,
    });
    const failure = await client.createShare("video", "v1", {
      label: "", password: secret, expires_at: null, max_views: null, allowed_emails: [],
      watermark_enabled: true, watermark_text: "僅供授權觀看",
      subtitles_enabled: true, allow_chapters: false,
    }).catch((cause: unknown) => cause);
    // The password travels only inside the request body (API contract)…
    expect(log.requests[0]?.body ?? "").toContain(secret);
    // …and never into storage or the surfaced message.
    expect(window.localStorage.length).toBe(0);
    expect(window.sessionStorage.length).toBe(0);
    expect(isApiError(failure) ? failure.message : "").not.toContain(secret);
  });
});
