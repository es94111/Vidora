/**
 * ChaptersPanel — C12/C14 + the generation state machine jsdom coverage.
 *
 * C12: opening the panel only GETs `/chapters` (+ the job resume read) — the
 * AI generate endpoint is NEVER called by mounting/opening; generation is an
 * explicit action behind the「成功前保留現有內容」confirmation and a
 * failed/cancelled job keeps the previous chapters.
 * C14: `needs_update` renders the legacy staleness line and a manual save
 * never erases the marker (it is server state).
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import ChaptersPanel from "@/features/chapters/ChaptersPanel.vue";
import { useCaptionsStore } from "@/stores/captions";
import { useChaptersStore } from "@/stores/chapters";
import { useSessionStore } from "@/stores/session";
import { CHAPTER_JOB_COPY, CHAPTER_PANEL_COPY, CHAPTER_SAVE_COPY } from "@/features/chapters/chapterDraft";
import { decodeVideoDetail, type ChapterInfo, type VideoDetailInfo } from "@/api/types";
import fixtures from "../captions/fixtures/subtitle-fixtures.json";
import { fakeClient, httpFailure, type RecordedRequest } from "../captions/helpers";
import { deferred } from "../player/helpers";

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

const cancelledJob = {
  id: "job-1",
  kind: "chapters",
  status: "cancelled",
  videoId: "A",
  videoTitle: null,
  step: null,
  progress: 0,
  attempt: 0,
  error: null,
  createdAt: "2026-11-10T00:00:00Z",
  startedAt: null,
  finishedAt: null,
  resultAssetId: null,
  checkpoint: null,
};

const chaptersPayload: ChapterInfo = {
  revision: 1,
  videoId: "A",
  enabled: true,
  needsUpdate: false,
  chapters: [
    { id: "ch-1", title: "開場", points: ["重點一"], startMs: 0, endMs: 30_000 },
    { id: "ch-2", title: "結語", points: [], startMs: 30_000, endMs: 60_000 },
  ],
};

async function mountPanel(overrides: Record<string, unknown> = {}): Promise<{
  wrapper: ReturnType<typeof mount>;
  store: ReturnType<typeof useChaptersStore>;
  session: ReturnType<typeof useSessionStore>;
}> {
  const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
  const client = {
    ...fake.client,
    getChapters: async () => {
      requests.push({ path: "/api/videos/A/chapters", method: "GET", body: null });
      return overrides.chapters ?? chaptersPayload;
    },
    ...overrides,
  } as unknown as typeof fake.client;
  const store = useChaptersStore(pinia);
  store.setClient(client as Parameters<typeof store.setClient>[0]);
  store.attach({ id: "A" });
  const captions = useCaptionsStore(pinia);
  captions.setClient(fake.client);
  captions.attach(detailFor());
  const session = useSessionStore(pinia);
  const wrapper = mount(ChaptersPanel, {
    attachTo: document.body,
    global: { plugins: [pinia], stubs: { teleport: true } },
  });
  await flushPromises();
  await flushPromises();
  requests = [];
  return { wrapper, store, session };
}

beforeEach(() => {
  pinia = createPinia();
  requests = [];
  window.localStorage.clear();
});

afterEach(() => {
  document.body.innerHTML = "";
});

describe("C12 — 開面板只讀取、生成需明確觸發", () => {
  it("mounting only GETs chapters — the generate endpoint never fires", async () => {
    const { wrapper } = await mountPanel();
    const methods = requests.map((entry) => `${entry.method} ${entry.path}`);
    expect(methods.filter((path) => path.includes("/chapters/generate"))).toHaveLength(0);
    expect(wrapper.find("[data-testid='chapters-panel']").exists()).toBe(true);
    expect(wrapper.text()).toContain("開場");
  });

  it("resumes a job when the panel opens during the player's chapter read", async () => {
    const response = deferred<ChapterInfo>();
    const getChapters = vi.fn(() => response.promise);
    const listJobs = vi.fn(async () => []);
    const { client } = fakeClient({ onRequest: (entry) => requests.push(entry) });
    const store = useChaptersStore(pinia);
    store.setClient({ ...client, getChapters, listJobs });
    store.attach({ id: "A" });

    const timelineRead = store.load(false);
    await store.load();
    expect(getChapters).toHaveBeenCalledExactlyOnceWith("A");
    response.resolve(chaptersPayload);
    await timelineRead;

    expect(listJobs).toHaveBeenCalledExactlyOnceWith(false);
    expect(store.chapters).toEqual(chaptersPayload.chapters);
  });

  it("the generate button needs subtitles + the AI key (canGenerate, C12)", async () => {
    const { wrapper, session } = await mountPanel();
    const generate = wrapper.get("[data-chapter-action='generate']");
    expect(generate.attributes("disabled")).toBeDefined();
    expect(wrapper.text()).toContain(CHAPTER_PANEL_COPY.needsPreparation);
    session.capabilities = {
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
    await flushPromises();
    expect(wrapper.get("[data-chapter-action='generate']").attributes("disabled")).toBeUndefined();
  });

  it("regenerate asks first and only the confirmation posts (成功前保留現有內容)", async () => {
    const { wrapper, session } = await mountPanel({
      generateChapters: async (videoId: string, input: unknown) => {
        requests.push({ path: `/api/videos/${videoId}/chapters/generate`, method: "POST", body: input });
        return { job: null };
      },
    });
    session.capabilities = {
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
    await flushPromises();
    await wrapper.get("[data-chapter-action='generate']").trigger("click");
    // The confirmation copy is the legacy one (chapters.ts:228).
    expect(wrapper.get("[data-testid='chapters-confirm']").text()).toContain(CHAPTER_PANEL_COPY.regenerateConfirm);
    expect(requests.filter((entry) => entry.path.endsWith("/generate"))).toHaveLength(0);
    await wrapper.get("[data-chapter-action='confirm-generate']").trigger("click");
    await flushPromises();
    const generate = requests.find((entry) => entry.path.endsWith("/generate"));
    expect(generate).toBeTruthy();
    expect((generate?.body as { overwriteConfirmed: boolean }).overwriteConfirmed).toBe(true);
    // 保留現有小節 cancels without any request.
    await wrapper.get("[data-chapter-action='generate']").trigger("click");
    await wrapper.get("[data-chapter-action='keep']").trigger("click");
    await flushPromises();
    expect(requests.filter((entry) => entry.path.endsWith("/generate"))).toHaveLength(1);
  });

  it("a failed generation keeps the old chapters (C12)", async () => {
    const { store, session } = await mountPanel();
    session.capabilities = {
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
    store.setClient({
      ...fakeClient().client,
      generateChapters: () => Promise.reject(httpFailure(500, "AI 服務不可用")),
      getChapters: () => Promise.resolve(chaptersPayload),
    } as Parameters<typeof store.setClient>[0]);
    await store.generate(false);
    expect(store.notice).toBe(CHAPTER_SAVE_COPY.generateFailed("AI 服務不可用"));
    // Success never landed: the previous chapters stay on screen.
    expect(store.chapters.map((item) => item.title)).toEqual(["開場", "結語"]);
  });

  it("a cancelled job reports the legacy copy and keeps the chapters", async () => {
    const { store } = await mountPanel({
      listJobs: async () => {
        requests.push({ path: "/api/jobs", method: "GET", body: null });
        return [cancelledJob];
      },
    });
    store.job = cancelledJob;
    // The poll sees the cancelled job and reloads — old content is preserved
    // until (and unless) a fresh GET replaces it (C12).
    await store.poll();
    await flushPromises();
    expect(store.notice).toBe(CHAPTER_JOB_COPY.cancelled);
    expect(store.chapters.map((item) => item.title)).toEqual(["開場", "結語"]);
  });
});

describe("C14 — 過期標記（needs_update）", () => {
  it("renders the staleness line and a manual save never erases it", async () => {
    const { wrapper, store } = await mountPanel({
      chapters: { ...chaptersPayload, needsUpdate: true },
    });
    expect(wrapper.get("[data-testid='chapters-stale']").text()).toBe(CHAPTER_PANEL_COPY.stale);

    // A manual edit succeeds — but the server still reports the staleness
    // (人工編修不抹除標記) and the marker stays on screen.
    store.setClient({
      ...fakeClient().client,
      saveChapters: () => Promise.resolve({ ...chaptersPayload, revision: 2, needsUpdate: true }),
    } as Parameters<typeof store.setClient>[0]);
    await store.save(store.chapters);
    await flushPromises();
    expect(store.needsUpdate).toBe(true);
    expect(wrapper.get("[data-testid='chapters-stale']").text()).toBe(CHAPTER_PANEL_COPY.stale);
  });
});
