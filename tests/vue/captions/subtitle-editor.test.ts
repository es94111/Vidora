/**
 * SubtitleEditor batch flows — E01/E03/E04/E06/E07 jsdom coverage.
 *
 * E03: preview and apply send byte-identical operation payloads (the replace
 * runs server-side so the two can never diverge), an invalid regex errors with
 * nothing written, the literal `\N` clean-up is never a regex (E08) and the
 * limit only ships when > 0.
 * E01: empty/invalid cue times never save (the validation copy is the
 * legacy「請輸入有效的譯文起訖時間（秒）。」).
 * E04/E07: revision list + read-only compare copy; loaded revision content is
 * comparison data only and never becomes the save base (X12).
 * E06: 422 keeps the input with the server message, 500/斷線 offer 重試 and
 * never claim success.
 */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import "../../../frontend/src/captions";
import BatchEditDialog from "@/features/captions/BatchEditDialog.vue";
import RevisionDialog from "@/features/captions/RevisionDialog.vue";
import { setCaptionsApiLoader } from "@/features/captions/captionsApi";
import {
  CUE_TIME_INVALID,
  CUE_SPLIT_TIME_INVALID,
  buildBatchOperations,
  compileBatchPattern,
  emptyBatchForm,
  translationSplitIndex,
  validateCueTime,
  validateSplitAt,
  canSplitCue,
  revisionCompareTitle,
  REVISION_COMPARE_HINT,
  BATCH_REQUIRED_MESSAGE,
} from "@/features/captions/subtitleEditor";
import { useCaptionsStore } from "@/stores/captions";
import { useLibraryStore } from "@/stores/library";
import { decodeVideoDetail, type TranslationCueInfo, type VideoDetailInfo } from "@/api/types";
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

interface MountedBatch {
  wrapper: ReturnType<typeof mount>;
  store: ReturnType<typeof useCaptionsStore>;
  client: ReturnType<typeof fakeClient>["client"];
}

async function mountBatch(overrides: Record<string, unknown> = {}): Promise<MountedBatch> {
  const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
  const client = { ...fake.client, ...overrides } as typeof fake.client;
  const store = useCaptionsStore(pinia);
  store.setClient(client);
  store.attach(detailFor());
  const wrapper = mount(BatchEditDialog, {
    props: { open: true },
    attachTo: document.body,
    global: { plugins: [pinia], stubs: { teleport: true } },
  });
  await flushPromises();
  requests = [];
  return { wrapper, store, client };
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

describe("批次搜尋替換（E03）", () => {
  it("preview and apply send identical operations (預覽與套用一致)", async () => {
    const { wrapper } = await mountBatch();
    await wrapper.get("#batchFind").setValue("Vidora");
    await wrapper.get("#batchReplace").setValue("維多拉");
    await wrapper.get("#batchLimit").setValue("5");
    await wrapper.get("#batchCaseSensitive").setValue(true);
    await wrapper.get("[data-testid='preview-batch']").trigger("click");
    await flushPromises();
    await wrapper.get("form").trigger("submit");
    await flushPromises();

    const preview = requests.find((entry) => entry.path.endsWith("/subtitles/preview"));
    const applied = requests.find((entry) => entry.path.endsWith("/subtitles") && entry.method === "PUT");
    expect(preview).toBeTruthy();
    expect(applied).toBeTruthy();
    expect((applied?.body as { operations: unknown }).operations)
      .toEqual((preview?.body as { operations: unknown }).operations);
    const operation = (preview?.body as { operations: Array<Record<string, unknown>> }).operations[0];
    expect(operation).toEqual({
      type: "replace",
      find: "Vidora",
      replace: "維多拉",
      field: "both",
      caseSensitive: true,
      regex: false,
      limit: 5,
    });
    // Both carry the editor's base revision verbatim (X12/E02).
    expect((preview?.body as { baseRevision: number }).baseRevision).toBe(7);
    expect((applied?.body as { baseRevision: number }).baseRevision).toBe(7);
  });

  it("an invalid regex errors and never writes (E03 非法 regex 不寫入)", async () => {
    // The pure gate rejects the pattern before anything can be sent.
    expect(compileBatchPattern("(", true)).toHaveProperty("error");
    expect(compileBatchPattern("a+", true)).toHaveProperty("pattern");
    expect(compileBatchPattern("plain", false)).toEqual({ pattern: null });
    const { wrapper } = await mountBatch();
    await wrapper.get("#batchFind").setValue("(unclosed");
    await wrapper.get("#batchRegex").setValue(true);
    await wrapper.get("[data-testid='preview-batch']").trigger("click");
    await flushPromises();
    expect(wrapper.get("[data-testid='batch-edit-status']").text()).toContain("正規表示式錯誤");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    // No request at all: preview AND apply are gated by the same check.
    expect(requests.length).toBe(0);
  });

  it("the \\N clean-up is a literal op (never regex) and limit 0 is omitted", async () => {
    const operations = buildBatchOperations({
      ...emptyBatchForm(),
      stripLineBreaks: true,
    });
    expect(operations).toEqual([
      { type: "replace", find: "\\N", replace: "", field: "both", caseSensitive: true },
    ]);
    expect(Object.keys(operations[0])).not.toContain("regex"); // E08 literal rule
    const withLimit = buildBatchOperations({ ...emptyBatchForm(), find: "a", limit: "10" });
    expect((withLimit[0] as { limit?: number }).limit).toBe(10);
    const noLimit = buildBatchOperations({ ...emptyBatchForm(), find: "a", limit: "0" });
    expect(Object.keys(noLimit[0])).not.toContain("limit");
  });

  it("an empty search without the literal toggle shows the legacy hint (E03)", async () => {
    const { wrapper } = await mountBatch();
    await wrapper.get("[data-testid='preview-batch']").trigger("click");
    await flushPromises();
    expect(wrapper.get("[data-testid='batch-edit-status']").text()).toBe(BATCH_REQUIRED_MESSAGE);
    expect(requests.length).toBe(0);
  });

  it("Enter in the search field previews (legacy keydown)", async () => {
    const { wrapper } = await mountBatch();
    await wrapper.get("#batchFind").setValue("Vidora");
    await wrapper.get("#batchFind").trigger("keydown", { key: "Enter" });
    await flushPromises();
    expect(requests.some((entry) => entry.path.endsWith("/subtitles/preview"))).toBe(true);
  });

  it("the preview list keeps the legacy row copy (空字幕 fixture)", async () => {
    const { wrapper } = await mountBatch({
      previewSubtitles: async (videoId: string, body: unknown) => {
        requests.push({ path: `/api/videos/${videoId}/subtitles/preview`, method: "POST", body });
        return {
          segments: [
            { id: "s1", startMs: 0, endMs: 1000, sourceText: "Welcome to Vidora", translatedText: "歡迎使用 Vidora", speaker: null },
            { id: "s2", startMs: 1000, endMs: 2000, sourceText: "", translatedText: "", speaker: null },
          ],
          summary: "已取代 2 處",
          conflict: false,
          revision: 7,
          changes: [],
        };
      },
    });
    await wrapper.get("#batchFind").setValue("Vidora");
    await wrapper.get("[data-testid='preview-batch']").trigger("click");
    await flushPromises();
    const rows = wrapper.findAll(".batch-preview-row");
    expect(rows).toHaveLength(2);
    expect(rows[0].text()).toContain("00:00:00");
    expect(rows[0].text()).toContain("Welcome to Vidora / 歡迎使用 Vidora");
    expect(rows[1].text()).toContain("（空白字幕）");
    expect(wrapper.get("[data-testid='batch-edit-status']").text()).toBe("預覽完成：已取代 2 處");
  });
});

describe("失敗恢復（E06）", () => {
  it("422 keeps the input and shows the server validation message", async () => {
    const { wrapper } = await mountBatch({
      putSubtitles: async () => Promise.reject(httpFailure(422, "取代次數超過上限")),
    });
    await wrapper.get("#batchFind").setValue("Vidora");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(wrapper.get("[data-testid='batch-edit-status']").text()).toBe("取代次數超過上限");
    expect((wrapper.get("#batchFind").element as HTMLInputElement).value).toBe("Vidora");
    expect((wrapper.get("#batchReplace").element as HTMLInputElement).value).toBe("");
  });

  it("500 / 斷線 offer 重試 and never claim success", async () => {
    const { wrapper } = await mountBatch({
      putSubtitles: async () => Promise.reject(httpFailure(500, "Request failed (500)")),
    });
    await wrapper.get("#batchFind").setValue("Vidora");
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(wrapper.find("[data-testid='save-conflict-bar']").exists()).toBe(true);
    expect(wrapper.find("[data-testid='conflict-retry']").exists()).toBe(true);
    expect(wrapper.find("[data-testid='conflict-reload']").exists()).toBe(false);
    expect(wrapper.get("[data-testid='batch-edit-status']").text()).not.toContain("已建立修訂");
  });
});

describe("修訂比較／比較資料與 base 分離（E04, E07）", () => {
  it("renders the revision list with the legacy labels and read-only hint", async () => {
    const fake = fakeClient();
    const client = {
      ...fake.client,
      listSubtitleRevisions: async () => {
        requests.push({ path: "/api/videos/A/subtitle-revisions", method: "GET", body: null });
        return {
          revisions: [
            { id: "rev-6", revision: 6, kind: "edit", reason: "edit", segmentCount: 6, createdAt: "2026-11-01T00:00:00Z" },
          ],
          currentRevision: 7,
        };
      },
      getSubtitleRevision: async () => {
        requests.push({ path: "/api/videos/A/subtitle-revisions/rev-6", method: "GET", body: null });
        return {
          id: "rev-6",
          revision: 6,
          kind: "edit",
          reason: "edit",
          segmentCount: 1,
          createdAt: "2026-11-01T00:00:00Z",
          segments: [{ id: "old-1", startMs: 0, endMs: 500, sourceText: "舊內容", translatedText: "", speaker: null }],
        };
      },
    } as typeof fake.client;
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    store.attach(detailFor());
    const wrapper = mount(RevisionDialog, {
      props: { open: true, mode: "list" },
      attachTo: document.body,
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();
    expect(wrapper.get("[data-testid='revision-current']").text()).toContain("目前修訂 r7，共保留 1 個版本");
    const row = wrapper.get("[data-testid='revision-list'] .job-row");
    expect(row.text()).toContain("r6 · 手動修改前"); // revisionLabel(reason wins)
    await row.get("button").trigger("click");
    await flushPromises();
    // Read-only comparison content with the legacy hint (E07 data is view-only).
    expect(wrapper.get("[data-testid='revision-status']").text()).toBe(REVISION_COMPARE_HINT);
    expect(wrapper.get("[data-testid='revision-detail']").text()).toContain("舊內容");
    // E07: viewing history never moves the editable base.
    expect(store.baseRevision).toBe(7);
    expect(revisionCompareTitle({ revision: 6, reason: "edit" })).toBe("r6 · 手動修改前（唯讀）");
    wrapper.unmount();
  });
});

describe("dirty guard（E05）", () => {
  it("a dirty draft arms the library guard; only confirmed discard clears it", async () => {
    const library = useLibraryStore(pinia);
    const { wrapper, store } = await mountBatch();
    expect(library.guardActive()).toBe(false);
    await wrapper.get("#batchFind").setValue("Vidora");
    // The probe arms: switching videos/deleting now asks first (E05)…
    expect(library.guardActive()).toBe(true);

    // …and a declined switch keeps both the draft and the open video.
    let confirmations = 0;
    library.setConfirm(() => {
      confirmations += 1;
      return false;
    });
    await expect(library.openVideo("B")).resolves.toBeUndefined();
    expect(confirmations).toBe(1); // 確認捨棄才清除 — declined means kept
    expect((wrapper.get("#batchFind").element as HTMLInputElement).value).toBe("Vidora");
    expect(library.guardActive()).toBe(true);

    // An explicit discard (confirmed) clears the draft and disarms the guard.
    const exposed = wrapper.vm as unknown as { discardDraft: () => void };
    exposed.discardDraft();
    await flushPromises();
    expect((wrapper.get("#batchFind").element as HTMLInputElement).value).toBe("");
    expect(library.guardActive()).toBe(false);
    expect(store.baseRevision).toBe(7);
    library.setConfirm((message) => window.confirm(message));
  });
});

describe("cue 編輯驗證（E01）", () => {
  it("rejects empty/invalid times and out-of-range split boundaries with the legacy copy", () => {
    expect(validateCueTime(NaN, 1000)).toBe(CUE_TIME_INVALID);
    expect(validateCueTime(1000, 1000)).toBe(CUE_TIME_INVALID);
    expect(validateCueTime(2000, 1000)).toBe(CUE_TIME_INVALID);
    expect(validateCueTime(1000, 2000)).toBeNull();
    expect(validateSplitAt(1000, 2000, 1000)).toBe(CUE_SPLIT_TIME_INVALID);
    expect(validateSplitAt(1000, 2000, 2000)).toBe(CUE_SPLIT_TIME_INVALID);
    expect(validateSplitAt(1000, 2000, 1500)).toBeNull();
  });

  it("split/merge eligibility and the punctuation-first split index (E04)", () => {
    const cue: TranslationCueInfo = {
      id: "c", startMs: 0, endMs: 100, text: "一二", sourceSegmentIds: ["s"], sourceWordRanges: [],
    };
    expect(canSplitCue(cue)).toBe(true);
    expect(canSplitCue({ ...cue, sourceSegmentIds: ["s", "s2"] })).toBe(false);
    expect(canSplitCue({ ...cue, endMs: 1 })).toBe(false);
    // The split point prefers punctuation near the middle (app.ts:2891-2904).
    expect(translationSplitIndex("前半段，後半段")).toBe(4);
    expect("前半段，後半段".slice(0, translationSplitIndex("前半段，後半段"))).toBe("前半段，");
  });

  it("keeps cue row keys stable across edits (G11/E04)", async () => {
    // The store replaces cue arrays immutably; row identity is the cue id.
    const { store } = await mountBatch();
    const ids = store.translationCues.map((cue) => cue.id);
    expect(ids).toEqual(fixtures.translationCues.map((cue) => cue.id));
    store.setTranslationCues([...store.translationCues], 8);
    expect(store.translationCues.map((cue) => cue.id)).toEqual(ids);
    expect(store.baseRevision).toBe(8);
  });
});
