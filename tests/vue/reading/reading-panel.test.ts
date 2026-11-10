/**
 * ReadingPanel + CaptionOutputDialog — E09/C11 jsdom coverage.
 *
 * E09: content generated on an older subtitle revision always says so (the
 * staleness/invalid-format lines are the legacy copy) and never pretends to be
 * current; invalid 完整總結 formats are excluded with their own message.
 * C11: the output menu offers 原文／中文／雙語 with the *layout* language as the
 * default — the playback preference never changes it — the format menu follows
 * the container, the note keeps the legacy sentences, and a failed submit keeps
 * the selections for a retry (快照可重試).
 */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import "../../../frontend/src/captions";
import { setCaptionsApiLoader } from "@/features/captions/captionsApi";
import ReadingPanel from "@/features/reading/ReadingPanel.vue";
import CaptionOutputDialog from "@/features/reading/CaptionOutputDialog.vue";
import { useCaptionsStore } from "@/stores/captions";
import { useLibraryStore } from "@/stores/library";
import { useReadingStore } from "@/stores/reading";
import {
  captionOutputNote,
  captionOutputQueuedNotice,
  defaultOutputFormat,
  firstAvailableKind,
  readingStatusText,
  READING_COPY,
} from "@/features/reading/readingDocs";
import { decodeVideoDetail, type ReadingInfo, type VideoDetailInfo } from "@/api/types";
import fixtures from "../captions/fixtures/subtitle-fixtures.json";
import { fakeClient, httpFailure, type RecordedRequest } from "../captions/helpers";
import type { DOMWrapper } from "@vue/test-utils";

let pinia: Pinia;
let requests: RecordedRequest[];

function detailFor(): VideoDetailInfo {
  const decoded = decodeVideoDetail({
    id: "A",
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
    translation_cues: [],
    settings: fixtures.settings,
    language: { mode: "auto", ids: [] },
  });
  if (!decoded) throw new Error("fixture decode failed");
  return decoded;
}

const staleReading: ReadingInfo = {
  documents: [
    { kind: "intro_zh", title: "簡介（繁中）", available: true, body: "這是簡介。", formatError: false },
    { kind: "summary_full_zh", title: "完整總結（繁中）", available: true, body: "完整總結內容", formatError: true },
    { kind: "transcript_bilingual", title: "雙語逐字稿", available: false, body: "", formatError: false },
  ],
  revision: 7,
  needsUpdate: true,
  staleKinds: ["intro_zh"],
  invalidFormatKinds: ["summary_full_zh"],
};

beforeEach(() => {
  setCaptionsApiLoader(async () => undefined);
  pinia = createPinia();
  requests = [];
  window.localStorage.clear();
});

afterEach(() => {
  setCaptionsApiLoader(null);
  document.body.innerHTML = "";
});

async function mountReading(reading: ReadingInfo): Promise<{
  wrapper: ReturnType<typeof mount>;
  store: ReturnType<typeof useReadingStore>;
  captions: ReturnType<typeof useCaptionsStore>;
}> {
  const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
  const client = {
    ...fake.client,
    getReading: async () => {
      requests.push({ path: "/api/videos/A/reading", method: "GET", body: null });
      return reading;
    },
  } as typeof fake.client;
  const store = useReadingStore(pinia);
  store.setClient(client);
  const captions = useCaptionsStore(pinia);
  captions.setClient(fake.client);
  captions.attach(detailFor());
  const library = useLibraryStore(pinia);
  library.setClient(fake.client);
  library.currentVideo = detailFor();
  store.attach(detailFor());
  const wrapper = mount(ReadingPanel, {
    attachTo: document.body,
    global: { plugins: [pinia], stubs: { teleport: true } },
  });
  await flushPromises();
  await flushPromises();
  requests = [];
  return { wrapper, store, captions };
}

describe("E09 — 版本／過期提示（不提供假最新內容）", () => {
  it("renders the staleness + invalid-format lines with the legacy copy", () => {
    const text = readingStatusText(staleReading);
    expect(text).toContain("目前字幕修訂 r7，以下內容是在較舊字幕上產生的，建議重新生成：簡介（繁中）");
    expect(text).toContain("以下完整總結格式不正確，已從閱讀與匯出中排除；請重新生成：完整總結（繁中）");
    // Current content hides the note entirely.
    expect(readingStatusText({ ...staleReading, needsUpdate: false, staleKinds: [], invalidFormatKinds: [], documents: staleReading.documents.map((item) => ({ ...item, formatError: false })) })).toBe("");
    // An invalid format is also detected from the document flag alone.
    expect(readingStatusText({ ...staleReading, needsUpdate: false, staleKinds: [], invalidFormatKinds: [] })).toContain("完整總結（繁中）");
  });

  it("the panel shows the note and falls back to the first available tab", async () => {
    const { wrapper, store } = await mountReading(staleReading);
    expect(wrapper.get("[data-testid='reading-status']").text()).toContain("建議重新生成");
    expect(store.activeKind).toBe("intro_zh");
    expect(firstAvailableKind(staleReading, "transcript_bilingual")).toBe("intro_zh");
    // Unavailable tabs render disabled (legacy tab rules).
    const tabs = wrapper.findAll("[role='tab']");
    expect(tabs).toHaveLength(3);
    expect(tabs[2].attributes("disabled")).toBeDefined();
  });

  it("the empty body keeps the legacy placeholder copy", async () => {
    const { wrapper, store } = await mountReading({
      documents: [{ kind: "intro_zh", title: "簡介（繁中）", available: false, body: "", formatError: false }],
      revision: 0,
      needsUpdate: false,
      staleKinds: [],
      invalidFormatKinds: [],
    });
    store.selectKind("intro_zh");
    await flushPromises();
    expect(wrapper.get("[data-testid='reading-content']").text()).toBe(READING_COPY.emptyBody);
  });
});

describe("C11 — 匯出／內嵌語言與格式選單", () => {
  it("the output default is the layout language and playback prefs never change it", async () => {
    const { captions } = await mountReading({ ...staleReading, needsUpdate: false, staleKinds: [], invalidFormatKinds: [] });
    const reading = useReadingStore(pinia);
    // No layout → bilingual; the playback preference is irrelevant (C11).
    captions.selectCaptionMode("translated");
    expect(reading.outputLanguageDefault()).toBe("bilingual");
    captions.activeLayout = { language_mode: "original", layout_revision: 2, base_subtitle_revision: 7, content_hash: "h" };
    expect(reading.outputLanguageDefault()).toBe("original");
    captions.selectCaptionMode("none");
    expect(reading.outputLanguageDefault()).toBe("original"); // still the layout
  });

  it("the format menu follows the container and the note keeps the legacy copy", async () => {
    const { wrapper } = await mountReading({ ...staleReading, needsUpdate: false, staleKinds: [], invalidFormatKinds: [] });
    // MKV offers SRT/WebVTT/ASS (app.ts:5566-5568).
    await wrapper.get("[data-testid='open-caption-output-embed']").trigger("click");
    await flushPromises();
    const dialog = wrapper.getComponent(CaptionOutputDialog);
    const formats = dialog.findAll("#captionOutputFormat option").map((option: DOMWrapper<Element>) => option.attributes("value"));
    expect(formats).toEqual(["srt", "vtt", "ass"]);
    // The default language is the layout default, not the playback mode.
    expect((dialog.get("#captionOutputLanguage").element as HTMLSelectElement).value).toBe("bilingual");
    expect(dialog.get("[data-testid='caption-output-note']").text()).toContain("支援容器：MKV 可選 SRT、WebVTT、ASS");
    // The submit copy is the legacy embed mode copy (the title sits on the
    // hosting BaseDialog label).
    expect(dialog.text()).toContain("建立副本");
    wrapper.unmount();
  });

  it("a failed submit keeps the selections and a retry re-queues (快照可重試)", async () => {
    let attempts = 0;
    const { wrapper, store } = await mountReading({ ...staleReading, needsUpdate: false, staleKinds: [], invalidFormatKinds: [] });
    const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
    store.setClient({
      ...fake.client,
      startVideoJob: (videoId: string, kind: string, body: unknown, query: string) => {
        attempts += 1;
        requests.push({ path: `/api/videos/${videoId}/jobs?kind=${kind}${query}`, method: "POST", body });
        return attempts === 1 ? Promise.reject(httpFailure(500, "Request failed (500)")) : Promise.resolve(null);
      },
    } as Parameters<typeof store.setClient>[0]);
    await wrapper.get("[data-testid='open-caption-output-export']").trigger("click");
    await flushPromises();
    const dialog = wrapper.getComponent(CaptionOutputDialog);
    await dialog.get("[data-testid='caption-output-submit']").trigger("click");
    await flushPromises();
    // Nothing queued yet; the dialog stays open with its selections intact.
    expect(attempts).toBe(1);
    expect((dialog.get("#captionOutputLanguage").element as HTMLSelectElement).value).toBe("bilingual");
    await dialog.get("[data-testid='caption-output-submit']").trigger("click");
    await flushPromises();
    expect(attempts).toBe(2);
    const queued = requests.filter((entry) => entry.path.includes("/jobs?kind=export"));
    expect(queued).toHaveLength(2);
    expect(queued[0].path).toBe("/api/videos/A/jobs?kind=export&subtitle_format=ass&language=bilingual");
  });

  it("queue notices and defaults keep the legacy sentences", () => {
    expect(captionOutputQueuedNotice("export", "bilingual", "srt")).toBe("已排入背景輸出（雙語SRT）；可在「處理工作」下載成品");
    expect(captionOutputQueuedNotice("embed", "original", "ass")).toBe("已在背景建立原文字幕副本；完成後可在「處理工作」開啟");
    expect(defaultOutputFormat("clip.mkv", "ass")).toBe("ass");
    expect(defaultOutputFormat("clip.mp4", "ass")).toBe("srt"); // mp4 → srt only
    expect(captionOutputNote("clip.mp4", "srt", "none", "export")).toContain("這個容器只能輸出 SRT，ASS 樣式不會保留。");
    expect(captionOutputNote("clip.mp4", "ass", null, "export")).toContain("ASS 不適用於這個容器，會改用 SRT。");
    expect(captionOutputNote("clip.mkv", "srt", "none", "embed")).toContain("畫面字幕目前設為「無」，這裡的語言選擇只影響輸出檔。");
  });
});
