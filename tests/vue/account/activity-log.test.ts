import { describe, expect, it } from "vitest";
import { createActivityLogApi, decodeActivityLogPage } from "@/features/account/activity-log";
import type { Transport, TransportRequest } from "@/api/transport";

describe("activity log", () => {
  it("decodes the three record types and drops unknown ones", () => {
    const page = decodeActivityLogPage({
      items: [
        { id: "a", type: "web", created_at: "2026-12-15T00:00:00Z", status: "success", source: "web", action: "POST /api/folders", target: "/api/folders", status_code: 201, ip_address: "203.0.113.1" },
        { id: "b", type: "api", created_at: "2026-12-15T00:00:00Z", status: "success", source: "mcp", action: "tool get_video", status_code: 200 },
        { id: "c", type: "ai", created_at: "2026-12-15T00:00:00Z", status: "success", question: "問題", answer: "回答" },
        { id: "d", type: "login", created_at: "2026-12-15T00:00:00Z", status: "success" },
        "not-a-record",
      ],
      total: 3, limit: 20, offset: 0, retention_days: 90,
    });
    expect(page?.items.map((item) => item.type)).toEqual(["web", "api", "ai"]);
    expect(page?.items[0].statusCode).toBe(201);
    expect(page?.items[2].answer).toBe("回答");
    expect(page?.retentionDays).toBe(90);
    expect(decodeActivityLogPage({ total: 1 })).toBeNull();
  });

  it("asks for the signed-in user's own page with filters", async () => {
    const calls: Array<{ path: string; request: TransportRequest }> = [];
    const transport: Transport = {
      send(path, request = {}) {
        calls.push({ path, request });
        return Promise.resolve({ status: 200, body: { items: [], total: 0, limit: 20, offset: 40, retention_days: 90 } });
      },
    };
    const page = await createActivityLogApi(transport).list({ type: "ai", limit: 20, offset: 40 });
    expect(page.total).toBe(0);
    expect(calls).toHaveLength(1);
    expect(calls[0].path).toBe("/api/user/activity?type=ai&limit=20&offset=40");
    expect(calls[0].request.method).toBe("GET");
  });
});
