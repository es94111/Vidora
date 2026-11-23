import { describe, expect, it } from "vitest";
import {
  buildSectionQuery,
  can,
  canManageUser,
  canView,
  exportCsvUrl,
  isPagedSection,
  NAV_GROUPS,
  resolveSectionId,
  SECTIONS,
  validateFilterRange,
} from "@/features/admin/sections";
import type { AdminSessionInfo } from "@/features/admin/types";

// M01 角色矩陣（admin／operator／viewer／member／guest／未登入／本機免登入），
// M07（活動僅完整管理員）、X24（UI 能力決定載入點；後端仍最終）。

const CAPS_ALL = [
  "users.read", "users.write", "services.read", "services.write", "keys.read", "keys.write",
  "usage.read", "activity.read", "errors.read", "errors.write", "audit.read", "jobs.read",
  "jobs.write", "health.read", "updates.read", "updates.write", "settings.read", "settings.write",
  "pricing.read", "pricing.write", "budgets.read", "budgets.write", "alerts.read", "alerts.ack",
  "backups.read", "backups.write", "exports.read", "overview.read", "roles.read", "costs.read", "quality.read",
  "feedback.read",
];

function session(role: string, capabilities: string[], authenticated = true): AdminSessionInfo {
  return { authenticated, adminRole: role, adminCapabilities: capabilities, email: "admin@vidora.test" };
}

const admin = { ...session("admin", CAPS_ALL), isFullAdmin: true };
const operator = session("operator", ["users.read", "users.write", "jobs.read", "jobs.write", "errors.read", "errors.write", "alerts.read", "alerts.ack", "usage.read", "audit.read", "overview.read"]);
const viewer = session("viewer", ["users.read", "jobs.read", "errors.read", "audit.read", "usage.read", "overview.read", "activity.read"]);
const member = session("", [], true);
const guest = session("", [], false);
const navSections = NAV_GROUPS.flatMap((group) => group.topics.flatMap((topic) => topic.sections));

describe("role capability matrix (M01)", () => {
  it("admin sees every section including activity (full admin + exports.read)", () => {
    for (const section of navSections) {
      expect(canView(admin, section), section).toBe(true);
    }
  });

  it("restricts prompt management to product and deployment admins", () => {
    expect(canView(admin, "ask-prompts")).toBe(true);
    expect(canView(session("admin", CAPS_ALL), "ask-prompts")).toBe(false);
    expect(canView(operator, "ask-prompts")).toBe(false);
  });

  it("operator cannot reach keys, settings, pricing, budgets, exports or feedback", () => {
    expect(canView(operator, "keys")).toBe(false);
    expect(canView(operator, "feedback")).toBe(false);
    expect(canView(operator, "retention")).toBe(false);
    expect(canView(operator, "pricing")).toBe(false);
    expect(canView(operator, "budgets")).toBe(false);
    expect(can(operator, "exports.read")).toBe(false);
    // …but the day-to-day operations remain visible.
    expect(canView(operator, "users")).toBe(true);
    expect(canView(operator, "jobs")).toBe(true);
    expect(canView(operator, "alerts")).toBe(true);
  });

  it("feedback remains unavailable to viewers without the admin-only capability", () => {
    expect(canView(viewer, "feedback")).toBe(false);
  });

  it("activity is full-admin only even when a capability list mentions it (M07)", () => {
    expect(canView(viewer, "activity")).toBe(false);
    expect(canView(admin, "activity")).toBe(true);
    const adminWithoutExports = session("admin", ["activity.read"]);
    expect(canView(adminWithoutExports, "activity")).toBe(false);
  });

  it("member / guest / unauthenticated sessions see nothing", () => {
    for (const denied of [member, guest, null]) {
      for (const section of navSections) {
        expect(canView(denied, section), section).toBe(false);
      }
    }
  });

  it("local no-login deployments still gate on the server-issued capabilities", () => {
    // 本機免登入：authenticated 但沒有部署角色 → 仍是「需要管理員權限」。
    const localNoLogin = { authenticated: true, adminRole: "", adminCapabilities: [], email: null };
    expect(canView(localNoLogin, "overview")).toBe(false);
  });

  it("canManageUser keeps staff rows read-only for operators (M02)", () => {
    const staff = { adminRole: "operator", isAdmin: false };
    const normal = { adminRole: "", isAdmin: false };
    expect(canManageUser(operator, normal)).toBe(true);
    expect(canManageUser(operator, staff)).toBe(false);
    expect(canManageUser(admin, staff)).toBe(true);
    expect(canManageUser(viewer, normal)).toBe(false);
  });
});

describe("section queries (M06/M07)", () => {
  it("list queries carry filters + limit/offset and usage adds group=video", () => {
    const query = buildSectionQuery("usage", { owner: "a@b.c", q: "" }, { limit: 25, offset: 50 });
    expect(query).toBe("owner=a%40b.c&group=video&limit=25&offset=50");
  });

  it("export queries keep filters but never pagination (one row per request)", () => {
    const url = exportCsvUrl("activity", { type: "watch", from: "2026-01-01" });
    expect(url).toBe("/api/admin/export/activity?type=watch&from=2026-01-01");
    expect(buildSectionQuery("activity", { type: "watch" }, null)).toBe("type=watch");
  });

  it("budgets has no page state (legacy sends no query)", () => {
    expect(isPagedSection("budgets")).toBe(false);
    expect(isPagedSection("users")).toBe(true);
    expect(buildSectionQuery("budgets", {}, null)).toBe("");
  });

  it("date ranges keep UTC semantics with the legacy validation copy", () => {
    expect(validateFilterRange("usage", { from: "2026-02-01", to: "2026-01-01" }))
      .toBe("起始日期不能晚於結束日期。日期範圍以 UTC 計算，包含起訖兩日。");
    expect(validateFilterRange("quality", { start: "2026-02-01", end: "2026-02-01" }))
      .toBe("品質分析起日須早於不含當日的結束日期，最多 93 天。");
    expect(validateFilterRange("quality", { start: "2026-01-01", end: "2026-02-01" })).toBeNull();
  });

  it("hash resolution keeps existing destinations and falls back to the first permitted view", () => {
    expect(resolveSectionId("#keys", admin)).toBe("keys");
    expect(resolveSectionId("#google-drive", admin)).toBe("google-drive");
    expect(resolveSectionId("#overview", admin)).toBe("overview");
    expect(resolveSectionId("#keys", operator)).toBe("users");
    expect(resolveSectionId("#nope", admin)).toBe("users");
    expect(resolveSectionId("", session("viewer", ["errors.read"]))).toBe("errors");
    expect(resolveSectionId("#users", guest)).toBeNull();
  });

  it("each section belongs to exactly one topic under the three main tabs", () => {
    expect(NAV_GROUPS.map((group) => group.label)).toEqual(["使用者", "AI 設定", "錯誤與備份"]);
    expect([...navSections].sort()).toEqual(Object.keys(SECTIONS).sort());
  });
});
