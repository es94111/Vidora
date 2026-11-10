/**
 * LayoutPreview — C09 (智慧換行預覽／套用／還原) jsdom coverage.
 *
 * - 預覽 writes nothing; only 套用排版 posts to /apply (回復上一版 creates a
 *   new version through /restore).
 * - The preview is bound to its source/subtitle revision: a subtitle change
 *   drops the stale preview (過期預覽淘汰) and 套用 then answers
 *  「請先預覽字幕排版。」
 * - A layout whose `base_subtitle_revision`/`content_hash` no longer matches
 *   is discarded on load (過期 revision fixture).
 */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import { setCaptionsApiLoader } from "@/features/captions/captionsApi";
import LayoutPreview from "@/features/captions/LayoutPreview.vue";
import { useCaptionsStore } from "@/stores/captions";
import { decodeVideoDetail, type VideoDetailInfo } from "@/api/types";
import fixtures from "./fixtures/subtitle-fixtures.json";
import { fakeClient, type RecordedRequest } from "./helpers";

let pinia: Pinia;
let requests: RecordedRequest[];

const PREVIEW_RAW = { marker: "preview-raw", layouts: [] };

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
    translation_cues: fixtures.translationCues,
    settings: fixtures.settings,
    language: { mode: "auto", ids: [] },
  });
  if (!decoded) throw new Error("fixture decode failed");
  return decoded;
}

async function mountLayout(overrides: Record<string, unknown> = {}): Promise<{
  wrapper: ReturnType<typeof mount>;
  store: ReturnType<typeof useCaptionsStore>;
}> {
  const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
  const client = { ...fake.client, ...overrides } as typeof fake.client;
  const store = useCaptionsStore(pinia);
  store.setClient(client);
  store.attach(detailFor());
  const wrapper = mount(LayoutPreview, {
    props: { open: true },
    attachTo: document.body,
    global: { plugins: [pinia], stubs: { teleport: true } },
  });
  await flushPromises();
  requests = [];
  return { wrapper, store };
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

describe("C09 — 預覽不寫入、只有套用寫入", () => {
  it("preview posts the policy form and writes nothing; apply alone posts /apply", async () => {
    const { wrapper } = await mountLayout({
      previewSubtitleLayout: async (videoId: string, body: unknown) => {
        requests.push({ path: `/api/videos/${videoId}/subtitle-layouts/preview`, method: "POST", body });
        return { raw: PREVIEW_RAW, layout: { preview: null, active: null, layouts: [], currentRevision: 7, contentHash: "h-1", warnings: [], reasons: [], languageMode: "bilingual" } };
      },
      applySubtitleLayout: async (videoId: string, body: unknown) => {
        requests.push({ path: `/api/videos/${videoId}/subtitle-layouts/apply`, method: "POST", body });
        return { raw: { applied: true }, layout: { preview: null, active: null, layouts: [], currentRevision: 7, contentHash: "h-2", warnings: [], reasons: [], languageMode: "bilingual" } };
      },
    });
    await wrapper.get("button.outline-button").trigger("click"); // 預覽
    await flushPromises();

    const preview = requests.find((entry) => entry.path.endsWith("/preview"));
    expect(requests.filter((entry) => entry.path.endsWith("/apply"))).toHaveLength(0);
    // The client input keeps camelCase; the wire encoder owns the snake_case.
    expect((preview?.body as { policy: Record<string, unknown> }).policy).toEqual({
      maxWidth: 640,
      maxLines: 2,
      maxTotalLines: 4,
      keepManualBreaks: true,
      protectFormatTags: true,
    });
    expect((preview?.body as { languageMode: string }).languageMode).toBe("bilingual");
    expect((preview?.body as { baseSubtitleRevision: number }).baseSubtitleRevision).toBe(7);
    expect(wrapper.get("[data-testid='layout-status']").text()).toBe("預覽完成；確認後按「套用排版」。");

    // Apply replays the preview payload verbatim (app.ts:2205) and then the
    // layout state refreshes (loadLayouts) — 套用 is the ONLY write path.
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    const apply = requests.find((entry) => entry.path.endsWith("/apply"));
    expect((apply?.body as { layout: unknown }).layout).toBe(PREVIEW_RAW);
    expect(requests.some((entry) => entry.path.endsWith("/subtitle-layouts") && entry.method === "GET")).toBe(true);
    expect(wrapper.get("[data-testid='layout-status']").text()).toBe("已套用；字幕文字與時間軸未變更。");
  });

  it("a subtitle change expires the preview — 套用 then asks to preview first (C09)", async () => {
    const { wrapper, store } = await mountLayout({
      previewSubtitleLayout: async (videoId: string, body: unknown) => {
        requests.push({ path: `/api/videos/${videoId}/subtitle-layouts/preview`, method: "POST", body });
        return { raw: PREVIEW_RAW, layout: { preview: null, active: null, layouts: [], currentRevision: 7, contentHash: "h-1", warnings: [], reasons: [], languageMode: "bilingual" } };
      },
    });
    await wrapper.get("button.outline-button").trigger("click");
    await flushPromises();
    expect(store.layoutPreview).not.toBeNull();

    // A subtitle mutation (one new revision) invalidates the preview…
    store.applyBatchResult({ applied: true, segments: [], translationCues: null, summary: "s", revision: 8 });
    expect(store.layoutPreview).toBeNull();

    // …so apply cannot silently write the stale preview.
    await wrapper.get("form").trigger("submit");
    await flushPromises();
    expect(requests.filter((entry) => entry.path.endsWith("/apply"))).toHaveLength(0);
  });

  it("a source (video) change also drops the preview", async () => {
    const { store } = await mountLayout({
      previewSubtitleLayout: async () => ({
        raw: PREVIEW_RAW,
        layout: { preview: null, active: null, layouts: [], currentRevision: 7, contentHash: "h-1", warnings: [], reasons: [], languageMode: "bilingual" },
      }),
    });
    await store.previewLayout({ policy: { maxWidth: 640, maxLines: 2, maxTotalLines: 4, keepManualBreaks: true, protectFormatTags: true }, languageMode: "bilingual" });
    expect(store.layoutPreview).not.toBeNull();
    store.attach(detailFor()); // a different source context
    expect(store.layoutPreview).toBeNull();
  });
});

describe("C09 — 回復上一版／過期 revision 淘汰", () => {
  it("restore replays the history ids verbatim and reports the new version", async () => {
    const { wrapper, store } = await mountLayout({
      restoreSubtitleLayout: async (videoId: string, body: unknown) => {
        requests.push({ path: `/api/videos/${videoId}/subtitle-layouts/restore`, method: "POST", body });
        return { raw: {}, layout: { preview: null, active: null, layouts: [], currentRevision: 7, contentHash: "h", warnings: [], reasons: [], languageMode: "bilingual" } };
      },
    });
    const previous = {
      id: "layout-prev",
      layout_revision: 2,
      base_subtitle_revision: 7,
      content_hash: "",
    };
    store.layoutBaseRevision = 7;
    store.layoutHistory = [previous, fixtures.staleLayout];
    await wrapper.findAll("button.outline-button")[1].trigger("click"); // 回復上一版
    await flushPromises();
    const restore = requests.find((entry) => entry.path.endsWith("/restore"));
    // Only the *current* history row qualifies — the stale one never does.
    expect((restore?.body as { layoutId: unknown }).layoutId).toBe("layout-prev");
    expect((restore?.body as { layoutRevision: unknown }).layoutRevision).toBe(2);
    expect(wrapper.get("[data-testid='layout-status']").text()).toBe("已建立回復排版的新版本。");
  });

  it("a layout from an older subtitle revision is discarded on load (過期 revision)", async () => {
    const stale = fixtures.staleLayout;
    const current = fixtures.currentLayout;
    const fake = fakeClient();
    const client = {
      ...fake.client,
      getSubtitleLayouts: async () => {
        requests.push({ path: "/api/videos/A/subtitle-layouts", method: "GET", body: null });
        return {
          collection: { currentRevision: 7, contentHash: "hash-current", active: null, layouts: [stale, current], warnings: [], reasons: [], preview: null },
          active: { currentRevision: 7, contentHash: "hash-current", active: stale, layouts: [], warnings: [], reasons: [], preview: null },
        };
      },
    } as typeof fake.client;
    const store = useCaptionsStore(pinia);
    store.setClient(client);
    store.attach(detailFor());
    await flushPromises();
    // The stale active layout (base r1 + old hash) never becomes active…
    expect(store.activeLayout).toBeNull();
    // …while the current one (base r7 + current hash) is accepted by the check.
    expect(store.layoutIsCurrent(current as never)).toBe(true);
    expect(store.layoutIsCurrent(stale as never)).toBe(false);
  });
});
