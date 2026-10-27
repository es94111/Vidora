import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";

const moduleSource = readFileSync(new URL("../../static/captions.js", import.meta.url), "utf8");
const { schema, normalisationCases } = JSON.parse(readFileSync(0, "utf8"));
const plain = (value) => JSON.parse(JSON.stringify(value));
let checks = 0;
const check = async (name, action) => {
  await action();
  checks += 1;
  console.log(`CAPTIONS_OK ${name}`);
};

class Target {
  listeners = new Map();
  addEventListener(name, listener) {
    if (!this.listeners.has(name)) this.listeners.set(name, new Set());
    this.listeners.get(name).add(listener);
  }
  removeEventListener(name, listener) { this.listeners.get(name)?.delete(listener); }
  dispatch(name, event = {}) { for (const listener of this.listeners.get(name) || []) listener(event); }
  get listenerCount() { return [...this.listeners.values()].reduce((sum, items) => sum + items.size, 0); }
}

const safeStyle = () => Object.defineProperty({}, "cssText", { set() { assert.fail("No interpolated CSS text"); } });
class Element extends Target {
  constructor(tag, doc) {
    super();
    this.tagName = tag.toUpperCase(); this.ownerDocument = doc;
    this.attributes = new Map(); this.children = []; this.style = safeStyle();
    this.className = ""; this.hidden = false; this.value = ""; this.id = "";
    this.width = 640; this.height = 360;
    this.classList = {
      contains: (value) => this.className.split(/\s+/).includes(value),
      add: (...values) => { this.className = [...new Set([...this.className.split(/\s+/).filter(Boolean), ...values])].join(" "); },
      remove: (...values) => { this.className = this.className.split(/\s+/).filter((name) => !values.includes(name)).join(" "); },
      toggle: (value, force) => {
        const enabled = force === undefined ? !this.classList.contains(value) : force;
        this.classList[enabled ? "add" : "remove"](value);
        return enabled;
      },
    };
  }
  setAttribute(name, value) { assert.notEqual(name, "style"); this.attributes.set(name, String(value)); }
  getAttribute(name) { return this.attributes.get(name) ?? null; }
  removeAttribute(name) { this.attributes.delete(name); if (name === "src") this.src = ""; }
  append(...children) { this.children.push(...children); }
  replaceChildren(...children) { this.children = children; }
  set textContent(value) { this.children = [{ nodeType: 3, textContent: String(value) }]; }
  get textContent() { return this.children.map((child) => child.textContent).join(""); }
  set innerHTML(_) { assert.fail("Caption text must not become HTML"); }
  getBoundingClientRect() { return { width: this.width, height: this.height }; }
}

function environment({ native = true, blob = true, sheet = true } = {}) {
  const doc = new Target();
  const view = new Target();
  const timers = new Map();
  const frames = new Map();
  const observers = [];
  const blobs = new Map();
  const revoked = [];
  let nextTimer = 0;
  let created = 0;
  const styleSheet = {
    cssRules: [],
    insertRule(text, index) {
      assert.match(text, /^video\[data-vidora-caption-engine="vc\d+"\]::cue(?:\(\.(?:source|translation)\))? \{\}$/);
      this.cssRules.splice(index, 0, { selectorText: text.split(" {")[0], style: safeStyle() });
      return index;
    },
    deleteRule(index) { this.cssRules.splice(index, 1); },
  };
  doc.defaultView = view;
  doc.fullscreenElement = null;
  doc.webkitFullscreenElement = null;
  doc.createElement = (tag) => { assert.notEqual(tag.toLowerCase(), "style"); return new Element(tag, doc); };
  doc.createTextNode = (value) => ({ nodeType: 3, textContent: String(value) });
  doc.querySelector = (selector) => {
    assert.equal(selector, "link[data-vidora-captions]", "no owner DOM lookups");
    return sheet ? { sheet: styleSheet } : null;
  };
  view.requestAnimationFrame = (callback) => { const id = ++nextTimer; frames.set(id, callback); return id; };
  view.cancelAnimationFrame = (id) => frames.delete(id);
  const context = createContext({
    document: doc, window: view, Blob: blob ? Blob : undefined,
    URL: blob ? {
      createObjectURL(value) { const url = `blob:caption-${++created}`; blobs.set(url, value); return url; },
      revokeObjectURL(url) { revoked.push(url); blobs.delete(url); },
    } : undefined,
    setTimeout(callback) { const id = ++nextTimer; timers.set(id, callback); return id; },
    clearTimeout(id) { timers.delete(id); },
    ResizeObserver: class {
      constructor(callback) { this.callback = callback; this.disconnected = false; observers.push(this); }
      observe(target) { this.target = target; }
      disconnect() { this.disconnected = true; }
    },
    fetch() { assert.fail("The engine must never fetch owner or share data"); },
    console,
  });
  runInContext(moduleSource, context, { filename: "captions.js" });
  const create = (data, prefix = "viewer_", extra = {}) => {
    const player = doc.createElement("video");
    let time = 0.5;
    Object.defineProperty(player, "currentTime", { get: () => time, set() { assert.fail("Caption changes must not seek"); } });
    for (const [key, value] of Object.entries({ src: "/media/synthetic.mp4", paused: false,
      playbackRate: 1.25, volume: 0.6, muted: false, videoWidth: 640, videoHeight: 360 })) {
      Object.defineProperty(player, key, { value });
    }
    for (const name of ["load", "play", "pause"]) player[name] = () => assert.fail(`No player.${name}()`);
    player.webkitPresentationMode = "inline";
    player.webkitDisplayingFullscreen = false;
    const overlay = doc.createElement("div");
    const source = doc.createElement("span");
    const translation = doc.createElement("span");
    const panel = doc.createElement("div");
    const track = doc.createElement("track");
    track.track = native ? { mode: "disabled" } : null;
    overlay.append(translation, source);
    const engine = context.VidoraCaptions.create({ player, overlay, source, translation, track, panel,
      controlPrefix: prefix, schema, data, ...extra });
    return { engine, player, overlay, source, translation, track, panel, setTime(value) { time = value; } };
  };
  return { api: context.VidoraCaptions, create, doc, view, timers, frames, observers, blobs, revoked,
    styleSheet, get created() { return created; },
    flushFrames() { const callbacks = [...frames.values()]; frames.clear(); callbacks.forEach((callback) => callback()); },
    flushTimers() { const callbacks = [...timers.values()]; timers.clear(); callbacks.forEach((callback) => callback()); },
  };
}

const captionData = () => ({
  id: "granted-video", revision: 1, duration_ms: 1000,
  settings: { caption_format: "ass", caption_language_override: "bilingual" },
  segments: [{ id: 1, ordinal: 0, start_ms: 0, end_ms: 1000,
    source_text: "A: literal", translated_text: "B: literal", speaker: "PRIVATE SPEAKER" }],
  translation_cues: [], layout: null,
});
const descendants = (node) => [node, ...node.children.flatMap((child) => child.children ? descendants(child) : [])];

await check("server schema and normalisation parity", () => {
  const { api } = environment();
  assert.equal(schema.fields.length, 25);
  assert.equal(schema.groups.length, 6);
  for (const { settings, expected } of normalisationCases) {
    assert.deepEqual(plain(api.normaliseValues(settings, schema)), expected, JSON.stringify(settings));
  }
  assert.equal(api.captionMode(null, null), "bilingual");
  assert.equal(api.normaliseStyle(null, schema).fontSize, schema.fields.find((field) => field.key === "font_size").default);
  assert.equal(api.normaliseValues({ font_size: [48] }, schema).font_size, 22);
  assert.equal(api.normaliseValues({ font_size: "0x20" }, schema).font_size, 22);
  assert.equal(api.styleSchema({ fields: [{ key: "__proto__", type: "text" }] }).fields.length, 0);
});

await check("configurable controls and isolated instances", () => {
  const env = environment();
  const data = captionData();
  const changes = [];
  const first = env.create(() => data, "shareLocal_", { onStyleInput: (values) => changes.push(plain(values)) });
  const second = env.create(captionData(), "other_");
  first.engine.renderControls(); second.engine.renderControls();
  assert.equal(first.panel.children.length, 6);
  const inputs = descendants(first.panel).filter((node) => /^(INPUT|SELECT)$/.test(node.tagName));
  assert.deepEqual(inputs.map((node) => node.id).sort(), schema.fields.map((field) => `shareLocal_${field.key}`).sort());
  const font = inputs.find((node) => node.id === "shareLocal_font_size");
  font.value = "100000";
  first.panel.dispatch("input", { target: font });
  assert.equal(changes.length, 1);
  assert.equal(changes[0].font_size, schema.fields.find((field) => field.key === "font_size").max);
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
  assert.match(await env.blobs.get(prepared).text(), /<c.translation>B: literal<\/c>\n<c.source>A: literal<\/c>/);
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
  assert.match(view.engine.presentation().note, /近似/);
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
  assert.match(view.engine.presentation().note, /並非逐像素相同/);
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
    const presentations = [];
    const view = env.create(data, "viewer_", { onPresentationChange: (info) => presentations.push(info.nativeFullscreen) });
    view.engine.apply();
    const payload = await env.blobs.get(view.track.src).text();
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
  assert.ok(view.engine.nativePayload().includes('&lt;img src=x onerror="evil()"&gt; &amp; A:'));
  for (const rule of env.styleSheet.cssRules) {
    assert.ok(!rule.selectorText.includes("Arial"));
    assert.ok(!JSON.stringify(rule.style).includes("NaN"));
  }
  const base = env.styleSheet.cssRules[0].style;
  assert.equal(base.color, "#ffffff");
  assert.ok(!/[{};/*]/.test(base.fontFamily));
  assert.ok(view.source.style.transform.includes("scale(0.1, 1)"));
  assert.ok(view.source.style.transform.includes("rotate(180deg)"));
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
  data.settings.inline_font_scale = true;
  view.engine.apply();
  assert.equal(view.source.textContent, "normallargebounded");
  assert.equal(view.source.children[1].className, "caption-inline-run");
  assert.equal(view.source.children[1].style.fontSize, "76px");
  assert.equal(view.source.children[2].style.fontSize, "760px");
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
  assert.equal(env.created, beforeResize, "resize updates native CSS without reloading cue data");
  data.segments = data.segments.map((row) => ({ ...row, source_text: "changed" })); view.engine.apply();
  data.layout = { layouts: [{ cue_id: 1, source_lines: ["layout changed"] }] }; view.engine.apply();
  data.settings.font_color = "#00ff00"; view.engine.apply();
  view.engine.invalidate(); view.engine.apply();
  assert.equal(env.created, beforeResize + 4);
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

console.log(`CAPTIONS_HARNESS_OK ${checks}`);
