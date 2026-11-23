import assert from "node:assert/strict";
import fs from "node:fs";
import vm from "node:vm";

const origin = "https://vidora.example";
const main = fs.readFileSync("static/app.js", "utf8");
const shared = fs.readFileSync("static/share.js", "utf8");
const slice = (text: string, start: string, end: string) => {
  const first = text.indexOf(start);
  const last = text.indexOf(end, first);
  assert.ok(first >= 0 && last > first, `Missing playback helper: ${start}`);
  return text.slice(first, last);
};
const mainCode = slice(main, "let videoPlayback = null;", "async function openVideo(videoId)");
const shareCode = slice(shared, "  let sharePlayback = null;", "  function renderView(view)");
const progressCode = slice(shared, "  async function restoreProgress(scope)", "  function saveProgress(");

type StreamingTestKind = "private" | "share";
type StreamingTestListenerFn = () => void | Promise<void>;
type StreamingTestListenerOptions = { once?: boolean };
interface StreamingTestListener {
  fn: StreamingTestListenerFn;
  once: boolean | undefined;
}
interface StreamingTestPlayback {
  source_id: string;
  state: string;
  retry_after: number;
  mime_type: string;
  original_url: string;
  webm_url: string;
  status_url: string;
}
interface StreamingTestData {
  id: string;
  media_key: string;
  playback: StreamingTestPlayback;
}
interface StreamingTestResponse {
  playback?: StreamingTestPlayback;
  position_ms?: number;
}
type StreamingTestReply = (path: string) => Promise<StreamingTestResponse>;
type StreamingTestResolveFn = (response: StreamingTestResponse) => void;
type StreamingTestWatchArgs = [videoId: string | null, endpoint: string];
type StreamingTestTimerCallback = () => void | Promise<void>;
interface StreamingTestTimer {
  fn: StreamingTestTimerCallback;
  delay: number | undefined;
}
interface StreamingTestNotice {
  textContent: string;
  hidden: boolean;
}
interface StreamingTestSession {
  authenticated: boolean;
}
interface StreamingTestState {
  video: StreamingTestData | null;
  videoOpenToken: number;
  session?: StreamingTestSession;
}
interface StreamingTestUpdates {
  checkNow(): Promise<boolean>;
  restorePlayer(player: Player): Promise<boolean>;
  noteUnavailable(): void;
}
interface StreamingTestWindow {
  location: { origin: string; href: string };
  addEventListener?: () => void;
  sessionStorage?: { getItem: () => string | null; removeItem(): void };
  VidoraUpdates?: StreamingTestUpdates;
}
interface StreamingTestElementStub {
  hidden: boolean;
  textContent: string;
  setAttribute: () => void;
  addEventListener: () => void;
  append: () => void;
}
type StreamingTestPageListener = (event: { target: Player }) => void | Promise<void>;
interface StreamingTestDocument {
  getElementById(id: string): StreamingTestNotice | Player | null;
  querySelector(selector: string): StreamingTestNotice | Player | null;
  currentScript?: { dataset: { appRevision: string } };
  head?: StreamingTestElementStub;
  body?: StreamingTestElementStub;
  createElement?: () => StreamingTestElementStub;
  querySelectorAll?: () => Player[];
  addEventListener?: (event: string, listener: StreamingTestPageListener) => void;
}
interface StreamingTestApi {
  configureVideoPlayback(item: StreamingTestData): void;
  clearVideoPlayback(): void;
  configureSharePlayback(item: StreamingTestData, url: string): void;
  clearSharePlayback(): void;
  restoreProgress(scope: number): Promise<void>;
}
type StreamingTestSandbox = {
  api: StreamingTestApi;
  document: StreamingTestDocument;
  window: StreamingTestWindow;
  state: StreamingTestState;
  active: boolean;
  generation: number;
  selectedVideo: string | null;
  folderMode: boolean;
  progressReady: boolean;
  progressSaveTimer: number | null;
  progressAction?: () => string;
  progressContextCurrent?: (scope: number, action: string, media: string) => boolean;
  noteProgress?: () => void;
};
interface StreamingTestFixture {
  kind: StreamingTestKind;
  player: Player;
  notice: StreamingTestNotice;
  timers: Map<number, StreamingTestTimer>;
  calls: string[];
  stopped: string[];
  watchSources: StreamingTestWatchArgs[];
  state: StreamingTestState;
  context: StreamingTestSandbox;
  data(id?: string, status?: string): StreamingTestData;
  configure(item: StreamingTestData): void;
  respond(handler: StreamingTestReply): void;
  cleanup(): void;
  timer(delay?: number): Promise<void>;
  readonly resumeCalls: number;
}

class Player {
  declare supported: boolean;
  declare dataset: Record<string, string | undefined>;
  declare tagName: string;
  declare id: string;
  declare listeners: Map<string, StreamingTestListener[]>;
  declare currentTime: number;
  declare playbackRate: number;
  declare volume: number;
  declare muted: boolean;
  declare paused: boolean;
  declare readyState: number;
  declare duration: number;
  declare loads: number;
  declare raw: string;
  declare mime: string;
  declare error: { code: number } | null;
  constructor(supported: boolean) {
    this.supported = supported;
    this.dataset = {};
    this.tagName = "VIDEO";
    this.id = "videoPlayer";
    this.listeners = new Map();
    this.currentTime = 0;
    this.playbackRate = 1;
    this.volume = 0.6;
    this.muted = false;
    this.paused = true;
    this.readyState = 0;
    this.duration = 120;
    this.loads = 0;
    this.raw = "";
  }
  canPlayType(type: string) { this.mime = type; return this.supported ? "probably" : ""; }
  get src() { return this.raw ? new URL(this.raw, origin).href : ""; }
  set src(value: string) { this.raw = value; }
  getAttribute(name: string) { return name === "src" ? this.raw : null; }
  addEventListener(name: string, fn: StreamingTestListenerFn, options: StreamingTestListenerOptions = {}) {
    const items = this.listeners.get(name) || [];
    items.push({ fn, once: options.once });
    this.listeners.set(name, items);
  }
  removeEventListener(name: string, fn: StreamingTestListenerFn) {
    this.listeners.set(name, (this.listeners.get(name) || []).filter((item: StreamingTestListener) => item.fn !== fn));
  }
  async emit(name: string) {
    for (const item of [...(this.listeners.get(name) || [])]) {
      if (item.once) this.removeEventListener(name, item.fn);
      await item.fn();
    }
  }
  load() { this.loads += 1; this.currentTime = 0; this.paused = true; this.readyState = 0; this.playbackRate = 1; }
  play() { this.paused = false; return Promise.resolve(); }
  pause() { this.paused = true; }
}

const flush = async () => { for (let i = 0; i < 8; i += 1) await Promise.resolve(); };
function fixture(kind: StreamingTestKind, supported = true): StreamingTestFixture {
  const player = new Player(supported);
  const notice: StreamingTestNotice = { textContent: "", hidden: true };
  const timers = new Map<number, StreamingTestTimer>();
  const calls: string[] = [];
  const stopped: string[] = [];
  const watchSources: StreamingTestWatchArgs[] = [];
  let timerId = 0;
  let reply: StreamingTestReply = () => new Promise<StreamingTestResponse>(() => {});
  let resumeCalls = 0;
  const nodes = new Map<string, StreamingTestNotice | Player>([["shareWebmStatus", notice], ["playbackStatus", notice], ["sharedVideo", player]]);
  const state: StreamingTestState = { video: null, videoOpenToken: 1 };
  const context = vm.createContext({
    console, URL, Number, Math, Boolean, String,
    window: { location: { origin, href: `${origin}/s/token/` } },
    document: {
      getElementById: (id: string) => nodes.get(id) || null,
      querySelector: (selector: string) => nodes.get(selector.replace(/^#/, "")) || null,
    },
    $: (id: string) => id === "#videoPlayer" ? player : nodes.get(id.replace(/^#/, "")),
    state, video: player, base: "/s/token/", active: true, generation: 1, selectedVideo: null, folderMode: true,
    watchActivity: { setSource(...args: StreamingTestWatchArgs) { watchSources.push(args); } },
    playbackProgress: { setTarget() {}, loading() {}, ready() {} },
    progressReady: true, progressSaveTimer: null, progressRestore: null,
    setTimeout: (fn: StreamingTestTimerCallback, delay: number | undefined) => { const id = ++timerId; timers.set(id, { fn, delay }); return id; },
    clearTimeout: (id: number) => timers.delete(id),
    request: async (path: string) => { calls.push(path); return await reply(path); },
    restoreProgress: async () => { resumeCalls += 1; },
    stopPlayback: (reason: string) => { stopped.push(reason); context.active = false; },
    protectedUrl: (value: string) => {
      const url = new URL(value, origin);
      if (url.origin !== origin || !url.pathname.startsWith("/s/token/") || url.search || url.hash) throw new Error("Invalid share URL");
      return url.href;
    },
  }) as StreamingTestSandbox;
  const code = kind === "private" ? mainCode : shareCode;
  const names = kind === "private" ? "configureVideoPlayback, clearVideoPlayback" : "configureSharePlayback, clearSharePlayback";
  vm.runInContext(`${code}\nglobalThis.api = { ${names} };`, context);
  const data = (id = "first", status = "idle"): StreamingTestData => {
    const prefix = kind === "private" ? `/media/${id}/` : `/s/token/videos/${id}/`;
    return { id, media_key: `${id}.mp4`, playback: {
      source_id: id.repeat(64).slice(0, 64), state: status, retry_after: 5,
      mime_type: 'video/mp4; codecs="avc1.640028, mp4a.40.2"',
      original_url: kind === "private" ? `/media/${id}?v=${id}.mp4` : prefix + "media",
      webm_url: prefix + `playback/${id.repeat(64).slice(0, 64)}.mp4`,
      status_url: kind === "private" ? `/api/videos/${id}/playback` : prefix + "playback",
    } };
  };
  const configure = (item: StreamingTestData) => {
    if (kind === "private") {
      state.video = item;
      state.videoOpenToken += 1;
      context.api.configureVideoPlayback(item);
    } else {
      context.selectedVideo = item.id;
      context.api.configureSharePlayback(item, new URL(item.playback?.original_url || `/s/token/videos/${item.id}/media`, origin).href);
      player.load();
    }
  };
  return {
    kind, player, notice, timers, calls, stopped, watchSources, state, context, data, configure,
    respond: (handler: StreamingTestReply) => { reply = handler; },
    cleanup: () => kind === "private" ? context.api.clearVideoPlayback() : context.api.clearSharePlayback(),
    timer: async (delay?: number) => {
      const entry = [...timers].find(([, timer]) => delay === undefined || timer.delay === delay);
      assert.ok(entry, "Expected a pending playback poll");
      const [id, timer] = entry;
      timers.delete(id);
      await timer.fn();
      await flush();
    },
    get resumeCalls() { return resumeCalls; },
  };
}

async function enableUpdates(f: StreamingTestFixture): Promise<StreamingTestUpdates> {
  const listeners = new Map<string, StreamingTestPageListener[]>();
  const element = (): StreamingTestElementStub => ({ hidden: false, textContent: "", setAttribute() {}, addEventListener() {}, append() {} });
  Object.assign(f.context.document, {
    currentScript: { dataset: { appRevision: "a".repeat(64) } },
    head: element(), body: element(), createElement: element,
    querySelectorAll: () => [f.player],
    addEventListener: (event: string, listener: StreamingTestPageListener) => {
      const callbacks = listeners.get(event) || [];
      callbacks.push(listener); listeners.set(event, callbacks);
    },
  });
  Object.assign(f.context.window, {
    addEventListener() {}, sessionStorage: { getItem: () => null, removeItem() {} },
  });
  Object.assign(f.context, { AbortController,
    fetch: async () => ({ ok: true, json: async () => ({ revision: "a".repeat(64), version: "1.30.0" }) }),
  });
  const emit = f.player.emit.bind(f.player);
  f.player.emit = async (event: string) => {
    for (const listener of listeners.get(event) || []) await listener({ target: f.player });
    await emit(event);
  };
  const load = f.player.load.bind(f.player);
  f.player.load = () => { load(); void f.player.emit("emptied"); };
  vm.runInContext(fs.readFileSync("static/update-notice.js", "utf8"), f.context);
  await f.context.window.VidoraUpdates!.checkNow();
  return f.context.window.VidoraUpdates!;
}

let cases = 0;
{
  const f = fixture("private");
  f.configure(f.data());
  assert.equal(f.watchSources.at(-1)![0], null, "local unauthenticated owner playback never records an invented account");
  f.state.session = { authenticated: true };
  f.configure(f.data());
  assert.deepEqual(f.watchSources.at(-1), ["first", "/api/videos/first/watch"]);
  f.state.session.authenticated = false;
  f.configure(f.data());
  assert.equal(f.watchSources.at(-1)![0], null, "losing authentication clears the recording source");
  f.cleanup(); cases += 1;
}
{
  const f = fixture("share");
  f.configure(f.data());
  assert.deepEqual(f.watchSources.at(-1), ["first", "/s/token/videos/first/watch"]);
  f.context.folderMode = false;
  f.configure(f.data());
  assert.deepEqual(f.watchSources.at(-1), ["first", "/s/token/watch"], "single shares report to the current grant, never the video's owner endpoint");
  f.cleanup(); cases += 1;
}
{
  const f = fixture("private");
  f.configure(f.data("first", "ready"));
  f.player.readyState = 1;
  f.player.currentTime = 27;
  await f.player.emit("error");
  f.player.readyState = 0;
  f.player.currentTime = 0;
  f.configure(f.data("first", "failed"));
  f.player.readyState = 1;
  await f.player.emit("loadedmetadata");
  assert.equal(f.player.currentTime, 27, "Refreshing the same file during fallback should keep its pending playhead");
  f.cleanup(); cases += 1;
}
for (const kind of ["private", "share"] as const) {
  {
    const f = fixture(kind, false);
    const data = f.data("first", "ready");
    f.configure(data);
    assert.equal(f.player.src, new URL(data.playback.original_url, origin).href);
    assert.equal(f.calls.length, 0, "Unsupported browser must not start encoding");
    assert.equal(f.notice.textContent, "", "a supported fallback needs no technical notice");
    assert.equal(f.notice.hidden, true);
    f.cleanup();
    cases += 1;
  }
  {
    const f = fixture(kind);
    const data = f.data("first", "ready");
    f.configure(data);
    assert.equal(f.player.src, new URL(data.playback.webm_url, origin).href);
    assert.match(f.player.mime, /^video\/mp4; codecs="avc1/);
    assert.equal(f.notice.textContent, "", "normal streaming should be silent");
    assert.equal(f.notice.hidden, true);
    f.player.readyState = 1;
    f.player.currentTime = 27;
    f.player.playbackRate = 1.75;
    f.player.paused = false;
    f.player.readyState = 0;
    await f.player.emit("error");
    assert.equal(f.player.src, new URL(data.playback.original_url, origin).href);
    assert.equal(f.notice.hidden, false, "an actual playback failure still reports the retry");
    assert.match(f.notice.textContent, /正在重試播放/);
    f.player.readyState = 1;
    await f.player.emit("loadedmetadata");
    await f.player.emit("canplay");
    assert.equal(f.notice.hidden, true, "a successful fallback clears the retry notice");
    assert.equal(f.notice.textContent, "");
    assert.equal(f.player.currentTime, 27);
    assert.equal(f.player.playbackRate, 1.75);
    assert.equal(f.player.paused, false);
    const loads = f.player.loads;
    await f.player.emit("error");
    assert.equal(f.player.loads, loads, "Original error must not create a fallback loop");
    assert.match(f.notice.textContent, /影片無法播放/);
    assert.equal(f.notice.hidden, false);
    assert.ok(!/WebM|原始影片/.test(f.notice.textContent), "playback errors should use viewer-facing language");
    f.cleanup();
    cases += 1;
  }
  for (const paused of [true, false]) {
    const f = fixture(kind);
    const data = f.data();
    f.respond(async () => ({ playback: { ...data.playback, state: "preparing" } }));
    f.configure(data);
    await flush();
    assert.equal(f.player.src, new URL(data.playback.original_url, origin).href);
    assert.equal(f.notice.textContent, "", "background preparation should be silent");
    assert.equal(f.notice.hidden, true);
    assert.equal(f.player.dataset.playbackSource, new URL(data.playback.webm_url, origin).href);
    f.player.readyState = 1;
    f.player.currentTime = 43;
    f.player.playbackRate = 1.5;
    f.player.paused = paused;
    f.player.muted = true;
    f.context.progressReady = true;
    f.respond(async () => ({ playback: { ...data.playback, state: "ready" } }));
    await f.timer();
    assert.equal(f.player.src, new URL(data.playback.webm_url, origin).href);
    assert.equal(f.player.dataset.playbackSource, new URL(data.playback.webm_url, origin).href);
    f.player.readyState = 1;
    await f.player.emit("loadedmetadata");
    assert.equal(f.player.currentTime, 43);
    assert.equal(f.player.playbackRate, 1.5);
    assert.equal(f.player.paused, paused);
    assert.equal(f.player.volume, 0.6);
    assert.equal(f.player.muted, true);
    assert.equal(f.timers.size, 0);
    f.cleanup();
    cases += 1;
  }
  {
    const f = fixture(kind);
    const first = f.data();
    let resolve!: StreamingTestResolveFn;
    f.respond(() => new Promise<StreamingTestResponse>((done) => { resolve = done; }));
    f.configure(first);
    const stale = resolve;
    const next = f.data("second");
    f.configure(next);
    const second = resolve;
    stale({ playback: { ...first.playback, state: "ready" } });
    await flush();
    assert.equal(f.player.src, new URL(next.playback.original_url, origin).href);
    f.cleanup();
    second({ playback: { ...next.playback, state: "ready" } });
    await flush();
    assert.equal(f.player.src, new URL(next.playback.original_url, origin).href);
    assert.equal(f.timers.size, 0);
    assert.equal((f.player.listeners.get("error") || []).length, 0);
    assert.equal((f.player.listeners.get("canplay") || []).length, 0, "cleanup removes the recovery listener");
    cases += 1;
  }
  for (const status of ["failed", "busy"]) {
    const f = fixture(kind);
    const data = f.data();
    const delay = status === "failed" ? 300 : 5;
    f.respond(async () => ({ playback: { ...data.playback, state: status, retry_after: delay } }));
    f.configure(data);
    await flush();
    assert.equal(f.notice.textContent, "", "background encoding failures must not look like playback failures");
    assert.equal(f.notice.hidden, true);
    assert.equal([...f.timers.values()][0].delay, delay * 1000);
    assert.equal(f.player.src, new URL(data.playback.original_url, origin).href);
    f.cleanup();
    cases += 1;
  }
  {
    const f = fixture(kind);
    const data = f.data();
    f.respond(async () => { const error = new Error("Unavailable") as Error & { status: number }; error.status = 503; throw error; });
    f.configure(data);
    await flush();
    assert.equal(f.stopped.length, 0);
    assert.equal(f.notice.textContent, "", "an unavailable background status must not interrupt a playable source");
    assert.equal(f.notice.hidden, true);
    assert.equal([...f.timers.values()][0].delay, 30000);
    assert.equal(f.player.src, new URL(data.playback.original_url, origin).href);
    f.cleanup();
    cases += 1;
  }
  {
    const f = fixture(kind);
    const data = f.data();
    f.respond(async () => ({ playback: { ...data.playback, state: "preparing" } }));
    f.configure(data);
    await flush();
    await f.player.emit("error");
    const errorNotice = f.notice.textContent;
    assert.match(errorNotice, /影片暫時無法播放/);
    assert.equal(f.notice.hidden, false);
    for (const status of ["preparing", "busy", "failed", "unavailable"]) {
      f.respond(async () => {
        if (status === "unavailable") throw new Error("Unavailable");
        return { playback: { ...data.playback, state: status } };
      });
      await f.timer();
      assert.equal(f.notice.textContent, errorNotice, "background polls must not overwrite a real playback error");
      assert.equal(f.notice.hidden, false);
    }
    f.respond(async () => ({ playback: { ...data.playback, state: "ready" } }));
    await f.timer();
    assert.equal(f.player.src, new URL(data.playback.webm_url, origin).href);
    assert.equal(f.notice.textContent, errorNotice, "a prepared source is not yet proof of playable media");
    await f.player.emit("canplay");
    assert.equal(f.notice.hidden, true);
    assert.equal(f.notice.textContent, "");
    f.cleanup();
    cases += 1;
  }
  {
    const f = fixture(kind);
    f.context.document.querySelector = () => null;
    f.context.document.getElementById = () => null;
    f.context.document.createElement = () => assert.fail("silent playback must not create an empty status paragraph");
    f.configure(f.data("first", "ready"));
    await f.player.emit("canplay");
    f.cleanup();
    cases += 1;
  }
  {
    const f = fixture(kind, false);
    f.configure(f.data("first", "ready"));
    await f.player.emit("error");
    assert.equal(f.notice.hidden, false, "an unsupported codec fallback can still report an actual failure");
    assert.match(f.notice.textContent, /影片無法播放/);
    f.configure(f.data("second", "ready"));
    assert.equal(f.notice.hidden, true, "changing videos must not retain the previous playback error");
    assert.equal(f.notice.textContent, "");
    f.cleanup();
    cases += 1;
  }
  {
    const f = fixture(kind);
    const data = f.data("first", "ready");
    let reconnects = 0;
    f.context.window.VidoraUpdates = { noteUnavailable: () => { reconnects += 1; } } as StreamingTestUpdates;
    f.configure(data);
    const canonical = f.player.dataset.playbackSource;
    assert.equal(canonical, new URL(data.playback.webm_url, origin).href);
    f.player.error = { code: 2 };
    await f.player.emit("error");
    assert.equal(reconnects, 1);
    assert.equal(f.player.src, new URL(data.playback.webm_url, origin).href, "Network recovery must not change the source identity");
    assert.match(f.notice.textContent, /正在重試/);
    await f.player.emit("canplay");
    assert.equal(f.notice.hidden, true, "network recovery clears the interruption notice");
    assert.equal(f.notice.textContent, "");
    f.cleanup();
    assert.equal(f.player.dataset.playbackSource, undefined);
    cases += 1;
  }
  {
    const f = fixture(kind);
    const data = f.data("first", "ready");
    f.configure(data);
    f.player.readyState = 1;
    f.player.currentTime = 20;
    await f.player.emit("error");
    assert.equal((f.player.listeners.get("loadedmetadata") || []).length, 1);
    f.cleanup();
    assert.equal((f.player.listeners.get("loadedmetadata") || []).length, 0);
    cases += 1;
  }
}
{
  const f = fixture("private");
  const data = f.data();
  f.respond(async () => ({ playback: { ...data.playback, source_id: "changed" } }));
  f.configure(data);
  await flush();
  const warning = f.notice.textContent;
  assert.match(warning, /影片來源已變更/);
  await f.player.emit("canplay");
  assert.equal(f.notice.textContent, warning, "an old source becoming playable must not clear a source-change warning");
  assert.equal(f.notice.hidden, false);
  assert.equal(f.timers.size, 0);
  f.cleanup();
  cases += 1;
}
for (const kind of ["private", "share"] as const) {
  for (const paused of [true, false]) {
    const f = fixture(kind);
    const data = f.data();
    f.respond(async () => ({ playback: { ...data.playback, state: "preparing" } }));
    f.configure(data); await flush();
    const updates = await enableUpdates(f);
    f.player.readyState = 1; f.player.currentTime = 63;
    f.player.playbackRate = 1.75; f.player.paused = paused;
    await f.player.emit("timeupdate");
    f.player.error = { code: 2 };
    await f.player.emit("error");
    await updates.checkNow();
    assert.equal(f.player.readyState, 0);
    assert.equal(f.player.currentTime, 0, "Reconnect starts loading metadata again");
    f.respond(async () => ({ playback: { ...data.playback, state: "ready" } }));
    await f.timer(5000);
    assert.equal(f.player.src, new URL(data.playback.webm_url, origin).href);
    f.player.error = null; f.player.readyState = 1;
    await f.player.emit("loadedmetadata");
    assert.equal(await updates.restorePlayer(f.player), true);
    assert.equal(f.player.currentTime, 63, "An overlapping WebM switch must retain pending reconnect progress");
    assert.equal(f.player.playbackRate, 1.75); assert.equal(f.player.paused, paused);
    f.cleanup(); cases += 1;
  }
}
{
  const f = fixture("share");
  f.respond(async () => { const error = new Error("Revoked") as Error & { status: number }; error.status = 410; throw error; });
  f.configure(f.data());
  await flush();
  assert.deepEqual(f.stopped, ["Revoked"]);
  assert.equal(f.timers.size, 0);
  f.cleanup();
  cases += 1;
}
{
  const f = fixture("share");
  assert.throws(() => f.configure({ ...f.data("first", "ready"), playback: { ...f.data("first", "ready").playback, webm_url: "https://elsewhere.example/video.webm" } }), /Invalid share URL/);
  f.cleanup();
  cases += 1;
}
{
  const f = fixture("private");
  const data = f.data();
  delete (data as Partial<StreamingTestData>).playback;
  f.configure(data);
  const loads = f.player.loads;
  f.configure(data);
  assert.equal(f.player.loads, loads, "Legacy payloads retain the original media without reloading");
  assert.equal(f.calls.length, 0);
  f.cleanup();
  cases += 1;
}
{
  const f = fixture("private");
  const data = f.data();
  f.configure(data);
  f.player.readyState = 1;
  f.player.currentTime = 39;
  f.player.playbackRate = 1.75;
  f.player.paused = false;
  data.playback.state = "ready";
  f.configure(data);
  assert.equal(f.player.src, new URL(data.playback.webm_url, origin).href);
  f.player.readyState = 1;
  await f.player.emit("loadedmetadata");
  assert.equal(f.player.currentTime, 39, "Reopening the same media must preserve progress when WebM becomes ready");
  assert.equal(f.player.playbackRate, 1.75);
  assert.equal(f.player.paused, false);
  f.cleanup();
  cases += 1;
}
{
  const f = fixture("share");
  f.player.src = "/s/token/videos/first/media";
  f.player.readyState = 1;
  f.context.progressAction = () => "progress";
  f.context.progressContextCurrent = (scope: number, action: string, media: string) => scope === f.context.generation && action === "progress" && media === f.player.src;
  f.context.noteProgress = () => {};
  f.context.window.VidoraUpdates = { restorePlayer: async (player: Player) => { player.currentTime = 57; player.playbackRate = 2; return true; } } as StreamingTestUpdates;
  f.respond(async () => ({ position_ms: 10000 }));
  vm.runInContext(`${progressCode}\napi.restoreProgress = restoreProgress;`, f.context);
  await f.context.api.restoreProgress(1);
  assert.equal(f.player.currentTime, 57, "Update restoration must win over stored progress");
  assert.equal(f.player.playbackRate, 2);
  assert.equal(f.context.progressReady, true);
  cases += 1;
}
console.log(`WebM playback runtime: ${cases} cases passed`);
