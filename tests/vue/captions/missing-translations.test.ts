/**
 * 補翻缺漏 — the background fill of missing translations.
 *
 * A segment is missing when its source is not blank, its translation is blank
 * and no translation cue covers it (by source id, or by time for a cue that
 * names no source) — the same rule as the server's fill job. Opening a video
 * (or importing subtitles) queues one `translate` job with `scope: "missing"`
 * per subtitle revision; the editor's button does the same on demand.
 */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import "../../../frontend/src/captions";
import SubtitleEditor from "@/features/captions/SubtitleEditor.vue";
import { createWorkspaceClient } from "@/api/clients/workspace";
import { setCaptionsApiLoader } from "@/features/captions/captionsApi";
import {
  AUTO_TRANSLATE_MARKER_PREFIX,
  autoTranslateAttempted,
  markAutoTranslateAttempt,
  missingTranslationSegments,
} from "@/features/captions/subtitleEditor";
import { useCaptionsStore } from "@/stores/captions";
import { useLibraryStore } from "@/stores/library";
import { useSessionStore } from "@/stores/session";
import { useToast } from "@/composables/useToast";
import { decodeVideoDetail, type AppConfigInfo, type VideoDetailInfo } from "@/api/types";
import type { JobInfo } from "@/core/dto";
import fixtures from "./fixtures/subtitle-fixtures.json";
import { fakeClient, type RecordedRequest } from "./helpers";

const CONFIG_OK: AppConfigInfo = {
  searchLabel: null,
  webSearchAvailable: false,
  googleSearchAvailable: false,
  visionAvailable: false,
  aiAvailable: true,
  transcriptionAvailable: true,
  maxUploadBytes: null,
  uploadChunkBytes: null,
  version: null,
  buildCommit: null,
};

const SEGMENTS = [
  { id: 1, ordinal: 0, start_ms: 0, end_ms: 1000, source_text: "one", translated_text: "一", word_timings: [] },
  { id: 2, ordinal: 1, start_ms: 1000, end_ms: 2000, source_text: "two", translated_text: "", word_timings: [] },
  { id: 3, ordinal: 2, start_ms: 2000, end_ms: 3000, source_text: "three", translated_text: "", word_timings: [] },
];

function detailFor(overrides: Record<string, unknown> = {}): VideoDetailInfo {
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
    segment_count: 3,
    folder_archived: false,
    playback: null,
    segments: SEGMENTS,
    translation_cues: [
      { id: 10, ordinal: 0, start_ms: 0, end_ms: 1000, text: "一", source_segment_ids: ["1"], source_word_ranges: [] },
    ],
    settings: fixtures.settings,
    language: { mode: "auto", ids: [] },
    ...overrides,
  });
  if (!decoded) throw new Error("fixture decode failed");
  return decoded;
}

function job(status: string): JobInfo {
  return {
    id: "job-1", kind: "pipeline", status, videoId: "A", videoTitle: null, step: null, progress: 0,
    attempt: 1, error: null, createdAt: "2026-11-20T00:00:00Z", startedAt: null, finishedAt: null, resultAssetId: null,
  };
}

let pinia: Pinia;
let requests: RecordedRequest[];
let notices: string[];

function setup(options: { latest?: JobInfo | null; ai?: boolean } = {}) {
  const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
  const client = { ...fake.client, getVideoJob: async () => options.latest ?? null } as typeof fake.client;
  const store = useCaptionsStore(pinia);
  store.setClient(client);
  store.setNotifier((_kind, message) => notices.push(message));
  useSessionStore(pinia).capabilities = options.ai === false ? { ...CONFIG_OK, aiAvailable: false } : CONFIG_OK;
  return store;
}

const fillRequests = () => requests.filter((entry) => entry.path === "/api/videos/A/jobs?kind=translate");

beforeEach(() => {
  setCaptionsApiLoader(async () => undefined);
  pinia = createPinia();
  requests = [];
  notices = [];
  window.localStorage.clear();
  useToast().clear();
});

afterEach(() => {
  setCaptionsApiLoader(null);
  document.body.innerHTML = "";
});

describe("missingTranslationSegments", () => {
  it("matches the server rule", () => {
    const segment = (id: string, start: number, source: string, translated = "") =>
      ({ id, startMs: start, endMs: start + 1000, sourceText: source, translatedText: translated, speaker: null });
    const cue = (start: number, text: string, ids: string[]) =>
      ({ id: `c${start}`, startMs: start, endMs: start + 500, text, sourceSegmentIds: ids, sourceWordRanges: [] });
    const missing = missingTranslationSegments([
      segment("1", 0, "translated", "有"),
      segment("2", 1000, "named by a cue"),
      segment("3", 2000, "under an unlinked cue"),
      segment("4", 3000, "   "),
      segment("5", 4000, "missing", "  "),
      segment("6", 5000, "blank cue only"),
    ], [cue(1000, "譯", ["2"]), cue(2200, "獨立", []), cue(5000, " ", ["6"])]);
    expect(missing.map((item) => item.id)).toEqual(["5", "6"]);
  });

  it("remembers the revision an automatic fill started from", () => {
    markAutoTranslateAttempt(window.localStorage, "A", 7);
    expect(window.localStorage.getItem(`${AUTO_TRANSLATE_MARKER_PREFIX}A`)).toBe("7");
    expect(autoTranslateAttempted(window.localStorage, "A", 7)).toBe(true);
    expect(autoTranslateAttempted(window.localStorage, "A", 8)).toBe(false);
    expect(autoTranslateAttempted(window.localStorage, "B", 7)).toBe(false);
  });
});

describe("automatic fill on opening a video", () => {
  it("waits for late configuration and fills only the video still open", async () => {
    const store = setup();
    let resolveConfig!: (config: AppConfigInfo) => void;
    const config = new Promise<AppConfigInfo>((resolve) => { resolveConfig = resolve; });
    const session = useSessionStore(pinia);
    await session.load({
      ...createWorkspaceClient(),
      getSession: async () => ({ authenticated: true, email: "owner@vidora.test", displayName: null, authEnabled: true, adminRole: false }),
      getConfig: () => config,
    }, { waitForCapabilities: false });
    store.attach(detailFor());
    await flushPromises();
    expect(fillRequests()).toHaveLength(0);
    store.attach(detailFor({ id: "B" }));
    await flushPromises();
    resolveConfig(CONFIG_OK);
    await flushPromises();
    expect(requests.filter((entry) => entry.path.endsWith("/jobs?kind=translate")).map((entry) => entry.path))
      .toEqual(["/api/videos/B/jobs?kind=translate"]);
  });

  it("queues one missing-scope translate job per subtitle revision", async () => {
    const store = setup();
    store.attach(detailFor());
    await flushPromises();
    expect(store.missingTranslationCount).toBe(2);
    expect(fillRequests()).toHaveLength(1);
    expect(fillRequests()[0].body).toEqual({ scope: "missing" });
    expect(autoTranslateAttempted(window.localStorage, "A", 7)).toBe(true);
    expect(notices).toContain("偵測到 2 段字幕尚未翻譯，已在背景自動補翻。");

    store.attach(detailFor());
    await flushPromises();
    expect(fillRequests()).toHaveLength(1);

    store.attach(detailFor({ current_subtitle_revision: 8 }));
    await flushPromises();
    expect(fillRequests()).toHaveLength(2);
  });

  it("says so through the shared toast when no notifier is wired", async () => {
    const store = setup();
    store.setNotifier(null);
    store.attach(detailFor());
    await flushPromises();
    expect(useToast().toasts.value.map((item) => item.message))
      .toContain("偵測到 2 段字幕尚未翻譯，已在背景自動補翻。");
  });

  it.each([
    ["the chat AI is not configured", { ai: false }, {}],
    ["the video has no media", {}, { has_media: false, media_key: null }],
    ["a job is already running", { latest: job("running") }, {}],
    ["the latest job was cancelled", { latest: job("cancelled") }, {}],
    ["nothing is missing", {}, { segments: SEGMENTS.slice(0, 1) }],
  ])("stays away when %s", async (_label, options, overrides) => {
    const store = setup(options);
    store.attach(detailFor(overrides));
    await flushPromises();
    expect(fillRequests()).toHaveLength(0);
    expect(notices).toEqual([]);
  });

  it("does not mark a revision it never tried", async () => {
    const store = setup({ latest: job("queued") });
    store.attach(detailFor());
    await flushPromises();
    expect(autoTranslateAttempted(window.localStorage, "A", 7)).toBe(false);
  });
});

describe("manual 補翻缺漏", () => {
  it("ignores the per-revision marker and a cancelled job", async () => {
    markAutoTranslateAttempt(window.localStorage, "A", 7);
    const store = setup({ latest: job("cancelled") });
    store.attach(detailFor());
    await flushPromises();
    expect(fillRequests()).toHaveLength(0);
    await expect(store.autoFillMissingTranslations({ manual: true })).resolves.toBe(true);
    expect(fillRequests()).toHaveLength(1);
    expect(notices).toEqual([]);
  });

  it("reports a running job instead of queueing another", async () => {
    const store = setup({ latest: job("running") });
    store.attach(detailFor());
    await flushPromises();
    await expect(store.autoFillMissingTranslations({ manual: true }))
      .rejects.toThrow("影片正在背景處理，請完成後再補翻缺漏。");
    expect(fillRequests()).toHaveLength(0);
  });

  it("the editor shows the count and starts the fill", async () => {
    markAutoTranslateAttempt(window.localStorage, "A", 7);
    const store = setup();
    store.attach(detailFor());
    useLibraryStore(pinia).currentVideo = detailFor();
    const wrapper = mount(SubtitleEditor, {
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();
    const button = wrapper.get("[data-testid='fill-missing-translations']");
    expect(button.text()).toBe("補翻缺漏（2 段）");
    await button.trigger("click");
    await flushPromises();
    expect(fillRequests()).toHaveLength(1);
    expect(useToast().toasts.value.map((item) => item.message))
      .toContain("已在背景補翻 2 段尚未翻譯的字幕；既有譯文保持不變");
    wrapper.unmount();
  });

  it("the editor hides the button when every segment is translated", async () => {
    const store = setup();
    store.attach(detailFor({ segments: SEGMENTS.slice(0, 1) }));
    useLibraryStore(pinia).currentVideo = detailFor({ segments: SEGMENTS.slice(0, 1) });
    const wrapper = mount(SubtitleEditor, {
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();
    expect(wrapper.find("[data-testid='fill-missing-translations']").exists()).toBe(false);
    wrapper.unmount();
  });
});
