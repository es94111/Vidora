/**
 * 統一譯法 — the one-click terminology consistency pass.
 *
 * The editor's footer action queues one background `unify_terms` job, which
 * reviews every translated unit against the glossary and the video's own
 * wording and rewrites only the inconsistent renderings as one subtitle
 * revision. Like the other AI actions it requires the AI key and never blocks
 * on the result.
 */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import "../../../frontend/src/captions";
import SubtitleEditor from "@/features/captions/SubtitleEditor.vue";
import { setCaptionsApiLoader } from "@/features/captions/captionsApi";
import { useCaptionsStore } from "@/stores/captions";
import { useLibraryStore } from "@/stores/library";
import { useSessionStore } from "@/stores/session";
import { useToast } from "@/composables/useToast";
import { decodeVideoDetail, type AppConfigInfo, type VideoDetailInfo } from "@/api/types";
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
  { id: 1, ordinal: 0, start_ms: 0, end_ms: 1000, source_text: "one benchmark", translated_text: "一次基準測試", word_timings: [] },
  { id: 2, ordinal: 1, start_ms: 1000, end_ms: 2000, source_text: "two benchmarks", translated_text: "兩次測試", word_timings: [] },
];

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
    segment_count: 2,
    folder_archived: false,
    playback: null,
    segments: SEGMENTS,
    translation_cues: [],
    settings: fixtures.settings,
    language: { mode: "auto", ids: [] },
  });
  if (!decoded) throw new Error("fixture decode failed");
  return decoded;
}

let pinia: Pinia;
let requests: RecordedRequest[];

function setup(options: { ai?: boolean } = {}): ReturnType<typeof useCaptionsStore> {
  const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
  const store = useCaptionsStore(pinia);
  store.setClient(fake.client);
  useSessionStore(pinia).capabilities = options.ai === false ? { ...CONFIG_OK, aiAvailable: false } : CONFIG_OK;
  return store;
}

const unifyRequests = (): RecordedRequest[] =>
  requests.filter((entry) => entry.path === "/api/videos/A/jobs?kind=unify_terms");

beforeEach(() => {
  setCaptionsApiLoader(async () => undefined);
  pinia = createPinia();
  requests = [];
  window.localStorage.clear();
  useToast().clear();
});

afterEach(() => {
  setCaptionsApiLoader(null);
  document.body.innerHTML = "";
});

describe("統一譯法", () => {
  it("the footer button queues one unify_terms job", async () => {
    const store = setup();
    store.attach(detailFor());
    useLibraryStore(pinia).currentVideo = detailFor();
    const wrapper = mount(SubtitleEditor, {
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();
    await wrapper.get("[data-testid='unify-terms-button']").trigger("click");
    await flushPromises();
    expect(unifyRequests()).toHaveLength(1);
    expect(unifyRequests()[0].body).toEqual({});
    expect(useToast().toasts.value.map((item) => item.message))
      .toContain("已在背景統一譯法；完成後字幕會自動更新，舊譯文會存為字幕修訂版本");
    wrapper.unmount();
  });

  it("requires the AI key before queueing", async () => {
    const store = setup({ ai: false });
    store.attach(detailFor());
    useLibraryStore(pinia).currentVideo = detailFor();
    const wrapper = mount(SubtitleEditor, {
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();
    await wrapper.get("[data-testid='unify-terms-button']").trigger("click");
    await flushPromises();
    expect(unifyRequests()).toHaveLength(0);
    expect(useToast().toasts.value.map((item) => item.message))
      .toContain("請先設定 AI 服務金鑰（VIDORA_CHAT_API_KEY 或 OPENAI_API_KEY）");
    wrapper.unmount();
  });
});
