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
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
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

type FakeUtterance = {
  text: string;
  lang: string;
  rate: number;
  voice: SpeechSynthesisVoice | null;
};

class FakeSpeechUtterance implements FakeUtterance {
  lang = "";
  rate = 1;
  voice: SpeechSynthesisVoice | null = null;

  constructor(public text: string) {}
}

class FakeSpeechSynthesis extends EventTarget {
  voices: SpeechSynthesisVoice[] = [];
  utterances: FakeUtterance[] = [];
  cancelCalls = 0;
  pauseCalls = 0;
  resumeCalls = 0;

  getVoices(): SpeechSynthesisVoice[] {
    return this.voices;
  }

  speak(utterance: SpeechSynthesisUtterance): void {
    this.utterances.push(utterance as unknown as FakeUtterance);
  }

  cancel(): void {
    this.cancelCalls += 1;
  }

  pause(): void {
    this.pauseCalls += 1;
  }

  resume(): void {
    this.resumeCalls += 1;
  }
}

function speechVoice(name: string, lang: string, voiceURI: string): SpeechSynthesisVoice {
  return { name, lang, voiceURI, default: false, localService: true };
}

function installSpeechApi(synthesis: FakeSpeechSynthesis): void {
  vi.stubGlobal("speechSynthesis", synthesis);
  vi.stubGlobal("SpeechSynthesisUtterance", FakeSpeechUtterance);
}

beforeEach(() => {
  setCaptionsApiLoader(async () => undefined);
  pinia = createPinia();
  requests = [];
  window.localStorage.clear();
});

afterEach(() => {
  setCaptionsApiLoader(null);
  vi.unstubAllGlobals();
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

describe("reading with a cloud voice", () => {
  it("keeps the selected voice across parts and retries, and releases audio on close", async () => {
    class MockAudio {
      src = "";
      ended = false;
      playbackRate = 1;
      onended?: () => void;
      onerror?: () => void;
      play = vi.fn().mockResolvedValue(undefined);
      pause = vi.fn();
      load = vi.fn();
      removeAttribute() { this.src = ""; }
    }
    const audio = new MockAudio();
    const revoke = vi.fn();
    vi.stubGlobal("Audio", class { constructor() { return audio; } });
    vi.stubGlobal("URL", class extends URL {
      static override createObjectURL = vi.fn().mockReturnValue("blob:reading-audio");
      static override revokeObjectURL = revoke;
    });
    const segment = () => new Response(new Blob(["demo"]), {
      headers: { "Content-Type": "audio/mpeg", "X-Reading-Speech-Parts": "2" },
    });
    const fetch = vi.fn<(path: string, options: RequestInit) => Promise<Response>>(() => Promise.resolve(segment()));
    fetch.mockResolvedValueOnce(Response.json({ voices: [{ id: "GeorgeID", name: "George" }] }))
      .mockResolvedValueOnce(segment()).mockResolvedValueOnce(new Response(JSON.stringify({
      error: "語音服務忙碌，請稍後再試。",
    }), { status: 429, headers: { "Retry-After": "1" } }));
    vi.stubGlobal("fetch", fetch);
    const { wrapper } = await mountReading({
      ...staleReading,
      speechProviders: ["openai", "elevenlabs", "future"],
      speechVoiceChoices: true,
      documents: [{ ...staleReading.documents[0], speechRevision: "demo-revision" }],
    });
    try {
      expect(fetch).not.toHaveBeenCalled();
      const provider = wrapper.get<HTMLSelectElement>("[data-testid='reading-speech-provider']");
      expect([...provider.element.options].map((option) => option.value)).toEqual(["browser", "openai", "elevenlabs"]);
      await provider.setValue("elevenlabs");
      expect(wrapper.text()).toContain("朗讀時會將此文件逐段送至 ElevenLabs");
      expect(fetch.mock.calls[0][0]).toBe("/api/videos/A/reading/voices?provider=elevenlabs");
      const voice = wrapper.get<HTMLSelectElement>("[data-testid='reading-cloud-voice']");
      await vi.waitFor(() => expect(voice.element.options).toHaveLength(2));
      expect(voice.element.value).toBe("");
      await voice.setValue("GeorgeID");
      await wrapper.get("[data-testid='reading-speech-toggle']").trigger("click");
      await vi.waitFor(() => expect(audio.play).toHaveBeenCalledTimes(1));
      expect(fetch.mock.calls[1][0]).toBe("/api/videos/A/reading/speech");
      const { request_id: firstRequestId, ...firstSpeechBody } = JSON.parse(String(fetch.mock.calls[1][1].body)) as Record<string, unknown>;
      expect(typeof firstRequestId).toBe("string");
      expect(firstRequestId).not.toBe("");
      expect(firstSpeechBody).toEqual({
        provider: "elevenlabs", voice: "GeorgeID", kind: "intro_zh", revision: "demo-revision", part: 0,
      });
      audio.ended = true;
      audio.onended?.();
      const toggle = wrapper.get<HTMLButtonElement>("[data-testid='reading-speech-toggle']");
      await vi.waitFor(() => expect(toggle.text()).toBe("等待重試"));
      expect(toggle.attributes("aria-disabled")).toBe("true");
      await vi.waitFor(() => expect(toggle.text()).toBe("重試目前段落"), { timeout: 2_000 });
      await toggle.trigger("click");
      await vi.waitFor(() => expect(audio.play).toHaveBeenCalledTimes(2));
      const parts = fetch.mock.calls.slice(1).map(([, options]) => JSON.parse(String(options.body)));
      expect(parts.map(({ part }) => part)).toEqual([0, 1, 1]);
      expect(parts.map(({ voice }) => voice)).toEqual(["GeorgeID", "GeorgeID", "GeorgeID"]);
    } finally {
      wrapper.unmount();
    }
    expect(fetch.mock.calls[3][1].signal?.aborted).toBe(true);
    expect(revoke).toHaveBeenCalledTimes(2);
  });

  it("plays an explicit saved voice ahead of the default and keeps the selection across providers", async () => {
    class MockAudio {
      src = "";
      ended = false;
      playbackRate = 1;
      onended?: () => void;
      onerror?: () => void;
      play = vi.fn().mockResolvedValue(undefined);
      pause = vi.fn();
      load = vi.fn();
      removeAttribute() { this.src = ""; }
    }
    const audio = new MockAudio();
    vi.stubGlobal("Audio", class { constructor() { return audio; } });
    vi.stubGlobal("URL", class extends URL {
      static override createObjectURL = vi.fn().mockReturnValue("blob:reading-audio");
      static override revokeObjectURL = vi.fn();
    });
    const segment = () => new Response(new Blob(["demo"]), {
      headers: { "Content-Type": "audio/mpeg", "X-Reading-Speech-Parts": "2", "X-Reading-Voice-Id": "NewDefault" },
    });
    const fetch = vi.fn<(path: string, options: RequestInit) => Promise<Response>>((path) => {
      if (path.endsWith("provider=elevenlabs")) return Promise.resolve(Response.json({
        default_voice_id: "AccountDefault",
        voices: [{ id: "AccountDefault", name: "我的預設" }, { id: "SharedVoice42", name: "我保存的音色" }],
      }));
      if (path.endsWith("provider=gemini")) return Promise.resolve(Response.json({ voices: [{ id: "Kore", name: "Kore" }] }));
      return Promise.resolve(segment());
    });
    vi.stubGlobal("fetch", fetch);
    const { wrapper } = await mountReading({
      ...staleReading,
      speechProviders: ["openai", "elevenlabs", "gemini"],
      speechVoiceChoices: true,
      documents: [{ ...staleReading.documents[0], speechRevision: "demo-revision" }],
    });
    try {
      const provider = wrapper.get<HTMLSelectElement>("[data-testid='reading-speech-provider']");
      expect([...provider.element.options].map((option) => option.value)).toEqual(["browser", "openai", "elevenlabs", "gemini"]);
      await provider.setValue("elevenlabs");
      const voice = wrapper.get<HTMLSelectElement>("[data-testid='reading-cloud-voice']");
      await vi.waitFor(() => expect(voice.element.options).toHaveLength(3));
      expect(voice.element.options[0].text).toBe("預設音色（我的預設）");
      expect(fetch.mock.calls.filter(([path]) => path.endsWith("/reading/speech"))).toHaveLength(0);
      await voice.setValue("SharedVoice42");
      await wrapper.get("[data-testid='reading-speech-toggle']").trigger("click");
      await vi.waitFor(() => expect(audio.play).toHaveBeenCalledTimes(1));
      const speechCall = fetch.mock.calls.find(([path]) => path.endsWith("/reading/speech"));
      const { request_id: requestId, ...speechBody } = JSON.parse(String(speechCall?.[1].body)) as Record<string, unknown>;
      expect(typeof requestId).toBe("string");
      expect(speechBody).toEqual({
        provider: "elevenlabs", voice: "SharedVoice42", kind: "intro_zh", revision: "demo-revision", part: 0,
      });
      await wrapper.get("[data-testid='reading-speech-stop']").trigger("click");
      await provider.setValue("gemini");
      await vi.waitFor(() => expect(voice.element.options[1]?.value).toBe("Kore"));
      expect(voice.element.value).toBe("");
      await provider.setValue("elevenlabs");
      await vi.waitFor(() => expect(voice.element.value).toBe("SharedVoice42"));
      expect(fetch.mock.calls.filter(([path]) => path.endsWith("/reading/speech"))).toHaveLength(1);
      // The displayed default is a label from the last list request. The
      // server must resolve the current account default when play starts.
      await voice.setValue("");
      await wrapper.get("[data-testid='reading-speech-toggle']").trigger("click");
      await vi.waitFor(() => expect(audio.play).toHaveBeenCalledTimes(2));
      const defaultCall = fetch.mock.calls.filter(([path]) => path.endsWith("/reading/speech"))[1];
      expect(JSON.parse(String(defaultCall[1].body))).not.toHaveProperty("voice");
      audio.ended = true;
      audio.onended?.();
      await vi.waitFor(() => expect(audio.play).toHaveBeenCalledTimes(3));
      const secondPart = fetch.mock.calls.filter(([path]) => path.endsWith("/reading/speech"))[2];
      expect(JSON.parse(String(secondPart[1].body))).toMatchObject({ voice: "NewDefault", part: 1 });
    } finally {
      wrapper.unmount();
    }
  });

  it("asks the server for its current default even when the prior list had no default", async () => {
    const fetch = vi.fn<(path: string, options: RequestInit) => Promise<Response>>((path) =>
      path.endsWith("provider=elevenlabs") ? Promise.resolve(Response.json({
        voices: [], notice: "請到「設定 → 朗讀語音」新增 ElevenLabs 音色。",
      })) : Promise.resolve(Response.json({ error: "請先選擇 ElevenLabs 音色。", error_code: "voice_required" }, { status: 400 })));
    vi.stubGlobal("fetch", fetch);
    const { wrapper } = await mountReading({
      ...staleReading,
      speechProviders: ["elevenlabs"],
      speechVoiceChoices: true,
      documents: [{ ...staleReading.documents[0], speechRevision: "demo-revision" }],
    });
    try {
      await wrapper.get<HTMLSelectElement>("[data-testid='reading-speech-provider']").setValue("elevenlabs");
      await flushPromises();
      const play = wrapper.get<HTMLButtonElement>("[data-testid='reading-speech-toggle']");
      expect(play.element.disabled).toBe(false);
      await play.trigger("click");
      await flushPromises();
      expect(fetch.mock.calls[1]?.[0]).toBe("/api/videos/A/reading/speech");
      expect(JSON.parse(String(fetch.mock.calls[1]?.[1].body))).not.toHaveProperty("voice");
      expect(wrapper.get("[data-testid='reading-speech-status']").text()).toContain("請先選擇 ElevenLabs 音色。");
    } finally {
      wrapper.unmount();
    }
  });

  it("ignores another provider's delayed list and shows an ElevenLabs list failure", async () => {
    let finishOpenAI!: (response: Response) => void;
    const openAI = new Promise<Response>((resolve) => { finishOpenAI = resolve; });
    const fetch = vi.fn<(path: string, options: RequestInit) => Promise<Response>>((path) =>
      path.endsWith("provider=openai") ? openAI : Promise.resolve(new Response(null, { status: 503 })));
    vi.stubGlobal("fetch", fetch);
    const { wrapper } = await mountReading({
      ...staleReading,
      speechProviders: ["openai", "elevenlabs"],
      speechVoiceChoices: true,
    });
    try {
      const provider = wrapper.get("[data-testid='reading-speech-provider']");
      await provider.setValue("openai");
      await provider.setValue("elevenlabs");
      expect(fetch.mock.calls[0][1].signal?.aborted).toBe(true);
      finishOpenAI(Response.json({ voices: [{ id: "marin", name: "Marin" }] }));
      await flushPromises();
      expect(wrapper.text()).toContain("無法載入音色，請重新選擇朗讀服務後再試。");
      const voice = wrapper.get<HTMLSelectElement>("[data-testid='reading-cloud-voice']");
      expect([...voice.element.options].map((option) => option.text)).toEqual(["選擇音色"]);
      expect(wrapper.get<HTMLButtonElement>("[data-testid='reading-speech-toggle']").element.disabled).toBe(true);
      expect(voice.element.disabled).toBe(false);
    } finally {
      wrapper.unmount();
    }
  });
});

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

describe("語音朗讀控制", () => {
  it("shows an unsupported status without the voice or rate selectors", async () => {
    vi.stubGlobal("speechSynthesis", undefined);
    vi.stubGlobal("SpeechSynthesisUtterance", undefined);
    const { wrapper } = await mountReading(staleReading);
    try {
      expect(wrapper.get("[data-testid='reading-speech']").attributes("role")).toBe("group");
      expect(wrapper.get("[data-testid='reading-speech-toggle']").element).toHaveProperty("disabled", true);
      expect(wrapper.get("[data-testid='reading-speech-status']").text()).toBe("此瀏覽器不支援語音朗讀。");
      expect(wrapper.find("[data-testid='reading-speech-voice']").exists()).toBe(false);
      expect(wrapper.find("[data-testid='reading-speech-rate']").exists()).toBe(false);
    } finally {
      wrapper.unmount();
    }
  });

  it("starts, pauses, resumes, stops, and applies explicit voice and rate choices", async () => {
    const synthesis = new FakeSpeechSynthesis();
    const traditional = speechVoice("繁體中文", "zh-TW", "zh-tw");
    const english = speechVoice("English", "en-US", "en-us");
    synthesis.voices = [traditional, english];
    installSpeechApi(synthesis);
    const { wrapper } = await mountReading(staleReading);
    try {
      const toggle = wrapper.get("[data-testid='reading-speech-toggle']");
      const stop = wrapper.get("[data-testid='reading-speech-stop']");
      const voiceSelect = wrapper.get("[data-testid='reading-speech-voice']");
      const rateSelect = wrapper.get("[data-testid='reading-speech-rate']");
      expect(wrapper.get("[data-testid='reading-speech']").attributes("role")).toBe("group");
      expect(toggle.text()).toBe("開始朗讀");
      expect((toggle.element as HTMLButtonElement).disabled).toBe(false);
      expect((stop.element as HTMLButtonElement).disabled).toBe(true);
      expect(voiceSelect.findAll("option").map((option) => option.text())).toEqual([
        "自動（zh-TW）",
        "繁體中文（zh-TW）",
        "English（en-US）",
      ]);
      expect(rateSelect.findAll("option").map((option) => option.text())).toEqual([
        "0.75×", "1×", "1.25×", "1.5×", "2×",
      ]);

      await toggle.trigger("click");
      expect(synthesis.utterances).toHaveLength(1);
      expect(synthesis.utterances[0]).toMatchObject({
        text: "這是簡介。",
        lang: "zh-TW",
        voice: traditional,
      });
      expect(toggle.text()).toBe("暫停");
      expect((stop.element as HTMLButtonElement).disabled).toBe(false);
      expect((voiceSelect.element as HTMLSelectElement).disabled).toBe(true);
      expect((rateSelect.element as HTMLSelectElement).disabled).toBe(true);

      await toggle.trigger("click");
      expect(synthesis.pauseCalls).toBe(1);
      expect(toggle.text()).toBe("繼續朗讀");
      await toggle.trigger("click");
      expect(synthesis.resumeCalls).toBe(1);
      expect(toggle.text()).toBe("暫停");
      await stop.trigger("click");
      expect(synthesis.cancelCalls).toBe(1);
      expect(toggle.text()).toBe("開始朗讀");
      expect((stop.element as HTMLButtonElement).disabled).toBe(true);
      expect((voiceSelect.element as HTMLSelectElement).disabled).toBe(false);
      expect((rateSelect.element as HTMLSelectElement).disabled).toBe(false);

      await voiceSelect.setValue(english.voiceURI);
      await rateSelect.setValue("1.5");
      await toggle.trigger("click");
      expect(synthesis.utterances).toHaveLength(2);
      expect(synthesis.utterances[1]).toMatchObject({
        text: "這是簡介。",
        lang: "zh-TW",
        rate: 1.5,
        voice: english,
      });
    } finally {
      wrapper.unmount();
    }
  });
});
