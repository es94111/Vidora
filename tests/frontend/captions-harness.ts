import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";

interface CaptionsHarnessSchemaField {
  key: string;
  type: string;
  default?: number | string | boolean;
  min?: number;
  max?: number;
}
interface CaptionsHarnessSchema {
  fields: CaptionsHarnessSchemaField[];
  groups: string[];
}
interface CaptionsHarnessSchemaFields {
  fields: CaptionsHarnessSchemaField[];
}
interface CaptionsHarnessNormalisationCase {
  settings: Record<string, unknown>;
  expected: Record<string, unknown>;
}
interface CaptionsHarnessFixtures {
  schema: CaptionsHarnessSchema;
  normalisationCases: CaptionsHarnessNormalisationCase[];
}
interface CaptionsHarnessCaptionSettings {
  caption_format?: string;
  caption_language_override?: string;
  caption_mode?: string;
  font_size?: number | string | number[];
  font_family?: string;
  font_color?: string;
  outline_color?: string;
  background_color?: string;
  outline_width?: number;
  shadow_depth?: number;
  margin_l?: number;
  margin_r?: number;
  margin_v?: number;
  rotation?: number | string;
  scale_x?: number;
  scale_y?: number;
  spacing?: number;
  inline_font_scale?: boolean;
  caption_alignment?: number;
  [key: string]: unknown;
}
interface CaptionsHarnessCaptionSegment {
  id: number;
  ordinal?: number;
  start_ms: number;
  end_ms: number;
  source_text: string;
  translated_text?: string;
  speaker?: string;
}
interface CaptionsHarnessTranslationCue {
  id: number;
  start_ms: number;
  end_ms: number;
  text: string;
  source_text?: string;
  source_segment_ids?: Array<string | number>;
}
interface CaptionsHarnessLayoutEntry {
  cue_id: number;
  source?: { raw_lines: string[] };
  translated?: { raw_lines: string[] };
  source_lines?: string[];
  translated_lines?: string[];
}
interface CaptionsHarnessCaptionData {
  id: string;
  revision: number;
  duration_ms: number;
  settings: CaptionsHarnessCaptionSettings;
  segments: CaptionsHarnessCaptionSegment[];
  translation_cues: CaptionsHarnessTranslationCue[];
  layout: { layouts: CaptionsHarnessLayoutEntry[] } | null;
  mode?: string;
  enabled?: boolean;
}
interface CaptionsHarnessLanguageLayout {
  language_mode: string;
}
interface CaptionsHarnessTextStyle {
  fontSize: string;
}
interface CaptionsHarnessSnapshot {
  mode: string;
  sourceLines: string[];
  translatedLines: string[];
  translationTiming?: { start_ms: number; end_ms: number } | null;
}
interface CaptionsHarnessPresentation {
  note: string;
  nativeFullscreen: boolean;
}
interface CaptionsHarnessEngineHooks {
  onStyleInput?: (values: CaptionsHarnessCaptionSettings) => void;
  onPresentationChange?: (info: CaptionsHarnessPresentation) => void;
}
interface CaptionsHarnessCreateOptions extends CaptionsHarnessEngineHooks {
  player: CaptionsHarnessElement;
  overlay: CaptionsHarnessElement;
  source: CaptionsHarnessElement;
  translation: CaptionsHarnessElement;
  track: CaptionsHarnessElement;
  panel: CaptionsHarnessElement;
  container: CaptionsHarnessElement;
  controlPrefix: string;
  schema: CaptionsHarnessSchema;
  data: CaptionsHarnessCaptionData | (() => CaptionsHarnessCaptionData);
}
interface CaptionsHarnessEngine {
  apply(): void;
  destroy(): void;
  invalidate(): void;
  render(): void;
  renderControls(): void;
  clear(): void;
  setData(data: CaptionsHarnessCaptionData): void;
  nativePayload(): string;
  pages(text: string, element: CaptionsHarnessElement): string[];
  readControls(): CaptionsHarnessCaptionSettings;
  snapshot(ms?: number): CaptionsHarnessSnapshot;
  presentation(): CaptionsHarnessPresentation;
}
interface CaptionsHarnessCaptionsApi {
  create(options: CaptionsHarnessCreateOptions): CaptionsHarnessEngine;
  normaliseValues(settings: Record<string, unknown>, schema: CaptionsHarnessSchema): CaptionsHarnessCaptionSettings;
  normaliseStyle(settings: CaptionsHarnessCaptionSettings | null, schema: CaptionsHarnessSchema): CaptionsHarnessTextStyle;
  captionMode(settings: CaptionsHarnessCaptionSettings | null, layout: CaptionsHarnessLanguageLayout | null): string;
  playbackMode(settings: CaptionsHarnessCaptionSettings | null, layout: CaptionsHarnessLanguageLayout | null): string;
  styleSchema(schema: CaptionsHarnessSchemaFields): CaptionsHarnessSchemaFields;
}
type CaptionsHarnessCallback = () => void;
type CaptionsHarnessElement = Element;
interface CaptionsHarnessEventInit {
  target?: CaptionsHarnessElement | { id: string; value: string };
}
type CaptionsHarnessListener = (event: CaptionsHarnessEventInit) => void;
interface CaptionsHarnessEventTarget {
  addEventListener(name: string, listener: CaptionsHarnessListener): void;
  removeEventListener(name: string, listener: CaptionsHarnessListener): void;
  dispatch(name: string, event?: CaptionsHarnessEventInit): void;
  readonly listenerCount: number;
}
interface CaptionsHarnessTextNode {
  nodeType: number;
  textContent: string;
  children?: undefined;
  className?: string;
  style?: CaptionsHarnessStyle;
  parentElement?: CaptionsHarnessElement;
}
type CaptionsHarnessChild = CaptionsHarnessElement | CaptionsHarnessTextNode;
interface CaptionsHarnessClassList {
  contains(value: string): boolean;
  add(...values: string[]): void;
  remove(...values: string[]): void;
  toggle(value: string, force?: boolean): boolean;
}
interface CaptionsHarnessStyle {
  cssText: string;
  color: string;
  fontFamily: string;
  fontSize: string;
  transform: string;
  left: string;
  top: string;
  width: string;
  height: string;
  [key: string]: string;
}
interface CaptionsHarnessRect {
  left: number;
  top: number;
  width: number;
  height: number;
  right?: number;
  bottom?: number;
}
interface CaptionsHarnessComputedStyle {
  objectFit: string;
  objectPosition: string;
  getPropertyValue?(name: string): string;
}
interface CaptionsHarnessVttCue {
  line: number | "auto";
  text: string;
}
interface CaptionsHarnessTextTrack {
  mode: string;
  cues?: CaptionsHarnessVttCue[];
  activeCues?: CaptionsHarnessVttCue[];
}
interface CaptionsHarnessMutationObserver {
  callback: CaptionsHarnessCallback;
  disconnected: boolean;
  target?: CaptionsHarnessElement;
  observe(target: CaptionsHarnessElement): void;
  disconnect(): void;
}
interface CaptionsHarnessRangeStub {
  selectNodeContents(node?: CaptionsHarnessChild): void;
  getBoundingClientRect(): CaptionsHarnessRect;
}
interface CaptionsHarnessStyleSheetRule {
  selectorText: string;
  style: CaptionsHarnessStyle;
}
interface CaptionsHarnessStyleSheet {
  cssRules: CaptionsHarnessStyleSheetRule[];
  insertRule(text: string, index: number): number;
  deleteRule(index: number): void;
}
interface CaptionsHarnessWindow {
  addEventListener(name: string, listener: CaptionsHarnessListener): void;
  removeEventListener(name: string, listener: CaptionsHarnessListener): void;
  dispatch(name: string, event?: CaptionsHarnessEventInit): void;
  readonly listenerCount: number;
  getComputedStyle(element: CaptionsHarnessElement): CaptionsHarnessComputedStyle;
  requestAnimationFrame(callback: CaptionsHarnessCallback): number;
  cancelAnimationFrame(id: number): void;
}
interface CaptionsHarnessDocument {
  addEventListener(name: string, listener: CaptionsHarnessListener): void;
  removeEventListener(name: string, listener: CaptionsHarnessListener): void;
  dispatch(name: string, event?: CaptionsHarnessEventInit): void;
  readonly listenerCount: number;
  defaultView: CaptionsHarnessWindow;
  fonts: CaptionsHarnessEventTarget;
  fullscreenElement: CaptionsHarnessElement | null;
  webkitFullscreenElement: CaptionsHarnessElement | null;
  createElement(tag: string): CaptionsHarnessElement;
  createTextNode(value: string): CaptionsHarnessTextNode;
  querySelector(selector: string): { sheet: CaptionsHarnessStyleSheet } | null;
  createRange?: () => CaptionsHarnessRangeStub;
  [key: string]: unknown;
}
interface CaptionsHarnessResizeObserver {
  callback: CaptionsHarnessCallback;
  disconnected: boolean;
  target?: CaptionsHarnessElement;
  observe(target: CaptionsHarnessElement): void;
  disconnect(): void;
}
interface CaptionsHarnessUrlApi {
  createObjectURL(value: Blob): string;
  revokeObjectURL(url: string): void;
}
interface CaptionsHarnessSandbox {
  document: CaptionsHarnessDocument;
  window: CaptionsHarnessWindow;
  Blob?: typeof Blob;
  URL?: CaptionsHarnessUrlApi;
  setTimeout(callback: CaptionsHarnessCallback): number;
  clearTimeout(id: number): void;
  ResizeObserver: new (callback: CaptionsHarnessCallback) => CaptionsHarnessResizeObserver;
  MutationObserver: new (callback: CaptionsHarnessCallback) => CaptionsHarnessMutationObserver;
  fetch(): never;
  console: typeof console;
}

const moduleSource = readFileSync(new URL("../../static/captions.js", import.meta.url), "utf8");
const { schema, normalisationCases } = JSON.parse(readFileSync(0, "utf8")) as CaptionsHarnessFixtures;
const plain = <T>(value: T): T => JSON.parse(JSON.stringify(value));
let checks = 0;
const check = async (name: string, action: () => void | Promise<void>) => {
  await action();
  checks += 1;
  console.log(`CAPTIONS_OK ${name}`);
};

class Target implements CaptionsHarnessEventTarget {
  listeners = new Map<string, Set<CaptionsHarnessListener>>();
  addEventListener(name: string, listener: CaptionsHarnessListener) {
    if (!this.listeners.has(name)) this.listeners.set(name, new Set());
    this.listeners.get(name)!.add(listener);
  }
  removeEventListener(name: string, listener: CaptionsHarnessListener) { this.listeners.get(name)?.delete(listener); }
  dispatch(name: string, event: CaptionsHarnessEventInit = {}) { for (const listener of this.listeners.get(name) || []) listener(event); }
  get listenerCount() { return [...this.listeners.values()].reduce((sum, items) => sum + items.size, 0); }
}

const safeStyle = (): CaptionsHarnessStyle => Object.defineProperty({}, "cssText", { set() { assert.fail("No interpolated CSS text"); } }) as CaptionsHarnessStyle;
class Element extends Target {
  declare tagName: string; declare ownerDocument: CaptionsHarnessDocument; declare attributes: Map<string, string>; declare children: CaptionsHarnessChild[];
  declare style: CaptionsHarnessStyle; declare className: string; declare hidden: boolean; declare value: string;
  declare id: string; declare width: number; declare height: number; declare classList: CaptionsHarnessClassList;
  declare src: string; declare left: number; declare top: number;
  declare videoWidth: number; declare videoHeight: number;
  declare track: CaptionsHarnessTextTrack;
  declare computedStyle?: CaptionsHarnessComputedStyle;
  declare offsetParent?: CaptionsHarnessElement;
  declare parentElement?: CaptionsHarnessElement;
  declare webkitPresentationMode?: string;
  declare webkitDisplayingFullscreen?: boolean;
  constructor(tag: string, doc: CaptionsHarnessDocument) {
    super();
    this.tagName = tag.toUpperCase(); this.ownerDocument = doc;
    this.attributes = new Map(); this.children = []; this.style = safeStyle();
    this.className = ""; this.hidden = false; this.value = ""; this.id = "";
    this.width = 640; this.height = 360;
    this.classList = {
      contains: (value: string) => this.className.split(/\s+/).includes(value),
      add: (...values: string[]) => { this.className = [...new Set([...this.className.split(/\s+/).filter(Boolean), ...values])].join(" "); },
      remove: (...values: string[]) => { this.className = this.className.split(/\s+/).filter((name) => !values.includes(name)).join(" "); },
      toggle: (value: string, force?: boolean) => {
        const enabled = force === undefined ? !this.classList.contains(value) : force;
        this.classList[enabled ? "add" : "remove"](value);
        return enabled;
      },
    };
  }
  setAttribute(name: string, value: string | number) { assert.notEqual(name, "style"); this.attributes.set(name, String(value)); }
  getAttribute(name: string) { return this.attributes.get(name) ?? null; }
  removeAttribute(name: string) { this.attributes.delete(name); if (name === "src") this.src = ""; }
  append(...children: CaptionsHarnessChild[]) { children.forEach((child) => { child.parentElement = this; }); this.children.push(...children); }
  replaceChildren(...children: CaptionsHarnessChild[]) { this.children = []; this.append(...children); }
  set textContent(value: string) { this.children = [{ nodeType: 3, textContent: String(value) }]; }
  get textContent() { return this.children.map((child) => child.textContent).join(""); }
  set innerHTML(_: string) { assert.fail("Caption text must not become HTML"); }
  getBoundingClientRect(): CaptionsHarnessRect {
    const left = this.left || 0; const top = this.top || 0;
    return { left, top, width: this.width, height: this.height, right: left + this.width, bottom: top + this.height };
  }
}

function environment({ native = true, blob = true, sheet = true }: { native?: boolean; blob?: boolean; sheet?: boolean } = {}) {
  const doc = new Target() as unknown as CaptionsHarnessDocument;
  const view = new Target() as unknown as CaptionsHarnessWindow;
  const timers = new Map<number, CaptionsHarnessCallback>();
  const frames = new Map<number, CaptionsHarnessCallback>();
  const observers: CaptionsHarnessResizeObserver[] = [];
  const classObservers: CaptionsHarnessMutationObserver[] = [];
  const blobs = new Map<string, Blob>();
  const revoked: string[] = [];
  let nextTimer = 0;
  let created = 0;
  const styleSheet: CaptionsHarnessStyleSheet = {
    cssRules: [],
    insertRule(text: string, index: number) {
      assert.match(text, /^video\[data-vidora-caption-engine="vc\d+"\]::cue(?:\(\.(?:source|translation)\))? \{\}$/);
      this.cssRules.splice(index, 0, { selectorText: text.split(" {")[0], style: safeStyle() });
      return index;
    },
    deleteRule(index: number) { this.cssRules.splice(index, 1); },
  };
  doc.defaultView = view;
  doc.fonts = new Target();
  view.getComputedStyle = (element: CaptionsHarnessElement) => element.computedStyle || { objectFit: "contain", objectPosition: "50% 50%" };
  doc.fullscreenElement = null;
  doc.webkitFullscreenElement = null;
  doc.createElement = (tag: string) => { assert.notEqual(tag.toLowerCase(), "style"); return new Element(tag, doc); };
  doc.createTextNode = (value: string) => ({ nodeType: 3, textContent: String(value) });
  doc.querySelector = (selector: string) => {
    assert.equal(selector, "link[data-vidora-captions]", "no owner DOM lookups");
    return sheet ? { sheet: styleSheet } : null;
  };
  view.requestAnimationFrame = (callback: CaptionsHarnessCallback) => { const id = ++nextTimer; frames.set(id, callback); return id; };
  view.cancelAnimationFrame = (id: number) => frames.delete(id);
  const context = createContext({
    document: doc, window: view, Blob: blob ? Blob : undefined,
    URL: blob ? {
      createObjectURL(value: Blob) { const url = `blob:caption-${++created}`; blobs.set(url, value); return url; },
      revokeObjectURL(url: string) { revoked.push(url); blobs.delete(url); },
    } : undefined,
    setTimeout(callback: CaptionsHarnessCallback) { const id = ++nextTimer; timers.set(id, callback); return id; },
    clearTimeout(id: number) { timers.delete(id); },
    ResizeObserver: class {
      declare callback: CaptionsHarnessCallback; declare disconnected: boolean; declare target?: CaptionsHarnessElement;
      constructor(callback: CaptionsHarnessCallback) { this.callback = callback; this.disconnected = false; observers.push(this); }
      observe(target: CaptionsHarnessElement) { this.target = target; }
      disconnect() { this.disconnected = true; }
    },
    MutationObserver: class {
      declare callback: CaptionsHarnessCallback; declare disconnected: boolean; declare target?: CaptionsHarnessElement;
      constructor(callback: CaptionsHarnessCallback) { this.callback = callback; this.disconnected = false; classObservers.push(this); }
      observe(target: CaptionsHarnessElement) { this.target = target; }
      disconnect() { this.disconnected = true; }
    },
    fetch() { assert.fail("The engine must never fetch owner or share data"); },
    console,
  } satisfies CaptionsHarnessSandbox);
  runInContext(moduleSource, context, { filename: "captions.js" });
  const create = (data: CaptionsHarnessCaptionData | (() => CaptionsHarnessCaptionData), prefix = "viewer_", extra: CaptionsHarnessEngineHooks = {}) => {
    const player = doc.createElement("video");
    let time = 0.5;
    Object.defineProperty(player, "currentTime", { get: () => time, set() { assert.fail("Caption changes must not seek"); } });
    for (const [key, value] of Object.entries({ src: "/media/synthetic.mp4", paused: false,
      playbackRate: 1.25, volume: 0.6, muted: false, videoWidth: 640, videoHeight: 360 })) {
      Object.defineProperty(player, key, { value, writable: ["videoWidth", "videoHeight"].includes(key) });
    }
    for (const name of ["load", "play", "pause"]) (player as unknown as Record<string, unknown>)[name] = () => assert.fail(`No player.${name}()`);
    player.webkitPresentationMode = "inline";
    player.webkitDisplayingFullscreen = false;
    const overlay = doc.createElement("div");
    const source = doc.createElement("span");
    const translation = doc.createElement("span");
    const panel = doc.createElement("div");
    const track = doc.createElement("track");
    track.track = (native ? { mode: "disabled" } : null) as CaptionsHarnessTextTrack;
    overlay.append(translation, source);
    const container = doc.createElement("div");
    container.append(player, overlay);
    overlay.offsetParent = container;
    const engine = (context.VidoraCaptions as CaptionsHarnessCaptionsApi).create({ player, overlay, source, translation, track, panel, container,
      controlPrefix: prefix, schema, data, ...extra });
    return { engine, player, overlay, source, translation, track, panel, container, setTime(value: number) { time = value; } };
  };
  return { api: context.VidoraCaptions as CaptionsHarnessCaptionsApi, create, doc, view, timers, frames, observers, classObservers, blobs, revoked,
    styleSheet, get created() { return created; },
    flushFrames() { const callbacks = [...frames.values()]; frames.clear(); callbacks.forEach((callback) => callback()); },
    flushTimers() { const callbacks = [...timers.values()]; timers.clear(); callbacks.forEach((callback) => callback()); },
  };
}

// Two-line pages, the budget these engine checks were written against; the
// one-line default budget has its own checks below.
const captionData = (): CaptionsHarnessCaptionData => ({
  id: "granted-video", revision: 1, duration_ms: 1000,
  settings: { caption_format: "ass", caption_language_override: "bilingual", max_lines: 2, secondary_max_lines: 2 },
  segments: [{ id: 1, ordinal: 0, start_ms: 0, end_ms: 1000,
    source_text: "A: literal", translated_text: "B: literal", speaker: "PRIVATE SPEAKER" }],
  translation_cues: [], layout: null,
});
const descendants = (node: CaptionsHarnessElement): CaptionsHarnessElement[] => [node, ...node.children.flatMap((child) => child.children ? descendants(child as CaptionsHarnessElement) : [])];

await check("classic playback uses repaired tracks until an edit or reload", () => {
  const app = readFileSync(new URL("../../static/app.js", import.meta.url), "utf8");
  const helpers = app.slice(app.indexOf("function activeSegments("), app.indexOf("function setTranslationCues("));
  const config = app.slice(app.indexOf("const captionEngine = VidoraCaptions.create("));
  const data = config.slice(config.indexOf("data: () =>") + 6, config.indexOf(",\n    onStyleInput:"));
  const video = {
    segments: [{ start_ms: 1 }],
    translation_cues: [
      { id: 7, start_ms: 1, source_segment_ids: ["1"] },
      { id: 8, start_ms: 2, source_segment_ids: ["2"] },
      { id: 9, start_ms: 2, source_segment_ids: ["2"] },
    ],
    caption_timeline: {
      segments: [{ start_ms: 2500 }],
      translation_cues: [
        { id: 7, start_ms: 2500, source_segment_ids: [1, 2], text: "這個 GPU 很快" },
        { id: 9, start_ms: 5000, source_segment_ids: [2], text: "另一段" },
      ],
    },
  };
  const context = createContext({ state: { video: structuredClone(video) }, playerCaptionMode: () => "translated" });
  runInContext(helpers + "\nconst current = " + data, context);
  assert.equal(runInContext("current().segments[0].start_ms", context), 2500);
  assert.equal(runInContext("current().translation_cues[0].text", context), "這個 GPU 很快");
  assert.equal(runInContext("activeSegments()[0].start_ms", context), 1);
  assert.equal(runInContext("playbackCueLookup(state.video)({id: 7, start_ms: 1}).start_ms", context), 2500);
  assert.equal(runInContext("playbackCueLookup(state.video)({id: 8, source_segment_ids: ['2'], start_ms: 2}).start_ms", context), 2500);
  assert.equal(runInContext("playbackCueLookup(state.video)(activeTranslationCues()[2]).start_ms", context), 5000);
  runInContext("state.video.caption_timeline.repaired = false", context);
  assert.equal(runInContext("playbackCueLookup(state.video)(activeTranslationCues()[0]).start_ms", context), 1);
  runInContext("state.video.caption_timeline.repaired = true; state.video.caption_timeline.seek_cues = [{ id: 7, end_ms: 9000 }]", context);
  assert.equal(runInContext("playbackCueLookup(state.video)(activeTranslationCues()[0]).end_ms", context), 9000);
  runInContext("replaceSubtitleTracks(state.video, [{ start_ms: 300 }], [], 2)", context);
  assert.equal(runInContext("current().segments[0].start_ms", context), 300);
  assert.equal(runInContext("current().translation_cues.length", context), 0);
  runInContext("replaceSubtitleTracks(state.video, [], [], 3, { repaired: false, segments: [], translation_cues: [{ text: '新分頁' }] })", context);
  assert.equal(runInContext("current().translation_cues[0].text", context), "新分頁");
  context.state.video = video;
  assert.equal(runInContext("current().segments[0].start_ms", context), 2500);
});

await check("server schema and normalisation parity", () => {
  const { api } = environment();
  assert.equal(schema.fields.length, 52);
  assert.equal(schema.groups.length, 14);
  for (const { settings, expected } of normalisationCases) {
    assert.deepEqual(plain(api.normaliseValues(settings, schema)), expected, JSON.stringify(settings));
  }
  assert.equal(api.captionMode(null, null), "bilingual");
  assert.equal(api.playbackMode(null, null), "bilingual");
  for (const layoutMode of ["original", "translated", "bilingual"]) {
    const layout = { language_mode: layoutMode };
    const expected = layoutMode === "original" ? "bilingual" : layoutMode;
    assert.equal(api.playbackMode({ caption_mode: "auto" }, layout), expected);
    for (const override of ["original", "translated", "bilingual"]) {
      const settings = { caption_language_override: override };
      assert.equal(api.captionMode(settings, layout), override, "raw language resolution retains original support");
      assert.equal(api.playbackMode(settings, layout), override === "original" ? "bilingual" : override);
      assert.equal(api.playbackMode({ ...settings, caption_mode: "none" }, layout), "none");
    }
  }
  assert.equal(api.normaliseStyle(null, schema).fontSize, schema.fields.find((field) => field.key === "font_size")!.default);
  assert.equal(api.normaliseValues({ font_size: [48] }, schema).font_size, 22);
  assert.equal(api.normaliseValues({ font_size: "0x20" }, schema).font_size, 22);
  assert.equal(api.styleSchema({ fields: [{ key: "__proto__", type: "text" }] }).fields.length, 0);
});

await check("caption sizing follows the picture, not the source resolution", () => {
  for (const format of ["ass", "vtt"]) {
    const env = environment();
    const data = captionData();
    data.settings.caption_format = format;
    const view = env.create(data);
    view.player.videoWidth = 0; view.player.videoHeight = 0;
    view.engine.apply();
    const expected = 22 * 1.9 / 3;
    assert.ok(Math.abs(Number.parseFloat(view.translation.style.fontSize) - expected) < 0.01,
      "a 640×360 picture uses the 1920×1080 style canvas even before metadata loads");
    const appearance = () => ({
      source: view.source.style.fontSize, translation: view.translation.style.fontSize,
      native: env.styleSheet.cssRules.map((rule) => rule.style.fontSize),
      left: view.overlay.style.left, top: view.overlay.style.top,
      width: view.overlay.style.width, height: view.overlay.style.height,
      payload: view.engine.nativePayload(),
    });
    const initial = appearance();
    const prepared = view.track.src;
    for (const [width, height] of [[320, 180], [640, 360], [1280, 720], [1920, 1080], [3840, 2160]]) {
      view.player.videoWidth = width; view.player.videoHeight = height;
      view.player.dispatch("loadedmetadata"); view.player.dispatch("resize");
      assert.deepEqual(appearance(), initial, `${format}: ${width}×${height} retains the same caption appearance`);
      assert.equal(view.track.src, prepared, "resolution-only changes need not rebuild the native track");
    }
    data.settings.font_size = 30;
    view.engine.apply();
    assert.ok(Math.abs(Number.parseFloat(view.translation.style.fontSize) - 19) < 0.01,
      "the saved font-size control still changes the rendered size");
    assert.ok(Math.abs(Number.parseFloat(env.styleSheet.cssRules[0].style.fontSize) - 19) < 0.01);
    view.player.width = 1280; view.player.height = 720;
    for (const fullscreenElement of [view.container, view.player]) {
      env.doc.fullscreenElement = fullscreenElement; env.doc.dispatch("fullscreenchange");
      assert.ok(Math.abs(Number.parseFloat(view.translation.style.fontSize) - 38) < 0.01,
        "larger fullscreen pictures scale the selected subtitle size proportionally");
      assert.equal(env.styleSheet.cssRules[0].style.fontSize, "38.00px");
    }
    env.doc.fullscreenElement = null;
    view.player.width = 640; view.player.height = 640;
    env.doc.dispatch("fullscreenchange");
    assert.ok(Math.abs(Number.parseFloat(view.translation.style.fontSize) - 19) < 0.01,
      "letterboxing does not enlarge captions beyond the visible picture");
    assert.equal(data.settings.font_size, 30, "resizing never overwrites the user's selected size");
    view.engine.destroy();
  }
});

await check("configurable controls and isolated instances", () => {
  const env = environment();
  const data = captionData();
  const changes: CaptionsHarnessCaptionSettings[] = [];
  const first = env.create(() => data, "shareLocal_", { onStyleInput: (values: CaptionsHarnessCaptionSettings) => changes.push(plain(values)) });
  const second = env.create(captionData(), "other_");
  first.engine.renderControls(); second.engine.renderControls();
  assert.equal(first.panel.children.length, 14);
  const inputs = descendants(first.panel).filter((node) => /^(INPUT|SELECT)$/.test(node.tagName));
  assert.deepEqual(inputs.map((node) => node.id).sort(), schema.fields.map((field) => `shareLocal_${field.key}`).sort());
  const font = inputs.find((node) => node.id === "shareLocal_font_size")!;
  font.value = "100000";
  first.panel.dispatch("input", { target: font });
  assert.equal(changes.length, 1);
  assert.equal(changes[0].font_size, schema.fields.find((field) => field.key === "font_size")!.max);
  assert.equal(data.settings.font_size, undefined, "hosts own persistence, not the engine");
  assert.equal(second.engine.readControls().font_size, 22);
  first.panel.dispatch("change", { target: { id: "shareLocal_font_size", value: "10" } });
  assert.equal(changes.length, 1, "unowned controls cannot trigger an instance");
  data.settings.font_size = 30;
  first.engine.apply();
  assert.equal(font.value, "30", "a data provider is read again on apply");
  assert.throws(() => env.create(data, 'bad"]{}'), /prefix/);
  first.engine.destroy(); second.engine.destroy();
});

await check("ASS native fallback prepared before entry", async () => {
  const env = environment();
  const view = env.create(captionData());
  view.engine.apply();
  const prepared = view.track.src;
  assert.equal(view.track.track.mode, "hidden");
  assert.equal(view.overlay.hidden, false);
  assert.equal(view.source.textContent, "A: literal");
  assert.equal(view.translation.textContent, "B: literal");
  const preparedVtt = await env.blobs.get(prepared)!.text();
  const preparedCues = preparedVtt.split("\n\n").filter((block: string) => block.includes("<c."));
  assert.ok(preparedCues.some((block: string) => block.includes("<c.translation>B: literal</c>")),
    "the translated fallback uses its own native VTT cue");
  assert.ok(preparedCues.some((block: string) => block.includes("<c.source>A: literal</c>")),
    "the source fallback uses its own native VTT cue");
  assert.ok(!preparedCues.some((block: string) => block.includes("<c.translation>") && block.includes("<c.source>")),
    "independently styled fallback languages stay in separate VTT cues");
  view.player.dispatch("webkitbeginfullscreen");
  assert.equal(view.track.track.mode, "showing");
  assert.equal(view.overlay.hidden, true);
  assert.equal(view.track.src, prepared, "entry uses already prepared data, not a newly started track");
  assert.equal(env.created, 1);
  view.player.webkitDisplayingFullscreen = true;
  env.doc.fullscreenElement = view.player;
  view.player.dispatch("webkitendfullscreen");
  assert.equal(view.track.track.mode, "hidden", "the end event wins even over transient stale native flags");
  assert.equal(view.overlay.hidden, false);
  assert.equal(view.engine.presentation().note, "", "inline ASS playback no longer shows the removed explanation");
  view.engine.destroy();
});

await check("document VIDEO versus wrapper fullscreen", () => {
  const env = environment();
  const view = env.create(captionData());
  view.engine.apply();
  for (const [property, event] of [["fullscreenElement", "fullscreenchange"], ["webkitFullscreenElement", "webkitfullscreenchange"]]) {
    env.doc[property] = view.overlay;
    env.doc.dispatch(event);
    assert.equal(view.track.track.mode, "hidden", "wrapper fullscreen keeps the DOM renderer");
    assert.equal(view.overlay.hidden, false);
    env.doc[property] = view.player;
    env.doc.dispatch(event);
    assert.equal(view.track.track.mode, "showing");
    assert.equal(view.overlay.hidden, true);
    env.doc[property] = null;
    env.doc.dispatch(event);
    assert.equal(view.track.track.mode, "hidden");
    assert.equal(view.overlay.hidden, false);
  }
  assert.equal(env.created, 1);
  view.engine.destroy();
});

await check("WebKit presentation and metadata lifecycle", () => {
  const env = environment();
  const view = env.create(captionData());
  view.player.dispatch("loadedmetadata");
  assert.equal(view.track.track.mode, "hidden");
  view.player.webkitPresentationMode = "fullscreen";
  view.player.dispatch("webkitpresentationmodechanged");
  assert.equal(view.track.track.mode, "showing");
  assert.match(view.engine.presentation().note, /部分 ASS 樣式無法完整呈現/);
  for (const mode of ["picture-in-picture", "inline"]) {
    view.player.webkitPresentationMode = mode;
    view.player.dispatch("webkitpresentationmodechanged");
    assert.equal(view.track.track.mode, "hidden");
    assert.equal(view.overlay.hidden, false);
  }
  view.engine.destroy();
});

await check("all four language modes in both formats", async () => {
  for (const format of ["ass", "vtt"]) for (const mode of ["original", "translated", "bilingual", "none"]) {
    const env = environment();
    const data = captionData();
    data.settings.caption_format = format; data.mode = mode;
    const presentations: boolean[] = [];
    const view = env.create(data, "viewer_", { onPresentationChange: (info: CaptionsHarnessPresentation) => presentations.push(info.nativeFullscreen) });
    view.engine.apply();
    const payload = await env.blobs.get(view.track.src)!.text();
    assert.equal(payload.includes("<c.source>"), mode === "original" || mode === "bilingual");
    assert.equal(payload.includes("<c.translation>"), mode === "translated" || mode === "bilingual");
    assert.ok(!payload.includes("PRIVATE SPEAKER"));
    assert.equal(view.overlay.hidden, format === "vtt" || mode === "none");
    assert.equal(view.track.track.mode, mode === "none" ? "disabled" : format === "vtt" ? "showing" : "hidden");
    view.player.dispatch("webkitbeginfullscreen");
    assert.equal(view.track.track.mode, mode === "none" ? "disabled" : "showing");
    assert.equal(view.overlay.hidden, true);
    view.player.dispatch("webkitendfullscreen");
    assert.equal(view.overlay.hidden, format === "vtt" || mode === "none");
    assert.equal(view.engine.snapshot(1000).mode, mode);
    assert.deepEqual(presentations, [false, true, false], "both formats notify hosts about native transitions");
    view.engine.destroy();
  }
});

await check("approved whitespace and independent translation gaps", () => {
  const env = environment();
  const data = captionData();
  data.layout = { layouts: [{ cue_id: 1, source: { raw_lines: [" A: ", " literal "] },
    translated: { raw_lines: [" B: ", " literal "] } }] };
  const view = env.create(data);
  view.engine.apply();
  assert.deepEqual(view.source.children.map((node) => node.textContent), [" A: ", " literal "]);
  assert.ok(view.engine.nativePayload().includes(" A: \n literal "));
  data.translation_cues = [{ id: 3, start_ms: 250, end_ms: 750, text: "independently timed" }];
  view.engine.apply();
  assert.equal(view.translation.textContent, "independently timed");
  const payload = view.engine.nativePayload();
  assert.match(payload, /00:00:00\.250 --> 00:00:00\.750/);
  assert.ok(!payload.includes(" B: "), "coarse approved translations must not override independent cues or their gaps");
  view.setTime(0.1); view.player.dispatch("timeupdate");
  assert.equal(view.translation.textContent, "（尚未翻譯）");
  view.setTime(0.9); view.player.dispatch("seeked");
  assert.equal(view.translation.textContent, "（尚未翻譯）");
  data.segments = [];
  view.setTime(0.5); view.engine.apply();
  assert.equal(view.source.hidden, true);
  assert.equal(view.translation.textContent, "independently timed");
  data.enabled = false;
  view.engine.apply();
  assert.equal(view.overlay.hidden, true);
  assert.deepEqual(plain(view.engine.snapshot().translatedLines), []);
  assert.equal(view.track.track.mode, "disabled");
  view.engine.destroy();
});

await check("word-aligned cues hold their segment through pauses", () => {
  const env = environment();
  const data = captionData();
  data.segments[0].source_text = "one two three";
  data.translation_cues = [
    { id: 4, start_ms: 200, end_ms: 400, text: "一", source_segment_ids: ["1"] },
    { id: 5, start_ms: 600, end_ms: 800, text: "二", source_segment_ids: [1] },
  ];
  const view = env.create(data);
  view.engine.apply();
  const at = (seconds: number) => {
    view.setTime(seconds); view.player.dispatch("timeupdate");
    return view.translation.textContent;
  };
  assert.equal(at(0.1), "一", "the lead-in before the first word shows the segment's first cue");
  assert.equal(at(0.3), "一");
  assert.equal(at(0.5), "一", "a pause between words keeps the previous cue");
  assert.equal(at(0.7), "二");
  assert.equal(at(0.9), "二", "the tail after the last word keeps the last cue");
  const held = view.engine.snapshot(500);
  assert.equal(held.translationTiming?.start_ms, 200);
  assert.equal(held.translationTiming?.end_ms, 600, "a held cue pages until the next cue starts");
  const payload = view.engine.nativePayload();
  assert.ok(!payload.includes("（尚未翻譯）"), "the native track has no untranslated gaps inside the segment");
  assert.match(payload, /00:00:00\.400 --> 00:00:00\.600[^\n]*\n<c\.translation>一<\/c>/);
  data.translation_cues = [{ id: 6, start_ms: 200, end_ms: 400, text: "unlinked" }];
  view.engine.apply();
  assert.equal(at(0.5), "（尚未翻譯）", "cues without a source segment keep their gaps untranslated");
  view.engine.destroy();
});

await check("safe CSSOM styling and literal caption text", () => {
  const env = environment();
  const data = captionData();
  Object.assign(data.settings, { font_family: 'Arial"; } body{color:red}/*', font_color: "red;}@import url(https://invalid)",
    outline_color: "#Ff0000", background_color: "#abc", font_size: "NaN", rotation: "1e99", scale_x: -999 });
  data.segments[0].source_text = '<img src=x onerror="evil()"> & A:';
  data.layout = { layouts: [{ cue_id: 1, source_lines: [data.segments[0].source_text] }] };
  const view = env.create(data);
  view.engine.apply();
  assert.equal(env.styleSheet.cssRules.length, 3);
  assert.equal(view.source.textContent, data.segments[0].source_text);
  assert.match(view.engine.nativePayload(), /&lt;img src=x\s+onerror="evil\(\)"&gt;\s+&amp;\s+A:/);
  for (const rule of env.styleSheet.cssRules) {
    assert.ok(!rule.selectorText.includes("Arial"));
    assert.ok(!JSON.stringify(rule.style).includes("NaN"));
  }
  const base = env.styleSheet.cssRules[0].style;
  assert.equal(base.color, "#ffffff");
  assert.ok(!/[{};/*]/.test(base.fontFamily));
  assert.ok(view.translation.style.transform.includes("scale(0.1, 1)"));
  assert.ok(view.translation.style.transform.includes("rotate(180deg)"));
  assert.ok(Number.parseFloat(env.styleSheet.cssRules[1].style.fontSize) < Number.parseFloat(env.styleSheet.cssRules[2].style.fontSize));
  view.engine.destroy();
});

await check("ASS inline font runs and honest native fallback", () => {
  const env = environment();
  const data = captionData();
  data.segments[0].source_text = "normal{\\fs40}large{\\fs99999}bounded";
  const view = env.create(data);
  view.engine.apply();
  assert.equal(view.source.textContent, data.segments[0].source_text);
  data.settings.secondary_inline_font_scale = true;
  view.engine.apply();
  assert.equal(view.source.textContent, "normallargebounded");
  assert.equal(view.source.children[1].className, "caption-inline-run");
  assert.ok(Math.abs(Number.parseFloat(view.source.children[1].style!.fontSize) - 40 * 1.9 / 3) < 0.001);
  assert.ok(Math.abs(Number.parseFloat(view.source.children[2].style!.fontSize) - 400 * 1.9 / 3) < 0.001);
  assert.ok(!view.engine.nativePayload().includes("{\\fs"));
  view.engine.destroy();
});

await check("track invalidation resize and Blob cleanup", () => {
  const env = environment();
  const data = captionData();
  const view = env.create(() => ({ ...data, translation_cues: [] }));
  view.engine.apply();
  const first = view.track.src;
  for (let index = 0; index < 5; index += 1) view.player.dispatch("timeupdate");
  assert.equal(env.created, 1, "fresh empty cue arrays do not rebuild tracks every frame");
  data.revision += 1; view.engine.apply();
  const second = view.track.src;
  assert.equal(env.timers.size, 1);
  assert.ok(env.blobs.has(first), "old URL remains valid until the replacement loads");
  data.id = "other-video"; view.engine.apply();
  assert.equal(env.timers.size, 2);
  view.track.dispatch("load");
  assert.deepEqual(env.revoked, [first, second]);
  assert.equal(env.blobs.size, 1);
  assert.equal(env.timers.size, 0);
  const beforeResize = env.created;
  view.player.width = 1280;
  env.view.dispatch("resize"); env.observers[0].callback();
  assert.equal(env.frames.size, 1, "resize work is coalesced");
  env.flushFrames();
  assert.equal(env.created, beforeResize + 1, "letterboxing changes native cue coordinates even when the picture size is unchanged");
  data.segments = data.segments.map((row) => ({ ...row, source_text: "changed" })); view.engine.apply();
  data.layout = { layouts: [{ cue_id: 1, source_lines: ["layout changed"] }] }; view.engine.apply();
  data.settings.font_color = "#00ff00"; view.engine.apply();
  view.engine.invalidate(); view.engine.apply();
  assert.equal(env.created, beforeResize + 5);
  env.flushTimers();
  assert.equal(env.blobs.size, 1);
  env.view.dispatch("resize");
  view.engine.destroy(); view.engine.destroy();
  assert.equal(env.frames.size, 0);
  assert.equal(env.timers.size, 0);
  assert.equal(env.blobs.size, 0);
  assert.equal(env.styleSheet.cssRules.length, 0);
  assert.equal(new Set(env.revoked).size, env.revoked.length, "each Blob is revoked once");
  assert.equal(env.observers[0].disconnected, true);
  assert.equal(env.doc.listenerCount + env.view.listenerCount + view.player.listenerCount + view.panel.listenerCount + view.track.listenerCount, 0);
  assert.equal(view.player.getAttribute("data-vidora-caption-engine"), null);
  view.player.dispatch("webkitbeginfullscreen");
  assert.equal(env.blobs.size, 0);
});

await check("shared stylesheet instances and graceful native fallback", () => {
  const env = environment();
  const first = env.create(captionData());
  const second = env.create(captionData(), "second_");
  first.engine.apply(); second.engine.apply();
  assert.equal(env.styleSheet.cssRules.length, 6);
  assert.notEqual(first.player.getAttribute("data-vidora-caption-engine"), second.player.getAttribute("data-vidora-caption-engine"));
  first.engine.destroy();
  assert.equal(env.styleSheet.cssRules.length, 3);
  assert.equal(env.blobs.size, 1);
  second.engine.setData({ ...captionData(), mode: "translated" });
  assert.equal(second.source.textContent, "B: literal");
  second.engine.clear();
  assert.equal(env.blobs.size, 0);
  assert.equal(second.track.track.mode, "disabled");
  second.engine.destroy();
  assert.equal(env.doc.listenerCount + env.view.listenerCount, 0);
  for (const capability of [{ native: false }, { blob: false }, { sheet: false }]) {
    const limited = environment(capability);
    const view = limited.create({ ...captionData(), settings: { caption_format: "vtt" } });
    view.engine.apply();
    assert.equal(view.overlay.hidden, capability.sheet === false);
    view.engine.destroy();
  }
});

await check("picture bounds exclude letterboxing and container offsets", () => {
  const env = environment();
  const data = captionData();
  Object.assign(data.settings, { margin_l: 0, margin_r: 0, margin_v: 0, outline_width: 0, shadow_depth: 0 });
  const view = env.create(data);
  view.container.left = 40; view.container.top = 30;
  view.player.left = 70; view.player.top = 80;
  view.player.width = 640; view.player.height = 640;
  view.player.videoWidth = 1920; view.player.videoHeight = 1080;
  view.engine.apply();
  assert.equal(view.overlay.style.left, "30px");
  assert.equal(view.overlay.style.top, "190px");
  assert.equal(view.overlay.style.width, "640px");
  assert.equal(view.overlay.style.height, "360px");
  view.player.height = 360;
  view.player.videoWidth = 1080; view.player.videoHeight = 1920;
  view.player.dispatch("resize");
  assert.equal(view.overlay.style.left, "248.75px");
  assert.equal(view.overlay.style.top, "50px");
  assert.equal(view.overlay.style.width, "202.5px");
  assert.equal(view.overlay.style.height, "360px");
  view.player.computedStyle = { objectFit: "contain", objectPosition: "right top" };
  view.engine.apply();
  assert.equal(view.overlay.style.left, "467.5px");
  view.player.computedStyle = { objectFit: "cover", objectPosition: "50% 50%" };
  view.engine.apply();
  assert.equal(view.overlay.style.left, "30px");
  assert.equal(view.overlay.style.width, "640px");
  view.engine.destroy();
});

await check("narrow pagination preserves unbroken text and graphemes", () => {
  const env = environment();
  const data = captionData();
  data.mode = "original";
  data.duration_ms = data.segments[0].end_ms = 45000;
  const text = "{" + "W".repeat(180) + "👩🏽‍💻".repeat(12) + "結\u0301尾\u{e0100}".repeat(20) + "}";
  data.segments[0].source_text = text;
  const view = env.create(data);
  view.player.width = 96; view.player.height = 54;
  view.engine.apply();
  const narrow = plain(view.engine.pages(text, view.source));
  assert.ok(narrow.length > 2);
  assert.equal(narrow.join("").replace(/\n/g, ""), text);
  const segmenter = new Intl.Segmenter(undefined, { granularity: "grapheme" });
  assert.deepEqual(narrow.flatMap((page) => page.split("\n").flatMap((line) => [...segmenter.segment(line)].map((part) => part.segment))),
    [...segmenter.segment(text)].map((part) => part.segment));
  const first = view.source.textContent;
  view.setTime(44.99); view.player.dispatch("timeupdate");
  assert.notEqual(view.source.textContent, first);
  assert.ok(view.source.textContent.endsWith("}"));
  view.player.width = 640; view.player.height = 360; view.engine.apply();
  assert.ok(view.engine.pages(text, view.source).length < narrow.length);
  view.engine.destroy();
});

await check("the default budget pages one even line at a time", () => {
  const env = environment();
  const data = captionData();
  delete data.settings.max_lines;
  delete data.settings.secondary_max_lines;
  const chinese = "這是一段需要留在實際影片畫面內的長字幕";
  const english = "Please do not close the application during export because the file may be lost";
  data.segments[0].translated_text = chinese;
  data.segments[0].source_text = english;
  const view = env.create(data);
  view.player.width = 1280; view.player.height = 720;
  view.engine.apply();
  // 16 Chinese characters per line, one line per page, evened out (10 + 9).
  assert.deepEqual(plain(view.engine.pages(chinese, view.translation)), ["這是一段需要留在實際", "影片畫面內的長字幕"]);
  // The midpoint would split 使用 after 使. Keep the Chinese word intact.
  const phrase = "老師今天解釋如何使用人工智慧改善教學";
  const pages = plain(view.engine.pages(phrase, view.translation));
  assert.equal(pages.join(""), phrase);
  assert.ok(pages.some((page) => page.includes("使用")), pages.join("|"));
  const terminal = "現在就能管理多個工作階段並查看每個專案";
  const terminalPages = plain(view.engine.pages(terminal, view.translation));
  assert.equal(terminalPages.join(""), terminal);
  assert.ok(terminalPages.some((page) => page.includes("工作階段")), terminalPages.join("|"));
  for (const word of ["驚人", "執行階段", "程式碼", "scheduleNextAnimationFrame", "12,345"]) {
    const chunks = plain(view.engine.pages("這次演講提到了 " + word + " 可以用在不同的工作場合", view.source));
    assert.ok(chunks.some((page) => page.includes(word)), chunks.join("|"));
  }
  const clauses = "這個方法很簡單，但是仍需要時間才能完成";
  assert.deepEqual(plain(view.engine.pages(clauses, view.translation)), ["這個方法很簡單，", "但是仍需要時間才能完成"]);
  assert.deepEqual(plain(view.engine.pages("請注意；接下來我們會逐一檢查每個詳細步驟", view.translation)), ["請注意；", "接下來我們會逐一檢查每個詳細步驟"]);
  assert.deepEqual(plain(view.engine.pages("先了解今天的目標，接著討論每個步驟的注意事項，最後一起檢查所有的結果", view.translation)),
    ["先了解今天的目標，", "接著討論每個步驟的注意事項，", "最後一起檢查所有的結果"]);
  // 42 English characters per line, broken between words.
  const sourcePages = plain(view.engine.pages(english, view.source));
  assert.equal(sourcePages.join(" "), english);
  for (const page of sourcePages) assert.ok(page.length <= 42 && !page.includes("\n"), page);
  data.settings.max_lines = 2;
  view.engine.invalidate(); view.engine.apply();
  assert.deepEqual(plain(view.engine.pages(chinese, view.translation)), ["這是一段需要留在實際\n影片畫面內的長字幕"]);
  view.engine.destroy();
});

await check("painted bilingual bounds fit every alignment without losing approved text", () => {
  const env = environment();
  const data = captionData();
  data.layout = { layouts: [{ cue_id: 1, source_lines: [" source line "], translated_lines: [" 譯文 "] }] };
  Object.assign(data.settings, { margin_l: 0, margin_r: 0, margin_v: 0 });
  const view = env.create(data);
  const frame = () => ({ left: Number.parseFloat(view.overlay.style.left), top: Number.parseFloat(view.overlay.style.top),
    width: Number.parseFloat(view.overlay.style.width), height: Number.parseFloat(view.overlay.style.height) });
  view.overlay.getBoundingClientRect = frame;
  const paint = (relative: CaptionsHarnessRect) => {
    const box = frame();
    const transform = view.overlay.style.transform.match(/^translate\(([-\d.e]+)px, ([-\d.e]+)px\) scale\(([-\d.e]+)\)$/);
    const [, dx, dy, scale] = transform ? transform.map(Number) : [0, 0, 0, 1];
    return { left: box.left + dx + relative.left * scale, top: box.top + dy + relative.top * scale,
      width: relative.width * scale, height: relative.height * scale };
  };
  let oversized = true;
  view.source.getBoundingClientRect = () => paint(oversized
    ? { left: -80, top: -40, width: 1000, height: 300 } : { left: 0, top: 0, width: 80, height: 20 });
  view.translation.getBoundingClientRect = () => paint(oversized
    ? { left: 10, top: 160, width: 900, height: 300 } : { left: 0, top: 24, width: 100, height: 20 });
  env.doc.createRange = () => ({ selectNodeContents() {}, getBoundingClientRect: () => paint(oversized
    ? { left: -100, top: -90, width: 1400, height: 650 } : { left: 0, top: 0, width: 100, height: 44 }) });
  for (let alignment = 1; alignment <= 9; alignment += 1) {
    data.settings.caption_alignment = alignment;
    view.engine.apply();
    const box = frame();
    for (const rect of [view.source.getBoundingClientRect(), view.translation.getBoundingClientRect(), env.doc.createRange().getBoundingClientRect()]) {
      assert.ok(rect.left >= box.left - 0.001 && rect.top >= box.top - 0.001, `alignment ${alignment}`);
      assert.ok(rect.left + rect.width <= box.left + box.width + 0.001, `alignment ${alignment} width`);
      assert.ok(rect.top + rect.height <= box.top + box.height + 0.001, `alignment ${alignment} height`);
    }
    assert.equal(view.source.textContent, " source line ");
    assert.equal(view.translation.textContent, " 譯文 ");
  }
  oversized = false; view.engine.render();
  assert.ok(view.overlay.style.transform.endsWith("scale(1)"), "short cues recover their normal size");
  view.engine.destroy();
});

await check("a short multiline cue stays whole in native playback", async () => {
  const env = environment();
  const data = captionData();
  data.mode = "original";
  data.duration_ms = data.segments[0].end_ms = 1500;
  data.segments[0].source_text = "One two three four five six seven eight nine ten eleven twelve ".repeat(2).trim();
  const view = env.create(data);
  view.player.width = 200; view.player.height = 112;
  view.engine.apply();
  const payload = await env.blobs.get(view.track.src)!.text();
  assert.equal((payload.match(/<c.source>/g) ?? []).length, 1, payload);
  view.engine.destroy();
});

await check("native long tokens wrap and page without dropping text", async () => {
  const env = environment();
  const data = captionData();
  data.mode = "original";
  data.duration_ms = data.segments[0].end_ms = 45000;
  const text = "{" + "ABCDEFGHIJKLMNOPQRSTUVWXYZ".repeat(20) + "👩🏽‍💻".repeat(6) + "}";
  data.segments[0].source_text = text;
  const view = env.create(data);
  view.player.width = 160; view.player.height = 90;
  view.engine.apply();
  const payload = await env.blobs.get(view.track.src)!.text();
  const parts = [...payload.matchAll(/<c.source>([\s\S]*?)<\/c>/g)].map((match) => match[1]);
  assert.ok(parts.length > 2);
  assert.equal(parts.join("").replace(/\n/g, ""), text);
  assert.ok(parts.every((part) => part.split("\n").length <= 2));
  assert.match(payload, /line:[\d.]+%,start/);
  assert.ok([...payload.matchAll(/line:([\d.]+)%/g)].every((match) => Number(match[1]) < 80),
    "native line positions reserve room for the complete caption block even without line-align support");
  const ready = view.track.src;
  view.player.dispatch("webkitbeginfullscreen");
  assert.equal(view.track.src, ready, "native fullscreen uses the already prepared bounded cues");
  assert.equal(view.track.track.mode, "showing");
  data.settings.secondary_spacing = 12;
  const spaced = [...view.engine.nativePayload().matchAll(/<c.source>([\s\S]*?)<\/c>/g)].map((match) => match[1]);
  assert.ok(spaced.length > parts.length, "letter spacing is included in the native width budget");
  assert.equal(spaced.join("").replace(/\n/g, ""), text);
  view.engine.destroy();
});

await check("grouped subtitles share one playback interval in both languages", () => {
  const env = environment();
  const data = captionData();
  data.mode = "bilingual";
  data.duration_ms = 2000;
  data.segments = [
    { id: 1, start_ms: 0, end_ms: 400, source_text: "Windows" },
    { id: 2, start_ms: 500, end_ms: 2000, source_text: "versus Mac." },
  ];
  data.translation_cues = [{
    id: 4, start_ms: 0, end_ms: 2000, text: "Windows 和 Mac 對決",
    source_text: "Windows versus Mac.",
  }];
  const view = env.create(data);
  view.engine.apply();
  for (const time of [100, 450, 1000]) {
    const snapshot = view.engine.snapshot(time);
    assert.deepEqual(plain(snapshot.sourceLines), ["Windows versus Mac."]);
    assert.deepEqual(plain(snapshot.translatedLines), ["Windows 和 Mac 對決"]);
  }
  const bilingual = view.engine.nativePayload();
  assert.equal([...bilingual.matchAll(/<c.translation>/g)].length, 1);
  assert.equal([...bilingual.matchAll(/<c.source>/g)].length, 1);
  data.mode = "original";
  assert.deepEqual(plain(view.engine.snapshot(100).sourceLines), ["Windows"]);
  assert.deepEqual(plain(view.engine.snapshot(450).sourceLines), []);
  assert.deepEqual(plain(view.engine.snapshot(1000).sourceLines), ["versus Mac."]);
  assert.match(view.engine.nativePayload(), /00:00:00.500 --> 00:00:02.000/);

  data.mode = "bilingual";
  data.translation_cues = [{ ...data.translation_cues[0], start_ms: 150, end_ms: 1850, source_segment_ids: [1, 2] }];
  const retimed = view.engine.nativePayload();
  assert.match(retimed, /00:00:00.150 --> 00:00:01.850[^\n]*\n<c.translation>Windows 和 Mac 對決<\/c>/);
  assert.equal([...retimed.matchAll(/Windows 和 Mac 對決/g)].length, 1);
  assert.equal([...retimed.matchAll(/Windows versus Mac\./g)].length, 1);
  view.engine.destroy();
});

await check("a recording already in Chinese shows one line", () => {
  const env = environment();
  const data = captionData();
  data.mode = "bilingual";
  data.settings.caption_format = "vtt";
  data.duration_ms = 6000;
  data.segments = [
    { id: 1, start_ms: 0, end_ms: 1000, source_text: "好,謝謝,上個月的營收是1280萬元" },
    { id: 2, start_ms: 1000, end_ms: 2000, source_text: "Open the index first" },
    { id: 3, start_ms: 2000, end_ms: 4000, source_text: "原因是停證過期,監控沒有發出警告" },
    { id: 4, start_ms: 4000, end_ms: 5000, source_text: "東京大学の学生です" },
    { id: 5, start_ms: 5000, end_ms: 6000, source_text: "PostgreSQL" },
  ];
  data.translation_cues = [
    { id: 11, start_ms: 0, end_ms: 1000, text: "好的，謝謝，上個月的營收是 1280 萬元", source_segment_ids: [1] },
    { id: 12, start_ms: 1000, end_ms: 2000, text: "先打開 index", source_segment_ids: [2] },
    { id: 13, start_ms: 2000, end_ms: 3000, text: "原因是憑證過期，", source_segment_ids: [3] },
    { id: 14, start_ms: 3000, end_ms: 4000, text: "監控沒有發出警告。", source_segment_ids: [3] },
    { id: 15, start_ms: 4000, end_ms: 5000, text: "我是東京大學的學生", source_segment_ids: [4] },
    { id: 16, start_ms: 5000, end_ms: 6000, text: "PostgreSQL", source_segment_ids: [5] },
  ];
  const view = env.create(data);
  view.engine.apply();
  const source = (time: number) => plain(view.engine.snapshot(time).sourceLines);
  assert.deepEqual(source(500), []);
  assert.deepEqual(source(1500), ["Open the index first"]);
  assert.deepEqual(source(2500), []);
  assert.deepEqual(source(3500), []);
  assert.deepEqual(source(4500), ["東京大学の学生です"]);
  assert.deepEqual(source(5500), []);
  assert.equal([...view.engine.nativePayload().matchAll(/<c.source>/g)].length, 2);
  data.mode = "original";
  assert.deepEqual(source(500), ["好,謝謝,上個月的營收是1280萬元"], "the original on its own is always shown");
  data.mode = "bilingual";
  data.translation_cues = [];
  assert.deepEqual(source(500), ["好,謝謝,上個月的營收是1280萬元"], "a missing translation hides nothing");
  view.engine.destroy();
});

await check("native captions stay above the player controls", () => {
  const env = environment();
  const data = captionData();
  data.settings.caption_format = "vtt";
  data.mode = "bilingual";
  const view = env.create(data);
  let reserved = "72px";
  view.container.computedStyle = { objectFit: "", objectPosition: "", getPropertyValue: (name: string) => name === "--caption-controls-offset" ? reserved : "" };
  const cues: CaptionsHarnessVttCue[] = [
    { line: 82, text: "<c.translation>譯文</c>" }, { line: 90, text: "<c.source>Source</c>" }, { line: "auto", text: "other" },
  ];
  view.track.track.cues = cues;
  view.engine.apply();
  assert.equal(view.track.track.mode, "showing");
  const lifted = cues.map((cue) => cue.line);
  assert.ok(Number(lifted[0]) < 82 - 10 && Number(lifted[1]) < 90 - 10, `${lifted}`);
  assert.ok(Math.abs(82 - Number(lifted[0]) - (90 - Number(lifted[1]))) < 1e-9, "both lines move together");
  assert.equal(lifted[2], "auto");
  view.engine.render();
  assert.deepEqual(cues.map((cue) => cue.line), lifted, "rendering again does not lift twice");
  const [controls] = env.classObservers;
  assert.equal(controls.target, view.container);
  reserved = "0px";
  controls.callback();
  assert.deepEqual(cues.map((cue) => cue.line), [82, 90, "auto"], "captions return when the controls fade");
  reserved = "72px";
  view.player.dispatch("webkitbeginfullscreen");
  assert.deepEqual(cues.map((cue) => cue.line), [82, 90, "auto"], "the system player has its own controls");
  view.player.dispatch("webkitendfullscreen");
  assert.deepEqual(cues.map((cue) => cue.line), lifted);
  data.settings.margin_v = 400;
  data.settings.secondary_margin_v = 400;
  reserved = "20px";
  view.engine.render();
  assert.deepEqual(cues.map((cue) => cue.line), [82, 90, "auto"], "captions already above the controls stay put");

  // A new caption file starts loading while the old cues are still in the list.
  data.settings.margin_v = 0;
  data.settings.secondary_margin_v = 0;
  reserved = "72px";
  data.revision = Number(data.revision ?? 0) + 1;
  view.engine.apply();
  const loaded: CaptionsHarnessVttCue[] = [
    { line: 82, text: "<c.translation>新譯文</c>" }, { line: 90, text: "<c.source>New source</c>" }, { line: "auto", text: "other" },
  ];
  view.track.track.cues = loaded;
  view.track.dispatch("load");
  assert.ok(Number(loaded[0].line) < 82 - 10 && Number(loaded[1].line) < 90 - 10, `a caption file that has just loaded is lifted too: ${loaded.map((cue) => cue.line)}`);

  // Chromium repaints the cue of a paused picture only when its track is shown again.
  const modes: string[] = [];
  let mode = view.track.track.mode;
  Object.defineProperty(view.track.track, "mode", { configurable: true, get: () => mode, set: (next: string) => { mode = next; modes.push(next); } });
  view.track.track.activeCues = loaded.slice(0, 2);
  reserved = "0px";
  controls.callback();
  assert.deepEqual(loaded.map((cue) => cue.line), [82, 90, "auto"]);
  assert.deepEqual(modes, ["hidden", "showing"]);
  modes.length = 0;
  controls.callback();
  assert.deepEqual(modes, [], "nothing moved, nothing is painted again");
  view.engine.destroy();
  assert.equal(controls.disconnected, true);
});

await check("fonts and wrapper fullscreen refresh picture geometry", () => {
  const env = environment();
  const view = env.create(captionData());
  view.engine.apply();
  const width = Number.parseFloat(view.overlay.style.width);
  view.player.width = 960; view.player.height = 540;
  env.doc.fullscreenElement = view.container;
  env.doc.dispatch("fullscreenchange");
  assert.equal(view.overlay.hidden, false);
  assert.equal(view.track.track.mode, "hidden");
  assert.ok(Number.parseFloat(view.overlay.style.width) > width);
  env.doc.fonts.dispatch("loadingdone");
  env.view.dispatch("resize");
  assert.equal(env.frames.size, 1);
  env.flushFrames();
  view.engine.destroy();
  assert.equal(env.doc.fonts.listenerCount, 0);
  assert.equal(env.frames.size, 0);
});

await check("player controls only lift bottom-positioned caption lines", () => {
  const env = environment();
  const data = captionData();
  data.settings.caption_alignment = 8;
  data.settings.secondary_caption_alignment = 2;
  const view = env.create(data);
  view.engine.apply();
  assert.equal(view.source.getAttribute("data-caption-position"), "bottom");
  assert.match(view.source.style.bottom, /^calc\([\d.]+px \+ var\(--caption-controls-offset, 0px\)\)$/);
  assert.equal(view.translation.getAttribute("data-caption-position"), "top");
  assert.equal(view.translation.style.bottom, "auto");
  data.settings.caption_alignment = 5;
  data.settings.secondary_caption_alignment = 8;
  view.engine.apply();
  assert.equal(view.source.getAttribute("data-caption-position"), "top");
  assert.equal(view.source.style.bottom, "auto");
  assert.equal(view.translation.getAttribute("data-caption-position"), "middle");
  assert.equal(view.translation.style.bottom, "auto");
  view.engine.destroy();
});

await check("inline audio captions fit above the timeline", () => {
  const env = environment();
  const data = captionData();
  data.settings.caption_format = "vtt";
  data.mode = "original";
  const view = env.create(data);
  Object.assign(view.player, { dataset: { mediaKind: "audio" }, width: 320, height: 180 });
  Object.assign(view.overlay, { width: 320, height: 180 });
  Object.assign(view.source, { left: 42, top: 150, width: 220, height: 20 });
  const timeline = env.doc.createElement("div");
  Object.assign(timeline, { top: 72, height: 44 });
  Object.assign(view.container, { querySelector: (selector: string) => selector === ".player-timeline" ? timeline : null });

  view.engine.apply();

  assert.equal(view.track.track.mode, "disabled");
  assert.equal(view.overlay.hidden, false);
  const transform = view.overlay.style.transform.match(/^translate\(([-\d.e]+)px, ([-\d.e]+)px\) scale\(([-\d.e]+)\)$/);
  assert.ok(transform);
  assert.equal(Number(transform[3]), 1);
  assert.ok(view.source.top + view.source.height + Number(transform[2]) < timeline.top);
  view.engine.destroy();
});

await check("approved CSS wraps without clipping or ellipsizing", () => {
  const css = readFileSync(new URL("../../static/captions.css", import.meta.url), "utf8");
  const approved = css.match(/\.caption-overlay>span\.approved-layout-lines\{([^}]*)\}/)![1];
  const line = css.match(/\.caption-overlay \.caption-line\{([^}]*)\}/)![1];
  for (const rule of [approved, line]) {
    assert.ok(rule.includes("overflow-wrap:anywhere"));
    assert.ok(rule.includes("white-space:break-spaces"));
    assert.ok(!/overflow:hidden|text-overflow:ellipsis|line-clamp/.test(rule));
  }
  assert.match(css, /\.caption-overlay>span\{[^}]*box-sizing:border-box;[^}]*min-width:0;max-width:100%/);
  assert.match(css, /\.player-wrap\.has-player-controls\{--caption-controls-offset:72px\}/);
  assert.match(css, /\.player-wrap\.has-player-controls\.controls-hidden\{--caption-controls-offset:0px\}/);
  assert.match(css, /\.player-wrap\.has-player-controls\{--caption-controls-offset:94px\}/);
});

console.log(`CAPTIONS_HARNESS_OK ${checks}`);
