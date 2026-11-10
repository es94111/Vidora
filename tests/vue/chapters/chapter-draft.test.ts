/**
 * Chapter draft logic — C13 (邊界連續性、人工短節不被改寫) pure coverage.
 * Ports the classic engine's `time`/`parseTime`/`valid`/`split`/`merge`
 * (chapters.ts:56-195) — see features/chapters/chapterDraft.ts.
 */
import { describe, expect, it } from "vitest";
import {
  CHAPTER_EDITOR_HELP,
  chapterRowTime,
  chapterRowTitle,
  chapterTime,
  cloneChapterDraft,
  mergeChapterDraft,
  parseChapterTime,
  parsePoints,
  splitBoundaryFor,
  splitChapterDraft,
  validateChapterDraft,
  MERGE_DRAFT_NOTICE,
  SPLIT_DRAFT_NOTICE,
  TIME_FORMAT_ERROR,
  type ChapterDraftEntry,
} from "@/features/chapters/chapterDraft";

const twoChapters: ChapterDraftEntry[] = [
  { id: "ch-1", title: "開場", points: ["重點一"], startMs: 0, endMs: 30_000 },
  { id: "ch-2", title: "結語", points: [], startMs: 30_000, endMs: 60_000 },
];

describe("chapterDraft — 時間格式（chapters.ts:57-70）", () => {
  it("formats and parses HH:MM:SS(.mmm) with millisecond precision", () => {
    expect(chapterTime(3_723_456)).toBe("01:02:03");
    expect(chapterTime(3_723_456, true)).toBe("01:02:03.456");
    expect(chapterTime(0, true)).toBe("00:00:00.000");
    expect(parseChapterTime("01:02:03.456")).toBe(3_723_456);
    expect(parseChapterTime("00:00:00.1")).toBe(100); // 1 → .100 (padEnd)
    expect(parseChapterTime("00:61:00")).toBeNaN(); // minutes cap
    expect(parseChapterTime("00:00:61")).toBeNaN(); // seconds cap
    expect(parseChapterTime("bogus")).toBeNaN();
  });

  it("row copy keeps the legacy title/time shape", () => {
    expect(chapterRowTitle(2, "結語")).toBe("3. 結語");
    expect(chapterRowTime(0, 30_000)).toBe("00:00:00 – 00:00:30 · 00:00:30");
    expect(CHAPTER_EDITOR_HELP).toBe("調整時間會同步更新相鄰小節。合併、拆分後，請確認名稱與重點再儲存。");
  });
});

describe("chapterDraft — 邊界連續性驗證（C13, chapters.ts:151-170）", () => {
  it("accepts a continuous chain and a legal hand-edited short chapter", () => {
    // A 1 ms manual chapter is legal — validation never rewrites it (C13).
    const withShort: ChapterDraftEntry[] = [
      { id: null, title: "一", points: [], startMs: 0, endMs: 1 },
      { id: null, title: "二", points: [], startMs: 1, endMs: 60_000 },
    ];
    expect(validateChapterDraft(withShort, 60_000)).toBeNull();
    expect(validateChapterDraft(twoChapters, 60_000)).toBeNull();
  });

  it("rejects gaps, overlaps and a wrong end with the legacy messages", () => {
    expect(validateChapterDraft([], 60_000)).toBe("小節數需為 1–200 節。");
    expect(validateChapterDraft([{ id: null, title: "", points: [], startMs: 0, endMs: 1 }], 1))
      .toBe("小節 1 的名稱需為 1–160 字。");
    expect(validateChapterDraft([{ id: null, title: "a", points: ["1", "2", "3", "4", "5", "6"], startMs: 0, endMs: 1 }], 1))
      .toBe("小節 1 最多 5 個重點，每點 500 字。");
    // Gap between chapters.
    expect(validateChapterDraft([
      { id: null, title: "一", points: [], startMs: 0, endMs: 10 },
      { id: null, title: "二", points: [], startMs: 11, endMs: 60_000 },
    ], 60_000)).toBe("小節時間必須連續、不重疊，且結束晚於開始。");
    // Overlap.
    expect(validateChapterDraft([
      { id: null, title: "一", points: [], startMs: 0, endMs: 30_001 },
      { id: null, title: "二", points: [], startMs: 30_000, endMs: 60_000 },
    ], 60_000)).toBe("小節時間必須連續、不重疊，且結束晚於開始。");
    // Last chapter must reach the video end.
    expect(validateChapterDraft(twoChapters, 90_000)).toBe("最後一節需涵蓋至影片結束。");
  });
});

describe("chapterDraft — 拆分／合併預覽（C13）", () => {
  it("split keeps continuity and the legacy （上）／（下） titles", () => {
    const split = splitChapterDraft(twoChapters, 0, 10_000);
    expect(Array.isArray(split)).toBe(true);
    const rows = split as ChapterDraftEntry[];
    expect(rows).toHaveLength(3);
    expect(rows[0]).toMatchObject({ title: "開場（上）", startMs: 0, endMs: 10_000 });
    expect(rows[1].title).toBe("開場（下）");
    expect(rows[1].startMs).toBe(10_000);
    expect(rows[1].endMs).toBe(30_000);
    expect(rows[1].id).toBeTruthy(); // a fresh id, never a duplicate (G11)
    expect(rows[1].id).not.toBe(rows[0].id);
    // The chain is still continuous (the draft validates as-is).
    expect(validateChapterDraft(rows, 60_000)).toBeNull();
  });

  it("split boundary prefers the playhead inside the chapter, else the midpoint", () => {
    const item = twoChapters[0];
    expect(splitBoundaryFor(item, 12_000)).toBe(12_000); // playhead inside
    expect(splitBoundaryFor(item, 50_000)).toBe(15_000); // outside → midpoint
  });

  it("split outside the chapter is rejected (TIME_FORMAT_ERROR)", () => {
    expect(splitChapterDraft(twoChapters, 0, 0)).toEqual({ error: TIME_FORMAT_ERROR });
    expect(splitChapterDraft(twoChapters, 0, 30_000)).toEqual({ error: TIME_FORMAT_ERROR });
  });

  it("merge joins titles with ／, dedupes points and keeps continuity", () => {
    const source: ChapterDraftEntry[] = [
      { id: "a", title: "一", points: ["p1", "p2"], startMs: 0, endMs: 10 },
      { id: "b", title: "二", points: ["p2", "p3"], startMs: 10, endMs: 20 },
      { id: "c", title: "三", points: [], startMs: 20, endMs: 60_000 },
    ];
    const merged = mergeChapterDraft(source, 0) as ChapterDraftEntry[];
    expect(merged).toHaveLength(2);
    expect(merged[0]).toMatchObject({ title: "一／二", endMs: 20, points: ["p1", "p2", "p3"] });
    expect(validateChapterDraft(merged, 60_000)).toBeNull();
    expect(mergeChapterDraft(source, 2)).toEqual({ error: TIME_FORMAT_ERROR });
  });

  it("notices keep the legacy draft-preview copy", () => {
    expect(SPLIT_DRAFT_NOTICE).toBe("已建立拆分預覽，請分配兩節的重點並儲存。");
    expect(MERGE_DRAFT_NOTICE).toBe("已建立合併預覽，請確認名稱、保留最多 5 個重點後儲存。");
  });

  it("parsePoints keeps one line per point and clone never aliases the source", () => {
    expect(parsePoints(" 一 \n\n二\r\n ")).toEqual(["一", "二"]);
    const copy = cloneChapterDraft(twoChapters);
    copy[0].title = "改";
    expect(twoChapters[0].title).toBe("開場");
  });
});
