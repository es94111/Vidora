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

    // No cue editor is open — the merge buttons live on the rows themselves.
    const mergeNext = wrapper.findAll("button").find((button) => button.text() === "合併下一段");
    expect(mergeNext).toBeTruthy();
    await mergeNext?.trigger("click");
    await flushPromises();

    // The failure is visible (never silent) even with no editor open.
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
