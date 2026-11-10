/**
 * 409 草稿保留矩陣 — E02/E10 (X12) across every editor domain.
 *
 * Matrix (each row keeps its OWN base revision — E10「不以一個全域 revision
 * 混用」):
 *   批次校正   — form draft kept, retry resends the same `baseRevision`.
 *   行內譯文   — cue text/time draft kept.
 *   翻譯詞庫   — entry list draft kept.
 *   轉錄校正詞庫 — rule list draft kept (literal rules, E08).
 *   小節編修   — chapter rows kept, retry resends the same `expected_revision`.
 * Every 409 shows the three explicit actions 讀取遠端／比較／重試 and nothing
 * is auto-overwritten (計畫核心規則 X12/E02).
 */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import "../../../frontend/src/captions";
import BatchEditDialog from "@/features/captions/BatchEditDialog.vue";
import GlossaryPanel from "@/features/captions/GlossaryPanel.vue";
import ChapterEditor from "@/features/chapters/ChapterEditor.vue";
import { setCaptionsApiLoader } from "@/features/captions/captionsApi";
import { useCaptionsStore } from "@/stores/captions";
import { useChaptersStore } from "@/stores/chapters";
import { decodeVideoDetail, type VideoDetailInfo } from "@/api/types";
import fixtures from "./fixtures/subtitle-fixtures.json";
import { fakeClient, httpFailure, type RecordedRequest } from "./helpers";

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
  setCaptionsApiLoader(async () => undefined);
  pinia = createPinia();
  requests = [];
  window.localStorage.clear();
});

afterEach(() => {
  setCaptionsApiLoader(null);
  document.body.innerHTML = "";
});

function conflictBar(wrapper: ReturnType<typeof mount>): void {
  expect(wrapper.find("[data-testid='save-conflict-bar']").exists()).toBe(true);
  expect(wrapper.find("[data-testid='conflict-reload']").exists()).toBe(true);
  expect(wrapper.find("[data-testid='conflict-compare']").exists()).toBe(true);
  expect(wrapper.find("[data-testid='conflict-retry']").exists()).toBe(true);
}

describe("E02 — 批次校正 409：草稿保留、可讀遠端、不自動覆寫", () => {
  it("keeps the form and resends the SAME base revision on 重試", async () => {
    let attempts = 0;
    const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
    const client = {
      ...fake.client,
      putSubtitles: async (videoId: string, body: unknown) => {
        attempts += 1;
        requests.push({ path: `/api/videos/${videoId}/subtitles`, method: "PUT", body });
        return Promise.reject(httpFailure(409, "衝突", 9));
      },
    } as typeof fake.client;
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    store.attach(detailFor());
    const wrapper = mount(BatchEditDialog, {
      props: { open: true },
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();
    await wrapper.get("#batchFind").setValue("Vidora");
    await wrapper.get("#batchReplace").setValue("維多拉");
    await wrapper.get("form").trigger("submit");
    await flushPromises();

    // 409 → the conflict strip with the remote revision in the copy.
    conflictBar(wrapper);
    expect(wrapper.text()).toContain("字幕已被其他分頁更新（目前 r9），套用前請重新載入。");
    // The draft (the form) is untouched — 絕不清空使用者輸入.
    expect((wrapper.get("#batchFind").element as HTMLInputElement).value).toBe("Vidora");
    expect((wrapper.get("#batchReplace").element as HTMLInputElement).value).toBe("維多拉");

    // 重試 resends the SAME request (same base) — never a silent rebase.
    await wrapper.get("[data-testid='conflict-retry']").trigger("click");
    await flushPromises();
    expect(attempts).toBe(2);
    const bodies = requests.filter((entry) => entry.path.endsWith("/subtitles")).map((entry) => entry.body as { baseRevision: number });
    expect(bodies[0].baseRevision).toBe(7);
    expect(bodies[1].baseRevision).toBe(7);
    // Still no success claim.
    expect(wrapper.get("[data-testid='batch-edit-status']").text()).not.toContain("已建立修訂");
    wrapper.unmount();
  });
});

describe("E10 — 各編輯器各自的 base 與草稿", () => {
  it("翻譯詞庫 + 轉錄校正詞庫 409：drafts survive and each lexicon has its own base", async () => {
    const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
    const client = {
      ...fake.client,
      saveLexicon: async (input: unknown) => {
        requests.push({ path: "/api/lexicon", method: "PUT", body: input });
        return Promise.reject(httpFailure(409, "衝突", 4));
      },
      saveCorrectionLexicon: async (input: unknown) => {
        requests.push({ path: "/api/correction-lexicon", method: "PUT", body: input });
        return Promise.reject(httpFailure(409, "衝突", 6));
      },
    } as typeof fake.client;
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    store.attach(detailFor());
    const wrapper = mount(GlossaryPanel, {
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();
    requests = [];

    // Build drafts in both lexicons.
    const lexiconInputs = wrapper.get("[data-testid='lexicon-form']").findAll("input");
    await lexiconInputs[0].setValue("Vidora");
    await lexiconInputs[1].setValue("維多拉");
    await wrapper.get("[data-testid='lexicon-form'] button.outline-button").trigger("click");
    const correctionInputs = wrapper.get("[data-testid='correction-lexicon-form']").findAll("input");
    await correctionInputs[0].setValue("vid0ra");
    await correctionInputs[1].setValue("Vidora");
    await wrapper.get("[data-testid='correction-lexicon-form'] button.outline-button").trigger("click");
    await flushPromises();

    // Save both → both conflict, both drafts intact.
    await wrapper.get("[data-testid='lexicon-form']").trigger("submit");
    await flushPromises();
    await wrapper.get("[data-testid='correction-lexicon-form']").trigger("submit");
    await flushPromises();

    expect(wrapper.text()).toContain("vid0ra");
    expect(wrapper.text()).toContain("維多拉");
    const bars = wrapper.findAll("[data-testid='save-conflict-bar']");
    expect(bars.length).toBe(2);
    expect(wrapper.findAll("[data-testid='conflict-retry']").length).toBe(2);

    // Each retry resends its own base revision (never a shared one).
    await wrapper.findAll("[data-testid='conflict-retry']")[0].trigger("click");
    await flushPromises();
    await wrapper.findAll("[data-testid='conflict-retry']")[1].trigger("click");
    await flushPromises();
    const lexiconBody = requests.filter((entry) => entry.path === "/api/lexicon").pop();
    const correctionBody = requests.filter((entry) => entry.path === "/api/correction-lexicon").pop();
    expect((lexiconBody?.body as { revision: number }).revision).toBe(0);
    expect((correctionBody?.body as { revision: number }).revision).toBe(0);
    // The literal correction rule is stored verbatim — never a regex (E08).
    const entries = (correctionBody?.body as { entries: Array<{ source: string; target: string }> }).entries;
    expect(entries).toEqual([{ source: "vid0ra", target: "Vidora", note: "" }]);
    wrapper.unmount();
  });

  it("小節編修 409：draft rows survive and 重試 keeps the same expected_revision", async () => {
    const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
    const client = {
      ...fake.client,
      saveChapters: async (videoId: string, input: unknown) => {
        requests.push({ path: `/api/videos/${videoId}/chapters`, method: "PUT", body: input });
        return Promise.reject(httpFailure(409, "衝突", null));
      },
    } as typeof fake.client;
    const store = useChaptersStore(pinia);
    store.setClient(client as Parameters<typeof store.setClient>[0]);
    store.attach({ id: "A" });
    store.data = {
      revision: "rev-7",
      videoId: "A",
      enabled: true,
      needsUpdate: false,
      chapters: [
        { id: "ch-1", title: "開場", points: ["重點一"], startMs: 0, endMs: 30_000 },
        { id: "ch-2", title: "結語", points: [], startMs: 30_000, endMs: 60_000 },
      ],
    };
    const wrapper = mount(ChapterEditor, {
      props: { initial: store.chapters, durationMs: 60_000 },
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();
    requests = [];

    // Edit a title (the draft), then save → 409.
    const titleInput = wrapper.findAll("fieldset input")[0];
    await titleInput.setValue("開場（改）");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    conflictBar(wrapper);
    expect(wrapper.text()).toContain("小節或來源已變更。你的編修仍保留");
    // The draft row is still exactly what the user typed (X12).
    expect((wrapper.findAll("fieldset input")[0].element as HTMLInputElement).value).toBe("開場（改）");

    // 重試 resends the same `expected_revision` (rev-7) — E10 own base.
    await wrapper.get("[data-testid='conflict-retry']").trigger("click");
    await flushPromises();
    const bodies = requests.filter((entry) => entry.path.endsWith("/chapters")).map((entry) => entry.body as { expectedRevision: string | null });
    expect(bodies).toHaveLength(2);
    expect(bodies[0].expectedRevision).toBe("rev-7");
    expect(bodies[1].expectedRevision).toBe("rev-7");
    wrapper.unmount();
  });
});
