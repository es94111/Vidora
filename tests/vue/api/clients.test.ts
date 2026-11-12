import { describe, expect, it } from "vitest";
import { createTransport, type FetchLike, type ResponseLike } from "@/api/transport";
import { createWorkspaceClient } from "@/api/clients/workspace";
import { createShareClient } from "@/api/clients/share";
import { createAdminClient } from "@/api/clients/admin";
import { isApiError } from "@/api/errors";

// 計畫 5.3 / X07 / X16: three authorization contexts with *different* 401
// handling — workspace follows the member login flow, share re-enters the share
// authorization under /s/<token>/login, admin reports once and never resends.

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

interface CallLog {
  paths: string[];
  fetchImpl: FetchLike;
}

function router(routes: (path: string) => ResponseLike): CallLog {
  const paths: string[] = [];
  return {
    paths,
    fetchImpl: async (input) => {
      paths.push(input);
      return routes(input);
    },
  };
}

const SESSION_OK = json({ authenticated: true, email: "a@b.c", auth_enabled: true });

describe("api/clients workspace 401 (member login flow, app.ts:786)", () => {
  it("hands control to the login flow exactly once and never loops", async () => {
    let unauthorized = 0;
    const log = router(() => json({ error: "unauthorized" }, 401));
    const client = createWorkspaceClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { unauthorized += 1; },
    });
    await expect(client.getSession()).rejects.toBeTruthy();
    await expect(client.getConfig()).rejects.toBeTruthy();
    expect(unauthorized).toBe(1); // 依既有流程導登入一次，不無限重送 (G13)
    expect(log.paths).toEqual(["/api/session", "/api/config"]);
  });

  it("does not engage for successful reads", async () => {
    let unauthorized = 0;
    const log = router((path) => (path === "/api/config" ? json({ ai_available: true }) : SESSION_OK));
    const client = createWorkspaceClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { unauthorized += 1; },
    });
    const session = await client.getSession();
    expect(session.email).toBe("a@b.c");
    expect(unauthorized).toBe(0);
  });
});

describe("api/clients workspace reads (aligned legacy endpoints)", () => {
  it("builds the legacy video-list query and decodes pages", async () => {
    const log = router((path) => (path.startsWith("/api/videos?")
      ? json({ videos: [{ id: "v1", title: "T" }], total: 1 })
      : SESSION_OK));
    const client = createWorkspaceClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { /* noop */ },
    });
    const page = await client.listVideos({ archived: true, search: " cat ", tags: ["a", "b"] });
    expect(page.videos[0].id).toBe("v1");
    expect(log.paths).toEqual(["/api/videos?archived=1&q=cat&tags=a%2Cb"]); // app.ts:997-1003
  });

  it("decodes folders, jobs and performs the legacy logout call", async () => {
    const log = router((path) => {
      if (path.startsWith("/api/folders")) return json({ folders: [{ id: "f1", name: "F", archived: false, video_count: 0 }] });
      if (path === "/api/videos/v1/job") return json({ job: { id: "j1", kind: "translate", status: "queued", video_id: "v1", created_at: "2026-01-01T00:00:00Z" } });
      return json({});
    });
    const client = createWorkspaceClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { /* noop */ },
    });
    const folders = await client.listFolders(false);
    expect(folders.folders[0].id).toBe("f1");
    expect((await client.getVideoJob("v1"))?.status).toBe("queued");
    await client.logout(true);
    expect(log.paths).toEqual([
      "/api/folders?archived=0",
      "/api/videos/v1/job",
      "/auth/logout?all=1",
    ]);
  });
});

describe("api/clients share 401 (original share authorization, X07)", () => {
  const TOKEN = "share-token-1";

  it("routes every call under /s/<token>/ and re-enters share login — never member /login", async () => {
    let shareLogin = "";
    const log = router(() => json({ error: "unauthorized" }, 401));
    const client = createShareClient({
      token: TOKEN,
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { shareLogin = client.loginPath(); },
    });
    await expect(client.getInfo()).rejects.toBeTruthy();
    expect(shareLogin).toBe(`/s/${TOKEN}/login`);
    expect(log.paths).toEqual([`/s/${TOKEN}/info`]);
    for (const path of log.paths) {
      expect(path.startsWith("/api")).toBe(false); // 一般 /api client 不得誤接管 (§2.3)
    }
  });

  it("keeps the token out of storage and error messages (X16)", async () => {
    const log = router(() => json({ password_required: true, google_required: false }));
    const client = createShareClient({
      token: TOKEN,
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { /* noop */ },
    });
    await client.getInfo();
    const stored = [
      window.localStorage.getItem(TOKEN),
      window.sessionStorage.getItem(TOKEN),
      Object.entries(window.localStorage).map(([, value]) => value).join("|"),
      Object.entries(window.sessionStorage).map(([, value]) => value).join("|"),
    ].join("|");
    expect(stored).not.toContain(TOKEN);

    let message = "";
    try {
      createShareClient({ token: "bad token/../x" });
    } catch (error) {
      message = error instanceof Error ? error.message : "";
    }
    expect(message).toBe("分享連結格式不正確。");
    expect(message).not.toContain("bad token");
  });

  it("decodes share capabilities from the share info endpoint", async () => {
    const log = router(() => json({
      password_required: true,
      google_required: true,
      google_authorized: false,
      google_email: null,
    }));
    const client = createShareClient({
      token: TOKEN,
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { /* noop */ },
    });
    expect(await client.getInfo()).toEqual({
      passwordRequired: true,
      googleRequired: true,
      googleAuthorized: false,
      googleEmail: null,
    });
  });

  it("supports scoped status reads and single-shot mutations via call()", async () => {
    const log = router((path) => (path.endsWith("/status")
      ? json({ active: true, expires_at: null })
      : json({ ok: true })));
    const client = createShareClient({
      token: TOKEN,
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { /* noop */ },
    });
    expect(await client.getStatus("vid-1")).toEqual({ active: true, expiresAt: null });
    const echoed = await client.call("progress", (value) => (
      value && typeof value === "object" ? { ok: "ok" in value } : null), {
      method: "POST",
      body: { position_ms: 1000 },
    });
    expect(echoed.ok).toBe(true); // mutation path (runOnce) keeps the share base
    expect(log.paths).toEqual([`/s/${TOKEN}/videos/vid-1/status`, `/s/${TOKEN}/progress`]);
  });
});

describe("api/clients admin (no endless resend, X29)", () => {
  it("reports 401 once and performs exactly one request per call", async () => {
    let unauthorized = 0;
    const log = router(() => json({ error: "unauthorized" }, 401));
    const client = createAdminClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { unauthorized += 1; },
    });
    const decode = (value: unknown) => (typeof value === "object" && value !== null ? value : null);
    await expect(client.read("/api/admin/summary", decode)).rejects.toBeTruthy();
    await expect(client.read("/api/admin/summary", decode)).rejects.toBeTruthy();
    expect(log.paths).toEqual(["/api/admin/summary", "/api/admin/summary"]); // 一呼叫一請求，絕不自動重送
    expect(unauthorized).toBe(1);
  });

  it("classifies payloads that fail decoding as invalid-response (G21)", async () => {
    const log = router(() => json({ suprise: true }));
    const client = createAdminClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { /* noop */ },
    });
    const strict = () => null;
    const error = await client.read("/api/admin/summary", strict).catch((cause: unknown) => cause);
    expect(isApiError(error)).toBe(true);
    if (isApiError(error)) expect(error.kind).toBe("invalid-response");
  });

  it("sends admin mutations exactly once (X29)", async () => {
    const log = router(() => json({ job: null }));
    const client = createAdminClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { /* noop */ },
    });
    const result = await client.mutate("/api/admin/jobs/j1/cancel", { method: "POST", body: {} }, (value) => (
      value && typeof value === "object" && "job" in value ? { job: value.job } : null));
    expect(result.job).toBeNull();
    expect(log.paths).toEqual(["/api/admin/jobs/j1/cancel"]);
  });

  it("sends a JSON Content-Type on bodyless mutations so the admin API does not answer 415", async () => {
    const calls: Array<{ input: string; init?: RequestInit }> = [];
    const fetchImpl: FetchLike = async (input, init) => {
      calls.push({ input, init });
      return json({ ok: true });
    };
    const client = createAdminClient({
      transport: createTransport({ fetchImpl }),
      onUnauthorized: () => { /* noop */ },
    });
    const decode = (value: unknown) => (typeof value === "object" && value !== null ? value : null);
    const contentType = (index: number) => (calls[index]?.init?.headers as Record<string, string> | undefined)?.["Content-Type"];

    await client.mutate("/api/admin/keys/k1", { method: "DELETE" }, decode);
    await client.mutate("/api/admin/jobs/j1/retry", { method: "POST" }, decode);
    await client.mutate("/api/admin/retention", { method: "PUT", body: { days: 30 } }, decode);
    await client.read("/api/admin/overview", decode);
    await client.mutate("/api/admin/backups/upload", {
      method: "POST",
      rawBody: "vdb-bytes",
      contentType: "application/vnd.vidora.backup",
    }, decode);

    expect(contentType(0)).toBe("application/json");
    expect(calls[0]?.init?.body).toBe("{}");
    expect(contentType(1)).toBe("application/json");
    expect(calls[1]?.init?.body).toBe("{}");
    expect(contentType(2)).toBe("application/json");
    expect(calls[2]?.init?.body).toBe(JSON.stringify({ days: 30 }));
    expect(contentType(3)).toBeUndefined();
    expect(calls[3]?.init?.body ?? null).toBeNull();
    expect(contentType(4)).toBe("application/vnd.vidora.backup");
    expect(calls[4]?.init?.body).toBe("vdb-bytes");
  });
});

describe("api/clients decode-failure classification (G21)", () => {
  it("classifies workspace payload failures as invalid-response", async () => {
    const log = router(() => json("not-a-session"));
    const client = createWorkspaceClient({
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { /* noop */ },
    });
    const error = await client.getSession().catch((cause: unknown) => cause);
    expect(isApiError(error)).toBe(true);
    if (isApiError(error)) expect(error.kind).toBe("invalid-response");
  });

  it("classifies share payload failures as invalid-response", async () => {
    const log = router(() => json("not-a-status"));
    const client = createShareClient({
      token: "share-token-1",
      transport: createTransport({ fetchImpl: log.fetchImpl }),
      onUnauthorized: () => { /* noop */ },
    });
    const error = await client.getStatus("vid-1").catch((cause: unknown) => cause);
    expect(isApiError(error)).toBe(true);
    if (isApiError(error)) expect(error.kind).toBe("invalid-response");
  });
});
