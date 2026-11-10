import { describe, expect, it } from "vitest";
import {
  fileExtensionLabel,
  formatDuration,
  formatElapsed,
  formatFileSize,
  formatTime,
} from "@/core/format";

// Parity cases are taken from the legacy formatters in frontend/src/app.ts
// (formatTime ~931, formatElapsed ~939, formatDuration ~947, formatFileSize
// ~955, extension label ~1752).

describe("core/format", () => {
  it("formats playback positions as HH:MM:SS (legacy formatTime)", () => {
    expect(formatTime(0)).toBe("00:00:00");
    expect(formatTime(3_723_000)).toBe("01:02:03");
    expect(formatTime(3_599_000)).toBe("00:59:59");
  });

  it("falls back to zero for missing or invalid positions", () => {
    expect(formatTime(null)).toBe("00:00:00");
    expect(formatTime(undefined)).toBe("00:00:00");
    expect(formatTime(Number.NaN)).toBe("00:00:00");
    expect(formatTime(-5_000)).toBe("00:00:00");
  });

  it("formats elapsed time as MM:SS with minutes past 59 (legacy formatElapsed)", () => {
    expect(formatElapsed(0)).toBe("00:00");
    expect(formatElapsed(3_599_000)).toBe("59:59");
    expect(formatElapsed(3_600_000)).toBe("60:00");
    expect(formatElapsed(7_265_000)).toBe("121:05");
  });

  it("keeps the legacy duration placeholder and rounding (formatDuration)", () => {
    expect(formatDuration(null)).toBe("時間長將在影片載入後更新");
    expect(formatDuration(0)).toBe("時間長將在影片載入後更新");
    expect(formatDuration(125_000)).toBe("2 分 05 秒");
    expect(formatDuration(59_000)).toBe("0 分 59 秒");
  });

  it("formats file sizes with the legacy binary units", () => {
    expect(formatFileSize(0)).toBe("大小未提供");
    expect(formatFileSize(null)).toBe("大小未提供");
    expect(formatFileSize(-1)).toBe("大小未提供");
    expect(formatFileSize(512)).toBe("1 KB");
    expect(formatFileSize(1024)).toBe("1 KB");
    expect(formatFileSize(2 * 1024 ** 2)).toBe("2.0 MB");
    expect(formatFileSize(3 * 1024 ** 3)).toBe("3.00 GB");
    expect(formatFileSize(Number.NaN)).toBe("大小未提供");
  });

  it("derives uppercase extension labels like the library rows", () => {
    expect(fileExtensionLabel("movie.mp4")).toBe("MP4");
    expect(fileExtensionLabel("a.b.c")).toBe("C");
    expect(fileExtensionLabel("noext")).toBe("");
    expect(fileExtensionLabel(null)).toBe("");
    expect(fileExtensionLabel(undefined)).toBe("");
  });
});
