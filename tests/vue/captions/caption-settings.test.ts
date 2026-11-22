/**
 * CaptionSettings — C01/C02/C03/C07 (X19/X21) jsdom coverage.
 *
 * C02: the form is driven by the *server* schema fixture shared with the
 * legacy captions harness: every field renders with the
 * schema's range/max-length/choices/defaults and out-of-range values clamp
 * through the engine's `normaliseValues` — no front-end copy of the schema
 * survives (X19).
 * C03: the fs (`inline_font_scale`) switch, 九宮格 (`caption_alignment`),
 * rotation and spacing fields exist with the schema ranges (the visual result
 * stays real-browser — see the 對照表 in the report).
 * C07: reset writes schema defaults only (text/mode/format untouched), and the
 * selection priority is override → layout language → bilingual.
 * C01/X21: mode/format toggles change presentation only — nothing downloads.
 */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia } from "pinia";
import type { Component } from "vue";
import "../../../frontend/src/captions";
import CaptionSettings from "@/features/captions/CaptionSettings.vue";
import PlayerStagePanel from "@/features/workspace/PlayerStagePanel.vue";
import { setCaptionsApiLoader, captionsApi } from "@/features/captions/captionsApi";
import { playbackSelection, schemaDefaults, styleGroups } from "@/features/captions/captionSettings";
import { useCaptionsStore } from "@/stores/captions";
import { useLibraryStore } from "@/stores/library";
import { decodeVideoDetail, type VideoDetailInfo } from "@/api/types";
import schemaFixture from "../../frontend/fixtures/captions-schema.json";
import fixtures from "./fixtures/subtitle-fixtures.json";
import { fakeClient, mountWithPinia, type RecordedRequest } from "./helpers";
import type { DOMWrapper } from "@vue/test-utils";

interface SchemaField {
  key: string;
  type: string;
  group: string;
  label: string;
  default: string | number | boolean | null;
  min?: number | null;
  max?: number | null;
  max_length?: number | null;
  suffix?: string | null;
  choices?: [string, string][];
}

const schema = schemaFixture as unknown as { fields: SchemaField[]; groups: string[] };

function wireDetail(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    id: "vid-1",
    title: "測試影片",
    translated_title: null,
    filename: "clip.mkv",
    folder_id: null,
    has_media: true,
    duration_ms: 60_000,
    media_size_bytes: 1,
    media_key: "key-1",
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
    ...overrides,
  };
}

let requests: RecordedRequest[] = [];

beforeEach(() => {
  setCaptionsApiLoader(async () => undefined);
  requests = [];
  window.localStorage.clear();
});

afterEach(() => {
  setCaptionsApiLoader(null);
  document.body.innerHTML = "";
});

interface Mounted {
  wrapper: ReturnType<typeof mountWithPinia>["wrapper"];
  store: ReturnType<typeof useCaptionsStore>;
}

async function mountSettings(settingsOverrides: Record<string, unknown> | null = null, component: Component = CaptionSettings): Promise<Mounted> {
  const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
  const pinia = createPinia();
  const store = useCaptionsStore(pinia);
  store.setClient(fake.client);
  // The server schema arrives exactly as `/api/config` delivers it (X19).
  store.styleSchemaSource = { fields: schema.fields, groups: schema.groups };
  const decoded = decodeVideoDetail(wireDetail(settingsOverrides ? { settings: settingsOverrides } : {}));
  if (!decoded) throw new Error("fixture decode failed");
  store.attach(decoded as VideoDetailInfo);
  if (component === PlayerStagePanel) useLibraryStore(pinia).currentVideo = decoded;
  const wrapper = mount(component, {
    attachTo: document.body,
    global: { plugins: [pinia], stubs: { teleport: true, PlayerShell: true } },
  });
  await flushPromises();
  await flushPromises();
  // Drop the attach-time reads (layouts/job/auto-split probe) so each test
  // asserts only the requests its own interactions produce.
  requests = [];
  return { wrapper, store };
}

describe("CaptionSettings — 伺服器 schema 驅動表單（C02, X19）", () => {
  it("renders all 52 bilingual schema fields with schema ranges, lengths and choices", async () => {
    const { wrapper } = await mountSettings();
    expect(schema.fields).toHaveLength(52);
    expect(schema.groups).toHaveLength(14);
    for (const field of schema.fields) {
      const input = wrapper.get(`#captionStyle_${field.key}`);
      if (field.type === "int") {
        expect(input.attributes("min")).toBe(String(field.min ?? 0));
        expect(input.attributes("max")).toBe(String(field.max ?? 100));
      }
      if (field.type === "text") {
        expect(input.attributes("maxlength")).toBe(String(field.max_length ?? 64));
      }
      if (field.type === "choice") {
        const values = input.findAll("option").map((option: DOMWrapper<Element>) => option.attributes("value"));
        expect(values).toEqual((field.choices ?? []).map(([value]) => value));
      }
    }
    // Groups/labels come from the schema (styleGroups), not a local copy.
    const groups = styleGroups(captionsApi().styleSchema({ fields: schema.fields, groups: schema.groups }));
    expect(groups.map((group) => group.group)).toEqual(schema.groups);
    expect(groups.map((group) => group.label)).toContain("中文主要字幕・文字");
    expect(groups.map((group) => group.label)).toContain("英文次要字幕・文字");
    expect(groups.map((group) => group.label)).toContain("中文主要字幕・每次顯示字數");
    expect(groups.map((group) => group.label)).toContain("英文次要字幕・每次顯示字數");
    // The per-line budget is a schema field like any other: 16 Chinese or 42
    // English characters on one line by default.
    expect(wrapper.get("#captionStyle_max_line_chars").attributes("min")).toBe("10");
    expect(wrapper.get("#captionStyle_max_line_charsValue").text()).toBe("16字");
    expect(wrapper.get("#captionStyle_secondary_max_line_charsValue").text()).toBe("42字元");
    expect(wrapper.get("#captionStyle_max_linesValue").text()).toBe("1行");
  });

  it("clamps out-of-range values through the engine normalisers (驗證錯誤全由 schema 來)", async () => {
    const { wrapper, store } = await mountSettings({
      // Above the schema max (48) and an invalid colour → schema rules win.
      caption_format: "vtt",
      caption_mode: "bilingual",
      caption_language_override: "bilingual",
      glossary: [],
      font_size: 9999,
      font_color: "not-a-colour",
    });
    const fontSize = wrapper.get("#captionStyle_font_size");
    await fontSize.setValue("9999");
    await fontSize.trigger("input");
    await flushPromises();
    await store.flushSettingsSave();
    const saved = requests.find((entry) => entry.method === "PUT" && entry.path === "/api/videos/vid-1");
    const settings = (saved?.body as { settings: { values: Record<string, unknown> } }).settings;
    expect(settings.values.font_size).toBe(48); // schema max
    expect(settings.values.font_color).toBe("#ffffff"); // schema default (fixture)
    // The readout reflects the clamped value (engine styleReadout).
    expect(wrapper.get("#captionStyle_font_sizeValue").text()).toBe("48");
  });

  it("bounds the per-line budget by the schema range", async () => {
    const { wrapper, store } = await mountSettings();
    const characters = wrapper.get("#captionStyle_max_line_chars");
    await characters.setValue("99");
    await characters.trigger("input");
    const lines = wrapper.get("#captionStyle_secondary_max_lines");
    await lines.setValue("9");
    await lines.trigger("input");
    await flushPromises();
    await store.flushSettingsSave();
    const saved = requests.filter((entry) => entry.method === "PUT" && entry.path === "/api/videos/vid-1").at(-1);
    const values = (saved?.body as { settings: { values: Record<string, unknown> } }).settings.values;
    expect(values.max_line_chars).toBe(40);
    expect(values.secondary_max_lines).toBe(3);
  });

  it("adjusting every field round-trips through the schema (C02 全欄位)", async () => {
    const { wrapper, store } = await mountSettings({
      caption_format: "vtt",
      caption_mode: "bilingual",
      caption_language_override: "bilingual",
      glossary: [],
    });
    for (const field of schema.fields) {
      const input = wrapper.get(`#captionStyle_${field.key}`);
      if (field.type === "bool") await input.setValue(true);
      else if (field.type === "int") await input.setValue(String(field.max ?? 100));
      else if (field.type === "colour") await input.setValue("#123456");
      else if (field.type === "choice") await input.setValue((field.choices ?? [])[0][0]);
      else await input.setValue("edited");
      await input.trigger(field.type === "bool" || field.type === "choice" ? "change" : "input");
    }
    await store.flushSettingsSave();
    const saved = requests.filter((entry) => entry.method === "PUT" && entry.path === "/api/videos/vid-1").pop();
    const values = (saved?.body as { settings: { values: Record<string, unknown> } }).settings.values;
    for (const field of schema.fields) {
      expect(Object.keys(values)).toContain(field.key);
    }
    expect(values.rotation).toBe(schema.fields.find((f) => f.key === "rotation")?.max ?? 0);
    expect(values.spacing).toBe(schema.fields.find((f) => f.key === "spacing")?.max ?? 0);
    expect(values.inline_font_scale).toBe(true); // C03 fs 開關
    expect(values.caption_alignment).toBe(schema.fields.find((f) => f.key === "caption_alignment")?.max ?? 9); // C03 九宮格
  });
});

describe("CaptionSettings — 樣式 reset／偏好優先序（C07, C03）", () => {
  it("reset writes schema defaults only — caption text/mode/format survive (C07)", async () => {
    const { wrapper, store } = await mountSettings();
    await wrapper.get("[data-testid='reset-caption-style']").trigger("click");
    await flushPromises();
    const saved = requests.filter((entry) => entry.method === "PUT" && entry.path === "/api/videos/vid-1").pop();
    const settings = (saved?.body as { settings: { values: Record<string, unknown>; captionFormat: string | null; captionMode: string | null; glossary: unknown[] } }).settings;
    const defaults = schemaDefaults(captionsApi().styleSchema({ fields: schema.fields, groups: schema.groups }));
    for (const [key, value] of Object.entries(defaults)) {
      expect(settings.values[key]).toEqual(value);
    }
    // Behaviour keys and the glossary are NOT reset (C07 不修改字幕文字).
    expect(settings.captionFormat).toBe("ass");
    expect(settings.captionMode).toBe("bilingual");
    expect(settings.glossary).toEqual([{ source: "Vidora", target: "維多拉" }]);
    // The subtitle text lives in segments — untouched by definition.
    expect(store.segments.length).toBe(7);
  });

  it("selection priority: override → layout language → bilingual (C07 新片預設)", () => {
    const api = captionsApi();
    const layoutBilingual = { language_mode: "bilingual" };
    // 1) an explicit override wins
    expect(playbackSelection(api, { caption_language_override: "translated" }, layoutBilingual)).toBe("translated");
    // 2) then the active layout's language (original maps to bilingual playback)
    expect(playbackSelection(api, {}, { language_mode: "original" })).toBe("bilingual");
    expect(playbackSelection(api, {}, { language_mode: "translated" })).toBe("translated");
    // 3) a new video without settings/layout defaults to 雙語
    expect(playbackSelection(api, {}, null)).toBe("bilingual");
    // caption_mode=none always wins (off).
    expect(playbackSelection(api, { caption_mode: "none" }, layoutBilingual)).toBe("none");
  });
});

describe("PlayerStagePanel — 字幕列呈現切換（C01, X21）", () => {
  it("mode and format toggles only save settings — no download fires", async () => {
    const { wrapper, store } = await mountSettings(null, PlayerStagePanel);
    const anchorClicks: string[] = [];
    const originalClick = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function click(this: HTMLAnchorElement): void {
      anchorClicks.push(this.href);
    };
    try {
      await wrapper.get("[data-caption-mode='translated']").trigger("click");
      await wrapper.get('[data-testid="caption-display-format"]').trigger("click");
      await store.flushSettingsSave();
    } finally {
      HTMLAnchorElement.prototype.click = originalClick;
    }
    // X21: switching the format must never download a file…
    expect(anchorClicks).toEqual([]);
    // …and only the settings PUT fires.
    const paths = requests.map((entry) => `${entry.method} ${entry.path}`);
    expect(paths.length).toBeGreaterThan(0);
    expect(paths.every((path) => path === "PUT /api/videos/vid-1")).toBe(true);
    const saved = requests.filter((entry) => entry.method === "PUT").pop();
    const settings = (saved?.body as { settings: { captionFormat: string | null; captionMode: string | null; captionLanguageOverride: string | null } }).settings;
    expect(settings.captionMode).toBe("translated");
    expect(settings.captionLanguageOverride).toBe("translated");
    expect(settings.captionFormat).toBe("vtt"); // ass → vtt toggle
  });

  it("the format chip keeps the legacy title (不影響下載格式)", async () => {
    const { wrapper } = await mountSettings(null, PlayerStagePanel);
    const format = wrapper.get('[data-testid="caption-display-format"]');
    expect(format.attributes("title")).toBe("切換畫面字幕呈現（不影響下載格式）");
    expect(format.text()).toBe("ASS");
  });
});
