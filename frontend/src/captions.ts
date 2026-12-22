/* Shared caption controls and playback. No owner/session state or network access. */
// 由 frontend/src/captions.ts 編譯產生 static/captions.js；請勿手動編輯 static/captions.js。

type CaptionsFieldValue = string | number | boolean;
type CaptionsFieldKind = "int" | "bool" | "choice" | "colour" | "text";
type CaptionsLanguageMode = "original" | "translated" | "bilingual";
type CaptionsDisplayMode = CaptionsLanguageMode | "none";
type CaptionsPlaybackMode = "none" | "translated" | "bilingual";
type CaptionsFormat = "vtt" | "ass";
type CaptionsPosition = "top" | "middle" | "bottom";
type CaptionsCaptionLine = "source" | "translated";
type CaptionsLanguageValue = string | number | boolean | CaptionsLayoutItem | null | undefined;
type CaptionsLayoutValue = CaptionsLayoutItem | CaptionsLayoutItem[] | null | undefined;
type CaptionsDataProvider = () => CaptionsData | null | undefined;

interface CaptionsStyleFieldInput {
  key: string;
  type: string;
  group: string;
  label: string;
  default: CaptionsFieldValue | null;
  min?: number | null;
  max?: number | null;
  max_length?: number | null;
  suffix?: string | null;
  safe_name?: boolean | null;
  choices?: [string, string][] | null;
}

interface CaptionsStyleField extends CaptionsStyleFieldInput {
  type: CaptionsFieldKind;
  default: CaptionsFieldValue;
}

interface CaptionsStyleSchemaSource {
  fields?: CaptionsStyleFieldInput[] | null;
  groups?: string[] | null;
}

interface CaptionsStyleSchema {
  groups: string[];
  fields: CaptionsStyleField[];
}

interface CaptionsValues {
  [key: string]: CaptionsFieldValue;
  caption_alignment: number;
  font_size: number;
  font_color: string;
  background_color: string;
  background_opacity: number;
  border_style: string;
  outline_width: number;
  shadow_depth: number;
  margin_l: number;
  margin_r: number;
  margin_v: number;
  spacing: number;
  bold: boolean;
  italic: boolean;
  underline: boolean;
  strikeout: boolean;
  outline_color: string;
  font_family: string;
  inline_font_scale: boolean;
  scale_x: number;
  scale_y: number;
  rotation: number;
}

interface CaptionsSettings {
  [key: string]: string | number | boolean | null | undefined;
}

interface CaptionsStyle {
  values: CaptionsValues;
  alignment: number;
  fontSize: number;
  fontColor: string;
  background: string;
  position: CaptionsPosition;
  horizontal: number;
  borderStyle: string;
  outline: number;
  shadow: number;
  marginLeft: number;
  marginRight: number;
  marginVertical: number;
  format: CaptionsFormat;
  /** Character units one line may hold: full-width characters count two. */
  lineUnits: number;
  /** Lines one caption page shows at most. */
  maxLines: number;
}

interface CaptionsTiming {
  start_ms: number;
  end_ms: number;
}

interface CaptionsSegment extends CaptionsTiming {
  id?: string | number | null;
  cue_id?: string | number | null;
  ordinal?: string | number | null;
  source_text?: string | null;
  translated_text?: string | null;
}

interface CaptionsTranslationCue extends CaptionsTiming {
  text?: string | null;
  source_text?: string | null;
  source_segment_ids?: ReadonlyArray<string | number> | null;
}

interface CaptionsLayoutLineDetail {
  raw_lines?: string[] | null;
  lines?: string[] | null;
}

interface CaptionsLayoutItem {
  [key: string]: unknown;
  mode?: CaptionsLanguageValue;
  language_mode?: CaptionsLanguageValue;
  layout_context?: CaptionsLayoutItem | null;
  metadata?: CaptionsLayoutItem | null;
  layout_json?: CaptionsLayoutItem | null;
  layout?: CaptionsLayoutItem | null;
  layout_revision?: unknown;
  cue_id?: string | number | null;
  id?: string | number | null;
  ordinal?: string | number | null;
  source_text?: string | null;
  translated_text?: string | null;
  source?: unknown;
  translated?: unknown;
  source_lines?: unknown;
  translated_lines?: unknown;
}

interface CaptionsData {
  enabled?: boolean;
  mode?: CaptionsDisplayMode;
  settings?: CaptionsSettings;
  layout?: CaptionsLayoutItem | null;
  segments?: CaptionsSegment[] | null;
  translation_cues?: CaptionsTranslationCue[] | null;
  duration_ms?: number;
  id?: string | number | null;
  revision?: number | null;
  current_subtitle_revision?: number | null;
}

interface CaptionsSnapshot {
  mode: CaptionsDisplayMode;
  segment: CaptionsSegment | null;
  translationCue: CaptionsTranslationCue | null;
  sourceLines: string[];
  translatedLines: string[];
  sourceApproved: boolean;
  translatedApproved: boolean;
  sourceTiming: CaptionsSegment | null;
  translationTiming: CaptionsTranslationCue | CaptionsSegment | null;
}

interface CaptionsViewport {
  [key: string]: number;
  left: number;
  top: number;
  width: number;
  height: number;
}

interface CaptionsPicture {
  width: number;
  height: number;
  scale: number;
  viewport?: CaptionsViewport;
}

interface CaptionsPictureBounds extends CaptionsPicture {
  left: number;
  top: number;
  viewport: CaptionsViewport;
}

interface CaptionsNativeLayout {
  fontSize: number;
  height: number;
  vertical: number;
  viewport: CaptionsViewport;
  maxEm: number;
  maxLines: number;
  maxUnits: number;
}

interface CaptionsNativeCue {
  start: number;
  end: number;
  text: string;
  lines: number;
  secondary: boolean;
  line?: number;
}

interface CaptionsCaptionPage {
  text: string;
  start: number;
  end: number;
}

interface CaptionsPresentation {
  format: CaptionsFormat;
  approximate: boolean;
  nativeFullscreen: boolean;
  note: string;
}

interface CaptionsOverlayBounds {
  width: number;
  height: number;
  scale: number;
}

interface CaptionsVideoElement extends HTMLVideoElement {
  webkitPresentationMode?: string;
  webkitDisplayingFullscreen?: boolean;
}

interface CaptionsDocument extends Document {
  webkitFullscreenElement?: Element | null;
}

interface CaptionsCreateOptions {
  player: CaptionsVideoElement;
  overlay: HTMLElement;
  source: HTMLElement;
  translation: HTMLElement;
  track?: HTMLTrackElement | null;
  panel?: HTMLElement | null;
  container?: HTMLElement | null;
  document?: Document | null;
  data?: CaptionsData | CaptionsDataProvider | null;
  schema?: CaptionsStyleSchemaSource | (() => CaptionsStyleSchemaSource | null | undefined) | null;
  controlPrefix?: string;
  styleSheet?: CSSStyleSheet | null;
  groupLabels?: Record<string, string>;
  onStyleInput?: (values: CaptionsValues, event: Event) => void;
  onPresentationChange?: (info: CaptionsPresentation) => void;
}

interface CaptionsEngine {
  schema: () => CaptionsStyleSchema;
  style: (settings?: CaptionsSettings, secondary?: boolean) => CaptionsStyle;
  presentation: () => CaptionsPresentation;
  renderControls: () => void;
  syncControls: (settings?: CaptionsSettings) => void;
  readControls: () => CaptionsValues;
  apply: () => void;
  render: () => void;
  clear: () => void;
  defaults: () => Record<string, CaptionsFieldValue>;
  setData: (data: CaptionsData | CaptionsDataProvider | null | undefined) => void;
  invalidate: () => void;
  snapshot: (milliseconds?: number) => CaptionsSnapshot;
  nativePayload: () => string;
  syncNativeTrack: (data?: CaptionsData | null, currentStyle?: CaptionsStyle) => boolean;
  pages: (text: string, element: HTMLElement) => string[];
  destroy: () => void;
}

interface CaptionsGlobalApi {
  create: (options: CaptionsCreateOptions) => CaptionsEngine;
  styleSchema: (value: CaptionsStyleSchemaSource | null | undefined) => CaptionsStyleSchema;
  normaliseValues: (settings: CaptionsSettings, schema: CaptionsStyleSchemaSource | null | undefined) => CaptionsValues;
  normaliseStyle: (settings: CaptionsSettings | undefined, schema: CaptionsStyleSchemaSource | null | undefined, secondary?: boolean) => CaptionsStyle;
  captionMode: (settings: CaptionsSettings | undefined, layout: CaptionsLayoutItem | null | undefined) => CaptionsDisplayMode;
  playbackMode: (settings: CaptionsSettings | undefined, layout: CaptionsLayoutItem | null | undefined) => CaptionsPlaybackMode;
  canonicalLanguage: (value: CaptionsLanguageValue) => CaptionsLanguageMode | null;
  layoutLanguage: (value: CaptionsLayoutItem | null | undefined) => CaptionsLanguageMode | null;
  layoutItems: (value: CaptionsLayoutValue) => CaptionsLayoutItem[];
  layoutCueFor: (segment: CaptionsSegment | null | undefined, index: number, layout: CaptionsLayoutValue) => CaptionsLayoutItem | null;
  layoutLines: (row: CaptionsLayoutItem | null | undefined, language: CaptionsCaptionLine, fallback?: string) => string[];
  selectCaption: (data: CaptionsData | null | undefined, milliseconds: number) => CaptionsSnapshot;
  nativePayload: (data: CaptionsData | null | undefined, style: CaptionsStyle, layout?: CaptionsNativeLayout, secondaryStyle?: CaptionsStyle, secondaryLayout?: CaptionsNativeLayout) => string;
  SOURCE_FONT_SCALE: number;
  MISSING_TRANSLATION: string;
}

(() => {
  "use strict";

  const SOURCE_FONT_SCALE = 0.72;
  const MISSING_TRANSLATION = "（尚未翻譯）";
  /** Line budget defaults: 16 Chinese (primary) or 42 English (secondary) characters, one line. */
  const DEFAULT_LINE_CHARS = { primary: 16, secondary: 42 } as const;
  const MAX_PAGE_LINES = 3;
  const GROUP_LABELS = {
    primary_text: "中文主要字幕・文字", primary_lines: "中文主要字幕・每次顯示字數", primary_colour: "中文主要字幕・顏色",
    primary_outline: "中文主要字幕・描邊與陰影", primary_placement: "中文主要字幕・位置與邊距",
    primary_scale: "中文主要字幕・縮放與間距", primary_advanced: "中文主要字幕・進階",
    secondary_text: "英文次要字幕・文字", secondary_lines: "英文次要字幕・每次顯示字數", secondary_colour: "英文次要字幕・顏色",
    secondary_outline: "英文次要字幕・描邊與陰影", secondary_placement: "英文次要字幕・位置與邊距",
    secondary_scale: "英文次要字幕・縮放與間距", secondary_advanced: "英文次要字幕・進階",
  };
  const FALLBACK_FONTS = '"PingFang TC", "Noto Sans TC", "Microsoft JhengHei", sans-serif';
  const COLOUR = /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i;
  let instanceCount = 0;

  function styleSchema(value: CaptionsStyleSchemaSource | null | undefined): CaptionsStyleSchema {
    const fields = Array.isArray(value?.fields) ? value.fields.filter((field): field is CaptionsStyleField => (
      field && /^[a-z][a-z0-9_]*$/.test(field.key)
      && !["constructor", "prototype", "__proto__"].includes(field.key)
      && ["int", "bool", "choice", "colour", "text"].includes(field.type)
    )) : [];
    const groups = Array.isArray(value?.groups) ? value.groups : [...new Set(fields.map((field) => field.group))];
    return { groups, fields };
  }

  function boundedInt<T>(raw: string | number | boolean | null | undefined, fallback: T, low: number, high: number): number | T {
    const numeric = typeof raw === "number" || typeof raw === "boolean"
      || (typeof raw === "string" && /^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i.test(raw.trim()));
    const number = numeric ? Number(raw) : NaN;
    return Number.isFinite(number) ? Math.max(low, Math.min(high, Math.trunc(number))) : fallback;
  }

  function normaliseValues(settings: CaptionsSettings, schema: CaptionsStyleSchemaSource | null | undefined): CaptionsValues {
    const values = {} as CaptionsValues;
    for (const field of styleSchema(schema).fields) {
      const raw = settings?.[field.key];
      const fallback = field.default;
      if (field.type === "int") {
        values[field.key] = boundedInt(raw, fallback, field.min ?? 0, field.max ?? 100);
      } else if (field.type === "bool") {
        const value = raw === undefined ? fallback : raw;
        values[field.key] = typeof value === "string" ? ["1", "true", "yes", "on"].includes(value.trim().toLowerCase()) : Boolean(value);
      } else if (field.type === "colour") {
        const text = String(raw ?? "").trim();
        values[field.key] = COLOUR.test(text) ? text.toLowerCase() : fallback;
      } else if (field.type === "choice") {
        const text = String(raw ?? "").trim().toLowerCase();
        values[field.key] = (field.choices || []).some(([value]) => value === text) ? text : fallback;
      } else {
        let text = String(raw ?? "").replace(/\s+/gu, " ").trim();
        text = [...text].slice(0, field.max_length ?? 64).join("") || (fallback as string);
        if (field.safe_name || ["font_family", "style_name"].includes(field.key)) {
          text = text.replace(/[,{}\\]/g, "").trim() || (fallback as string);
        }
        values[field.key] = text;
      }
    }
    if (Object.hasOwn(values, "caption_alignment")) {
      const legacy = ({ top: 8, middle: 5, bottom: 2 } as Record<string, number>)[String(settings?.position || "").trim().toLowerCase()] || 2;
      values.caption_alignment = boundedInt(settings?.caption_alignment, legacy, 1, 9);
    }
    return values;
  }

  function hexToRgba(hex: string, alpha: number): string {
    const value = COLOUR.test(String(hex)) ? String(hex).slice(1) : "111827";
    const full = value.length === 3 ? value.split("").map((part) => part + part).join("") : value;
    const number = Number.parseInt(full, 16);
    return `rgba(${(number >> 16) & 255},${(number >> 8) & 255},${number & 255},${alpha})`;
  }

  function styleValues(settings: CaptionsSettings, schema: CaptionsStyleSchemaSource | null | undefined, secondary: boolean): CaptionsValues {
    const fields = styleSchema(schema).fields;
    const prefix = secondary ? "secondary_" : "primary_";
    const hasLanguageFields = fields.some((field) => field.key.startsWith("primary_") || field.key.startsWith("secondary_"));
    const selected = hasLanguageFields
      ? fields.filter((field) => secondary
        ? field.key.startsWith(prefix) || field.key === "secondary_color"
        : !field.key.startsWith("secondary_") && field.key !== "secondary_color")
      : fields;
    const values: CaptionsSettings = {};
    const mappedFields = selected.map((field) => {
      const key = field.key === "secondary_color" ? "font_color" : field.key.replace(/^(?:primary|secondary)_/, "");
      let raw = settings[field.key];
      if (raw === undefined && secondary && key === "font_color") raw = settings.secondary_color;
      if (raw === undefined && !secondary) raw = settings[key];
      if (raw !== undefined) values[key] = raw;
      return { ...field, key };
    });
    return normaliseValues(values, { fields: mappedFields });
  }

  function normaliseStyle(settings: CaptionsSettings | undefined = {}, schema: CaptionsStyleSchemaSource | null | undefined, secondary = false): CaptionsStyle {
    settings = settings || {};
    const values = styleValues(settings, schema, secondary);
    const alignment = values.caption_alignment || 2;
    const lineChars = Number(values.max_line_chars);
    const pageLines = Number(values.max_lines);
    return {
      values, alignment,
      fontSize: values.font_size ?? 22,
      fontColor: COLOUR.test(values.font_color) ? values.font_color : "#ffffff",
      background: hexToRgba(values.background_color, (values.background_opacity ?? 78) / 100),
      position: alignment >= 7 ? "top" : alignment >= 4 ? "middle" : "bottom",
      horizontal: (alignment - 1) % 3,
      borderStyle: values.border_style || "box",
      outline: values.outline_width ?? 1,
      shadow: values.shadow_depth ?? 0,
      marginLeft: values.margin_l ?? 60,
      marginRight: values.margin_r ?? 60,
      marginVertical: values.margin_v ?? 55,
      format: settings.caption_format === "ass" ? "ass" : "vtt",
      // The primary (Chinese) style counts full-width characters, two units
      // each; the secondary (English) style counts characters.
      lineUnits: (Number.isFinite(lineChars) && lineChars >= 1 ? Math.trunc(lineChars)
        : DEFAULT_LINE_CHARS[secondary ? "secondary" : "primary"]) * (secondary ? 1 : 2),
      maxLines: Number.isFinite(pageLines) && pageLines >= 1 ? Math.min(MAX_PAGE_LINES, Math.trunc(pageLines)) : 1,
    };
  }

  function fontStack(family: string): string {
    const chosen = String(family || "").replace(/[^\p{L}\p{N}\s._-]/gu, "").trim();
    return chosen ? `"${chosen}", ${FALLBACK_FONTS}` : FALLBACK_FONTS;
  }

  function canonicalLanguage(value: CaptionsLanguageValue): CaptionsLanguageMode | null {
    if (value && typeof value === "object") return canonicalLanguage(value.mode ?? value.language_mode);
    const mode = String(value ?? "").trim().toLowerCase();
    return ["original", "translated", "bilingual"].includes(mode) ? mode as CaptionsLanguageMode : null;
  }

  function layoutLanguage(value: CaptionsLayoutItem | null | undefined): CaptionsLanguageMode | null {
    if (!value || typeof value !== "object") return null;
    for (const candidate of [value.language_mode, value.layout_context?.language_mode,
      value.layout_json?.language_mode, value.layout?.language_mode, value.metadata?.language_mode,
      value.layout_json?.layout_context?.language_mode, value.layout?.layout_context?.language_mode]) {
      const mode = canonicalLanguage(candidate);
      if (mode) return mode;
    }
    return null;
  }

  function captionMode(settings: CaptionsSettings | undefined = {}, layout: CaptionsLayoutItem | null | undefined): CaptionsDisplayMode {
    if (settings?.caption_mode === "none") return "none";
    return canonicalLanguage(settings?.caption_language_override) || layoutLanguage(layout) || "bilingual";
  }

  function playbackMode(settings: CaptionsSettings | undefined = {}, layout: CaptionsLayoutItem | null | undefined): CaptionsPlaybackMode {
    const mode = captionMode(settings, layout);
    return mode === "original" ? "bilingual" : mode;
  }

  function layoutItems(value: CaptionsLayoutValue): CaptionsLayoutItem[] {
    if (!value || typeof value !== "object") return [];
    if (Array.isArray(value)) return value;
    for (const key of ["layouts", "layout_results", "results", "cues", "segments", "items"]) {
      if (Array.isArray(value[key])) return value[key] as CaptionsLayoutItem[];
    }
    const history = value.layout_revision != null && value.cue_id == null
      && value.source_text == null && value.translated_text == null
      && ("layout_json" in value || "layout" in value);
    const cue = value.cue_id != null || value.source_text != null || value.translated_text != null
      || Array.isArray(value.source_lines) || Array.isArray(value.translated_lines)
      || (value.source && typeof value.source === "object")
      || (value.translated && typeof value.translated === "object");
    if (cue && !history) return [value];
    for (const nested of [value.layout_json, value.layout]) {
      if (nested && typeof nested === "object" && nested !== value) {
        const items: CaptionsLayoutItem[] = layoutItems(nested);
        if (items.length) return items;
      }
    }
    if ("layout_json" in value || "layout" in value) return [];
    return value.id != null || value.ordinal != null ? [value] : [];
  }

  // Per-array lookup tables so playback ticks do not re-scan layout rows.
  // Layout rows are replaced (never mutated in place) by the hosts, so the
  // first-match semantics of the original scans stay exact.
  interface LayoutCueIndex {
    byId: Map<string, CaptionsLayoutItem>;
    byOrdinal: Map<string, CaptionsLayoutItem>;
    byOrdinalBare: Map<string, CaptionsLayoutItem>;
    anonymous: boolean;
  }
  const layoutCueIndices = new WeakMap<object, LayoutCueIndex>();

  function layoutCueIndex(items: CaptionsLayoutItem[]): LayoutCueIndex {
    const cached = layoutCueIndices.get(items);
    if (cached) return cached;
    const index: LayoutCueIndex = { byId: new Map(), byOrdinal: new Map(), byOrdinalBare: new Map(), anonymous: items.length > 0 };
    for (const item of items) {
      if (!item) { index.anonymous = false; continue; }
      const id = String(item.cue_id ?? item.id ?? "");
      if (!index.byId.has(id)) index.byId.set(id, item);
      if (item.ordinal != null) {
        const ordinal = String(item.ordinal);
        if (!index.byOrdinal.has(ordinal)) index.byOrdinal.set(ordinal, item);
        if (item.cue_id == null && item.id == null && !index.byOrdinalBare.has(ordinal)) index.byOrdinalBare.set(ordinal, item);
      }
      if (item.id != null || item.cue_id != null || item.ordinal != null) index.anonymous = false;
    }
    layoutCueIndices.set(items, index);
    return index;
  }

  function layoutCueFor(segment: CaptionsSegment | null | undefined, index: number, layout: CaptionsLayoutValue): CaptionsLayoutItem | null {
    const items = layoutItems(layout);
    const id = segment?.id ?? segment?.cue_id;
    const ordinal = segment?.ordinal;
    const lookup = layoutCueIndex(items);
    let match = id != null ? lookup.byId.get(String(id)) || null : null;
    if (!match && ordinal != null) {
      match = (id == null ? lookup.byOrdinal : lookup.byOrdinalBare).get(String(ordinal)) || null;
    }
    if (!match && items[index] && lookup.anonymous) match = items[index];
    return match || null;
  }

  function layoutLines(row: CaptionsLayoutItem | null | undefined, language: CaptionsCaptionLine, fallback = ""): string[] {
    if (!row) return fallback ? [fallback] : [];
    const detail = (row[language] || {}) as CaptionsLayoutLineDetail;
    const lines = (detail.raw_lines || detail.lines || row[`${language}_raw_lines`] || row[`${language}_lines`]) as string[] | null | undefined;
    return Array.isArray(lines) && lines.length ? lines.map((line) => String(line ?? "")) : (fallback ? [fallback] : []);
  }

  function dataMode(data: CaptionsData | null | undefined): CaptionsDisplayMode {
    if (data?.enabled === false) return "none";
    return ["original", "translated", "bilingual", "none"].includes(data?.mode as string)
      ? data!.mode as CaptionsDisplayMode : captionMode(data?.settings, data?.layout);
  }

  // Playback ticks re-select the active cue every ~250 ms. Remembering the last
  // hit keeps steady-state selection at O(1); the exact first-match scan remains
  // the fallback, so out-of-order payloads behave as before. Generated caption
  // segments and translation cues are time-ordered and non-overlapping.
  interface ActiveCueCache { index: number; from: number; until: number }
  const activeCueCaches = new WeakMap<object, ActiveCueCache>();

  function findActiveIndex<T extends CaptionsTiming>(items: T[], milliseconds: number, durationMs: number | undefined): number {
    const active = (cue: T) => milliseconds >= cue.start_ms && (milliseconds < cue.end_ms
      || (milliseconds === durationMs && milliseconds === cue.end_ms));
    const cached = activeCueCaches.get(items);
    if (cached) {
      if (cached.index >= 0) {
        if (cached.index < items.length && active(items[cached.index])) return cached.index;
      } else if (milliseconds >= cached.from && milliseconds < cached.until && milliseconds !== durationMs) return -1;
    }
    const index = items.findIndex(active);
    if (index >= 0) {
      activeCueCaches.set(items, { index, from: milliseconds, until: milliseconds });
      return index;
    }
    // A miss holds until the next cue could begin; cues that already ended stay
    // inactive, except the exact end-of-duration edge which forces a rescan.
    let until = Infinity;
    for (const cue of items) if (cue && cue.start_ms > milliseconds && cue.start_ms < until) until = cue.start_ms;
    activeCueCaches.set(items, { index: -1, from: milliseconds, until });
    return -1;
  }

  // Each source segment's own translation cues in time order, so a segment
  // shown between its word-aligned cues keeps its translation on screen.
  const segmentCueCaches = new WeakMap<object, Map<string, CaptionsTranslationCue[]>>();

  function cuesBySegment(cues: CaptionsTranslationCue[]): Map<string, CaptionsTranslationCue[]> {
    let mapped = segmentCueCaches.get(cues);
    if (mapped) return mapped;
    mapped = new Map();
    for (const cue of cues) {
      if (!cue || cue.source_text || !String(cue.text || "").trim() || !Array.isArray(cue.source_segment_ids)) continue;
      const ids = new Set(cue.source_segment_ids.map((value) => String(value ?? "").trim()).filter(Boolean));
      for (const id of ids) {
        const own = mapped.get(id);
        if (own) own.push(cue);
        else mapped.set(id, [cue]);
      }
    }
    for (const own of mapped.values()) own.sort((left, right) => Number(left.start_ms) - Number(right.start_ms));
    segmentCueCaches.set(cues, mapped);
    return mapped;
  }

  /**
   * The cue a source segment holds while none of its cues is active: the last
   * one that already started, or the first one in the lead-in before it. Its
   * timing stretches until the segment's next cue (or the segment's end), so
   * pages advance over the time the text actually stays on screen. Cues that
   * name no source segment never hold; their gaps stay untranslated.
   */
  function heldTranslation(segment: CaptionsSegment | null, cues: CaptionsTranslationCue[],
    milliseconds: number): { cue: CaptionsTranslationCue; timing: CaptionsTranslationCue } | null {
    if (!segment || segment.id == null || !cues.length) return null;
    const own = cuesBySegment(cues).get(String(segment.id).trim());
    if (!own?.length) return null;
    let position = -1;
    for (let index = 0; index < own.length; index += 1) {
      if (Number(own[index].start_ms) <= milliseconds) position = index;
    }
    if (position < 0) {
      const first = own[0];
      return { cue: first, timing: { ...first,
        start_ms: Math.min(Number(segment.start_ms), Number(first.start_ms)), end_ms: Number(first.end_ms) } };
    }
    const cue = own[position];
    const until = position + 1 < own.length ? Number(own[position + 1].start_ms) : Number(segment.end_ms);
    return { cue, timing: { ...cue, end_ms: Math.max(Number(cue.end_ms), until) } };
  }

  // Han and kana count one by one, other scripts by the word, so a shared term
  // such as "index" does not make a sentence look like its own translation.
  const SPOKEN_UNIT = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]|(?:(?![\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}])[\p{L}\p{M}\p{N}])+/gu;

  /**
   * Whether both lines say the same thing in the same language, as they do for a
   * recording that is already in Chinese: its translation only tidies the words.
   * Either side may be the longer one, because a cue and its segment do not always
   * cover the same words. The transcript panel follows the same rule
   * (frontend/vue/src/core/captionText.ts).
   */
  function repeatsSource(sourceText: string, translatedText: string): boolean {
    const [shorter, longer] = [sourceText, translatedText]
      .map((text) => text.normalize("NFKC").toLowerCase().match(SPOKEN_UNIT) || [])
      .sort((left, right) => left.length - right.length);
    if (!shorter.length) return false;
    if (shorter.join(" ") === longer.join(" ")) return true;
    if (!shorter.some((unit) => /\p{Script=Han}/u.test(unit))) return false;
    const left = [...longer];
    const shared = shorter.filter((unit) => {
      const at = left.indexOf(unit);
      if (at >= 0) left.splice(at, 1);
      return at >= 0;
    });
    return shared.length > shorter.length * 0.75;
  }

  /** A renderer-independent snapshot, also usable by a host's frame capture. */
  function selectCaption(data: CaptionsData | null | undefined, milliseconds: number): CaptionsSnapshot {
    const segments = Array.isArray(data?.segments) ? data.segments : [];
    const cues = Array.isArray(data?.translation_cues) ? data.translation_cues : [];
    const durationMs = data?.duration_ms;
    const index = findActiveIndex(segments, milliseconds, durationMs);
    const segment = segments[index] || null;
    const activeCue = cues[findActiveIndex(cues, milliseconds, durationMs)] || null;
    const held = activeCue ? null : heldTranslation(segment, cues, milliseconds);
    const translationCue = activeCue || held?.cue || null;
    const row = segment ? layoutCueFor(segment, index, data?.layout) : null;
    const mode = dataMode(data);
    const groupedSource = mode === "bilingual" ? String(activeCue?.source_text || "").trim() : "";
    const sourceText = String(segment?.source_text || "");
    const translatedText = String(translationCue?.text || (!cues.length ? segment?.translated_text : "")
      || (sourceText ? MISSING_TRANSLATION : ""));
    return {
      mode, segment, translationCue,
      // One line is enough when the second would repeat it, and leaves more of
      // the picture visible.
      sourceLines: mode === "translated" || mode === "none" || mode === "bilingual" && repeatsSource(groupedSource || sourceText, translatedText) ? []
        : groupedSource ? [groupedSource] : layoutLines(row, "source", sourceText),
      translatedLines: mode === "original" || mode === "none" ? [] : (cues.length
        ? [translatedText].filter(Boolean) : layoutLines(row, "translated", translatedText)),
      sourceApproved: !groupedSource && Boolean(row),
      translatedApproved: !cues.length && Boolean(row),
      sourceTiming: groupedSource ? activeCue : segment,
      translationTiming: held?.timing || translationCue || segment,
    };
  }

  function nativeVttEscape(value: string): string {
    return String(value ?? "").replace(/\0/g, "").replace(/&/g, "&amp;")
      .replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/\r\n?/g, "\n").replace(/\n(?=\n)/g, "\n\u200b");
  }

  function nativeVttTime(milliseconds: number): string {
    const value = Math.max(0, Math.round(Number(milliseconds) || 0));
    const hours = Math.floor(value / 3600000);
    const minutes = Math.floor(value / 60000) % 60;
    const seconds = Math.floor(value / 1000) % 60;
    return `${String(hours).padStart(2, "0")}:${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}.${String(value % 1000).padStart(3, "0")}`;
  }

  function nativeCueGeometry(style: CaptionsStyle, layout: CaptionsNativeLayout, cue: CaptionsNativeCue) {
    const height = Math.min(100 - layout.vertical * 2,
      (cue.lines * 1.5 + 0.3) * layout.fontSize / layout.height * 100);
    const pictureLine = style.position === "top" ? layout.vertical
      : style.position === "middle" ? (100 - height) / 2 : 100 - layout.vertical - height;
    return { line: layout.viewport.top + pictureLine * layout.viewport.height / 100,
      height: height * layout.viewport.height / 100 };
  }

  function nativeCueSettings(style: CaptionsStyle, layout: CaptionsNativeLayout, cue: CaptionsNativeCue): string {
    const left = Math.max(0, Math.min(20, style.marginLeft / 1920 * 100));
    const right = Math.max(0, Math.min(20, style.marginRight / 1920 * 100));
    const column = style.horizontal;
    const picturePosition = column === 0 ? left : column === 1 ? 50 : 100 - right;
    const viewport = layout.viewport;
    const line = cue.line ?? nativeCueGeometry(style, layout, cue).line;
    const position = viewport.left + picturePosition * viewport.width / 100;
    const size = Math.max(30, 100 - left - right) * viewport.width / 100;
    const align = column === 0 ? "start" : column === 1 ? "center" : "end";
    return `line:${line.toFixed(2)}%,start position:${position.toFixed(2)}% align:${align} size:${size.toFixed(2)}%`;
  }

  function nativeLayout(style: CaptionsStyle, picture: CaptionsPicture = { width: 1920, height: 1080, scale: 1 }): CaptionsNativeLayout {
    const fontSize = Math.max(1, Math.min(Math.max(12, style.fontSize * 1.9 * picture.scale), picture.height * 0.12, picture.width * 0.2));
    const width = picture.width * (1 - Math.min(0.2, style.marginLeft / 1920) - Math.min(0.2, style.marginRight / 1920));
    const stroke = Math.min(12, style.outline, fontSize * 0.1);
    const shadow = Math.min(12, style.shadow * 2, fontSize * 0.2);
    const vertical = Math.min(40, Math.max(0.5 + (stroke + shadow * 3) / picture.height * 100,
      Math.min(20, style.marginVertical / 1080 * 100)));
    const height = picture.height * (1 - vertical * 2 / 100) - fontSize * 0.3;
    return {
      fontSize, height: picture.height, vertical,
      viewport: picture.viewport || { left: 0, top: 0, width: 100, height: 100 },
      maxEm: Math.max(0.1, width / (fontSize + Math.max(0, style.values.spacing || 0) * 2) * 0.88),
      maxLines: Math.max(1, Math.min(style.maxLines || 1, Math.floor(height / (fontSize * 1.5)))),
      maxUnits: style.lineUnits || Infinity,
    };
  }

  // Match ASS: preserve all wrapped lines but cap page count by the
  // available whole seconds. Very short cues remain a single event.
  function readingPages(parts: string[], duration: number): string[] {
    const count = Math.max(1, Math.floor(duration / 1000));
    if (parts.length <= count) return parts;
    return distributeLines(parts.join("\n").split("\n"), count).map((lines) => lines.join("\n"));
  }

  function pageBoundaries(weights: number[], duration: number, bilingual: boolean): number[] {
    const total = weights.reduce((sum, value) => sum + value, 0);
    const minimum = Math.min(1000, duration / weights.length);
    const edges = [0];
    let elapsed = 0;
    for (let i = 1; i < weights.length; i++) {
      elapsed += weights[i - 1];
      const target = Math.round(duration * (bilingual ? i / weights.length : elapsed / total));
      edges.push(Math.min(duration - (weights.length - i) * minimum, Math.max(edges[i - 1] + minimum, target)));
    }
    edges.push(duration);
    return edges;
  }

  function captionPagePlan(parts: string[], timing: CaptionsTiming | null | undefined, bilingual: boolean): CaptionsCaptionPage[] {
    const start = Number(timing?.start_ms) || 0;
    const duration = Math.max(0, (Number(timing?.end_ms) || start) - start);
    const pages = readingPages(parts, duration);
    const edges = pageBoundaries(pages.map((part) => Math.max(1, captionMeasure(part))), duration, bilingual);
    return pages.map((text, i) => ({ text, start: start + edges[i], end: start + edges[i + 1] }));
  }

  function nativePayload(data: CaptionsData | null | undefined, style: CaptionsStyle,
    layout: CaptionsNativeLayout = nativeLayout(style), secondaryStyle: CaptionsStyle = style,
    secondaryLayout: CaptionsNativeLayout = nativeLayout(secondaryStyle)): string {
    if (!data || dataMode(data) === "none") return "WEBVTT\n\n";
    const mode = dataMode(data);
    const boundaries = new Set<number>();
    const segments = Array.isArray(data.segments) ? data.segments : [];
    const translations = mode !== "original" && Array.isArray(data.translation_cues) ? data.translation_cues : [];
    const groups = translations.filter((cue) => Boolean(cue.source_text))
      .sort((left, right) => left.start_ms - right.start_ms);
    const translationBoundaries = new Set<number>();
    const addBoundaries = (cue: CaptionsTiming, target: Set<number>) => {
      if (Number(cue.end_ms) <= Number(cue.start_ms)) return;
      target.add(Number(cue.start_ms));
      target.add(Number(cue.end_ms));
    };
    for (const source of segments) addBoundaries(source, boundaries);
    for (const cue of translations) addBoundaries(cue, translationBoundaries);
    for (const time of translationBoundaries) boundaries.add(time);
    let groupIndex = 0;
    const times = [...boundaries].filter((time) => Number.isFinite(time) && time >= 0).sort((a, b) => a - b)
      .filter((time) => {
        while (groups[groupIndex] && groups[groupIndex].end_ms <= time) groupIndex += 1;
        const group = groups[groupIndex];
        return !group || time <= group.start_ms || translationBoundaries.has(time);
      });
    const cues: CaptionsNativeCue[] = [];
    const plan = (lines: string[], timing: CaptionsTiming | null | undefined,
      currentStyle: CaptionsStyle, currentLayout: CaptionsNativeLayout, translated: boolean) => {
      let text = lines.join("\n");
      if (currentStyle.format === "ass" && currentStyle.values.inline_font_scale) text = text.replace(/\{\\fs\d+(?:\.\d+)?\}/g, "");
      return captionPagePlan(captionPages(text, currentLayout.maxEm, currentLayout.maxLines, false, currentLayout.maxUnits, translated), timing, mode === "bilingual");
    };
    for (let index = 0; index + 1 < times.length; index += 1) {
      const start = times[index];
      const end = times[index + 1];
      const snapshot = selectCaption(data, start + (end - start) / 2);
      const source = plan(snapshot.sourceLines, snapshot.sourceTiming, secondaryStyle, secondaryLayout, false);
      const translation = plan(snapshot.translatedLines, snapshot.translationTiming, style, layout, true);
      const pageTimes = [...new Set([start, end, ...[...source, ...translation].flatMap((page) => [page.start, page.end])
        .filter((time) => time > start && time < end)])].sort((a, b) => a - b);
      for (let page = 0; page + 1 < pageTimes.length; page += 1) {
        const from = pageTimes[page];
        const to = pageTimes[page + 1];
        if (Math.round(to) <= Math.round(from)) continue;
        const at = from + (to - from) / 2;
        const textAt = (pages: CaptionsCaptionPage[]) => pages.find((item) => at >= item.start && at < item.end)?.text || "";
        const translatedText = textAt(translation);
        const sourceText = textAt(source);
        const translationCue: CaptionsNativeCue = { start: from, end: to,
          text: `<c.translation>${nativeVttEscape(translatedText)}</c>`,
          lines: translatedText.split("\n").length, secondary: false };
        const sourceCue: CaptionsNativeCue = { start: from, end: to,
          text: `<c.source>${nativeVttEscape(sourceText)}</c>`,
          lines: sourceText.split("\n").length, secondary: true };
        if (translatedText && sourceText && style.position === secondaryStyle.position) {
          const translationGeometry = nativeCueGeometry(style, layout, translationCue);
          const sourceGeometry = nativeCueGeometry(secondaryStyle, secondaryLayout, sourceCue);
          const gap = Math.min(4, layout.height * 0.02) / layout.height * layout.viewport.height;
          if (style.position === "top") {
            translationCue.line = translationGeometry.line;
            sourceCue.line = Math.max(sourceGeometry.line, translationGeometry.line + translationGeometry.height + gap);
          } else if (style.position === "middle") {
            const center = layout.viewport.top + layout.viewport.height / 2;
            translationCue.line = center - (translationGeometry.height + sourceGeometry.height + gap) / 2;
            sourceCue.line = translationCue.line + translationGeometry.height + gap;
          } else {
            sourceCue.line = sourceGeometry.line;
            translationCue.line = Math.min(translationGeometry.line, sourceGeometry.line - translationGeometry.height - gap);
          }
        }
        if (translatedText) cues.push(translationCue);
        if (sourceText) cues.push(sourceCue);
      }
    }
    return `WEBVTT\n\n${cues.map((cue, index) => {
      const currentStyle = cue.secondary ? secondaryStyle : style;
      const currentLayout = cue.secondary ? secondaryLayout : layout;
      return `${index + 1}\n${nativeVttTime(cue.start)} --> ${nativeVttTime(cue.end)} ${nativeCueSettings(currentStyle, currentLayout, cue)}\n${cue.text}`;
    }).join("\n\n")}\n`;
  }

  const CJK = /[\u2e80-\u9fff\u3000-\u303f\uff00-\uffef\uac00-\ud7af]/;
  const chineseWords = typeof Intl.Segmenter === "function" ? new Intl.Segmenter("zh-Hant", { granularity: "word" }) : null;
  const graphemes = typeof Intl.Segmenter === "function" ? new Intl.Segmenter(undefined, { granularity: "grapheme" }) : null;

  function captionCharWidth(character: string): number {
    if (character === " " || character === "\t") return 0.3;
    if (/\p{Extended_Pictographic}/u.test(character)) return 1.4;
    if (CJK.test(character) || /[\p{Script=Han}MWmw@%—–]/u.test(character)) return 1;
    return /[A-Z0-9]/.test(character) ? 0.62 : 0.6;
  }

  function captionMeasure(text: string, protectInline = false): number {
    let width = 0;
    const raw = protectInline ? String(text ?? "").replace(/\{\\fs\d+(?:\.\d+)?\}/g, "") : String(text ?? "");
    for (const character of raw) {
      if (character !== "\n") width += captionCharWidth(character);
    }
    return width;
  }

  function captionTokens(text: string, protectInline: boolean): string[] {
    const raw = String(text ?? "").match(protectInline ? /\{\\fs\d+(?:\.\d+)?\}|[^\s{}]+|\s+|[{}]/g : /\S+|\s+/g) || [];
    const tokens: string[] = [];
    for (const token of raw) {
      if (/^\s+$/.test(token) || (protectInline && /^\{\\fs\d+(?:\.\d+)?\}$/.test(token))) {
        tokens.push(token);
        continue;
      }
      // Segment only Han runs. Keep the existing handling for mixed-in
      // model names (e.g. GPT-4), punctuation, and older browsers.
      const runs = chineseWords ? token.match(/(?:\p{Script=Han}\p{M}*)+|[^\p{Script=Han}]+/gu) : null;
      const parts = (runs ?? [token]).flatMap((run) =>
        chineseWords && /^\p{Script=Han}/u.test(run)
          ? run.split(/(終端機|工作階段|中繼資料|命令列|垂直分頁|水平分頁|工作流程|代理程式|人工智慧|語言模型|驚人|執行階段|驗證結果|程式碼|使用者|感興趣|暫時)/u)
            .flatMap((chunk, i) => i % 2 ? [chunk] : Array.from(chineseWords.segment(chunk), (part) => part.segment))
          : run.match(/[\u2e80-\u9fff\u3000-\u303f\uff00-\uffef\uac00-\ud7af]\p{M}*|[^\u2e80-\u9fff\u3000-\u303f\uff00-\uffef\uac00-\ud7af]+/gu) ?? [run]);
      for (const part of parts) {
        if (tokens.length && /^[，。、；：！？）〕］｝〉》」』】….,!?;:)\]}%]$/.test(part)) tokens[tokens.length - 1] += part;
        else tokens.push(part);
      }
    }
    return tokens;
  }

  /**
   * Character units of a text, the caption style's "characters per line"
   * measure: a full-width character counts two, any other character or space
   * one. Live {\fs} tags have no width when inline sizes are on.
   */
  function captionUnits(text: string, protectInline = false): number {
    const raw = protectInline ? String(text ?? "").replace(/\{\\fs\d+(?:\.\d+)?\}/g, "") : String(text ?? "");
    const clusters = graphemes ? Array.from(graphemes.segment(raw), (part) => part.segment) : Array.from(raw);
    let units = 0;
    for (const cluster of clusters) {
      if (/^[\r\n]+$/.test(cluster)) continue;
      units += CJK.test(cluster[0]) || /^[\p{Script=Han}\p{Extended_Pictographic}]/u.test(cluster) ? 2 : 1;
    }
    return units;
  }

  interface CaptionWrapToken { text: string; width: number; units: number; kind: "space" | "tag" | "word" }

  function captionWrapTokens(paragraph: string, protectInline: boolean): CaptionWrapToken[] {
    return captionTokens(paragraph, protectInline).map((token): CaptionWrapToken => {
      if (/^\s+$/.test(token)) return { text: token, width: 0.3, units: 1, kind: "space" };
      if (protectInline && /^\{\\fs\d+(?:\.\d+)?\}$/.test(token)) return { text: token, width: 0, units: 0, kind: "tag" };
      return { text: token, width: captionMeasure(token), units: captionUnits(token), kind: "word" };
    });
  }

  /** Greedy fill: a line holds at most maxWidth em and maxUnits character units. */
  function captionFill(tokens: CaptionWrapToken[], maxWidth: number, maxUnits: number): string[] {
    const lines: string[] = [];
    let line = "";
    let width = 0;
    let units = 0;
    let pendingSpace = false;
    const pushLine = () => { lines.push(line.trimEnd()); line = ""; width = 0; units = 0; pendingSpace = false; };
    const overflows = (addWidth: number, addUnits: number) => width + addWidth > maxWidth || units + addUnits > maxUnits;
    for (const token of tokens) {
      if (token.kind === "space") { pendingSpace = Boolean(line); continue; }
      if (token.kind === "tag") { line += token.text; continue; }
      if (width > 0 && overflows((pendingSpace ? 0.3 : 0) + token.width, (pendingSpace ? 1 : 0) + token.units)) pushLine();
      if (token.width > maxWidth || token.units > maxUnits) {
        const characters = graphemes ? Array.from(graphemes.segment(token.text), (part) => part.segment) : Array.from(token.text);
        for (const character of characters) {
          const characterWidth = captionMeasure(character);
          const characterUnits = captionUnits(character);
          if (width > 0 && overflows(characterWidth, characterUnits)) pushLine();
          line += character;
          width += characterWidth;
          units += characterUnits;
        }
        pendingSpace = false;
        continue;
      }
      if (pendingSpace && line) { line += " "; width += 0.3; units += 1; }
      pendingSpace = false;
      line += token.text;
      width += token.width;
      units += token.units;
    }
    if (line || !lines.length) lines.push(line.trimEnd());
    return lines;
  }

  /**
   * Wraps one paragraph into the fewest lines, then evens them out: the
   * narrowest proportional limit that needs no extra line wins, so a long
   * caption reads 13 + 13 + 11 rather than 16 + 16 + 5.
   */
  function captionWrapParagraph(paragraph: string, maxWidth: number, protectInline: boolean, maxUnits = Infinity): string[] {
    const tokens = captionWrapTokens(paragraph, protectInline);
    const greedy = captionFill(tokens, maxWidth, maxUnits);
    const words = tokens.filter((token) => token.kind === "word");
    // A word wider than a whole line is cut by character; evening such lines
    // out would only cut more words.
    if (greedy.length < 2 || !words.length || words.some((token) => token.width > maxWidth || token.units > maxUnits)) return greedy;
    // Keep whole Chinese clauses when they fit the same number of lines.
    // Do not re-tokenise live ASS style overrides.
    if (!(protectInline && paragraph.includes("{")) && /\p{Script=Han}/u.test(paragraph)) {
      const clauses = paragraph.split(/(?<=[，：；。！？])(?![，：；。！？、」』】）》])/u);
      if (clauses.length >= greedy.length) {
        const lines: string[] = [];
        let line = "";
        for (const clause of clauses) {
          const next = (line + clause).trim();
          if (line && (captionMeasure(next) > maxWidth || captionUnits(next) > maxUnits)) {
            lines.push(line.trim());
            line = "";
          }
          line += clause;
        }
        if (line.trim()) lines.push(line.trim());
        if (lines.length === greedy.length && lines.every((part) =>
          captionMeasure(part) <= maxWidth && captionUnits(part) <= maxUnits)) return lines;
      }
    }
    let low = Math.max(...words.map((token) => Math.max(token.width / maxWidth, token.units / maxUnits)));
    let high = 1;
    let best = greedy;
    for (let step = 0; step < 16 && high - low > 1e-3; step += 1) {
      const middle = (low + high) / 2;
      const trial = captionFill(tokens, maxWidth * middle, maxUnits * middle);
      if (trial.length <= greedy.length) { best = trial; high = middle; } else low = middle;
    }
    // Keep short function words with their complement. A change is safe
    // only if it fits both the font measurement and the character budget.
    if (!paragraph.includes("{") && !CJK.test(paragraph)) {
      const dangling = /\b(?:the|a|an|my|our|your|their|different|of|with|to|for|at|and|or|in|on|from|into|is|are|can|will)$/i;
      for (let i = 1; i < best.length; i++) {
        if (!dangling.test(best[i - 1])) continue;
        const left = best[i - 1].split(" ");
        const right = best[i].split(" ");
        for (const move of [-1, 1, -2]) {
          const at = left.length + move;
          const pair = [...left, ...right];
          if (at < 1 || at >= pair.length || dangling.test(pair[at - 1])) continue;
          const lines = [pair.slice(0, at).join(" "), pair.slice(at).join(" ")];
          if (lines.every((line) => captionMeasure(line) <= maxWidth && captionUnits(line) <= maxUnits)) {
            [best[i - 1], best[i]] = lines;
            break;
          }
        }
      }
    }
    return best;
  }

  /** Splits lines into the fewest pages of at most maxLines, as even as possible. */
  function captionGroupLines<T>(lines: T[], maxLines: number): T[][] {
    const limit = Math.max(1, Math.floor(maxLines) || 1);
    if (lines.length <= limit) return [lines];
    return distributeLines(lines, Math.ceil(lines.length / limit));
  }

  function distributeLines<T>(lines: T[], count: number): T[][] {
    const base = Math.floor(lines.length / count);
    const extra = lines.length % count;
    const groups: T[][] = [];
    let cursor = 0;
    for (let index = 0; index < count; index += 1) {
      const size = base + (index < extra ? 1 : 0);
      groups.push(lines.slice(cursor, cursor + size));
      cursor += size;
    }
    return groups;
  }

  // Chinese subtitles end no line with a comma or a period. Same rule as
  // trimFinalMarks() on the server; Japanese and Korean keep their marks.
  function trimFinalMarks(line: string): string {
    if (/[\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u.test(line)) return line;
    return line.replace(/\s*[，、。；．]+\s*$/u, "") || line;
  }

  function captionPages(text: string, maxEm: number, maxLines: number, protectInline = false, maxUnits = Infinity, translated = false): string[] {
    const lines: string[] = [];
    for (const paragraph of String(text ?? "").replace(/\r\n?/g, "\n").split("\n")) {
      const fits = captionMeasure(paragraph, protectInline) <= maxEm && captionUnits(paragraph, protectInline) <= maxUnits;
      lines.push(...(fits ? [paragraph] : captionWrapParagraph(paragraph, maxEm, protectInline, maxUnits)));
    }
    return captionGroupLines(translated ? lines.map(trimFinalMarks) : lines, maxLines).map((group) => group.join("\n"));
  }

  function styleReadout(field: CaptionsStyleField, value: CaptionsFieldValue): string {
    if (field.type === "bool") return value ? "開" : "關";
    if (field.type === "choice") return (field.choices || []).find(([option]) => option === value)?.[1] || "";
    return field.type === "text" ? "" : `${value}${field.suffix || ""}`;
  }

  function create(options: CaptionsCreateOptions): CaptionsEngine {
    const { player, overlay, source, translation, track, panel } = options;
    if (!player || !overlay || !source || !translation) throw new TypeError("Caption player, overlay and both text elements are required");
    const doc = (options.document || player.ownerDocument || globalThis.document) as CaptionsDocument;
    const view = doc.defaultView || globalThis.window || globalThis;
    const prefix = options.controlPrefix ?? "captionStyle_";
    if (!/^[A-Za-z][A-Za-z0-9_-]*$/.test(prefix)) throw new TypeError("Invalid caption control prefix");
    const instanceId = `vc${++instanceCount}`;
    player.setAttribute("data-vidora-caption-engine", instanceId);
    overlay.classList.add("caption-overlay");
    let dataSource = options.data;
    let destroyed = false;
    let nativeEventFullscreen: boolean | null = null;
    let trackUrl = "";
    let trackKey = "";
    let trackInputs: Array<CaptionsSegment[] | CaptionsTranslationCue[] | CaptionsLayoutItem | null | undefined> = [];
    let overlayKey = "";
    let overlayBounds: CaptionsOverlayBounds | null = null;
    let cueSheet: CSSStyleSheet | null = null;
    let cueRules: Array<CSSStyleRule | null> = [];
    let presentationKey = "";
    let pendingResize: number | ReturnType<typeof setTimeout> | null = null;
    const pendingUrls = new Map<string, ReturnType<typeof setTimeout>>();
    const controls = new Map<string, { input: HTMLInputElement; readout: HTMLElement }>();
    const paginationCache = new Map<string, string[]>();
    const removers: Array<() => void> = [];
    const getData = (): CaptionsData | null | undefined => typeof dataSource === "function" ? dataSource() : dataSource;
    const schema = (): CaptionsStyleSchema => styleSchema(typeof options.schema === "function" ? options.schema() : options.schema);
    const style = (settings: CaptionsSettings | undefined = getData()?.settings || {}, secondary = false) => normaliseStyle(settings, schema(), secondary);
    const listen = (target: EventTarget | null | undefined, event: string, callback: EventListener) => {
      target?.addEventListener?.(event, callback);
      removers.push(() => target?.removeEventListener?.(event, callback));
    };
    const nativeFullscreen = () => nativeEventFullscreen ?? (doc.fullscreenElement === player || doc.webkitFullscreenElement === player
      || player.webkitPresentationMode === "fullscreen" || Boolean(player.webkitDisplayingFullscreen));

    function pictureBounds(): CaptionsPictureBounds {
      const rect = (player.getBoundingClientRect?.() || {}) as Partial<DOMRect>;
      const parent = overlay.offsetParent || options.container || player.parentElement;
      const parentRect = (parent?.getBoundingClientRect?.() || {}) as Partial<DOMRect>;
      const css = view.getComputedStyle?.(player);
      const px = (value: string | undefined): number => Number.parseFloat(value!) || 0;
      const borderLeft = px(css?.borderLeftWidth) + px(css?.paddingLeft);
      const borderTop = px(css?.borderTopWidth) + px(css?.paddingTop);
      const width = Math.max(1, (Number(rect.width) || player.clientWidth || 640)
        - borderLeft - px(css?.borderRightWidth) - px(css?.paddingRight));
      const height = Math.max(1, (Number(rect.height) || player.clientHeight || 360)
        - borderTop - px(css?.borderBottomWidth) - px(css?.paddingBottom));
      const intrinsicWidth = player.videoWidth || width;
      const intrinsicHeight = player.videoHeight || height;
      const fit = css?.objectFit || "contain";
      const scale = fit === "cover" ? Math.max(width / intrinsicWidth, height / intrinsicHeight)
        : fit === "none" ? 1 : Math.min(fit === "scale-down" ? 1 : Infinity, width / intrinsicWidth, height / intrinsicHeight);
      const renderedWidth = fit === "fill" ? width : intrinsicWidth * scale;
      const renderedHeight = fit === "fill" ? height : intrinsicHeight * scale;
      let position = String(css?.objectPosition || "50% 50%").split(/\s+/);
      if (position.length === 1) position = /^(top|bottom)$/.test(position[0]) ? ["50%", position[0]] : [position[0], "50%"];
      if (/^(top|bottom)$/.test(position[0]) || /^(left|right)$/.test(position[1])) position.reverse();
      const offset = (space: number, value: string) => value?.endsWith("%") ? space * px(value) / 100
        : value === "center" ? space / 2 : /^(right|bottom)$/.test(value) ? space : /^(left|top)$/.test(value) ? 0 : px(value);
      const x = offset(width - renderedWidth, position[0]);
      const y = offset(height - renderedHeight, position[1]);
      const left = Math.max(0, x);
      const top = Math.max(0, y);
      const pictureWidth = Math.max(1, Math.min(width, x + renderedWidth) - left);
      const pictureHeight = Math.max(1, Math.min(height, y + renderedHeight) - top);
      return {
        left: (Number(rect.left) || 0) - (Number(parentRect.left) || 0) - (parent?.clientLeft || 0) + (parent?.scrollLeft || 0) + borderLeft + left,
        top: (Number(rect.top) || 0) - (Number(parentRect.top) || 0) - (parent?.clientTop || 0) + (parent?.scrollTop || 0) + borderTop + top,
        width: pictureWidth, height: pictureHeight,
        viewport: { left: left / width * 100, top: top / height * 100,
          width: pictureWidth / width * 100, height: pictureHeight / height * 100 },
        // Match the ASS export's fixed style canvas, not the media resolution.
        scale: Math.min(pictureWidth / 1920, pictureHeight / 1080),
      };
    }

    function presentation(): CaptionsPresentation {
      if (style().format === "ass") {
        return {
          format: "ass", approximate: true, nativeFullscreen: nativeFullscreen(),
          note: nativeFullscreen()
            ? "原生全螢幕使用 WebVTT 備援字幕，部分 ASS 樣式無法完整呈現。"
            : "",
        };
      }
      return { format: "vtt", approximate: false, nativeFullscreen: nativeFullscreen(),
        note: "" };
    }

    function renderControls() {
      if (!panel || destroyed) return;
      panel.classList.add("caption-style-groups");
      panel.replaceChildren();
      controls.clear();
      const definition = schema();
      for (const group of definition.groups) {
        const fields = definition.fields.filter((field) => field.group === group);
        if (!fields.length) continue;
        const section = doc.createElement("div");
        section.className = "caption-style-group";
        const heading = doc.createElement("div");
        heading.className = "caption-style-group-title";
        heading.textContent = options.groupLabels?.[group] || GROUP_LABELS[group as keyof typeof GROUP_LABELS] || group;
        const grid = doc.createElement("div");
        grid.className = "caption-style-grid";
        for (const field of fields) {
          const label = doc.createElement("label");
          label.className = `setting-label caption-style-field ${field.type}`;
          label.setAttribute("for", `${prefix}${field.key}`);
          const caption = doc.createElement("span");
          caption.textContent = field.label;
          const readout = doc.createElement("span");
          readout.className = "caption-style-value";
          readout.id = `${prefix}${field.key}Value`;
          const input = doc.createElement(field.type === "choice" ? "select" : "input") as HTMLInputElement;
          input.id = `${prefix}${field.key}`;
          if (field.type === "choice") {
            for (const [value, text] of field.choices || []) {
              const option = doc.createElement("option");
              option.value = value;
              option.textContent = text;
              input.append(option);
            }
          } else if (field.type === "bool") input.type = "checkbox";
          else if (field.type === "colour") input.type = "color";
          else if (field.type === "int") {
            input.type = "range";
            input.min = String(field.min ?? 0);
            input.max = String(field.max ?? 100);
            input.step = "1";
          } else {
            input.type = "text";
            input.maxLength = field.max_length ?? 64;
          }
          controls.set(field.key, { input, readout });
          label.append(caption, readout, input);
          grid.append(label);
        }
        section.append(heading, grid);
        panel.append(section);
      }
      syncControls();
    }

    function syncControls(settings: CaptionsSettings | undefined = getData()?.settings || {}) {
      const primary = style(settings).values;
      const secondary = style(settings, true).values;
      for (const field of schema().fields) {
        const nodes = controls.get(field.key);
        if (!nodes) continue;
        const isSecondary = field.key.startsWith("secondary_") || field.key === "secondary_color";
        const values = isSecondary ? secondary : primary;
        const key = field.key === "secondary_color" ? "font_color"
          : field.key.startsWith("secondary_") ? field.key.slice("secondary_".length) : field.key;
        if (field.type === "bool") nodes.input.checked = Boolean(values[key]);
        else nodes.input.value = String(values[key] ?? field.default);
        nodes.readout.textContent = styleReadout(field, values[key] ?? field.default);
      }
    }

    function readControls(): CaptionsValues {
      const values = {} as CaptionsValues;
      for (const field of schema().fields) {
        const input = controls.get(field.key)?.input;
        if (input) values[field.key] = field.type === "bool" ? Boolean(input.checked) : input.value;
      }
      return normaliseValues(values, schema());
    }

    function reactToStyleInput(event: Event) {
      if (!(event.target as HTMLInputElement | null)?.id?.startsWith(prefix) || destroyed) return;
      const key = (event.target as HTMLInputElement).id.slice(prefix.length);
      const field = schema().fields.find((item) => item.key === key);
      const nodes = controls.get(key);
      if (!field || nodes?.input !== event.target) return;
      const values = readControls();
      nodes.readout.textContent = styleReadout(field, values[key]);
      options.onStyleInput?.(values, event);
    }

    function removeCueRules() {
      if (cueSheet) {
        for (let index = cueSheet.cssRules.length - 1; index >= 0; index -= 1) {
          if (cueRules.includes(cueSheet.cssRules[index] as CSSStyleRule)) cueSheet.deleteRule(index);
        }
      }
      cueRules = [];
      cueSheet = null;
    }

    function ensureCueRules() {
      // A self-hosted stylesheet is editable through CSSOM under style-src 'self'.
      // Never create an inline <style>, interpolate user CSS, or use cssText.
      const sheet = options.styleSheet || doc.querySelector<HTMLLinkElement>('link[data-vidora-captions]')?.sheet;
      if (!sheet || sheet === cueSheet) return;
      removeCueRules();
      cueSheet = sheet;
      for (const suffix of ["", "(.source)", "(.translation)"]) {
        try {
          const index = sheet.insertRule(`video[data-vidora-caption-engine="${instanceId}"]::cue${suffix} {}`, sheet.cssRules.length);
          cueRules.push(sheet.cssRules[index] as CSSStyleRule);
        } catch { cueRules.push(null); } // Some native players only support the base ::cue selector.
      }
    }

    function nativeCuePaint(currentStyle: CaptionsStyle, layout: CaptionsNativeLayout): Record<string, string> {
      const size = layout.fontSize;
      const outline = COLOUR.test(currentStyle.values.outline_color) ? currentStyle.values.outline_color : "#000000";
      const stroke = Math.min(12, currentStyle.outline, size * 0.1);
      const shadow = Math.min(12, currentStyle.shadow * 2, size * 0.2);
      const effects: string[] = [];
      if (stroke) {
        for (const [x, y] of [[-1, -1], [0, -1], [1, -1], [-1, 0], [1, 0], [-1, 1], [0, 1], [1, 1]]) {
          effects.push(`${x * stroke}px ${y * stroke}px 0 ${outline}`);
        }
      }
      if (shadow) effects.push(`0 ${shadow}px ${shadow}px ${outline}`);
      return {
        fontFamily: fontStack(currentStyle.values.font_family), fontSize: `${size.toFixed(2)}px`,
        fontWeight: currentStyle.values.bold ? "700" : "400", fontStyle: currentStyle.values.italic ? "italic" : "normal",
        color: currentStyle.fontColor, backgroundColor: currentStyle.borderStyle === "outline" ? "transparent" : currentStyle.background,
        textShadow: effects.join(",") || "none", lineHeight: "1.45", letterSpacing: `${currentStyle.values.spacing ?? 0}px`,
        textDecoration: [currentStyle.values.underline ? "underline" : "", currentStyle.values.strikeout ? "line-through" : ""].filter(Boolean).join(" ") || "none",
      };
    }

    function applyNativeStyle(primaryStyle: CaptionsStyle, primaryLayout: CaptionsNativeLayout,
      secondaryStyle: CaptionsStyle, secondaryLayout: CaptionsNativeLayout) {
      ensureCueRules();
      if (cueRules[0]?.style) Object.assign(cueRules[0].style, nativeCuePaint(primaryStyle, primaryLayout));
      if (cueRules[1]?.style) Object.assign(cueRules[1].style, nativeCuePaint(secondaryStyle, secondaryLayout));
      if (cueRules[2]?.style) Object.assign(cueRules[2].style, nativeCuePaint(primaryStyle, primaryLayout));
    }

    function revokePending(url: string) {
      const timer = pendingUrls.get(url);
      if (timer !== undefined) globalThis.clearTimeout(timer);
      pendingUrls.delete(url);
      globalThis.URL?.revokeObjectURL?.(url);
    }

    function clearNativeTrack() {
      if (track?.track) track.track.mode = "disabled";
      track?.removeAttribute?.("src");
      if (trackUrl) globalThis.URL?.revokeObjectURL?.(trackUrl);
      trackUrl = "";
      trackKey = "";
      trackInputs = [];
      cueLines.clear();
      for (const url of pendingUrls.keys()) revokePending(url);
    }

    // The browser paints native cues, so the room the player controls take is
    // written into each cue; the overlay follows the same offset in captions.css.
    // The cues are held on to: one that is let go can come back as another object,
    // and its raised line would then pass for the original.
    let cueLines = new Map<TextTrackCue, LineAndPositionSetting>();
    let liftKey = "";

    function liftNativeCues() {
      const list = track?.track?.cues;
      if (destroyed || !list?.length || track!.track.mode !== "showing") return;
      const picture = pictureBounds();
      const reserved = nativeFullscreen() || !options.container ? 0
        : Number.parseFloat(view.getComputedStyle?.(options.container)?.getPropertyValue?.("--caption-controls-offset")) || 0;
      const edge = 100 - reserved * picture.viewport.height / picture.height;
      const lift = (current: CaptionsStyle) => current.position !== "bottom" ? 0 : Math.max(0,
        picture.viewport.top + (100 - nativeLayout(current, picture).vertical) * picture.viewport.height / 100 - edge);
      const styles = [style(), style(undefined, true)];
      const lifts = styles.map(lift);
      // Two lines at the bottom are one block and move together.
      if (styles.every((current) => current.position === "bottom")) lifts.fill(Math.max(...lifts));
      const key = JSON.stringify(lifts);
      // The previous file's cues stay in the list until the next one has loaded.
      if (key === liftKey && list.length === cueLines.size && cueLines.has(list[0]) && cueLines.has(list[list.length - 1])) return;
      liftKey = key;
      const cues = Array.from(list) as VTTCue[];
      cueLines = new Map(cues.map((cue) => [cue, cueLines.get(cue) ?? cue.line]));
      let moved = false;
      for (const cue of cues) {
        const line = cueLines.get(cue);
        if (typeof line !== "number") continue;
        const raised = Math.max(0, line - lifts[cue.text.startsWith("<c.source>") ? 1 : 0]);
        if (cue.line === raised) continue;
        cue.line = raised;
        moved = true;
      }
      // Chromium leaves the cues of a paused picture where they were painted
      // until the track is shown again.
      if (moved && track!.track.activeCues?.length) {
        track!.track.mode = "hidden";
        track!.track.mode = "showing";
      }
    }

    function syncNativeTrack(data: CaptionsData | null | undefined = getData(), currentStyle: CaptionsStyle = style()): boolean {
      // An audio-only video has no decoded picture under the artwork.
      // Paint its text in the shared overlay while the player is inline.
      const audioOnlyInline = player.dataset?.mediaKind === "audio" && !nativeFullscreen();
      if (destroyed || !track?.track || !data || data.enabled === false || player.hidden || audioOnlyInline) {
        clearNativeTrack();
        return false;
      }
      if (!globalThis.Blob || !globalThis.URL?.createObjectURL) return false;
      const mode = dataMode(data);
      const picture = pictureBounds();
      const layout = nativeLayout(currentStyle, picture);
      const secondaryStyle = style(data.settings, true);
      const secondaryLayout = nativeLayout(secondaryStyle, picture);
      const inputs = [data.segments?.length ? data.segments : null,
        data.translation_cues?.length ? data.translation_cues : null, data.layout];
      const key = JSON.stringify([data.id, data.revision ?? data.current_subtitle_revision ?? 0,
        mode, currentStyle.format, currentStyle.values, secondaryStyle.values, layout.maxEm.toFixed(2), layout.maxLines,
        secondaryLayout.maxEm.toFixed(2), secondaryLayout.maxLines,
        (layout.fontSize / layout.height).toFixed(4), Object.values(layout.viewport).map((value) => value.toFixed(3))]);
      const useNative = currentStyle.format === "vtt" || nativeFullscreen();
      if (key !== trackKey || inputs.some((value, index) => value !== trackInputs[index])) {
        const nextUrl = globalThis.URL.createObjectURL(new globalThis.Blob([
          nativePayload(data, currentStyle, layout, secondaryStyle, secondaryLayout),
        ], { type: "text/vtt;charset=utf-8" }));
        const previous = trackUrl;
        // Hidden, rather than disabled, preloads ASS's fallback before a user
        // enters a native VIDEO fullscreen where its sibling overlay is absent.
        track.track.mode = "hidden";
        track.src = nextUrl;
        trackUrl = nextUrl;
        trackKey = key;
        trackInputs = inputs;
        if (previous) pendingUrls.set(previous, globalThis.setTimeout(() => revokePending(previous), 1500));
      }
      applyNativeStyle(currentStyle, layout, secondaryStyle, secondaryLayout);
      track.track.mode = mode === "none" ? "disabled" : useNative ? "showing" : "hidden";
      liftNativeCues();
      return useNative;
    }

    function overlayVertical(style: CaptionsStyle): number {
      return Math.max(0, Math.min(overlayBounds!.height * 0.2, style.marginVertical * overlayBounds!.scale));
    }

    function applyOverlayStyle(primaryStyle: CaptionsStyle, secondaryStyle: CaptionsStyle, mode: CaptionsDisplayMode) {
      const picture = pictureBounds();
      const key = JSON.stringify([primaryStyle.values, secondaryStyle.values, mode, picture]);
      if (key === overlayKey) return;
      overlayKey = key;
      const scale = picture.scale;
      overlayBounds = { width: picture.width, height: picture.height, scale };
      overlay.classList.toggle("position-top", primaryStyle.position === "top");
      overlay.classList.toggle("position-middle", primaryStyle.position === "middle");
      overlay.classList.toggle("align-left", primaryStyle.horizontal === 0);
      overlay.classList.toggle("align-right", primaryStyle.horizontal === 2);
      overlay.classList.toggle("caption-outline", primaryStyle.borderStyle === "outline" || secondaryStyle.borderStyle === "outline");
      Object.assign(overlay.style, {
        display: "block", left: `${picture.left}px`, top: `${picture.top}px`,
        width: `${picture.width}px`, height: `${picture.height}px`, right: "auto", bottom: "auto",
        gap: "0", transform: "none", transformOrigin: "0 0",
      });
      const languages: Array<[HTMLElement, CaptionsStyle]> = [
        [source, mode === "translated" ? primaryStyle : secondaryStyle],
        [translation, primaryStyle],
      ];
      for (const [line, currentStyle] of languages) {
        const left = Math.max(0, Math.min(picture.width * 0.2, currentStyle.marginLeft * scale));
        const right = Math.max(0, Math.min(picture.width * 0.2, currentStyle.marginRight * scale));
        const vertical = overlayVertical(currentStyle);
        const width = Math.max(1, picture.width - left - right);
        const fontSize = Math.max(1, Math.min(Math.max(12, currentStyle.fontSize * 1.9 * scale),
          (picture.height - vertical * 2) * 0.2, width * 0.25));
        const paddingX = Math.min(9, width * 0.03);
        const paddingY = Math.min(3, picture.height * 0.02);
        const outlineColor = COLOUR.test(currentStyle.values.outline_color) ? currentStyle.values.outline_color : "#000000";
        const verticalPosition = currentStyle.position === "top"
          ? { top: `${vertical}px`, bottom: "auto", translate: "" }
          : currentStyle.position === "middle"
            ? { top: "50%", bottom: "auto", translate: "translateY(-50%) " }
            : { top: "auto", bottom: `calc(${vertical}px + var(--caption-controls-offset, 0px))`, translate: "" };
        line.setAttribute("data-caption-position", currentStyle.position);
        Object.assign(line.style, {
          position: "absolute", display: "block", boxSizing: "border-box", left: `${left}px`, right: `${right}px`,
          width: "auto", maxWidth: `${width}px`, top: verticalPosition.top, bottom: verticalPosition.bottom,
          textAlign: currentStyle.horizontal === 0 ? "left" : currentStyle.horizontal === 1 ? "center" : "right",
          fontSize: `${fontSize}px`, fontFamily: fontStack(currentStyle.values.font_family),
          fontWeight: currentStyle.values.bold ? "700" : "400", fontStyle: currentStyle.values.italic ? "italic" : "normal",
          color: currentStyle.fontColor, backgroundColor: currentStyle.borderStyle === "outline" ? "transparent" : currentStyle.background,
          webkitTextStroke: currentStyle.outline && currentStyle.borderStyle === "outline"
            ? `${currentStyle.outline * scale}px ${outlineColor}` : "0 transparent",
          textShadow: currentStyle.shadow ? `0 ${currentStyle.shadow * scale}px ${Math.max(1, currentStyle.shadow * scale)}px ${outlineColor}` : "none",
          padding: currentStyle.borderStyle === "outline" ? "0" : `${paddingY}px ${paddingX}px`,
          letterSpacing: `${currentStyle.values.spacing ?? 0}px`,
          transform: `${verticalPosition.translate}scale(${(currentStyle.values.scale_x ?? 100) / 100}, ${(currentStyle.values.scale_y ?? 100) / 100}) rotate(${currentStyle.values.rotation ?? 0}deg)`,
          textDecoration: [currentStyle.values.underline ? "underline" : "", currentStyle.values.strikeout ? "line-through" : ""].filter(Boolean).join(" ") || "none",
          transition: "",
        });
      }
    }

    function stackOverlay(primaryStyle: CaptionsStyle, secondaryStyle: CaptionsStyle, mode: CaptionsDisplayMode) {
      if (mode !== "bilingual" || source.hidden || translation.hidden || primaryStyle.position !== secondaryStyle.position) return;
      source.style.transition = "none";
      translation.style.transition = "none";
      overlay.style.transform = "none";
      const frame = overlay.getBoundingClientRect?.();
      if (!frame?.height || !overlayBounds) return;
      const cssScaleY = frame.height / overlayBounds.height;
      const translationHeight = translation.getBoundingClientRect().height / cssScaleY;
      const sourceHeight = source.getBoundingClientRect().height / cssScaleY;
      const gap = Math.min(4, overlayBounds.height * 0.02);
      if (primaryStyle.position === "top") {
        const top = overlayVertical(primaryStyle);
        translation.style.top = `${top}px`;
        translation.style.bottom = "auto";
        source.style.top = `${Math.max(overlayVertical(secondaryStyle), top + translationHeight + gap)}px`;
        source.style.bottom = "auto";
      } else if (primaryStyle.position === "middle") {
        const totalHeight = translationHeight + sourceHeight + gap;
        translation.style.top = `calc(50% - ${totalHeight / 2}px)`;
        translation.style.bottom = "auto";
        source.style.top = `calc(50% + ${(translationHeight + gap - sourceHeight) / 2}px)`;
        source.style.bottom = "auto";
      } else {
        const bottom = Math.max(overlayVertical(secondaryStyle) + sourceHeight + gap, overlayVertical(primaryStyle));
        translation.style.top = "auto";
        translation.style.bottom = `calc(${bottom}px + var(--caption-controls-offset, 0px))`;
        source.style.top = "auto";
        source.style.bottom = `calc(${overlayVertical(secondaryStyle)}px + var(--caption-controls-offset, 0px))`;
      }
    }

    function fitOverlay(primaryStyle: CaptionsStyle, secondaryStyle: CaptionsStyle, mode: CaptionsDisplayMode): number | undefined {
      // Measure painted text, not just the flex boxes: inline ASS sizes and
      // transforms can extend beyond their wrapping boxes in either direction.
      overlay.style.transform = "none";
      const frame = overlay.getBoundingClientRect?.();
      if (!frame?.width || !frame.height) return;
      const cssScaleX = frame.width / overlayBounds!.width;
      const cssScaleY = frame.height / overlayBounds!.height;
      const rects: Array<{ left: number; top: number; right: number; bottom: number }> = [];
      for (const element of [source, translation].filter((node) => !node.hidden)) {
        const currentStyle = element === source && mode !== "translated" ? secondaryStyle : primaryStyle;
        // DOM rectangles omit strokes and shadows, including their transforms.
        const stroke = currentStyle.borderStyle === "outline" ? currentStyle.outline * overlayBounds!.scale : 0;
        const shadow = currentStyle.shadow * overlayBounds!.scale;
        const effects = stroke + (shadow ? shadow + 2 * Math.max(1, shadow) : 0);
        const rotation = (currentStyle.values.rotation || 0) * Math.PI / 180;
        const effectScale = Math.max(currentStyle.values.scale_x ?? 100, currentStyle.values.scale_y ?? 100) / 100
          * (Math.abs(Math.cos(rotation)) + Math.abs(Math.sin(rotation)));
        const outsetX = effects * effectScale * cssScaleX;
        const outsetY = effects * effectScale * cssScaleY;
        const include = (rect: DOMRect | undefined) => {
          if (rect?.width && rect.height) rects.push({ left: rect.left - outsetX, top: rect.top - outsetY,
            right: rect.left + rect.width + outsetX, bottom: rect.top + rect.height + outsetY });
        };
        include(element.getBoundingClientRect?.());
        const range = doc.createRange?.();
        if (range) {
          range.selectNodeContents(element);
          include(range.getBoundingClientRect());
          range.detach?.();
        }
      }
      if (!rects.length) return;
      const left = Math.min(...rects.map((rect) => rect.left));
      const top = Math.min(...rects.map((rect) => rect.top));
      const width = Math.max(...rects.map((rect) => rect.right)) - left;
      const height = Math.max(...rects.map((rect) => rect.bottom)) - top;
      if (![left, top, width, height].every(Number.isFinite) || width <= 0 || height <= 0) return;
      // Reserve the controls' space on audio artwork even while they fade.
      const timeline = player.dataset?.mediaKind === "audio"
        ? options.container?.querySelector(".player-timeline")?.getBoundingClientRect() : undefined;
      const captionHeight = timeline?.height && timeline.top > frame.top
        ? Math.min(frame.height, timeline.top - frame.top) : frame.height;
      const inset = Math.min(4, frame.width / 2, frame.height / 2);
      const availableWidth = Math.max(1, frame.width - inset * 2);
      const availableHeight = Math.max(1, captionHeight - inset * 2);
      const scale = Math.min(1, availableWidth / width, availableHeight / height);
      const anchorStyle = !translation.hidden || mode === "translated" ? primaryStyle : secondaryStyle;
      const x = inset + (availableWidth - width * scale) * anchorStyle.horizontal / 2 - (left - frame.left) * scale;
      const alignment = anchorStyle.position === "top" ? 0 : anchorStyle.position === "middle" ? 0.5 : 1;
      const y = inset + (availableHeight - height * scale) * alignment - (top - frame.top) * scale;
      overlay.style.transform = `translate(${x / cssScaleX}px, ${y / cssScaleY}px) scale(${scale})`;
      return scale;
    }

    function appendAssText(parent: HTMLElement, text: string, currentStyle: CaptionsStyle) {
      const raw = String(text ?? "");
      const pattern = currentStyle.format === "ass" && currentStyle.values.inline_font_scale ? /\{\\fs(\d+(?:\.\d+)?)\}/g : null;
      if (!pattern) { parent.append(doc.createTextNode(raw)); return; }
      const scale = pictureBounds().scale;
      let cursor = 0;
      let size: string | null = null;
      const append = (text: string) => {
        if (size == null) parent.append(doc.createTextNode(text));
        else {
          const span = doc.createElement("span");
          span.className = "caption-inline-run";
          span.style.fontSize = `${Math.max(1, Math.min(400, Number(size))) * 1.9 * scale}px`;
          span.textContent = text;
          parent.append(span);
        }
      };
      for (const match of raw.matchAll(pattern)) {
        if (match.index > cursor) append(raw.slice(cursor, match.index));
        size = match[1];
        cursor = match.index + match[0].length;
      }
      if (cursor < raw.length) append(raw.slice(cursor));
    }

    function pages(text: string, element: HTMLElement): string[] {
      const raw = String(text ?? "");
      if (!raw) return [""];
      const picture = pictureBounds();
      const width = Number.parseFloat(element?.style?.maxWidth) || overlayBounds?.width || picture.width * 0.82;
      const height = overlayBounds?.height || picture.height * 0.8;
      const fontPx = Math.max(1, Number.parseFloat(element?.style?.fontSize) || 22);
      const bilingual = dataMode(getData()) === "bilingual";
      const padding = (element?.style?.padding || "3px 9px").split(/\s+/).map(Number.parseFloat);
      const paddingY = padding[0] || 0;
      const paddingX = padding[1] ?? paddingY;
      const otherLanguage = bilingual ? (element === source ? 1 / SOURCE_FONT_SCALE : SOURCE_FONT_SCALE) : 0;
      const data = getData();
      const currentStyle = style(data?.settings, element === source && dataMode(data) !== "translated");
      // The style's line budget, unless the picture is too short to hold it.
      const maxLines = Math.max(1, Math.min(currentStyle.maxLines, Math.floor((height - paddingY * (bilingual ? 4 : 2) - 4)
        / (fontPx * 1.45 * (1 + otherLanguage)))));
      const spacing = Math.max(0, Number.parseFloat(element?.style?.letterSpacing) || 0);
      const maxEm = Math.max(0.1, (width - paddingX * 2) / (fontPx + spacing * 2) * 0.9);
      const protectInline = currentStyle.format === "ass" && currentStyle.values.inline_font_scale;
      const translated = element === translation || dataMode(data) === "translated";
      const key = `${translated}\u0000${maxEm.toFixed(2)}\u0000${maxLines}\u0000${currentStyle.lineUnits}\u0000${protectInline}\u0000${raw}`;
      if (paginationCache.has(key)) return paginationCache.get(key)!;
      const result = captionPages(raw, maxEm, maxLines, protectInline, currentStyle.lineUnits, translated);
      if (paginationCache.size >= 160) paginationCache.clear();
      paginationCache.set(key, result);
      return result;
    }

    /** The page shown at this moment: pages share the cue's time by text width. */
    function pageAt<T>(parts: T[], weights: number[], timing: CaptionsTiming, milliseconds: number): T {
      const edges = pageBoundaries(weights, timing.end_ms - timing.start_ms, dataMode(getData()) === "bilingual");
      for (let index = 0; index < parts.length; index += 1) {
        if (milliseconds < timing.start_ms + edges[index + 1]) return parts[index];
      }
      return parts[parts.length - 1];
    }

    function timed(timing: CaptionsTiming | null | undefined): timing is CaptionsTiming {
      return Number.isFinite(Number(timing?.start_ms)) && Number.isFinite(Number(timing?.end_ms))
        && timing!.end_ms > timing!.start_ms;
    }

    function pageText(text: string, element: HTMLElement, timing: CaptionsTiming | null | undefined, milliseconds: number): string {
      if (!text || !timed(timing)) return text;
      const parts = readingPages(pages(text, element), timing.end_ms - timing.start_ms);
      if (parts.length <= 1) return parts[0] ?? text;
      pagedThisRender = true;
      return pageAt(parts, parts.map((part) => Math.max(1, captionMeasure(part))), timing, milliseconds);
    }

    /**
     * Approved line breaks are never re-flowed, but more approved lines than
     * the style shows at once are paged in groups of its line budget.
     */
    function approvedPage(lines: string[], timing: CaptionsTiming | null | undefined, milliseconds: number,
      currentStyle: CaptionsStyle): string[] {
      if (!timed(timing)) return lines;
      const count = Math.min(Math.ceil(lines.length / (currentStyle.maxLines || 1)), Math.floor((timing.end_ms - timing.start_ms) / 1000));
      if (count <= 1) return lines;
      const groups = distributeLines(lines, count);
      pagedThisRender = true;
      return pageAt(groups, groups.map((group) => Math.max(1, captionMeasure(group.join("\n")))), timing, milliseconds);
    }

    function renderLines(element: HTMLElement, lines: string[], approved: boolean, timing: CaptionsTiming | null | undefined, milliseconds: number, currentStyle: CaptionsStyle, paginateApproved = false): string {
      element.replaceChildren();
      element.classList.toggle("approved-layout-lines", approved);
      let painted: string;
      if (approved) {
        const displayed = paginateApproved
          ? pageText(lines.join("\n"), element, timing, milliseconds).split("\n")
          : approvedPage(lines, timing, milliseconds, currentStyle);
        for (const line of displayed) {
          const node = doc.createElement("span");
          node.className = "caption-line";
          appendAssText(node, line, currentStyle);
          element.append(node);
        }
        painted = displayed.join("\n");
      } else {
        painted = pageText(lines.join("\n"), element, timing, milliseconds);
        appendAssText(element, painted, currentStyle);
      }
      element.hidden = !lines.join("");
      return painted;
    }

    // Playback ticks skip rendering while the visible cue, settings and size are unchanged.
    // Every other caller goes through render(), which always redraws and refreshes the cache.
    let tickCache: { key: string; id: unknown; revision: unknown; layout: unknown; durationMs: unknown;
      segments: unknown; cues: unknown; segment: unknown; cue: unknown; pages: [string, string] | null } | null = null;
    let pagedThisRender = false;

    function tickKey(data: CaptionsData, snapshot: CaptionsSnapshot): string {
      // Size is deliberately absent: size changes arrive through the
      // ResizeObserver/resize listeners that re-render, while reading
      // clientWidth here would force layout on every tick because the player
      // controls rewrite timeline styles first.
      return [dataMode(data), JSON.stringify(data.settings ?? null), nativeEventFullscreen,
        snapshot.sourceLines.join("\n"), snapshot.translatedLines.join("\n"),
        snapshot.sourceApproved, snapshot.translatedApproved].join("\u0000");
    }

    // The exact strings renderLines paints for plain (non-approved) content;
    // pagination interpolates pages over time, so ticks compare against these.
    function elementPages(snapshot: CaptionsSnapshot, milliseconds: number): [string, string] {
      const translatedOnly = snapshot.mode === "translated";
      return [pageText((translatedOnly ? snapshot.translatedLines : snapshot.sourceLines).join("\n"), source,
        translatedOnly ? snapshot.translationTiming : snapshot.sourceTiming, milliseconds),
      pageText(snapshot.translatedLines.join("\n"), translation, snapshot.translationTiming, milliseconds)];
    }

    function tick() {
      const data = getData();
      if (tickCache && data && !destroyed && !player.hidden
          && data.layout === tickCache.layout && data.duration_ms === tickCache.durationMs
          && data.id === tickCache.id
          && (data.revision ?? data.current_subtitle_revision ?? 0) === tickCache.revision
          && (data.segments?.length ? data.segments : null) === tickCache.segments
          && (data.translation_cues?.length ? data.translation_cues : null) === tickCache.cues) {
        const milliseconds = player.currentTime * 1000;
        const snapshot = selectCaption(data, milliseconds);
        if (snapshot.segment === tickCache.segment && snapshot.translationCue === tickCache.cue
            && tickKey(data, snapshot) === tickCache.key) {
          if (!pagedThisRender) return;
          const pages = tickCache.pages;
          if (pages) {
            const current = elementPages(snapshot, milliseconds);
            if (current[0] === pages[0] && current[1] === pages[1]) return;
          }
        }
      }
      render();
    }

    function render() {
      tickCache = null;
      if (destroyed) return;
      pagedThisRender = false;
      const data = getData();
      if (!data || data.enabled === false || player.hidden) {
        clearNativeTrack();
        overlay.hidden = true;
        return;
      }
      const currentStyle = style(data.settings);
      const secondaryStyle = style(data.settings, true);
      const mode = dataMode(data);
      const sourceStyle = mode === "translated" ? currentStyle : secondaryStyle;
      applyOverlayStyle(currentStyle, secondaryStyle, mode);
      const info = presentation();
      const nextPresentationKey = JSON.stringify(info);
      if (nextPresentationKey !== presentationKey) {
        presentationKey = nextPresentationKey;
        options.onPresentationChange?.(info);
      }
      const milliseconds = player.currentTime * 1000;
      const snapshot = selectCaption(data, milliseconds);
      const cacheTick = (pages: [string, string] | null) => {
        tickCache = { key: tickKey(data, snapshot), id: data.id, revision: data.revision ?? data.current_subtitle_revision ?? 0,
          layout: data.layout, durationMs: data.duration_ms,
          segments: data.segments?.length ? data.segments : null,
          cues: data.translation_cues?.length ? data.translation_cues : null,
          segment: snapshot.segment, cue: snapshot.translationCue, pages };
      };
      if (syncNativeTrack(data, currentStyle) || mode === "none") { overlay.hidden = true; cacheTick(null); return; }
      const translatedOnly = mode === "translated";
      const renderText = (paginateApproved = false): [string, string] => {
        const sourceText = renderLines(source, translatedOnly ? snapshot.translatedLines : snapshot.sourceLines,
          translatedOnly ? snapshot.translatedApproved : snapshot.sourceApproved,
          translatedOnly ? snapshot.translationTiming : snapshot.sourceTiming, milliseconds, sourceStyle, paginateApproved);
        const translationText = renderLines(translation, snapshot.translatedLines, snapshot.translatedApproved,
          snapshot.translationTiming, milliseconds, currentStyle, paginateApproved);
        translation.hidden = mode !== "bilingual" || translation.hidden;
        return [sourceText, translationText];
      };
      let painted = renderText();
      overlay.hidden = source.hidden && translation.hidden;
      if (!overlay.hidden) {
        stackOverlay(currentStyle, secondaryStyle, mode);
        if (fitOverlay(currentStyle, secondaryStyle, mode)! < 0.75 && (snapshot.sourceApproved || snapshot.translatedApproved)) {
          // Keep approved breaks unless fitting would make them hard to read.
          // Pagination changes playback only, never the saved layout or snapshot.
          painted = renderText(true);
          stackOverlay(currentStyle, secondaryStyle, mode);
          fitOverlay(currentStyle, secondaryStyle, mode);
        }
      }
      // Only plain content paginates over time; approved layouts repaint fully.
      cacheTick(!snapshot.sourceApproved && !snapshot.translatedApproved ? painted : null);
    }

    function apply() { if (!destroyed) { syncControls(); render(); } }
    function clear() {
      clearNativeTrack();
      paginationCache.clear();
      overlayKey = "";
      tickCache = null;
      overlay.hidden = true;
      source.replaceChildren();
      translation.replaceChildren();
    }

    const resize = () => {
      if (destroyed || pendingResize !== null) return;
      const callback = () => { pendingResize = null; render(); };
      pendingResize = view.requestAnimationFrame ? view.requestAnimationFrame(callback) : globalThis.setTimeout(callback, 0);
    };
    listen(panel, "input", reactToStyleInput);
    listen(panel, "change", reactToStyleInput);
    listen(player, "timeupdate", tick);
    listen(player, "seeked", render);
    listen(player, "loadedmetadata", render);
    listen(player, "resize", render);
    listen(doc.fonts, "loadingdone", resize);
    listen(player, "webkitbeginfullscreen", () => { nativeEventFullscreen = true; render(); });
    listen(player, "webkitendfullscreen", () => { nativeEventFullscreen = false; render(); });
    listen(player, "webkitpresentationmodechanged", () => {
      nativeEventFullscreen = player.webkitPresentationMode === "fullscreen";
      render();
    });
    const documentFullscreenChanged = () => { nativeEventFullscreen = null; render(); };
    listen(doc, "fullscreenchange", documentFullscreenChanged);
    listen(doc, "webkitfullscreenchange", documentFullscreenChanged);
    listen(view, "resize", resize);
    listen(track, "load", () => {
      for (const url of pendingUrls.keys()) revokePending(url);
      render();
    });
    const observer = globalThis.ResizeObserver ? new globalThis.ResizeObserver(resize) : null;
    observer?.observe(player);
    if (options.container && options.container !== player) observer?.observe(options.container);
    // The controls announce themselves through the container's classes.
    const controlsObserver = options.container && globalThis.MutationObserver ? new globalThis.MutationObserver(liftNativeCues) : null;
    controlsObserver?.observe(options.container!, { attributes: true, attributeFilter: ["class"] });

    return Object.freeze({
      schema, style, presentation, renderControls, syncControls, readControls, apply, render, clear,
      defaults: (): Record<string, CaptionsFieldValue> => Object.fromEntries(schema().fields.map((field): [string, CaptionsFieldValue] => [field.key, field.default])),
      setData(data: CaptionsData | CaptionsDataProvider | null | undefined) { dataSource = data; apply(); },
      invalidate() { trackKey = ""; overlayKey = ""; tickCache = null; paginationCache.clear(); },
      snapshot: (milliseconds = player.currentTime * 1000) => selectCaption(getData(), milliseconds),
      nativePayload: () => {
        const picture = pictureBounds();
        const primaryStyle = style();
        const secondaryStyle = style(undefined, true);
        return nativePayload(getData(), primaryStyle, nativeLayout(primaryStyle, picture), secondaryStyle,
          nativeLayout(secondaryStyle, picture));
      },
      syncNativeTrack, pages,
      destroy() {
        if (destroyed) return;
        destroyed = true;
        clear();
        removers.forEach((remove) => remove());
        observer?.disconnect();
        controlsObserver?.disconnect();
        if (pendingResize !== null) {
          // The handle mirrors how it was scheduled: rAF id vs timer id.
          if (view.cancelAnimationFrame && typeof pendingResize === "number") {
            view.cancelAnimationFrame(pendingResize);
          } else {
            globalThis.clearTimeout(pendingResize);
          }
        }
        removeCueRules();
        if (player.getAttribute("data-vidora-caption-engine") === instanceId) player.removeAttribute("data-vidora-caption-engine");
      },
    });
  }

  (globalThis as typeof globalThis & { VidoraCaptions: CaptionsGlobalApi }).VidoraCaptions = Object.freeze({
    create, styleSchema, normaliseValues, normaliseStyle, captionMode, playbackMode, canonicalLanguage, layoutLanguage,
    layoutItems, layoutCueFor, layoutLines, selectCaption, nativePayload, SOURCE_FONT_SCALE, MISSING_TRANSLATION,
  });
})();
