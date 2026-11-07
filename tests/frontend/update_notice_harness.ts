import assert from "node:assert/strict";
import { webcrypto } from "node:crypto";
import fs from "node:fs";
import vm from "node:vm";

const source = fs.readFileSync(new URL("../../static/update-notice.js", import.meta.url), "utf8");
const A = "a".repeat(64), B = "b".repeat(64), C = "c".repeat(64);
const RESUME_KEY = "vidora:update-resume:v1";
const mediaPath = "/media/private-video-id/video.mp4";
const page = "https://vidora.example/#video=00000000-0000-0000-0000-000000000001";

type UpdateNoticeTestEventProperties = {
  target?: Element;
  key?: string;
  stopPropagation?: () => void;
};
type UpdateNoticeTestListener = (event: UpdateNoticeTestEventProperties & { target: Element }) => void | Promise<void>;
type UpdateNoticeTestTimerCallback = () => void;
type UpdateNoticeTestTimer = { callback: UpdateNoticeTestTimerCallback; delay: number };
type UpdateNoticeTestStorage = {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
};
type UpdateNoticeTestCrypto = {
  subtle: { digest(algorithm: string, data: BufferSource): Promise<ArrayBuffer> };
  randomUUID?(): string;
};
type UpdateNoticeTestFetchOptions = {
  method?: string;
  cache?: string;
  redirect?: string;
};
type UpdateNoticeTestFetchResponse = {
  ok: boolean;
  status?: number;
  json?: () => Promise<unknown>;
};
type UpdateNoticeTestReply = UpdateNoticeTestFetchResponse | Error;
type UpdateNoticeTestRequest = { url: string; options: UpdateNoticeTestFetchOptions };
type UpdateNoticeTestErrorLike = { status?: number; name?: string };
type UpdateNoticeTestApi = {
  checkNow(): Promise<boolean>;
  refresh(): Promise<void>;
  restorePlayer(player: Player): Promise<boolean>;
  isTransientError(error: UpdateNoticeTestErrorLike): boolean;
};
type UpdateNoticeTestSnapshotPlayer = { source: string; position: number; rate: number; paused: boolean };
type UpdateNoticeTestSnapshot = { page: string; players: UpdateNoticeTestSnapshotPlayer[]; createdAt: number };
type UpdateNoticeTestEnvironmentOptions = {
  revision?: string;
  build?: string;
  href?: string;
  storage?: UpdateNoticeTestStorage;
  players?: Player[];
  crypto?: UpdateNoticeTestCrypto | null;
};
type UpdateNoticeTestWindow = {
  location: { href: string; origin: string; reload: () => void };
  sessionStorage: UpdateNoticeTestStorage;
  crypto: UpdateNoticeTestCrypto | null;
  history: { replaceState(_state: object | null, _unused: string, url: string): void };
  addEventListener(type: string, callback: UpdateNoticeTestListener): void;
  VidoraUpdates?: UpdateNoticeTestApi;
};
type UpdateNoticeTestEnvironment = {
  window: UpdateNoticeTestWindow;
  document: Element;
  elements: Element[];
  players: Player[];
  storage: UpdateNoticeTestStorage;
  requests: UpdateNoticeTestRequest[];
  replies: UpdateNoticeTestReply[];
  timers: Map<number, UpdateNoticeTestTimer>;
  api: UpdateNoticeTestApi;
  readonly reloads: number;
  build: string;
  notice: Element | undefined;
  message: string;
  buttons: Element[];
  check(): Promise<boolean>;
  runTimer(delay: number): Promise<void>;
  advance(ms: number): void;
  emitWindow(type: string): Promise<void>;
};

class Element {
  declare tagName: string;
  declare children: Element[];
  declare attributes: Map<string, string>;
  declare listeners: Map<string, UpdateNoticeTestListener[]>;
  declare hidden: boolean;
  declare textContent: string;
  declare className: string;
  declare dataset: Record<string, string | undefined>;
  declare isConnected: boolean;
  declare parentElement: Element | null;
  declare id: string;
  declare disabled: boolean;
  declare currentScript: { dataset: { appRevision: string } };
  declare head: Element;
  declare body: Element;
  declare createElement: (tag: string) => Element;
  declare querySelectorAll: (selector: string) => Player[];
  constructor(tag: string) {
    this.tagName = tag.toUpperCase(); this.children = []; this.attributes = new Map();
    this.listeners = new Map(); this.hidden = false; this.textContent = ""; this.className = "";
    this.dataset = {}; this.isConnected = true; this.parentElement = null;
  }
  append(...items: Element[]) { for (const item of items) { item.parentElement = this; this.children.push(item); } }
  setAttribute(key: string, value: string) { this.attributes.set(key, String(value)); }
  getAttribute(key: string) { return this.attributes.get(key) || null; }
  removeAttribute(key: string) { this.attributes.delete(key); }
  addEventListener(type: string, callback: UpdateNoticeTestListener) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type)!.push(callback);
  }
  async emit(type: string, event: UpdateNoticeTestEventProperties = {}) {
    for (const callback of this.listeners.get(type) || []) await callback({ target: this, ...event });
  }
  closest(): Element | null { return this.hidden ? this : this.parentElement?.closest() || null; }
}
class Player extends Element {
  declare currentSrc: string;
  declare currentTime: number;
  declare duration: number;
  declare readyState: number;
  declare playbackRate: number;
  declare paused: boolean;
  declare error: { code: number } | null;
  declare loadCount: number;
  declare playCount: number;
  declare rejectPlay: boolean;
  constructor(src = mediaPath, id = "videoPlayer") {
    super("video"); this.id = id; this.setAttribute("src", src); this.currentSrc = new URL(src, page).href;
    this.currentTime = 42.5; this.duration = 120; this.readyState = 1; this.playbackRate = 1.5;
    this.paused = true; this.error = null; this.loadCount = 0; this.playCount = 0; this.rejectPlay = false;
  }
  load() { this.loadCount += 1; }
  pause() { this.paused = true; }
  async play() { this.playCount += 1; if (this.rejectPlay) throw new Error("Autoplay blocked"); this.paused = false; }
}
class MemoryStorage {
  declare items: Map<string, string>;
  declare blocked: boolean;
  constructor() { this.items = new Map(); this.blocked = false; }
  getItem(key: string) { if (this.blocked) throw new Error("Storage blocked"); return this.items.get(key) || null; }
  setItem(key: string, value: string) { if (this.blocked) throw new Error("Storage blocked"); this.items.set(key, String(value)); }
  removeItem(key: string) { if (this.blocked) throw new Error("Storage blocked"); this.items.delete(key); }
}
function environment({ revision = A, build = A, href = page, storage = new MemoryStorage(), players = [], crypto = webcrypto }: UpdateNoticeTestEnvironmentOptions = {}): UpdateNoticeTestEnvironment {
  const elements: Element[] = [], timers = new Map<number, UpdateNoticeTestTimer>(), requests: UpdateNoticeTestRequest[] = [], windowEvents = new Map<string, UpdateNoticeTestListener>();
  let timerId = 0, reloads = 0, responseBuild = build;
  let now = Date.now();
  const replies: UpdateNoticeTestReply[] = [];
  const document = new Element("document");
  document.currentScript = { dataset: { appRevision: revision } };
  document.head = new Element("head"); document.body = new Element("body");
  document.createElement = (tag: string) => { const item = new Element(tag); elements.push(item); return item; };
  document.querySelectorAll = (selector: string) => selector === "video" ? players : [];
  for (const player of players) document.body.append(player);
  const location = { href, origin: new URL(href).origin, reload: () => { reloads += 1; } };
  const window: UpdateNoticeTestWindow = {
    location, sessionStorage: storage, crypto,
    history: { replaceState: (_state: object | null, _unused: string, url: string) => { location.href = new URL(url, location.href).href; } },
    addEventListener: (type: string, callback: UpdateNoticeTestListener) => windowEvents.set(type, callback),
  };
  async function fetch(url: string, options: UpdateNoticeTestFetchOptions) {
    requests.push({ url, options });
    const reply = replies.shift();
    if (reply instanceof Error) throw reply;
    if (reply) return reply;
    return { ok: true, json: async () => ({ version: "1.2.3", revision: responseBuild, build_commit: "public-commit" }) };
  }
  const context = vm.createContext({ window, document, fetch, URL, TextEncoder, Uint8Array, AbortController,
    Date: { now: () => now },
    console, setTimeout: (callback: UpdateNoticeTestTimerCallback, delay: number) => { timers.set(++timerId, { callback, delay }); return timerId; },
    clearTimeout: (id: number) => timers.delete(id) });
  vm.runInContext(source, context, { filename: "update-notice.js" });
  return { window, document, elements, players, storage, requests, replies, timers,
    api: window.VidoraUpdates!, get reloads() { return reloads; },
    set build(value: string) { responseBuild = value; },
    get notice() { return elements.find((item) => item.className === "vidora-update-notice"); },
    get message() { return this.notice?.children[0].textContent || ""; },
    get buttons() { return this.notice?.children[1].children || []; },
    async check() { return window.VidoraUpdates!.checkNow(); },
    advance(ms: number) { now += ms; },
    async emitWindow(type: string) {
      const listener = windowEvents.get(type);
      if (listener) await listener({ target: document });
    },
    async runTimer(delay: number) {
      const match = [...timers].find(([, timer]) => timer.delay === delay);
      assert.ok(match, `Missing ${delay}ms timer`); timers.delete(match[0]); match[1].callback(); await this.check();
    },
  };
}

// The HTML boot revision detects an update even if the first poll arrives after deployment.
{
  const env = environment({ build: B });
  assert.equal(await env.check(), true);
  assert.match(env.message, /新版已就緒/);
  assert.ok(!env.message.includes("1.2.3"), "the update notice must not show the version number");
  assert.equal(env.reloads, 0);
  let stoppedKeys = 0;
  await env.notice!.emit("keydown", { key: " ", stopPropagation: () => { stoppedKeys += 1; } });
  assert.equal(stoppedKeys, 1, "Focused notice buttons are not intercepted by player shortcuts");
  await env.buttons[1].emit("click");
  assert.equal(env.notice!.hidden, true);
  await env.check();
  assert.equal(env.notice!.hidden, true);
  env.build = C; await env.check();
  assert.equal(env.notice!.hidden, false);
  assert.equal(env.reloads, 0);
  assert.ok(env.requests.every(({ url, options }: UpdateNoticeTestRequest) => url === "/api/app-version" && !options.method
    && options.cache === "no-store" && options.redirect === "error"));
}
{
  const env = environment({ revision: "__VIDORA_APP_REVISION__" });
  await env.check(); assert.equal(env.notice, undefined);
  env.build = B; await env.check(); assert.match(env.message, /新版已就緒/);
}
// Connection failures never navigate, clear the media URL, or reset playback.
{
  const player = new Player();
  const env = environment({ players: [player] });
  await env.check();
  env.replies.push({ ok: false, status: 503 });
  assert.equal(await env.check(), false);
  assert.match(env.message, /正在重連/);
  assert.equal(env.buttons[0].disabled, true);
  assert.equal(player.currentTime, 42.5); assert.equal(player.getAttribute("src"), mediaPath);
  assert.equal(player.loadCount, 0); assert.equal(env.reloads, 0);
  env.replies.push(new TypeError("Connection refused"));
  assert.equal(await env.check(), false);
  assert.ok([...env.timers.values()].some((timer) => timer.delay === 5000));
  env.build = B; await env.runTimer(5000);
  assert.match(env.message, /新版已就緒/); assert.equal(env.buttons[0].disabled, false);
  assert.equal(env.reloads, 0);
  for (const status of [401, 403, 404, 410, 422]) assert.equal(env.api.isTransientError({ status }), false);
  for (const status of [408, 429, 500, 502, 503]) assert.equal(env.api.isTransientError({ status }), true);
  assert.equal(env.api.isTransientError(new TypeError("offline")), true);
  assert.equal(env.api.isTransientError({ name: "AbortError" }), false);
}
// Only an explicit refresh stores short-lived opaque identities; no URL or share credentials.
{
  const player = new Player(); player.currentTime = 67.25; player.playbackRate = 1.75;
  const env = environment({ players: [player] }); await env.check();
  await env.api.refresh(); assert.equal(env.reloads, 1);
  const raw = env.storage.getItem(RESUME_KEY);
  assert.ok(raw); assert.ok(!raw.includes(mediaPath)); assert.ok(!raw.includes("https://"));
  const saved = JSON.parse(raw) as UpdateNoticeTestSnapshot;
  assert.match(saved.page, /^[a-f0-9]{64}$/); assert.match(saved.players[0].source, /^[a-f0-9]{64}$/);
  const nextPlayer = new Player(); nextPlayer.currentTime = 0; nextPlayer.playbackRate = 1;
  const next = environment({ revision: B, build: B, storage: env.storage, players: [nextPlayer] });
  await next.check(); assert.equal(await next.api.restorePlayer(nextPlayer), true);
  assert.equal(nextPlayer.currentTime, 67.25); assert.equal(nextPlayer.playbackRate, 1.75);
  assert.equal(nextPlayer.paused, true); assert.equal(nextPlayer.playCount, 0);
  assert.equal(next.storage.getItem(RESUME_KEY), null);
  assert.equal(await next.api.restorePlayer(nextPlayer), true, "DB progress must not override the refresh snapshot");
  nextPlayer.removeAttribute("src"); nextPlayer.readyState = 0;
  await next.document.emit("emptied", { target: nextPlayer });
  nextPlayer.setAttribute("src", mediaPath); nextPlayer.readyState = 1; nextPlayer.currentTime = 0;
  assert.equal(await next.api.restorePlayer(nextPlayer), false, "Reopening a closed video must use normal saved-progress behavior");
}
{
  const player = new Player(); player.paused = false;
  const env = environment({ players: [player] }); await env.check(); await env.api.refresh();
  const nextPlayer = new Player(); nextPlayer.currentTime = 0; nextPlayer.rejectPlay = true;
  const next = environment({ storage: env.storage, players: [nextPlayer] }); await next.check();
  assert.equal(await next.api.restorePlayer(nextPlayer), true);
  assert.equal(nextPlayer.currentTime, 42.5); assert.equal(nextPlayer.playbackRate, 1.5);
  assert.equal(nextPlayer.playCount, 1); assert.equal(nextPlayer.paused, true);
}
for (const media of ["media", `playback/${"d".repeat(64)}.webm`]) {
  const shareSource = `/s/SecretShareToken/videos/video-123/${media}`;
  const player = new Player(shareSource, "sharedVideo"); player.paused = false;
  const env = environment({ href: "https://vidora.example/s/SecretShareToken", players: [player] });
  await env.check(); await env.api.refresh();
  assert.equal(new URL(env.window.location.href).searchParams.get("resume"), "video-123");
  assert.ok(!env.storage.getItem(RESUME_KEY)!.includes("SecretShareToken"));
  const nextPlayer = new Player(shareSource, "sharedVideo"); nextPlayer.currentTime = 0;
  const next = environment({ href: env.window.location.href, storage: env.storage, players: [nextPlayer] });
  await next.check(); assert.equal(await next.api.restorePlayer(nextPlayer), true);
  assert.equal(nextPlayer.currentTime, 42.5); assert.equal(nextPlayer.paused, false);
}
// A completed derivative can become preferred during refresh without changing source identity.
for (const href of [page, "https://vidora.example/s/SecretShareToken"]) {
  const prefix = href === page ? "/api/videos/video-123" : "/s/SecretShareToken/videos/video-123";
  const canonical = `${prefix}/playback/${"d".repeat(64)}.webm`;
  const player = new Player(href === page ? mediaPath : `${prefix}/media`);
  player.dataset.playbackSource = new URL(canonical, href).href;
  const env = environment({ href, players: [player] }); await env.check(); await env.api.refresh();
  const raw = env.storage.getItem(RESUME_KEY);
  const readyPlayer = new Player(canonical); readyPlayer.currentTime = 0;
  readyPlayer.dataset.playbackSource = new URL(canonical, href).href;
  const next = environment({ href: env.window.location.href, storage: env.storage, players: [readyPlayer] });
  await next.check(); assert.equal(await next.api.restorePlayer(readyPlayer), true);
  assert.equal(readyPlayer.currentTime, 42.5); assert.equal(readyPlayer.playbackRate, 1.5);
  env.storage.setItem(RESUME_KEY, raw!);
  const changed = new Player(canonical); changed.currentTime = 0;
  changed.dataset.playbackSource = canonical.replace("d".repeat(64), "e".repeat(64));
  const replaced = environment({ href: env.window.location.href, storage: env.storage, players: [changed] });
  await replaced.check(); assert.equal(await replaced.api.restorePlayer(changed), false);
  assert.equal(changed.currentTime, 0, "Replacing the source invalidates a saved position");
}
{
  const cryptoFailure = { subtle: { digest() { return Promise.reject(new Error("Crypto unavailable")); } } };
  const player = new Player(); const env = environment({ crypto: cryptoFailure, players: [player] });
  await env.check(); assert.equal(await env.api.restorePlayer(player), false);
  await env.api.refresh(); assert.equal(env.reloads, 1);
  assert.equal(env.storage.getItem(RESUME_KEY), null, "Failed crypto cannot prevent explicit refresh or save raw identities");
}
// Expired snapshots, changed sources, and blocked storage cannot bypass authorization or break refresh.
{
  const player = new Player(); const env = environment({ players: [player] });
  await env.check(); await env.api.refresh();
  const saved = env.storage.getItem(RESUME_KEY);
  const changed = new Player("/media/other/video.mp4"); changed.currentTime = 0;
  const next = environment({ storage: env.storage, players: [changed] }); await next.check();
  assert.equal(await next.api.restorePlayer(changed), false); assert.equal(changed.currentTime, 0);
  const expired = JSON.parse(saved!) as UpdateNoticeTestSnapshot; expired.createdAt = Date.now() - 11 * 60 * 1000;
  env.storage.setItem(RESUME_KEY, JSON.stringify(expired));
  const old = environment({ storage: env.storage, players: [new Player()] }); await old.check();
  assert.equal(await old.api.restorePlayer(old.players[0]), false);
  assert.equal(env.storage.getItem(RESUME_KEY), null);
  const blockedStorage = new MemoryStorage(); blockedStorage.blocked = true;
  const blocked = environment({ storage: blockedStorage, crypto: null, players: [new Player()] });
  await blocked.check(); await blocked.api.refresh(); assert.equal(blocked.reloads, 1);
}
// A network-only media reload restores the in-memory position without refreshing the application.
{
  const player = new Player(); player.paused = false;
  const env = environment({ players: [player] }); await env.check();
  await env.document.emit("timeupdate", { target: player });
  player.error = { code: 2 }; player.readyState = 0; player.currentTime = 0;
  await env.document.emit("error", { target: player });
  assert.match(env.message, /正在重連/); assert.equal(player.loadCount, 0);
  await env.check(); assert.equal(player.loadCount, 1);
  await env.buttons[1].emit("click");
  await env.check(); assert.equal(env.notice!.hidden, true, "Dismissing a media reconnect notice lasts for the same outage");
  player.error = null; player.readyState = 1;
  assert.equal(await env.api.restorePlayer(player), true);
  assert.equal(player.currentTime, 42.5); assert.equal(player.playbackRate, 1.5); assert.equal(player.paused, false);
  assert.equal(env.reloads, 0);
}
// Derivatives may finish while the reconnect load is still waiting for metadata.
for (const shared of [false, true]) {
  const prefix = shared ? "/s/SecretShareToken/videos/video-123" : "/api/videos/video-123";
  const original = shared ? `${prefix}/media` : mediaPath;
  const canonical = `${prefix}/playback/${"d".repeat(64)}.webm`;
  for (const paused of [true, false]) {
    const player = new Player(original);
    player.dataset.playbackSource = new URL(canonical, page).href;
    player.currentTime = 63; player.playbackRate = 1.75; player.paused = paused;
    const env = environment({ players: [player] }); await env.check();
    await env.document.emit("timeupdate", { target: player });
    player.error = { code: 2 }; player.readyState = 0; player.currentTime = 0;
    await env.document.emit("error", { target: player });
    await env.check(); assert.equal(player.loadCount, 1);
    player.setAttribute("src", canonical); player.currentSrc = "";
    await env.document.emit("emptied", { target: player });
    player.readyState = 1; player.error = null; player.playbackRate = 1; player.paused = true;
    assert.equal(await env.api.restorePlayer(player), true);
    assert.equal(player.currentTime, 63); assert.equal(player.playbackRate, 1.75);
    assert.equal(player.paused, paused);
  }
  const player = new Player(original);
  player.dataset.playbackSource = new URL(canonical, page).href;
  const env = environment({ players: [player] }); await env.check();
  await env.document.emit("timeupdate", { target: player });
  player.error = { code: 2 }; player.readyState = 0; player.currentTime = 0;
  await env.document.emit("error", { target: player });
  player.dataset.playbackSource = canonical.replace("d".repeat(64), "e".repeat(64));
  await env.document.emit("emptied", { target: player });
  player.readyState = 1; player.error = null;
  assert.equal(await env.api.restorePlayer(player), false);
  assert.equal(player.currentTime, 0, "A source revision change must discard the pending reconnect position");
}
{
  const player = new Player(); player.readyState = 0; player.currentTime = 0; player.currentSrc = "";
  const env = environment({ players: [player] }); await env.check();
  player.error = { code: 2 }; await env.document.emit("error", { target: player });
  await env.check(); assert.equal(player.loadCount, 1, "Network failure before initial metadata still reconnects");
  await env.document.emit("emptied", { target: player });
  player.error = null; player.readyState = 1;
  assert.equal(await env.api.restorePlayer(player), true);
  assert.equal(player.currentTime, 0); assert.equal(player.paused, true);
}
for (const revoke of [
  (player: Player) => { player.removeAttribute("src"); },
  (player: Player) => { player.hidden = true; },
  (player: Player) => { player.setAttribute("src", "/media/new/video.mp4"); player.currentSrc = "https://vidora.example/media/new/video.mp4"; },
  (player: Player) => { player.setAttribute("src", "/media/new/video.mp4"); },
  (player: Player) => { player.setAttribute("src", "https://another.example/video.mp4"); player.currentSrc = "https://another.example/video.mp4"; },
]) {
  const player = new Player(); const env = environment({ players: [player] }); await env.check();
  await env.document.emit("timeupdate", { target: player });
  player.error = { code: 2 }; await env.document.emit("error", { target: player });
  revoke(player); await env.check(); assert.equal(player.loadCount, 0); assert.equal(env.reloads, 0);
}
{
  const player = new Player(); const env = environment({ players: [player] }); await env.check();
  player.error = { code: 4 }; await env.document.emit("error", { target: player });
  await env.check(); assert.equal(player.loadCount, 0); assert.equal(env.notice, undefined);
}
// A momentary probe failure recovers silently instead of leaving a reconnect notice.
{
  const env = environment(); await env.check();
  env.replies.push({ ok: false, status: 503 });
  assert.equal(await env.check(), false);
  assert.match(env.message, /正在重連/);
  assert.equal(await env.check(), true);
  assert.equal(env.notice!.hidden, true, "A momentary blip must not report a reconnection");
}
// A sustained outage confirms reconnection once, then the confirmation retires itself.
{
  const env = environment(); await env.check();
  env.replies.push({ ok: false, status: 503 });
  assert.equal(await env.check(), false);
  env.advance(8500);
  assert.equal(await env.check(), true);
  assert.match(env.message, /已重新連線/);
  assert.equal(env.notice!.hidden, false);
  assert.equal(env.buttons[0].disabled, false);
  await env.runTimer(10000);
  assert.equal(env.notice!.hidden, true, "The reconnection confirmation must not linger");
}
// Failures accumulated while asleep or in a background tab stay silent on return.
{
  const env = environment(); await env.check();
  env.replies.push({ ok: false, status: 503 });
  assert.equal(await env.check(), false);
  env.advance(60 * 60 * 1000);
  await env.emitWindow("pageshow");
  assert.equal(await env.check(), true);
  assert.equal(env.notice!.hidden, true);
  env.replies.push({ ok: false, status: 503 });
  assert.equal(await env.check(), false);
  env.document.hidden = true; await env.document.emit("visibilitychange");
  env.advance(60 * 60 * 1000);
  env.document.hidden = false; await env.document.emit("visibilitychange");
  assert.equal(await env.check(), true);
  assert.equal(env.notice!.hidden, true, "Background-time failures must not confirm on return");
}
console.log("update continuity assertions passed");
