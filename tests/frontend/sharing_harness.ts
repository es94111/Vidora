/** Dependency-free runtime checks against the actual sharing scripts and markup. */
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createContext, runInContext } from "node:vm";

/** One synthetic event as dispatch() assembles it. */
interface SharingEventStub {
  [key: string]: unknown;
  type?: string;
  target?: Element;
  key?: string;
  matches?: boolean;
  persisted?: boolean;
  defaultPrevented?: boolean;
  isComposing?: boolean;
  ctrlKey?: boolean;
  preventDefault?(): void;
}

/** One stub listener as the tested scripts register them. */
type SharingListenerStub = (event: SharingEventStub) => unknown;

/** A promise resolver the tests capture and call without a value. */
type SharingResolveStub = (value?: never) => void;

/** One held-up request the tests release at a chosen moment. */
interface SharingDeferredStub {
  promise: Promise<unknown>;
  resolve: SharingResolveStub;
}

/** The class-list shim every stub element carries. */
interface SharingClassListStub {
  contains(name: string): boolean;
  add(...names: string[]): void;
  remove(...names: string[]): void;
  toggle(name: string, force?: boolean): boolean;
}

/** The location shim installed on the stub window. */
interface SharingLocationStub {
  origin: string;
  pathname: string;
  search: string;
  href?: string;
  assign(url: string): void;
}

/** The share-manager handle the page script installs on window. */
interface SharingManagerApiStub {
  init(options: SharingManagerOptionsStub): void;
}

/** The options the share-manager test injects. */
interface SharingManagerOptionsStub {
  dialog: Element;
  getVideo(): SharingVideoTargetStub;
  getFolder(): SharingFolderTargetStub | null;
  request(path: string, options: SharingRequestOptionsStub): Promise<SharingJsonPayloadStub>;
  openDialog(dialog: Element, opener: Element): void;
  closeDialog(dialog: Element): void;
}

/** The video handle the share manager reads on demand. */
interface SharingVideoTargetStub {
  id: string;
  title: string;
  translated_title: string;
}

/** The folder handle the share manager reads on demand. */
interface SharingFolderTargetStub {
  id: string;
  name: string;
}

/** The timezone helper the sharing scripts install on window. */
interface SharingTimeApiStub {
  fromLocal(value: string): string;
}

/** One decoded JSON value at a stub or vm boundary. */
interface SharingJsonPayloadStub {
  [key: string]: unknown;
}

/** One request as the harness issues it. */
interface SharingRequestOptionsStub {
  method?: string;
  body?: string;
  headers?: Record<string, string>;
  credentials?: string;
  cache?: string;
  signal?: SharingAbortSignalStub;
}

/** The abort signal passed along with a request. */
interface SharingAbortSignalStub {
  addEventListener(type: string, handler: () => void, options?: { once?: boolean }): void;
}

/** One fetch response as the tested scripts consume it. */
interface SharingResponseStub {
  ok: boolean;
  status: number;
  json(): Promise<SharingJsonPayloadStub>;
}

/** One fetch implementation the tests hand to the runtime. */
type SharingFetchStub = (url: string, options: SharingRequestOptionsStub) => Promise<SharingResponseStub>;

/** One request handler as the share manager receives it. */
type SharingRequestHandlerStub = (path: string, options: SharingRequestOptionsStub) => Promise<SharingJsonPayloadStub>;

/** One request recorded by the stub fetch. */
interface SharingGuestRequestStub extends SharingRequestOptionsStub {
  url: string;
  payload?: SharingJsonPayloadStub | null;
}

/** One request recorded by the share manager. */
interface SharingManagerRequestStub extends SharingRequestOptionsStub {
  path: string;
  payload: SharingJsonPayloadStub | null;
}

/** One stub share server as the guest tests hand it in. */
interface SharingServerStub {
  fetch(url: string, options: SharingRequestOptionsStub): Promise<SharingResponseStub>;
}

/** One storage write recorded by the stub localStorage. */
interface SharingStorageWriteStub {
  key: string;
  value?: string;
  removed?: boolean;
}

/** One pending timer as the fake clock keeps it. */
interface SharingTimerEntryStub {
  callback: SharingTimerCallbackStub;
  delay: number;
  at: number;
  interval: boolean;
}

/** One timer callback as the tested scripts register them. */
type SharingTimerCallbackStub = () => unknown;

/** One resize observer as the runtime records it. */
interface SharingResizeObserverStub {
  callback: SharingResizeObserverCallbackStub;
  target: Element;
  disconnected: boolean;
}

/** One resize-observer callback as the tested scripts register them. */
type SharingResizeObserverCallbackStub = (entries: unknown[]) => void;

/** One canvas command value: a string label, a number or an element. */
type SharingCanvasValueStub = string | number | Element | undefined;

/** The 2-D canvas shim getContext returns. */
interface SharingCanvasContextStub {
  fillStyle?: string;
  font?: string;
  drawImage(...args: SharingCanvasValueStub[]): void;
  measureText(text: string): { width: number };
  fillText(text: string, ...args: SharingCanvasValueStub[]): void;
  fillRect(...args: number[]): void;
  strokeText(...args: SharingCanvasValueStub[]): void;
  save(): void;
  restore(): void;
}

/** One toBlob callback as the canvas shim stores it. */
type SharingBlobCallbackStub = (blob: { type: string }) => void;

/** One generated caption CSS rule as the sheet stores it. */
interface SharingCssRuleStub {
  style: Record<string, string>;
}

/** The live text-track list the shared player observes. */
interface SharingTextTrackListStub extends Array<SharingTrackStub> {
  addEventListener(type: string, handler: SharingListenerStub): void;
}

/** One native text track as the stub track element carries it. */
interface SharingTrackStub {
  mode: string;
  cues: SharingJsonPayloadStub[];
}

/** The document stub built from the actual markup. */
interface SharingDocumentStub {
  [key: string]: unknown;
  ids: Map<string, Element>;
  hidden: boolean;
  fullscreenElement: Element | null;
  activeElement: Element | null;
  downloads: SharingDownloadStub[];
  root: Element;
  body: Element;
  defaultView: Element;
  createElement(tag: string): Element;
  createElementNS(namespace: string, tag: string): Element;
  createTextNode(text: string): Element;
  getElementById(id: string): Element | null;
  querySelector(selector: string): Element | null;
  querySelectorAll(selector: string): Element[];
  addEventListener(type: string, handler: SharingListenerStub): void;
  removeEventListener(type: string, handler: SharingListenerStub): void;
  dispatch(type: string, properties?: SharingEventStub): Promise<SharingEventStub>;
  exitFullscreen(): Promise<void>;
  execCommand(command?: string): boolean;
}

/** One recorded download. */
interface SharingDownloadStub {
  href: string;
  download: string;
}

/** The navigator shim on the stub window. */
interface SharingNavigatorStub {
  clipboard?: SharingClipboardStub;
}

/** The clipboard shim the copy tests swap in. */
interface SharingClipboardStub {
  writeText(text: string): Promise<void>;
}

/** The runtime settings shared by the page tests. */
interface SharingRuntimeSettingsStub {
  storage?: Map<string, string>;
  blockedStorage?: boolean;
  width?: number;
  search?: string;
}

/** One page produced by the runtime harness. */
type SharingPageStub = ReturnType<typeof runtime>;

/** One share-link row as the manager fixtures assemble it. */
interface SharingShareRowStub {
  [key: string]: unknown;
  id: string;
  path: string;
  label: string;
  created_at: string;
  expires_at: string | null;
  revoked_at: string | null;
  max_views: number | null;
  view_count: number;
  last_view_at: string | null;
  password_protected: boolean;
  allowed_emails: string[];
  watermark_enabled: boolean;
  watermark_text: string;
  subtitles_enabled: boolean;
  allow_ai: boolean;
  ai_anonymous_limit: number | null;
  ai_anonymous_used: number;
  ai_anonymous_remaining: number | null;
  ai_revision: number;
  settings_revision: number;
  status: string;
  daily_views: { day: string; views: number }[];
  recent_views: { started_at: string; email: string }[];
}

/** One caption style schema field. */
interface SharingCaptionFieldStub {
  [key: string]: unknown;
  key: string;
  type: string;
  default: unknown;
  max?: number;
  choices?: [string, string][];
}

/** The caption style schema read from stdin. */
interface SharingCaptionSchemaStub {
  fields: SharingCaptionFieldStub[];
  groups?: string[];
}

/** One captioned cue in a caption payload. */
interface SharingCaptionSegmentStub {
  id: number;
  ordinal: number;
  start_ms: number;
  end_ms: number;
  source_text: string;
  translated_text: string;
}

/** One independent translation cue in a caption payload. */
interface SharingTranslationCueStub {
  id: number;
  ordinal: number;
  start_ms: number;
  end_ms: number;
  text: string;
}

/** The approved layout block of a caption payload. */
interface SharingCaptionLayoutStub {
  [key: string]: unknown;
  language_mode: string;
  layouts: SharingJsonPayloadStub[];
}

/** The caption settings block of a caption payload. */
interface SharingCaptionSettingsStub {
  [key: string]: unknown;
}

/** One whole caption payload as the tests assemble it. */
interface SharingCaptionDataStub {
  [key: string]: unknown;
  enabled: boolean;
  id: string;
  revision: number;
  duration_ms: number;
  preference_scope: { share_id: string; video_id: string };
  schema: SharingCaptionSchemaStub;
  settings: SharingCaptionSettingsStub;
  segments: SharingCaptionSegmentStub[];
  translation_cues: SharingTranslationCueStub[];
  layout: SharingCaptionLayoutStub | null;
}

/** One guest-server scenario as the tests enable it. */
interface SharingServerOptionsStub {
  password?: boolean;
  email?: boolean;
  googleAuthorized?: boolean;
  subtitles?: boolean;
  expiry?: number | null;
  initialStatus?: number;
  caption?: SharingCaptionDataStub;
  duration?: number;
  title?: string;
  translatedTitle?: string;
  aiPolicy?: SharingAiPolicyStub | null;
  chapters?: SharingChaptersStub;
  memory?: boolean;
  guestMemory?: boolean;
}

/** One Ask AI policy block as the stub server serves it. */
interface SharingAiPolicyStub {
  [key: string]: unknown;
  enabled: boolean;
  revision?: number;
  vision_available?: boolean;
  anonymous?: SharingAiAnonymousStub;
  web_search?: { available: boolean; label?: string };
  memory?: SharingMemoryStateStub;
  messages?: SharingSavedMessageStub[];
}

/** The anonymous-quota block of an Ask AI policy. */
interface SharingAiAnonymousStub {
  configured: boolean;
  limit?: number | null;
  remaining?: number | null;
}

/** The memory block of an Ask AI policy. */
interface SharingMemoryStateStub {
  enabled: boolean;
  authenticated: boolean;
  scope: string;
}

/** One saved Ask AI message as the stub server stores it. */
interface SharingSavedMessageStub {
  [key: string]: unknown;
  id: string;
  role: string;
  content: string;
  sources: SharingSourceStub[];
  web_sources: SharingWebSourceStub[];
  context: SharingJsonPayloadStub;
  metadata: SharingJsonPayloadStub;
  created_at: string;
}

/** One transcript source cited by an answer. */
interface SharingSourceStub {
  id: number;
  start_ms: number;
  end_ms: number;
  source_text: string;
  translated_text: string;
}

/** One external reference cited by an answer. */
interface SharingWebSourceStub {
  source_id: string;
  title: string;
  url: string;
}

/** The follow-up suggestion lists a saved answer may carry. */
interface SharingSuggestionsStub {
  similar: string[];
  related: string[];
}

/** The shared chapters block served to a guest. */
interface SharingChaptersStub {
  enabled: boolean;
  video_id?: string;
  revision?: number;
  chapters?: SharingChapterStub[];
}

/** One shared chapter as the tests build it. */
interface SharingChapterStub {
  id: string;
  title: string;
  points: string[];
  start_ms: number;
  end_ms: number;
}

process.env.TZ = process.env.VIDORA_SHARING_TEST_TZ || "Asia/Taipei";
const asset = (name: string) => readFileSync(new URL(`../../static/${name}`, import.meta.url), "utf8");
const { schema: captionSchema } = JSON.parse(readFileSync(0, "utf8")) as { schema: SharingCaptionSchemaStub };
const malicious = '<img src=x onerror="globalThis.injected=true">';
const safeStyle = () => Object.defineProperty({}, "cssText", { set() { assert.fail("No interpolated CSS text"); } });
const listenerCount = (element: Element) => [...element.listeners.values()].reduce((sum, handlers) => sum + handlers.length, 0);
const origin = "https://vidora.example.test";
const initialTime = Date.parse("2026-10-23T12:00:00Z");
const flush = async () => { for (let i = 0; i < 5; i += 1) await new Promise((resolve) => setImmediate(resolve)); };
const deferred = (): SharingDeferredStub => { let resolve: SharingResolveStub | undefined; const promise = new Promise((done) => { resolve = done; }); return { promise, resolve: resolve! }; };

function matches(element: Element, selector: string): boolean {
  const combined = /^([\w-]+)(\[data-[\w-]+\])$/.exec(selector);
  if (combined) return matches(element, combined[1]) && matches(element, combined[2]);
  if (selector.startsWith("#")) return element.id === selector.slice(1);
  if (selector.startsWith(".")) return element.className.split(/\s+/).includes(selector.slice(1));
  if (selector.startsWith("[data-")) {
    const name = selector.slice(6, -1).replace(/-([a-z])/g, (_: string, letter: string) => letter.toUpperCase());
    return name in element.dataset;
  }
  return element.tagName === selector.toUpperCase();
}
interface Element {
  [key: string]: unknown;
  location: SharingLocationStub;
  VidoraSharing: SharingManagerApiStub;
  VidoraTime: SharingTimeApiStub;
}
class Element {
  declare tagName: string;
  declare document: SharingDocumentStub;
  declare ownerDocument: SharingDocumentStub;
  declare style: Record<string, string>;
  declare width: number;
  declare height: number;
  declare classList: SharingClassListStub;
  declare id: string;
  declare className: string;
  declare value: string;
  declare src: string;
  declare currentSrc: string;
  declare href: string;
  declare download: string;
  declare ownText: string;
  declare children: Element[];
  declare parentElement: Element | null;
  declare attributes: Map<string, string>;
  declare dataset: Record<string, string>;
  declare listeners: Map<string, SharingListenerStub[]>;
  declare disabled: boolean;
  declare hidden: boolean;
  declare checked: boolean;
  declare required: boolean;
  declare open: boolean;
  declare defaultChecked: boolean;
  declare defaultValue: string;
  declare paused: boolean;
  declare loadCount: number;
  declare focusCount: number;
  declare selectionCount: number;
  declare playbackRate: number;
  declare volume: number;
  declare currentTime: number;
  declare readyState: number;
  declare videoWidth: number;
  declare videoHeight: number;
  declare seeking: boolean;
  declare duration: number;
  declare muted: boolean;
  declare loop: boolean;
  declare canvasCommands: SharingCanvasValueStub[][];
  declare track: SharingTrackStub;
  declare frameTimeMs: number;
  declare innerWidth: number;
  declare maxWidth: number;
  declare title: string;
  declare blobCallback: SharingBlobCallbackStub;
  constructor(tagName: string, document: SharingDocumentStub) {
    this.tagName = tagName.toUpperCase();
    this.document = this.ownerDocument = document;
    this.style = safeStyle();
    this.width = 640; this.height = 360;
    this.classList = {
      contains: (name: string) => this.className.split(/\s+/).includes(name),
      add: (...names: string[]) => { this.className = [...new Set([...this.className.split(/\s+/).filter(Boolean), ...names])].join(" "); },
      remove: (...names: string[]) => { this.className = this.className.split(/\s+/).filter((name: string) => !names.includes(name)).join(" "); },
      toggle: (name: string, force?: boolean) => { const enabled = force ?? !this.classList.contains(name); this.classList[enabled ? "add" : "remove"](name); return enabled; },
    };
    this.id = this.className = this.value = this.src = this.currentSrc = this.ownText = "";
    this.children = [];
    this.parentElement = null;
    this.attributes = new Map();
    this.dataset = {};
    this.listeners = new Map();
    this.disabled = this.hidden = this.checked = this.required = this.open = false;
    this.defaultChecked = false;
    this.defaultValue = "";
    this.paused = true;
    this.loadCount = this.focusCount = this.selectionCount = 0;
    this.playbackRate = this.volume = 1;
    this.currentTime = this.readyState = this.videoWidth = this.videoHeight = 0;
    this.seeking = false;
    this.duration = Number.NaN;
    this.muted = this.loop = false;
    this.canvasCommands = [];
    if (this.tagName === "TRACK") this.track = { mode: "disabled", cues: [] };
  }
  get textContent() { return this.ownText + this.children.map((child: Element) => child.textContent).join(""); }
  set textContent(value: string) { this.replaceChildren(); this.ownText = String(value ?? ""); }
  set innerHTML(_: string) { throw new Error("Unsafe HTML rendering"); }
  set outerHTML(_: string) { throw new Error("Unsafe HTML rendering"); }
  get textTracks() {
    const tracks = this.querySelectorAll("track").map((track) => track.track) as SharingTextTrackListStub;
    tracks.addEventListener = (type: string, handler: SharingListenerStub) => this.addEventListener(`tracks:${type}`, handler);
    return tracks;
  }
  setAttribute(name: string, value: string) {
    assert.notEqual(name, "style", "CSP integration must not create inline style attributes");
    this.attributes.set(name, String(value));
    if (["hidden", "checked", "disabled", "required", "open"].includes(name)) this[name] = true;
    else if (name.startsWith("data-")) this.dataset[name.slice(5).replace(/-([a-z])/g, (_: string, letter: string) => letter.toUpperCase())] = String(value);
    else this[name] = String(value);
    if (name === "id") this.document.ids.set(String(value), this);
    if (name === "checked") this.defaultChecked = true;
    if (name === "value") this.defaultValue = String(value);
  }
  getAttribute(name: string) { return this.attributes.get(name) ?? null; }
  removeAttribute(name: string) { this.attributes.delete(name); if (name === "src") this.src = ""; }
  append(...nodes: (Element | string)[]) {
    nodes.forEach((entry) => {
      const element = typeof entry === "string" ? this.document.createTextNode(entry) : entry;
      element.remove();
      element.parentElement = this;
      this.children.push(element);
    });
  }
  replaceChildren(...nodes: (Element | string)[]) {
    this.children.forEach((child: Element) => { child.parentElement = null; });
    this.children = [];
    this.ownText = "";
    this.append(...nodes);
  }
  remove() {
    if (this.parentElement) this.parentElement.children = this.parentElement.children.filter((child: Element) => child !== this);
    this.parentElement = null;
  }
  querySelectorAll(selector: string): Element[] {
    const selectors = selector.split(",").map((part: string) => part.trim());
    const found: Element[] = [];
    const visit = (parent: Element): void => parent.children.forEach((child: Element) => {
      if (selectors.some((part: string) => matches(child, part))) found.push(child);
      visit(child);
    });
    visit(this);
    return found;
  }
  querySelector(selector: string): Element | null { return this.querySelectorAll(selector)[0] || null; }
  closest(selector: string): Element | null {
    if (selector.split(",").some((part: string) => matches(this, part.trim()))) return this;
    return this.parentElement?.closest(selector) || null;
  }
  contains(element: Element): boolean {
    return element === this || this.children.some((child: Element) => child.contains(element));
  }
  scrollIntoView(options?: object) { this.lastScroll = options; }
  click() {
    if (this.tagName === "A") this.document.downloads.push({ href: this.href, download: this.download });
    return this.dispatch("click");
  }
  getContext(): SharingCanvasContextStub {
    const commands = this.canvasCommands;
    return {
      drawImage: (...args: SharingCanvasValueStub[]) => { if (this.tainted) throw new Error("Tainted canvas"); commands.push(["drawImage", ...args.slice(1)]); },
      measureText: (text: string) => ({ width: String(text).length * 10 }),
      fillText(this: SharingCanvasContextStub, text: string, ...args: SharingCanvasValueStub[]) { commands.push(["fillText", text, ...args, this.fillStyle, this.font]); },
      fillRect: (...args: number[]) => commands.push(["fillRect", ...args]),
      strokeText: (...args: SharingCanvasValueStub[]) => commands.push(["strokeText", ...args]),
      save() {}, restore() {},
    };
  }
  toBlob(callback: SharingBlobCallbackStub) { if (this.deferBlob) this.blobCallback = callback; else callback({ type: "image/png" }); }
  addEventListener(type: string, handler: SharingListenerStub, options: { once?: boolean } = {}) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    const once = (event: SharingEventStub) => { this.removeEventListener(type, once); return handler(event); };
    this.listeners.get(type)!.push(options.once ? once : handler);
  }
  removeEventListener(type: string, handler: SharingListenerStub) { this.listeners.set(type, (this.listeners.get(type) || []).filter((entry: SharingListenerStub) => entry !== handler)); }
  async dispatch(type: string, properties: SharingEventStub = {}): Promise<SharingEventStub> {
    const event = { type, target: this, preventDefault(this: SharingEventStub) { this.defaultPrevented = true; }, ...properties };
    await Promise.all([...(this.listeners.get(type) || [])].map((handler) => handler(event)));
    if (["input", "change", "click"].includes(type) && this.parentElement) await this.parentElement.dispatch(type, event);
    return event;
  }
  getBoundingClientRect() { return { width: this.width, height: this.height }; }
  focus() {
    let cursor: Element | null = this;
    while (cursor) { if (cursor.disabled) return; cursor = cursor.parentElement; }
    this.focusCount += 1;
    this.document.activeElement = this;
  }
  select() { this.selectionCount += 1; }
  setSelectionRange(start: number, end: number) { this.selection = [start, end]; }
  showModal() { this.open = true; }
  close() { this.open = false; this.dispatch("close"); }
  reset() { this.querySelectorAll("input, textarea").forEach((input) => { input.value = input.defaultValue; input.checked = input.defaultChecked; }); }
  pause() { this.paused = true; }
  async play() { this.paused = false; await this.dispatch("play"); }
  load() { this.loadCount += 1; }
  async requestFullscreen() { this.document.fullscreenElement = this; await this.document.dispatch("fullscreenchange"); }
}
function makeDocument(markup: string): SharingDocumentStub {
  const document = {
    ids: new Map<string, Element>(), hidden: false, fullscreenElement: null as Element | null, activeElement: null as Element | null, downloads: [] as SharingDownloadStub[],
    createElement(this: SharingDocumentStub, tag: string) { return new Element(tag, this); },
    createElementNS(this: SharingDocumentStub, _namespace: string, tag: string) { return new Element(tag, this); },
    createTextNode(this: SharingDocumentStub, text: string) { const node = new Element("#text", this); node.ownText = text; return node; },
    getElementById(this: SharingDocumentStub, id: string) { return this.ids.get(id) || this.root.querySelector(`#${id}`); },
    querySelector(this: SharingDocumentStub, selector: string) { return this.root.querySelector(selector); },
    querySelectorAll(this: SharingDocumentStub, selector: string) { return this.root.querySelectorAll(selector); },
    addEventListener(this: SharingDocumentStub, type: string, handler: SharingListenerStub) { this.root.addEventListener(type, handler); },
    removeEventListener(this: SharingDocumentStub, type: string, handler: SharingListenerStub) { this.root.removeEventListener(type, handler); },
    dispatch(this: SharingDocumentStub, type: string, properties?: SharingEventStub) { return this.root.dispatch(type, properties); },
    async exitFullscreen(this: SharingDocumentStub) { this.fullscreenElement = null; await this.dispatch("fullscreenchange"); },
    execCommand() { return false; },
  } as SharingDocumentStub;
  document.root = document.createElement("document");
  const stack = [document.root];
  const voids = new Set(["meta", "link", "input", "track", "br", "hr", "img", "source"]);
  for (const token of markup.matchAll(/<!--[\s\S]*?-->|<![^>]*>|<\/?[\w-]+(?:\s[^<>]*?)?\/?\s*>|[^<]+/g)) {
    const text = token[0];
    if (text.startsWith("<!")) continue;
    if (text.startsWith("</")) { stack.pop(); continue; }
    if (!text.startsWith("<")) { stack.at(-1)!.append(document.createTextNode(text)); continue; }
    const tag = /^<([\w-]+)/.exec(text)![1];
    const element = document.createElement(tag);
    const attrs = text.slice(tag.length + 1, -1);
    for (const match of attrs.matchAll(/([\w-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+)))?/g)) element.setAttribute(match[1], match[2] ?? match[3] ?? match[4] ?? "");
    stack.at(-1)!.append(element);
    if (!voids.has(tag) && !text.endsWith("/>")) stack.push(element);
  }
  document.body = document.root.querySelector("body") || document.root;
  document.root.querySelectorAll("select").forEach((select: Element) => {
    select.value = (select.querySelectorAll("option").find((option: Element) => option.getAttribute("selected") !== null) || select.querySelector("option"))?.value || "";
  });
  return document;
}
function runtime(markup: string, script: string, fetcher?: SharingFetchStub, { storage = new Map<string, string>(), blockedStorage = false, width = 1280, search = "" }: SharingRuntimeSettingsStub = {}) {
  const document = makeDocument(markup);
  let now = initialTime;
  let nextTimer = 1;
  const timers = new Map<number, SharingTimerEntryStub>();
  const timer = (callback: SharingTimerCallbackStub, delay: number, interval: boolean) => { const id = nextTimer++; timers.set(id, { callback, delay, at: now + delay, interval }); return id; };
  const window = new Element("window", document);
  window.location = { origin, pathname: "/s/external_token/", search, assign(url: string) { this.href = String(url); } };
  const historyReplacements: string[] = [];
  window.history = {
    replaceState(_state: unknown, _title: string, url: string) {
      const target = new URL(url, origin);
      window.location.pathname = target.pathname;
      window.location.search = target.search;
      window.location.href = target.href;
      historyReplacements.push(target.pathname + target.search);
    },
  };
  window.innerWidth = width;
  const mediaQueries = new Map<string, Element>();
  window.matchMedia = (query: string) => {
    const maxWidth = Number(/^\(max-width:\s*(\d+)px\)$/.exec(query)?.[1]);
    assert.ok(Number.isFinite(maxWidth), `Unsupported media query: ${query}`);
    if (!mediaQueries.has(query)) {
      const media = new Element("media-query", document);
      media.maxWidth = maxWidth;
      media.matches = window.innerWidth <= maxWidth;
      media.media = query;
      mediaQueries.set(query, media);
    }
    return mediaQueries.get(query)!;
  };
  document.defaultView = window;
  const storageReads: string[] = [], storageWrites: SharingStorageWriteStub[] = [];
  window.localStorage = {
    getItem(key: string) { storageReads.push(key); if (blockedStorage) throw new Error("Storage blocked"); return storage.get(key) ?? null; },
    setItem(key: string, value: string) { storageWrites.push({ key, value }); if (blockedStorage) throw new Error("Storage blocked"); storage.set(key, value); },
    removeItem(key: string) { storageWrites.push({ key, removed: true }); if (blockedStorage) throw new Error("Storage blocked"); storage.delete(key); },
  };
  const styleSheet = {
    cssRules: [] as SharingCssRuleStub[],
    insertRule(text: string, index: number) { assert.match(text, /^video\[data-vidora-caption-engine="vc\d+"\]::cue/); this.cssRules.splice(index, 0, { style: safeStyle() }); return index; },
    deleteRule(index: number) { this.cssRules.splice(index, 1); },
  };
  const link = document.querySelector("link[data-vidora-captions]");
  if (link) link.sheet = styleSheet;
  const observers: SharingResizeObserverStub[] = [];
  const navigator: SharingNavigatorStub = {};
  class Clock extends Date {
    constructor(...args: (string | number | Date)[]) { super(...(args.length ? args : [now]) as [string | number | Date]); }
    static now() { return now; }
  }
  const blobs = new Map<string, Blob>();
  let nextBlob = 0;
  class LocalURL extends URL {
    static createObjectURL(blob: Blob) { const url = `blob:test-${++nextBlob}`; blobs.set(url, blob); return url; }
    static revokeObjectURL(url: string) { blobs.delete(url); }
  }
  function Option(text: string, value: string) { const option = document.createElement("option"); option.textContent = text; option.value = value; return option; }
  const context = createContext({
    window, document, navigator, URL: LocalURL, URLSearchParams, Option, Intl, AbortController, Date: Clock, console, Blob, queueMicrotask,
    performance: { now: () => now },
    ResizeObserver: class {
      declare callback: SharingResizeObserverCallbackStub;
      declare target: Element;
      declare disconnected: boolean;
      constructor(callback: SharingResizeObserverCallbackStub) { this.callback = callback; observers.push(this); }
      observe(target: Element) { this.target = target; }
      disconnect() { this.disconnected = true; }
    },
    fetch: async (url: string, options: SharingRequestOptionsStub) => {
      const operation = Promise.resolve().then(() => fetcher!(url, options));
      return new Promise((resolve, reject) => {
        options.signal?.addEventListener("abort", () => reject(new Error("Aborted")), { once: true });
        operation.then(resolve, reject);
      });
    },
    setTimeout: (callback: SharingTimerCallbackStub, delay: number) => timer(callback, delay, false), clearTimeout: (id: number) => timers.delete(id),
    setInterval: (callback: SharingTimerCallbackStub, delay: number) => timer(callback, delay, true), clearInterval: (id: number) => timers.delete(id),
  });
  const page = {
    document, window, navigator, timers, blobs, context, styleSheet, observers, storage, storageReads, storageWrites, historyReplacements, now: () => now,
    el(id: string) { const found = document.getElementById(id); assert.ok(found, `Missing actual markup #${id}`); return found; },
    async fire(id: string, type = "click", event?: SharingEventStub) { await this.el(id).dispatch(type, event); await flush(); },
    async resize(width: number) {
      window.innerWidth = width;
      for (const media of mediaQueries.values()) {
        const next = width <= media.maxWidth;
        if (next !== media.matches) { media.matches = next; await media.dispatch("change", { matches: next }); }
      }
      await window.dispatch("resize"); await flush();
    },
    async activateButton(id: string, key: string) {
      const button = this.el(id);
      assert.equal(button.tagName, "BUTTON");
      assert.equal(button.type, "button");
      button.focus();
      const down = await button.dispatch("keydown", { key });
      const event = await document.dispatch("keydown", { key, target: button, defaultPrevented: Boolean(down.defaultPrevented) });
      assert.ok(!event.defaultPrevented, "Player shortcuts must not intercept the list button's native keyboard activation");
      if (["Enter", " "].includes(key)) await button.click();
      await flush();
    },
    start() {
      runInContext(asset("timezone.js"), context, { filename: "timezone.js" });
      if (script === "share.js") {
    runInContext(asset("captions.js"), context, { filename: "captions.js" });
    runInContext(asset("chapters.js"), context, { filename: "chapters.js" });
    runInContext(asset("player-controls.js"), context, { filename: "player-controls.js" });
    runInContext(asset("watch-activity.js"), context, { filename: "watch-activity.js" });
  }
      runInContext(asset(script), context, { filename: script });
    },
    async interval(delay: number) {
      const entry = [...timers.values()].find((value) => value.interval && value.delay === delay);
      assert.ok(entry, `No ${delay}ms interval`);
      await entry.callback(); await flush();
    },
    async advance(milliseconds: number) {
      const end = now + milliseconds;
      while (true) {
        const [id, next] = [...timers].filter(([, value]) => value.at <= end).sort(([, a], [, b]) => a.at - b.at)[0] || [];
        if (!next) break;
        now = next.at;
        if (next.interval) next.at += next.delay; else timers.delete(id!);
        await next.callback(); await flush();
      }
      now = end;
    },
  };
  return page;
}
const response = (data: SharingJsonPayloadStub, status = 200): SharingResponseStub => ({ ok: status >= 200 && status < 300, status, json: async () => data });
function row(id = "share-1", extra: Partial<SharingShareRowStub> = {}): SharingShareRowStub {
  return { id, path: `/s/${id}_token/`, label: `連結 ${id}`, created_at: "2026-10-20T00:00:00Z", expires_at: null, revoked_at: null, max_views: null, view_count: 2, last_view_at: "2026-10-21T12:00:00Z", password_protected: true, allowed_emails: [], watermark_enabled: true, watermark_text: "僅供授權觀看", subtitles_enabled: true, allow_ai: false, ai_anonymous_limit: null, ai_anonymous_used: 0, ai_anonymous_remaining: null, ai_revision: 0, settings_revision: 0, status: "active", daily_views: [{ day: "2026-10-21", views: 2 }], recent_views: [{ started_at: "2026-10-21T12:00:00Z", email: "a***@example.test" }], ...extra } as SharingShareRowStub;
}
function manager(handler: SharingRequestHandlerStub, folder: SharingFolderTargetStub | null = null) {
  const html = '<button id="shareFolderButton" type="button">資料夾分享</button><button id="shareVideoButton" type="button">分享</button>' + asset("index.html").match(/<dialog class="share-manager-dialog"[\s\S]*?<\/dialog>/)![0];
  const page = runtime(html, "share-manager.js");
  const requests: SharingManagerRequestStub[] = [];
  const video: SharingVideoTargetStub = { id: "video-A", title: malicious, translated_title: "" };
  page.start();
  let closeCount = 0;
  page.window.VidoraSharing.init({
    dialog: page.el("shareManagerDialog"), getVideo: () => video, getFolder: () => folder,
    request: async (path: string, options: SharingRequestOptionsStub) => { requests.push({ path, ...options, payload: options.body ? JSON.parse(options.body!) as SharingJsonPayloadStub : null }); return handler(path, options); },
    openDialog(dialog: Element, opener: Element) { dialog.showModal(); assert.equal(opener.id, folder ? "shareFolderButton" : "shareVideoButton"); },
    closeDialog(dialog: Element) { closeCount += 1; dialog.close(); page.el("shareVideoButton").focus(); },
  });
  return Object.assign(page, { requests, video, closeCount: () => closeCount });
}
function clickByText(root: Element, text: string): Promise<SharingEventStub> {
  const button = root.querySelectorAll("button").find((entry: Element) => entry.textContent === text);
  assert.ok(button, `Missing button ${text}`);
  return button.dispatch("click");
}

async function managerLifecycle() {
  const shares = [row("existing", { label: malicious, password: "must-not-render" })];
  let count = 0;
  let postBarrier: SharingDeferredStub | null = null;
  let failDelete = false;
  let failAi = false;
  const page = manager(async (path: string, options: SharingRequestOptionsStub) => {
    if (options.method === "POST") {
      if (postBarrier) await postBarrier.promise;
      const payload = JSON.parse(options.body!) as SharingJsonPayloadStub;
      const created = row(`new-${++count}`, { ...payload, password: undefined, password_protected: Boolean(payload!.password), path: `/s/new_token_${count}/` });
      shares.unshift(created);
      return { share: created };
    }
    if (options.method === "PUT") {
      if (failAi) throw Object.assign(new Error("設定已變更"), { status: 409 });
      const payload = JSON.parse(options.body!) as SharingJsonPayloadStub;
      const target = shares.find((entry) => entry.id === path.split("/").at(-1))!;
      Object.assign(target, { allow_ai: payload!.allow_ai, ai_anonymous_limit: payload!.ai_anonymous_limit,
        ai_anonymous_remaining: payload!.ai_anonymous_limit, ai_revision: Number(target.ai_revision || 0) + 1 });
      return { share: target };
    }
    if (options.method === "DELETE") {
      if (failDelete) throw new Error("取消測試錯誤");
      Object.assign(shares.find((entry) => entry.id === path.split("/").at(-1))!, { status: "revoked", revoked_at: "2026-10-23T12:00:00Z" });
      return { revoked: true };
    }
    return { shares: [...shares], email_available: true, sharing_enabled: true };
  });
  await page.fire("shareVideoButton");
  assert.equal(page.el("shareManagerVideo").textContent, malicious);
  assert.ok(page.el("shareLinkList").textContent.includes("2026-10-21：2 次"));
  assert.ok(page.el("shareLinkList").textContent.includes("a***@example.test"));
  assert.ok(!page.el("shareLinkList").textContent.includes("must-not-render"));
  assert.equal(page.el("shareCreateFields").disabled, false);
  assert.match(page.el("shareTimezone").textContent, /台灣時間/);

  page.el("sharePassword").value = "short";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /8–128/);
  assert.equal(page.requests.filter((entry) => entry.method === "POST").length, 0);
  page.el("sharePassword").value = "  StrongPassword!  ";
  page.el("shareLabel").value = " 審閱一 ";
  page.el("shareExpires").value = "2099-01-20T15:45";
  page.el("shareMaxViews").value = "4";
  page.el("shareEmails").value = "Alice@example.test； BOB@example.test\nalice@example.test";
  for (const removedControl of ["shareWatermarkEnabled", "shareWatermarkText", "shareSubtitlesEnabled", "shareChaptersEnabled"]) {
    assert.equal(page.document.getElementById(removedControl), null, `${removedControl} is not part of the share form`);
  }
  postBarrier = deferred();
  const first = page.fire("shareCreateForm", "submit");
  assert.equal(page.el("shareCreateFields").disabled, true);
  await page.fire("shareCreateForm", "submit");
  assert.equal(page.requests.filter((entry) => entry.method === "POST").length, 1);
  postBarrier.resolve();
  await first;
  postBarrier = null;
  const sent = page.requests.find((entry) => entry.method === "POST")!;
  assert.deepEqual(sent.payload, {
    label: "審閱一", password: "  StrongPassword!  ", expires_at: "2099-01-20T07:45:00.000Z", max_views: 4,
    allowed_emails: ["alice@example.test", "bob@example.test"], watermark_enabled: false, watermark_text: "", subtitles_enabled: true, allow_chapters: true,
  });
  assert.equal(sent.headers!["Content-Type"], "application/json");
  assert.equal(sent.credentials, "same-origin");
  assert.equal(sent.cache, "no-store");
  assert.equal(page.el("sharePassword").value, "");
  assert.match(page.el("shareManagerStatus").textContent, /隨時重新開啟/);
  assert.equal(page.el("shareLinkList").querySelector("input")!.value, `${origin}/s/new_token_1/`);
  assert.equal(page.el("shareLinkList").querySelectorAll("input").filter((input: Element) => input.readOnly).length, 2);

  let aiCard = page.el("shareLinkList").children.find((entry: Element) => entry.textContent.includes("審閱一"))!;
  const aiToggle = aiCard.querySelector(".share-ai-settings")!.querySelectorAll("input").find((input: Element) => input.type === "checkbox")!;
  assert.ok(aiToggle, "Ask AI toggle is rendered per share");
  const aiLimit = aiCard.querySelector(".share-ai-settings")!.querySelectorAll("input").find((input: Element) => input.type === "number")!;
  assert.equal(aiLimit.value, "", "Anonymous limit must never be prefilled");
  assert.match(aiCard.textContent, /留空＝不開放匿名提問/);
  aiToggle.checked = true;
  aiLimit.value = "5";
  await clickByText(aiCard, "儲存 Ask AI 設定");
  const put = page.requests.find((entry) => entry.method === "PUT")!;
  assert.deepEqual(put.payload, { allow_ai: true, ai_anonymous_limit: 5, expected_revision: 0 });
  assert.ok(page.el("shareLinkList").textContent.includes("匿名剩餘 5 次"));
  aiCard = page.el("shareLinkList").children.find((entry: Element) => entry.textContent.includes("審閱一"))!;
  failAi = true;
  await clickByText(aiCard, "儲存 Ask AI 設定");
  assert.match(page.el("shareManagerError").textContent, /其他視窗更新/);
  failAi = false;

  page.navigator.clipboard = { async writeText() { throw new Error("Permission denied"); } };
  await clickByText(page.el("shareLinkList"), "複製網址");
  const linkInput = page.el("shareLinkList").querySelector("input")!;
  assert.equal(linkInput.selectionCount, 1);
  assert.deepEqual(linkInput.selection, [0, linkInput.value.length]);
  assert.match(page.el("shareManagerStatus").textContent, /無法自動複製/);
  let copied = "";
  page.navigator.clipboard!.writeText = async (text: string) => { copied = text; };
  await clickByText(page.el("shareLinkList"), "複製網址");
  assert.equal(copied, `${origin}/s/new_token_1/`);
  page.navigator.clipboard = undefined;
  page.document.execCommand = (command: string) => command === "copy";
  await clickByText(page.el("shareLinkList"), "複製網址");
  assert.match(page.el("shareManagerStatus").textContent, /網址已複製/);

  page.el("shareExpires").value = "2099-02-30T15:45";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /無效/);
  assert.equal(page.window.VidoraTime.fromLocal("2099-03-08T02:30"), "2099-03-07T18:30:00.000Z", "Taiwan time has no DST gap");
  page.el("shareExpires").value = "2020-01-01T00:00";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /晚於現在/);
  page.el("shareExpires").value = "";
  page.el("shareMaxViews").value = "1.5";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /正整數/);
  page.el("shareMaxViews").value = "1000001";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /1–1,000,000/);
  assert.equal(page.requests.filter((entry) => entry.method === "POST").length, 1);
  page.el("shareMaxViews").value = "";
  page.el("shareEmails").value = "invalid";
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /有效的電子郵件/);
  page.el("shareEmails").value = Array.from({ length: 21 }, (_, i) => `u${i}@example.test`).join(",");
  await page.fire("shareCreateForm", "submit");
  assert.match(page.el("shareManagerError").textContent, /最多 20/);
  page.el("shareEmails").value = "";
  page.el("shareLabel").value = "第二個連結";
  await page.fire("shareCreateForm", "submit");
  assert.equal(page.el("shareLinkList").querySelectorAll("input").filter((input: Element) => input.readOnly).length, 3);
  const secondPayload = page.requests.filter((entry) => entry.method === "POST").at(-1)!.payload!;
  assert.equal(secondPayload.expires_at, null);
  assert.equal(secondPayload.max_views, null);
  assert.equal(secondPayload.watermark_enabled, false);
  assert.equal(secondPayload.watermark_text, "");
  assert.equal(secondPayload.subtitles_enabled, true);
  assert.equal(secondPayload.allow_chapters, true);
  assert.ok(!("password" in secondPayload));

  let card = page.el("shareLinkList").children.find((entry: Element) => entry.textContent.includes("審閱一"))!;
  await clickByText(card, "取消分享");
  failDelete = true;
  await clickByText(card, "確定取消");
  assert.match(page.el("shareManagerError").textContent, /取消測試錯誤/);
  assert.equal(page.el("shareCreateFields").disabled, false);
  failDelete = false;
  await clickByText(card, "確定取消");
  assert.ok(page.requests.some((entry) => entry.method === "DELETE" && entry.path.endsWith("/new-1")));
  assert.equal(page.el("shareLinkList").querySelectorAll("input").filter((input: Element) => input.readOnly).length, 3);
  assert.ok(page.el("shareLinkList").textContent.includes("已取消"));
  await page.fire("shareManagerClose");
  assert.equal(page.closeCount(), 1);
  assert.equal(page.el("shareLinkList").children.length, 0);
  assert.equal(page.el("shareManagerDialog").open, false);
  assert.ok(page.el("shareVideoButton").focusCount > 0);
  await page.fire("shareVideoButton");
  assert.deepEqual(page.el("shareLinkList").querySelectorAll("input").filter((input: Element) => input.readOnly).map((input: Element) => input.value), [`${origin}/s/new_token_2/`, `${origin}/s/new_token_1/`, `${origin}/s/existing_token/`]);
  assert.match(page.el("shareLinkList").textContent, /複製網址不會恢復授權/);
  await clickByText(page.el("shareLinkList"), "複製網址");
  assert.match(page.el("shareManagerStatus").textContent, /網址已複製/);
  await page.el("shareManagerDialog").dispatch("cancel");
  assert.equal(page.closeCount(), 2);
}
async function managerIsolation() {
  const staleList = deferred();
  let delayFirst = true;
  let enabled = true;
  let fail = false;
  const page = manager(async (path: string) => {
    if (fail) throw new Error("清單測試錯誤");
    if (path.includes("video-A") && delayFirst) { delayFirst = false; await staleList.promise; return { shares: [row("A")], sharing_enabled: true, email_available: true }; }
    return { shares: [row("B")], sharing_enabled: enabled, email_available: false };
  });
  const oldOpen = page.fire("shareVideoButton");
  page.video.id = "video-B";
  await page.fire("shareVideoButton");
  staleList.resolve(); await oldOpen;
  assert.ok(page.el("shareLinkList").textContent.includes("連結 B"));
  assert.ok(!page.el("shareLinkList").textContent.includes("連結 A"));
  assert.equal(page.el("shareEmails").disabled, false, "Google allowlists do not require SMTP");
  assert.equal(page.el("shareEmailUnavailable").hidden, true, "SMTP notice only applies to folder notifications");
  enabled = false;
  await page.fire("shareRefreshButton");
  assert.equal(page.el("shareManagerUnavailable").hidden, false);
  assert.equal(page.el("shareCreateFields").disabled, true);
  assert.match(page.el("shareManagerUnavailable").textContent, /Google 登入/);
  fail = true;
  await page.fire("shareRefreshButton");
  assert.match(page.el("shareManagerError").textContent, /清單測試錯誤/);
  page.video.id = "video-C";
  await page.fire("shareCreateForm", "submit");
  assert.equal(page.el("shareManagerDialog").open, false);

  const stalePost = deferred();
  const postPage = manager(async (path: string, options: SharingRequestOptionsStub) => {
    if (options.method === "POST") { await stalePost.promise; return { share: row("stale", { path: "/s/do_not_show/" }) }; }
    return { shares: [], email_available: true, sharing_enabled: true };
  });
  await postPage.fire("shareVideoButton");
  const creating = postPage.fire("shareCreateForm", "submit");
  postPage.video.id = "video-B";
  await postPage.fire("shareVideoButton");
  stalePost.resolve(); await creating;
  assert.equal(postPage.el("shareLinkList").querySelectorAll("input").length, 0);
  assert.equal(postPage.el("shareLinkList").textContent, "尚未建立分享連結。");
}
async function managerRecipientsWithoutSmtp() {
  for (const folder of [null, { id: "folder-A", name: "Google 分享" }]) {
    let saved: SharingShareRowStub[] = [];
    const page = manager(async (path: string, options: SharingRequestOptionsStub) => {
      if (path.startsWith("/api/videos?")) return { videos: [], total: 0 };
      if (options.method === "POST") {
        const payload = JSON.parse(options.body!) as SharingJsonPayloadStub;
        saved = [row("google-only", { ...payload, password_protected: false })];
        return { share: saved[0] };
      }
      return { sharing_enabled: true, email_available: false, shares: saved };
    }, folder);
    await page.fire(folder ? "shareFolderButton" : "shareVideoButton");
    assert.equal(page.el("shareEmails").disabled, false);
    assert.match(page.el("shareEmailHelp").textContent, /Google 帳號/);
    assert.match(page.el("shareEmailHelp").textContent, /不會寄送驗證碼/);
    page.el("shareEmails").value = "Alice@example.test；BOB@example.test\nalice@example.test";
    await page.fire("shareRefreshButton");
    assert.match(page.el("shareEmails").value, /Alice/, "SMTP availability must never discard a draft Google allowlist");
    await page.fire("shareCreateForm", "submit");
    const post = page.requests.find((request) => request.method === "POST")!;
    assert.equal(post.path, `/api/${folder ? "folders/folder-A" : "videos/video-A"}/shares`);
    assert.deepEqual(post.payload!.allowed_emails, ["alice@example.test", "bob@example.test"]);
    assert.ok(page.el("shareLinkList").textContent.includes("alice@example.test"));
    assert.equal(page.el("shareCreateForm").querySelectorAll("form").length, 0);
    assert.equal(page.el("shareLinkList").querySelectorAll("form").length, 0, "Settings editors never introduce nested forms");
    if (folder) {
      assert.equal(page.el("shareEmailUnavailable").hidden, false);
      assert.match(page.el("shareEmailUnavailable").textContent, /不影響限定 Google/);
      const history = page.el("shareLinkList").querySelectorAll("details").find((entry: Element) => entry.textContent.includes("分享內容變更與自選通知"))!;
      assert.equal(history.querySelectorAll("input").find((input: Element) => input.type === "text")!.disabled, true);
      const send = history.querySelectorAll("button").find((button: Element) => button.textContent === "寄送所選變更通知")!;
      assert.equal(send.disabled, true, "Only optional change notification emails depend on SMTP");
      await send.click();
      assert.equal(page.requests.filter((request) => request.method === "PUT").length, 0);
      assert.match(page.el("shareManagerError").textContent, /SMTP/);
    } else assert.equal(page.el("shareEmailUnavailable").hidden, true);
  }
}
async function managerGeneralSettings(folderMode = false) {
  const folder = folderMode ? { id: "folder-A", name: malicious } : null;
  const share = row("settings-link", { label: malicious, expires_at: "2099-01-20T07:45:12.500Z", max_views: 10,
    allowed_emails: ["old@example.test"], watermark_enabled: true, watermark_text: malicious, subtitles_enabled: false, allow_chapters: false,
    settings_revision: 7, video_ids: ["video-in-folder"],
    changes: { revision: 42, added: 1, removed: 0 }, password: "must-not-render", password_hash: "must-not-render-hash" });
  const original = JSON.parse(JSON.stringify(share)) as SharingShareRowStub;
  let barrier: SharingDeferredStub | null = null;
  const page = manager(async (path: string, options: SharingRequestOptionsStub) => {
    if (path.startsWith("/api/videos?")) return { videos: [{ id: "video-in-folder", title: malicious, has_media: true }], total: 1 };
    if (options.method === "PUT") {
      const payload = JSON.parse(options.body!) as SharingJsonPayloadStub;
      assert.equal(payload!.expected_settings_revision, share.settings_revision);
      assert.ok(!["allow_ai", "ai_anonymous_limit", "expected_revision", "video_ids", "notification"].some((key) => key in payload), "General settings use a dedicated request and revision");
      if (barrier) await barrier.promise;
      const { expected_settings_revision, password, ...settings } = payload;
      Object.assign(share, settings, { settings_revision: (expected_settings_revision as number) + 1 });
      if (password !== undefined) share.password_protected = Boolean(password);
      return { share: JSON.parse(JSON.stringify(share)) };
    }
    return { sharing_enabled: true, email_available: false, shares: [JSON.parse(JSON.stringify(share))] };
  }, folder);
  const editor = () => page.el("shareLinkList").querySelector(".share-general-settings")!;
  const field = (name: string) => editor().querySelector(`.share-settings-${name}`)!;
  const save = () => clickByText(editor(), "儲存一般分享設定");
  const puts = () => page.requests.filter((request) => request.method === "PUT");
  await page.fire(folder ? "shareFolderButton" : "shareVideoButton");
  assert.match(editor().querySelector("summary")!.textContent, /一般分享設定/);
  assert.equal(field("label").value, malicious);
  assert.equal(field("emails").value, "old@example.test");
  assert.equal(field("max-views").value, "10");
  assert.equal(field("password-mode").value, "keep");
  assert.equal(field("password").value, "");
  assert.equal(field("password").disabled, true);
  assert.equal(field("password").autocomplete, "new-password");
  assert.equal(field("expires").value, "2099-01-20T15:45:12");
  assert.ok(editor().textContent.includes("台灣時間"), "Expiry explicitly uses the selected display timezone, not the browser-local timezone");
  assert.equal(editor().querySelectorAll("img").length, 0);
  assert.ok(!page.el("shareLinkList").textContent.includes("must-not-render"));
  assert.ok(!editor().querySelectorAll("input, textarea, select").some((input: Element) => input.value.includes("must-not-render")), "Neither hashes nor old passwords enter controls");
  editor().querySelectorAll("input, textarea, select").forEach((input: Element) => {
    assert.equal(input.closest("label")!.getAttribute("for"), input.id, "Every edit control has an associated label");
  });
  const expiryDescription = field("expires").getAttribute("aria-describedby");
  assert.ok(page.document.getElementById(expiryDescription!)!.textContent.includes("台灣時間"));
  assert.equal(editor().querySelectorAll('input[type="checkbox"]').length, 0, "Removed watermark, subtitle, and chapter controls do not clutter general settings");
  for (const removedControl of ["watermark-enabled", "watermark-text", "subtitles-enabled", "allow-chapters"]) {
    assert.equal(editor().querySelector(`.share-settings-${removedControl}`), null);
  }
  const label = `更新 ${malicious}`;
  field("label").value = ` ${label} `;
  field("expires").value = "2099-06-20T15:45";
  field("max-views").value = "4";
  field("emails").value = "Alice@example.test； BOB@example.test\nalice@example.test";
  const oldPassword = field("password");
  oldPassword.value = "never-send-hidden-password";
  barrier = deferred();
  const saving = save();
  assert.equal(editor().querySelector("fieldset")!.disabled, true);
  assert.equal(page.el("shareCreateFields").disabled, true);
  await save();
  assert.equal(puts().length, 1, "Repeated clicks cannot double-submit general settings");
  barrier.resolve(); await saving; barrier = null;
  assert.equal(oldPassword.value, "", "Detached edit controls are cleared after completion");
  assert.deepEqual(puts()[0].payload, {
    expected_settings_revision: 7, label, max_views: 4, allowed_emails: ["alice@example.test", "bob@example.test"],
    expires_at: "2099-06-20T07:45:00.000Z",
    watermark_enabled: false, watermark_text: "", subtitles_enabled: true, allow_chapters: true,
  });
  assert.equal(puts()[0].path, `/api/${folder ? "folders/folder-A" : "videos/video-A"}/shares/settings-link`);
  assert.equal(puts()[0].credentials, "same-origin");
  assert.equal(puts()[0].cache, "no-store");
  assert.equal(puts()[0].headers!["Content-Type"], "application/json");
  assert.match(page.el("shareManagerStatus").textContent, /原網址與累計觀看統計保留不變/);
  assert.equal(page.document.activeElement, editor().querySelector("summary"));
  assert.equal(page.el("shareCreateFields").disabled, false);
  assert.equal(field("password-mode").value, "keep");
  field("password-mode").value = "change";
  await field("password-mode").dispatch("change");
  assert.equal(field("password").disabled, false);
  assert.equal(field("password").closest("label")!.hidden, false);
  field("password").value = "";
  await save();
  assert.equal(puts().length, 1, "Changing a password to blank is not the remove-password action");
  assert.match(editor().querySelector(".share-settings-status")!.textContent, /8–128/);
  field("password").value = "short";
  await save();
  assert.equal(puts().length, 1);
  field("password").value = "  NewPassword!  ";
  const newPassword = field("password");
  await save();
  assert.equal(puts().at(-1)!.payload!.password, "  NewPassword!  ", "Password whitespace is preserved");
  assert.equal(puts().at(-1)!.payload!.expected_settings_revision, 8);
  assert.ok(!("expires_at" in puts().at(-1)!.payload!), "An unchanged expiration instant is kept exact");
  assert.equal(newPassword.value, "");
  assert.equal(field("password").value, "");
  field("password-mode").value = "remove";
  await field("password-mode").dispatch("change");
  assert.equal(field("password").disabled, true);
  field("expires").value = "";
  field("max-views").value = "";
  field("emails").value = "";
  await save();
  assert.equal(puts().at(-1)!.payload!.password, "");
  assert.equal(puts().at(-1)!.payload!.expected_settings_revision, 9);
  assert.equal(puts().at(-1)!.payload!.expires_at, null);
  assert.equal(puts().at(-1)!.payload!.max_views, null);
  assert.deepEqual(puts().at(-1)!.payload!.allowed_emails, []);
  assert.equal(share.password_protected, false);
  assert.equal(share.path, original.path);
  for (const key of ["view_count", "last_view_at", "daily_views", "recent_views", "video_ids", "changes", "ai_revision", "allow_ai"]) assert.deepEqual(share[key], original[key]);
  assert.equal(page.el("shareLinkList").querySelector("input")!.value, origin + original.path);
  assert.equal(page.el("shareLinkList").querySelectorAll("img").length, 0, "Labels remain inert");
  await page.fire("shareManagerClose");
  await page.fire(folder ? "shareFolderButton" : "shareVideoButton");
  assert.equal(field("label").value, label);
  assert.equal(field("expires").value, "");
  assert.equal(field("password").value, "");
  assert.equal(editor().querySelectorAll('input[type="checkbox"]').length, 0);
}
async function managerSettingsValidationAndClosure() {
  let fail = false;
  const page = manager(async (path: string, options: SharingRequestOptionsStub) => {
    if (options.method === "PUT" && fail) throw new Error("設定測試錯誤");
    return { sharing_enabled: true, email_available: false, shares: [row("validation", { expires_at: "2099-11-01T06:30:00.123Z" })] };
  });
  await page.fire("shareVideoButton");
  const editor = () => page.el("shareLinkList").querySelector(".share-general-settings")!;
  const field = (name: string) => editor().querySelector(`.share-settings-${name}`)!;
  const save = () => clickByText(editor(), "儲存一般分享設定");
  const invalid = async (name: string, value: string, expected: RegExp) => {
    const original = field(name).value;
    field(name).value = value;
    await save();
    assert.match(editor().querySelector(".share-settings-status")!.textContent, expected);
    assert.equal(page.requests.filter((request) => request.method === "PUT").length, 0);
    field(name).value = original;
  };
  await invalid("label", "x".repeat(81), /80/);
  await invalid("max-views", "0", /正整數/);
  await invalid("max-views", "1.5", /正整數/);
  await invalid("max-views", "1000001", /1–1,000,000/);
  await invalid("emails", malicious, /有效的電子郵件/);
  await invalid("emails", Array.from({ length: 21 }, (_, i) => `u${i}@example.test`).join(","), /最多 20/);
  await invalid("expires", "2099-02-30T15:45", /無效/);
  await invalid("expires", "2020-01-01T00:00", /晚於現在/);
  field("expires").value = "2099-03-08T02:30";
  assert.equal(page.window.VidoraTime.fromLocal(field("expires").value), "2099-03-07T18:30:00.000Z", "Taiwan input is independent of the browser's DST");
  const password = field("password");
  const change = async () => { field("password-mode").value = "change"; await field("password-mode").dispatch("change"); password.value = "ClearPassword!"; };
  await change();
  editor().open = false;
  await editor().dispatch("toggle");
  assert.equal(password.value, "", "Collapsing the native disclosure clears its password");
  assert.equal(field("password-mode").value, "keep");
  await change();
  await clickByText(editor(), "收合設定");
  assert.equal(password.value, "");
  assert.equal(field("password-mode").value, "keep");
  await change();
  field("password-mode").value = "remove";
  await field("password-mode").dispatch("change");
  assert.equal(password.value, "", "Switching away from replace-password erases the draft");
  await change();
  fail = true;
  await save();
  assert.equal(password.value, "", "Passwords are erased even after a failed request");
  assert.match(editor().querySelector(".share-settings-status")!.textContent, /設定測試錯誤/);
  assert.equal(page.el("shareCreateFields").disabled, false);
  await change();
  page.el("sharePassword").value = "CreatePassword!";
  await page.el("shareManagerDialog").dispatch("cancel");
  assert.equal(password.value, "", "Escape/dialog close erases detached editor passwords");
  assert.equal(page.el("sharePassword").value, "");
}
async function managerSettingsStatusesAndConflicts() {
  let shares = [row("expired", { expires_at: "2020-01-01T00:00:00Z", status: "expired" }),
    row("exhausted", { max_views: 2, status: "exhausted" }), row("revoked", { revoked_at: "2026-10-22T00:00:00Z", status: "revoked" }),
    row("conflict", { settings_revision: 3 }), row("revoked-while-editing")];
  let stale = true;
  const page = manager(async (path: string, options: SharingRequestOptionsStub) => {
    if (options.method === "PUT") {
      const share = shares.find((entry) => path.endsWith(`/${entry.id}`))!;
      if (share.id === "conflict" && stale) {
        stale = false;
        Object.assign(share, { label: `其他視窗 ${malicious}`, settings_revision: 4 });
        throw Object.assign(new Error("更新衝突"), { status: 409 });
      }
      if (share.id === "revoked-while-editing") {
        Object.assign(share, { status: "revoked", revoked_at: "2026-10-23T12:00:00Z" });
        throw Object.assign(new Error("已取消"), { status: 410 });
      }
      const { expected_settings_revision, ...settings } = JSON.parse(options.body!) as SharingJsonPayloadStub;
      Object.assign(share, settings, { settings_revision: (expected_settings_revision as number) + 1 });
      if ((share.expires_at == null || Date.parse(share.expires_at) > initialTime) && (share.max_views == null || share.max_views > share.view_count)) share.status = "active";
      return { share: JSON.parse(JSON.stringify(share)) };
    }
    return { sharing_enabled: true, email_available: false, shares: JSON.parse(JSON.stringify(shares)) };
  });
  await page.fire("shareVideoButton");
  const editor = (id: string) => page.el("shareLinkList").querySelectorAll(".share-general-settings").find((entry: Element) => entry.dataset.shareId === id)!;
  const field = (id: string, name: string) => editor(id).querySelector(`.share-settings-${name}`)!;
  const save = (id: string) => clickByText(editor(id), "儲存一般分享設定");
  assert.equal(editor("revoked").querySelectorAll("input, textarea, select, button").length, 0, "A revoked share has no mutable settings");
  assert.match(editor("revoked").textContent, /不能恢復/);
  field("expired", "label").value = "過期仍可管理";
  await save("expired");
  assert.ok(!("expires_at" in page.requests.filter((request) => request.method === "PUT").at(-1)!.payload!), "Untouched past expiry is not revalidated or silently extended");
  assert.equal(shares[0].status, "expired");
  field("expired", "expires").value = "2099-01-20T15:45";
  await save("expired");
  assert.equal(shares[0].status, "active", "Expired links can be extended without rebuilding their URL");
  field("exhausted", "max-views").value = "3";
  await save("exhausted");
  assert.equal(shares[1].status, "active", "Exhausted links can raise the cap without resetting usage");
  assert.equal(shares[1].view_count, 2);
  field("conflict", "password-mode").value = "change";
  await field("conflict", "password-mode").dispatch("change");
  const oldPassword = field("conflict", "password");
  oldPassword.value = "ConflictPassword!";
  const before = page.requests.length;
  await save("conflict");
  assert.match(page.el("shareManagerError").textContent, /其他視窗更新.*重新載入/);
  assert.equal(field("conflict", "label").value, `其他視窗 ${malicious}`);
  assert.equal(oldPassword.value, "");
  assert.equal(page.requests.slice(before).filter((request) => request.method === "PUT").length, 1, "Conflicts refresh instead of automatically overwriting newer settings");
  await save("conflict");
  assert.equal(page.requests.filter((request) => request.method === "PUT").at(-1)!.payload!.expected_settings_revision, 4);
  await save("revoked-while-editing");
  assert.match(page.el("shareManagerError").textContent, /已取消.*不會恢復/);
  assert.equal(editor("revoked-while-editing").querySelectorAll("button").length, 0);
  assert.ok(shares.every((share) => share.path === `/s/${share.id}_token/` && share.view_count === 2));
}
async function managerSettingsScopeIsolation() {
  const barrier = deferred();
  const page = manager(async (path: string, options: SharingRequestOptionsStub) => {
    if (options.method === "PUT") { await barrier.promise; return { share: row("stale-settings", { label: "不可顯示的舊設定" }) }; }
    return { sharing_enabled: true, email_available: false, shares: [row(path.includes("video-A") ? "settings-A" : "settings-B")] };
  });
  await page.fire("shareVideoButton");
  const editor = () => page.el("shareLinkList").querySelector(".share-general-settings")!;
  const oldEditor = editor();
  oldEditor.querySelector(".share-settings-password-mode")!.value = "change";
  await oldEditor.querySelector(".share-settings-password-mode")!.dispatch("change");
  const oldPassword = oldEditor.querySelector(".share-settings-password")!;
  oldPassword.value = "OldScopePassword!";
  const saving = clickByText(oldEditor, "儲存一般分享設定");
  page.video.id = "video-B";
  await page.fire("shareVideoButton");
  assert.equal(oldPassword.value, "", "Switching targets clears the previous editor immediately");
  editor().querySelector(".share-settings-password-mode")!.value = "change";
  await editor().querySelector(".share-settings-password-mode")!.dispatch("change");
  const newPassword = editor().querySelector(".share-settings-password")!;
  newPassword.value = "NewScopePassword!";
  barrier.resolve(); await saving;
  assert.ok(!page.el("shareLinkList").textContent.includes("不可顯示的舊設定"));
  assert.equal(editor().dataset.shareId, "settings-B");
  assert.equal(newPassword.value, "NewScopePassword!", "Stale responses must not clear a different target's draft");
  const before = page.requests.length;
  await clickByText(oldEditor, "儲存一般分享設定");
  assert.equal(page.requests.length, before, "Detached old scopes cannot submit updates");
  const detachedEditor = editor();
  await page.fire("shareRefreshButton");
  const refreshedCount = page.requests.length;
  await clickByText(detachedEditor, "儲存一般分享設定");
  assert.equal(page.requests.length, refreshedCount, "Replaced editors in the same dialog scope cannot submit stale revisions");
  assert.equal(newPassword.value, "");
}

async function managerDeletion() {
  const shares: SharingShareRowStub[] = [row("active-1"), row("revoked-1", { revoked_at: "2026-10-22T00:00:00Z", status: "revoked" })];
  const page = manager(async (path: string, options: SharingRequestOptionsStub) => {
    if (options.method === "DELETE") {
      assert.ok(path.endsWith("/active-1?permanent=1") || path.endsWith("/revoked-1?permanent=1"), `unexpected delete path ${path}`);
      const id = path.split("/").at(-1)!.split("?")[0];
      shares.splice(shares.findIndex((entry) => entry.id === id), 1);
      return { deleted: true };
    }
    return { shares: shares.map((entry) => ({ ...entry })), sharing_enabled: true, email_available: true };
  });
  await page.fire("shareVideoButton");
  const list = () => page.el("shareLinkList");
  const cardOf = (id: string) => list().children.find((entry: Element) => entry.textContent.includes(`連結 ${id}`))!;
  assert.equal(list().children.length, 2);
  assert.ok(cardOf("active-1").querySelectorAll("button").some((entry: Element) => entry.textContent === "取消分享"));
  assert.ok(cardOf("active-1").querySelectorAll("button").some((entry: Element) => entry.textContent === "刪除"));
  assert.ok(!cardOf("revoked-1").querySelectorAll("button").some((entry: Element) => entry.textContent === "取消分享"),
    "A cancelled link only offers deletion");
  assert.ok(cardOf("revoked-1").querySelectorAll("button").some((entry: Element) => entry.textContent === "刪除"),
    "Every link state can be deleted");

  // Cancelling the inline confirm restores the card untouched and sends nothing.
  const before = page.requests.length;
  await clickByText(cardOf("revoked-1"), "刪除");
  assert.ok(cardOf("revoked-1").textContent.includes("此動作無法復原"));
  assert.ok(!cardOf("revoked-1").textContent.includes("停止授權"), "A dead link needs no playback warning");
  await clickByText(cardOf("revoked-1"), "保留連結");
  assert.ok(!cardOf("revoked-1").textContent.includes("確定刪除"));
  assert.equal(page.requests.length, before, "Cancelling the confirm must not request a delete");

  // Deleting a live link warns that playback authorization stops first.
  await clickByText(cardOf("active-1"), "刪除");
  assert.ok(cardOf("active-1").textContent.includes("已開啟的播放頁會停止授權"));
  await clickByText(cardOf("active-1"), "確定刪除");
  assert.ok(page.requests.some((entry) => entry.method === "DELETE" && entry.path.endsWith("/active-1?permanent=1")));
  assert.ok(page.el("shareManagerStatus").textContent.includes("已永久刪除分享連結"));
  assert.equal(list().children.length, 1);
  assert.ok(!list().textContent.includes("連結 active-1"));
  assert.ok(list().textContent.includes("連結 revoked-1"));

  await clickByText(cardOf("revoked-1"), "刪除");
  await clickByText(cardOf("revoked-1"), "確定刪除");
  assert.ok(page.requests.some((entry) => entry.method === "DELETE" && entry.path.endsWith("/revoked-1?permanent=1")));
  assert.equal(list().querySelectorAll(".share-link-card").length, 0);
  assert.equal(list().textContent, "尚未建立分享連結。");
  await page.fire("shareManagerClose");
}
function shareCaptionData(id = "video-A", settings: SharingCaptionSettingsStub = {}): SharingCaptionDataStub {
  return { enabled: true, id, revision: 1, duration_ms: 120000,
    preference_scope: { share_id: "share-1", video_id: id }, schema: captionSchema,
    settings: { ...Object.fromEntries(captionSchema.fields.map((field: SharingCaptionFieldStub) => [field.key, field.default])),
      caption_mode: "bilingual", caption_language_override: "bilingual", caption_format: "vtt", ...settings },
    segments: [{ id: 1, ordinal: 0, start_ms: 0, end_ms: 90000, source_text: "Hello", translated_text: "你好" }],
    translation_cues: [], layout: null };
}
function guestServer({ password = false, email = false, googleAuthorized = false, subtitles = true, expiry = 60000, initialStatus = 200, caption = shareCaptionData(), duration = 123000, title = malicious, translatedTitle = "測試分享影片", aiPolicy = null, chapters = { enabled: false }, memory = false, guestMemory = false }: SharingServerOptionsStub = {}) {
  const requests: SharingGuestRequestStub[] = [];
  let successfulOpens = 0;
  let status = initialStatus;
  let googleEmail = googleAuthorized ? "guest@example.test" : "";
  let askBarrier: SharingDeferredStub | null = null;
  let askStatus = 200;
  let askCalls = 0;
  let askAnswer: string | null = null;
  let askSuggestions: SharingSuggestionsStub | null = null;
  let askWebSources: SharingWebSourceStub[] = [];
  let askMetadata: SharingJsonPayloadStub = {};
  let askContext: SharingJsonPayloadStub = {};
  let viewerEmail = "";
  let savedMessages: SharingSavedMessageStub[] = [];
  let deleteCalls = 0;
  const stops: string[] = [];
  const memoryPayload = () => memory && Boolean(viewerEmail)
    ? { enabled: true, authenticated: true, scope: "viewer" }
    : guestMemory
      ? { enabled: true, authenticated: false, scope: "guest" }
      : { enabled: false, authenticated: false, scope: "anonymous" };
  const server = {
    requests, opens: () => successfulOpens, askCalls: () => askCalls, stops,
    deleteCalls: () => deleteCalls,
    messages: () => savedMessages.map((entry) => ({ ...entry })),
    setStatus(value: number) { status = value; },
    setGoogle(value: boolean, email = "guest@example.test") { googleAuthorized = value; googleEmail = email; },
    setAskBarrier(value: SharingDeferredStub | null) { askBarrier = value; }, setAskStatus(value: number) { askStatus = value; },
    setAskAnswer(value: string, webSources: SharingWebSourceStub[] = []) { askAnswer = value; askWebSources = webSources; },
    setAskSuggestions(value: SharingSuggestionsStub | null) { askSuggestions = value; },
    setAskMetadata(value: SharingJsonPayloadStub, context: SharingJsonPayloadStub = {}) { askMetadata = value; askContext = context; },
    setViewer(email: string) { viewerEmail = email; },
    async fetch(url: string, options: SharingRequestOptionsStub): Promise<SharingResponseStub> {
      const payload = options.body ? JSON.parse(options.body!) as SharingJsonPayloadStub : null;
      requests.push({ url, ...options, payload });
      const action = url.split("/").at(-1);
      if (action === "viewer") return response({ authenticated: Boolean(viewerEmail), email: viewerEmail });
      if (action === "info") return response({ password_required: password, email_required: email,
        google_required: email, google_authorized: googleAuthorized, google_email: googleEmail });
      if (action === "open") {
        if ((password && payload!.password !== "correct password") || (email && !googleAuthorized)) return response({ error: "驗證未完成，請確認資料。" }, 403);
        successfulOpens += 1;
        const memoryState = memoryPayload();
        const ai = aiPolicy ? { ...aiPolicy, memory: memoryState } : {
          enabled: false, anonymous: { configured: false, limit: null, remaining: null }, revision: 0, memory: memoryState,
        };
        if (memoryState.enabled) ai.messages = savedMessages.map((entry) => ({ ...entry }));
        return response({ view: { title, translated_title: translatedTitle, duration_ms: duration, media_url: "/s/external_token/media", ai, chapters,
        captions: subtitles ? caption : { enabled: false }, caption_tracks: subtitles ? [{ label: "原文", language: "en", url: "/s/external_token/captions/original", default: false }, { label: "中文", language: "zh-Hant", url: "/s/external_token/captions/translated", default: false }, { label: "雙語", language: "zh-Hant", url: "/s/external_token/captions/bilingual", default: true }] : [], expires_at: expiry == null ? null : new Date(initialTime + expiry).toISOString() } });
      }
      if (action === "status") return status === 200 ? response({ active: true, expires_at: expiry == null ? null : new Date(initialTime + expiry).toISOString() }) : response({ error: `授權已失效（${status}）` }, status);
      if (action === "progress") return options.method === "POST" ? response({ saved: true }) : response({ position_ms: null });
      if (action === "stop") { stops.push(payload!.request_id as string); return response({ cancelled: true }); }
      if (action === "ai") {
        const method = options.method || "GET";
        const memoryState = memoryPayload();
        if (method === "GET") return response({ messages: memoryState.enabled ? savedMessages.map((entry) => ({ ...entry })) : [], memory: memoryState });
        if (method === "DELETE") {
          deleteCalls += 1;
          const deleted = memoryState.enabled ? savedMessages.length : 0;
          if (memoryState.enabled) savedMessages = [];
          return response({ messages: [], deleted, memory: memoryState });
        }
        askCalls += 1;
        if (askBarrier) await askBarrier.promise;
        if (askStatus !== 200) return response({ error: askStatus === 429 ? "這個分享連結的匿名 AI 次數已用完。" : "分享者未開放這個連結使用 AI。" }, askStatus);
        if (aiPolicy?.anonymous?.configured) aiPolicy.anonymous.remaining = Math.max(0, aiPolicy.anonymous.remaining! - 1);
        const answer = askAnswer ?? `回答：${payload!.question}`;
        const context = { snapshot_time_ms: payload!.snapshot_time_ms, frame_attachment: Boolean(payload!.frame_data_url), transcript_status: "full", ...askContext };
        const metadata = { ...askMetadata, ...(askSuggestions ? { suggestions: askSuggestions } : {}) };
        const sources = [{ id: 1, start_ms: 12500, end_ms: 18000, source_text: "Hello", translated_text: "你好" }];
        let messages: SharingSavedMessageStub[] = [];
        if (memoryState.enabled) {
          const created = new Date(initialTime + requests.length).toISOString();
          messages = [
            { id: `m-${savedMessages.length + 1}`, role: "user", content: payload!.question as string, sources: [], web_sources: [], context: {}, metadata: {}, created_at: created },
            { id: `m-${savedMessages.length + 2}`, role: "assistant", content: answer, sources, web_sources: askWebSources, context: askContext, metadata, created_at: created },
          ];
          savedMessages = [...savedMessages, ...messages];
        }
        return response({
          answer, suggestions: askSuggestions, sources, web_sources: askWebSources, citations: [], notice: "", cancelled: false, usage: askMetadata.usage || {},
          messages, memory: memoryState, context, metadata,
          ai: aiPolicy ? { ...aiPolicy, memory: memoryState } : undefined,
        });
      }
      throw new Error(`Unexpected public request ${url}`);
    },
  };
  return server;
}
async function guest(server: SharingServerStub, settings: SharingRuntimeSettingsStub = {}): Promise<SharingPageStub> {
  const page = runtime(asset("share.html"), "share.js", (url: string, options: SharingRequestOptionsStub) => server.fetch(url, options), settings);
  page.start(); await flush();
  return page;
}
async function guestCredentials() {
  const server = guestServer({ password: true, email: true });
  const page = await guest(server);
  assert.equal(server.opens(), 0);
  assert.equal(page.el("shareTitle").textContent, "分享影片");
  assert.equal(page.el("shareUnlockForm").hidden, false);
  assert.equal(page.el("shareUnlockButton").disabled, true);
  assert.ok(!page.document.root.textContent.includes("測試分享影片"));
  await page.fire("shareUnlockForm", "submit");
  assert.match(page.el("shareError").textContent, /觀看密碼/);
  page.el("shareGuestPassword").value = "correct password";
  await page.fire("shareUnlockForm", "submit");
  assert.match(page.el("shareError").textContent, /Google/);
  assert.equal(server.requests.filter((entry) => entry.url.endsWith("/open")).length, 0);
  const destinations: string[] = [];
  page.window.location.assign = (url: string) => { destinations.push(url); page.window.location.href = url; };
  await page.fire("shareGoogleLogin");
  await page.fire("shareGoogleLogin");
  assert.equal(page.el("shareUnlockFields").disabled, true);
  assert.equal(server.requests.filter((entry) => entry.url.endsWith("/google")).length, 0,
    "the sharing page cannot start OAuth before the dedicated verification page");
  assert.deepEqual(destinations, ["/s/external_token/login"], "double clicks cannot navigate twice or include a password");
  assert.equal(page.el("shareGuestPassword").value, "");
  assert.equal(server.opens(), 0);
  await page.window.dispatch("pagehide");
  server.setGoogle(true);
  await page.window.dispatch("pageshow", { persisted: true }); await flush();
  assert.match(page.el("shareGoogleStatus").textContent, /guest@example.test.*已獲准觀看/);
  assert.equal(page.el("shareGoogleLogin").textContent, "切換 Google 帳號");
  assert.equal(page.el("shareUnlockButton").disabled, false);
  page.el("shareGuestPassword").value = "wrong password";
  await page.fire("shareUnlockForm", "submit");
  assert.equal(server.opens(), 0);
  assert.match(page.el("shareError").textContent, /驗證未完成/);
  assert.equal(page.el("sharedVideo").src, "");
  page.el("shareGuestPassword").value = "correct password";
  await Promise.all([page.fire("shareUnlockForm", "submit"), page.fire("shareUnlockForm", "submit")]);
  assert.equal(server.opens(), 1);
  assert.equal(server.requests.filter((entry) => entry.url.endsWith("/open")).length, 2);
  const opened = server.requests.filter((entry) => entry.url.endsWith("/open")).at(-1)!;
  assert.deepEqual(opened.payload, { password: "correct password" });
  assert.equal(page.el("shareGuestPassword").value, "");
  assert.equal(page.el("sharedVideo").src, `${origin}/s/external_token/media`);
  assert.equal(page.window.location.search, "", "single-video shares keep their entry URL");
  assert.deepEqual(page.historyReplacements, []);
  assert.equal(page.el("sharePlayback").hidden, false);
  assert.equal(page.el("shareUnlockForm").hidden, true);
  assert.equal(page.el("shareStatus").hidden, true, "successful access needs no permanent success banner");
  assert.equal(page.el("shareStatus").textContent, "");
  assert.equal(page.el("shareCaptionNote").hidden, true, "standard VTT playback needs no technical explanation");
  assert.equal(page.document.getElementById("shareWatermark"), null, "The viewer never renders a visual watermark");
  assert.equal(page.context.injected, undefined);
  const tracks = page.el("sharedVideo").querySelectorAll("track");
  assert.deepEqual(tracks.map((track: Element) => track.label), ["目前字幕"]);
  assert.equal(page.el("shareCaptions").value, "bilingual");
  await tracks[0].dispatch("load");
  assert.equal(tracks[0].track.mode, "showing");
  assert.ok(tracks[0].src.startsWith("blob:"));
  assert.equal(page.styleSheet.cssRules.length, 3);
  assert.equal(page.el("sharedVideo").disablePictureInPicture, true);
  assert.equal(page.el("sharedVideo").disableRemotePlayback, true);
  await page.fire("shareFullscreen");
  assert.equal(page.document.fullscreenElement, page.el("sharePlayerWrap"));
  assert.equal(page.document.getElementById("shareWatermark"), null);
  assert.equal(page.el("sharePlayerWrap").querySelector("fieldset"), null, "fullscreen contains only video stage, not settings");
  assert.ok(page.el("sharePlayerWrap").parentElement!.children.indexOf(page.el("shareViewingFields")) < page.el("sharePlayerWrap").parentElement!.children.indexOf(page.el("sharePlayerWrap")), "settings precede video");
  for (let i = 0; i < 4; i += 1) { await page.fire("sharedVideo", "play"); await page.fire("sharedVideo", "timeupdate"); }
  await page.interval(15000);
  assert.equal(server.opens(), 1, "Playback, subtitle load and status checks do not count another view");
  assert.ok(server.requests.every((entry) => entry.url.startsWith("/s/external_token/") && !entry.url.includes("?")));
  assert.ok(server.requests.every((entry) => entry.credentials === "same-origin" && entry.cache === "no-store"));
  await page.window.dispatch("pagehide"); await flush();
  assert.equal(page.timers.size, 0);
  assert.equal(page.document.fullscreenElement, null);
  assert.equal(page.el("sharedVideo").src, "");
  assert.equal(tracks[0].src, "");
  assert.equal(tracks[0].track.mode, "disabled");
  assert.equal(page.styleSheet.cssRules.length, 0);
  assert.ok(page.observers.every((observer) => observer.disconnected));
}
async function guestOpenCounting() {
  const server = guestServer();
  const page = await guest(server);
  assert.equal(server.opens(), 1);
  await page.window.dispatch("pageshow", { persisted: false });
  assert.equal(server.opens(), 1);
  await page.window.dispatch("pagehide"); await flush();
  assert.equal(page.timers.size, 0);
  await page.window.dispatch("pageshow", { persisted: true }); await flush();
  assert.equal(server.opens(), 2, "bfcache restore requires a new info and counted open");
  assert.equal(server.requests.filter((entry) => entry.url.endsWith("/info")).length, 2);
  const reloaded = await guest(server);
  assert.equal(server.opens(), 3, "A freshly loaded page opens again even with an existing cookie");
  await page.window.dispatch("pagehide");
  await reloaded.window.dispatch("pagehide"); await flush();
  assert.equal(reloaded.timers.size, 0);

  const passwordOnly = guestServer({ password: true });
  const protectedPage = await guest(passwordOnly);
  assert.equal(passwordOnly.opens(), 0);
  protectedPage.el("shareGuestPassword").value = "correct password";
  await protectedPage.fire("shareUnlockForm", "submit");
  assert.equal(passwordOnly.opens(), 1);
  assert.deepEqual(passwordOnly.requests.find((entry) => entry.url.endsWith("/open"))!.payload, { password: "correct password" });
  await protectedPage.window.dispatch("pagehide");
  const googleOnly = guestServer({ email: true });
  const googlePage = await guest(googleOnly);
  assert.equal(googleOnly.opens(), 0);
  assert.equal(googlePage.el("shareUnlockButton").disabled, true);
  await googlePage.fire("shareGoogleLogin");
  assert.equal(googlePage.window.location.href, "/s/external_token/login");
  assert.equal(googleOnly.requests.filter((entry) => entry.url.endsWith("/google")).length, 0);
  await googlePage.window.dispatch("pagehide");
  googleOnly.setGoogle(true);
  const verifiedPage = await guest(googleOnly);
  assert.equal(googleOnly.opens(), 1, "A Google-only share opens after server-verified identity is available");
  assert.deepEqual(googleOnly.requests.find((entry) => entry.url.endsWith("/open"))!.payload, {});
  await verifiedPage.window.dispatch("pagehide");
}
async function guestGoogleFailures() {
  for (const [outcome, notice] of [["cancelled", /已取消/], ["failed", /未完成/], ["denied", /未獲准/]]) {
    const server = guestServer({ email: true });
    const page = await guest(server, { search: `?google=${outcome}` });
    assert.match(page.el("shareError").textContent, notice as RegExp);
    assert.equal(page.el("shareGoogleRow").hidden, false);
    assert.equal(server.opens(), 0);
    await page.window.dispatch("pagehide");
  }
  const server = guestServer({ email: true });
  server.setGoogle(false, malicious);
  const page = await guest(server);
  assert.equal(page.el("shareGoogleStatus").children.length, 0);
  assert.ok(page.el("shareGoogleStatus").textContent.includes(malicious));
  assert.match(page.el("shareGoogleStatus").textContent, /未在獲准名單/);
  await page.fire("shareGoogleLogin");
  assert.equal(page.window.location.href, "/s/external_token/login");
  assert.equal(server.requests.filter((entry) => entry.url.endsWith("/google")).length, 0);
  assert.equal(server.opens(), 0);
  await page.window.dispatch("pagehide");
}
async function readyVideo(page: SharingPageStub): Promise<Element> {
  const video = page.el("sharedVideo");
  Object.assign(video, { currentSrc: video.src, readyState: 3, videoWidth: 640, videoHeight: 360, duration: 120, currentTime: 12.5 });
  for (const track of video.querySelectorAll("track")) await track.dispatch("load");
  await page.fire("sharedVideo", "loadedmetadata");
  await page.fire("sharedVideo", "loadeddata");
  return video;
}
async function guestViewingControls() {
  const server = guestServer();
  const page = await guest(server);
  assert.equal(page.el("shareSnapshot").disabled, true);
  assert.equal(page.el("shareViewingFields").disabled, false);
  const video = await readyVideo(page);
  const nonProgressRequests = () => server.requests.filter((entry) => !entry.url.endsWith("/progress")).length;
  const requests = nonProgressRequests();
  const progressWrites = () => server.requests.filter((entry) => entry.url.endsWith("/progress") && entry.method === "POST");
  assert.equal(page.el("shareSnapshot").disabled, false);
  for (const start of [10, 20]) {
    for (let tick = 1; tick <= 4; tick += 1) {
      video.currentTime = start + tick;
      await page.fire("sharedVideo", "timeupdate");
      await page.advance(1000);
    }
    assert.equal(progressWrites().length, start === 10 ? 1 : 2, "active playback saves at four-second intervals despite frequent timeupdate events");
    assert.equal(progressWrites().at(-1)!.payload!.position_ms, (start + 4) * 1000);
  }
  video.currentTime = 12.5;
  video.seeking = true;
  await page.fire("sharedVideo", "seeking");
  assert.equal(page.el("shareSnapshot").disabled, true);
  await page.fire("shareSnapshot");
  assert.equal(page.el("shareSnapshotPreview").hidden, true, "Do not capture the previous frame while seeking");
  video.seeking = false;
  await page.fire("sharedVideo", "seeked");
  assert.equal(page.el("shareSnapshot").disabled, false);
  page.el("shareSpeed").value = "2";
  await page.fire("shareSpeed", "change");
  assert.equal(video.playbackRate, 2);
  page.el("shareVolume").value = "35";
  await page.fire("shareVolume", "input");
  assert.equal(video.volume, 0.35);
  await page.fire("shareMute");
  assert.equal(video.muted, true);
  assert.equal(page.el("shareMute").getAttribute("aria-pressed"), "true");
  Object.assign(video, { volume: 0.75, muted: false });
  await page.fire("sharedVideo", "volumechange");
  assert.equal(page.el("shareVolume").value, "75");
  await page.fire("sharePlayPause");
  assert.equal(video.paused, false);
  assert.equal(page.el("sharePlayPause").textContent, "暫停");
  await page.fire("sharePlayPause");
  assert.equal(video.paused, true);
  await page.fire("shareSeekBack");
  assert.equal(video.currentTime, 2.5);
  await page.fire("shareSeekBack");
  assert.equal(video.currentTime, 0);
  video.currentTime = 119;
  await page.fire("shareSeekForward");
  assert.equal(video.currentTime, 120);
  page.el("shareLoop").checked = true;
  await page.fire("shareLoop", "change");
  assert.equal(video.loop, true);
  await page.fire("shareTheater");
  assert.equal(page.el("sharePage").dataset.theater, "true");
  page.el("shareCaptions").value = "translated";
  await page.fire("shareCaptions", "change");
  assert.deepEqual(video.textTracks.map((track: SharingTrackStub) => track.mode), ["showing"]);
  assert.equal(page.el("shareCaptions").value, "translated");
  page.el("shareCaptions").value = "bilingual";
  await page.fire("shareCaptions", "change");
  for (const [key, value] of [["font_size", "30"], ["font_color", "#ffef70"], ["background_color", "#000000"], ["caption_alignment", "8"], ["shadow_depth", "0"]]) {
    const id = `shareCaption_${key}`;
    page.el(id).value = value; await page.fire(id, "change");
  }
  assert.equal(page.el("shareCaption_font_size").value, "30");
  assert.equal(page.el("shareCaption_font_color").value, "#ffef70");
  assert.ok(Math.abs(Number.parseFloat(page.el("shareCaptionTranslation").style.top) - 55 / 3) < 0.001,
    "primary captions scale their margin from the 1920×1080 style canvas to the 640×360 picture");
  assert.equal(page.styleSheet.cssRules[0].style.color, "#ffef70");
  const key = (value: string, extra: SharingEventStub = {}) => page.document.dispatch("keydown", { key: value, target: video, ...extra });
  await key("9"); assert.equal(video.currentTime, 108);
  await key("ArrowLeft"); assert.equal(video.currentTime, 98);
  await key("j"); assert.equal(video.currentTime, 88, "J rewinds like ←");
  await key("l"); assert.equal(video.currentTime, 98, "L seeks forward like →");
  await key("C"); assert.ok(video.textTracks.every((track: SharingTrackStub) => track.mode === "disabled"));
  await key("C"); assert.equal(video.textTracks[0].mode, "showing");
  await key("."); assert.equal(video.playbackRate, 2.25);
  video.playbackRate = 3;
  await key("."); assert.equal(video.playbackRate, 3);
  await key(","); assert.equal(video.playbackRate, 2.75);
  await key(" "); assert.equal(video.paused, false);
  await key(" "); assert.equal(video.paused, true);
  await key("k"); assert.equal(video.paused, false, "K toggles playback like space");
  await key("k"); assert.equal(video.paused, true);
  const time = video.currentTime;
  for (const target of [page.el("shareVolume"), page.el("shareCaptions"), page.el("sharePlayPause"), page.document.querySelectorAll("summary")[0]]) await key("0", { target });
  await key("0", { isComposing: true });
  await key("0", { ctrlKey: true });
  await key("0", { defaultPrevented: true });
  assert.equal(video.currentTime, time, "Typing and controls own their keyboard input");
  video.currentTime = 12.5;
  await page.fire("shareSnapshot");
  const canvas = page.el("shareSnapshotCanvas");
  assert.equal(page.el("shareSnapshotPreview").hidden, false);
  assert.equal(canvas.width, 640);
  assert.equal(canvas.height, 360);
  assert.ok(canvas.canvasCommands.some(([action]: SharingCanvasValueStub[]) => action === "drawImage"));
  const text = canvas.canvasCommands.filter(([action]: SharingCanvasValueStub[]) => action === "fillText").map((entry: SharingCanvasValueStub[]) => entry[1]);
  assert.ok(text.includes("Hello") && text.includes("你好"));
  assert.ok(!text.join("").includes(malicious), "Screenshots do not include a visual watermark");
  assert.equal(page.context.injected, undefined);
  assert.match(page.el("shareSnapshotTime").textContent, /0:12/);
  await page.fire("shareSaveSnapshot");
  assert.equal([...page.blobs.values()].filter((blob) => blob.type === "image/png").length, 1);
  assert.ok(page.blobs.has(video.querySelector("track")!.src), "The common-engine track remains live while a capture is saved");
  assert.equal(page.document.downloads[0].download, "vidora-screenshot.png");
  assert.ok(page.document.downloads[0].href.startsWith("blob:"));
  await page.fire("shareClearSnapshot");
  assert.equal([...page.blobs.values()].filter((blob) => blob.type === "image/png").length, 0);
  assert.ok(page.blobs.has(video.querySelector("track")!.src));
  assert.equal(canvas.width, 0);
  assert.equal(page.el("shareSnapshotPreview").hidden, true);
  await page.fire("shareResetSettings");
  assert.equal(video.currentTime, 12.5);
  assert.equal(video.paused, true);
  assert.equal(video.playbackRate, 2.75);
  assert.equal(video.volume, 0.75);
  assert.equal(video.loop, true);
  assert.equal(page.el("shareCaption_font_size").value, "22");
  assert.equal(page.el("sharePage").dataset.theater, "true");
  page.el("shareCaption_font_color").value = "red; background: url(https://invalid.test)";
  await page.fire("shareCaption_font_color", "change");
  assert.equal(page.el("shareCaption_font_color").value, "#ffffff");
  canvas.tainted = true;
  await page.fire("shareSnapshot");
  assert.equal(page.el("shareSnapshotPreview").hidden, true);
  assert.match(page.el("sharePlayerMessage").textContent, /無法截圖/);
  canvas.tainted = false;
  await page.fire("shareFullscreen");
  await page.fire("shareSnapshot");
  assert.match(page.el("sharePlayerMessage").textContent, /離開全螢幕/);
  await page.fire("shareSaveSnapshot");
  assert.equal(nonProgressRequests(), requests, "Viewing, settings and screenshots never call owner or AI endpoints");
  assert.equal(server.opens(), 1);
  await page.window.dispatch("pagehide");
  assert.equal(canvas.width, 0);
  assert.equal(page.blobs.size, 0);
  assert.equal(page.timers.size, 0);
  assert.equal(page.el("shareViewingFields").disabled, true);
}
const ASK_SUGGESTIONS = {
  similar: ["可以用範例解釋這個觀念嗎？", "這個步驟有哪些細節？", "如何確認我已理解？"],
  related: ["這個觀念可以用在哪裡？", "它和其他段落有什麼關聯？", '<img src=x onerror="injected=true">這是字面文字嗎？'],
};
async function guestAskSuggestions() {
  const server = guestServer({ memory: true, aiPolicy: { enabled: true, anonymous: { configured: false }, revision: 1 } });
  server.setViewer("viewer@example.test");
  server.setAskSuggestions(ASK_SUGGESTIONS);
  const page = await guest(server);
  assert.equal(page.el("shareAskSuggestions").querySelectorAll("button").length, 4);
  assert.equal(server.askCalls(), 0, "initial questions require no AI request");
  assert.equal(page.el("shareAsk").classList.contains("has-conversation"), false);
  const history = page.el("shareAskHistory");
  const barrier = deferred();
  server.setAskBarrier(barrier);
  page.el("shareAskQuestion").value = "影片的核心觀念是什麼？";
  const submitted = page.fire("shareAskForm", "submit");
  await flush();
  assert.equal(history.querySelectorAll(".ask-typing").length, 1, "a waiting answer shows the animation");
  assert.equal(history.querySelectorAll(".ask-typing")[0].children.length, 3);
  assert.ok(!history.textContent.includes("正在搜尋"), "no placeholder text while waiting");
  barrier.resolve();
  await submitted;
  await flush();
  server.setAskBarrier(null);
  assert.equal(history.querySelectorAll(".ask-typing").length, 0, "the animation is replaced by the answer");
  assert.equal(page.el("shareAsk").classList.contains("has-conversation"), true);
  assert.equal(history.querySelectorAll("[data-question]").length, 0, "answers never offer follow-up questions");
  assert.equal(history.querySelectorAll(".ask-followups").length, 0, "server-provided suggestions are never rendered");
  assert.equal(page.context.injected, undefined);
  const reloaded = await guest(server);
  assert.equal(server.askCalls(), 1, "restoring the conversation does not call AI");
  assert.equal(reloaded.el("shareAskHistory").querySelectorAll("[data-question]").length, 0, "saved suggestions are not shown");
  assert.equal(reloaded.el("shareAskHistory").querySelectorAll(".ask-followups").length, 0);
  await reloaded.fire("shareAskClear");
  assert.equal(reloaded.el("shareAsk").classList.contains("has-conversation"), false, "clearing restores the initial questions");
  server.setAskStatus(429);
  page.el("shareAskQuestion").value = "額度不足的問題";
  await page.fire("shareAskForm", "submit");
  assert.equal(history.querySelectorAll("[data-question]").length, 0, "failed requests add no questions");
  assert.equal(history.querySelectorAll(".ask-typing").length, 0, "failed requests leave no animation behind");
  await page.window.dispatch("pagehide");
  await reloaded.window.dispatch("pagehide");
}
async function guestChapters() {
  const chapters = { enabled: true, video_id: "video-A", revision: 1, chapters: [
    { id: "intro", title: malicious, points: ["章節重點"], start_ms: 0, end_ms: 60000 },
    { id: "practice", title: "實作", points: [], start_ms: 60000, end_ms: 123000 },
  ] };
  const hidden = await guest(guestServer());
  assert.equal(hidden.el("shareChaptersButton").hidden, true, "Chapter navigation stays hidden when the video has no existing chapters");
  assert.equal(hidden.el("shareDockTabChapters").hidden, true);
  await hidden.window.dispatch("pagehide");
  for (const close of ["expired", "revoked"]) {
    const server = guestServer({ chapters, subtitles: false });
    const page = await guest(server);
    assert.equal(page.el("shareChaptersButton").hidden, false);
    await page.resize(390);
    await page.fire("shareChaptersButton");
    assert.equal(page.el("shareDock").hidden, false, "The chapter toolbar also works in overlay mode");
    assert.equal(page.el("shareChapters").hidden, false);
    assert.equal(page.el("shareChaptersButton").getAttribute("aria-expanded"), "true");
    const content = page.el("shareChaptersContent");
    assert.equal(content.querySelectorAll(".chapter-item").length, 2);
    assert.equal(content.querySelectorAll("img").length, 0);
    assert.ok(content.textContent.includes(malicious));
    assert.ok(!content.textContent.includes("編修")); assert.ok(!content.textContent.includes("生成"));
    const seek = content.querySelectorAll("button").find((button: Element) => button.dataset.chapterAction === "seek-1")!;
    await seek.dispatch("click");
    assert.equal(page.el("sharedVideo").currentTime, 60);
    assert.equal(page.el("sharedVideo").paused, false, "Chapter selection starts continuous playback");
    assert.ok(!server.requests.some((entry) => entry.url.includes("/api/") || entry.url.endsWith("/generate")), "Shared chapters never call private APIs");
    if (close === "expired") await page.advance(60001);
    else { server.setStatus(410); await page.interval(15000); }
    assert.equal(page.el("shareChaptersButton").hidden, true);
    assert.equal(page.el("shareChapters").hidden, true);
    assert.equal(content.querySelectorAll(".chapter-item").length, 0, "Loss of authorization clears chapter content");
    await seek.dispatch("click");
    assert.equal(page.el("sharedVideo").paused, true, "Even detached seek buttons respect expiry and revocation");
    await page.window.dispatch("pagehide"); await flush();
    assert.equal(page.timers.size, 0);
  }
}
async function guestAskAi() {
  const closed = guestServer();
  const closedPage = await guest(closed);
  await closedPage.fire("shareUnlockForm", "submit");
  assert.equal(closedPage.el("shareAsk").hidden, true, "Ask AI is hidden when the owner has not enabled it");
  assert.equal(closed.requests.filter((entry) => entry.url.endsWith("/ai")).length, 0);

  const server = guestServer({ aiPolicy: { enabled: true, anonymous: { configured: true, limit: 3, remaining: 2 }, revision: 4 } });
  const page = await guest(server);
  await page.fire("shareUnlockForm", "submit");
  assert.equal(page.el("shareAsk").hidden, false);
  assert.match(page.el("shareAskQuota").textContent, /剩餘 2 次/);
  assert.match(page.el("shareAskQuota").textContent, /自己的每月額度/);
  assert.equal(page.el("shareAskForm").hidden, false);

  assert.equal(page.el("shareAskIncludeFrame").disabled, true, "Models without vision keep the attachment disabled");
  assert.equal(page.el("shareAskIncludeFrame").checked, false);
  assert.equal(page.el("shareAskFrameAttachment").hidden, true,
    "Without a frame attachment the question form shows no preview");
  page.el("shareAskQuestion").value = "這段在說什麼？";
  await page.fire("shareAskForm", "submit");
  assert.equal(server.askCalls(), 1);
  const sent = server.requests.filter((entry) => entry.url.endsWith("/ai")).at(-1);
  assert.equal(sent!.payload!.question, "這段在說什麼？");
  assert.match(sent!.payload!.request_id as string, /^ask-/);
  assert.deepEqual(sent!.payload!.history, []);
  assert.equal(sent!.payload!.snapshot_time_ms, 0);
  assert.ok(!("frame_data_url" in sent!.payload!));
  assert.match(page.el("shareAskHistory").textContent, /你的問題/);
  assert.match(page.el("shareAskHistory").textContent, /回答：這段在說什麼？/);
  assert.match(page.el("shareAskQuota").textContent, /剩餘 1 次/, "The charged response refreshes the remaining anonymous allowance");
  assert.equal(page.el("shareAskSources").children.length, 1);
  assert.match(page.el("shareAskSources").textContent, /0:12/);

  await page.el("shareAskSources").querySelector("button")!.dispatch("click");
  assert.equal(page.el("sharedVideo").currentTime, 12.5, "Source timestamps seek the shared player");
  page.el("shareAskClear");
  await page.fire("shareAskClear");
  assert.equal(page.el("shareAskHistory").children.length, 0);
  assert.equal(page.el("shareAskSources").children.length, 0);
  assert.equal(server.deleteCalls(), 0, "An anonymous guest never creates or deletes server memory");

  server.setAskStatus(429);
  page.el("shareAskQuestion").value = "再問一次";
  await page.fire("shareAskForm", "submit");
  assert.match(page.el("shareAskNotice").textContent, /匿名 AI 次數已用完/);
  assert.equal(page.el("shareAskSubmit").disabled, true, "An exhausted quota stops further paid attempts");

  const stopServer = guestServer({ aiPolicy: { enabled: true, anonymous: { configured: true, limit: 5, remaining: 5 }, revision: 1 } });
  const barrier = deferred();
  stopServer.setAskBarrier(barrier);
  stopServer.setAskSuggestions(ASK_SUGGESTIONS);
  const stopPage = await guest(stopServer);
  await stopPage.fire("shareUnlockForm", "submit");
  stopPage.el("shareAskQuestion").value = "停止中的問題";
  const generating = stopPage.fire("shareAskForm", "submit");
  stopPage.el("shareAskStop");
  await stopPage.fire("shareAskStop");
  assert.equal(stopServer.stops.length, 1);
  const stopRequest = stopServer.requests.find((entry) => entry.url.endsWith("/ai"))!;
  assert.equal(stopServer.stops[0], stopRequest.payload!.request_id);
  barrier.resolve();
  await generating;
  assert.match(stopPage.el("shareAskHistory").textContent, /停止中的問題/);
  assert.ok(!stopPage.el("shareAskHistory").textContent.includes("回答：停止中的問題"));
  assert.equal(stopPage.el("shareAskHistory").querySelectorAll(".ask-followups").length, 0, "cancelled responses cannot add questions");
  assert.match(stopPage.el("shareAskNotice").textContent, /已停止生成/);
}

async function guestAskAutoContext() {
  const policy = { enabled: true, vision_available: true,
    anonymous: { configured: true, limit: 20, remaining: 20 }, revision: 1 };
  const server = guestServer({ aiPolicy: policy });
  const page = await guest(server);
  await readyVideo(page);
  const video = page.el("sharedVideo");
  assert.equal(page.el("shareAskIncludeFrame").checked, true, "Vision models attach the current frame by default");
  assert.equal(page.el("shareAskIncludeFrame").disabled, false);
  assert.equal(page.el("shareAskCapture").disabled, false, "Manual capture becomes available as soon as the video is ready");
  assert.equal(page.el("shareAskFrameAttachment").hidden, false,
    "The question form shows the frame an attached question will carry");
  assert.ok(page.el("shareAskFramePreview").canvasCommands.some(([action]: SharingCanvasValueStub[]) => action === "drawImage"),
    "The attachment preview draws the current frame");
  const canvases: Element[] = [];
  let failEncoding = false;
  const encodedFrame = (timeMs: number) => `data:image/jpeg;base64,${Buffer.from(`frame:${timeMs}`).toString("base64")}`;
  const instrumentCanvas = (canvas: Element) => {
    const originalContext = canvas.getContext.bind(canvas);
    canvas.getContext = (...args: []) => {
      const context = originalContext(...args);
      const originalDraw = context.drawImage;
      context.drawImage = (source: Element, ...dimensions: SharingCanvasValueStub[]) => {
        originalDraw(source, ...dimensions);
        canvas.frameTimeMs = source.tagName === "VIDEO" ? Math.round(source.currentTime * 1000) : source.frameTimeMs;
      };
      return context;
    };
    canvas.toDataURL = () => {
      if (failEncoding) throw new Error("Tainted canvas");
      return encodedFrame(canvas.frameTimeMs);
    };
    return canvas;
  };
  instrumentCanvas(page.el("shareSnapshotCanvas"));
  const createElement = page.document.createElement.bind(page.document);
  page.document.createElement = (tag: string) => {
    const element = createElement(tag);
    if (tag === "canvas") canvases.push(instrumentCanvas(element));
    return element;
  };
  const ask = async (question: string): Promise<SharingJsonPayloadStub> => {
    page.el("shareAskQuestion").value = question;
    await page.fire("shareAskForm", "submit");
    return server.requests.filter((entry) => entry.url.endsWith("/ai") && entry.method === "POST").at(-1)!.payload!;
  };
  for (const timeMs of [12500, 20500]) {
    video.currentTime = timeMs / 1000;
    const sent = await ask(`目前 ${timeMs} 的畫面？`);
    assert.equal(sent.snapshot_time_ms, timeMs);
    assert.equal(sent.frame_data_url, encodedFrame(timeMs), "Consecutive questions get fresh, time-aligned frames without manual captures");
    assert.equal(page.el("shareSnapshotPreview").hidden, true, "Automatic captures do not pin or open the screenshot preview");
    assert.ok(!page.el("shareAskTime").textContent.includes("固定"));
    assert.equal(page.el("shareAskIncludeFrame").checked, true);
  }
  const text = canvases[0].canvasCommands.filter(([action]: SharingCanvasValueStub[]) => action === "fillText").map((entry: SharingCanvasValueStub[]) => entry[1]);
  assert.ok(text.includes("Hello") && text.includes("你好"), "Automatic AI frames preserve current captions");
  assert.ok(!canvases[0].canvasCommands.some(([action, ...args]: SharingCanvasValueStub[]) => action === "fillText" && args.includes("#ffffff9c")),
    "Automatic AI frames do not draw a visual watermark");
  assert.doesNotMatch(page.el("shareAskHistory").textContent, /提問時間|整部逐字稿|附上影片畫面/,
    "the shared ask keeps only the frame, with no context meta line");

  video.currentTime = 30;
  await page.fire("shareAskCapture");
  video.currentTime = 42;
  await page.fire("sharedVideo", "timeupdate");
  assert.equal(page.el("shareAskTime").textContent, "固定 0:30");
  assert.equal(page.el("shareSnapshotPreview").hidden, true,
    "An Ask AI capture stays in the question form instead of below the player");
  assert.equal(page.el("shareAskFrameAttachment").hidden, false, "The pinned frame shows as the question's attachment");
  const pinned = await ask("手動固定的畫面？");
  assert.equal(pinned.snapshot_time_ms, 30000);
  assert.equal(pinned.frame_data_url, encodedFrame(30000), "A manually pinned frame keeps its original time, not the later playhead");
  await page.fire("shareClearSnapshot");
  assert.equal(page.el("shareAskTime").textContent, "0:42");
  const released = await ask("解除固定後？");
  assert.equal(released.snapshot_time_ms, 42000);
  assert.equal(released.frame_data_url, encodedFrame(42000));
  await page.fire("shareAskFrameRemove");
  assert.equal(page.el("shareAskIncludeFrame").checked, false, "Removing the frame attachment turns the attachment off");
  assert.equal(page.el("shareAskFrameAttachment").hidden, true);
  assert.equal(page.el("shareAskTime").textContent, "0:42", "A removed attachment falls back to the playhead time");

  page.el("shareAskIncludeFrame").checked = false;
  await page.fire("shareAskIncludeFrame", "change");
  video.currentTime = 50;
  const captureCount = canvases.length;
  const optedOut = await ask("只用逐字稿？");
  assert.equal(optedOut.snapshot_time_ms, 50000);
  assert.ok(!("frame_data_url" in optedOut));
  assert.equal(canvases.length, captureCount, "Opting out does not capture anything");
  assert.equal(page.el("shareAskIncludeFrame").checked, false, "A refreshed capability payload does not undo the user's opt-out");
  await page.fire("shareAskClear");
  assert.equal(page.el("shareAskIncludeFrame").checked, false, "Clearing a conversation preserves the user's image opt-out");

  page.el("shareAskIncludeFrame").checked = true;
  await page.fire("shareAskIncludeFrame", "change");
  video.currentTime = 60;
  video.seeking = true;
  const seeking = await ask("畫面還在載入仍可問逐字稿？");
  assert.ok(!("frame_data_url" in seeking));
  assert.equal(seeking.snapshot_time_ms, 60000);
  assert.match(page.el("shareAskNotice").textContent, /無法擷取.*仍使用逐字稿與時間/);
  video.seeking = false;
  failEncoding = true;
  const tainted = await ask("瀏覽器無法匯出截圖？");
  assert.ok(!("frame_data_url" in tainted));
  assert.match(page.el("shareAskNotice").textContent, /無法擷取/);
  await page.window.dispatch("pagehide"); await flush();
  assert.equal(page.el("shareSnapshotCanvas").width, 0, "Closing playback clears the pinned frame and time");
  assert.equal(page.timers.size, 0);
}

/* A guest allowed to use AI gets the whole Ask AI feature set: opt-in web
   search, rendered Markdown, seekable moments and external references. */
async function guestAskAiParity() {
  const noPolicy = guestServer({ aiPolicy: { enabled: true, anonymous: { configured: false, limit: null, remaining: null }, revision: 1 } });
  const noPage = await guest(noPolicy);
  await noPage.fire("shareUnlockForm", "submit");
  assert.equal(noPage.el("shareAskWebSearchToggle").hidden, true,
    "The search switch stays hidden when the deployment cannot search");
  assert.equal(noPage.el("shareAskWebSearch").checked, false);

  const policy = { enabled: true, anonymous: { configured: true, limit: 4, remaining: 4 }, revision: 2,
    web_search: { available: true, label: "SerpKite" } };
  const server = guestServer({ aiPolicy: policy });
  const page = await guest(server);
  await page.fire("shareUnlockForm", "submit");
  assert.equal(page.el("shareAskWebSearchToggle").hidden, false);
  assert.match(page.el("shareAskWebSearchToggle").title, /SerpKite/);
  assert.equal(page.el("shareAskWebSources").hidden, true, "No external references are shown before one arrives");

  page.el("shareAskQuestion").value = "這段在說什麼？";
  await page.fire("shareAskForm", "submit");
  const plain = server.requests.filter((entry) => entry.url.endsWith("/ai")).at(-1)!;
  assert.ok(!("google_search" in plain!.payload!), "Search stays off unless the guest asks for it");

  server.setAskAnswer([
    "# 重點",
    "",
    "這段在 0:12 提到 **粗體** 與 `const x = 1`，可以參考 [說明](https://example.test/doc)。",
    "",
    "- 第一點",
    "- 第二點",
    "",
    "> 引言",
    "",
    "```js",
    "const y = 2;",
    "```",
    "",
    "[危險連結](javascript:alert(1))",
  ].join("\n"), [
    { source_id: "web-1", title: "外部說明", url: "https://example.test/doc" },
    { source_id: "web-2", title: "惡意來源", url: "javascript:alert(1)" },
  ]);
  page.el("shareAskQuestion").value = "幫我查一下";
  page.el("shareAskWebSearch").checked = true;
  await page.fire("shareAskForm", "submit");
  const sent = server.requests.filter((entry) => entry.url.endsWith("/ai")).at(-1);
  assert.equal(sent!.payload!.google_search, true, "The guest's search choice reaches the server");

  const answer = page.el("shareAskHistory").querySelectorAll(".share-ask-rich").at(-1)!;
  assert.ok(answer, "The answer is rendered as blocks");
  assert.equal(answer.querySelector("h3")!.textContent, "重點", "A level-1 title renders below the panel heading");
  assert.equal(answer.querySelector("strong")!.textContent, "粗體");
  assert.equal(answer.querySelector("code")!.textContent, "const x = 1");
  assert.equal(answer.querySelectorAll("li").length, 2);
  assert.equal(answer.querySelector("blockquote")!.textContent, "引言");
  assert.equal(answer.querySelector("pre")!.querySelector("code")!.textContent, "const y = 2;");
  assert.equal(answer.querySelectorAll("a").length, 1, "Only an http(s) address becomes a link");
  assert.equal(answer.querySelector("a")!.href, "https://example.test/doc");
  assert.equal(answer.querySelector("a")!.rel, "noopener noreferrer");
  assert.ok(answer.textContent.includes("javascript:alert(1)"), "An unsafe address stays readable plain text");

  const moments = answer.querySelectorAll(".share-ask-timestamp");
  assert.equal(moments.length, 1);
  assert.equal(moments[0].textContent, "0:12");
  await moments[0].dispatch("click");
  assert.equal(page.el("sharedVideo").currentTime, 12, "A moment in the answer seeks the shared player");

  assert.equal(page.el("shareAskWebSources").hidden, false);
  assert.equal(page.el("shareAskWebSources").children.length, 1, "An unsafe source address is dropped");
  const link = page.el("shareAskWebSources").querySelector("a")!;
  assert.equal(link.href, "https://example.test/doc");
  assert.equal(link.textContent, "外部說明");

  page.el("shareAskClear");
  await page.fire("shareAskClear");
  assert.equal(page.el("shareAskWebSources").children.length, 0);
  assert.equal(page.el("shareAskWebSources").hidden, true);
  assert.equal(page.el("shareAskWebSearch").checked, false, "Clearing the conversation resets the search choice");
}

async function guestAnonymousMemory() {
  const policy = { enabled: true, anonymous: { configured: true, limit: 4, remaining: 3 }, revision: 1 };
  const server = guestServer({ aiPolicy: policy, guestMemory: true });
  const page = await guest(server);
  await page.fire("shareUnlockForm", "submit");
  assert.equal(page.el("shareAskMemory").textContent, "");
  assert.match(page.el("shareAskQuota").textContent, /匿名提問剩餘 3 次/,
    "an anonymous visitor still sees the link's pool quota while keeping a conversation");

  page.el("shareAskQuestion").value = "訪客的問題";
  await page.fire("shareAskForm", "submit");
  assert.equal(server.askCalls(), 1);
  assert.equal(server.messages().length, 2, "an anonymous visitor's answer is saved like a signed-in one");
  assert.equal(page.el("shareAskHistory").querySelectorAll(".chat-message").length, 2);

  await page.fire("shareAskClear");
  assert.equal(server.deleteCalls(), 1, "clearing sends the same server delete a signed-in viewer sends");
  assert.equal(server.messages().length, 0);
}

async function guestViewerMemory() {
  const policy = { enabled: true, anonymous: { configured: false, limit: null, remaining: null }, revision: 1 };
  const server = guestServer({ aiPolicy: policy, memory: true });
  server.setViewer("member@example.test");
  const page = await guest(server);
  await page.fire("shareUnlockForm", "submit");
  assert.equal(page.el("shareAskMemory").textContent, "", "the signed-in memory note is not shown");
  assert.equal(page.el("shareAskQuota").textContent, "", "the signed-in quota note is not shown");
  assert.equal(page.el("shareAskHistory").children.length, 0);

  page.el("shareAskQuestion").value = "第一個問題";
  await page.fire("shareAskForm", "submit");
  assert.equal(server.askCalls(), 1);
  assert.equal(server.messages().length, 2, "A signed-in viewer's answer is saved by the server");
  assert.equal(page.el("shareAskHistory").querySelectorAll(".chat-message").length, 2);
  assert.ok(page.el("shareAskHistory").querySelector(".chat-answer"), "The signed-in viewer sees the same answer bubble");
  assert.equal(page.el("shareAskHistory").querySelector(".chat-usage"), null, "Missing usage is not shown as a fallback notice");

  page.el("shareAskQuestion").value = "第二個問題";
  await page.fire("shareAskForm", "submit");
  const second = server.requests.filter((entry) => entry.url.endsWith("/ai")).at(-1);
  assert.deepEqual(second!.payload!.history, [
    { role: "user", content: "第一個問題" },
    { role: "assistant", content: "回答：第一個問題" },
  ], "The saved conversation is sent as context on the next question");
  assert.equal(page.el("shareAskHistory").querySelectorAll(".chat-message").length, 4);

  const reloaded = await guest(server);
  await reloaded.fire("shareUnlockForm", "submit");
  assert.equal(server.messages().length, 4);
  assert.equal(reloaded.el("shareAskHistory").querySelectorAll(".chat-message").length, 4,
    "Reopening the page restores the signed-in viewer's memory");
  assert.match(reloaded.el("shareAskHistory").textContent, /第一個問題/);
  assert.match(reloaded.el("shareAskHistory").textContent, /回答：第二個問題/);

  await reloaded.fire("shareAskClear");
  assert.equal(server.deleteCalls(), 1, "Clearing a signed-in viewer's chat deletes only their server memory");
  assert.equal(server.messages().length, 0);
  assert.equal(reloaded.el("shareAskHistory").children.length, 0);
  const empty = await guest(server);
  await empty.fire("shareUnlockForm", "submit");
  assert.equal(empty.el("shareAskHistory").children.length, 0, "Cleared memory stays cleared after reopening");
  assert.equal(empty.el("shareAskClear").disabled, true);
}

async function guestAskTokenVisibility() {
  const variants = [
    { model: { model_id: "test-model-1" }, usage: { input_tokens: 14019, output_tokens: 1089, total_tokens: 15108, cached_tokens: 8000 } },
    { usage: { total_tokens: 15108 } },
    { model: { provider: "test-provider" }, usage: { input_tokens: 0, output_tokens: 0 } },
    {},
  ];
  for (const memory of [false, true]) {
    for (const metadata of variants) {
      const policy = { enabled: true, anonymous: { configured: true, limit: 20, remaining: 20 }, revision: 1 };
      const server = guestServer({ aiPolicy: policy, memory });
      if (memory) server.setViewer("member@example.test");
      server.setAskMetadata(metadata, { transcript_status: "full", used_tokens: 6000, budget_tokens: 8000 });
      const page = await guest(server);
      await page.fire("shareUnlockForm", "submit");
      page.el("shareAskQuestion").value = "測試回答";
      await page.fire("shareAskForm", "submit");
      const verify = (current: SharingPageStub) => {
        const history = current.el("shareAskHistory");
        assert.match(history.textContent, /回答：測試回答/);
        assert.doesNotMatch(history.textContent, /提問時間|整部逐字稿|附上影片畫面/,
          "Answers show the answer, sources and model only, with no context meta line");
        assert.doesNotMatch(history.textContent, /token|用量未提供|上下文 [\d,]+ \/ [\d,]+/i);
        const model = metadata.model?.model_id || metadata.model?.provider;
        assert.equal(history.querySelector(".chat-usage")?.textContent || null, model || null,
          "Answers keep only the model label, without input/output, total, cached, or context token counts");
      };
      verify(page);
      if (memory) {
        assert.deepEqual(server.messages()[1].metadata, metadata, "Hiding usage does not remove saved metadata");
        const reloaded = await guest(server);
        await reloaded.fire("shareUnlockForm", "submit");
        verify(reloaded);
        await reloaded.window.dispatch("pagehide");
      }
      await page.window.dispatch("pagehide");
    }
  }
}

async function guestCaptionDefaultsAndPreferences() {
  const key = "vidora:share-captions:v1:share-1:video-A";
  const storage = new Map([["vidoraShareCaptionStyle", JSON.stringify({ font_size: 48 })], ["unrelated", "keep"]]);
  const caption = shareCaptionData("video-A", { font_size: 32, font_color: "#abcdef", caption_format: "ass",
    caption_mode: "auto", caption_language_override: null });
  caption.layout = { language_mode: "translated", layouts: [] };
  const server = guestServer({ caption });
  const page = await guest(server, { storage });
  const video = await readyVideo(page);
  assert.equal(page.el("shareCaptionStylePanel").children.length, 14);
  const controls = page.el("shareCaptionStylePanel").querySelectorAll("input,select");
  assert.deepEqual(controls.map((control: Element) => control.id).sort(), captionSchema.fields.map((field: SharingCaptionFieldStub) => `shareCaption_${field.key}`).sort());
  assert.equal(page.el("shareCaption_font_size").value, "32", "Old global preferences never override an owner's new defaults");
  assert.equal(page.el("shareCaptions").value, "translated", "Approved language context supplies the default when there is no explicit override");
  assert.equal(page.el("shareCaptionFormat").value, "ass");
  assert.equal(page.el("shareCaptionSource").textContent, "你好");
  assert.equal(page.el("shareCaptionNote").textContent, "", "inline ASS playback has no approximation note");
  assert.equal(page.el("shareCaptionOverlay").hidden, false);
  assert.equal(video.querySelector("track")!.track.mode, "hidden");
  Object.assign(video, { playbackRate: 1.25, volume: 0.41, muted: true, loop: true });
  const playback = () => [video.src, video.currentTime, video.paused, video.playbackRate, video.volume, video.muted, video.loop, video.loadCount];
  const before = playback();
  for (const field of captionSchema.fields) {
    const input = page.el(`shareCaption_${field.key}`);
    const value = field.type === "int" ? field.max : field.type === "bool" ? !field.default
      : field.type === "colour" ? "#123456" : field.type === "choice" ? field.choices!.at(-1)![0] : "Viewer choice";
    if (field.type === "bool") input.checked = value as boolean; else input.value = String(value);
    await page.fire(input.id, field.type === "int" ? "input" : "change");
    const expected = page.context.VidoraCaptions.normaliseValues({ [field.key]: value }, captionSchema)[field.key];
    assert.equal(field.type === "bool" ? input.checked : input.value, field.type === "bool" ? expected : String(expected), field.key);
    assert.equal(JSON.parse(storage.get(key)!)[field.key], expected, `${field.key} is a normalized viewer-only override`);
    assert.deepEqual(playback(), before, `${field.key} cannot reload or alter playback`);
  }
  for (const mode of ["none", "translated", "bilingual"]) {
    page.el("shareCaptions").value = mode as string; await page.fire("shareCaptions", "change");
    assert.equal(page.el("shareCaptions").value, mode);
    assert.equal(JSON.parse(storage.get(key)!).caption_mode, mode);
    assert.equal(page.el("shareCaptionOverlay").hidden, mode === "none");
    for (const button of page.document.querySelectorAll("[data-share-caption-mode]")) {
      assert.equal(button.getAttribute("aria-pressed"), String(button.dataset.shareCaptionMode === mode));
    }
  }
  page.el("shareCaptions").value = "none"; await page.fire("shareCaptions", "change");
  page.el("shareCaptionFormat").value = "vtt"; await page.fire("shareCaptionFormat", "change");
  assert.equal(video.querySelector("track")!.track.mode, "disabled", "none remains off when formats change");
  page.el("shareCaptions").value = "bilingual"; await page.fire("shareCaptions", "change");
  assert.equal(video.querySelector("track")!.track.mode, "showing");
  assert.equal(page.el("shareCaptionOverlay").hidden, true);
  assert.deepEqual(playback(), before);
  const permitted = new Set([...captionSchema.fields.map((field: SharingCaptionFieldStub) => field.key), "caption_mode", "caption_format"]);
  assert.ok(Object.keys(JSON.parse(storage.get(key)!)).every((field) => permitted.has(field)));
  const lastKey = "vidora:share-caption-last:v1:share-1";
  assert.ok(page.storageReads.every((entry) => entry === key || entry === lastKey || entry === "vidora.timezone"),
    "the shared page reads only its own caption preference keys");
  assert.ok(page.storageWrites.every((entry) => (entry.key === key || entry.key === lastKey)
    && !/external_token|password|challenge|cookie|Hello|你好/.test(entry.value || "")));
  assert.ok(server.requests.every((request) => !request.url.includes("/api/") && request.method !== "PUT"));
  assert.equal(caption.settings.font_size, 32, "Engine changes cannot mutate owner defaults");
  await page.fire("shareResetSettings");
  assert.deepEqual(playback(), before);
  assert.equal(page.el("shareCaption_font_size").value, "32");
  assert.equal(page.el("shareCaptions").value, "translated");
  assert.equal(page.el("shareCaptionFormat").value, "ass");
  assert.equal(storage.has(key), false);
  assert.equal(storage.get("unrelated"), "keep");
  assert.ok(storage.has("vidoraShareCaptionStyle"));
  page.el("shareCaption_font_size").value = "41"; await page.fire("shareCaption_font_size", "input");
  page.el("shareCaptions").value = "bilingual"; await page.fire("shareCaptions", "change");
  page.el("shareCaptionFormat").value = "vtt"; await page.fire("shareCaptionFormat", "change");
  await page.window.dispatch("pagehide");
  caption.settings.font_size = 29; caption.settings.font_color = "#00ff00";
  const reopened = await guest(server, { storage });
  assert.equal(reopened.el("shareCaption_font_size").value, "41");
  assert.equal(reopened.el("shareCaption_font_color").value, "#00ff00", "Untouched fields inherit current, not cached, owner defaults");
  assert.equal(reopened.el("shareCaptions").value, "bilingual");
  assert.equal(reopened.el("shareCaptionFormat").value, "vtt");
  await reopened.fire("shareResetSettings");
  assert.equal(reopened.el("shareCaption_font_size").value, "29");
  await reopened.window.dispatch("pagehide");
  assert.equal(reopened.blobs.size, 0);
  assert.equal(reopened.styleSheet.cssRules.length, 0);
  for (const [legacyMode, expected] of [["original", "bilingual"], ["auto", "translated"]]) {
    const legacyStorage = new Map([[key, JSON.stringify({ caption_mode: legacyMode })]]);
    const legacy = await guest(server, { storage: legacyStorage });
    assert.equal(legacy.el("shareCaptions").value, expected);
    const selected = legacy.document.querySelectorAll("[data-share-caption-mode]")
      .filter((button: Element) => button.getAttribute("aria-pressed") === "true");
    assert.equal(selected.length, 1, "legacy preferences still select exactly one supported button");
    assert.equal(selected[0].dataset.shareCaptionMode, expected);
    legacy.el("shareCaption_font_size").value = "34"; await legacy.fire("shareCaption_font_size", "input");
    assert.equal(JSON.parse(legacyStorage.get(key)!).caption_mode, expected, "old modes are normalized when saving");
    await legacy.window.dispatch("pagehide");
  }
  for (const raw of ["invalid json", "null", "[]", '{"font_size":99999,"font_color":"not-a-color","segments":["private"],"password":"discard"}']) {
    const stored = new Map([[key, raw]]);
    const malformed = await guest(server, { storage: stored });
    assert.equal(malformed.el("shareCaption_font_size").value, raw.includes("99999") ? "48" : "29");
    malformed.el("shareCaption_bold").checked = true; await malformed.fire("shareCaption_bold", "change");
    assert.ok(Object.keys(JSON.parse(stored.get(key)!)).every((field) => permitted.has(field)));
    await malformed.window.dispatch("pagehide");
  }
  const scoped = new Map([[key, JSON.stringify({ font_size: 47 })]]);
  const anotherShare = { ...caption, preference_scope: { share_id: "another-share", video_id: "video-A" } };
  const isolated = await guest(guestServer({ caption: anotherShare }), { storage: scoped });
  assert.equal(isolated.el("shareCaption_font_size").value, "29", "Preferences from another share of the same video never apply");
  isolated.el("shareCaption_font_size").value = "33"; await isolated.fire("shareCaption_font_size", "input");
  assert.equal(JSON.parse(scoped.get(key)!).font_size, 47);
  assert.equal(JSON.parse(scoped.get("vidora:share-captions:v1:another-share:video-A")!).font_size, 33);
  await isolated.window.dispatch("pagehide");
  const blocked = await guest(server, { blockedStorage: true });
  blocked.el("shareCaption_font_size").value = "36"; await blocked.fire("shareCaption_font_size", "input");
  assert.equal(blocked.el("shareCaption_font_size").value, "36");
  await blocked.window.dispatch("pagehide");
  await blocked.window.dispatch("pageshow", { persisted: true }); await flush();
  assert.equal(blocked.el("shareCaption_font_size").value, "36", "Blocked storage retains caption overrides in this page's memory");
  await blocked.fire("shareResetSettings");
  assert.equal(blocked.el("shareCaption_font_size").value, "29");
  await blocked.window.dispatch("pagehide");
  const unsafeScope = { ...caption, preference_scope: { share_id: "not/a/safe/scope", video_id: "video-A" } };
  const ephemeral = await guest(guestServer({ caption: unsafeScope }));
  ephemeral.el("shareCaption_font_size").value = "36"; await ephemeral.fire("shareCaption_font_size", "input");
  assert.equal(ephemeral.storageReads.filter((key) => key !== "vidora.timezone").length, 0); assert.equal(ephemeral.storageWrites.length, 0);
  await ephemeral.window.dispatch("pagehide");
}
async function guestCaptionPresentationAndCaptures() {
  // Two-line pages, so both approved lines of the cue show together.
  const caption = shareCaptionData("video-A", { caption_format: "ass", max_lines: 2, secondary_max_lines: 2 });
  caption.segments[0].source_text = "A: literal  source";
  caption.segments[0].translated_text = "B: 字面  翻譯";
  caption.layout = { language_mode: "bilingual", layouts: [{ cue_id: 1, ordinal: 0,
    source: { raw_lines: ["A: literal", "  source"] }, translated: { raw_lines: ["B: 字面", "  翻譯"] } }] };
  const page = await guest(guestServer({ caption }));
  const video = await readyVideo(page);
  Object.assign(video, { playbackRate: 1.25, volume: 0.41 });
  const before = [video.src, video.currentTime, video.paused, video.playbackRate, video.volume, video.loadCount];
  const track = video.querySelector("track")!;
  assert.equal(track.track.mode, "hidden");
  assert.deepEqual(page.el("shareCaptionSource").children.map((line: Element) => line.textContent), ["A: literal", "  source"]);
  const defaults = page.context.VidoraCaptions.normaliseValues({}, captionSchema);
  assert.equal(page.el("shareCaption_font_size").value, String(defaults.font_size));
  assert.equal(page.el("shareCaption_secondary_font_size").value, String(defaults.secondary_font_size));
  const capture = async () => {
    const canvas = page.el("shareSnapshotCanvas"); canvas.canvasCommands = [];
    await page.fire("shareSnapshot");
    assert.equal(page.el("shareSnapshotPreview").hidden, false);
    return canvas.canvasCommands.filter(([action]: SharingCanvasValueStub[]) => action === "fillText").map((entry: SharingCanvasValueStub[]) => entry[1]);
  };
  assert.deepEqual(await capture(), ["B: 字面", "  翻譯", "A: literal", "  source"]);
  page.el("shareCaption_font_color").value = "#ff0000"; await page.fire("shareCaption_font_color", "change");
  page.el("shareCaption_font_size").value = "36"; await page.fire("shareCaption_font_size", "input");
  page.el("shareCaption_secondary_color").value = "#0000ff"; await page.fire("shareCaption_secondary_color", "change");
  page.el("shareCaption_secondary_font_size").value = "12"; await page.fire("shareCaption_secondary_font_size", "input");
  assert.deepEqual(await capture(), ["B: 字面", "  翻譯", "A: literal", "  source"]);
  const paintedRows = page.el("shareSnapshotCanvas").canvasCommands.filter(([action]: SharingCanvasValueStub[]) => action === "fillText");
  assert.ok(paintedRows.slice(0, 2).every((row) => row.at(-2) === "#ff0000"), "Chinese captions use the primary color");
  assert.ok(paintedRows.slice(2).every((row) => row.at(-2) === "#0000ff"), "English captions use the independent secondary color");
  const paintedSize = (row: SharingCanvasValueStub[]) => Number(/([\d.]+)px/.exec(String(row.at(-1)))?.[1]);
  assert.ok(paintedSize(paintedRows[0]) > paintedSize(paintedRows[2]), "The screenshot uses each language's independent font size");
  const checkSnapshotStack = async (alignment: string) => {
    for (const [key, value] of [["font_size", "22"], ["secondary_font_size", "18"], ["caption_alignment", alignment],
      ["secondary_caption_alignment", alignment], ["margin_v", "55"], ["secondary_margin_v", "85"]]) {
      page.el(`shareCaption_${key}`).value = value;
      await page.fire(`shareCaption_${key}`, "change");
    }
    await capture();
    const rows = page.el("shareSnapshotCanvas").canvasCommands.filter(([action]: SharingCanvasValueStub[]) => action === "fillText");
    const main = rows.slice(0, 2);
    const secondary = rows.slice(2);
    const mainBottom = Number(main[1][3]) + paintedSize(main[1]) * 1.45;
    assert.ok(mainBottom <= Number(secondary[0][3]) + 0.01,
      `Snapshot subtitles overlap at alignment ${alignment}: ${mainBottom} > ${Number(secondary[0][3])}`);
  };
  for (const alignment of ["2", "8", "5"]) await checkSnapshotStack(alignment);
  page.el("shareCaptions").value = "translated"; await page.fire("shareCaptions", "change");
  assert.deepEqual(await capture(), ["B: 字面", "  翻譯"]);
  page.el("shareCaptions").value = "bilingual"; await page.fire("shareCaptions", "change");
  assert.deepEqual(await capture(), ["B: 字面", "  翻譯", "A: literal", "  source"]);
  page.el("shareCaptions").value = "none"; await page.fire("shareCaptions", "change");
  assert.deepEqual(await capture(), []);
  page.el("shareCaptionFormat").value = "vtt"; await page.fire("shareCaptionFormat", "change");
  for (const [mode, expected] of [["none", []], ["translated", ["B: 字面", "  翻譯"]],
    ["bilingual", ["B: 字面", "  翻譯", "A: literal", "  source"]]]) {
    page.el("shareCaptions").value = mode as string; await page.fire("shareCaptions", "change");
    assert.deepEqual(await capture(), expected, `VTT capture follows the common ${mode} selection`);
  }
  page.el("shareCaptionFormat").value = "ass"; await page.fire("shareCaptionFormat", "change");
  page.el("shareCaptions").value = "bilingual"; await page.fire("shareCaptions", "change");
  await track.dispatch("load");
  const payload = await page.blobs.get(track.src)!.text();
  assert.ok(payload!.includes("A: literal\n  source") && payload!.includes("B: 字面\n  翻譯"));
  await video.requestFullscreen();
  assert.equal(page.document.fullscreenElement, video);
  assert.equal(track.track.mode, "showing");
  assert.equal(page.el("shareCaptionOverlay").hidden, true);
  assert.match(page.el("shareCaptionNote").textContent, /原生.*WebVTT.*備援/);
  await page.document.exitFullscreen();
  assert.equal(track.track.mode, "hidden"); assert.equal(page.el("shareCaptionOverlay").hidden, false);
  await video.dispatch("webkitbeginfullscreen");
  assert.equal(track.track.mode, "showing"); assert.equal(page.el("shareCaptionOverlay").hidden, true);
  await video.dispatch("webkitendfullscreen");
  assert.equal(track.track.mode, "hidden"); assert.equal(page.el("shareCaptionOverlay").hidden, false);
  await page.fire("shareFullscreen");
  assert.equal(page.document.fullscreenElement, page.el("sharePlayerWrap"));
  assert.equal(page.el("shareCaptionOverlay").parentElement, page.document.fullscreenElement);
  assert.equal(page.el("shareCaptionOverlay").hidden, false); assert.equal(track.track.mode, "hidden");
  assert.deepEqual([video.src, video.currentTime, video.paused, video.playbackRate, video.volume, video.loadCount], before);
  const oldListeners = listenerCount(video);
  await page.window.dispatch("pagehide");
  assert.ok(listenerCount(video) < oldListeners); assert.equal(listenerCount(track), 0);
  assert.equal(page.blobs.size, 0); assert.equal(page.styleSheet.cssRules.length, 0);
  assert.ok(page.observers.every((observer) => observer.disconnected));
  await track.dispatch("load"); await video.dispatch("webkitbeginfullscreen");
  assert.equal(page.el("shareCaptionOverlay").hidden, true); assert.equal(track.src, "");

  const unmarked = await guest(guestServer({ caption })); const unmarkedVideo = await readyVideo(unmarked);
  assert.equal(unmarked.document.getElementById("shareWatermark"), null);
  await unmarkedVideo.requestFullscreen();
  assert.equal(unmarked.document.fullscreenElement, unmarkedVideo, "Native video fullscreen is available without a watermark overlay");
  await unmarked.document.exitFullscreen();
  assert.equal(unmarked.el("shareCaptionOverlay").hidden, false);
  await unmarked.window.dispatch("pagehide");

  const independent = shareCaptionData("video-A", { caption_format: "ass" });
  independent.layout = caption.layout;
  independent.segments[0].end_ms = 20000;
  independent.segments.push({ id: 2, ordinal: 1, start_ms: 40000, end_ms: 90000, source_text: "Later source", translated_text: "後段" });
  independent.translation_cues = [{ id: 21, ordinal: 0, start_ms: 0, end_ms: 10000, text: "獨立譯文一" },
    { id: 22, ordinal: 1, start_ms: 15000, end_ms: 30000, text: "獨立譯文二" }];
  const gaps = await guest(guestServer({ caption: independent })); const gapVideo = await readyVideo(gaps);
  assert.equal(gaps.el("shareCaptionTranslation").textContent, "（尚未翻譯）", "Independent cue gaps must not reuse per-segment or approved translations");
  await gaps.fire("shareSnapshot");
  assert.ok(gaps.el("shareSnapshotCanvas").canvasCommands.some(([action, text]: SharingCanvasValueStub[]) => action === "fillText" && text === "（尚未翻譯）"));
  gapVideo.currentTime = 24; await gaps.fire("sharedVideo", "timeupdate");
  assert.equal(gaps.el("shareCaptionSource").hidden, true);
  assert.equal(gaps.el("shareCaptionTranslation").textContent, "獨立譯文二", "Translations remain visible independently after the source cue ends");
  gaps.el("shareCaptions").value = "translated"; await gaps.fire("shareCaptions", "change");
  assert.equal(gaps.el("shareCaptionSource").textContent, "獨立譯文二");
  await gaps.window.dispatch("pagehide");

  const long = shareCaptionData("video-A", { caption_format: "ass", caption_mode: "original", caption_language_override: "original" });
  long.segments[0].source_text = "Beginning " + "long source paragraph with many words. ".repeat(25) + "Ending";
  const paged = await guest(guestServer({ caption: long })); const pagedVideo = await readyVideo(paged);
  assert.equal(paged.el("shareCaptions").value, "bilingual", "an owner's original-only default becomes bilingual for playback");
  assert.equal(paged.el("shareModeBilingual").getAttribute("aria-pressed"), "true");
  const firstPage = paged.el("shareCaptionSource").textContent;
  pagedVideo.currentTime = 89; await paged.fire("sharedVideo", "timeupdate");
  const currentPage = paged.el("shareCaptionSource").textContent;
  assert.notEqual(currentPage, firstPage); assert.ok(currentPage.length < long.segments[0].source_text.length);
  await paged.fire("shareSnapshot");
  const drawn = paged.el("shareSnapshotCanvas").canvasCommands.filter(([action]: SharingCanvasValueStub[]) => action === "fillText").map((entry: SharingCanvasValueStub[]) => entry[1]);
  assert.equal(drawn.join("\n"), `${paged.el("shareCaptionTranslation").textContent}\n${currentPage}`,
    "ASS captures the visible bilingual engine page, not all pages or stale native cues");
  await paged.window.dispatch("pagehide");
}
async function guestSnapshotAuthorization() {
  const server = guestServer();
  const page = await guest(server);
  const video = await readyVideo(page);
  const oldTrack = video.querySelector("track")!;
  Object.assign(video, { videoWidth: 3840, videoHeight: 2160 });
  await page.fire("shareSnapshot");
  const canvas = page.el("shareSnapshotCanvas");
  assert.equal(canvas.width, 1920);
  assert.equal(canvas.height, 1080);
  canvas.deferBlob = true;
  await page.fire("shareSaveSnapshot");
  const oldCallback = canvas.blobCallback;
  await page.fire("shareSnapshot");
  oldCallback({ type: "image/png" });
  assert.equal([...page.blobs.values()].filter((blob) => blob.type === "image/png").length, 0, "Replacing a snapshot invalidates pending downloads");
  assert.ok(page.blobs.has(oldTrack.src));
  await page.fire("shareSaveSnapshot");
  server.setStatus(410);
  await page.interval(15000);
  canvas.blobCallback({ type: "image/png" });
  assert.equal(page.document.downloads.length, 0);
  assert.equal(page.blobs.size, 0);
  assert.equal(canvas.width, 0);
  assert.equal(page.el("shareSnapshotPreview").hidden, true);
  assert.equal(page.el("shareViewingFields").disabled, true);
  page.el("shareSpeed").value = "3";
  await page.fire("shareSpeed", "change");
  await page.fire("shareSnapshot");
  await page.fire("shareSaveSnapshot");
  assert.equal(page.el("sharedVideo").playbackRate, 1);
  assert.equal(canvas.width, 0);
  assert.equal(page.document.downloads.length, 0);
  assert.equal(page.timers.size, 0);
  await oldTrack.dispatch("load");
  assert.equal(page.el("shareCaptions").value, "none", "Late subtitle loads cannot restore a revoked player");
  const expiring = await guest(guestServer({ expiry: 2000 }));
  await readyVideo(expiring);
  await expiring.fire("shareSnapshot");
  const expiringCanvas = expiring.el("shareSnapshotCanvas");
  expiringCanvas.deferBlob = true;
  await expiring.fire("shareSaveSnapshot");
  await expiring.advance(2500);
  expiringCanvas.blobCallback({ type: "image/png" });
  assert.equal(expiringCanvas.width, 0);
  assert.equal(expiring.blobs.size, 0);
  assert.equal(expiring.document.downloads.length, 0);
  assert.equal(expiring.timers.size, 0);
  assert.equal(expiring.el("shareViewingFields").disabled, true);
  const withoutCaptions = await guest(guestServer({ subtitles: false }));
  await readyVideo(withoutCaptions);
  assert.equal(withoutCaptions.el("shareCaptions").disabled, true);
  assert.equal(withoutCaptions.el("shareCaptionFields").disabled, true);
  for (const id of ["shareCaptionModeLabel", "shareCaptionFormatLabel", "shareCaptionFields", "shareCaptionOverlay"]) {
    assert.equal(withoutCaptions.el(id).hidden, true);
  }
  assert.equal(withoutCaptions.el("shareCaptionStylePanel").children.length, 0);
  assert.equal(withoutCaptions.storageReads.filter((key) => key !== "vidora.timezone").length + withoutCaptions.storageWrites.length, 0);
  assert.equal(withoutCaptions.el("sharedVideo").textTracks.length, 0);
  await withoutCaptions.document.dispatch("keydown", { key: "C", target: withoutCaptions.el("sharedVideo") });
  assert.equal(withoutCaptions.el("shareCaptions").value, "none");
  await withoutCaptions.fire("shareSnapshot");
  assert.equal(withoutCaptions.document.getElementById("shareWatermark"), null);
  assert.ok(withoutCaptions.el("shareSnapshotCanvas").canvasCommands.every(([action]: SharingCanvasValueStub[]) => action !== "fillText"));
  await withoutCaptions.window.dispatch("pagehide");
}
async function guestAuthorization() {
  for (const status of [401, 403, 404, 410]) {
    const server = guestServer();
    const page = await guest(server);
    const tracks = page.el("sharedVideo").querySelectorAll("track");
    server.setStatus(status);
    await page.interval(15000);
    assert.equal(page.el("sharedVideo").src, "", `HTTP ${status} clears the source`);
    assert.equal(page.el("sharedVideo").paused, true);
    assert.equal(page.el("sharedVideo").querySelectorAll("track").length, 0);
    assert.ok(tracks.every((track: Element) => track.src === "" && track.track.mode === "disabled"));
    assert.equal(page.document.getElementById("shareWatermark"), null);
    assert.equal(page.el("sharePlayback").hidden, true);
    assert.equal(page.timers.size, 0, `HTTP ${status} clears all timers`);
    assert.equal(page.blobs.size, 0); assert.equal(page.styleSheet.cssRules.length, 0);
    assert.ok(page.observers.every((observer) => observer.disconnected));
    assert.ok(tracks.every((track: Element) => listenerCount(track) === 0));
    assert.equal(page.el("shareCaptionSource").textContent, "");
    assert.equal(page.el("shareCaptionTranslation").textContent, "");
    assert.match(page.el("shareError").textContent, new RegExp(String(status)));
  }
  const expiryServer = guestServer({ expiry: 5000 });
  const expiring = await guest(expiryServer);
  await expiring.advance(5000);
  assert.equal(expiring.el("sharedVideo").src, "");
  assert.equal(expiring.timers.size, 0);
  assert.match(expiring.el("shareError").textContent, /期限已到/);
  assert.equal(expiryServer.requests.filter((entry) => entry.url.endsWith("/status")).length, 0);
  const noExpiry = await guest(guestServer({ expiry: null }));
  await noExpiry.window.dispatch("pagehide");
  assert.equal(noExpiry.timers.size, 0);

  const leavingServer = guestServer({ email: true });
  const leaving = await guest(leavingServer);
  leaving.el("shareGuestPassword").value = "private password";
  await leaving.window.dispatch("pagehide");
  await leaving.fire("shareGoogleLogin");
  assert.equal(leaving.timers.size, 0, "pagehide cancels all timers before leaving the share");
  assert.equal(leaving.window.location.href, undefined, "an inactive sharing page cannot navigate to verification");
  assert.equal(leaving.el("shareGuestPassword").value, "");
  assert.equal(leavingServer.requests.filter((entry) => entry.url.endsWith("/google")).length, 0);
  assert.equal(leaving.el("sharedVideo").src, "");
}

async function folderManagerLifecycle() {
  const folder = { id: "folder-A", name: malicious };
  const videos = [{ id: "a", title: "A", has_media: true }, { id: "b", title: malicious, has_media: true }, { id: "c", title: "No media", has_media: false }];
  let shares = [row("folder-link", { video_ids: ["a"] })];
  let createCount = 0;
  const updates: SharingJsonPayloadStub[] = [];
  const page = manager(async (path: string, options: SharingRequestOptionsStub) => {
    if (path.startsWith("/api/videos?")) {
      const offset = Number(new URL(path, origin).searchParams.get("offset"));
      return { videos: videos.slice(offset, offset + 1), total: videos.length };
    }
    assert.ok(path.startsWith("/api/folders/folder-A/shares"));
    if (options.method === "POST") {
      const payload = JSON.parse(options.body!) as SharingJsonPayloadStub;
      assert.deepEqual(payload!.video_ids, createCount === 0 ? [] : ["b"]);
      shares.unshift(row(createCount++ === 0 ? "empty-folder-link" : "new-folder-link", { video_ids: payload!.video_ids }));
      return { share: shares[0] };
    }
    if (options.method === "PUT") {
      const payload = JSON.parse(options.body!) as SharingJsonPayloadStub;
      updates.push(payload);
      shares = shares.map((share) => path.endsWith(share.id) ? { ...share, video_ids: payload!.video_ids } : share);
      return { share: shares[0] };
    }
    if (options.method === "DELETE") { shares = shares.filter((share) => !path.endsWith(share.id)); return {}; }
    return { sharing_enabled: true, email_available: true, shares: shares.map((share) => ({ ...share })) };
  }, folder);
  await page.el("shareFolderButton").click();
  assert.equal(page.el("shareManagerVideo").textContent, malicious);
  const picker = page.el("shareFolderVideos");
  const pickerList = () => picker.querySelector(".folder-share-video-list")!;
  const pickerInputs = () => pickerList().querySelectorAll("input");
  const pickerCount = () => picker.querySelector(".folder-share-selection-count")!.textContent;
  const pickerSearch = () => picker.querySelector(".folder-share-search")!;
  const pickerSelectAll = () => picker.querySelector(".folder-share-select-all-input")!;
  assert.equal(pickerInputs().length, 2, "all pages loaded, non-playable videos excluded");
  assert.ok(pickerInputs().every((input: Element) => !input.checked), "nothing implicitly shared");
  assert.equal(pickerCount(), "已選取 0 / 2 部影片");
  assert.equal(pickerSelectAll().indeterminate, false);
  assert.equal(picker.querySelector(".folder-share-clear")!.disabled, true);
  pickerInputs()[0].checked = true;
  await pickerInputs()[0].dispatch("change");
  assert.equal(pickerCount(), "已選取 1 / 2 部影片");
  assert.equal(pickerSelectAll().indeterminate, true, "partial selection shows an indeterminate master checkbox");
  const secondTitle = pickerInputs()[1].closest("li")!.querySelector(".folder-share-video-title")!.textContent;
  pickerSearch().value = secondTitle.slice(0, 2);
  await pickerSearch().dispatch("input");
  assert.equal(pickerInputs().filter((input: Element) => !input.closest("li")!.hidden).length, 1, "search narrows the visible rows");
  assert.equal(pickerInputs()[0].checked, true, "filtering keeps selections that scroll out of view");
  await pickerSearch().dispatch("input");
  pickerSelectAll().checked = true;
  await pickerSelectAll().dispatch("change");
  assert.equal(pickerCount(), "已選取 2 / 2 部影片（搜尋中顯示 1 部）", "select-all only affects visible rows");
  assert.equal(pickerInputs()[0].checked, true);
  pickerSearch().value = "";
  await pickerSearch().dispatch("input");
  assert.equal(pickerInputs().filter((input: Element) => !input.closest("li")!.hidden).length, 2);
  await picker.querySelector(".folder-share-clear")!.dispatch("click");
  assert.equal(pickerCount(), "已選取 0 / 2 部影片");
  assert.ok(pickerInputs().every((input: Element) => !input.checked), "clear empties every selection");
  assert.equal(pickerSelectAll().checked, false);
  await page.el("shareCreateForm").dispatch("submit");
  assert.equal(page.el("shareManagerError").textContent, "");
  assert.deepEqual(page.requests.find((request) => request.method === "POST")!.payload!.video_ids, [], "empty folder link can be created");
  assert.equal(page.requests.find((request) => request.method === "POST")!.payload!.expires_at, null, "a blank expiry keeps the link valid until revoked");
  pickerInputs()[1].checked = true;
  await pickerInputs()[1].dispatch("change");
  await page.el("shareCreateForm").dispatch("submit");
  assert.equal(page.el("shareLinkList").querySelectorAll("article").length, 3);
  let editor = page.el("shareLinkList").querySelectorAll(".folder-share-editor")[2];
  const editorInputs = () => editor.querySelector(".folder-share-video-list")!.querySelectorAll("input");
  assert.equal(editorInputs()[0].checked, true);
  assert.equal(editorInputs()[1].checked, false);
  editorInputs()[0].checked = false;
  editorInputs()[1].checked = true;
  await clickByText(editor, "儲存影片選取（不寄送通知）");
  assert.deepEqual(updates[0], { video_ids: ["b"], expected_revision: 0 });
  assert.ok(page.el("shareManagerStatus").textContent.includes("未寄信"));
  editor = page.el("shareLinkList").querySelectorAll(".folder-share-editor")[2];
  editorInputs().forEach((input: Element) => { input.checked = false; });
  const originalPath = shares.find((share) => share.id === "folder-link")!.path;
  await clickByText(editor, "儲存影片選取（不寄送通知）");
  assert.deepEqual(updates[1], { video_ids: [], expected_revision: 0 }, "all videos can be removed without revoking the link");
  assert.equal(shares.find((share) => share.id === "folder-link")!.path, originalPath);
  editor = page.el("shareLinkList").querySelectorAll(".folder-share-editor")[2];
  assert.ok(editorInputs().every((input: Element) => !input.checked));
  editorInputs()[0].checked = true;
  await clickByText(editor, "儲存影片選取（不寄送通知）");
  assert.deepEqual(updates[2], { video_ids: ["a"], expected_revision: 0 }, "the same empty link can share videos again");
  assert.equal(shares.find((share) => share.id === "folder-link")!.path, originalPath);
  await page.el("shareManagerClose").click();
  await page.el("shareFolderButton").click();
  const urls = page.el("shareLinkList").querySelectorAll("input").filter((input: Element) => input.readOnly);
  assert.equal(urls.length, 3, "multiple permanent links redisplay on reopen");
  assert.ok(urls.every((input: Element) => input.value.startsWith(origin + "/s/")));
  const card = page.el("shareLinkList").querySelectorAll("article")[0];
  await clickByText(card, "取消分享");
  await clickByText(card, "確定取消");
  assert.ok(page.requests.some((request) => request.method === "DELETE"));
  folder.id = "different-folder";
  await page.el("shareRefreshButton").click();
  assert.equal(page.el("shareManagerDialog").open, false, "folder identity changes invalidate stale actions");
}

async function changeNotificationLifecycle() {
  let sends = 0;
  let fail = false;
  const share = row("changes-link", { video_ids: [], changes: { added: 1, removed: 1, revision: 42 },
    change_history: [{ id: 41, action: "removed", title: malicious, created_at: new Date(initialTime).toISOString() },
      { id: 42, action: "added", title: "Synthetic", created_at: new Date(initialTime).toISOString() }] });
  const page = manager(async (path: string, options: SharingRequestOptionsStub) => {
    if (path.startsWith("/api/videos?")) return { videos: [], total: 0 };
    if (options.method === "PUT") {
      sends += 1;
      const payload = JSON.parse(options.body!) as SharingJsonPayloadStub;
      assert.deepEqual(payload, { notification: { change_ids: [41], recipients: ["viewer@example.test"] } });
      if (fail) throw new Error("Synthetic response lost");
      return { content_saved: true, deliveries: [{ change_id: 41, recipient: "viewer@example.test", status: "unknown" }] };
    }
    return { sharing_enabled: true, email_available: true, shares: [share] };
  }, { id: "folder-A", name: "Synthetic" });
  await page.el("shareFolderButton").click();
  const history = () => page.el("shareLinkList").querySelectorAll("details").find((entry: Element) => entry.textContent.includes("分享內容變更與自選通知"))!;
  await clickByText(history(), "寄送所選變更通知");
  assert.equal(sends, 0, "no implicit recipients or selected changes");
  const choose = () => {
    history().querySelectorAll("input").find((input: Element) => input.type === "checkbox")!.checked = true;
    history().querySelectorAll("input").find((input: Element) => input.type === "text")!.value = "viewer@example.test";
  };
  choose();
  await clickByText(history(), "寄送所選變更通知");
  assert.equal(sends, 1);
  assert.ok(page.el("shareManagerStatus").textContent.includes("內容已保留"));
  assert.ok(page.el("shareManagerStatus").textContent.includes("結果不明"));
  assert.equal(history().querySelectorAll("img").length, 0, "history titles are text-only");
  fail = true;
  choose();
  await clickByText(history(), "寄送所選變更通知");
  assert.ok(page.el("shareManagerError").textContent.includes("分享內容不受影響"));
}

async function guestFolderLifecycle() {
  let opens = 0;
  let revoked = false;
  let removeResumeOnView = false;
  const requests: SharingGuestRequestStub[] = [];
  const storage = new Map();
  const captionFor = (id: string) => {
    const data = shareCaptionData(id, { font_size: id === "second" ? 31 : 27, caption_format: "ass" });
    data.preference_scope.share_id = "folder-share";
    return data;
  };
  let videos = [{ id: "first", title: malicious }, { id: "second", title: "Second" }];
  const expiry = new Date(initialTime + 60000).toISOString();
  const ai = () => ({
    enabled: true,
    anonymous: { configured: true, limit: 1, remaining: 1 },
    web_search: { available: false },
    memory: { enabled: false, authenticated: false, scope: "anonymous" },
  });
  const folder = () => ({ title: malicious, videos, expires_at: expiry, ai: ai(),
    changes: { revision: 42, added: 2, removed: 1, changed_at: new Date(initialTime).toISOString() } });
  const server = { async fetch(url: string, options: SharingRequestOptionsStub) {
    requests.push({ url, ...options });
    if (url.endsWith("/viewer")) return response({ authenticated: false, email: "" });
    if (url.endsWith("/info")) return response({ password_required: false, email_required: false });
    if (url.endsWith("/open")) { opens += 1; return response({ folder: folder() }); }
    if (revoked) return response({ error: "影片已移出分享" }, 410);
    if (url.endsWith("/videos")) return response({ folder: folder() });
    if (url.endsWith("/status")) return response({ active: true, expires_at: expiry });
    if (url.endsWith("/progress")) return options.method === "POST" ? response({ saved: true }) : response({ position_ms: null });
    const id = url.split("/").at(-1)!;
    if (removeResumeOnView && id === "first") {
      videos = videos.filter((item) => item.id !== id);
      return response({ error: "影片已移出分享" }, 410);
    }
    return response({ view: { title: id, media_url: `/s/external_token/videos/${id}/media`, caption_tracks: [], captions: captionFor(id),
      chapters: id === "second" ? { enabled: true, video_id: id, chapters: [{ id: "shared-chapter", title: "小節 second", points: [], start_ms: 0, end_ms: 120000 }] } : { enabled: false }, ai: ai(), expires_at: expiry } });
  } };
  const page = await guest(server, { storage });
  assert.equal(page.el("shareFolder").hidden, false);
  assert.equal(page.el("sharePlayback").hidden, true);
  assert.equal(page.el("shareWorkspaceToolbar").hidden, true, "Folder tools wait for a selected authorized video");
  assert.equal(page.el("shareViewingFields").disabled, true);
  await page.resize(390);
  assert.equal(page.document.body.classList.contains("library-open"), true, "A folder without a selected video starts with its mobile drawer open");
  assert.equal(page.el("shareAsk").hidden, true, "Ask AI waits for a selected folder video");
  assert.equal(page.el("shareFolderTitle").children.length, 0, "folder titles are rendered as text");
  assert.equal(page.document.getElementById("shareFolderChanges"), null,
    "the viewer list no longer announces share change summaries");
  assert.ok(!page.document.root.textContent.includes("分享內容曾變更"),
    "share change counts stay out of the viewer-facing pages");
  assert.equal(page.el("shareFolderVideos").querySelectorAll("button").length, 2);
  await page.el("shareFolderVideos").querySelectorAll("button")[1].dispatch("click");
  await flush();
  assert.equal(page.el("shareAsk").hidden, false, "Ask AI appears with the selected folder video");
  assert.equal(page.document.body.classList.contains("library-open"), false, "Selecting a folder video closes the mobile drawer");
  assert.equal(page.el("shareFolder").inert, true);
  assert.equal(page.el("shareWorkspaceToolbar").hidden, false);
  await page.resize(1280);
  assert.equal(page.el("sharedVideo").src, `${origin}/s/external_token/videos/second/media`);
  assert.equal(page.window.location.search, "", "a video payload alone does not update the address bar");
  assert.equal(page.el("shareChaptersButton").hidden, false);
  assert.ok(page.el("shareChaptersContent").textContent.includes("小節 second"));
  const video = page.el("sharedVideo");
  Object.assign(video, { currentSrc: video.src, readyState: 1 });
  await page.fire("sharedVideo", "loadedmetadata");
  assert.equal(page.window.location.search, "", "metadata alone does not update the address bar");
  await readyVideo(page);
  assert.equal(page.window.location.search, "?resume=second");
  assert.equal(page.el("sharePlayerWrap").querySelector(".player-current-chapter")!.textContent, "小節 second");
  assert.equal(page.el("sharePlayerWrap").querySelector(".player-seek")!.disabled, false);
  assert.equal(page.el("sharedVideo").controls, false, "Shared playback uses the same chapter-aware controls");
  assert.equal(page.el("shareCaption_font_size").value, "31");
  page.el("shareCaption_font_size").value = "35"; await page.fire("shareCaption_font_size", "input");
  page.el("shareCaptions").value = "translated"; await page.fire("shareCaptions", "change");
  assert.deepEqual(JSON.parse(storage.get("vidora:share-captions:v1:folder-share:second")), { font_size: 35, caption_mode: "translated" });
  assert.deepEqual(JSON.parse(storage.get("vidora:share-caption-last:v1:folder-share")), { font_size: 35, caption_mode: "translated" },
    "the last used values are remembered for the next video");
  const oldTrack = page.el("sharedVideo").querySelector("track")!;
  const oldUrls = [...page.blobs.keys()];
  const oldListeners = listenerCount(page.el("sharedVideo"));
  await page.fire("shareCaptionSettingsButton");
  assert.equal(page.el("shareDock").hidden, false);
  await page.fire("shareFullscreen");
  assert.equal(page.document.fullscreenElement, page.el("sharePlayerWrap"));
  await page.el("shareFolderVideos").querySelectorAll("button")[0].dispatch("click");
  await flush();
  assert.equal(page.el("sharedVideo").src, `${origin}/s/external_token/videos/first/media`);
  await page.fire("sharedVideo", "loadeddata");
  assert.equal(page.window.location.search, "?resume=second", "media events for the previous source cannot update the address bar");
  await readyVideo(page);
  assert.equal(page.window.location.search, "?resume=first");
  assert.deepEqual(page.historyReplacements, ["/s/external_token/?resume=second", "/s/external_token/?resume=first"]);
  assert.equal(page.el("shareChaptersButton").hidden, true);
  assert.equal(page.el("shareChaptersContent").querySelectorAll(".chapter-item").length, 0, "Folder switching clears the previous video's chapters");
  assert.equal(page.el("sharePlayerWrap").querySelector(".player-current-chapter")!.textContent, "", "Unpublished chapters never leak into the next video's timeline");
  assert.equal(page.el("sharePlayerWrap").querySelectorAll(".player-chapter-segment").length, 1);
  assert.equal(page.document.fullscreenElement, null, "switching clears prior fullscreen state");
  assert.equal(page.el("shareDock").hidden, true, "Switching videos closes tools for the previous video");
  assert.equal(page.document.body.classList.contains("ask-ai-open"), false);
  assert.equal(page.el("shareCaption_font_size").value, "35", "A folder video without its own adjustments carries the guest's last used values");
  assert.equal(page.el("shareCaptions").value, "translated");
  assert.equal(oldTrack.src, ""); assert.equal(oldTrack.track.mode, "disabled"); assert.equal(listenerCount(oldTrack), 0);
  assert.ok(oldUrls.every((url) => !page.blobs.has(url)));
  assert.equal(page.styleSheet.cssRules.length, 3);
  assert.equal(listenerCount(page.el("sharedVideo")), oldListeners, "Media switches replace, rather than accumulate, caption listeners");
  assert.equal(page.observers.filter((observer) => !observer.disconnected).length, 1);
  await oldTrack.dispatch("load");
  assert.notEqual(page.el("sharedVideo").querySelector("track"), oldTrack);
  page.el("shareCaption_font_size").value = "36"; await page.fire("shareCaption_font_size", "input");
  Object.assign(page.el("sharedVideo"), { readyState: 3, duration: 120, currentTime: 30 });
  await page.fire("sharedVideo", "loadedmetadata");
  await page.fire("sharedVideo", "timeupdate");
  await page.el("shareFolderVideos").querySelectorAll("button")[1].dispatch("click");
  await flush();
  assert.equal(page.el("shareCaption_font_size").value, "35", "Returning to a folder video restores only its own overrides");
  assert.equal(page.el("shareCaptions").value, "translated");
  await page.fire("shareResetSettings");
  assert.equal(page.el("shareCaption_font_size").value, "31", "the one-click reset restores the sharer's settings");
  assert.equal(storage.has("vidora:share-captions:v1:folder-share:second"), false, "reset clears the video's own adjustments");
  assert.equal(storage.has("vidora:share-caption-last:v1:folder-share"), false, "reset also clears the remembered values");
  assert.ok(page.el("sharePlayerMessage").textContent.includes("記住的設定值"), "the reset explains what it cleared");
  await page.advance(4000);
  assert.ok(!requests.some((entry) => entry.url.endsWith("/videos/first/progress") && entry.method === "POST"),
    "a pending save for a switched-out video is canceled and cannot write stale progress");
  await page.el("shareFolderVideos").querySelectorAll("button")[0].dispatch("click");
  await flush();
  await page.interval(15000);
  assert.ok(requests.some((entry) => entry.url.endsWith("/videos/first/status")), "heartbeat is video-membership scoped");
  assert.equal(opens, 1, "switching videos never re-admits or recounts");
  const search = page.window.location.search;
  const reopened = await guest(server, { search });
  assert.equal(reopened.el("sharedVideo").src, `${origin}/s/external_token/videos/first/media`);
  assert.deepEqual(reopened.historyReplacements, []);
  await reopened.el("shareFolderVideos").querySelectorAll("button")[1].dispatch("click");
  assert.equal(reopened.el("sharedVideo").src, `${origin}/s/external_token/videos/second/media`);
  const broken = reopened.el("sharedVideo");
  Object.assign(broken, { currentSrc: broken.src, readyState: 1 });
  await reopened.fire("sharedVideo", "loadedmetadata");
  await reopened.fire("sharedVideo", "error");
  assert.equal(reopened.window.location.search, search, "a media error keeps the last successful video URL");

  removeResumeOnView = true;
  const raced = await guest(server, { search });
  removeResumeOnView = false;
  assert.equal(raced.el("shareSelectionHint").hidden, false, "the list refreshes if the resume video was removed during opening");
  assert.deepEqual(raced.el("shareFolderVideos").querySelectorAll("button").map((row) => row.dataset.sharedVideo), ["second"]);
  assert.equal(raced.el("sharedVideo").src, "");

  const removed = await guest(server, { search });
  assert.equal(removed.el("shareSelectionHint").hidden, false, "a removed resume target opens the folder list");
  assert.equal(removed.el("sharedVideo").src, "");
  await page.fire("shareTheater");
  await page.fire("shareMoreActionsButton");
  await page.fire("shareFolderRefresh");
  assert.equal(page.el("shareWorkspaceToolbar").hidden, true);
  assert.equal(page.el("shareActionsMenu").hidden, true);
  assert.equal(page.el("shareStudyView").classList.contains("theater-mode"), false);
  assert.equal(page.el("sharePlayback").hidden, true, "deselected playback is cleared on list refresh");
  assert.equal(page.el("shareAsk").hidden, true, "Ask AI hides again when no folder video is selected");
  assert.equal(page.el("sharedVideo").src, "");
  assert.equal(page.blobs.size, 0); assert.equal(page.styleSheet.cssRules.length, 0);
  assert.ok(page.observers.every((observer) => observer.disconnected));
  assert.ok([...storage.keys()].every((key) => /^vidora:share-captions:v1:folder-share:(first|second)$/.test(key)
    || key === "vidora:share-caption-last:v1:folder-share"));
  assert.equal(page.el("shareFolderVideos").querySelectorAll("button").length, 1);
  revoked = true;
  await reopened.el("shareFolderVideos").querySelectorAll("button")[0].dispatch("click");
  assert.equal(reopened.el("shareError").textContent, "影片已移出分享");
  assert.equal(reopened.window.location.search, search, "a failed switch keeps the last successful video URL");
  assert.deepEqual(reopened.historyReplacements, []);

  await page.interval(15000);
  assert.equal(page.el("shareFolder").hidden, true);
  assert.equal(page.el("shareFolderVideos").children.length, 0);
  assert.equal(page.el("shareRetry").hidden, false);
  assert.ok(requests.every((entry) => entry.url.startsWith("/s/external_token/") && !entry.url.includes("/api/")));
}

/* The folder list shows each video's playback record: finished videos carry a
   check mark, half-watched ones keep their resume position. The record is the
   same saved position the resume point comes from. */
async function guestFolderPlaybackRecords() {
  const requests: SharingGuestRequestStub[] = [];
  let videos = [
    { id: "first", title: "First", duration_ms: 120000, position_ms: 119500 },
    { id: "second", title: "Second", duration_ms: 120000, position_ms: 30000 },
    { id: "third", title: "Third", duration_ms: 120000 },
  ];
  const expiry = new Date(initialTime + 60000).toISOString();
  const folder = () => ({ title: "Playback records", videos, expires_at: expiry });
  const page = await guest({ async fetch(url: string, options: SharingRequestOptionsStub) {
    requests.push({ url, ...options, payload: options.body ? JSON.parse(options.body!) as SharingJsonPayloadStub : null });
    const action = url.split("/").at(-1);
    if (action === "viewer") return response({ authenticated: true, email: "member@example.test" });
    if (action === "info") return response({ password_required: false, email_required: false });
    if (action === "open" || action === "videos") return response({ folder: folder() });
    if (action === "status") return response({ active: true, expires_at: expiry });
    if (action === "progress") return options.method === "POST" ? response({ saved: true }) : response({ position_ms: null });
    const id = url.split("/").at(-1)!;
    return response({ view: { id, title: id, duration_ms: 120000, media_url: `/s/external_token/videos/${id}/media`,
      caption_tracks: [], captions: { enabled: false }, chapters: { enabled: false },
      ai: { enabled: false }, expires_at: expiry } });
  } });
  const rows = () => page.el("shareFolderVideos").querySelectorAll(".share-video-row");
  const marks = () => rows().map((row: Element) => row.querySelector(".share-video-progress")!);
  assert.deepEqual(marks().map((mark: Element) => mark.textContent), ["✓ 已看完", "上次 0:30", ""]);
  assert.deepEqual(marks().map((mark: Element) => mark.dataset.state), ["completed", "partial", "none"]);
  assert.equal(page.el("shareListToggleLabel").textContent, "影片清單（3）· 已看完 1");
  assert.ok(!page.document.root.textContent.includes("分享內容曾變更"));
  await rows()[1].dispatch("click");
  await flush();
  const video = await readyVideo(page);
  assert.deepEqual(marks().map((mark: Element) => mark.textContent), ["✓ 已看完", "上次 0:30", ""],
    "The saved position is the row's playback record before playback resumes");
  video.currentTime = 120;
  await page.fire("sharedVideo", "ended");
  await flush();
  const saved = requests.filter((entry: SharingGuestRequestStub) => entry.url.endsWith("/videos/second/progress") && entry.method === "POST").at(-1)!;
  assert.deepEqual(saved.payload, { position_ms: 120000 });
  assert.deepEqual(marks().map((mark: Element) => mark.textContent), ["✓ 已看完", "✓ 已看完", ""]);
  assert.equal(page.el("shareListToggleLabel").textContent, "影片清單（3）· 已看完 2");
  videos = [{ id: "third", title: "Third", duration_ms: 120000, position_ms: 60000 }];
  await page.fire("shareFolderRefresh");
  assert.deepEqual(marks().map((mark: Element) => mark.textContent), ["上次 1:00"],
    "A refreshed list trusts the positions the server reports");
  await page.window.dispatch("pagehide"); await flush();
  assert.equal(page.timers.size, 0);
}

async function guestWorkspaceLayout() {
  const shown = (element: Element | null) => {
    for (let node = element; node; node = node.parentElement) if (node.hidden) return false;
    return true;
  };
  const lockedServer = guestServer({ password: true });
  const locked = await guest(lockedServer, { width: 390 });
  for (const id of ["shareFolder", "shareWorkspaceToolbar", "shareDock", "shareCaptionBar", "shareHistoryLink"]) {
    assert.equal(shown(locked.el(id)), false, `${id} waits for authorization`);
  }
  await locked.fire("shareAskToggleButton");
  await locked.fire("shareCaptionSettingsButton");
  assert.equal(locked.el("shareDock").hidden, true);
  assert.equal(lockedServer.opens(), 0);
  await locked.window.dispatch("pagehide");

  for (const subtitles of [false, true]) for (const aiEnabled of [false, true]) {
    const caption = shareCaptionData();
    caption.layout = { language_mode: "translated", layouts: [] };
    const aiPolicy = { enabled: aiEnabled, anonymous: { configured: true, limit: 3, remaining: 3 } };
    const server = guestServer({ subtitles, caption, aiPolicy });
    const page = await guest(server);
    const video = await readyVideo(page);
    const playback = () => [video.src, video.currentTime, video.paused, video.playbackRate, video.loadCount];
    const before = playback();
    assert.equal(page.el("shareWorkspaceToolbar").hidden, false);
    assert.equal(page.el("shareAskToggleButton").hidden, !aiEnabled);
    assert.equal(page.el("shareDockTabAsk").hidden, !aiEnabled);
    assert.equal(page.el("shareCaptionSettingsButton").hidden, !subtitles);
    assert.equal(page.el("shareDockTabStyle").hidden, !subtitles);
    assert.equal(page.el("shareCaptionBar").hidden, !subtitles);
    assert.equal(page.el("shareDock").hidden, true, "The dock starts collapsed like the owner workspace");

    if (subtitles) {
      await page.fire("shareCaptionSettingsButton");
      assert.equal(shown(page.el("shareCaptionSettings")), true);
      assert.equal(shown(page.el("shareAsk")), false);
      assert.equal(page.el("shareDockTabStyle").getAttribute("aria-selected"), "true");
      assert.equal(page.el("shareCaptionSettingsButton").getAttribute("aria-expanded"), "true");
      assert.equal(page.document.activeElement, page.el("shareDockTabStyle"));
      for (const [id, mode] of [["shareModeNone", "none"], ["shareModeTranslated", "translated"], ["shareModeBilingual", "bilingual"]]) {
        await page.fire(id);
        assert.equal(page.el("shareCaptions").value, mode);
        for (const button of page.document.querySelectorAll("[data-share-caption-mode]")) {
          assert.equal(button.getAttribute("aria-pressed"), String(button.dataset.shareCaptionMode === mode));
        }
      }
      await page.fire("shareCaptionFormatButton");
      assert.equal(page.el("shareCaptionFormat").value, "ass");
      assert.equal(page.el("shareCaptionFormatButton").textContent, "ASS");
      await page.fire("shareCaptionFormatButton");
      assert.equal(page.el("shareCaptionFormat").value, "vtt");
      await page.fire("shareDockTabStyle", "keydown", { key: "Home" });
      assert.equal(page.el("shareDockTabAsk").getAttribute("aria-selected"), String(aiEnabled));
      await page.fire(aiEnabled ? "shareDockTabAsk" : "shareDockTabStyle", "keydown", { key: "End" });
      assert.equal(page.document.activeElement, page.el("shareDockTabStyle"));
      assert.equal(page.el("shareDockTabStyle").getAttribute("aria-selected"), "true");
      await page.fire("shareDockClose");
      assert.equal(page.document.activeElement, page.el("shareCaptionSettingsButton"));
    }
    if (aiEnabled) {
      await page.fire("shareAskToggleButton");
      assert.equal(shown(page.el("shareAsk")), true);
      assert.equal(page.document.activeElement, page.el("shareAskQuestion"));
      if (subtitles) {
        const barrier = deferred();
        server.setAskBarrier(barrier);
        page.el("shareAskQuestion").value = "測試側欄保持目前分頁";
        const sending = page.fire("shareAskForm", "submit");
        await flush();
        await page.fire("shareDockTabStyle");
        barrier.resolve(); await sending;
        assert.equal(shown(page.el("shareCaptionSettings")), true, "AI history and quota updates must not switch away from the style tab");
        assert.equal(shown(page.el("shareAsk")), false);
        assert.equal(server.askCalls(), 1);
      }
      await page.document.dispatch("keydown", { key: "Escape", target: page.el("shareDockClose") });
      assert.equal(page.el("shareDock").hidden, true);
      assert.equal(page.document.activeElement, page.el(subtitles ? "shareCaptionSettingsButton" : "shareAskToggleButton"));
    }
    await page.fire("shareMoreActionsButton");
    assert.equal(page.el("shareActionsMenu").hidden, false);
    assert.equal(page.document.activeElement, page.el("sharePlayPause"));
    await page.document.dispatch("keydown", { key: "Escape", target: page.el("sharePlayPause") });
    assert.equal(page.el("shareActionsMenu").hidden, true);
    assert.equal(page.document.activeElement, page.el("shareMoreActionsButton"));
    await page.fire("shareMoreActionsButton");
    await page.document.dispatch("click", { target: video });
    assert.equal(page.el("shareActionsMenu").hidden, true);
    await page.fire("shareTheater");
    assert.equal(page.el("shareStudyView").classList.contains("theater-mode"), true);
    if (subtitles || aiEnabled) {
      await page.fire(subtitles ? "shareCaptionSettingsButton" : "shareAskToggleButton");
      assert.equal(page.el("shareStudyView").classList.contains("theater-mode"), false, "Opening a learning tool exits theater mode");
      await page.fire("shareTheater");
      assert.equal(page.el("shareDock").hidden, true, "Theater mode closes the learning dock");
    }
    await page.fire("shareSidebarToggle");
    assert.equal(page.document.body.classList.contains("sidebar-collapsed"), true);
    assert.equal(page.el("shareListContent").hidden, true);
    await page.resize(860);
    assert.equal(page.document.body.classList.contains("sidebar-collapsed"), false);
    assert.equal(page.el("shareListToggle").hidden, false);
    assert.equal(page.el("shareFolder").inert, true);
    await page.activateButton("shareListToggle", "Enter");
    assert.equal(page.document.body.classList.contains("library-open"), true);
    assert.equal(page.el("shareFolder").inert, false);
    assert.equal(page.el("shareListToggle").getAttribute("aria-expanded"), "true");
    assert.equal(page.document.activeElement, page.el("shareSidebarToggle"));
    await page.document.dispatch("keydown", { key: "Escape", target: page.el("shareSidebarToggle") });
    assert.equal(page.document.body.classList.contains("library-open"), false);
    assert.equal(page.document.activeElement, page.el("shareListToggle"));
    await page.fire("shareListToggle");
    await page.document.dispatch("click", { target: video });
    assert.equal(page.el("shareFolder").inert, true);
    if (subtitles || aiEnabled) {
      await page.fire(subtitles ? "shareCaptionSettingsButton" : "shareAskToggleButton");
      await page.document.dispatch("click", { target: video });
      assert.equal(page.el("shareDock").hidden, true, "The tablet dock dismisses on an outside click");
    }
    await page.resize(861);
    assert.equal(page.el("shareListToggle").hidden, true);
    assert.equal(page.document.body.classList.contains("sidebar-collapsed"), true, "Desktop rail preference survives a mobile drawer round trip");
    assert.deepEqual(playback(), before, "Workspace interactions and caption choices cannot reload or alter playback");
    assert.equal(server.opens(), 1);
    assert.ok(server.requests.every((entry) => entry.url.startsWith("/s/external_token/") && !entry.url.includes("/api/")));
    await page.fire("shareMoreActionsButton");
    server.setStatus(410);
    await page.interval(15000);
    for (const id of ["shareWorkspaceToolbar", "shareDock", "shareCaptionBar", "shareActionsMenu"]) {
      assert.equal(shown(page.el(id)), false, `${id} clears with revoked access`);
    }
    assert.equal(page.el("shareStudyView").classList.contains("theater-mode"), false);
    assert.equal(page.el("sharePage").dataset.theater, "false");
    assert.equal(page.document.body.classList.contains("ask-ai-open"), false);
    assert.equal(page.document.body.classList.contains("sidebar-collapsed"), false);
    assert.equal(page.document.activeElement, page.el("shareTitle"), "Revocation moves focus away from hidden viewing controls");
    await page.window.dispatch("pagehide");
    assert.equal(page.timers.size, 0);
  }
  const expiring = await guest(guestServer({ expiry: 1000, aiPolicy: { enabled: true } }));
  await expiring.fire("shareAskToggleButton");
  await expiring.advance(1000);
  assert.equal(expiring.el("shareDock").hidden, true);
  assert.equal(expiring.el("shareAskToggleButton").hidden, true);
  assert.equal(expiring.document.body.classList.contains("ask-ai-open"), false);
  assert.equal(expiring.document.activeElement, expiring.el("shareTitle"));
  const focusedToolbar = await guest(guestServer({ expiry: 1000 }));
  focusedToolbar.el("shareMoreActionsButton").focus();
  await focusedToolbar.advance(1000);
  assert.equal(focusedToolbar.document.activeElement, focusedToolbar.el("shareTitle"), "Expired toolbar focus cannot remain in hidden navigation");
}

async function guestViewerAccount() {
  const anonymousServer = guestServer();
  const anonymous = await guest(anonymousServer);
  assert.equal(anonymous.el("shareHistoryLink").hidden, true, "Anonymous viewers do not get a private history navigation entry");
  assert.equal(anonymous.el("shareHistoryLink").textContent, "個人觀看紀錄");
  assert.ok(!anonymous.el("shareHistoryLink").title);
  const viewerRequests = anonymousServer.requests.filter((entry) => entry.url.endsWith("/viewer"));
  assert.equal(viewerRequests.length, 1, "Guest page asks the share scope once whether the viewer is signed in");
  assert.equal(viewerRequests[0].credentials, "same-origin");
  await anonymous.window.dispatch("pagehide");

  const member = guestServer();
  member.setViewer("member@example.test");
  const page = await guest(member);
  assert.equal(page.el("shareHistoryLink").hidden, false);
  assert.equal(page.el("shareHistoryLink").textContent, "member@example.test：個人觀看紀錄");
  assert.equal(page.el("shareHistoryLink").title, "已登入 Vidora");
  assert.equal(page.el("shareHistoryLink").getAttribute("href"), "/history");
  await page.window.dispatch("pagehide"); await flush();
  assert.equal(page.timers.size, 0);
}

await changeNotificationLifecycle();
await folderManagerLifecycle();
await managerLifecycle();
await managerIsolation();
await managerRecipientsWithoutSmtp();
await managerGeneralSettings();
await managerGeneralSettings(true);
await managerSettingsValidationAndClosure();
await managerSettingsStatusesAndConflicts();
await managerSettingsScopeIsolation();
await managerDeletion();
if (!process.argv.includes("--owner-only")) {
  await guestFolderLifecycle();
  await guestFolderPlaybackRecords();
  await guestCredentials();
  await guestGoogleFailures();
  await guestOpenCounting();
  await guestViewerAccount();
  await guestWorkspaceLayout();
  await guestAuthorization();
  await guestViewingControls();
  await guestAskAi();
  await guestAskAutoContext();
  await guestChapters();
  await guestAskSuggestions();
  await guestAskAiParity();
  await guestAnonymousMemory();
  await guestViewerMemory();
  await guestAskTokenVisibility();
  await guestCaptionDefaultsAndPreferences();
  await guestCaptionPresentationAndCaptures();
  await guestSnapshotAuthorization();
}
console.log(`SHARING_FRONTEND_HARNESS_OK (${process.env.TZ}): manager folder subsets/pagination/PUT edits and repeatable links/copy/revoke/delete/isolation; ${process.argv.includes("--owner-only") ? "owner-only" : "guest playback/share Ask AI parity (search switch, rendered Markdown, seekable moments, external sources)/25 real caption controls/owner defaults/scoped preferences/approved lines/independent cues/fullscreen/current-page snapshots/authorization/cleanup"}`);
