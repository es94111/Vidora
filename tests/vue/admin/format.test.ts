import { describe, expect, it } from "vitest";
import {
  activitySeconds,
  bytes,
  detailText,
  duration,
  limitsAnchorSafe,
  limitsMatchPattern,
  limitsPatternScore,
  limitsTierLabel,
  limitsValueLabel,
  number,
  opsRate,
  opsUsd,
  quotaPercent,
  resolveLimitsEntry,
  serviceCallLimits,
  signalText,
  statusBadgeLabel,
  watchReporting,
} from "@/features/admin/format";
import type { AdminLimitsDocument, AdminServiceRow } from "@/features/admin/types";

// X28／M05（unknown token／成本不變 0、不偽造精確費用）＋ M03 限額目錄預覽
// （原廠未公布 ≠ 0）＋ admin.ts 格式化 helpers 的行為等價。

describe("unknown-value display (X28/M05)", () => {
  it("number renders 「—」 for null/undefined/blank and never 0", () => {
    expect(number(null)).toBe("—");
    expect(number(undefined)).toBe("—");
    expect(number("")).toBe("—");
    expect(number(0)).toBe("0");
    expect(number(1234)).toBe("1,234");
  });

  it("opsUsd keeps the server decimal string and shows 「—」 for unknown", () => {
    expect(opsUsd(null)).toBe("—");
    expect(opsUsd("")).toBe("—");
    expect(opsUsd("0")).toBe("US$ 0");
    expect(opsUsd("12.345678")).toBe("US$ 12.345678"); // no float round-trip
  });

  it("opsRate guards non-numbers", () => {
    expect(opsRate(null)).toBe("—");
    expect(opsRate(0.9375)).toBe("93.8%");
  });

  it("duration/bytes keep unknown as 「—」", () => {
    expect(duration(null)).toBe("—");
    expect(duration(1500)).toBe("1.50 秒");
    expect(bytes(null)).toBe("—");
    expect(bytes(2048)).toBe("2.0 KB");
  });

  it("activitySeconds refuses to invent a time", () => {
    expect(activitySeconds(null)).toBe("—");
    expect(activitySeconds(125)).toBe("2:05");
  });

  it("limitsValueLabel reads all-null figures as 未公布數值 (never 0)", () => {
    expect(limitsValueLabel({ rpm: null, tpm: null, rpd: null })).toBe("未公布數值");
    expect(limitsValueLabel({ rpm: 10, tpm: null, rpd: null })).toBe("RPM 10");
  });

  it("quotaPercent keeps 不限 (null limit) as unknown and 0-limit as full", () => {
    expect(quotaPercent(5, null)).toBeNull();
    expect(quotaPercent(null, 10)).toBeNull();
    expect(quotaPercent(5, 0)).toBe(100);
    expect(quotaPercent(5, 10)).toBe(50);
  });
});

describe("activity display (M07)", () => {
  it("signalText strips structured-header quotes before the empty check", () => {
    expect(signalText('"arm"')).toBe("arm");
    expect(signalText('""')).toBe("");
    expect(signalText(undefined)).toBe("");
  });

  it("watchReporting flags a stale playing row without re-counting watch time", () => {
    const updatedAt = new Date(1_700_000_000_000).toISOString();
    expect(watchReporting({ status: "playing", updatedAt }, 1_700_000_000_000 + 61_000))
      .toContain("回報中斷");
    expect(watchReporting({ status: "playing", updatedAt }, 1_700_000_000_000 + 10_000))
      .toBe("以最後收到的事件為準");
  });

  it("detailText renders JSON and keeps blanks readable", () => {
    expect(detailText(undefined)).toBe("—");
    expect(detailText("")).toBe("—");
    expect(detailText({ a: 1 })).toContain('"a": 1');
  });
});

describe("model rate-limit catalog matching (mirrors internal/limits)", () => {
  it("matches patterns case-insensitively with * wildcards anchored whole", () => {
    expect(limitsMatchPattern("gpt-4o*", "GPT-4o-mini")).toBe(true);
    expect(limitsMatchPattern("*-mini", "gpt-4o-mini")).toBe(true);
    expect(limitsMatchPattern("gpt-4o", "gpt-4o-mini")).toBe(false);
    expect(limitsMatchPattern("", "x")).toBe(false);
  });

  it("scores specificity by non-wildcard characters", () => {
    expect(limitsPatternScore("gpt-4o*")).toBe(6);
  });

  it("resolveLimitsEntry prefers the exact id, then the most specific pattern, kind-narrowed ties", () => {
    const document: AdminLimitsDocument = {
      schemaVersion: 1,
      providers: [{
        id: "openai",
        name: "OpenAI",
        tiers: [{ id: "tier1", name: "Tier 1" }],
        models: [
          { id: "gpt-4o*", match: ["gpt-4o*"], kind: "chat", limits: { tier1: { rpm: 1, tpm: null, rpd: null } } },
          { id: "gpt-4o-mini", limits: { tier1: { rpm: 500, tpm: null, rpd: null } } },
        ],
      }],
    };
    const exact = resolveLimitsEntry(document, "gpt-4o-mini", "chat", "openai:tier1");
    expect(exact?.entry.rpm).toBe(500);
    const pattern = resolveLimitsEntry(document, "gpt-4o-preview", "chat", "openai:tier1");
    expect(pattern?.model.id).toBe("gpt-4o*");
    // Unknown reference shapes and unknown providers resolve to nothing.
    expect(resolveLimitsEntry(document, "gpt-4o-mini", "chat", "bogus")).toBeNull();
    expect(resolveLimitsEntry(undefined, "gpt-4o-mini", "chat", "openai:tier1")).toBeNull();
  });

  it("limitsTierLabel renders 供應商 — 等級 when the catalog knows it", () => {
    const document: AdminLimitsDocument = {
      schemaVersion: 1,
      providers: [{ id: "openai", name: "OpenAI", tiers: [{ id: "tier1", name: "Tier 1" }], models: [] }],
    };
    expect(limitsTierLabel("openai:tier1", document)).toBe("OpenAI — Tier 1");
    expect(limitsTierLabel("openai:tier1", undefined)).toBe("openai:tier1");
  });

  it("serviceCallLimits shows effective pacing, RPD advisory wording and 原廠未公布 handling", () => {
    const service: AdminServiceRow = {
      id: "s1", name: "主要對話服務", kind: "chat", baseUrl: "https://api.example.com/v1",
      model: "gpt-4o", protocol: "auto", source: "database", effective: true, enabled: true,
      keyAvailable: true, isDefault: true, readOnly: false, keyId: "k1",
      retryCount: 3, retryWaitSeconds: 30, rpm: 10, tpm: 0, rpd: 5, todayRequests: 5,
      limitsTier: "openai:tier1", limitsSource: "custom",
    };
    const line = serviceCallLimits(service, undefined);
    expect(line).toContain("重試 3 次／30 秒");
    expect(line).toContain("RPM 10");
    expect(line).toContain("付費等級 openai:tier1（目錄無符合值，暫用自訂）");
    expect(line).toContain("（已達 RPD 額度，僅提醒）");
    const catalogBound = serviceCallLimits({ ...service, limitsSource: "catalog" }, undefined);
    expect(catalogBound).toContain("付費等級 openai:tier1 ·");
    const readonly = serviceCallLimits({ ...service, readOnly: true }, undefined);
    expect(readonly).toContain("內建重試 · 不限速");
  });

  it("limitsAnchorSafe degrades non-http(s) catalog URLs to plain text", () => {
    expect(limitsAnchorSafe("https://example.com/docs")).toBe("https://example.com/docs");
    expect(limitsAnchorSafe("javascript:alert(1)")).toBeNull();
  });
});

describe("badge label maps", () => {
  it("statusBadgeLabel keeps legacy tones and falls back safely", () => {
    expect(statusBadgeLabel("running")).toEqual(["進行中", "teal"]);
    expect(statusBadgeLabel("")).toEqual(["未知", "muted"]);
  });
});
