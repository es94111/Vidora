/**
 * Captions store — C08/C10/C11/E01/X10/X25 + the `vidora:auto-split:<videoId>`
 * preference (5.6).
 *
 * X10/L07 scope isolation: every write-back re-checks video + generation, so
 * an A→B→A switch can never land a late A response on B — or on the *new* A.
 * X25/C15: cue arrays are `shallowRef` + immutable replacement — no deep
 * proxies over the rows and the tick-facing provider stays allocation-light.
 */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { watch } from "vue";
import { flushPromises } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import "../../../frontend/src/captions";
import { setCaptionsApiLoader } from "@/features/captions/captionsApi";
import {
  autoSplitPreference,
  markAutoSplitPreference,
  hasLongSubtitleCue,
  subtitleSplitBudget,
  subtitleVisibleWidth,
  AUTO_SPLIT_MARKER_PREFIX,
  DEFAULT_SPLIT_BUDGET,
} from "@/features/captions/subtitleEditor";
import { useCaptionsStore } from "@/stores/captions";
import { decodeSubtitleBatchResult, decodeVideoDetail, type VideoDetailInfo } from "@/api/types";
import fixtures from "./fixtures/subtitle-fixtures.json";
import { fakeClient, httpFailure } from "./helpers";

function detailFor(id: string, overrides: Record<string, unknown> = {}): VideoDetailInfo {
  const decoded = decodeVideoDetail({
    id,
    title: `影片 ${id}`,
    translated_title: null,
    filename: "clip.mkv",
    folder_id: null,
    has_media: true,
    duration_ms: 60_000,
    media_size_bytes: 1,
    media_key: `key-${id}`,
    last_played_ms: 0,
    favorite: false,
    source_url: null,
    tags: [],
    current_subtitle_revision: 7,
    segment_count: 7,
    folder_archived: false,
    playback: null,
    segments: fixtures.segments,
    translation_cues: fixtures.translationCues,
    settings: fixtures.settings,
    language: { mode: "auto", ids: [] },
    ...overrides,
  });
  if (!decoded) throw new Error("fixture decode failed");
  return decoded;
}

let pinia: Pinia;

beforeEach(() => {
  setCaptionsApiLoader(async () => undefined);
  pinia = createPinia();
  window.localStorage.clear();
});

afterEach(() => {
  setCaptionsApiLoader(null);
});

describe("scope 隔離 A→B→A（C08, X10, L07）", () => {
  it("late A responses never repaint B or the re-opened A", async () => {
    const pending = new Map<string, (value: unknown) => void>();
    const { client } = fakeClient();
    const scoped = {
      ...client,
      getSubtitleLayouts: (videoId: string) =>
        new Promise((resolve) => {
          pending.set(videoId, resolve as (value: unknown) => void);
        }),
    };
    const store = useCaptionsStore(pinia);
    store.setClient(scoped as typeof client);

    store.attach(detailFor("A"));
    expect(store.videoId).toBe("A");
    const staleALoader = pending.get("A");
    // Switch to B before A's layout load lands.
    store.attach(detailFor("B", { segments: [], translation_cues: [], current_subtitle_revision: 1 }));
    expect(store.videoId).toBe("B");
    expect(store.segments.length).toBe(0);
    // Back to A (a NEW generation).
    store.attach(detailFor("A", { current_subtitle_revision: 9 }));
    expect(store.baseRevision).toBe(9);
    const freshALoader = pending.get("A");
    expect(freshALoader).not.toBe(staleALoader);

    // The stale A-1 load resolves LAST with old data — it must be dropped.
    freshALoader?.({
      collection: { currentRevision: 9, contentHash: "fresh", active: null, layouts: [], warnings: [], reasons: [], preview: null },
      active: { currentRevision: 9, contentHash: "fresh", active: null, layouts: [], warnings: [], reasons: [], preview: null },
    });
    staleALoader?.({
      collection: { currentRevision: 7, contentHash: "stale", active: null, layouts: [], warnings: [], reasons: [], preview: null },
      active: { currentRevision: 7, contentHash: "stale", active: null, layouts: [], warnings: [], reasons: [], preview: null },
    });
    await flushPromises();
    expect(store.layoutContentHash).toBe("fresh");
    expect(store.layoutBaseRevision).toBe(9);
    expect(store.videoId).toBe("A");
  });

  it("a late reloadSubtitles for A cannot overwrite B's segments (C08)", async () => {
    const pending: Array<(value: unknown) => void> = [];
    const { client } = fakeClient();
    const scoped = {
      ...client,
      getVideo: () => new Promise((resolve) => pending.push(resolve as (value: unknown) => void)),
    };
    const store = useCaptionsStore(pinia);
    store.setClient(scoped as typeof client);
    store.attach(detailFor("A"));
    void store.reloadSubtitles(); // in flight for A
    store.attach(detailFor("B", { segments: [], translation_cues: [], current_subtitle_revision: 1 }));
    const bSegments = store.segments;
    pending[0]?.({ id: "A", segments: fixtures.segments, translation_cues: [], settings: fixtures.settings, current_subtitle_revision: 42 });
    await flushPromises();
    expect(store.videoId).toBe("B");
    expect(store.segments).toBe(bSegments);
    expect(store.baseRevision).toBe(1); // B's base stays
  });
});

describe("字幕匯入／匯出（C10, C11）", () => {
  it("import passes text/format verbatim and an error leaves subtitles intact (C10)", async () => {
    const { client, requests } = fakeClient();
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    store.attach(detailFor("A"));
    await flushPromises();
    await flushPromises();
    const before = store.segments;
    const count = await store.importTranscript("1\n00:00:00,000 --> 00:00:01,000\nhi", "clip.srt");
    expect(count).toBe(3);
    expect(requests.some((entry) => entry.path === "/api/videos/A/transcript" && entry.method === "POST")).toBe(true);
    // The per-video auto-split marker resets on import (app.ts:2851).
    expect(window.localStorage.getItem(`${AUTO_SPLIT_MARKER_PREFIX}A`)).toBeNull();
    // A failing import throws but never drops the current subtitles.
    const failing = { ...client, importTranscript: () => Promise.reject(httpFailure(422, "不支援的字幕格式")) };
    store.setClient(failing as typeof client);
    await expect(store.importTranscript("x", "clip.bin")).rejects.toBeTruthy();
    expect(store.segments).toBe(before);
  });

  it("the export language default follows the layout, not the playback preference (C11)", async () => {
    const { client } = fakeClient();
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    store.attach(detailFor("A"));
    // No layout → bilingual default (app.ts:1105-1107).
    expect(store.exportLanguageDefault()).toBe("bilingual");
    // A translated layout sets the output default…
    store.activeLayout = { language_mode: "translated", layout_revision: 2, base_subtitle_revision: 7, content_hash: "h" };
    expect(store.exportLanguageDefault()).toBe("translated");
    // …and the playback preference never changes it (C11).
    store.selectCaptionMode("none");
    expect(store.exportLanguageDefault()).toBe("translated");
    store.selectCaptionMode("bilingual");
    expect(store.exportLanguageDefault()).toBe("translated");
    expect(store.selection()).toBe("bilingual");
  });

  it("inline segment save writes the server revision back as the new base (E01)", async () => {
    const { client, requests } = fakeClient();
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    store.attach(detailFor("A"));
    const result = await store.saveSegment("seg-bilingual", { sourceText: "Welcome to Vidora!", translatedText: "歡迎！" });
    expect(result.translationCleared).toBe(false);
    expect(store.baseRevision).toBe(8); // the fake server answered r8
    const request = requests.find((entry) => entry.path === "/api/videos/A/transcript/seg-bilingual");
    expect(request?.method).toBe("PUT");
    expect(request?.body).toEqual({ sourceText: "Welcome to Vidora!", translatedText: "歡迎！" });
  });
});

describe("自動分割偏好 `vidora:auto-split:<videoId>`（5.6）", () => {
  it("is per-video and survives A→B switches without cross-writes", () => {
    const store = window.localStorage;
    markAutoSplitPreference(store, "A", true);
    expect(autoSplitPreference(store, "A")).toBe(true);
    expect(autoSplitPreference(store, "B")).toBe(false);
    markAutoSplitPreference(store, "B", true);
    expect(autoSplitPreference(store, "A")).toBe(true);
    markAutoSplitPreference(store, "A", false);
    expect(autoSplitPreference(store, "A")).toBe(false);
    expect(autoSplitPreference(store, "B")).toBe(true);
  });

  it("auto-split runs once per video and marks the preference", async () => {
    const { client, requests } = fakeClient();
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    store.attach(detailFor("A"));
    await flushPromises();
    await flushPromises();
    // The fixture has a long/broken cue → preview ran and (no pieces) marked done.
    expect(requests.some((entry) => entry.path.endsWith("/subtitles/preview"))).toBe(true);
    expect(autoSplitPreference(window.localStorage, "A")).toBe(true);
    // A second attach of the same video must not preview again.
    const before = requests.filter((entry) => entry.path.endsWith("/subtitles/preview")).length;
    store.attach(detailFor("A"));
    await flushPromises();
    await flushPromises();
    expect(requests.filter((entry) => entry.path.endsWith("/subtitles/preview")).length).toBe(before);
  });

  it.each([false, true])("分頁保留整句跳轉，只有修復時間才停用自動切句（repaired=%s）", async (repaired) => {
    const { client, requests } = fakeClient();
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    const cue = { id: 1, text: "這是原來的整句", start_ms: 100, end_ms: 6000 };
    store.attach(detailFor("pages", {
      translation_cues: [cue],
      caption_timeline: {
        repaired,
        segments: fixtures.segments,
        translation_cues: [{ ...cue, text: "這是", end_ms: 2000 }, { ...cue, id: -1, text: "原來的整句", start_ms: 2000 }],
        ...(repaired ? { seek_cues: [{ ...cue, start_ms: 250 }] } : {}),
      },
    }));
    await flushPromises();
    expect(requests.some((entry) => entry.path.endsWith("/subtitles/preview"))).toBe(!repaired);
    expect(store.playbackCue(store.translationCues[0])).toMatchObject({
      text: cue.text, startMs: repaired ? 250 : 100, endMs: 6000,
    });
    expect(store.captionData()?.translation_cues).toHaveLength(2);
  });

  it("套用切句後立即使用新分頁，編輯器保留完整譯文", () => {
    const store = useCaptionsStore(pinia);
    store.setClient(fakeClient().client);
    store.attach(detailFor("split", { segments: [] }));
    const cue = { id: 11, text: "保留整句", start_ms: 0, end_ms: 4000 };
    const result = decodeSubtitleBatchResult({
      applied: true, revision: 8, segments: fixtures.segments, translation_cues: [cue],
      caption_timeline: {
        repaired: false,
        segments: fixtures.segments,
        translation_cues: [{ ...cue, text: "保留", end_ms: 2000 }, { ...cue, id: -1, text: "整句", start_ms: 2000 }],
      },
    });
    if (!result) throw new Error("missing result");
    store.applyBatchResult(result);
    expect(store.playbackCue(store.translationCues[0]).endMs).toBe(4000);
    expect(store.captionData()?.translation_cues?.map((page) => page.text)).toEqual(["保留", "整句"]);
  });

  it("hasLongSubtitleCue keeps the legacy width/sentence heuristics", () => {
    expect(subtitleVisibleWidth("中文四字")).toBe(8);
    expect(subtitleVisibleWidth("abcd")).toBe(4);
    expect(hasLongSubtitleCue([])).toBe(false);
    expect(hasLongSubtitleCue([{ id: "x", startMs: 0, endMs: 7001, sourceText: "a", translatedText: "", speaker: null }])).toBe(true);
  });

  it("measures cues against the caption style's budget, like the server", () => {
    // One line of 42 English characters counts 35 units; 16 Chinese count 32.
    expect(DEFAULT_SPLIT_BUDGET).toEqual({ sourceWidth: 35, translationWidth: 32 });
    expect(subtitleSplitBudget({ max_line_chars: 20, max_lines: 2, secondary_max_line_chars: 60, secondary_max_lines: 2 }))
      .toEqual({ sourceWidth: 100, translationWidth: 80 });
    expect(subtitleSplitBudget({ max_line_chars: 40, max_lines: 3, secondary_max_line_chars: 120, secondary_max_lines: 3 }))
      .toEqual({ sourceWidth: 200, translationWidth: 200 });
    expect(subtitleSplitBudget({ max_line_chars: "18", max_lines: null })).toEqual({ sourceWidth: 35, translationWidth: 36 });
    const seventeen = [{ id: "x", startMs: 0, endMs: 3000, sourceText: "", translatedText: "一".repeat(17), speaker: null }];
    expect(hasLongSubtitleCue(seventeen)).toBe(true);
    expect(hasLongSubtitleCue(seventeen, subtitleSplitBudget({ max_line_chars: 20 }))).toBe(false);
  });

  it("records the budget a video was cut to and re-runs once for any other", () => {
    const store = window.localStorage;
    const wide = subtitleSplitBudget({ max_line_chars: 30, max_lines: 2 });
    markAutoSplitPreference(store, "A", true);
    expect(store.getItem(`${AUTO_SPLIT_MARKER_PREFIX}A`)).toBe("b:35:32");
    expect(autoSplitPreference(store, "A")).toBe(true);
    expect(autoSplitPreference(store, "A", wide)).toBe(false);
    markAutoSplitPreference(store, "A", true, wide);
    expect(autoSplitPreference(store, "A", wide)).toBe(true);
    // The budget-less marker written before line budgets existed re-runs.
    store.setItem(`${AUTO_SPLIT_MARKER_PREFIX}B`, "1");
    expect(autoSplitPreference(store, "B")).toBe(false);
  });

  it("re-cuts a video once more when it only carries the old marker", async () => {
    window.localStorage.setItem(`${AUTO_SPLIT_MARKER_PREFIX}A`, "1");
    const { client, requests } = fakeClient();
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    store.attach(detailFor("A"));
    await flushPromises();
    await flushPromises();
    expect(requests.some((entry) => entry.path.endsWith("/subtitles/preview"))).toBe(true);
    expect(window.localStorage.getItem(`${AUTO_SPLIT_MARKER_PREFIX}A`)).toBe("b:35:32");
  });
});

describe("效能：cue 大陣列 shallowRef／不可變替換（C15, X25）", () => {
  it("replaces 5000 cues immutably with one notification per replace and no deep proxying", async () => {
    const { client } = fakeClient();
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    store.attach(detailFor("A"));
    const rows = Array.from({ length: 5000 }, (_, index) => ({
      id: `seg-${index}`,
      startMs: index * 100,
      endMs: index * 100 + 90,
      sourceText: `line ${index} 🎉`,
      translatedText: `行 ${index}`,
      speaker: null,
    }));
    let notifications = 0;
    const stop = watch(() => store.segments, () => {
      notifications += 1;
    });
    const started = Date.now();
    store.segments = rows;
    await flushPromises();
    store.segments = [...rows]; // immutable replacement, never in-place edits
    const replaceMs = Date.now() - started;
    await flushPromises(); // watcher callbacks are async (flush: pre)
    stop();
    expect(notifications).toBe(2); // one per replacement — not per row (X25)
    expect(replaceMs).toBeLessThan(250);
    // Raw rows stay raw: shallowRef never deep-proxies the big array (X25),
    // so per-row access during playback is a plain property read.
    expect(store.segments[0]).toBe(rows[0]);

    // The tick-facing provider is allocation-light: 200 re-reads stay cheap
    // (the engine re-reads it every tick — C15 no per-frame full-table work).
    const tickStarted = Date.now();
    for (let index = 0; index < 200; index += 1) store.captionData();
    const tickMs = Date.now() - tickStarted;
    expect(tickMs).toBeLessThan(250);
    expect(store.captionData()?.segments?.length).toBe(5000);
  });
});

it("uses repaired timing for playback without replacing the editable subtitles", () => {
  const store = useCaptionsStore(pinia);
  store.setClient(fakeClient().client);
  const row = { id: 1, source_text: "長時間", start_ms: 0, end_ms: 1 };
  const cue = { id: 2, text: "長", start_ms: 0, end_ms: 1 };
  store.attach(detailFor("old", {
    segments: [row], translation_cues: [cue],
    caption_timeline: {
      segments: [{ ...row, end_ms: 2200 }],
      translation_cues: [{ ...cue, text: "長時間", end_ms: 2200 }],
    },
  }));
  expect(store.segments[0].endMs).toBe(1);
  expect(store.translationCues[0].text).toBe("長");
  expect(store.captionData()?.segments?.[0].end_ms).toBe(2200);
  expect(store.captionData()?.translation_cues?.[0].text).toBe("長時間");
  store.setTranslationCues({ translationCues: [], revision: 8 });
  expect(store.captionData()?.segments?.[0].end_ms).toBe(1);
  expect(store.captionData()?.translation_cues).toEqual([]);
});
