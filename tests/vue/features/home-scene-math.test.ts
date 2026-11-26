import { describe, expect, it } from "vitest";
import {
  approach,
  chapterAt,
  clockAt,
  pointerOffset,
  progressOf,
  SETTLE_PX,
  SETTLE_UNIT,
} from "@/features/home/sceneMath";
import scene from "../../frontend/fixtures/home-scene.json";

// 首頁「一堂課暫停的那一格」的算法。fixture 與舊版殼（tests/frontend/home-harness.ts）
// 共用，兩個殼的時間與章節才不會各說各話。

describe("features/home/sceneMath 時間與章節", () => {
  it("shows the fixture's clock and chapter at every progress", () => {
    for (const frame of scene.frames) {
      expect(clockAt(frame.progress), `clock at ${frame.progress}`).toBe(frame.clock);
      expect(chapterAt(frame.progress), `chapter at ${frame.progress}`).toBe(frame.chapter);
    }
  });

  it("keeps the clock and the chapter inside the lesson for out-of-range progress", () => {
    expect(clockAt(-0.5)).toBe("00:00");
    expect(chapterAt(-0.5)).toBe(0);
    expect(clockAt(1.5)).toBe("18:40");
    expect(chapterAt(1.5)).toBe(3);
  });
});

describe("features/home/sceneMath 游標位置", () => {
  it("maps a position across a span to -1…1 around its centre", () => {
    // 801 像素寬的範圍：第一個像素在 100，最後一個在 900。
    expect(pointerOffset(100, 100, 801)).toBe(-1);
    expect(pointerOffset(500, 100, 801)).toBe(0);
    expect(pointerOffset(900, 100, 801)).toBe(1);
    expect(pointerOffset(300, 100, 801)).toBe(-0.5);
  });

  // US2：「時間由 00:00 走向 18:40」——最左與最右的那一個像素就是這堂課的頭與尾。
  it("puts the start and the end of the lesson on the first and the last pixel", () => {
    const clockOnPixel = (x: number): string => clockAt(progressOf(pointerOffset(x, 0, 1440)));
    expect(clockOnPixel(0)).toBe("00:00");
    expect(clockOnPixel(1439)).toBe("18:40");
  });

  it("clamps positions outside the span and survives an empty span", () => {
    expect(pointerOffset(-40, 0, 800)).toBe(-1);
    expect(pointerOffset(4000, 0, 800)).toBe(1);
    expect(pointerOffset(10, 0, 0)).toBe(0);
    expect(pointerOffset(10, 0, 1)).toBe(0);
  });

  it("turns the horizontal offset into lesson progress", () => {
    expect(progressOf(-1)).toBe(0);
    expect(progressOf(0)).toBe(0.5);
    expect(progressOf(1)).toBe(1);
    expect(progressOf(3)).toBe(1);
    expect(progressOf(-3)).toBe(0);
  });
});

describe("features/home/sceneMath 緩動", () => {
  it("moves toward the target without overshooting and lands on it exactly", () => {
    let value = -1;
    let frames = 0;
    let previous = value;
    while (value !== 1) {
      value = approach(value, 1, 1000 / 60, SETTLE_UNIT);
      expect(value).toBeGreaterThan(previous);
      expect(value).toBeLessThanOrEqual(1);
      previous = value;
      frames += 1;
      if (frames > 600) throw new Error("the value never settled");
    }
    expect(value).toBe(1);
  });

  // SC-005：游標停止後 1 秒內完全靜止——最遠的一次移動也一樣，不論螢幕更新率。
  it.each([
    ["60 Hz", 1000 / 60],
    ["120 Hz", 1000 / 120],
    ["30 Hz", 1000 / 30],
  ])("settles the longest moves within a second at %s", (_label, frameMs) => {
    const settleTime = (from: number, to: number, settle: number): number => {
      let value = from;
      let elapsed = 0;
      while (value !== to) {
        value = approach(value, to, frameMs, settle);
        elapsed += frameMs;
        if (elapsed > 5000) throw new Error("the value never settled");
      }
      return elapsed;
    };
    expect(settleTime(-1, 1, SETTLE_UNIT)).toBeLessThanOrEqual(1000);
    // 5120 像素寬的螢幕上，柔光橫越整個畫面。
    expect(settleTime(0, 5120, SETTLE_PX)).toBeLessThanOrEqual(1000);
  });

  it("stays put when it is already within the settle distance", () => {
    expect(approach(0.4995, 0.5, 16, SETTLE_UNIT)).toBe(0.5);
    expect(approach(0.5, 0.5, 16, SETTLE_UNIT)).toBe(0.5);
  });

  it("does not move on a zero-length frame", () => {
    expect(approach(0, 1, 0, SETTLE_UNIT)).toBe(0);
  });
});
