import { describe, expect, it } from "vitest";
import { createAdminClient } from "@/api/clients/admin";
import type { Transport, TransportRequest } from "@/api/transport";
import { createAdminApi } from "@/features/admin/api";
import { canView } from "@/features/admin/sections";
import { decodeFeedbackRow } from "@/features/admin/types";

const report = {
  id: 42,
  owner: "viewer@vidora.test",
  video_id: "video-1",
  video_title: "測試影片",
  description: "播放器顯示錯誤",
  created_at: "2026-11-10T00:00:00Z",
};

describe("admin feedback inbox", () => {
  it("loads paginated reports from the capability-protected endpoint", async () => {
    const calls: { path: string; request: TransportRequest }[] = [];
    const transport: Transport = {
      send(path, request = {}) {
        calls.push({ path, request });
        return Promise.resolve({
          status: 200,
          body: { items: [report], total: 31, limit: 25, offset: 25 },
        });
      },
    };
    const api = createAdminApi({ client: createAdminClient({ transport }) });
    const result = await api.readSection("feedback", { limit: 25, offset: 25 });

    expect(calls).toHaveLength(1);
    expect(calls[0].path).toBe("/api/admin/feedback?limit=25&offset=25");
    expect(result).toMatchObject({
      kind: "feedback",
      data: {
        items: [{
          id: "42",
          owner: "viewer@vidora.test",
          videoId: "video-1",
          videoTitle: "測試影片",
          description: "播放器顯示錯誤",
          createdAt: "2026-11-10T00:00:00Z",
        }],
        total: 31,
        limit: 25,
        offset: 25,
      },
    });
  });

  it("rejects malformed report rows and gates the section on the admin-only capability", () => {
    expect(decodeFeedbackRow({ ...report, description: "" })).toBeNull();
    expect(canView({ authenticated: true, adminRole: "admin", adminCapabilities: ["feedback.read"], email: null }, "feedback")).toBe(true);
    expect(canView({ authenticated: true, adminRole: "operator", adminCapabilities: [], email: null }, "feedback")).toBe(false);
    expect(canView({ authenticated: true, adminRole: "viewer", adminCapabilities: [], email: null }, "feedback")).toBe(false);
    expect(canView({ authenticated: false, adminRole: "", adminCapabilities: ["feedback.read"], email: null }, "feedback")).toBe(false);
  });
});
