import { describe, expect, it } from "vitest";
import {
  formatRelativeDate,
  formatTimestamp,
  fromInputValue,
  normalizeTimezone,
  parseTimestamp,
  shiftDailyTime,
  timezoneLabel,
  timezoneOffsetMinutes,
  toInputValue,
} from "@/core/time";

// Parity with frontend/src/timezone.ts (parse/format/localInput/fromLocal/daily)
// and frontend/src/app.ts formatRelativeDate (~968). 計畫 U02/X18: display and
// input each convert exactly once; the API/statistics contract stays UTC/ms.

describe("core/time parsing", () => {
  it("treats naive date-times as UTC exactly once (X18)", () => {
    const naive = parseTimestamp("2026-01-02 03:04:05");
    const zoned = parseTimestamp("2026-01-02T03:04:05Z");
    expect(naive?.toISOString()).toBe("2026-01-02T03:04:05.000Z");
    expect(naive?.getTime()).toBe(zoned?.getTime());
  });

  it("keeps explicit offsets as given", () => {
    expect(parseTimestamp("2026-01-02T11:04:05+08:00")?.toISOString())
      .toBe("2026-01-02T03:04:05.000Z");
  });

  it("falls back to null for bad values (U06-style safe fallback)", () => {
    expect(parseTimestamp("not-a-date")).toBeNull();
    expect(parseTimestamp("")).toBeNull();
    expect(parseTimestamp(null)).toBeNull();
    expect(parseTimestamp(new Date(Number.NaN))).toBeNull();
  });
});

describe("core/time display", () => {
  it("renders the same instant in Taipei and UTC (U02)", () => {
    const instant = "2026-01-02T03:04:05.000Z";
    expect(formatTimestamp(instant, { zone: "Asia/Taipei" })).toContain("11:04:05");
    expect(formatTimestamp(instant, { zone: "UTC" })).toContain("03:04:05");
    expect(formatTimestamp(instant, { zone: "Asia/Taipei", withZone: true })).toContain("UTC+8");
    expect(formatTimestamp(instant, { zone: "UTC", withZone: true })).toContain("UTC");
  });

  it("crosses dates correctly around midnight (U02 跨日期)", () => {
    expect(toInputValue("2026-01-02T16:30:00.000Z", "Asia/Taipei")).toBe("2026-01-03T00:30:00");
    expect(toInputValue("2026-01-02T16:30:00.000Z", "UTC")).toBe("2026-01-02T16:30:00");
  });

  it("uses the legacy empty placeholder for bad values", () => {
    expect(formatTimestamp("garbage")).toBe("—");
    expect(formatTimestamp(null, { empty: "時間未知" })).toBe("時間未知");
  });

  it("dateOnly omits the time part", () => {
    expect(formatTimestamp("2026-01-02T03:04:05.000Z", { dateOnly: true })).not.toContain(":");
  });

  it("stays continuous across a US DST jump (zones have fixed offsets, U02 紐約 DST)", () => {
    // 2026-03-08 is the US spring-forward date; Asia/Taipei/UTC have no DST,
    // so the displayed clock must advance exactly with the instant.
    const before = formatTimestamp("2026-03-08T06:59:00.000Z", { zone: "Asia/Taipei" });
    const after = formatTimestamp("2026-03-08T07:01:00.000Z", { zone: "Asia/Taipei" });
    expect(before).toContain("14:59:00");
    expect(after).toContain("15:01:00");
  });
});

describe("core/time input round-trip (X18 各轉一次)", () => {
  it("converts display → UTC exactly once and back", () => {
    const iso = "2026-01-02T03:04:05.000Z";
    const shown = toInputValue(iso, "Asia/Taipei");
    expect(shown).toBe("2026-01-02T11:04:05"); // one +8h shift, not two
    expect(fromInputValue(shown, "Asia/Taipei")).toBe(iso);
  });

  it("rejects malformed and impossible inputs with the legacy messages", () => {
    expect(() => fromInputValue("nope", "Asia/Taipei")).toThrow("日期時間格式不正確。");
    expect(() => fromInputValue("2026-02-31T10:00", "Asia/Taipei")).toThrow("日期時間無效。");
    expect(fromInputValue("", "Asia/Taipei")).toBeNull();
  });

  it("shifts daily HH:MM schedules between zone and UTC with wrap-around", () => {
    expect(shiftDailyTime("23:30", true, "Asia/Taipei")).toBe("15:30");
    expect(shiftDailyTime("01:00", true, "Asia/Taipei")).toBe("17:00");
    expect(shiftDailyTime("15:30", false, "Asia/Taipei")).toBe("23:30");
    expect(shiftDailyTime("12:00", true, "UTC")).toBe("12:00");
    expect(shiftDailyTime("25:00", true, "Asia/Taipei")).toBe("");
  });
});

describe("core/time misc", () => {
  it("normalizes zones and labels like the legacy controller", () => {
    expect(normalizeTimezone("UTC")).toBe("UTC");
    expect(normalizeTimezone("Asia/Taipei")).toBe("Asia/Taipei");
    expect(normalizeTimezone("Europe/Paris")).toBeNull();
    expect(timezoneLabel("UTC")).toBe("UTC");
    expect(timezoneLabel("Asia/Taipei")).toBe("台灣時間");
    expect(timezoneOffsetMinutes("UTC")).toBe(0);
    expect(timezoneOffsetMinutes("Asia/Taipei")).toBe(480);
  });

  it("formats relative dates with the legacy boundaries", () => {
    const now = Date.parse("2026-01-10T00:00:00Z");
    expect(formatRelativeDate("2026-01-09T23:59:45Z", now)).toBe("剛剛"); // < 30s rounds to 0 分鐘
    expect(formatRelativeDate("2026-01-09T23:55:00Z", now)).toBe("5 分鐘前");
    expect(formatRelativeDate("2026-01-09T21:00:00Z", now)).toBe("3 小時前");
    expect(formatRelativeDate("2026-01-07T00:00:00Z", now)).toBe("3 天前");
    expect(formatRelativeDate("2025-11-20T00:00:00Z", now)).not.toBe("");
    expect(formatRelativeDate("garbage", now)).toBe("");
  });
});
