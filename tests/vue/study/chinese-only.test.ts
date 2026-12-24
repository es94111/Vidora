import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia, type Pinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { decodeVideoDetail, type VideoDetailInfo } from "@/api/types";
import CaptionDisplayBar from "@/features/captions/CaptionDisplayBar.vue";
import SubtitleEditor from "@/features/captions/SubtitleEditor.vue";
import VideoDownloadOptions from "@/features/jobs/VideoDownloadOptions.vue";
import TranscriptPane from "@/features/study/TranscriptPane.vue";
import { useCaptionsStore } from "@/stores/captions";
import { useProofreadingStore } from "@/stores/proofreading";
import { fakeClient } from "../captions/helpers";
import { lesson } from "./fixtures";

const LINES = ["今天談賽局理論", "先從囚徒困境開始", "最後談納許均衡"];

/** 中文影片。舊版曾經把它「翻譯」成中文，新版沒有另存譯文，伺服器直接給逐字稿。 */
function lecture(translations: readonly string[] | null): VideoDetailInfo {
  const decoded = decodeVideoDetail({
    id: "video", title: "賽局理論", has_media: true, duration_ms: 60_000, current_subtitle_revision: 7, chinese_only: true,
    segments: LINES.map((text, at) => ({ id: `s${at}`, start_ms: at * 5_000, end_ms: at * 5_000 + 4_000, source_text: text, translated_text: text })),
    translation_cues: (translations ?? []).map((text, at) => ({
      id: `c${at}`, start_ms: at * 5_000, end_ms: at * 5_000 + 4_000, text, source_segment_ids: [`s${at}`], source_word_ranges: [],
    })),
    settings: { caption_mode: "bilingual" }, language: { mode: "auto", ids: [] },
  });
  if (!decoded) throw new Error("fixture decode failed");
  return decoded;
}

let pinia: Pinia;
let wrapper: VueWrapper | null = null;

beforeEach(() => {
  pinia = createPinia();
  setActivePinia(pinia);
  window.localStorage.clear();
  useCaptionsStore().setClient(fakeClient().client);
  useProofreadingStore().setClient(fakeClient().client);
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = null;
  document.body.innerHTML = "";
});

async function pane(detail: VideoDetailInfo): Promise<VueWrapper> {
  useCaptionsStore().attach(detail);
  wrapper = mount(TranscriptPane, { props: { active: true, stacked: false }, attachTo: document.body, global: { plugins: [pinia] } });
  await flushPromises();
  return wrapper;
}

describe("a video in Chinese has one version", () => {
  it("shows the transcript once, without a choice of languages", async () => {
    const page = await pane(lecture(null));
    expect(page.find(".tx-mode").exists()).toBe(false);
    for (const line of LINES) expect(page.text().split(line).length - 1).toBe(1);
  });

  it("shows the Traditional Chinese an earlier release stored, not its source", async () => {
    window.localStorage.setItem("vidora:transcript-mode", "bilingual");
    const page = await pane(lecture(["這堂課的主題是賽局", "我們由囚犯的兩難說起", "結尾介紹納許提出的均衡"]));
    expect(page.find(".tx-mode").exists()).toBe(false);
    expect(page.text()).toContain("這堂課的主題是賽局");
    expect(page.text()).not.toContain("先從囚徒困境開始");
  });

  it("lets the player page the lines itself, between words", () => {
    const detail = lecture(null);
    const pages = detail.segments.flatMap((segment, at) => [
      { ...segment, sourceText: segment.sourceText.slice(0, 3), translatedText: segment.sourceText.slice(0, 3) },
      { ...segment, id: `-${at + 1}`, sourceText: segment.sourceText.slice(3), translatedText: segment.sourceText.slice(3) },
    ]);
    const store = useCaptionsStore();
    // The server cuts them for the iPhone App, which shows a line as it comes.
    store.attach({ ...detail, captionTimeline: { segments: pages, translationCues: [], repaired: false } });
    expect(store.captionData()?.segments?.map((segment) => segment.source_text)).toEqual(LINES);
    // Repaired times are needed all the same.
    store.attach({ ...detail, captionTimeline: { segments: pages, translationCues: [], repaired: true } });
    expect(store.captionData()?.segments).toHaveLength(6);
  });

  it("still offers the languages of any other video", async () => {
    const other = lesson(["Hello there", "my friends", "Bye"]);
    const page = await pane({ ...other, translationCues: other.segments.map((segment, at) => ({
      id: `c${at}`, startMs: segment.startMs, endMs: segment.endMs, text: ["你好", "朋友們", "再見"][at], sourceSegmentIds: [segment.id], sourceWordRanges: [],
    })) });
    expect(page.find(".tx-mode").exists()).toBe(true);
  });

  it("offers no bilingual subtitles in the player", () => {
    wrapper = mount(CaptionDisplayBar, { props: { mode: "translated", format: "vtt", chineseOnly: true } });
    expect(wrapper.findAll(".caption-mode-button").map((button) => button.text())).toEqual(["無", "中文"]);
    wrapper.unmount();
    wrapper = mount(CaptionDisplayBar, { props: { mode: "translated", format: "vtt" } });
    expect(wrapper.findAll(".caption-mode-button").map((button) => button.text())).toEqual(["無", "中文", "雙語"]);
  });

  it("downloads without asking for a language", () => {
    wrapper = mount(VideoDownloadOptions, { props: { videoId: "video", defaultLanguage: "translated", chineseOnly: true } });
    expect(wrapper.find("[data-testid=export-language-select]").exists()).toBe(false);
    expect(wrapper.text()).not.toMatch(/原文|雙語/);
  });

  it("edits one list and never sends a translation", async () => {
    const saveSegment = vi.spyOn(useCaptionsStore(), "saveSegment").mockResolvedValue({ translationCleared: false } as never);
    useCaptionsStore().attach(lecture(null));
    wrapper = mount(SubtitleEditor, { attachTo: document.body, global: { plugins: [pinia] } });
    await flushPromises();
    expect(wrapper.find(".editor-views").exists()).toBe(false);
    expect(wrapper.find(".translation").exists()).toBe(false);
    expect(wrapper.find("[data-testid=unify-terms-button]").exists()).toBe(false);
    expect(wrapper.get(".processing-settings").text()).toContain("摘要複查");
    expect(wrapper.text()).not.toContain("翻譯");
    await wrapper.get("[data-segment-id=s0] [aria-label=編輯這一句]").trigger("click");
    await flushPromises();
    expect(wrapper.findAll(".transcript-editor textarea")).toHaveLength(1);
    await wrapper.get(".transcript-editor textarea").setValue("今天談博弈理論");
    await wrapper.get(".transcript-editor").trigger("submit");
    expect(saveSegment).toHaveBeenCalledWith("s0", { sourceText: "今天談博弈理論" });
  });
});
