import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import "../../../frontend/src/captions";
import SubtitleEditor from "@/features/captions/SubtitleEditor.vue";
import { useCaptionsStore } from "@/stores/captions";
import { decodeVideoDetail, type VideoDetailInfo } from "@/api/types";
import fixtures from "./fixtures/subtitle-fixtures.json";
import { fakeClient, httpFailure, type RecordedRequest } from "./helpers";

// 回歸（收斂審 #9）：譯文 cue 合併失敗必須走 cue-op 通道——衝突列在任何
// 行內表單之外都可見，重試重送同一個合併（同 base），絕不誤跑行內存檔
// （updateTranslationCue 是另一個寫入端點且無 revision 守衛）。

let pinia: Pinia;
let requests: RecordedRequest[];

function detailFor(id = "A"): VideoDetailInfo {
  const decoded = decodeVideoDetail({
    id,
    title: "測試影片",
    translated_title: null,
    filename: "clip.mkv",
    folder_id: null,
    has_media: true,
    duration_ms: 60_000,
    media_size_bytes: 1,
    media_key: "key",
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
  });
  if (!decoded) throw new Error("fixture decode failed");
  return decoded;
}

beforeEach(() => {
  pinia = createPinia();
  requests = [];
  window.localStorage.clear();
});

afterEach(() => {
  document.body.innerHTML = "";
});

describe("cue-merge failure routing (E06/S02 regression)", () => {
  it("keeps the cue-op bar visible outside the forms and 重試 re-runs the merge — never the editor save", async () => {
    let mergeAttempts = 0;
    const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
    const client = {
      ...fake.client,
      mergeTranslationCues: async (videoId: string, cueIds: readonly string[]) => {
        mergeAttempts += 1;
        requests.push({ path: `/api/videos/${videoId}/translation-cues/merge`, method: "POST", body: { cue_ids: [...cueIds] } });
        return Promise.reject(httpFailure(409, "衝突", 9));
      },
    } as typeof fake.client;
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    store.attach(detailFor());
    const wrapper = mount(SubtitleEditor, {
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();

    await wrapper.get(".translation-cue-row [aria-label='編輯這一句']").trigger("click");
    const mergeNext = wrapper.findAll(".translation-cue-row button").find((button) => button.text() === "合併下一段");
    expect(mergeNext).toBeTruthy();
    await mergeNext?.trigger("click");
    await flushPromises();

    // The failure is visible (never silent) outside the row, even once its editor is closed.
    await wrapper.get(".translation-cue-row [aria-label='取消編輯']").trigger("click");
    expect(wrapper.find(".transcript-row [data-testid='save-conflict-bar']").exists()).toBe(false);
    expect(wrapper.find("[data-testid='save-conflict-bar']").exists()).toBe(true);
    await wrapper.get("[data-testid='conflict-retry']").trigger("click");
    await flushPromises();

    // 重試 re-sent the SAME merge; the inline-save endpoint was never touched.
    expect(mergeAttempts).toBe(2);
    expect(requests.filter((entry) => entry.path.endsWith("/translation-cues/merge"))).toHaveLength(2);
    expect(requests.some((entry) => (
      entry.path.includes("/translation-cues/") && !entry.path.endsWith("/merge")
    ))).toBe(false);
    expect(requests.some((entry) => entry.path.endsWith("/subtitles"))).toBe(false);
  });
});

it("依播放時間跳轉，編輯仍使用原始時間", async () => {
  const store = useCaptionsStore(pinia);
  store.setClient(fakeClient().client);
  const detail = detailFor();
  const segments = [0, 1, 2, 3].map((startMs) => ({
    ...detail.segments[0], id: String(startMs), startMs, endMs: startMs === 3 ? 12000 : startMs + 1,
  }));
  const cues = segments.map(({ id, startMs, endMs }) => ({
    id: "cue-" + id, startMs, endMs, text: "譯文", sourceSegmentIds: [id], sourceWordRanges: [],
  }));
  cues.push({ ...cues[3], id: "cue-3b", startMs: 8000 });
  cues[3].endMs = 8000;
  const sharedSourceCue = { ...cues[2], id: "cue-2b" };
  const playback = segments.map((row, i) => ({ ...row, startMs: i * 3000, endMs: (i + 1) * 3000 }));
  store.attach({
    ...detail, segments, translationCues: [...cues.slice(0, 3), sharedSourceCue, ...cues.slice(3)],
    captionTimeline: {
      segments: playback,
      translationCues: [
        { ...cues[0], endMs: 3000 },
        { ...cues[1], startMs: 3000, endMs: 9000, sourceSegmentIds: ["1", "2"] },
        { ...sharedSourceCue, startMs: 6000, endMs: 9000 },
        { ...cues[3], startMs: 9000, endMs: 10000 },
        { ...cues[4], startMs: 10000 },
      ],
    },
  });
  const seeks: number[] = [];
  store.setSeekHandler((ms) => seeks.push(ms));
  const wrapper = mount(SubtitleEditor, {
    attachTo: document.body,
    global: { plugins: [pinia], stubs: { teleport: true } },
  });
  await flushPromises();
  const source = wrapper.findAll(".transcript-time")[2];
  const absorbedCueRow = wrapper.get('[data-cue-id="cue-2"]');
  const time = absorbedCueRow.get(".translation-cue-time");
  const link = absorbedCueRow.get(".translation-cue-source");
  await source.trigger("click");
  await time.trigger("click");
  await link.trigger("click");
  await wrapper.get('[data-cue-id="cue-2b"] .translation-cue-time').trigger("click");
  await wrapper.get('[data-cue-id="cue-3"] .translation-cue-time').trigger("click");
  await wrapper.get('[data-cue-id="cue-3b"] .translation-cue-time').trigger("click");
  expect(seeks).toEqual([6000, 3000, 6000, 6000, 9000, 10000]);
  expect(store.playbackCue({ ...cues[3], id: "unmapped" }).startMs).toBe(3);
  expect(source.text()).toBe("0:06");
  expect(time.text()).toBe("0:03–0:09");
  expect(link.text()).toContain("0:06");
  await absorbedCueRow.get("[aria-label='編輯這一句']").trigger("click");
  const inputs = absorbedCueRow.findAll<HTMLInputElement>('input[type="number"]');
  expect(inputs.map((input) => input.element.value)).toEqual(["0.002", "0.003"]);

  store.setTranslationCues({ translationCues: [...cues], revision: 8 });
  await flushPromises();
  await source.trigger("click");
  await time.trigger("click");
  await link.trigger("click");
  expect(seeks.slice(-3)).toEqual([2, 2, 2]);
  wrapper.unmount();
});

it("存檔後畫面沿用伺服器回傳的時間軸，不跳回儲存用的分段", async () => {
  const detail = detailFor();
  const cue = { id: "cue-1", startMs: 0, endMs: 9000, text: "前半句，後半句。", sourceSegmentIds: [detail.segments[0].id], sourceWordRanges: [] };
  const pages = [
    { ...cue, endMs: 4000, text: "前半句", sourceText: "First half" },
    { ...cue, id: "-1", startMs: 4000, text: "後半句", sourceText: "second half." },
  ];
  const result = {
    segments: detail.segments, translationCues: [cue], revision: 8,
    captionTimeline: { repaired: false, segments: detail.segments, translationCues: pages },
  };
  const { client } = fakeClient();
  const store = useCaptionsStore(pinia);
  store.setClient({
    ...client,
    updateTranslationCue: async () => result,
    mergeTranslationCues: async () => result,
    saveTranscriptSegment: async () => ({ ...result, segment: detail.segments[0] }),
  });
  const shown = () => store.captionData()?.translation_cues?.map((item) => item.text);
  for (const save of [
    () => store.updateTranslationCue("cue-1", { startMs: 0, endMs: 9000, text: cue.text }),
    () => store.mergeTranslationCues(["cue-1", "cue-2"]),
    () => store.saveSegment(detail.segments[0].id, { sourceText: "First half second half." }),
  ]) {
    store.attach({ ...detail, translationCues: [cue] });
    expect(shown()).toEqual(["前半句，後半句。"]);
    await save();
    expect(shown()).toEqual(["前半句", "後半句"]);
    expect(store.translationCues.map((item) => item.text)).toEqual(["前半句，後半句。"]);
  }
});
