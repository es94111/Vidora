import { describe, expect, it, vi } from "vitest";
import { createAdminClient } from "@/api/clients/admin";
import type { Transport, TransportRequest, TransportResult } from "@/api/transport";
import { createHttpError, isApiError } from "@/api/errors";
import { createAdminApi, USAGE_NO_VIDEO } from "@/features/admin/api";
import { updateInstallBody } from "@/features/admin/panel";
import { decodeActionResult, decodeBudgetsData, decodeUserRow } from "@/features/admin/types";
import type { AdminUpdateStatus } from "@/features/admin/types";

// 行為等價：舊 admin.ts / admin-operations.ts / admin-updates.ts 的端點、
// 參數與 body 逐項對照（M02/M03/M04/M06/M08/M10/M11）。
// X29：所有 mutate 都是單發（runOnce），失敗絕不自動重送。

interface Call {
  path: string;
  request: TransportRequest;
}

function harness(respond: (path: string, request: TransportRequest) => TransportResult) {
  const calls: Call[] = [];
  const transport: Transport = {
    send(path, request = {}) {
      calls.push({ path, request });
      return Promise.resolve(respond(path, request));
    },
  };
  const onUnauthorized = vi.fn();
  const client = createAdminClient({ transport, onUnauthorized });
  return { calls, api: createAdminApi({ client }), client, onUnauthorized };
}

const ok = (body: unknown = {}): TransportResult => ({ status: 200, body });

const list = (items: unknown[], total = items.length): unknown => ({
  items, total, limit: 25, offset: 0,
});

describe("admin response decoders", () => {
  it("uses the email primary key when a user row has no id field", () => {
    expect(decodeUserRow({ email: "person@example.test" })?.id).toBe("person@example.test");
  });

  it("preserves budget percentages as decimal strings", () => {
    expect(decodeBudgetsData({ global_usd: null, per_owner_usd: {}, warn_percent: "12.5" })).toEqual({
      globalUsd: null,
      perOwnerUsd: {},
      warnPercent: "12.5",
    });
  });

  it("decodes both backup deletion flags and retention deletion counts", () => {
    expect(decodeActionResult({ deleted: true }).deleted).toBe(true);
    expect(decodeActionResult({ deleted: { usage: 1, errors: 2, audit: 3 } }).deleted).toEqual({
      usage: 1,
      errors: 2,
      audit: 3,
    });
  });
});

describe("users (M02)", () => {
  it("POST /api/admin/users for new, PUT /api/admin/users/{email} for edits, quota blank = null", async () => {
    const created = harness(() => ok({}));
    await created.api.saveUser(null, { display_name: "A", enabled: true, monthly_limit: null, email: "a@vidora.test" });
    expect(created.calls[0].path).toBe("/api/admin/users");
    expect(created.calls[0].request.method).toBe("POST");
    expect(JSON.parse(String(created.calls[0].request.body))).toEqual({
      display_name: "A", enabled: true, monthly_limit: null, email: "a@vidora.test",
    });

    const edited = harness(() => ok({}));
    await edited.api.saveUser(
      { id: "1", email: "a+b@vidora.test", displayName: null, source: "database", enabled: true, adminRole: "", isAdmin: false, membershipRole: "user", monthlyLimit: 5, monthUsed: 0, videoCount: 0, lastLoginAt: null },
      { display_name: "A", enabled: false, monthly_limit: 5 },
    );
    expect(edited.calls[0].path).toBe("/api/admin/users/a%2Bb%40vidora.test");
    expect(edited.calls[0].request.method).toBe("PUT");
  });

  it("revoke-sessions and share revoke use the legacy paths", async () => {
    const h = harness(() => ok({}));
    await h.api.revokeUserSessions("a@vidora.test");
    await h.api.revokeUserShare("a@vidora.test", "share 1");
    expect(h.calls.map((call) => call.path)).toEqual([
      "/api/admin/users/a%40vidora.test/revoke-sessions",
      "/api/admin/users/a%40vidora.test/shares/share%201/revoke",
    ]);
    expect(h.calls.every((call) => call.request.method === "POST")).toBe(true);
  });

  it("membership settings post the whole policy", async () => {
    const h = harness(() => ok({}));
    await h.api.saveMembershipSettings({ registration_open: false });
    expect(h.calls[0].path).toBe("/api/admin/membership/settings");
    expect(JSON.parse(String(h.calls[0].request.body))).toEqual({ registration_open: false });
  });
});

describe("keys (M03)", () => {
  it("the secret rides with exactly one write and is omitted when blank (留白保留原金鑰)", async () => {
    const h = harness(() => ok({}));
    await h.api.saveKey(null, { name: "k", enabled: true, secret: "sk-live-secret" });
    expect(h.calls[0].path).toBe("/api/admin/keys");
    expect(JSON.parse(String(h.calls[0].request.body))).toEqual({ name: "k", enabled: true, secret: "sk-live-secret" });

    await h.api.saveKey(
      { id: "k1", name: "k", readOnly: false, enabled: true, masked: "sk-…ab", fingerprint: "fp", serviceCount: 1, lastUsedAt: null },
      { name: "k", enabled: true },
    );
    expect(h.calls[1].path).toBe("/api/admin/keys/k1");
    expect(JSON.parse(String(h.calls[1].request.body))).toEqual({ name: "k", enabled: true });
    expect(String(h.calls[1].request.body)).not.toContain("secret");
  });
});

describe("services (M03/M04)", () => {
  it("readModels forwards base_url/protocol/kind/key_id and the temporary key verbatim", async () => {
    const h = harness(() => ok({ models: [{ id: "m1" }], other: [], total: 1, other_total: 0, filtered: 0, truncated: false }));
    await h.api.readModels({ base_url: "https://api.example.com/v1", protocol: "openai", kind: "chat", key_id: "k1", secret: "temp" });
    expect(h.calls[0].path).toBe("/api/admin/services/models");
    expect(JSON.parse(String(h.calls[0].request.body))).toEqual({
      base_url: "https://api.example.com/v1", protocol: "openai", kind: "chat", key_id: "k1", secret: "temp",
    });
  });

  it("test-transcription uploads raw octet-stream with the X-Audio-Extension header", async () => {
    const h = harness(() => ok({ ok: true, message: "", latency_ms: 10, character_count: 2, segment_count: 1 }));
    const file = new Blob(["audio"]);
    await h.api.testTranscription("svc 1", file, ".wav");
    expect(h.calls[0].path).toBe("/api/admin/services/svc%201/test-transcription");
    expect(h.calls[0].request.headers?.["X-Audio-Extension"]).toBe(".wav");
    expect(h.calls[0].request.headers?.["Content-Type"]).toBe("application/octet-stream");
    expect(h.calls[0].request.body).toBe(file);
  });

  it("connection test posts once with no body", async () => {
    const h = harness(() => ok({ ok: true, reply: "hi", latency_ms: 5 }));
    await h.api.testService("svc1");
    expect(h.calls[0].path).toBe("/api/admin/services/svc1/test");
    expect(h.calls[0].request.method).toBe("POST");
    expect(h.calls).toHaveLength(1);
  });

  it("service save keeps the legacy body shape (limits_tier defaults to manual)", async () => {
    const h = harness(() => ok({}));
    await h.api.saveService(null, {
      name: "s", kind: "chat", base_url: "https://api.example.com/v1", protocol: "auto",
      model: "m", key_id: "k", backup_id: "", enabled: true, is_default: false,
      retry_count: 3, retry_wait_seconds: 30, rpm: 0, tpm: 0, rpd: 0, limits_tier: "manual",
    });
    const body = JSON.parse(String(h.calls[0].request.body)) as Record<string, unknown>;
    expect(body.limits_tier).toBe("manual");
    expect(body.backup_id).toBe("");
  });
});

describe("usage sub-lists (M06)", () => {
  it("group events use video_id=…, __none__ for videos without id, and paging", async () => {
    const h = harness(() => ok(list([])));
    await h.api.listUsageEvents(null, 25, 25);
    expect(h.calls[0].path).toBe(`/api/admin/usage?video_id=${USAGE_NO_VIDEO}&limit=25&offset=25`);
    await h.api.listUsageEvents("vid 1", 25, 0);
    expect(h.calls[1].path).toBe("/api/admin/usage?video_id=vid+1&limit=25&offset=0"); // URLSearchParams 一致
  });

  it("watch events and job logs use the legacy after/limit contract", async () => {
    const h = harness(() => ok(list([])));
    await h.api.listWatchEvents("act1", 100, 0);
    await h.api.listJobLogs("job1", 17, 100);
    expect(h.calls[0].path).toBe("/api/admin/activity/watch/act1/events?limit=100&offset=0");
    expect(h.calls[1].path).toBe("/api/admin/jobs/job1/logs?after=17&limit=100");
  });
});

describe("jobs / errors / alerts (M08)", () => {
  it("cancel / retry / resolved / acknowledge are single-shot per key", async () => {
    const h = harness(() => ok({}));
    await h.api.cancelJob("j1");
    await h.api.retryJob("j1");
    await h.api.setErrorResolved("e1", true);
    await h.api.acknowledgeAlert("a1");
    expect(h.calls.map((call) => [call.path, call.request.method])).toEqual([
      ["/api/admin/jobs/j1/cancel", "POST"],
      ["/api/admin/jobs/j1/retry", "POST"],
      ["/api/admin/errors/e1", "PUT"],
      ["/api/admin/alerts/a1", "PUT"],
    ]);
    expect(JSON.parse(String(h.calls[2].request.body))).toEqual({ resolved: true });
    expect(JSON.parse(String(h.calls[3].request.body))).toEqual({ acknowledged: true });
  });
});

describe("backups (M10/X29)", () => {
  it("restore sends the RESTORE confirmation exactly once and is never resent", async () => {
    let attempts = 0;
    const h = harness(() => {
      attempts += 1;
      if (attempts === 1) throw createHttpError(502, {});
      return ok({});
    });
    await expect(h.api.restoreBackup("b1")).rejects.toBeTruthy();
    expect(h.calls).toHaveLength(1); // failure does NOT trigger an automatic resend
    expect(JSON.parse(String(h.calls[0].request.body))).toEqual({
      confirm: "RESTORE",
      acknowledge_separate_secrets: true,
    });
  });

  it("upload posts raw .vdb bytes; create/validate/delete use the legacy paths", async () => {
    const h = harness(() => ok({ backup: { status: "running" } }));
    const file = new Blob(["vdb"]);
    await h.api.uploadBackup(file);
    await h.api.createBackup();
    await h.api.validateBackup("b 1");
    await h.api.deleteBackup("b 1");
    expect(h.calls.map((call) => call.path)).toEqual([
      "/api/admin/backups/upload",
      "/api/admin/backups",
      "/api/admin/backups/b%201/validate",
      "/api/admin/backups/b%201",
    ]);
    expect(h.calls[0].request.headers?.["Content-Type"]).toBe("application/octet-stream");
  });
});

describe("updates (M11/X29)", () => {
  const status: AdminUpdateStatus = {
    mode: "bluegreen", txnId: "t1", fromColour: "blue", toColour: "green",
    targetConfigured: true, targetSource: null, updateSource: null, autoUpdate: false,
    phase: "available", reachable: true, configured: true, canUpdate: true, message: "",
    appVersion: "1.0.0", buildCommit: "abc", currentVersion: "v1", latestVersion: "v2",
    currentImageId: "img1", latestImageId: "img2", checkedAt: null, finishedAt: null,
  };

  it("blue-green install binds the confirmation to the image the admin saw", () => {
    expect(updateInstallBody(status)).toEqual({
      confirm: "UPDATE", expected_ref: "v2", expected_image_id: "img2",
    });
    expect(updateInstallBody({ ...status, mode: null })).toEqual({
      confirm: "UPDATE", expected_image_id: "img2",
    });
  });

  it("check/install/auto hit /api/admin/updates/* and answer with the status machine", async () => {
    const h = harness(() => ({ status: 200, body: { ...status, phase: "checking" } }));
    const next = await h.api.installUpdate(updateInstallBody(status));
    expect(next.phase).toBe("checking"); // progress is the server's, not the request's (X29)
    await h.api.checkUpdates();
    await h.api.setAutoUpdate(true);
    expect(h.calls.map((call) => call.path)).toEqual([
      "/api/admin/updates/install",
      "/api/admin/updates/check",
      "/api/admin/updates/auto",
    ]);
    expect(JSON.parse(String(h.calls[2].request.body))).toEqual({ confirm: "AUTO", enabled: true });
  });

  it("a failed install stays single-shot", async () => {
    const h = harness(() => {
      throw createHttpError(503, {});
    });
    await expect(h.api.installUpdate(updateInstallBody(status))).rejects.toBeTruthy();
    expect(h.calls).toHaveLength(1);
  });
});

describe("pricing (M05/X28)", () => {
  it("prices are decimal strings, delete is single-shot, sync reports counts", async () => {
    const h = harness(() => ok({ sync: { status: "updated", backfilled: 2, row_count: 10, added: 1, updated: 2, removed: 3 } }));
    await h.api.savePricing(null, {
      service_id: "svc1", model: "m1",
      input_usd_per_million: "0.000001", output_usd_per_million: null,
    });
    expect(h.calls[0].path).toBe("/api/admin/pricing");
    expect(JSON.parse(String(h.calls[0].request.body))).toEqual({
      service_id: "svc1", model: "m1", input_usd_per_million: "0.000001", output_usd_per_million: null,
    });
    await h.api.deletePricing("p 1");
    expect(h.calls[1].path).toBe("/api/admin/pricing/p%201");
    expect(h.calls[1].request.method).toBe("DELETE");
    const result = await h.api.syncPricing();
    expect(h.calls[2].path).toBe("/api/admin/pricing/sync");
    expect(result.sync?.added).toBe(1); // counts surface for the verdict copy
  });
});

describe("401 handling (A07)", () => {
  it("reports once per client and never resends", async () => {
    const h = harness(() => {
      throw createHttpError(401, {});
    });
    await expect(h.api.cancelJob("j1")).rejects.toBeTruthy();
    await expect(h.api.cancelJob("j1")).rejects.toBeTruthy();
    expect(h.calls).toHaveLength(2); // explicit user retries only
    expect(h.onUnauthorized).toHaveBeenCalledTimes(1); // reported once (A07/A10)
  });

  it("transport-level throws surface as classified API errors", async () => {
    const h = harness(() => {
      throw createHttpError(409, { error: "版本衝突" });
    });
    try {
      await h.api.restoreBackup("b1");
      expect.unreachable();
    } catch (cause) {
      expect(isApiError(cause)).toBe(true);
    }
  });
});
