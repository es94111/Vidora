// Optional Node 22+ / local Chrome regression (no downloads):
// CHROME_BIN=/path/to/chrome node tests/frontend/captions-layout-harness.ts
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { existsSync, mkdirSync, readFileSync, rmSync } from "node:fs";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { setTimeout as delay } from "node:timers/promises";

interface CaptionsLayoutSchemaField {
  key: string;
  type: string;
  default: number | string | boolean;
  min?: number;
  max?: number;
}
interface CaptionsLayoutSchema {
  fields: CaptionsLayoutSchemaField[];
  groups: string[];
}
interface CaptionsLayoutSettings {
  caption_format?: string;
  caption_alignment?: number;
  [key: string]: unknown;
}
interface CaptionsLayoutTranslationCue {
  id: number;
  start_ms: number;
  end_ms: number;
  text: string;
}
interface CaptionsLayoutSegment {
  id: number;
  start_ms: number;
  end_ms: number;
  source_text: string;
  translated_text: string;
}
interface CaptionsLayoutLayoutEntry {
  cue_id: number;
  source_lines?: string[];
  translated_lines?: string[];
}
interface CaptionsLayoutCaptionData {
  id: string;
  revision: number;
  duration_ms: number;
  mode: string;
  settings: CaptionsLayoutSettings;
  translation_cues: CaptionsLayoutTranslationCue[];
  segments: CaptionsLayoutSegment[];
  layout: { layouts: CaptionsLayoutLayoutEntry[] } | null;
}
interface CaptionsLayoutSnapshot {
  sourceLines: string[];
  translatedLines: string[];
}
interface CaptionsLayoutCreateOptions {
  player: HTMLVideoElement;
  overlay: HTMLDivElement;
  source: HTMLSpanElement;
  translation: HTMLSpanElement;
  track: HTMLTrackElement | null;
  container: HTMLDivElement;
  schema: CaptionsLayoutSchema;
  data: CaptionsLayoutCaptionData;
}
interface CaptionsLayoutEngine {
  apply(): void;
  render(): void;
  destroy(): void;
  snapshot(ms?: number): CaptionsLayoutSnapshot;
}
interface CaptionsLayoutCaptionsApi {
  create(options: CaptionsLayoutCreateOptions): CaptionsLayoutEngine;
}
interface CaptionsLayoutFixtureConfig {
  width?: number;
  height?: number;
  border?: boolean;
  videoWidth?: number;
  videoHeight?: number;
  sourceLines?: string[];
  translatedLines?: string[];
  source?: string;
  translation?: string;
  mode?: string;
  settings?: CaptionsLayoutSettings;
  approved?: boolean;
  nativeTrack?: boolean;
}
interface CaptionsLayoutPictureRect {
  left: number;
  top: number;
  width: number;
  height: number;
}
interface CaptionsLayoutFixture {
  engine: CaptionsLayoutEngine;
  data: CaptionsLayoutCaptionData;
  player: HTMLVideoElement;
  overlay: HTMLDivElement;
  source: HTMLSpanElement;
  translation: HTMLSpanElement;
  track: HTMLTrackElement | null;
  container: HTMLDivElement;
  picture(): CaptionsLayoutPictureRect;
  bounded(name: string): void;
  time(value: number): void;
  intrinsic(width: number, height: number): void;
  destroy(): void;
}
interface CaptionsLayoutCdpExceptionDetails {
  exception?: { description?: string };
  text?: string;
}
interface CaptionsLayoutCdpDomNode {
  nodeId: number;
  parentId: number;
  nodeName: string;
  attributes: string[];
  children?: CaptionsLayoutCdpDomNode[];
  shadowRoots?: CaptionsLayoutCdpDomNode[];
}
interface CaptionsLayoutCdpCallResult {
  result?: { value?: unknown };
  exceptionDetails?: CaptionsLayoutCdpExceptionDetails;
  computedStyle?: { name: string; value: string }[];
  quads?: number[][];
  root?: CaptionsLayoutCdpDomNode;
}
interface CaptionsLayoutCdpMessage {
  id?: number;
  error?: { message?: string };
  result: CaptionsLayoutCdpCallResult;
}
interface CaptionsLayoutCdpPending {
  resolve: (value: CaptionsLayoutCdpCallResult) => void;
  reject: (reason?: unknown) => void;
  timer: ReturnType<typeof setTimeout>;
}
interface CaptionsLayoutCdpTarget {
  type: string;
  webSocketDebuggerUrl: string;
}
interface CaptionsLayoutChecksRun {
  exceptionDetails?: CaptionsLayoutCdpExceptionDetails;
  result: { value: string[] };
}
type CaptionsLayoutCdpParams = Record<string, string | number | boolean>;

declare global {
  var VidoraCaptions: CaptionsLayoutCaptionsApi;
  var captionWrapperFixture: CaptionsLayoutFixture;
  var captionNativeFixture: CaptionsLayoutFixture;
  var captionNativeCanvas: HTMLCanvasElement;
}

const root = fileURLToPath(new URL("../../", import.meta.url));
const chrome = process.env.CHROME_BIN || [
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  "/usr/bin/chromium", "/usr/bin/chromium-browser", "/usr/bin/google-chrome",
].find(existsSync);
assert.ok(chrome, "Set CHROME_BIN to a locally installed Chrome/Chromium; no dependency download is needed");
// The schema is the Go server's captions.Schema, kept in step by
// internal/captions/style_fixture_test.go.
const schema = JSON.parse(readFileSync(join(root, "tests/frontend/fixtures/captions-schema.json"), "utf8")) as CaptionsLayoutSchema;
const profile = join(root, `.caption-layout-browser-${process.pid}`);
const assets = new Map<string, [string, string | Buffer]>([
  ["/captions.js", ["text/javascript", readFileSync(join(root, "static/captions.js"))]],
  ["/captions.css", ["text/css", readFileSync(join(root, "static/captions.css"))]],
  ["/", ["text/html", '<!doctype html><meta charset="utf-8"><link rel="stylesheet" data-vidora-captions href="/captions.css"><script src="/captions.js"></script>']],
]);
const server = createServer((request, response) => {
  const asset = assets.get(request.url!);
  response.writeHead(asset ? 200 : 404, { "Content-Type": asset?.[0] || "text/plain" });
  response.end(asset?.[1] || "Not found");
});
let browser!: ReturnType<typeof spawn>;
let socket!: WebSocket;
let profileCreated = false;

async function connect(url: string) {
  socket = new WebSocket(url);
  await once(socket, "open");
  let nextId = 0;
  const pending = new Map<number, CaptionsLayoutCdpPending>();
  socket.addEventListener("message", (event: MessageEvent) => {
    const message = JSON.parse(event.data) as CaptionsLayoutCdpMessage;
    if (!pending.has(message.id!)) return;
    const { resolve, reject, timer } = pending.get(message.id!)!;
    pending.delete(message.id!); clearTimeout(timer);
    if (message.error) reject(new Error(JSON.stringify(message.error)));
    else resolve(message.result);
  });
  socket.addEventListener("close", () => {
    for (const { reject, timer } of pending.values()) {
      clearTimeout(timer); reject(new Error("Chrome debugging connection closed"));
    }
    pending.clear();
  });
  return (method: string, params: CaptionsLayoutCdpParams = {}) => new Promise<CaptionsLayoutCdpCallResult>((resolve, reject) => {
    const id = ++nextId;
    const timer = setTimeout(() => { pending.delete(id); reject(new Error(`Chrome timed out: ${method}`)); }, 60000);
    pending.set(id, { resolve, reject, timer });
    socket.send(JSON.stringify({ id, method, params }));
  });
}

async function layoutChecks(schema: CaptionsLayoutSchema) {
  const checks: string[] = [];
  const require = (condition: boolean | number | undefined, message: string) => { if (!condition) throw new Error(message); };
  const settle = () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  const defaults = Object.fromEntries(schema.fields.map((field) => [field.key, field.default] as const));
  const fixture = (config: CaptionsLayoutFixtureConfig = {}): CaptionsLayoutFixture => {
    const container = document.createElement("div");
    container.id = "caption-layout-fixture";
    Object.assign(container.style, { position: "relative", width: `${config.width || 640}px`,
      height: `${config.height || 360}px`, margin: "31px", border: config.border ? "7px solid transparent" : "0",
      padding: config.border ? "11px" : "0" });
    const player = document.createElement("video");
    Object.assign(player.style, { display: "block", width: "100%", height: "100%", objectFit: "contain", background: "black",
      boxSizing: "border-box", border: config.border ? "3px solid transparent" : "0", padding: config.border ? "5px" : "0" });
    let intrinsicWidth = config.videoWidth || 1920;
    let intrinsicHeight = config.videoHeight || 1080;
    let seconds = 0.5;
    Object.defineProperties(player, {
      videoWidth: { get: () => intrinsicWidth }, videoHeight: { get: () => intrinsicHeight }, currentTime: { get: () => seconds },
    });
    const overlay = document.createElement("div");
    const source = document.createElement("span");
    const translation = document.createElement("span");
    overlay.append(translation, source); container.append(player, overlay); document.body.append(container);
    const sourceText = config.sourceLines?.join("\n") || config.source || "VeryLongUnbrokenCaption".repeat(32);
    const translatedText = config.translatedLines?.join("\n") || config.translation || "這是一段需要留在實際影片畫面內的長字幕".repeat(24);
    const data: CaptionsLayoutCaptionData = { id: "layout", revision: 1, duration_ms: 45000, mode: config.mode || "bilingual",
      settings: { ...defaults, caption_format: "ass", ...config.settings }, translation_cues: [],
      segments: [{ id: 1, start_ms: 0, end_ms: 45000, source_text: sourceText, translated_text: translatedText }],
      layout: config.approved ? { layouts: [{ cue_id: 1, source_lines: config.sourceLines || [sourceText],
        translated_lines: config.translatedLines || [translatedText] }] } : null };
    const track: HTMLTrackElement | null = config.nativeTrack ? document.createElement("track") : null;
    if (track) { track.kind = "subtitles"; player.append(track); }
    const engine = VidoraCaptions.create({ player, overlay, source, translation, track, container, schema, data });
    engine.apply();
    const picture = () => {
      const rect = player.getBoundingClientRect();
      const css = getComputedStyle(player);
      const left = parseFloat(css.borderLeftWidth) + parseFloat(css.paddingLeft);
      const top = parseFloat(css.borderTopWidth) + parseFloat(css.paddingTop);
      const width = rect.width - left - parseFloat(css.borderRightWidth) - parseFloat(css.paddingRight);
      const height = rect.height - top - parseFloat(css.borderBottomWidth) - parseFloat(css.paddingBottom);
      const scale = Math.min(width / intrinsicWidth, height / intrinsicHeight);
      return { left: rect.left + left + (width - intrinsicWidth * scale) / 2,
        top: rect.top + top + (height - intrinsicHeight * scale) / 2, width: intrinsicWidth * scale, height: intrinsicHeight * scale };
    };
    const bounded = (name: string) => {
      const bounds = picture();
      require(!overlay.hidden, `${name}: captions should be visible`);
      for (const element of [source, translation].filter((node) => !node.hidden)) {
        const range = document.createRange(); range.selectNodeContents(element);
        const rectangles = [element.getBoundingClientRect(), range.getBoundingClientRect(),
          ...element.querySelectorAll(".caption-line,.caption-inline-run")].map((item) => ((item as Element).getBoundingClientRect?.() || item) as DOMRect);
        for (const rect of rectangles) {
          if (!rect.width || !rect.height) continue;
          require(rect.left >= bounds.left - 0.5 && rect.top >= bounds.top - 0.5
            && rect.right <= bounds.left + bounds.width + 0.5 && rect.bottom <= bounds.top + bounds.height + 0.5,
          `${name}: caption ${JSON.stringify(rect.toJSON())} exceeds picture ${JSON.stringify(bounds)}; player ${JSON.stringify(player.getBoundingClientRect().toJSON())}; container ${JSON.stringify(container.getBoundingClientRect().toJSON())}; overlay ${overlay.getAttribute("style")}; offset parent ${overlay.offsetParent?.id}`);
        }
      }
    };
    return { engine, data, player, overlay, source, translation, track, container, picture, bounded,
      time(value: number) { seconds = value; engine.render(); },
      intrinsic(width: number, height: number) { intrinsicWidth = width; intrinsicHeight = height; player.dispatchEvent(new Event("resize")); },
      destroy() { engine.destroy(); container.remove(); } };
  };

  const cases: [string, CaptionsLayoutFixtureConfig][] = [
    ["long unbroken bilingual", {}],
    ["approved long bilingual", { approved: true }],
    ["approved spacing and three-line breaks", { approved: true, sourceLines: ["  first source ", " second ", " third  "],
      translatedLines: ["  第一行 ", " 第二行 ", " 第三行  "], settings: { max_lines: 3, secondary_max_lines: 3 } }],
    ["portrait picture", { videoWidth: 1080, videoHeight: 1920, approved: true }],
    ["square letterbox", { width: 640, height: 640 }],
    ["narrow picture", { width: 96, height: 54, approved: true }],
    ["tiny picture", { width: 48, height: 27 }],
    ["bordered containing block", { width: 320, height: 180, videoWidth: 1080, videoHeight: 1920, border: true }],
    ["oversized ASS transforms", { approved: true, settings: { scale_x: 300, scale_y: 300, rotation: 55, spacing: 8, outline_width: 8, shadow_depth: 8 } }],
    ["giant inline font runs", { approved: true, settings: { inline_font_scale: true },
      source: "{\\fs400}" + "W".repeat(180), translation: "{\\fs300}" + "長字幕".repeat(90) }],
    ["original only", { mode: "original", width: 160, height: 90, source: "{" + "W".repeat(180) + "👩🏽‍💻".repeat(8) + "}" }],
    ["translation only", { mode: "translated", width: 160, height: 90 }],
    ["single enormous grapheme", { width: 48, height: 27, source: "👩🏽‍💻", translation: "👨‍👩‍👧‍👦" }],
  ];
  for (const [name, config] of cases) {
    const view = fixture(config);
    await settle();
    for (let alignment = 1; alignment <= 9; alignment += 1) {
      view.data.settings.caption_alignment = alignment; view.engine.apply();
      view.bounded(`${name}, alignment ${alignment}`);
      const firstPage = view.source.textContent;
      view.time(44.99); view.bounded(`${name}, last page`);
      if (config.approved && config.width === 96) require(view.source.textContent !== firstPage, `${name}: long approved captions paginate`);
      view.time(0.5);
    }
    const snapshot = view.engine.snapshot(500);
    if (config.approved) {
      require(snapshot.sourceLines.join("\n") === view.data.segments[0].source_text, `${name}: approved source must be unchanged`);
      require(snapshot.translatedLines.join("\n") === view.data.segments[0].translated_text, `${name}: approved translation must be unchanged`);
      if (config.sourceLines) require(JSON.stringify([...view.source.children].map((node) => node.textContent))
        === JSON.stringify(config.sourceLines), `${name}: approved breaks and spacing should stay intact when they fit`);
    }
    view.destroy(); checks.push(name);
  }
  {
    // The default budget shows one line of at most 16 Chinese characters,
    // and a longer caption is paged evenly (10 + 9, not 16 + 3).
    const translation = "這是一段需要留在實際影片畫面內的長字幕";
    const view = fixture({ width: 1280, height: 720, source: "Short caption", translation });
    await settle();
    const first = view.translation.textContent!;
    view.time(44.99);
    const last = view.translation.textContent!;
    require(first + last === translation && first.length === 10 && last.length === 9,
      `one-line budget should page evenly: ${first} / ${last}`);
    view.destroy(); checks.push("one-line budget pages evenly");
  }
  {
    // Approved breaks are never re-flowed, but lines beyond the line budget
    // are paged in turn.
    const lines = ["  first source ", " second ", " third  "];
    const view = fixture({ approved: true, sourceLines: lines, translatedLines: ["  第一行 ", " 第二行 ", " 第三行  "] });
    await settle();
    const shown = (seconds: number) => { view.time(seconds); return JSON.stringify([...view.source.children].map((node) => node.textContent)); };
    require(shown(0.5) === JSON.stringify([lines[0]]) && shown(25) === JSON.stringify([lines[1]])
      && shown(44.99) === JSON.stringify([lines[2]]), "approved lines beyond the line budget should page one at a time");
    view.destroy(); checks.push("approved breaks paged by the line budget");
  }
  for (const format of ["ass", "vtt"]) {
    const sized = fixture({ nativeTrack: true, source: "Short caption", translation: "清楚但不遮擋畫面的字幕",
      settings: { caption_format: format } });
    const expected = (defaults.font_size as number) * 1.9 / 3;
    const cueRule = [...document.querySelector<HTMLLinkElement>("link[data-vidora-captions]")!.sheet!.cssRules].find((rule: CSSRule) =>
      (rule as CSSStyleRule).selectorText?.includes(sized.player.getAttribute("data-vidora-caption-engine")!) && (rule as CSSStyleRule).selectorText.endsWith("::cue")) as CSSStyleRule;
    for (const [width, height] of [[320, 180], [640, 360], [1280, 720], [1920, 1080], [3840, 2160]]) {
      sized.intrinsic(width, height); await settle();
      require(Math.abs(parseFloat(getComputedStyle(sized.translation).fontSize) - expected) < 0.01,
        `${format}: ${width}×${height} must not inflate subtitles on the same 640×360 picture`);
      require(Math.abs(parseFloat(cueRule.style.fontSize) - expected) < 0.01,
        `${format}: the native subtitle size must match the overlay size`);
      if (format === "ass") {
        sized.bounded(`${format}: resolution-independent size`);
        const source = sized.source.getBoundingClientRect();
        const translation = sized.translation.getBoundingClientRect();
        require(Math.max(source.bottom, translation.bottom) - Math.min(source.top, translation.top) < sized.picture().height * 0.2,
          "short bilingual subtitles should occupy less than a fifth of the picture height");
      }
    }
    sized.container.style.width = "960px"; sized.container.style.height = "540px";
    await settle();
    require(Math.abs(parseFloat(getComputedStyle(sized.translation).fontSize) - expected * 1.5) < 0.01,
      `${format}: subtitles should grow with the displayed picture`);
    sized.destroy(); checks.push(`${format} resolution-independent caption sizing and display resize`);
  }
  const stacked = fixture({ width: 640, height: 360, source: "English secondary subtitle", translation: "中文主要字幕",
    settings: { caption_alignment: 2, secondary_caption_alignment: 2, font_size: 36, secondary_font_size: 12 } });
  await settle();
  for (let alignment = 1; alignment <= 9; alignment += 1) {
    stacked.data.settings.caption_alignment = alignment;
    stacked.data.settings.secondary_caption_alignment = alignment;
    stacked.engine.apply();
    const primaryBox = stacked.translation.getBoundingClientRect();
    const secondaryBox = stacked.source.getBoundingClientRect();
    require(primaryBox.bottom <= secondaryBox.top + 1,
      `bilingual overlay captions with matching positions should stack without overlapping at ${alignment} (primary ${primaryBox.top}-${primaryBox.bottom}, secondary ${secondaryBox.top}-${secondaryBox.bottom})`);
  }
  stacked.destroy(); checks.push("independently styled bilingual overlays remain stacked at all positions");
  const view = fixture({ width: 640, height: 640, approved: true });
  view.intrinsic(1080, 1920); view.bounded("metadata aspect change");
  view.container.style.width = "200px"; view.container.style.height = "120px";
  await settle(); view.bounded("ResizeObserver");
  document.fonts.dispatchEvent(new Event("loadingdone")); await settle(); view.bounded("font loading");
  globalThis.captionWrapperFixture = view;
  checks.push("metadata, resize and fonts");
  const native = fixture({ nativeTrack: true, width: 160, height: 90 });
  for (let attempt = 0; attempt < 50 && native.track!.readyState !== 2; attempt += 1) {
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  require(native.track!.readyState === 2, "Chrome should parse the prepared WebVTT track");
  const cues = [...native.track!.track.cues!] as VTTCue[];
  require(cues.length > 2, "long native captions should be paginated");
  require(cues[0].startTime === 0 && cues.at(-1)!.endTime === 45, "native paging should retain cue timing bounds");
  for (let index = 0; index < cues.length; index += 1) {
    const cue = cues[index];
    require(cue.endTime > cue.startTime && cue.startTime >= (cues[index - 1]?.startTime || 0),
      "independently styled native cues should be ordered and have positive durations");
    require(cue.snapToLines === false && (cue.line as number) >= 0 && (cue.line as number) < 100,
      "native caption anchors stay within the video viewport, including players without line-align support");
    require(cue.getCueAsHTML().textContent!.split("\n").length === 1, "each native cue should show one line under the default budget");
  }
  const pairedTranslation = cues.find((cue) => cue.text.includes("<c.translation>"));
  const pairedSource = pairedTranslation && cues.find((cue) => cue.text.includes("<c.source>")
    && cue.startTime === pairedTranslation.startTime && cue.endTime === pairedTranslation.endTime);
  require(Boolean(pairedTranslation && pairedSource), "native bilingual cues should retain matching independent timing");
  const engineId = native.player.getAttribute("data-vidora-caption-engine")!;
  const nativeRule = (role: string) => Array.from(document.styleSheets).flatMap((sheet) => Array.from(sheet.cssRules))
    .find((rule) => (rule as CSSStyleRule).selectorText?.includes(engineId)
      && (rule as CSSStyleRule).selectorText.endsWith(`::cue(.${role})`)) as CSSStyleRule | undefined;
  const translationStyle = nativeRule("translation");
  const sourceStyle = nativeRule("source");
  require(Boolean(translationStyle && sourceStyle), "native cues should retain language-specific style rules");
  const cueHeight = (cue: VTTCue, rule: CSSStyleRule) => Math.min(100,
    (cue.getCueAsHTML().textContent!.split("\n").length * 1.5 + 0.3)
      * parseFloat(rule.style.fontSize) / native.picture().height * 100);
  const gap = Math.min(4, native.picture().height * 0.02) / native.picture().height * 100;
  require((pairedTranslation!.line as number) + cueHeight(pairedTranslation!, translationStyle!) + gap
    <= (pairedSource!.line as number) + 0.1,
  "native bilingual captions with matching positions should stack without overlapping");
  checks.push("real WebVTT parser, timing, line limits and compatible bottom placement");
  const canvas = document.createElement("canvas");
  canvas.width = 1920; canvas.height = 1080;
  canvas.getContext("2d")!.fillRect(0, 0, canvas.width, canvas.height);
  native.player.srcObject = canvas.captureStream(1);
  native.player.muted = true;
  native.data.settings.caption_format = "vtt"; native.engine.apply();
  await native.player.play();
  for (let attempt = 0; attempt < 50 && !native.track!.track.activeCues?.length; attempt += 1) {
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  require(native.track!.track.activeCues?.length, "native captions should be active during playback");
  await settle();
  globalThis.captionNativeFixture = native;
  globalThis.captionNativeCanvas = canvas;
  return checks;
}

try {
  mkdirSync(profile); profileCreated = true;
  await new Promise<void>((resolve, reject) => { server.once("error", reject); server.listen(0, "127.0.0.1", resolve); });
  browser = spawn(chrome, ["--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-background-networking",
    "--disable-sync", "--disable-component-update", "--disable-extensions", "--disable-crash-reporter", "--metrics-recording-only",
    "--password-store=basic", "--use-mock-keychain", "--window-size=1280,900", "--remote-debugging-port=0", `--user-data-dir=${profile}`, "about:blank"],
  { cwd: root, env: { ...process.env, TMPDIR: profile }, stdio: ["ignore", "ignore", "pipe"] });
  const browserUrl = await new Promise<string>((resolve, reject) => {
    let output = "";
    const timer = setTimeout(() => reject(new Error(`Chrome did not start: ${output.slice(-2000)}`)), 30000);
    browser.stderr!.on("data", (chunk: Buffer) => {
      output += String(chunk);
      const match = output.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (match) { clearTimeout(timer); resolve(match[1]); }
    });
    browser.once("error", (error: Error) => { clearTimeout(timer); reject(error); });
    browser.once("exit", (code: number | null) => { clearTimeout(timer); reject(new Error(`Chrome exited (${code}): ${output.slice(-2000)}`)); });
  });
  const address = new URL(browserUrl);
  const tabs = await fetch(`http://${address.host}/json/list`).then((response) => response.json()) as CaptionsLayoutCdpTarget[];
  const cdp = await connect(tabs.find((tab) => tab.type === "page")!.webSocketDebuggerUrl);
  await cdp("Page.enable");
  await cdp("Page.navigate", { url: `http://127.0.0.1:${(server.address() as AddressInfo).port}/` });
  let ready = false;
  for (let attempt = 0; attempt < 60; attempt += 1) {
    const result = await cdp("Runtime.evaluate", { expression: "typeof VidoraCaptions !== 'undefined' && document.readyState === 'complete'" });
    if (result.result!.value) { ready = true; break; }
    await delay(50);
  }
  assert.ok(ready, "Local caption fixture should load");
  const result = await cdp("Runtime.evaluate", { expression: `(${layoutChecks})(${JSON.stringify(schema)})`,
    awaitPromise: true, returnByValue: true, userGesture: true }) as CaptionsLayoutChecksRun;
  assert.ok(!result.exceptionDetails, result.exceptionDetails?.exception?.description || result.exceptionDetails?.text || "Runtime.evaluate failed");
  const wrapperPointResult = await cdp("Runtime.evaluate", { expression: `(() => {
    const view = captionWrapperFixture;
    globalThis.captionWrapperFullscreenError = null;
    view.container.addEventListener("click", () => {
      view.container.requestFullscreen().catch(error => { globalThis.captionWrapperFullscreenError = String(error); });
    }, { once: true });
    const rect = view.container.getBoundingClientRect();
    return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
  })()`, returnByValue: true });
  const wrapperPoint = wrapperPointResult.result!.value as { x: number; y: number };
  await cdp("Page.bringToFront");
  await cdp("Input.dispatchMouseEvent", { type: "mousePressed", x: wrapperPoint.x, y: wrapperPoint.y, button: "left", clickCount: 1 });
  await cdp("Input.dispatchMouseEvent", { type: "mouseReleased", x: wrapperPoint.x, y: wrapperPoint.y, button: "left", clickCount: 1 });
  const wrapperFullscreen = await cdp("Runtime.evaluate", { expression: `(async () => {
    const view = captionWrapperFixture;
    await new Promise(resolve => setTimeout(resolve, 300));
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    if (globalThis.captionWrapperFullscreenError) throw new Error(globalThis.captionWrapperFullscreenError);
    view.bounded("wrapper fullscreen");
    if (document.fullscreenElement !== view.container) throw new Error("wrapper actually entered fullscreen");
    await document.exitFullscreen();
    await new Promise(resolve => setTimeout(resolve, 300));
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    view.bounded("fullscreen exit");
    view.destroy();
    delete globalThis.captionWrapperFixture;
    return true;
  })()`, awaitPromise: true, returnByValue: true });
  assert.ok(!wrapperFullscreen.exceptionDetails, wrapperFullscreen.exceptionDetails?.exception?.description || wrapperFullscreen.exceptionDetails?.text || "Runtime.evaluate failed");
  assert.equal(wrapperFullscreen.result!.value, true, "wrapper fullscreen checks should complete");
  result.result.value.push("actual wrapper fullscreen");
  await cdp("DOM.enable"); await cdp("CSS.enable");
  const nativeBounds = async (label: string, languages: number) => {
    // Hold the frame still while measuring: one-line pages change the painted
    // cue often, and a cue replaced mid-measurement leaves no node to measure.
    await cdp("Runtime.evaluate", { expression: "captionNativeFixture.player.pause()" });
    try {
      await measureNativeBounds(label, languages);
    } finally {
      await cdp("Runtime.evaluate", { expression: "captionNativeFixture.player.play()", awaitPromise: true });
    }
  };
  const measureNativeBounds = async (label: string, languages: number) => {
    const tree = await cdp("DOM.getDocument", { depth: -1, pierce: true });
    const nodes: CaptionsLayoutCdpDomNode[] = [];
    const visit = (node: CaptionsLayoutCdpDomNode, parent?: CaptionsLayoutCdpDomNode, cue = false) => {
      cue ||= node.attributes?.includes("cue");
      if (cue && node.nodeName === "#text") nodes.push({ ...node, parentId: parent!.nodeId });
      for (const child of node.children || []) visit(child, node, cue);
      for (const root of node.shadowRoots || []) visit(root, node, cue);
    };
    visit(tree.root!);
    const picture = (await cdp("Runtime.evaluate", { expression: "captionNativeFixture.picture()", returnByValue: true })).result!.value as CaptionsLayoutPictureRect;
    assert.ok(nodes.length >= languages, `${label}: Chrome should paint all native caption languages`);
    for (const node of nodes) {
      const { computedStyle } = await cdp("CSS.getComputedStyleForNode", { nodeId: node.parentId });
      const shadows = computedStyle!.find((item) => item.name === "text-shadow")?.value || "";
      const outset = Math.max(0, ...[...shadows.matchAll(/(-?[\d.]+)px\s+(-?[\d.]+)px\s+([\d.]+)px/g)]
        .map((match) => Math.max(Math.abs(Number(match[1])), Math.abs(Number(match[2]))) + Number(match[3]) * 1.5));
      const { quads } = await cdp("DOM.getContentQuads", { nodeId: node.nodeId });
      assert.ok(quads!.length, `${label}: native captions must produce visible text geometry`);
      for (const quad of quads!) {
        for (let index = 0; index < quad.length; index += 2) {
          assert.ok(quad[index] - outset >= picture.left - 0.5 && quad[index] + outset <= picture.left + picture.width + 0.5
            && quad[index + 1] - outset >= picture.top - 0.5 && quad[index + 1] + outset <= picture.top + picture.height + 0.5,
          `${label}: native caption paint exceeds picture: ${JSON.stringify({ picture, quad, outset })}`);
        }
      }
    }
  };
  await nativeBounds("narrow native bilingual", 2);
  result.result.value.push("native bilingual painted bounds including shadows");
  const nativeResize = await cdp("Runtime.evaluate", { expression: `(async () => {
    const native = captionNativeFixture;
    native.container.style.width = '320px'; native.container.style.height = '640px';
    native.data.mode = 'original'; native.data.segments[0].source_text = 'Short caption'; native.data.revision += 1;
    native.engine.apply();
    for (let attempt = 0; attempt < 50 && (native.track.readyState !== 2 || !native.track.track.activeCues?.[0]?.text.includes('Short caption')); attempt += 1) {
      await new Promise(resolve => setTimeout(resolve, 20));
    }
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  })()`, awaitPromise: true });
  assert.ok(!nativeResize.exceptionDetails, nativeResize.exceptionDetails?.exception?.description || "Runtime.evaluate failed");
  await nativeBounds("letterboxed native short caption", 1);
  result.result.value.push("letterboxed native short caption painted bounds");
  const nativeFullscreen = await cdp("Runtime.evaluate", { expression: `(async () => {
    const native = captionNativeFixture;
    native.data.settings.caption_format = 'ass'; native.engine.apply();
    await native.player.requestFullscreen();
    await new Promise(resolve => setTimeout(resolve, 300));
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    return document.fullscreenElement === native.player && native.track.track.mode === 'showing' && native.overlay.hidden;
  })()`, awaitPromise: true, userGesture: true, returnByValue: true });
  assert.ok(nativeFullscreen.result!.value, "Video should actually enter native fullscreen");
  await nativeBounds("native video fullscreen", 1);
  result.result.value.push("actual ASS video fullscreen fallback painted bounds");
  const portrait = await cdp("Runtime.evaluate", { expression: `(async () => {
    await document.exitFullscreen();
    await new Promise(resolve => setTimeout(resolve, 300));
    const native = captionNativeFixture;
    native.container.style.width = '320px'; native.container.style.height = '180px';
    captionNativeCanvas.width = 1080; captionNativeCanvas.height = 1920;
    captionNativeCanvas.getContext('2d').fillRect(0, 0, 1080, 1920);
    native.player.srcObject.getVideoTracks()[0].requestFrame();
    native.intrinsic(1080, 1920);
    native.data.mode = 'bilingual'; native.data.settings.caption_format = 'vtt';
    native.data.segments[0].source_text = '😀'.repeat(80) + '👩🏽‍💻'.repeat(40) + 'LongUnbrokenCaption'.repeat(16);
    native.data.segments[0].translated_text = '👨‍👩‍👧‍👦'.repeat(80);
    native.data.revision += 1; native.engine.apply();
    await new Promise(resolve => setTimeout(resolve, 1100));
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  })()`, awaitPromise: true });
  assert.ok(!portrait.exceptionDetails, portrait.exceptionDetails?.exception?.description || "Runtime.evaluate failed");
  for (let alignment = 1; alignment <= 9; alignment += 1) {
    const aligned = await cdp("Runtime.evaluate", { expression: `(async () => {
      const native = captionNativeFixture;
      native.data.settings.caption_alignment = ${alignment}; native.engine.apply();
      for (let attempt = 0; attempt < 50 && (native.track.readyState !== 2 || !native.track.track.activeCues?.length); attempt += 1) {
        await new Promise(resolve => setTimeout(resolve, 20));
      }
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    })()`, awaitPromise: true });
    assert.ok(!aligned.exceptionDetails, aligned.exceptionDetails?.exception?.description || "Runtime.evaluate failed");
    await nativeBounds(`native portrait picture, alignment ${alignment}`, 2);
  }
  result.result.value.push("native portrait picture painted bounds, all nine alignments");
  await cdp("Runtime.evaluate", { expression: "captionNativeFixture.player.srcObject.getTracks().forEach(track => track.stop()); captionNativeFixture.destroy(); delete globalThis.captionNativeFixture; delete globalThis.captionNativeCanvas" });
  for (const name of result.result.value) console.log(`CAPTIONS_LAYOUT_OK ${name}`);
  console.log(`CAPTIONS_LAYOUT_HARNESS_OK ${result.result.value.length}`);
} finally {
  socket?.close();
  if (browser && browser.exitCode === null) {
    const exited = once(browser, "exit"); browser.kill("SIGTERM");
    const stopped = await Promise.race([exited.then(() => true), delay(5000).then(() => false)]);
    if (!stopped) { browser.kill("SIGKILL"); await exited; }
  }
  await new Promise((resolve) => server.close(resolve));
  if (profileCreated) {
    // Chrome 輔助行程退出前可能仍寫入 profile，rmSync 會偶發 ENOTEMPTY；重試清除。
    for (let attempt = 0; attempt < 8; attempt++) {
      try { rmSync(profile, { recursive: true, force: true }); break; }
      catch (error) { if (attempt === 7) throw error; await delay(250); }
    }
  }
}
